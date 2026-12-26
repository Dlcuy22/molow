import { describe, expect, it } from "vitest";
import {
  appendUniqueYtmItems,
  buildSearchDropdownItems,
  buildYtmLibraryRows,
  computeAdaptiveListLimit,
  extractLibrarySearchGroups,
  isYouTubeUrlQuery,
  pushRecentSearchResult,
  pushSearchHistory,
  removeSearchHistoryItem,
  splitSuggestionHighlight,
  type LibrarySearchGroups,
} from "./search-page";
import { FLAG_PLAYABLE, type Page } from "./types";

describe("isYouTubeUrlQuery", () => {
  it("recognizes YouTube song, playlist, album, and artist links and bare IDs", () => {
    expect(isYouTubeUrlQuery("https://music.youtube.com/watch?v=J7p4bzqLvCw")).toBe(true);
    expect(isYouTubeUrlQuery("https://www.youtube.com/watch?v=J7p4bzqLvCw&list=PL1234567890")).toBe(true);
    expect(isYouTubeUrlQuery("https://youtu.be/J7p4bzqLvCw?t=30")).toBe(true);
    expect(isYouTubeUrlQuery("https://youtube.com/shorts/J7p4bzqLvCw")).toBe(true);
    expect(isYouTubeUrlQuery("https://music.youtube.com/playlist?list=PLabcdef12345")).toBe(true);
    expect(isYouTubeUrlQuery("https://music.youtube.com/browse/MPREb_abc123")).toBe(true);
    expect(isYouTubeUrlQuery("https://music.youtube.com/channel/UClYV6hHlupm_S_ObS1W-DYw")).toBe(true);
    expect(isYouTubeUrlQuery("PLabcdef12345")).toBe(true);
    expect(isYouTubeUrlQuery("MPREb_abc123")).toBe(true);
  });

  it("rejects ordinary queries and non-YouTube URLs", () => {
    expect(isYouTubeUrlQuery("tuyu")).toBe(false);
    expect(isYouTubeUrlQuery("playlist chill beats")).toBe(false);
    expect(isYouTubeUrlQuery("https://example.com/watch?v=J7p4bzqLvCw")).toBe(false);
    expect(isYouTubeUrlQuery("")).toBe(false);
  });
});

describe("search history helpers", () => {
  it("deduplicates case-insensitively, prepends newest, caps length, and skips URLs", () => {
    let list = pushSearchHistory([], "tuyu");
    list = pushSearchHistory(list, "Stress reli");
    list = pushSearchHistory(list, "TUYU");
    expect(list).toEqual(["TUYU", "Stress reli"]);

    const unchanged = pushSearchHistory(list, "https://youtu.be/J7p4bzqLvCw");
    expect(unchanged).toEqual(["TUYU", "Stress reli"]);

    const capped = pushSearchHistory(["a", "b", "c"], "d", 3);
    expect(capped).toEqual(["d", "a", "b"]);
  });

  it("removes an entry by index without mutating the source array", () => {
    const src = ["tuyu", "Stress reli", "yoasobi"];
    expect(removeSearchHistoryItem(src, 1)).toEqual(["tuyu", "yoasobi"]);
    expect(src).toEqual(["tuyu", "Stress reli", "yoasobi"]);
  });
});

