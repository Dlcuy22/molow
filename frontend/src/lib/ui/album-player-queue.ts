const TARGET_LUMA = 0.62;

/** Returns a bright, hue-preserving hex color for active queue rows on dark backdrops. */
export function readableAccent(hex?: string): string {
  if (!hex || !/^#[0-9a-fA-F]{6}$/.test(hex)) {
    return "";
  }
  const r = parseInt(hex.slice(1, 3), 16);
  const g = parseInt(hex.slice(3, 5), 16);
  const b = parseInt(hex.slice(5, 7), 16);
  const luma = (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255;
  if (luma >= TARGET_LUMA) {
    return hex;
  }
  const t = (TARGET_LUMA - luma) / (1 - luma);
  const lift = (c: number) =>
    Math.min(255, Math.round(c + (255 - c) * t))
      .toString(16)
      .padStart(2, "0");

  return `#${lift(r)}${lift(g)}${lift(b)}`;
}

/** Downsamples spectrum bands into `count` clamped bar levels in [minLevel, 1]. */
export function bucketSpectrum(
  bands: ArrayLike<number>,
  count = 6,
  minLevel = 0.18,
  out?: number[],
): number[] {
  const n = Math.max(0, count);
  const result = out ?? new Array<number>(n);
  result.length = n;

  if (bands.length === 0 || n === 0) {
    result.fill(minLevel);
    return result;
  }

  const usable = Math.min(bands.length, Math.max(n, Math.floor(bands.length * 0.75)));
  for (let i = 0; i < n; i++) {
    const start = Math.floor((i * usable) / n);
    const end = Math.max(start + 1, Math.floor(((i + 1) * usable) / n));
    let sum = 0;
    let peak = 0;
    for (let j = start; j < end; j++) {
      const v = Number.isFinite(bands[j]) ? bands[j] : 0;
      sum += v;
      if (v > peak) peak = v;
    }
    const avg = sum / (end - start);
    const blended = 0.6 * avg + 0.4 * peak;
    result[i] = Math.min(1, Math.max(minLevel, blended));
  }

  return result;
}

export const QUEUE_ROW_HEIGHT = 52;
export const QUEUE_ROW_GAP = 2;
export const QUEUE_ROW_STEP = QUEUE_ROW_HEIGHT + QUEUE_ROW_GAP;

export interface VirtualRange {
  start: number;
  end: number;
  topPad: number;
  bottomPad: number;
  totalHeight: number;
}

/** Computes the overscanned visible slice and padding spacers for a fixed-height queue list. */
export function computeVirtualRange(
  total: number,
  scrollTop: number,
  viewportHeight: number,
  rowStep = QUEUE_ROW_STEP,
  overscan = 5,
): VirtualRange {
  if (total <= 0) {
    return { start: 0, end: 0, topPad: 0, bottomPad: 0, totalHeight: 0 };
  }
  const totalHeight = Math.max(0, total * rowStep - QUEUE_ROW_GAP);
  if (viewportHeight <= 0) {
    const end = Math.min(total, 24);
    return {
      start: 0,
      end,
      topPad: 0,
      bottomPad: Math.max(0, (total - end) * rowStep),
      totalHeight,
    };
  }
  const firstVisible = Math.max(0, Math.floor(scrollTop / rowStep));
  const visibleCount = Math.max(1, Math.ceil(viewportHeight / rowStep));
  const start = Math.max(0, Math.min(total, firstVisible - overscan));
  const end = Math.min(total, firstVisible + visibleCount + overscan);
  return {
    start,
    end,
    topPad: start * rowStep,
    bottomPad: Math.max(0, (total - end) * rowStep),
    totalHeight,
  };
}

/** Computes the clamped `scrollTop` that centers a queue row inside the viewport. */
export function rowScrollTopForCenter(
  index: number,
  total: number,
  viewportHeight: number,
  rowStep = QUEUE_ROW_STEP,
  rowHeight = QUEUE_ROW_HEIGHT,
): number {
  if (index < 0 || total <= 0 || viewportHeight <= 0) {
    return 0;
  }
  const totalHeight = Math.max(0, total * rowStep - QUEUE_ROW_GAP);
  const maxScroll = Math.max(0, totalHeight - viewportHeight);
  const target = index * rowStep - viewportHeight / 2 + rowHeight / 2;
  return Math.max(0, Math.min(maxScroll, target));
}
