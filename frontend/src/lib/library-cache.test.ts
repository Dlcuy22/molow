import { get } from "svelte/store";
import { beforeEach, describe, expect, it, vi } from "vitest";

const libraryFeedCall = vi.fn();
const refreshHomeCall = vi.fn();
const librarySearchCall = vi.fn();
const playlistsCall = vi.fn();
const setLikedCall = vi.fn();
const batchCall = vi.fn();

vi.mock("../../bindings/github.com/dlcuy22/molow/backend", () => ({
  PlayerService: {
    LibraryFeed: (id: string, tab: string, cursor: string, limit: number) =>
      libraryFeedCall(id, tab, cursor, limit),
    RefreshLibraryHome: (id: string) => refreshHomeCall(id),
    LibrarySearch: (id: string, query: string, limit: number) =>
      librarySearchCall(id, query, limit),
    Playlists: (id: string) => playlistsCall(id),
    SetLiked: (id: string, ref: string, liked: boolean) => setLikedCall(id, ref, liked),
    SetLikedBatch: (...args: unknown[]) => batchCall(...args),
  },
}));

import {
  homePage,
  invalidateLibraryCache,
  libraryId,
  libraryLoading,
  libraryPage,
  loadHome,
  loadLibrary,
  loadMoreLibraryTracks,
  refreshHome,
  searchLibraryTracks,
  searchPage,
  setLiked,
  setLikedBatch,
} from "./library";

function makeTrackPage(offset: number, count: number, total: number, year = 0) {
  const items = Array.from({ length: count }, (_, i) => {
    const n = offset + i;
    return {
      ref: `local:${n}`,
      libraryId: "lib-1",
      kind: "local",
      nativeId: `track-${n}`,
      title: `Track ${n}`,
      artist: `Artist ${n}`,
      album: `Album ${n}`,
      year,
      trackNo: n + 1,
      durationMs: 180_000,
      coverId: "",
      liked: false,
      flags: 1,
    };
  });
  const nextOffset = offset + items.length;
  return {
    shelves: [
      {
        id: "tracks",
        title: "Songs",
        subtitle: "",
        layout: "list",
        kind: "tracks",
        items,
        albums: [],
        artists: [],
        playlists: [],
        cursor: nextOffset < total ? String(nextOffset) : "",
        total,
      },
    ],
    cursor: "",
  };
}

function makePage(shelfId: string) {
  return {
    shelves: [
      {
        id: shelfId,
        title: shelfId,
        subtitle: "",
        layout: "grid",
        kind: "albums",
        items: [],
        albums: [],
        artists: [],
        playlists: [],
        cursor: "",
        total: 0,
      },
    ],
    cursor: "",
  };
}

