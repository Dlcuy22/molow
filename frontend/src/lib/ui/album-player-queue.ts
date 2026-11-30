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
