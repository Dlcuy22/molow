const TILE_COL_WIDTH = 200;
const TILE_COL_GAP = 8;
const TILE_COL_STRIDE = TILE_COL_WIDTH + TILE_COL_GAP;
const DEFAULT_MAX_COLS = 6;
const MIN_ROWS = 2;
const MID_ROWS = 3;
const MAX_ROWS = 4;

export interface MostPlayedGrid {
  rows: number;
  count: number;
  cols: number;
}

function fullColumnsCount(itemCount: number, maxCols: number, rows: number): number {
  const capped = Math.min(itemCount, maxCols * rows);
  const full = Math.floor(capped / rows) * rows;
  return full > 0 ? full : capped;
}

/**
 * Computes Most played row count (2 -> 3 -> max 4) and full-column track limit
 * so tiles expand vertically on overflow instead of clipping or leaving partial columns.
 */
export function computeMostPlayedGrid(itemCount: number, containerWidth: number): MostPlayedGrid {
  if (itemCount <= 0) {
    return { rows: MIN_ROWS, count: 0, cols: 0 };
  }

  const maxCols =
    containerWidth > 0
      ? Math.max(1, Math.floor((containerWidth + TILE_COL_GAP) / TILE_COL_STRIDE))
      : DEFAULT_MAX_COLS;

  if (itemCount <= maxCols * MIN_ROWS) {
    return {
      rows: MIN_ROWS,
      count: itemCount,
      cols: Math.ceil(itemCount / MIN_ROWS),
    };
  }

  if (itemCount <= maxCols * MID_ROWS) {
    const count = fullColumnsCount(itemCount, maxCols, MID_ROWS);
    return {
      rows: MID_ROWS,
      count,
      cols: Math.ceil(count / MID_ROWS),
    };
  }

  const count3 = fullColumnsCount(itemCount, maxCols, MID_ROWS);
  const count4 = fullColumnsCount(itemCount, maxCols, MAX_ROWS);
  if (count4 > count3) {
    return {
      rows: MAX_ROWS,
      count: count4,
      cols: Math.ceil(count4 / MAX_ROWS),
    };
  }

  return {
    rows: MID_ROWS,
    count: count3,
    cols: Math.ceil(count3 / MID_ROWS),
  };
}
