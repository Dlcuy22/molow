export interface ScrollbarMetrics {
  scrollable: boolean;
  thumbHeight: number;
  thumbOffset: number;
  maxScroll: number;
  maxThumbOffset: number;
  scrollPercent: number;
}

const EMPTY_METRICS: ScrollbarMetrics = {
  scrollable: false,
  thumbHeight: 0,
  thumbOffset: 0,
  maxScroll: 0,
  maxThumbOffset: 0,
  scrollPercent: 0,
};

/** Computes vertical overlay scrollbar geometry and clamped scroll percentage. */
export function computeScrollbarMetrics(
  scrollTop: number,
  clientHeight: number,
  scrollHeight: number,
  trackHeight: number,
  minThumbHeight = 28,
): ScrollbarMetrics {
  if (clientHeight <= 0 || scrollHeight <= 0 || trackHeight <= 0) {
    return EMPTY_METRICS;
  }
  const maxScroll = Math.max(0, scrollHeight - clientHeight);
  // Ignore sub-pixel layout rounding so non-overflowing lists never show a bar.
  if (maxScroll <= 1) {
    return EMPTY_METRICS;
  }
  const thumbHeight = Math.min(
    trackHeight,
    Math.max(minThumbHeight, (clientHeight / scrollHeight) * trackHeight),
  );
  const maxThumbOffset = Math.max(0, trackHeight - thumbHeight);
  const progress = Math.min(1, Math.max(0, scrollTop / maxScroll));
  const thumbOffset = progress * maxThumbOffset;
  const scrollPercent = Math.round(progress * 100);

  return {
    scrollable: true,
    thumbHeight,
    thumbOffset,
    maxScroll,
    maxThumbOffset,
    scrollPercent,
  };
}

/** Maps a pointer drag delta along the track to a clamped `scrollTop` offset. */
export function scrollTopFromDrag(
  startScrollTop: number,
  deltaY: number,
  maxScroll: number,
  maxThumbOffset: number,
): number {
  if (maxScroll <= 0 || maxThumbOffset <= 0) {
    return 0;
  }
  const next = startScrollTop + (deltaY / maxThumbOffset) * maxScroll;
  return Math.min(maxScroll, Math.max(0, next));
}

/** Maps a track click offset to a `scrollTop` that centers the thumb on the click. */
export function scrollTopFromTrackClick(
  clickOffsetY: number,
  thumbHeight: number,
  trackHeight: number,
  maxScroll: number,
): number {
  const maxThumbOffset = Math.max(0, trackHeight - thumbHeight);
  if (maxScroll <= 0 || maxThumbOffset <= 0) {
    return 0;
  }
  const targetOffset = Math.min(maxThumbOffset, Math.max(0, clickOffsetY - thumbHeight / 2));
  return (targetOffset / maxThumbOffset) * maxScroll;
}

/** Converts a `WheelEvent` deltaY into pixels according to its `deltaMode`. */
export function wheelDeltaPixels(deltaY: number, deltaMode: number, pageHeight: number): number {
  if (deltaMode === 1) {
    return deltaY * 32;
  }
  if (deltaMode === 2) {
    return deltaY * pageHeight;
  }
  return deltaY;
}
