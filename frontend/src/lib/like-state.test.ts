import { describe, expect, it, vi } from "vitest";
import { createLikedController, type LikeToggleResult } from "./like-state";

function flush(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

describe("createLikedController", () => {
  it("keeps optimistic state without flashing across repeated syncs or library rev bumps", async () => {
    let observed: boolean[] = [];
    let isLikedValue = false;
    const isLiked = vi.fn(async () => isLikedValue);
    const toggleDeferred = deferred<LikeToggleResult>();
    const toggleLike = vi.fn(() => toggleDeferred.promise);

    const ctrl = createLikedController({
      isLiked,
      toggleLike,
      onChange: (on) => observed.push(on),
    });

    ctrl.sync("lib1", "/a.flac", 0);
    await Promise.resolve();
    expect(isLiked).toHaveBeenCalledTimes(1);
    expect(observed).toEqual([false, false]);

    // Same key + same rev must not re-query isLiked (regression guard for 250ms ticks).
    ctrl.sync("lib1", "/a.flac", 0);
    expect(isLiked).toHaveBeenCalledTimes(1);

    // Click like: UI flips to true immediately.
    ctrl.toggle("lib1", "/a.flac");
    expect(observed.at(-1)).toBe(true);

    // A sync rev bump arrives while backend ToggleLike is still in flight (DB still says false).
    ctrl.sync("lib1", "/a.flac", 1);
    await Promise.resolve();
    expect(isLiked).toHaveBeenCalledTimes(1);
    expect(observed.at(-1)).toBe(true);

    // Backend settles liked=true: state stays true cleanly without ever flashing back to false.
    isLikedValue = true;
    toggleDeferred.resolve({ ok: true, liked: true });
    await Promise.resolve();
    await Promise.resolve();
    expect(observed).toEqual([false, false, true, true]);
  });

  it("ignores stale initial isLiked result if user toggles before initial load completes", async () => {
    let liked = false;
    const initRead = deferred<boolean>();
    const write = deferred<LikeToggleResult>();

    const ctrl = createLikedController({
      isLiked: () => initRead.promise,
      toggleLike: () => write.promise,
      onChange: (on) => {
        liked = on;
      },
    });

    ctrl.sync("lib1", "/b.flac", 0);
    ctrl.toggle("lib1", "/b.flac");
    expect(liked).toBe(true);

    // Stale read resolving false must not undo the optimistic true.
    initRead.resolve(false);
    await Promise.resolve();
    expect(liked).toBe(true);

    write.resolve({ ok: true, liked: true });
    await Promise.resolve();
    await Promise.resolve();
    expect(liked).toBe(true);
  });

  it("serializes rapid double-clicks and reverts on failure", async () => {
    let liked = false;
    const first = deferred<LikeToggleResult>();
    const second = deferred<LikeToggleResult>();
    const toggleLike = vi
      .fn<() => Promise<LikeToggleResult>>()
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise);

    const ctrl = createLikedController({
      isLiked: async () => false,
      toggleLike,
      onChange: (on) => {
        liked = on;
      },
    });

    ctrl.sync("lib1", "/c.flac", 0);
    await Promise.resolve();

    ctrl.toggle("lib1", "/c.flac");
    expect(liked).toBe(true);
    ctrl.toggle("lib1", "/c.flac");
    expect(liked).toBe(false);
    expect(toggleLike).toHaveBeenCalledTimes(1);

    first.resolve({ ok: true, liked: true });
    await flush();
    expect(toggleLike).toHaveBeenCalledTimes(2);
    expect(liked).toBe(false);

    second.resolve({ ok: true, liked: false });
    await flush();
    expect(liked).toBe(false);

    // Revert when backend write fails.
    const failToggle = deferred<LikeToggleResult>();
    toggleLike.mockReturnValueOnce(failToggle.promise);
    ctrl.toggle("lib1", "/c.flac");
    expect(liked).toBe(true);
    failToggle.resolve({ ok: false, liked: false });
    await flush();
    expect(liked).toBe(false);
  });
});