describe("loadLibrary tab cache", () => {
  beforeEach(() => {
    libraryFeedCall.mockReset();
    refreshHomeCall.mockReset();
    playlistsCall.mockReset();
    setLikedCall.mockReset();
    invalidateLibraryCache();
    libraryId.set("lib-1");
    libraryPage.set({ shelves: [], cursor: "" });
    homePage.set({ shelves: [], cursor: "" });
    libraryLoading.set(false);
  });

  it("caches each tab per library and skips reloading on repeated switches", async () => {
    libraryFeedCall.mockImplementation((_id: string, tab: string) =>
      Promise.resolve(makePage(`shelf-${tab}`)),
    );
    playlistsCall.mockResolvedValue([]);

    await loadLibrary("all");
    expect(get(libraryPage).shelves[0]?.id).toBe("shelf-all");
    expect(libraryFeedCall).toHaveBeenCalledTimes(1);

    await loadLibrary("albums");
    expect(get(libraryPage).shelves[0]?.id).toBe("shelf-albums");
    expect(libraryFeedCall).toHaveBeenCalledTimes(2);

    const loadingStates: boolean[] = [];
    const unsub = libraryLoading.subscribe((v) => loadingStates.push(v));
    await loadLibrary("all");
    await loadLibrary("albums");
    unsub();

    expect(libraryFeedCall).toHaveBeenCalledTimes(2);
    expect(playlistsCall).toHaveBeenCalledTimes(2);
    expect(get(libraryPage).shelves[0]?.id).toBe("shelf-albums");
    expect(loadingStates.every((v) => v === false)).toBe(true);
  });

  it("drops stale responses on rapid tab switching while still caching them", async () => {
    let resolveAlbums!: (v: ReturnType<typeof makePage>) => void;
    let resolveArtists!: (v: ReturnType<typeof makePage>) => void;
    libraryFeedCall.mockImplementation((_id: string, tab: string) => {
      if (tab === "albums") {
        return new Promise((r) => {
          resolveAlbums = r;
        });
      }

      return new Promise((r) => {
        resolveArtists = r;
      });
    });
    playlistsCall.mockResolvedValue([]);

    const pAlbums = loadLibrary("albums");
    const pArtists = loadLibrary("artists");

    resolveArtists(makePage("shelf-artists"));
    await pArtists;
    expect(get(libraryPage).shelves[0]?.id).toBe("shelf-artists");
    expect(get(libraryLoading)).toBe(false);

    // Late albums response must not overwrite the active artists tab.
    resolveAlbums(makePage("shelf-albums"));
    await pAlbums;
    expect(get(libraryPage).shelves[0]?.id).toBe("shelf-artists");

    // Switching back to albums now hits the cache with no extra IPC call.
    await loadLibrary("albums");
    expect(get(libraryPage).shelves[0]?.id).toBe("shelf-albums");
    expect(libraryFeedCall).toHaveBeenCalledTimes(2);
  });

  it("reloads after invalidateLibraryCache", async () => {
    libraryFeedCall
      .mockResolvedValueOnce(makePage("v1"))
      .mockResolvedValueOnce(makePage("v2"));
    playlistsCall.mockResolvedValue([]);

    await loadLibrary("all");
    expect(get(libraryPage).shelves[0]?.id).toBe("v1");

    invalidateLibraryCache("lib-1");
    await loadLibrary("all");
    expect(get(libraryPage).shelves[0]?.id).toBe("v2");
    expect(libraryFeedCall).toHaveBeenCalledTimes(2);
  });

  it("does not let loadHome clobber libraryLoading", async () => {
    let resolveHome!: (v: ReturnType<typeof makePage>) => void;
    libraryFeedCall.mockReturnValueOnce(
      new Promise((r) => {
        resolveHome = r;
      }),
    );

    libraryLoading.set(true);
    const p = loadHome();
    resolveHome(makePage("home"));
    await p;

    expect(get(libraryLoading)).toBe(true);
  });

  it("maps ranked shelves and album speedItems in loadHome and refreshes any library via RefreshLibraryHome", async () => {
    const albumSpeed = {
      title: "Midnight Echo",
      imageUrl: "https://example.com/alb.jpg",
      album: {
        id: "alb-1",
        libraryId: "navidrome-1",
        name: "Midnight Echo",
        artist: "MIMI",
        coverId: "c1",
        imageUrl: "https://example.com/alb.jpg",
        songCount: 9,
        durationMs: 1800000,
        year: 2024,
      },
    };
    const makeHomePayload = (title: string) => ({
      shelves: [
        {
          id: "speed-dial",
          title: "Speed dial",
          subtitle: "",
          layout: "speeddial",
          kind: "speeddial",
          ranked: false,
          items: [],
          albums: [],
          artists: [],
          playlists: [],
          videos: [],
          speedItems: [albumSpeed],
          cursor: "",
          total: 1,
        },
        {
          id: "most-played",
          title,
          subtitle: "This month",
          layout: "grid2",
          kind: "tracks",
          ranked: true,
          items: [],
          albums: [],
          artists: [],
          playlists: [],
          videos: [],
          speedItems: [],
          cursor: "",
          total: 0,
        },
      ],
      cursor: "",
      directFailed: false,
    });

    libraryId.set("navidrome-1");
    libraryFeedCall.mockResolvedValueOnce(makeHomePayload("Most played"));
    await loadHome();

    expect(get(homePage).shelves[0]?.speedItems[0]?.album?.id).toBe("alb-1");
    expect(get(homePage).shelves[1]?.ranked).toBe(true);

    refreshHomeCall.mockResolvedValueOnce(makeHomePayload("Most played refreshed"));
    await refreshHome();

    expect(refreshHomeCall).toHaveBeenCalledWith("navidrome-1");
    expect(get(homePage).shelves[1]?.title).toBe("Most played refreshed");
  });

  it("evicts least-recently-used tab entries beyond the cap", async () => {
    libraryFeedCall.mockImplementation((_id: string, tab: string) =>
      Promise.resolve(makePage(`shelf-${tab}`)),
    );
    playlistsCall.mockResolvedValue([]);

    for (let i = 0; i < 16; i++) {
      await loadLibrary(`tab-${i}`);
    }
    expect(libraryFeedCall).toHaveBeenCalledTimes(16);

    // Touch tab-0 so tab-1 becomes the oldest entry.
    await loadLibrary("tab-0");
    expect(libraryFeedCall).toHaveBeenCalledTimes(16);

    // Loading a 17th distinct tab evicts tab-1, keeping tab-0 cached.
    await loadLibrary("tab-16");
    expect(libraryFeedCall).toHaveBeenCalledTimes(17);

    await loadLibrary("tab-0");
    expect(libraryFeedCall).toHaveBeenCalledTimes(17);

    await loadLibrary("tab-1");
    expect(libraryFeedCall).toHaveBeenCalledTimes(18);
  });
});

