import type { Track } from "../types";

export const TRACK_ROW_HEIGHT = 56;
export const TRACK_OVERSCAN = 8;
export const TRACK_PREFETCH_AHEAD = 20;

export interface VirtualWindowInput {
  scrollTop: number;
  viewportHeight: number;
  itemHeight: number;
  totalCount: number;
  headerHeight?: number;
  overscan?: number;
}

export interface VirtualWindow {
  startIndex: number;
  endIndex: number;
  offsetY: number;
  totalHeight: number;
}

/**
 * Computes the visible item slice and vertical translation for a fixed-row
 * virtualized list sitting below an optional sticky header inside the scroller.
 */
export function computeVirtualWindow(input: VirtualWindowInput): VirtualWindow {
  const {
    scrollTop,
    viewportHeight,
    itemHeight,
    totalCount,
    headerHeight = 0,
    overscan = TRACK_OVERSCAN,
  } = input;

  if (totalCount <= 0 || itemHeight <= 0) {
    return { startIndex: 0, endIndex: 0, offsetY: 0, totalHeight: 0 };
  }

  const totalHeight = totalCount * itemHeight;
  const safeHeight = Math.max(itemHeight, viewportHeight);
  const listScrollTop = Math.max(0, scrollTop - Math.max(0, headerHeight));
  const rawStart = Math.floor(listScrollTop / itemHeight);
  const rawEnd = Math.ceil((listScrollTop + safeHeight) / itemHeight);

  const startIndex = Math.max(0, Math.min(totalCount, rawStart - overscan));
  const endIndex = Math.max(startIndex, Math.min(totalCount, rawEnd + overscan));

  return {
    startIndex,
    endIndex,
    offsetY: startIndex * itemHeight,
    totalHeight,
  };
}

/** Reports whether scrolling to a new input changes the sliced virtual window bounds. */
export function virtualWindowChanged(current: VirtualWindow, input: VirtualWindowInput): boolean {
  const next = computeVirtualWindow(input);
  return next.startIndex !== current.startIndex || next.endIndex !== current.endIndex;
}

export const ALBUM_GRID_MIN_WIDTH = 156;
export const ALBUM_GRID_GAP_X = 8;
export const ALBUM_GRID_GAP_Y = 12;
export const ALBUM_CARD_TEXT_HEIGHT = 46;

export interface AlbumGridMetrics {
  columns: number;
  columnWidth: number;
  rowHeight: number;
  rowCount: number;
}

/**
 * Mirrors the auto-fill grid template at the measured width so the virtual
 * window and the rendered columns stay in step.
 */
export function albumGridMetrics(contentWidth: number, totalCount: number): AlbumGridMetrics {
  const width = Math.max(0, contentWidth);
  const columns = Math.max(
    1,
    Math.floor((width + ALBUM_GRID_GAP_X) / (ALBUM_GRID_MIN_WIDTH + ALBUM_GRID_GAP_X)),
  );
  const columnWidth = (width - (columns - 1) * ALBUM_GRID_GAP_X) / columns;
  const rowHeight = columnWidth + ALBUM_CARD_TEXT_HEIGHT + ALBUM_GRID_GAP_Y;
  const rowCount = totalCount <= 0 ? 0 : Math.ceil(totalCount / columns);

  return { columns, columnWidth, rowHeight, rowCount };
}

export interface LoadMoreInput {
  endIndex: number;
  loadedCount: number;
  totalCount: number;
  cursor: string;
  prefetch?: number;
  loading?: boolean;
}

/** Reports whether scrolling has approached the end of the currently loaded track pages. */
export function shouldLoadMoreTracks(input: LoadMoreInput): boolean {
  const {
    endIndex,
    loadedCount,
    totalCount,
    cursor,
    prefetch = TRACK_PREFETCH_AHEAD,
    loading = false,
  } = input;

  if (loading || cursor === "" || loadedCount >= totalCount) {
    return false;
  }

  return endIndex + Math.max(0, prefetch) >= loadedCount;
}

/** Reports whether the active library source returned a release year on any loaded track. */
export function hasTrackYears(tracks: readonly Pick<Track, "year">[]): boolean {
  return tracks.some((track) => (track.year ?? 0) > 0);
}

/** Formats a track release year for display, hiding unknown zero/negative values. */
export function formatTrackYear(year?: number): string {
  return typeof year === "number" && year > 0 ? String(year) : "";
}

/** Case-insensitive substring match against a loaded track's title, artist, album, or year. */
export function filterTracksByQuery<
  T extends Pick<Track, "title" | "artist" | "album" | "year">,
>(tracks: readonly T[], query: string): T[] {
  const needle = query.trim().toLowerCase();
  if (needle === "") {
    return [...tracks];
  }
  const terms = needle.split(/\s+/).filter(Boolean);
  return tracks.filter((track) => {
    const haystack = `${track.title} ${track.artist} ${track.album} ${track.year && track.year > 0 ? track.year : ""}`.toLowerCase();
    return terms.every((term) => haystack.includes(term));
  });
}

/** Combines FTS backend search results and loaded substring matches without duplicates. */
export function mergeTrackSearchResults(
  remoteMatches: readonly Track[],
  localMatches: readonly Track[],
): Track[] {
  if (remoteMatches.length === 0) {
    return [...localMatches];
  }
  if (localMatches.length === 0) {
    return [...remoteMatches];
  }
  const out: Track[] = [];
  const seen = new Set<string>();
  const keyOf = (t: Track) => `${t.libraryId}\0${t.nativeId}\0${t.ref}`;
  for (const track of remoteMatches) {
    const key = keyOf(track);
    if (!seen.has(key)) {
      seen.add(key);
      out.push(track);
    }
  }
  for (const track of localMatches) {
    const key = keyOf(track);
    if (!seen.has(key)) {
      seen.add(key);
      out.push(track);
    }
  }
  return out;
}
