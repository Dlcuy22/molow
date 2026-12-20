import { describe, expect, it } from "vitest";
import {
  albumGridMetrics,
  computeVirtualWindow,
  filterTracksByQuery,
  formatTrackYear,
  hasTrackYears,
  mergeTrackSearchResults,
  shouldLoadMoreTracks,
  virtualWindowChanged,
} from "./virtual-list";
import type { Track } from "../types";

describe("computeVirtualWindow", () => {
  it("handles empty lists", () => {
    expect(
      computeVirtualWindow({
        scrollTop: 0,
        viewportHeight: 600,
        itemHeight: 56,
        totalCount: 0,
      }),
    ).toEqual({
      startIndex: 0,
      endIndex: 0,
      offsetY: 0,
      totalHeight: 0,
    });
  });

  it("clamps start and end within bounds when near top", () => {
    const win = computeVirtualWindow({
      scrollTop: 0,
      viewportHeight: 400,
      itemHeight: 56,
      totalCount: 400,
      headerHeight: 36,
      overscan: 4,
    });

    expect(win.startIndex).toBe(0);
    expect(win.offsetY).toBe(0);
    expect(win.endIndex).toBe(Math.ceil(400 / 56) + 4);
    expect(win.totalHeight).toBe(400 * 56);
  });

  it("shifts window after scrolling past header and tracks offsetY", () => {
    const itemHeight = 56;
    const headerHeight = 36;
    const win = computeVirtualWindow({
      scrollTop: headerHeight + itemHeight * 50,
      viewportHeight: itemHeight * 10,
      itemHeight,
      totalCount: 400,
      headerHeight,
      overscan: 5,
    });

    expect(win.startIndex).toBe(45);
    expect(win.endIndex).toBe(65);
    expect(win.offsetY).toBe(45 * itemHeight);
  });

  it("clamps endIndex cleanly at the bottom", () => {
    const itemHeight = 56;
    const win = computeVirtualWindow({
      scrollTop: itemHeight * 395,
      viewportHeight: itemHeight * 10,
      itemHeight,
      totalCount: 400,
      overscan: 4,
    });

    expect(win.startIndex).toBe(391);
    expect(win.endIndex).toBe(400);
  });
});

describe("shouldLoadMoreTracks", () => {
  it("stays false on initial top render when far from page boundary", () => {
    expect(
      shouldLoadMoreTracks({
        endIndex: 18,
        loadedCount: 60,
        totalCount: 400,
        cursor: "60",
        prefetch: 20,
      }),
    ).toBe(false);
  });

  it("triggers when approaching the end of loaded rows", () => {
    expect(
      shouldLoadMoreTracks({
        endIndex: 42,
        loadedCount: 60,
        totalCount: 400,
        cursor: "60",
        prefetch: 20,
      }),
    ).toBe(true);
  });

  it("stops when cursor is empty, all rows are loaded, or a fetch is active", () => {
    expect(
      shouldLoadMoreTracks({
        endIndex: 55,
        loadedCount: 60,
        totalCount: 400,
        cursor: "",
      }),
    ).toBe(false);
    expect(
      shouldLoadMoreTracks({
        endIndex: 400,
        loadedCount: 400,
        totalCount: 400,
        cursor: "400",
      }),
    ).toBe(false);
    expect(
      shouldLoadMoreTracks({
        endIndex: 55,
        loadedCount: 60,
        totalCount: 400,
        cursor: "60",
        loading: true,
      }),
    ).toBe(false);
  });
});

describe("track year helpers", () => {
  it("shows the Year column only when at least one track carries a positive year", () => {
    expect(hasTrackYears([{ year: 0 }, {}])).toBe(false);
    expect(hasTrackYears([{ year: 0 }, { year: 2024 }])).toBe(true);
  });

  it("formats positive years and hides missing ones", () => {
    expect(formatTrackYear(2025)).toBe("2025");
    expect(formatTrackYear(0)).toBe("");
    expect(formatTrackYear(undefined)).toBe("");
  });
});

function sampleTrack(overrides: Partial<Track> = {}): Track {
  return {
    ref: "local:1",
    libraryId: "lib-1",
    nativeId: "1",
    title: "Track One",
    artist: "Artist A",
    album: "Album X",
    durationMs: 180_000,
    coverId: "",
    liked: false,
    flags: 1,
    trackNo: 1,
    year: 2024,
    ...overrides,
  };
}

describe("track search helpers", () => {
  it("matches multi-term queries across title, artist, album, and year", () => {
    const a = sampleTrack({ nativeId: "a", ref: "local:a", title: "Cherry Pop", artist: "DECO*27", album: "Cherry Pop", year: 2025 });
    const b = sampleTrack({ nativeId: "b", ref: "local:b", title: "ALIVE", artist: "ClariS", album: "ALIVE", year: 2022 });

    expect(filterTracksByQuery([a, b], "deco 2025")).toEqual([a]);
    expect(filterTracksByQuery([a, b], "clar")).toEqual([b]);
    expect(filterTracksByQuery([a, b], "   ")).toEqual([a, b]);
  });

  it("merges remote and local track search results without duplicates", () => {
    const remote = sampleTrack({ nativeId: "r", ref: "local:r", title: "Remote Only" });
    const sharedRemote = sampleTrack({ nativeId: "s", ref: "local:s", title: "Shared", liked: true });
    const sharedLocal = sampleTrack({ nativeId: "s", ref: "local:s", title: "Shared", liked: false });
    const localOnly = sampleTrack({ nativeId: "l", ref: "local:l", title: "Local Only" });

    expect(
      mergeTrackSearchResults([remote, sharedRemote], [sharedLocal, localOnly]).map((t) => t.nativeId),
    ).toEqual(["r", "s", "l"]);
  });
});

describe("albumGridMetrics", () => {
  it("derives columns and row height from the measured width", () => {
    const m = albumGridMetrics(848, 12);
    expect(m.columns).toBe(5);
    expect(m.columnWidth).toBeCloseTo(163.2);
    expect(m.rowHeight).toBeCloseTo(221.2);
    expect(m.rowCount).toBe(3);
  });

  it("falls back to one column and reports no rows for empty lists", () => {
    const narrow = albumGridMetrics(340, 0);
    expect(narrow.columns).toBe(2);
    expect(narrow.columnWidth).toBe(166);
    expect(narrow.rowCount).toBe(0);

    const zero = albumGridMetrics(0, 4);
    expect(zero.columns).toBe(1);
    expect(zero.rowCount).toBe(4);
  });
});

describe("virtualWindowChanged", () => {
  it("stays false inside the same row band and turns true across row boundaries", () => {
    const base = {
      viewportHeight: 400,
      itemHeight: 56,
      totalCount: 400,
      headerHeight: 36,
      overscan: 4,
    };
    const current = computeVirtualWindow({ ...base, scrollTop: 36 });

    expect(virtualWindowChanged(current, { ...base, scrollTop: 60 })).toBe(false);
    expect(virtualWindowChanged(current, { ...base, scrollTop: 36 + 56 })).toBe(true);
  });
});
