import { describe, expect, it } from "vitest";
import { SmoothScroll } from "./smooth-scroll";

function makeFakeScroller(clientHeight = 400, scrollHeight = 2000) {
  let listener: ((e: WheelEvent) => void) | null = null;
  let scrollTopBacking = 0;
  let layoutReads = 0;
  let transformWrites = 0;
  let transformBacking = "";
  let willChangeBacking = "";

  const el = {
    get clientHeight() {
      layoutReads++;
      return clientHeight;
    },
    get scrollHeight() {
      layoutReads++;
      return scrollHeight;
    },
    get scrollTop() {
      return scrollTopBacking;
    },
    set scrollTop(v: number) {
      // Simulate integer scrollTop clamping like browsers at 1x scale.
      scrollTopBacking = Math.max(0, Math.min(scrollHeight - clientHeight, Math.trunc(v)));
    },
    addEventListener(type: string, fn: (e: WheelEvent) => void) {
      if (type === "wheel") listener = fn;
    },
    removeEventListener(type: string, fn: (e: WheelEvent) => void) {
      if (type === "wheel" && listener === fn) listener = null;
    },
  } as unknown as HTMLElement;

  const inner = {
    style: {
      get transform() {
        return transformBacking;
      },
      set transform(v: string) {
        transformWrites++;
        transformBacking = v;
      },
      get willChange() {
        return willChangeBacking;
      },
      set willChange(v: string) {
        willChangeBacking = v;
      },
    },
  } as unknown as HTMLElement;

  return {
    el,
    inner,
    getLayoutReads: () => layoutReads,
    resetLayoutReads: () => {
      layoutReads = 0;
    },
    getTransformWrites: () => transformWrites,
    dispatchWheel: (deltaY: number, deltaMode = 0) => {
      let prevented = false;
      listener?.({
        deltaY,
        deltaMode,
        preventDefault: () => {
          prevented = true;
        },
      } as unknown as WheelEvent);
      return prevented;
    },
  };
}

describe("SmoothScroll", () => {
  it("runs frames without reading layout metrics and clears transform when settled", () => {
    const frames = new Map<number, FrameRequestCallback>();
    let nextId = 1;
    const scroller = makeFakeScroller();
    const ss = new SmoothScroll({
      requestFrame: (cb) => {
        const id = nextId++;
        frames.set(id, cb);
        return id;
      },
      cancelFrame: (id) => {
        frames.delete(id);
      },
      getOverflowY: () => "auto",
      reducedMotionQuery: () => null,
    });

    ss.attach(scroller.el, scroller.inner);
    expect(scroller.dispatchWheel(120)).toBe(true);
    expect(scroller.inner.style.willChange).toBe("transform");
    scroller.resetLayoutReads();

    let now = 16;
    for (let i = 0; i < 120 && frames.size > 0; i++) {
      const batch = [...frames.entries()];
      frames.clear();
      for (const [, cb] of batch) {
        cb(now);
      }
      now += 16;
    }

    expect(scroller.getLayoutReads()).toBe(0);
    expect(scroller.el.scrollTop).toBe(120);
    expect(scroller.inner.style.transform).toBe("");
    expect(scroller.inner.style.willChange).toBe("");
    ss.destroy();
  });

  it("skips wheel interception when prefers-reduced-motion matches", () => {
    const callbacks: Array<(e: MediaQueryListEvent) => void> = [];
    const mql = {
      matches: true,
      addEventListener: (_: string, fn: (e: MediaQueryListEvent) => void) => {
        callbacks.push(fn);
      },
      removeEventListener: () => {
        callbacks.length = 0;
      },
    } as unknown as MediaQueryList;

    const scroller = makeFakeScroller();
    const ss = new SmoothScroll({
      requestFrame: () => 1,
      cancelFrame: () => {},
      getOverflowY: () => "auto",
      reducedMotionQuery: () => mql,
    });
    ss.attach(scroller.el, scroller.inner);

    expect(scroller.dispatchWheel(120)).toBe(false);
    for (const cb of callbacks) {
      cb({ matches: false } as MediaQueryListEvent);
    }
    expect(scroller.dispatchWheel(120)).toBe(true);
    ss.destroy();
  });
});
