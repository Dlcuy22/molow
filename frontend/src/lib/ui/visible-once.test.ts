import { afterEach, describe, expect, it, vi } from "vitest";
import { whenVisible } from "./visible-once";

class FakeIO {
  static instances: FakeIO[] = [];
  callback: IntersectionObserverCallback;
  observed: Element[] = [];
  disconnected = false;

  constructor(callback: IntersectionObserverCallback) {
    this.callback = callback;
    FakeIO.instances.push(this);
  }

  observe(el: Element) {
    this.observed.push(el);
  }

  disconnect() {
    this.disconnected = true;
  }

  fire(isIntersecting: boolean) {
    this.callback(
      [{ isIntersecting } as IntersectionObserverEntry],
      this as unknown as IntersectionObserver,
    );
  }
}

afterEach(() => {
  vi.unstubAllGlobals();
  FakeIO.instances = [];
});

describe("whenVisible", () => {
  it("fires once when the element starts intersecting, then disconnects", () => {
    vi.stubGlobal("IntersectionObserver", FakeIO);
    const onVisible = vi.fn();
    const el = {} as Element;

    whenVisible(el, onVisible);
    const io = FakeIO.instances[0];
    expect(io.observed).toEqual([el]);

    io.fire(false);
    expect(onVisible).not.toHaveBeenCalled();

    io.fire(true);
    io.fire(true);
    expect(onVisible).toHaveBeenCalledTimes(1);
    expect(io.disconnected).toBe(true);
  });

  it("cleanup disconnects the observer", () => {
    vi.stubGlobal("IntersectionObserver", FakeIO);
    const cleanup = whenVisible({} as Element, () => {});
    cleanup();
    expect(FakeIO.instances[0].disconnected).toBe(true);
  });

  it("fires immediately when IntersectionObserver is unavailable", () => {
    vi.stubGlobal("IntersectionObserver", undefined);
    const onVisible = vi.fn();
    const cleanup = whenVisible({} as Element, onVisible);
    expect(onVisible).toHaveBeenCalledTimes(1);
    cleanup();
  });
});
