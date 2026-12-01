import { get } from "svelte/store";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const setRepeatCall = vi.fn();
const setShuffleCall = vi.fn();

vi.mock("../../bindings/github.com/dlcuy22/molow/backend", () => ({
  PlayerService: {
    SetRepeat: (mode: string) => setRepeatCall(mode),
    SetShuffle: (on: boolean) => setShuffleCall(on),
  },
}));

import type { Snapshot } from "../../bindings/github.com/dlcuy22/molow/backend/models";
import { EMPTY, applySnapshot, commands, player } from "./store";

function makeSnap(over: Partial<Snapshot> = {}): Snapshot {
  return { ...EMPTY, ...over };
}

describe("optimistic repeat and shuffle", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    setRepeatCall.mockReset();
    setShuffleCall.mockReset();
    applySnapshot(makeSnap({ repeat: "off", shuffled: false }));
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("updates repeat immediately and holds through stale snapshots", async () => {
    let resolveRepeat!: () => void;
    setRepeatCall.mockReturnValue(
      new Promise<void>((r) => {
        resolveRepeat = r;
      }),
    );

    const p = commands.setRepeat("all");
    expect(get(player).repeat).toBe("all");

    // Stale snapshot before the command resolves must not revert the UI.
    applySnapshot(makeSnap({ repeat: "off" }));
    expect(get(player).repeat).toBe("all");

    resolveRepeat();
    await p;

    applySnapshot(makeSnap({ repeat: "all" }));
    expect(get(player).repeat).toBe("all");
  });

  it("reverts repeat when SetRepeat rejects", async () => {
    setRepeatCall.mockRejectedValue(new Error("boom"));

    await commands.setRepeat("one");
    expect(get(player).repeat).toBe("off");
  });

  it("updates shuffle immediately and reverts on failure", async () => {
    let resolveShuffle!: () => void;
    setShuffleCall.mockReturnValueOnce(
      new Promise<void>((r) => {
        resolveShuffle = r;
      }),
    );

    const p = commands.shuffle(true);
    expect(get(player).shuffled).toBe(true);

    applySnapshot(makeSnap({ shuffled: false }));
    expect(get(player).shuffled).toBe(true);

    resolveShuffle();
    await p;
    applySnapshot(makeSnap({ shuffled: true }));
    expect(get(player).shuffled).toBe(true);

    setShuffleCall.mockRejectedValueOnce(new Error("boom"));
    await commands.shuffle(false);
    expect(get(player).shuffled).toBe(true);
  });
});