describe("library result grouping and deduplication", () => {
  const samplePage: Page = {
    cursor: "",
    shelves: [
      {
        id: "search-tracks",
        title: "Songs",
        subtitle: "",
        layout: "list",
        kind: "tracks",
        items: [
          {
            ref: "ytm:lib1:vid1",
            libraryId: "lib1",
            nativeId: "vid1",
            title: "Compared Child",
            artist: "TUYU",
            album: "It's Raining After All",
            durationMs: 214000,
            coverId: "c1",
            liked: true,
            flags: FLAG_PLAYABLE,
            trackNo: 1,
          },
          {
            ref: "ytm:lib1:vid2",
            libraryId: "lib1",
            nativeId: "vid2",
            title: "Hide and Seek Alone",
            artist: "TUYU",
            album: "I'll put you in misery",
            durationMs: 192000,
            coverId: "c2",
            liked: false,
            flags: FLAG_PLAYABLE,
            trackNo: 2,
          },
        ],
        albums: [],
        artists: [],
        playlists: [],
        videos: [],
        speedItems: [],
      },
      {
        id: "search-playlists",
        title: "Playlists",
        subtitle: "",
        layout: "grid",
        kind: "playlists",
        items: [],
        albums: [],
        artists: [],
        playlists: [
          {
            id: "playlist:1",
            libraryId: "lib1",
            name: "TUYU Mix",
            description: "",
            trackCount: 10,
          },
        ],
        videos: [],
        speedItems: [],
      },
    ],
  };

  it("extracts multi-kind groups and omits Top Result duplicates", () => {
    const groups: LibrarySearchGroups = extractLibrarySearchGroups(samplePage);
    expect(groups.tracks).toHaveLength(2);
    expect(groups.playlists).toHaveLength(1);

    const rows = buildYtmLibraryRows(groups, "songs", {
      kind: "Song",
      id: "vid1",
      title: "Compared Child",
      playable: true,
    } as never);
    expect(rows).toHaveLength(1);
    expect(rows[0].kind === "track" && rows[0].track.nativeId).toBe("vid2");

    expect(buildYtmLibraryRows(groups, "videos", null)).toEqual([]);
    expect(buildYtmLibraryRows(groups, "playlists", null)).toHaveLength(1);
  });

  it("appends paginated YTM items without duplicating existing keys", () => {
    const first = [{ kind: "Song", id: "s1", title: "One", playable: true }] as never[];
    const next = [
      { kind: "Song", id: "s1", title: "One", playable: true },
      { kind: "Song", id: "s2", title: "Two", playable: true },
    ] as never[];
    const merged = appendUniqueYtmItems(first, next);
    expect(merged.map((m) => m.id)).toEqual(["s1", "s2"]);
  });
});

describe("adaptive dropdown helpers", () => {
  it("scales visible row limit to available viewport height within bounds", () => {
    expect(computeAdaptiveListLimit(100, 40, 3, 10)).toBe(3);
    expect(computeAdaptiveListLimit(240, 40, 3, 10)).toBe(6);
    expect(computeAdaptiveListLimit(800, 40, 3, 10)).toBe(10);
  });

  it("merges matching history before suggestions, deduplicates, and respects maxItems", () => {
    const items = buildSearchDropdownItems(
      "tuyu",
      ["tuyu", "Stress reli", "tuyu loser girl"],
      ["TUYU Loser Girl", "tuyu tokyo revengers", "tuyu compared child", "tuyu bus"],
      4,
    );
    expect(items).toEqual([
      { kind: "history", text: "tuyu", historyIndex: 0 },
      { kind: "history", text: "tuyu loser girl", historyIndex: 2 },
      { kind: "suggestion", text: "tuyu tokyo revengers" },
      { kind: "suggestion", text: "tuyu compared child" },
    ]);
  });

  it("splits matched prefix from bold completion suffix", () => {
    expect(splitSuggestionHighlight("tuyu tokyo revengers", "tuyu")).toEqual({
      prefix: "tuyu",
      rest: " tokyo revengers",
    });
    expect(splitSuggestionHighlight("compared child", "tuyu")).toEqual({
      prefix: "",
      rest: "compared child",
    });
  });

  it("deduplicates and caps recent search results", () => {
    const a = { key: "ytm:Song:1", source: "ytm" as const, kind: "Song" as const, id: "1", title: "One", subtitle: "Artist", libraryId: "ytm:1" };
    const b = { key: "ytm:Song:2", source: "ytm" as const, kind: "Song" as const, id: "2", title: "Two", subtitle: "Artist", libraryId: "ytm:1" };
    const c = { key: "ytm:Song:3", source: "ytm" as const, kind: "Song" as const, id: "3", title: "Three", subtitle: "Artist", libraryId: "ytm:1" };
    const list = pushRecentSearchResult(pushRecentSearchResult(pushRecentSearchResult([a], b, 2), c, 2), b, 2);
    expect(list.map((r) => r.id)).toEqual(["2", "3"]);
  });
});