describe("loadMoreLibraryTracks", () => {
  beforeEach(() => {
    libraryFeedCall.mockReset();
    refreshHomeCall.mockReset();
    playlistsCall.mockReset();
    setLikedCall.mockReset();
    invalidateLibraryCache();
    libraryId.set("lib-1");
    libraryPage.set({ shelves: [], cursor: "" });
    homePage.set({ shelves: [], cursor: "" });
    libraryLoading.set(false);
  });

  it("loads only the first slice on tab open, then paginates incrementally", async () => {
    playlistsCall.mockResolvedValue([]);
    libraryFeedCall.mockImplementation((_id: string, tab: string, cursor: string, limit: number) => {
      expect(tab).toBe("tracks");
      const offset = cursor === "" ? 0 : Number(cursor);
      const count = Math.min(limit, 150 - offset);
      return Promise.resolve(makeTrackPage(offset, count, 150, 2024));
    });

    await loadLibrary("tracks");
    expect(libraryFeedCall).toHaveBeenCalledTimes(1);
    expect(libraryFeedCall).toHaveBeenLastCalledWith("lib-1", "tracks", "", 60);
    expect(get(libraryPage).shelves[0]?.items).toHaveLength(60);
    expect(get(libraryPage).shelves[0]?.total).toBe(150);
    expect(get(libraryPage).shelves[0]?.cursor).toBe("60");
    expect(get(libraryPage).shelves[0]?.items[0]?.year).toBe(2024);

    // Concurrent calls share the same page request.
    await Promise.all([loadMoreLibraryTracks(), loadMoreLibraryTracks()]);
    expect(libraryFeedCall).toHaveBeenCalledTimes(2);
    expect(get(libraryPage).shelves[0]?.items).toHaveLength(120);
    expect(get(libraryPage).shelves[0]?.cursor).toBe("120");

    // Final slice clears cursor.
    await loadMoreLibraryTracks();
    expect(libraryFeedCall).toHaveBeenCalledTimes(3);
    expect(get(libraryPage).shelves[0]?.items).toHaveLength(150);
    expect(get(libraryPage).shelves[0]?.cursor).toBe("");
  });

  it("patches a batch once, rolls back failed refs and refreshes home once", async () => {
    playlistsCall.mockResolvedValue([]);
    libraryFeedCall.mockResolvedValue(makeTrackPage(0, 2, 2));
    await loadLibrary("tracks");
    libraryFeedCall.mockClear();
    batchCall.mockResolvedValue(["local:1"]);
    const states: boolean[][] = [];
    const stop = libraryPage.subscribe(page => states.push(page.shelves[0].items.map(t => t.liked)));
    const rows = get(libraryPage).shelves[0].items;
    expect(await setLikedBatch(rows, true)).toBe(1);
    stop();
    expect(states).toEqual([[false,false], [true,true], [true,false]]);
    expect(batchCall).toHaveBeenCalledTimes(1);
    expect(libraryFeedCall).toHaveBeenCalledTimes(1);
    expect(setLikedCall).not.toHaveBeenCalled();
  });

  it("updates liked state in place without truncating paginated tracks", async () => {
    playlistsCall.mockResolvedValue([]);
    setLikedCall.mockResolvedValue(undefined);
    libraryFeedCall.mockImplementation((_id: string, tab: string, cursor: string, limit: number) => {
      if (tab === "home") {
        return Promise.resolve(makePage("home"));
      }
      const offset = cursor === "" ? 0 : Number(cursor);
      const count = Math.min(limit, 120 - offset);
      return Promise.resolve(makeTrackPage(offset, count, 120, 2023));
    });

    await loadLibrary("tracks");
    await loadMoreLibraryTracks();
    const loaded = get(libraryPage).shelves[0]?.items ?? [];
    expect(loaded).toHaveLength(120);

    const target = loaded[85];
    const ok = await setLiked(target, true);
    expect(ok).toBe(true);
    expect(get(libraryPage).shelves[0]?.items).toHaveLength(120);
    expect(get(libraryPage).shelves[0]?.items[85]?.liked).toBe(true);
  });

  it("drops late page responses if user switches away from tracks", async () => {
    playlistsCall.mockResolvedValue([]);
    let resolveSecond!: (v: ReturnType<typeof makeTrackPage>) => void;
    libraryFeedCall.mockImplementation((_id: string, tab: string, cursor: string, limit: number) => {
      if (tab === "albums") {
        return Promise.resolve(makePage("shelf-albums"));
      }
      if (cursor === "") {
        return Promise.resolve(makeTrackPage(0, Math.min(limit, 150), 150));
      }
      return new Promise((r) => {
        resolveSecond = r;
      });
    });

    await loadLibrary("tracks");
    const pendingMore = loadMoreLibraryTracks();
    await loadLibrary("albums");
    resolveSecond(makeTrackPage(60, 60, 150));
    await pendingMore;

    expect(get(libraryPage).shelves[0]?.id).toBe("shelf-albums");
  });

  it("searchLibraryTracks queries the active library without mutating searchPage", async () => {
    librarySearchCall.mockReset();
    searchPage.set({ shelves: [], cursor: "" });
    librarySearchCall.mockResolvedValue(makeTrackPage(280, 2, 2, 2024));

    const hits = await searchLibraryTracks("lib-1", "Track 28");
    expect(librarySearchCall).toHaveBeenCalledWith("lib-1", "Track 28", 200);
    expect(hits).toHaveLength(2);
    expect(hits[0]?.nativeId).toBe("track-280");
    expect(get(searchPage).shelves).toHaveLength(0);
  });
});
