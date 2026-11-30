import { describe, expect, it } from "vitest";
import { render } from "svelte/server";
import OverlayScrollbar from "./OverlayScrollbar.svelte";
import {
  computeScrollbarMetrics,
  scrollTopFromDrag,
  scrollTopFromTrackClick,
  wheelDeltaPixels,
} from "./overlay-scrollbar";

describe("computeScrollbarMetrics", () => {
  it("reports non-scrollable when viewport fits content, matches, has <=1px rounding, or zero track", () => {
    expect(computeScrollbarMetrics(0, 400, 300, 392).scrollable).toBe(false);
    expect(computeScrollbarMetrics(0, 400, 400, 392).scrollable).toBe(false);
    expect(computeScrollbarMetrics(0, 400, 401, 392).scrollable).toBe(false);
    expect(computeScrollbarMetrics(0, 400, 1000, 0).scrollable).toBe(false);
    expect(computeScrollbarMetrics(0, 0, 1000, 392).scrollable).toBe(false);
  });

  it("computes proportional thumb height, offsets, and clamped scrollPercent", () => {
    // clientHeight=200, scrollHeight=800, trackHeight=200 -> thumbHeight=50, maxScroll=600, maxThumbOffset=150
    expect(computeScrollbarMetrics(0, 200, 800, 200)).toEqual({
      scrollable: true,
      thumbHeight: 50,
      thumbOffset: 0,
      maxScroll: 600,
      maxThumbOffset: 150,
      scrollPercent: 0,
    });

    expect(computeScrollbarMetrics(300, 200, 800, 200)).toEqual({
      scrollable: true,
      thumbHeight: 50,
      thumbOffset: 75,
      maxScroll: 600,
      maxThumbOffset: 150,
      scrollPercent: 50,
    });

    expect(computeScrollbarMetrics(600, 200, 800, 200)).toEqual({
      scrollable: true,
      thumbHeight: 50,
      thumbOffset: 150,
      maxScroll: 600,
      maxThumbOffset: 150,
      scrollPercent: 100,
    });

    // Overshooting scrollTop clamps cleanly to [0, 100].
    expect(computeScrollbarMetrics(-40, 200, 800, 200).thumbOffset).toBe(0);
    expect(computeScrollbarMetrics(-40, 200, 800, 200).scrollPercent).toBe(0);
    expect(computeScrollbarMetrics(999, 200, 800, 200).thumbOffset).toBe(150);
    expect(computeScrollbarMetrics(999, 200, 800, 200).scrollPercent).toBe(100);
  });

  it("enforces minimum thumb height on very tall content", () => {
    const m = computeScrollbarMetrics(0, 200, 10000, 200);
    expect(m.scrollable).toBe(true);
    expect(m.thumbHeight).toBe(28);
    expect(m.maxThumbOffset).toBe(172);
  });
});

describe("scrollTopFromDrag", () => {
  it("maps vertical pointer drag linearly and clamps to [0, maxScroll]", () => {
    expect(scrollTopFromDrag(100, 50, 600, 150)).toBe(300);
    expect(scrollTopFromDrag(100, -100, 600, 150)).toBe(0);
    expect(scrollTopFromDrag(500, 200, 600, 150)).toBe(600);
    expect(scrollTopFromDrag(100, 50, 0, 150)).toBe(0);
    expect(scrollTopFromDrag(100, 50, 600, 0)).toBe(0);
  });
});

describe("scrollTopFromTrackClick", () => {
  it("centers the thumb on the clicked point and clamps ends", () => {
    // thumbHeight=40, trackHeight=200 -> maxThumbOffset=160
    expect(scrollTopFromTrackClick(10, 40, 200, 800)).toBe(0);
    expect(scrollTopFromTrackClick(100, 40, 200, 800)).toBe(400);
    expect(scrollTopFromTrackClick(195, 40, 200, 800)).toBe(800);
    expect(scrollTopFromTrackClick(100, 40, 200, 0)).toBe(0);
  });
});

describe("wheelDeltaPixels", () => {
  it("converts pixel, line, and page wheel modes to pixels", () => {
    expect(wheelDeltaPixels(48, 0, 500)).toBe(48);
    expect(wheelDeltaPixels(3, 1, 500)).toBe(96);
    expect(wheelDeltaPixels(1, 2, 500)).toBe(500);
  });
});

describe("OverlayScrollbar SSR", () => {
  it("renders nothing when target is undefined", () => {
    const { body } = render(OverlayScrollbar, {
      props: { target: undefined, label: "Queue scroll" },
    });

    expect(body).not.toContain("overlay-scrollbar");
    expect(body).not.toContain('role="scrollbar"');
  });
});
