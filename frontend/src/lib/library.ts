// Library state: the one place the pages read libraries, feeds and search
// from. It mirrors the Go contract and never reaches across the bridge from a
// component.

import { get, writable } from "svelte/store";
import { Events } from "@wailsio/runtime";
import CheckCircle from "phosphor-svelte/lib/CheckCircle";
import WarningCircle from "phosphor-svelte/lib/WarningCircle";
import { PlayerService } from "../../bindings/github.com/dlcuy22/molow/backend";
import type {
  NavidromeConfigInfo,
  YTMAddTarget,
  YTMImport,
  YTMResult,
  YTMSongTarget,
} from "../../bindings/github.com/dlcuy22/molow/backend/models";
import type {
  Album as GenAlbum,
  Artist as GenArtist,
  Library as GenLibrary,
  Page as GenPage,
  Playlist as GenPlaylist,
  Shelf as GenShelf,
  Track as GenTrack,
  Video as GenVideo,
  SpeedItem as GenSpeedItem,
} from "../../bindings/github.com/dlcuy22/molow/internal/library/models";
import { MAX_BATCH_LIKES } from "./types";
import type { Album, Artist, HistoryEntry, HistoryResult, LibraryInfo, Lyrics, Page, Playlist, Shelf, SpeedItem, Track, YtmVideo } from "./types";
import { connectActivity, upsertActivity } from "./activity";
import { appSettings, player, sessionState } from "./store";
import { showToast } from "./toast";

export const libraries = writable<LibraryInfo[]>([]);
export const libraryId = writable<string>("");
export const homePage = writable<Page>({ shelves: [], cursor: "" });
export const libraryPage = writable<Page>({ shelves: [], cursor: "" });
export const searchPage = writable<Page>({ shelves: [], cursor: "" });
export const searchLibraryLoading = writable(false);
export const libraryLoading = writable(false);
export const homeLoading = writable(false);
export const libraryPlaylists = writable<Playlist[]>([]);
export const libraryProgress = writable<{ done: number; total: number; state: string } | null>(
  null,
);
export const librarySyncRev = writable(0);

function setActiveLibraryId(id: string): void {
  libraryId.set(id);
  const fn = (PlayerService as { SetActiveLibrary?: (id: string) => Promise<void> }).SetActiveLibrary;
  if (typeof fn === "function") {
    void fn(id).catch(() => {});
  }
}
export const activePlaylist = writable<Playlist | null>(null);
export const activePlaylistTracks = writable<Track[]>([]);
export const activePlaylistLoading = writable(false);
export const activePlaylistError = writable("");
export const importSongModal = writable<{ libraryId: string; hit: YTMResult } | null>(null);

export function closeImportSongModal(): void {
  importSongModal.set(null);
}

let currentLibraryTab = "all";
export const defaultTrackQuery = {
  field: "order",
  desc: false,
  offline: false,
  liked: false,
  search: "",
};
export type TrackQuery = typeof defaultTrackQuery;
let trackQuery = defaultTrackQuery;

export function setTrackQuery(query: TrackQuery): void {
  if (JSON.stringify(query) === JSON.stringify(trackQuery)) return;
  trackQuery = query;
  tracksMoreInFlight = null;
  desiredTracksMin = 0;
  for (const key of libraryTabCache.keys()) {
    if (key.endsWith(":tracks")) libraryTabCache.delete(key);
  }
  if (currentLibraryTab === "tracks") {
    void loadLibrary("tracks", { force: true });
  }
}

function trackPage(id: string, cursor: string, limit: number) {
  const { field, liked, offline, search } = trackQuery;
  return field === "order" && !liked && !offline && !search
    ? PlayerService.LibraryFeed(id, "tracks", cursor, limit)
    : PlayerService.LibraryTrackQuery(id, trackQuery, limit, Number(cursor));
}

let playlistSeq = 0;
let librarySeq = 0;
let homeSeq = 0;
let homeLibraryId = "";
let homeLoadedId = "";
const TRACKS_PAGE_SIZE = 60;
let desiredTracksMin = 0;
let tracksMoreInFlight: Promise<void> | null = null;
const ARTISTS_PAGE_SIZE = 60;
let artistsMoreInFlight: Promise<void> | null = null;
const ALBUMS_PAGE_SIZE = 60;
let albumsMoreInFlight: Promise<void> | null = null;
const albumCoverInFlight = new Map<string, Promise<string>>();
const playlistCoverInFlight = new Map<string, Promise<string>>();
const LIBRARY_TAB_CACHE_MAX = 16;
const LIBRARY_PLAYLISTS_CACHE_MAX = 8;
const libraryTabCache = new Map<string, Page>();
const libraryPlaylistsCache = new Map<string, Playlist[]>();

function getLRU<K, V>(map: Map<K, V>, key: K): V | undefined {
  const hit = map.get(key);
  if (hit !== undefined) {
    map.delete(key);
    map.set(key, hit);
  }
  return hit;
}

function setLRU<K, V>(map: Map<K, V>, key: K, value: V, max: number): void {
  if (map.has(key)) {
    map.delete(key);
  } else if (map.size >= max) {
    const oldest = map.keys().next().value;
    if (oldest !== undefined) {
      map.delete(oldest);
    }
  }
  map.set(key, value);
}

/** invalidateLibraryCache drops cached tab pages so the next load fetches fresh data. */
export function invalidateLibraryCache(id?: string): void {
  desiredTracksMin = 0;
  if (!id) {
    libraryTabCache.clear();
    libraryPlaylistsCache.clear();

    return;
  }
  const prefix = `${id}:`;
  for (const key of libraryTabCache.keys()) {
    if (key.startsWith(prefix)) {
      libraryTabCache.delete(key);
    }
  }
  libraryPlaylistsCache.delete(id);
}

function toTrack(t: GenTrack): Track {
  return {
    ref: t.ref,
    libraryId: t.libraryId,
    nativeId: t.nativeId,
    title: t.title,
    artist: t.artist,
    artists: t.artists?.length ? t.artists : undefined,
    album: t.album,
    albumArtist: t.albumArtist ?? "",
    durationMs: t.durationMs,
    coverId: t.coverId ?? "",
    imageUrl: t.imageUrl || undefined,
    liked: t.liked,
    cached: t.cached ?? false,
    flags: Number(t.flags ?? 0),
    trackNo: t.trackNo ?? 0,
    year: t.year ?? 0,
  };
}

function toAlbum(a: GenAlbum): Album {
  return {
    id: a.id,
    libraryId: a.libraryId,
    name: a.name,
    artist: a.artist,
    artists: a.artists?.length ? a.artists : undefined,
    coverId: a.coverId ?? "",
    imageUrl: a.imageUrl || undefined,
    songCount: a.songCount,
    durationMs: a.durationMs,
    year: a.year ?? 0,
  };
}

function toArtist(a: GenArtist): Artist {
  return {
    id: a.id,
    libraryId: a.libraryId,
    name: a.name,
    coverId: a.coverId ?? "",
    imageUrl: a.imageUrl || undefined,
    browseId: a.browseId || undefined,
    songCount: a.songCount,
    albumCount: a.albumCount,
  };
}

function toPlaylist(p: GenPlaylist): Playlist {
  return {
    id: p.id,
    libraryId: p.libraryId,
    name: p.name,
    description: p.description ?? "",
    remoteId: p.remoteId ?? "",
    sourcePath: p.sourcePath ?? "",
    watched: p.watched ?? false,
    owned: p.owned ?? true,
    virtual: p.virtual ?? false,
    trackCount: p.trackCount,
    coverId: p.coverId ?? "",
    customCover: p.customCover ?? false,
    coverIds: p.coverIds ?? [],
  };
}

function toVideo(v: GenVideo): YtmVideo {
  return {
    id: v.id,
    title: v.title,
    subtitle: v.subtitle || undefined,
    durationMs: v.durationMs,
    coverId: v.coverId || undefined,
    thumbnailUrl: v.thumbnailUrl || undefined,
    track: v.track ? toTrack(v.track) : undefined,
  };
}

function toSpeedItem(s: GenSpeedItem): SpeedItem {
  return {
    title: s.title,
    imageUrl: s.imageUrl || undefined,
    track: s.track ? toTrack(s.track) : undefined,
    playlist: s.playlist ? toPlaylist(s.playlist) : undefined,
    album: s.album ? toAlbum(s.album) : undefined,
  };
}

const shelfLayouts: Shelf["layout"][] = ["list", "grid", "hero", "grid2", "row", "speeddial"];

function toShelf(s: GenShelf): Shelf {
  return {
    id: s.id,
    title: s.title,
    subtitle: s.subtitle ?? "",
    layout: shelfLayouts.includes(s.layout as Shelf["layout"]) ? (s.layout as Shelf["layout"]) : "grid",
    kind: (s.kind || "tracks") as Shelf["kind"],
    playAll: s.playAll ?? false,
    ranked: s.ranked ?? false,
    items: (s.items ?? []).map(toTrack),
    albums: (s.albums ?? []).map(toAlbum),
    artists: (s.artists ?? []).map(toArtist),
    playlists: (s.playlists ?? []).map(toPlaylist),
    videos: (s.videos ?? []).map(toVideo),
    speedItems: (s.speedItems ?? []).map(toSpeedItem),
    cursor: s.cursor ?? "",
    total: s.total ?? 0,
  };
}

function toPage(p: GenPage): Page {
  return { shelves: (p.shelves ?? []).map(toShelf), cursor: p.cursor ?? "", directFailed: p.directFailed ?? false };
}

function toInfo(l: GenLibrary): LibraryInfo {
  return {
    id: l.id,
    kind: String(l.kind),
    name: l.name,
    description: l.description ?? "",
    root: l.root ?? "",
    roots: l.roots ?? [],
    coverId: l.coverId ?? "",
    customCover: l.customCover ?? false,
    logoCovers: l.logoCovers ?? [],
    status: String(l.status),
    message: l.message ?? "",
    capabilities: (l.capabilities ?? []).map(String),
    trackCount: l.trackCount,
  };
}

/** refreshLibraries reloads the registry and keeps the selection valid. */export async function refreshLibraries(): Promise<void> {
  try {
    const rows = (await PlayerService.Libraries()) ?? [];
    const mapped = rows.map(toInfo);
    libraries.set(mapped);
    const curr = get(libraryId);
    if (curr !== "" && mapped.some((l) => l.id === curr)) {
      setActiveLibraryId(curr);
      return;
    }
    // First launch or after removing the library the UI was on: honour the
    // persisted default (when it still exists), otherwise the first entry.
    let nextId = "";
    try {
      const st = await PlayerService.SessionState();
      nextId = (st as { defaultLibraryId?: string } | null)?.defaultLibraryId ?? "";
    } catch {
      // Best effort; the session document is a convenience.
    }
    if (nextId === "" || !mapped.some((l) => l.id === nextId)) {
      nextId = mapped[0]?.id ?? "";
    }
    setActiveLibraryId(nextId);
  } catch {
    libraries.set([]);
  }
}

/** selectLibrary switches the open library and reloads both pages. */
export async function selectLibrary(id: string): Promise<void> {
  if (get(libraryId) === id) {
    return;
  }
  closePlaylist();
  setActiveLibraryId(id);
  await Promise.all([loadHome(), loadLibrary(currentLibraryTab)]);
}

/** closePlaylist exits the dedicated playlist view without disturbing the library grid. */
export function closePlaylist(): void {
  playlistSeq++;
  activePlaylist.set(null);
  activePlaylistTracks.set([]);
  activePlaylistLoading.set(false);
  activePlaylistError.set("");
}

/** openAlbumView loads an album's metadata and tracks into the dedicated playlist/album view. */
export async function openAlbumView(album: Album): Promise<void> {
  const libId = album.libraryId || get(libraryId);
  if (libId === "" || album.name === "") {
    return;
  }

  const meta: Playlist = {
    id: album.id,
    libraryId: libId,
    name: album.name,
    description: "",
    creator: album.artist,
    trackCount: album.songCount,
    coverId: album.coverId,
    album,
  };

  const seq = ++playlistSeq;
  activePlaylist.set(meta);
  activePlaylistTracks.set([]);
  activePlaylistError.set("");
  activePlaylistLoading.set(true);

  try {
    const rows = (await PlayerService.LibraryAlbumTracks(libId, album.name, album.artist)) ?? [];
    if (seq !== playlistSeq) {
      return;
    }
    const collected = rows.map(toTrack);
    activePlaylistTracks.set(collected);
    activePlaylist.update((cur) =>
      cur && cur.id === album.id ? { ...cur, trackCount: collected.length } : cur,
    );
  } catch (err) {
    if (seq !== playlistSeq) {
      return;
    }
    activePlaylistError.set(libraryErrorText(err, "Could not load this album"));
  } finally {
    if (seq === playlistSeq) {
      activePlaylistLoading.set(false);
    }
  }
}

/** openArtistView loads a local artist's tracks into the dedicated playlist/artist view. */
export async function openArtistView(artist: Artist): Promise<void> {
  const libId = artist.libraryId || get(libraryId);
  if (libId === "" || artist.name === "") {
    return;
  }

  const meta: Playlist = {
    id: artist.id,
    libraryId: libId,
    name: artist.name,
    description: "",
    trackCount: artist.songCount,
    coverId: artist.coverId,
    artist,
  };

  const seq = ++playlistSeq;
  activePlaylist.set(meta);
  activePlaylistTracks.set([]);
  activePlaylistError.set("");
  activePlaylistLoading.set(true);

  try {
    const rows = (await PlayerService.LibraryArtistTracks(libId, artist.name)) ?? [];
    if (seq !== playlistSeq) {
      return;
    }
    const collected = rows.map(toTrack);
    activePlaylistTracks.set(collected);
    activePlaylist.update((cur) =>
      cur && cur.id === artist.id ? { ...cur, trackCount: collected.length } : cur,
    );
  } catch (err) {
    if (seq !== playlistSeq) {
      return;
    }
    activePlaylistError.set(libraryErrorText(err, "Could not load this artist"));
  } finally {
    if (seq === playlistSeq) {
      activePlaylistLoading.set(false);
    }
  }
}

/** openPlaylist loads a playlist's metadata and all of its tracks into the dedicated view. */
export async function openPlaylist(target: Playlist | string): Promise<void> {
  if (typeof target !== "string" && target.album) {
    return openAlbumView(target.album);
  }
  if (typeof target !== "string" && target.artist) {
    return openArtistView(target.artist);
  }
  const id = typeof target === "string" ? target : target.id;
  const libId = typeof target === "string" ? get(libraryId) : target.libraryId || get(libraryId);
  if (libId === "" || id === "") {
    return;
  }

  let meta: Playlist | undefined = typeof target === "string" ? undefined : target;
  if (meta === undefined) {
    const shelf = get(libraryPage).shelves.find((s) => s.kind === "playlists");
    meta = shelf?.playlists.find((p) => p.id === id);
  }
  if (meta === undefined) {
    try {
      const lists = (await PlayerService.Playlists(libId)) ?? [];
      const found = lists.find((p) => p.id === id);
      if (found) {
        meta = toPlaylist(found);
      }
    } catch {
      // Fall through to the minimal placeholder below; the feed call will report any error.
    }
  }
  if (meta === undefined) {
    meta = { id, libraryId: libId, name: "Playlist", description: "", trackCount: 0 };
  }

  const seq = ++playlistSeq;
  activePlaylist.set(meta);
  activePlaylistTracks.set([]);
  activePlaylistError.set("");
  activePlaylistLoading.set(true);

  try {
    const collected: Track[] = [];
    let cursor = "";
    // Paginate until the backend clears the cursor so large playlists load completely.
    for (;;) {
      const page = toPage(await PlayerService.LibraryFeed(libId, "playlist:" + id, cursor, 200));
      if (seq !== playlistSeq) {
        return;
      }
      const shelf = page.shelves[0];
      if (!shelf || shelf.items.length === 0) {
        break;
      }
      collected.push(...shelf.items);
      if (!shelf.cursor) {
        break;
      }
      cursor = shelf.cursor;
    }
    if (seq !== playlistSeq) {
      return;
    }
    activePlaylistTracks.set(collected);
    activePlaylist.update((cur) =>
      cur && cur.id === id ? { ...cur, trackCount: collected.length } : cur,
    );
  } catch (err) {
    if (seq !== playlistSeq) {
      return;
    }
    activePlaylistError.set(libraryErrorText(err, "Could not load this playlist"));
  } finally {
    if (seq === playlistSeq) {
      activePlaylistLoading.set(false);
    }
  }
}

async function refreshActivePlaylistSilently(target: Playlist): Promise<void> {
  const seq = playlistSeq;
  try {
    const collected: Track[] = [];
    let cursor = "";
    for (;;) {
      const page = toPage(
        await PlayerService.LibraryFeed(target.libraryId, "playlist:" + target.id, cursor, 200),
      );
      if (seq !== playlistSeq || get(activePlaylist)?.id !== target.id) {
        return;
      }
      const shelf = page.shelves[0];
      if (!shelf || shelf.items.length === 0) {
        break;
      }
      collected.push(...shelf.items);
      if (!shelf.cursor) {
        break;
      }
      cursor = shelf.cursor;
    }
    if (seq !== playlistSeq || get(activePlaylist)?.id !== target.id) {
      return;
    }
    activePlaylistTracks.set(collected);
    activePlaylist.update((cur) =>
      cur && cur.id === target.id ? { ...cur, trackCount: collected.length } : cur,
    );
  } catch {
    // Keep the currently visible playlist tracks on a transient background refresh failure.
  }
}

export async function loadHome(options: { showLoading?: boolean } = {}): Promise<void> {
  const id = get(libraryId);
  if (id === "") {
    homeSeq++;
    homeLibraryId = "";
    homeLoadedId = "";
    homePage.set({ shelves: [], cursor: "" });
    homeLoading.set(false);

    return;
  }
  homeLibraryId = id;
  const seq = ++homeSeq;
  // Spinner only on cold open or forced retry; background reloads of the
  // on-screen library stay silent.
  const showLoading = options.showLoading ?? homeLoadedId !== id;
  if (showLoading) {
    homeLoading.set(true);
  }
  try {
    const page = toPage(await PlayerService.LibraryFeed(id, "home", "", 9));
    if (seq !== homeSeq) {
      return;
    }
    homeLoadedId = id;
    homePage.set(page);
  } catch {
    if (seq !== homeSeq) {
      return;
    }
    homePage.set({ shelves: [], cursor: "" });
  } finally {
    if (seq === homeSeq) {
      homeLoading.set(false);
    }
  }
}

/** Explicit home refresh: refetches the direct feed now (YTM) or reloads the
 * catalogue home (other kinds), replacing the session-static page. */
export async function refreshHome(): Promise<void> {
  const id = get(libraryId);
  if (id === "") {
    return;
  }
  const seq = ++homeSeq;
  homeLoading.set(true);
  try {
    const raw = await PlayerService.RefreshLibraryHome(id);
    if (seq !== homeSeq) {
      return;
    }
    homeLoadedId = id;
    homePage.set(toPage(raw));
  } catch {
    if (seq !== homeSeq) {
      return;
    }
    homePage.set({ shelves: [], cursor: "" });
  } finally {
    if (seq === homeSeq) {
      homeLoading.set(false);
    }
  }
}

export async function loadLibrary(
  tab = currentLibraryTab,
  options: { force?: boolean; silent?: boolean } = {},
): Promise<void> {
  const { force = false, silent = false } = options;
  currentLibraryTab = tab;
  const id = get(libraryId);
  if (id === "") {
    librarySeq++;
    libraryPage.set({ shelves: [], cursor: "" });
    libraryPlaylists.set([]);
    libraryLoading.set(false);

    return;
  }
  // History reads play events, not shelves: there is no feed to fetch.
  if (tab === "history") {
    librarySeq++;
    libraryPage.set({ shelves: [], cursor: "" });
    libraryLoading.set(false);
    return;
  }
  const cacheKey = `${id}:${tab}`;
  if (tab !== "tracks" && trackQuery !== defaultTrackQuery) {
    trackQuery = defaultTrackQuery;
    for (const key of libraryTabCache.keys()) {
      if (key.endsWith(":tracks")) libraryTabCache.delete(key);
    }
  }
  if (!force) {
    const cachedPage = getLRU(libraryTabCache, cacheKey);
    const cachedLists = getLRU(libraryPlaylistsCache, id);
    if (cachedPage !== undefined && cachedLists !== undefined) {
      librarySeq++;
      libraryPage.set(cachedPage);
      libraryPlaylists.set(cachedLists);
      libraryLoading.set(false);

      return;
    }
  }
  const seq = ++librarySeq;
  if (!silent) {
    libraryLoading.set(true);
  }
  try {
    const currentTracks = tab === "tracks" && silent
      ? get(libraryPage).shelves.find((shelf) => shelf.kind === "tracks")?.items.length ?? 0
      : 0;
    const [page, lists] = await Promise.all([
      currentTracks > TRACKS_PAGE_SIZE
        ? PlayerService.LibraryTrackQuery(id, trackQuery, currentTracks, 0)
        : tab === "tracks"
          ? trackPage(id, "", 60)
          : PlayerService.LibraryFeed(id, tab, "", 60),
      PlayerService.Playlists(id).catch(() => []),
    ]);
    const mappedPage = toPage(page);
    const mappedLists = (lists ?? []).map(toPlaylist);
    setLRU(libraryTabCache, cacheKey, mappedPage, LIBRARY_TAB_CACHE_MAX);
    setLRU(libraryPlaylistsCache, id, mappedLists, LIBRARY_PLAYLISTS_CACHE_MAX);
    if (seq !== librarySeq) {
      return;
    }
    libraryPage.set(mappedPage);
    libraryPlaylists.set(mappedLists);
  } catch {
    if (seq !== librarySeq) {
      return;
    }
    libraryPage.set({ shelves: [], cursor: "" });
    libraryPlaylists.set([]);
  } finally {
    if (seq === librarySeq) {
      libraryLoading.set(false);
    }
  }
}

function trackRowKey(track: Track): string {
  return `${track.libraryId}\0${track.nativeId}\0${track.ref}`;
}

function patchPageTracksLiked(page: Page, refs: Set<string>, liked: boolean): Page {
  let changed = false;
  const shelves = page.shelves.map((shelf) => {
    if (shelf.items.length === 0) {
      return shelf;
    }
    let shelfChanged = false;
    const items = shelf.items.map((row) => {
      if (!refs.has(row.ref) || row.liked === liked) {
        return row;
      }
      shelfChanged = true;
      return { ...row, liked };
    });
    if (!shelfChanged) {
      return shelf;
    }
    changed = true;
    return { ...shelf, items };
  });
  return changed ? { ...page, shelves } : page;
}

/**
 * Fetches subsequent slices of the active library's Tracks tab without
 * pre-loading the entire catalogue when the tab first opens.
 */
export async function loadMoreLibraryTracks(minLoaded = 0): Promise<void> {
  const id = get(libraryId);
  if (id === "" || currentLibraryTab !== "tracks") {
    return;
  }
  const initialShelf = get(libraryPage).shelves.find((s) => s.kind === "tracks");
  if (!initialShelf || !initialShelf.cursor) {
    return;
  }

  desiredTracksMin = Math.max(
    desiredTracksMin,
    initialShelf.items.length + TRACKS_PAGE_SIZE,
    minLoaded,
  );
  if (tracksMoreInFlight) {
    return tracksMoreInFlight;
  }

  const startSeq = librarySeq;
  const startLibId = id;

  let task: Promise<void> | null = null;
  task = (async () => {
    try {
      while (
        startSeq === librarySeq &&
        get(libraryId) === startLibId &&
        currentLibraryTab === "tracks"
      ) {
        const curPage = get(libraryPage);
        const curShelf = curPage.shelves.find((s) => s.kind === "tracks");
        const cursor = curShelf?.cursor ?? "";
        if (!curShelf || cursor === "" || curShelf.items.length >= desiredTracksMin) {
          break;
        }

        const remainingNeeded = desiredTracksMin - curShelf.items.length;
        const pageLimit = Math.min(200, Math.max(TRACKS_PAGE_SIZE, remainingNeeded));
        const nextPage = toPage(
          await trackPage(startLibId, cursor, pageLimit),
        );
        if (
          startSeq !== librarySeq ||
          get(libraryId) !== startLibId ||
          currentLibraryTab !== "tracks"
        ) {
          break;
        }

        const latestPage = get(libraryPage);
        const latestShelf = latestPage.shelves.find((s) => s.kind === "tracks");
        if (!latestShelf || latestShelf.cursor !== cursor) {
          break;
        }

        const nextShelf =
          nextPage.shelves.find((s) => s.kind === "tracks") ?? nextPage.shelves[0];
        if (!nextShelf || nextShelf.items.length === 0) {
          const finishedPage: Page = {
            ...latestPage,
            shelves: latestPage.shelves.map((s) =>
              s.kind === "tracks" ? { ...s, cursor: "" } : s,
            ),
          };
          libraryPage.set(finishedPage);
          setLRU(libraryTabCache, `${startLibId}:tracks`, finishedPage, LIBRARY_TAB_CACHE_MAX);
          break;
        }

        const seen = new Set(latestShelf.items.map(trackRowKey));
        const appended: Track[] = [];
        for (const item of nextShelf.items) {
          const key = trackRowKey(item);
          if (!seen.has(key)) {
            seen.add(key);
            appended.push(item);
          }
        }

        const merged =
          appended.length > 0 ? [...latestShelf.items, ...appended] : latestShelf.items;
        const nextCursor =
          nextShelf.cursor && nextShelf.cursor !== cursor ? nextShelf.cursor : "";
        const nextTotal = Math.max(
          merged.length,
          nextShelf.total ?? latestShelf.total ?? merged.length,
        );

        const updatedPage: Page = {
          ...latestPage,
          shelves: latestPage.shelves.map((s) =>
            s.kind === "tracks"
              ? { ...s, items: merged, cursor: nextCursor, total: nextTotal }
              : s,
          ),
        };
        libraryPage.set(updatedPage);
        setLRU(libraryTabCache, `${startLibId}:tracks`, updatedPage, LIBRARY_TAB_CACHE_MAX);

        if (nextCursor === "" || appended.length === 0) {
          break;
        }
      }
    } catch {
      // Transient fetch failures leave the currently loaded slice intact so the next scroll can retry.
    } finally {
      if (tracksMoreInFlight === task) {
        tracksMoreInFlight = null;
        desiredTracksMin = 0;
      }
    }
  })();

  tracksMoreInFlight = task;
  return task;
}

/**
 * Fetches the next slice of the active library's Artists tab. One page at a
 * time, appended in place, so opening the tab never loads the whole roster.
 */
export async function loadMoreLibraryArtists(): Promise<void> {
  const id = get(libraryId);
  if (id === "" || currentLibraryTab !== "artists") {
    return;
  }
  const initialShelf = get(libraryPage).shelves.find((s) => s.kind === "artists");
  if (!initialShelf || !initialShelf.cursor) {
    return;
  }
  if (artistsMoreInFlight) {
    return artistsMoreInFlight;
  }

  const startSeq = librarySeq;
  const startLibId = id;
  const cursor = initialShelf.cursor;

  let task: Promise<void> | null = null;
  task = (async () => {
    try {
      const nextPage = toPage(
        await PlayerService.LibraryFeed(startLibId, "artists", cursor, ARTISTS_PAGE_SIZE),
      );
      if (startSeq !== librarySeq || get(libraryId) !== startLibId || currentLibraryTab !== "artists") {
        return;
      }
      const latestPage = get(libraryPage);
      const latestShelf = latestPage.shelves.find((s) => s.kind === "artists");
      if (!latestShelf || latestShelf.cursor !== cursor) {
        return;
      }
      const nextShelf = nextPage.shelves.find((s) => s.kind === "artists") ?? nextPage.shelves[0];
      if (!nextShelf || nextShelf.artists.length === 0) {
        const finishedPage: Page = {
          ...latestPage,
          shelves: latestPage.shelves.map((s) =>
            s.kind === "artists" ? { ...s, cursor: "" } : s,
          ),
        };
        libraryPage.set(finishedPage);
        setLRU(libraryTabCache, `${startLibId}:artists`, finishedPage, LIBRARY_TAB_CACHE_MAX);

        return;
      }
      const seen = new Set(latestShelf.artists.map((a) => a.id));
      const appended = nextShelf.artists.filter((a) => !seen.has(a.id));
      const merged = appended.length > 0 ? [...latestShelf.artists, ...appended] : latestShelf.artists;
      const nextCursor =
        nextShelf.cursor && nextShelf.cursor !== cursor ? nextShelf.cursor : "";
      const nextTotal = Math.max(merged.length, nextShelf.total ?? latestShelf.total ?? merged.length);
      const updatedPage: Page = {
        ...latestPage,
        shelves: latestPage.shelves.map((s) =>
          s.kind === "artists" ? { ...s, artists: merged, cursor: nextCursor, total: nextTotal } : s,
        ),
      };
      libraryPage.set(updatedPage);
      setLRU(libraryTabCache, `${startLibId}:artists`, updatedPage, LIBRARY_TAB_CACHE_MAX);
    } catch {
      // Transient fetch failures leave the currently loaded slice intact so the next scroll can retry.
    } finally {
      if (artistsMoreInFlight === task) {
        artistsMoreInFlight = null;
      }
    }
  })();

  artistsMoreInFlight = task;
  return task;
}

/**
 * Fetches the next slice of the Albums tab, appended in place, so opening the
 * tab never loads the whole catalogue.
 */
export async function loadMoreLibraryAlbums(): Promise<void> {
  const id = get(libraryId);
  if (id === "" || currentLibraryTab !== "albums") {
    return;
  }
  const initialShelf = get(libraryPage).shelves.find((s) => s.kind === "albums");
  if (!initialShelf || !initialShelf.cursor) {
    return;
  }
  if (albumsMoreInFlight) {
    return albumsMoreInFlight;
  }

  const startSeq = librarySeq;
  const startLibId = id;
  const cursor = initialShelf.cursor;

  let task: Promise<void> | null = null;
  task = (async () => {
    try {
      const nextPage = toPage(
        await PlayerService.LibraryFeed(startLibId, "albums", cursor, ALBUMS_PAGE_SIZE),
      );
      if (startSeq !== librarySeq || get(libraryId) !== startLibId || currentLibraryTab !== "albums") {
        return;
      }
      const latestPage = get(libraryPage);
      const latestShelf = latestPage.shelves.find((s) => s.kind === "albums");
      if (!latestShelf || latestShelf.cursor !== cursor) {
        return;
      }
      const nextShelf = nextPage.shelves.find((s) => s.kind === "albums") ?? nextPage.shelves[0];
      if (!nextShelf || nextShelf.albums.length === 0) {
        const finishedPage: Page = {
          ...latestPage,
          shelves: latestPage.shelves.map((s) =>
            s.kind === "albums" ? { ...s, cursor: "" } : s,
          ),
        };
        libraryPage.set(finishedPage);
        setLRU(libraryTabCache, `${startLibId}:albums`, finishedPage, LIBRARY_TAB_CACHE_MAX);

        return;
      }
      const seen = new Set(latestShelf.albums.map((a) => a.id));
      const appended = nextShelf.albums.filter((a) => !seen.has(a.id));
      const merged = appended.length > 0 ? [...latestShelf.albums, ...appended] : latestShelf.albums;
      const nextCursor =
        nextShelf.cursor && nextShelf.cursor !== cursor ? nextShelf.cursor : "";
      const nextTotal = Math.max(merged.length, nextShelf.total ?? latestShelf.total ?? merged.length);
      const updatedPage: Page = {
        ...latestPage,
        shelves: latestPage.shelves.map((s) =>
          s.kind === "albums" ? { ...s, albums: merged, cursor: nextCursor, total: nextTotal } : s,
        ),
      };
      libraryPage.set(updatedPage);
      setLRU(libraryTabCache, `${startLibId}:albums`, updatedPage, LIBRARY_TAB_CACHE_MAX);
    } catch {
      // Transient fetch failures leave the currently loaded slice intact so the next scroll can retry.
    } finally {
      if (albumsMoreInFlight === task) {
        albumsMoreInFlight = null;
      }
    }
  })();

  albumsMoreInFlight = task;
  return task;
}

/**
 * Resolves a visible album's missing cover server-side. Concurrent calls share
 * one request, and the server caches only successes, so a remount retries a miss.
 */
export function ensureAlbumCover(
  album: Pick<Album, "libraryId" | "name" | "artist" | "coverId" | "imageUrl">,
): Promise<string> {
  if (album.coverId) {
    return Promise.resolve(album.coverId);
  }
  const key = `${album.libraryId}\0${album.name}\0${album.artist}`;
  const existing = albumCoverInFlight.get(key);
  if (existing) {
    return existing;
  }
  let task: Promise<string> | null = null;
  task = (async () => {
    try {
      return (
        (await PlayerService.EnsureAlbumCover(
          album.libraryId,
          album.name,
          album.artist,
          album.imageUrl ?? "",
        )) || ""
      );
    } catch {
      return "";
    } finally {
      if (albumCoverInFlight.get(key) === task) {
        albumCoverInFlight.delete(key);
      }
    }
  })();
  albumCoverInFlight.set(key, task);

  return task;
}

/**
 * Resolves a visible playlist's missing cover server-side. Concurrent calls share
 * one request, and the server caches only successes, so a remount retries a miss.
 */
export function ensurePlaylistCover(
  list: Pick<Playlist, "id" | "libraryId" | "coverId">,
): Promise<string> {
  if (list.coverId) {
    return Promise.resolve(list.coverId);
  }
  const key = `${list.libraryId}\0${list.id}`;
  const existing = playlistCoverInFlight.get(key);
  if (existing) {
    return existing;
  }
  let task: Promise<string> | null = null;
  task = (async () => {
    try {
      return (await PlayerService.EnsurePlaylistCover(list.libraryId, list.id)) || "";
    } catch {
      return "";
    } finally {
      if (playlistCoverInFlight.get(key) === task) {
        playlistCoverInFlight.delete(key);
      }
    }
  })();
  playlistCoverInFlight.set(key, task);

  return task;
}

let searchLibrarySeq = 0;

export async function searchLibrary(query: string): Promise<void> {
  const id = get(libraryId);
  const q = query.trim();
  const seq = ++searchLibrarySeq;
  if (id === "" || q === "") {
    searchLibraryLoading.set(false);
    searchPage.set({ shelves: [], cursor: "" });

    return;
  }
  searchLibraryLoading.set(true);
  try {
    const page = toPage(await PlayerService.LibrarySearch(id, q, 40));
    if (seq !== searchLibrarySeq || get(libraryId) !== id) {
      return;
    }
    searchPage.set(page);
  } catch {
    if (seq === searchLibrarySeq) {
      searchPage.set({ shelves: [], cursor: "" });
    }
  } finally {
    if (seq === searchLibrarySeq) {
      searchLibraryLoading.set(false);
    }
  }
}

/**
 * Loads one page of recorded plays for a library, newest first. The
 * Library History tab pages through these slices as it scrolls.
 */
export async function loadHistoryPage(libraryID: string, limit = 60, offset = 0): Promise<HistoryResult> {
  const res = await PlayerService.History(libraryID, limit, offset);
  return {
    entries: (res?.entries ?? []).map((e) => ({ ...e })),
    total: res?.total ?? 0,
  };
}

/** historyEntryToTrack converts one recorded play back to a playable track. */
export function historyEntryToTrack(entry: HistoryEntry): Track {
  const lastColon = entry.ref.lastIndexOf(":");
  return {
    ref: entry.ref,
    libraryId: entry.libraryId,
    nativeId:
      entry.ref.startsWith("ytm:") && lastColon > 0 ? entry.ref.slice(lastColon + 1) : entry.ref,
    title: entry.title,
    artist: entry.artist,
    album: entry.album,
    durationMs: entry.durationMs,
    coverId: entry.coverId,
    imageUrl: entry.imageUrl ?? "",
    liked: false,
    flags: 1,
    trackNo: 0,
  };
}

/** Imports upstream YouTube Music history for every signed-in library. The
 *  server throttles repeats, so calling this on every History open is cheap. */
export async function syncHistoryImport(): Promise<void> {
  await PlayerService.SyncHistory();
}

/** Deletes play events by id, removing imported ones upstream when sharing is on. */
export async function deleteHistoryEntries(ids: number[]): Promise<void> {
  await PlayerService.DeleteHistory(ids);
}

/**
 * Searches tracks inside a single library for the Tracks tab filter without
 * altering the global searchPage store.
 */
export async function searchLibraryTracks(
  targetLibraryId: string,
  query: string,
  limit = 200,
): Promise<Track[]> {
  const id = targetLibraryId || get(libraryId);
  const trimmed = query.trim();
  if (id === "" || trimmed === "") {
    return [];
  }
  try {
    const page = toPage(await PlayerService.LibrarySearch(id, trimmed, limit));
    return page.shelves.flatMap((shelf) => shelf.items);
  } catch {
    return [];
  }
}

/** libraryErrorText unwraps the message a library binding rejects with. The
 *  binding rejects with a plain string, so both shapes are read, and the
 *  "library:" / "ytm:" prefix is the package's, not the user's. */
function libraryErrorText(err: unknown, fallback = "Could not add that folder"): string {
  const raw =
    typeof err === "string" ? err : err instanceof Error ? err.message : "";
  const text = raw.replace(/^(?:library|ytm):\s*/, "").trim();
  if (text === "") {
    return fallback;
  }

  return text.charAt(0).toUpperCase() + text.slice(1);
}

/** addLibrary opens the folder picker and imports the chosen folder into the
 *  active library as a watched root and folder playlist. */
export async function addLibrary(): Promise<LibraryInfo | null> {
  try {
    let target = get(libraryId);
    if (target === "") {
      await refreshLibraries();
      target = get(libraryId);
      if (target === "") {
        showToast({
          key: "library-import",
          kind: "message",
          label: "Create a library before importing.",
          icon: WarningCircle,
        });

        return null;
      }
    }
    const path = await PlayerService.PickLibraryFolder();
    if (!path) {
      return null;
    }
    const info = toInfo(await PlayerService.ImportFolder(target, path));
    invalidateLibraryCache(info.id);
    await refreshLibraries();
    setActiveLibraryId(info.id);
    await Promise.all([loadHome(), loadLibrary(currentLibraryTab, { force: true })]);

    return info;
  } catch (err) {
    showToast({
      key: "library-import",
      kind: "message",
      label: libraryErrorText(err),
      icon: WarningCircle,
    });

    return null;
  }
}

/** createLibrary creates a new virtual local library and switches to it. */
export async function createLibrary(
  name: string,
  description: string,
): Promise<{ info: LibraryInfo | null; error: string }> {
  try {
    const info = toInfo(await PlayerService.CreateLibrary(name, description));
    invalidateLibraryCache(info.id);
    await refreshLibraries();
    closePlaylist();
    setActiveLibraryId(info.id);
    await Promise.all([loadHome(), loadLibrary("all", { force: true })]);

    return { info, error: "" };
  } catch (err) {
    return { info: null, error: libraryErrorText(err, "Could not create that library") };
  }
}

/** updateLibrary saves a new name and optional description for a library. */
export async function updateLibrary(
  id: string,
  name: string,
  description: string,
): Promise<{ info: LibraryInfo | null; error: string }> {
  try {
    const info = toInfo(await PlayerService.UpdateLibrary(id, name, description));
    await refreshLibraries();

    return { info, error: "" };
  } catch (err) {
    return { info: null, error: libraryErrorText(err, "Could not update that library") };
  }
}

export async function testNavidromeConnection(
  serverUrl: string,
  username: string,
  password: string,
): Promise<string> {
  try {
    await PlayerService.TestNavidromeConnection(serverUrl, username, password);
    return "";
  } catch (err) {
    return libraryErrorText(err, "Could not connect to Navidrome server");
  }
}

export async function getNavidromeConfig(id: string): Promise<NavidromeConfigInfo> {
  return await PlayerService.GetNavidromeConfig(id);
}

export async function addNavidromeLibrary(
  name: string,
  description: string,
  serverUrl: string,
  username: string,
  password: string,
): Promise<{ info: LibraryInfo | null; error: string }> {
  try {
    const info = toInfo(
      await PlayerService.AddNavidromeLibrary(name, description, serverUrl, username, password),
    );
    invalidateLibraryCache(info.id);
    await refreshLibraries();
    closePlaylist();
    setActiveLibraryId(info.id);
    await Promise.all([loadHome(), loadLibrary("all", { force: true })]);

    return { info, error: "" };
  } catch (err) {
    return { info: null, error: libraryErrorText(err, "Could not add Navidrome library") };
  }
}

export async function updateNavidromeLibrary(
  id: string,
  name: string,
  description: string,
  serverUrl: string,
  username: string,
  password: string,
): Promise<{ info: LibraryInfo | null; error: string }> {
  try {
    const info = toInfo(
      await PlayerService.UpdateNavidromeLibrary(id, name, description, serverUrl, username, password),
    );
    invalidateLibraryCache(info.id);
    await refreshLibraries();
    await Promise.all([loadHome(), loadLibrary("all", { force: true })]);

    return { info, error: "" };
  } catch (err) {
    return { info: null, error: libraryErrorText(err, "Could not update Navidrome library") };
  }
}

/** importYTM copies a YouTube Music hit into the open library: one track for a
 *  song, its tracks for an album, a playlist row with its entries for a
 *  playlist. The feeds reload before the palette closes, so the rows are on
 *  screen by the time it is gone. A failure keeps the palette open and says
 *  why; the hit is still there to try again. */
export async function importYTM(hit: YTMResult, targetLibraryId?: string): Promise<boolean> {
  const id = targetLibraryId || get(libraryId);
  if (id === "") {
    showToast({
      key: "library-import",
      kind: "message",
      label: "Select a library before importing.",
      icon: WarningCircle,
    });

    return false;
  }
  const isPlaylistImport = hit.kind === "Playlist";
  const actID = isPlaylistImport ? "ytm-import:" + hit.videoId.replace(/^VL/, "") : "";
  const actTitle =
    hit.title === "Add YouTube Music playlist" ? "Playlist" : hit.title.trim() || "Playlist";
  if (isPlaylistImport && actID !== "") {
    upsertActivity({
      id: actID,
      libraryId: id,
      kind: "import",
      title: actTitle,
      detail: "Starting import",
      state: "running",
    });
  }
  try {
    const res = await PlayerService.ImportYTM(id, hit);
    if (res.needsTarget) {
      importSongModal.set({ libraryId: id, hit });
      return true;
    }
    const name = get(libraries).find((l) => l.id === id)?.name ?? "the library";
    const songs = res.tracks === 1 ? "1 song" : `${res.tracks} songs`;
    showToast({
      key: "library-import",
      kind: "message",
      label: res.playlistId ? `${res.name}: ${songs}` : `${songs} added to ${name}`,
      icon: CheckCircle,
    });
    invalidateLibraryCache(id);
    const refreshes: Promise<unknown>[] = [refreshLibraries(), loadHome()];
    if (get(libraryId) === id) {
      refreshes.push(loadLibrary(currentLibraryTab, { force: true, silent: true }));
    }
    await Promise.all(refreshes);

    return true;
  } catch (err) {
    if (isPlaylistImport && actID !== "") {
      upsertActivity({
        id: actID,
        libraryId: id,
        kind: "import",
        title: actTitle,
        detail: "Uh oh, failed to import the ytm playlist. wanna try again?",
        rawError: libraryErrorText(err, "Could not import playlist"),
        state: "error",
        retryLabel: "again",
        onRetry: () => {
          void importYTM(hit, id);
        },
      });
      return false;
    }
    showToast({
      key: "library-import",
      kind: "message",
      label: libraryErrorText(err, "Could not import that track"),
      icon: WarningCircle,
    });

    return false;
  }
}

export async function ytmAddTargets(libId: string, videoId: string): Promise<YTMAddTarget[]> {
  return (await PlayerService.YTMAddTargets(libId, videoId)) ?? [];
}

export async function importYTMSong(
  libId: string,
  hit: YTMResult,
  target: Partial<YTMSongTarget>,
): Promise<YTMImport> {
  const res = await PlayerService.ImportYTMSong(libId, hit, {
    liked: target.liked ?? false,
    playlistId: target.playlistId ?? "",
    newPlaylist: target.newPlaylist ?? "",
    privacy: target.privacy ?? "",
    allowDuplicate: target.allowDuplicate ?? false,
  });
  if (res.duplicate) {
    return res;
  }
  const songs = res.tracks === 1 ? "1 song" : `${res.tracks} songs`;
  showToast({
    key: "library-import",
    kind: "message",
    label: target.liked ? "Saved to Liked Music" : `${res.name}: ${songs}`,
    icon: CheckCircle,
  });
  invalidateLibraryCache(libId);
  const open = get(activePlaylist);
  const refreshes: Promise<unknown>[] = [
    refreshLibraries(),
    loadHome(),
    loadLibrary(currentLibraryTab, { force: true }),
  ];
  if (
    open &&
    ((res.playlistId && open.id === res.playlistId) ||
      (target.liked && (open.remoteId === "LM" || open.remoteId === "VLLM")))
  ) {
    refreshes.push(openPlaylist(open));
  }
  await Promise.all(refreshes);
  return res;
}

export async function removeLibrary(id: string): Promise<void> {
  try {
    await PlayerService.RemoveLibrary(id);
    sessionState.update((s) => ({
      ...s,
      pins: (s.pins ?? []).filter((p) => p.libraryId !== id),
    }));
  } finally {
    invalidateLibraryCache(id);
    if (get(libraryId) === id) {
      closePlaylist();
    }
    await refreshLibraries();
    await Promise.all([loadHome(), loadLibrary(currentLibraryTab, { force: true })]);
  }
}

export async function rescanLibrary(id = get(libraryId)): Promise<boolean> {
  if (id === "") {
    return false;
  }
  try {
    await PlayerService.RescanLibrary(id);
    return true;
  } catch (err) {
    showToast({
      key: "library-refresh",
      kind: "message",
      label: libraryErrorText(err, "Could not refresh library"),
      icon: WarningCircle,
    });
    return false;
  }
}

/** playTrack starts or queues one catalogue row according to YTM track preference. */
export async function playTrack(track: Track): Promise<void> {
  if (track.ref === "") {
    return;
  }
  const action = track.ref.startsWith("ytm:")
    ? get(appSettings).general.ytmTrackAction || "play"
    : "clear";
  if (action === "next") {
    await queueNext([track.ref]);
    return;
  }
  try {
    if (action === "play") {
      await PlayerService.QueueAndPlayRefs([track.ref]);
    } else {
      await PlayerService.PlayRefs([track.ref]);
    }
  } catch {
    // Surfaced by the snapshot error line.
  }
}

export async function albumRefs(album: Album): Promise<string[]> {
  // Browse (MPRE) album ids go through the YTM playlist loader. Catalogue
  // albums carry a name key and use the DB lookup below.
  if (album.libraryId === "ytm" || album.id.startsWith("MPRE")) {
    if (album.id === "") {
      return [];
    }
    try {
      const rows = (await PlayerService.YTMPlaylistTracks(album.id)) ?? [];

      return rows.map((r) => r.ref).filter((r) => r !== "");
    } catch {
      return [];
    }
  }
  const id = album.libraryId || get(libraryId);
  if (id === "") {
    return [];
  }
  try {
    const tracks = (await PlayerService.LibraryAlbumTracks(id, album.name, album.artist)) ?? [];

    return tracks.map((t) => t.ref).filter((r) => r !== "");
  } catch {
    // Surfaced by the snapshot error line.
    return [];
  }
}

export async function playRefs(refs: string[]): Promise<void> {
  if (refs.length === 0) {
    return;
  }
  try {
    await PlayerService.PlayRefs(refs);
  } catch {
    // Surfaced by the snapshot error line.
  }
}

/** playAlbum starts an album in track order. */
export async function playAlbum(album: Album): Promise<void> {
  const refs = await albumRefs(album);
  await playRefs(refs);
}

/** playlistRefs collects playable track refs for a playlist in order. */
export async function playlistRefs(list: Playlist): Promise<string[]> {
  const id = list.libraryId || get(libraryId);
  if (id === "" || list.id === "") {
    return [];
  }
  try {
    const refs: string[] = [];
    let cursor = "";
    for (;;) {
      const page = toPage(await PlayerService.LibraryFeed(id, "playlist:" + list.id, cursor, 200));
      const shelf = page.shelves[0];
      if (!shelf || shelf.items.length === 0) {
        break;
      }
      for (const t of shelf.items) {
        if (t.ref !== "") {
          refs.push(t.ref);
        }
      }
      if (!shelf.cursor) {
        break;
      }
      cursor = shelf.cursor;
    }

    return refs;
  } catch {
    return [];
  }
}

/** playPlaylist starts a playlist in track order. */
export async function playPlaylist(list: Playlist): Promise<void> {
  const refs = await playlistRefs(list);
  await playRefs(refs);
}

export async function toggleLike(track: Track): Promise<void> {
  const id = get(libraryId);
  if (id === "" || track.ref === "") {
    return;
  }
  try {
    await PlayerService.SetLiked(id, track.ref, !track.liked);
    invalidateLibraryCache(id);
    await Promise.all([loadHome(), loadLibrary(currentLibraryTab, { force: true, silent: true })]);
  } catch {
    // The row keeps its old state; a failed write is the honest result.
  }
}

export async function queueNext(refs: string[]): Promise<void> {
  const usable = refs.filter((r) => r !== "");
  if (usable.length === 0) {
    return;
  }
  try {
    await PlayerService.QueueRefsNext(usable);
  } catch {
    // Surfaced by the snapshot error line.
  }
}

export async function queueLast(refs: string[]): Promise<void> {
  const usable = refs.filter((r) => r !== "");
  if (usable.length === 0) {
    return;
  }
  try {
    await PlayerService.QueueRefsLast(usable);
  } catch {
    // Surfaced by the snapshot error line.
  }
}

/** Appends refs to the queue end and jumps to the first appended track. */
export async function queueAndPlayLast(refs: string[]): Promise<void> {
  const usable = refs.filter((r) => r !== "");
  if (usable.length === 0) {
    return;
  }
  try {
    const at = get(player).queue?.length ?? 0;
    await PlayerService.QueueRefsLast(usable);
    await PlayerService.PlayIndex(at);
  } catch {
    // Surfaced by the snapshot error line.
  }
}

export type ShelfQueueAction = "next" | "queue" | "clear";

/** Runs one whole-shelf queue action: insert-after-current, append-and-jump, or replace-and-play. */
export async function playTracksAction(refs: string[], action: ShelfQueueAction): Promise<void> {
  const usable = refs.filter((r) => r !== "");
  if (usable.length === 0) {
    return;
  }
  if (action === "next") {
    await queueNext(usable);
  } else if (action === "queue") {
    await queueAndPlayLast(usable);
  } else {
    try {
      await PlayerService.PlayRefs(usable);
    } catch {
      // Surfaced by the snapshot error line.
    }
  }
}

/** The shelf default action: the configured YTM track preference for YTM refs, replace-and-play otherwise. */
export function defaultShelfAction(refs: string[]): ShelfQueueAction {
  const firstYtm = refs.find((r) => r.startsWith("ytm:"));
  if (firstYtm === undefined) {
    return "clear";
  }
  const setting = get(appSettings).general.ytmTrackAction || "play";
  return setting === "next" ? "next" : setting === "clear" ? "clear" : "queue";
}

function patchLikes(refs: Set<string>, liked: boolean, ids: Set<string>) {
  activePlaylistTracks.update((rows) =>
    rows.map((row) => (refs.has(row.ref) ? { ...row, liked } : row)),
  );
  libraryPage.update(page => patchPageTracksLiked(page, refs, liked));
  searchPage.update(page => patchPageTracksLiked(page, refs, liked));
  for (const id of ids) {
    const key = `${id}:tracks`;
    const cached = libraryTabCache.get(key);
    if (cached) libraryTabCache.set(key, patchPageTracksLiked(cached, refs, liked));
  }
}

async function refreshLikes(ids: Set<string>) {
  const active = get(libraryId);
  for (const id of ids) {
    if (currentLibraryTab === "tracks" && active === id) {
      const prefix = `${id}:`;
      for (const key of libraryTabCache.keys()) {
        if (key.startsWith(prefix) && key !== `${id}:tracks`) {
          libraryTabCache.delete(key);
        }
      }
    } else {
      invalidateLibraryCache(id);
    }
  }
  if (!ids.has(active)) return;
  // Keep all pages already loaded in Tracks.
  if (currentLibraryTab === "tracks") return loadHome();
  await Promise.all([loadHome(), loadLibrary(currentLibraryTab, { force: true, silent: true })]);
}

export async function setLikedBatch(tracks: Track[], liked: boolean): Promise<number> {
  const queue = tracks.filter(t => t.ref && t.liked !== liked).map(({libraryId, ref}) => ({libraryId, ref}));
  if (!queue.length || queue.length > MAX_BATCH_LIKES) return queue.length;
  const ids = new Set(queue.map(t => t.libraryId));
  const refs = new Set(queue.map(t => t.ref));
  patchLikes(refs, liked, ids);
  let failed: Set<string>;
  try {
    failed = new Set(await PlayerService.SetLikedBatch(queue, liked) ?? []);
  } catch {
    failed = refs;
  }
  if (failed.size) patchLikes(failed, !liked, ids);
  await refreshLikes(ids);
  return failed.size;
}

/** Writes the explicit target state instead of toggling against stale store state. */
export async function setLiked(track: Track, liked: boolean): Promise<boolean> {
  if (!track.ref) return false;
  const refs = new Set([track.ref]);
  const ids = new Set([track.libraryId]);
  patchLikes(refs, liked, ids);
  try {
    await PlayerService.SetLiked(track.libraryId, track.ref, liked);
  } catch {
    patchLikes(refs, track.liked, ids);
    return false;
  }
  await refreshLikes(ids);
  return true;
}

export async function addToPlaylist(playlistID: string, refs: string[]): Promise<void> {
  const id = get(libraryId);
  if (id === "" || refs.length === 0) {
    return;
  }
  const playlistName = get(libraryPlaylists).find((p) => p.id === playlistID)?.name;
  try {
    await PlayerService.AddToPlaylist(id, playlistID, refs);
    showToast({
      key: "playlist-add",
      kind: "message",
      label: playlistName ? `Added to ${playlistName}` : "Added to playlist",
      icon: CheckCircle,
    });
    invalidateLibraryCache(id);
    const open = get(activePlaylist);
    if (open && open.id === playlistID) {
      await openPlaylist(open);
    }
    void loadLibrary(currentLibraryTab, { force: true, silent: true });
  } catch (err) {
    showToast({
      key: "playlist-add",
      kind: "message",
      label: libraryErrorText(err, "Could not add to that playlist"),
      icon: WarningCircle,
    });
  }
}

export async function removeFromPlaylist(playlist: Playlist, refs: string[]): Promise<void> {
  const id = playlist.libraryId || get(libraryId);
  if (id === "" || playlist.id === "" || refs.length === 0) {
    return;
  }
  const removeSet = new Set(refs);
  const prevTracks = get(activePlaylistTracks);
  const prevActive = get(activePlaylist);
  const prevPlaylists = get(libraryPlaylists);

  let removedCount = 0;
  if (prevActive?.id === playlist.id) {
    const nextTracks = prevTracks.filter((t) => !removeSet.has(t.ref));
    removedCount = prevTracks.length - nextTracks.length;
    activePlaylistTracks.set(nextTracks);
    activePlaylist.update((cur) =>
      cur && cur.id === playlist.id ? { ...cur, trackCount: nextTracks.length } : cur,
    );
  }
  const delta = removedCount > 0 ? removedCount : refs.length;
  libraryPlaylists.update((lists) =>
    lists.map((p) =>
      p.id === playlist.id ? { ...p, trackCount: Math.max(0, p.trackCount - delta) } : p,
    ),
  );

  try {
    await PlayerService.RemoveFromPlaylist(id, playlist.id, refs);
    invalidateLibraryCache(id);
    void Promise.all([loadHome(), loadLibrary(currentLibraryTab, { force: true, silent: true })]);
  } catch (err) {
    activePlaylistTracks.set(prevTracks);
    activePlaylist.set(prevActive);
    libraryPlaylists.set(prevPlaylists);
    showToast({
      key: "playlist-remove",
      kind: "message",
      label: libraryErrorText(err, "Could not remove from that playlist"),
      icon: WarningCircle,
    });
  }
}

export async function createPlaylistAndAdd(
  name: string,
  refs: string[],
  privacy = "",
): Promise<Playlist | null> {
  const id = get(libraryId);
  const trimmed = name.trim();
  if (id === "" || trimmed === "") {
    return null;
  }
  try {
    const created = toPlaylist(await PlayerService.CreatePlaylist(id, trimmed, privacy));
    if (refs.length > 0 && created.id !== "") {
      await PlayerService.AddToPlaylist(id, created.id, refs);
    }
    invalidateLibraryCache(id);
    await Promise.all([loadHome(), loadLibrary(currentLibraryTab, { force: true, silent: true })]);

    return created;
  } catch (err) {
    showToast({
      key: "playlist-create",
      kind: "message",
      label: libraryErrorText(err, "Could not create that playlist"),
      icon: WarningCircle,
    });

    return null;
  }
}

export async function setPlaylistWatched(
  libraryID: string,
  playlistID: string,
  watched: boolean,
): Promise<void> {
  try {
    const updated = toPlaylist(
      await PlayerService.SetPlaylistWatched(libraryID, playlistID, watched),
    );
    libraryPlaylists.update((lists) =>
      lists.map((p) => (p.id === updated.id ? { ...p, ...updated } : p)),
    );
    activePlaylist.update((cur) =>
      cur && cur.id === updated.id ? { ...cur, ...updated } : cur,
    );
    invalidateLibraryCache(libraryID);
    await Promise.all([
      refreshLibraries(),
      loadLibrary(currentLibraryTab, { force: true, silent: true }),
    ]);
  } catch (err) {
    showToast({
      key: "playlist-watch",
      kind: "message",
      label: libraryErrorText(err, "Could not update playlist watch setting"),
      icon: WarningCircle,
    });
  }
}

export async function renamePlaylist(playlistID: string, name: string): Promise<void> {
  const id = get(libraryId);
  const trimmed = name.trim();
  if (id === "" || trimmed === "") {
    return;
  }
  try {
    await PlayerService.RenamePlaylist(id, playlistID, trimmed);
    activePlaylist.update((cur) =>
      cur && cur.id === playlistID ? { ...cur, name: trimmed } : cur,
    );
    invalidateLibraryCache(id);
    await Promise.all([loadHome(), loadLibrary(currentLibraryTab, { force: true, silent: true })]);
  } catch (err) {
    showToast({
      key: "playlist-rename",
      kind: "message",
      label: libraryErrorText(err, "Could not rename that playlist"),
      icon: WarningCircle,
    });
  }
}

export async function deletePlaylist(playlistID: string): Promise<void> {
  const id = get(libraryId);
  if (id === "") {
    return;
  }
  const prevPage = get(libraryPage);
  const prevPlaylists = get(libraryPlaylists);
  const wasOpen = get(activePlaylist)?.id === playlistID;
  const prevActive = wasOpen ? get(activePlaylist) : null;

  libraryPage.update((page) => ({
    ...page,
    shelves: page.shelves.map((shelf) =>
      shelf.playlists
        ? { ...shelf, playlists: shelf.playlists.filter((p) => p.id !== playlistID) }
        : shelf,
    ),
  }));
  libraryPlaylists.update((lists) => lists.filter((p) => p.id !== playlistID));
  if (wasOpen) {
    closePlaylist();
  }

  try {
    await PlayerService.DeletePlaylist(id, playlistID);
    sessionState.update((s) => ({
      ...s,
      pins: (s.pins ?? []).filter(
        (p) => !(p.libraryId === id && p.kind === "playlist" && p.id === playlistID),
      ),
    }));
    invalidateLibraryCache(id);
    await Promise.all([loadHome(), loadLibrary(currentLibraryTab, { force: true, silent: true })]);
  } catch (err) {
    libraryPage.set(prevPage);
    libraryPlaylists.set(prevPlaylists);
    if (prevActive) {
      activePlaylist.set(prevActive);
    }
    showToast({
      key: "playlist-delete",
      kind: "message",
      label: libraryErrorText(err, "Could not delete that playlist"),
      icon: WarningCircle,
    });
  }
}

/** likeRef toggles the like on the playing track. */
export async function likeRef(path: string): Promise<{ ok: boolean; liked: boolean }> {
  if (path === "") {
    return { ok: false, liked: false };
  }
  try {
    const next = await PlayerService.ToggleLike(path);
    invalidateLibraryCache();
    const open = get(activePlaylist);
    const refreshes: Promise<unknown>[] = [
      loadHome(),
      loadLibrary(currentLibraryTab, { force: true, silent: true }),
    ];
    if (open && (open.remoteId === "LM" || open.remoteId === "VLLM")) {
      refreshes.push(openPlaylist(open));
    }
    void Promise.all(refreshes);

    return { ok: true, liked: next };
  } catch (err) {
    showToast({
      key: "track-like",
      kind: "message",
      label: libraryErrorText(err, "Could not update like"),
      icon: WarningCircle,
    });
    return { ok: false, liked: false };
  }
}

/** isLiked reads the like state for the dock's heart. */
export async function isLiked(path: string): Promise<boolean> {
  if (path === "") {
    return false;
  }
  try {
    return await PlayerService.Liked(path);
  } catch {
    return false;
  }
}

/** connectLibrary loads the registry, the first feed and the scan event. */
export function connectLibrary(): () => void {
  const offActivity = connectActivity();
  let cacheTimer: ReturnType<typeof setTimeout> | undefined;
  const offCache = Events.On("molo:cache", () => {
    clearTimeout(cacheTimer);
    cacheTimer = setTimeout(() => {
      for (const key of libraryTabCache.keys()) {
        if (key.endsWith(":all") || key.endsWith(":playlists")) {
          libraryTabCache.delete(key);
        }
      }
      libraryPlaylistsCache.clear();
      const id = get(libraryId);
      if (id !== "") {
        if (currentLibraryTab === "all" || currentLibraryTab === "playlists") {
          void loadLibrary(currentLibraryTab, { force: true, silent: true });
        } else if (
          currentLibraryTab === "tracks" &&
          (trackQuery.offline || trackQuery.field === "cached")
        ) {
          libraryTabCache.delete(`${id}:tracks`);
          void loadLibrary("tracks", { force: true, silent: true });
        }
      }
      const open = get(activePlaylist);
      if (open?.virtual) void refreshActivePlaylistSilently(open);
    }, 180);
  });
  const off = Events.On("molo:library", (ev) => {
    const p = ev.data as { libraryId: string; done: number; total: number; state: string };
    if (p.libraryId === "" && p.state === "ready") {
      invalidateLibraryCache();
      librarySyncRev.update((n) => n + 1);
      void refreshLibraries().then(() => Promise.all([loadHome(), loadLibrary(currentLibraryTab, { force: true, silent: true })]));
      return;
    }
    if (p.libraryId !== get(libraryId)) {
      if (p.state === "ready") {
        void refreshLibraries();
      }
      return;
    }
    libraryProgress.set({ done: p.done, total: p.total, state: p.state });
    if (p.state === "ready") {
      libraryProgress.set(null);
      invalidateLibraryCache(p.libraryId);
      librarySyncRev.update((n) => n + 1);
      const open = get(activePlaylist);
      if (open && open.libraryId === p.libraryId && !open.album && !open.artist) {
        void refreshActivePlaylistSilently(open);
      }
      void Promise.all([
        loadHome(),
        loadLibrary(currentLibraryTab, { force: true, silent: true }),
        refreshLibraries(),
      ]);
    }
  });

  void refreshLibraries().then(() => Promise.all([loadHome(), loadLibrary()]));

  return () => {
    off();
    offCache();
    clearTimeout(cacheTimer);
    offActivity();
  };
}

const ACCENT_CACHE_MAX = 128;
const accentCache = new Map<string, string[]>();
const accentPending = new Map<string, Promise<string[]>>();

/** cachedAccents returns previously resolved stops for coverId without an IPC call. */
export function cachedAccents(coverId: string): string[] | undefined {
  return coverId === "" ? undefined : accentCache.get(coverId);
}

/** loadAccents returns the cover's ranked accents, cached by coverId hash. */
export async function loadAccents(coverId: string): Promise<string[]> {
  if (coverId === "") {
    return [];
  }
  const hit = accentCache.get(coverId);
  if (hit) {
    return hit;
  }
  const inflight = accentPending.get(coverId);
  if (inflight) {
    return inflight;
  }

  const p = (async () => {
    try {
      const cs = (await PlayerService.CoverAccents(coverId)) ?? [];
      if (cs.length === 0) {
        return [];
      }
      const luma = (c: { r: number; g: number; b: number }) =>
        (0.2126 * c.r + 0.7152 * c.g + 0.0722 * c.b) / 255;
      const hex = (c: { r: number; g: number; b: number }) =>
        "#" +
        [c.r, c.g, c.b]
          .map((v) => Math.round(v).toString(16).padStart(2, "0"))
          .join("");
      const dark = cs[0];
      let light = dark;
      for (const c of cs.slice(1)) {
        if (Math.abs(luma(c) - luma(dark)) >= 0.15) {
          light = c;
          break;
        }
      }
      const ordered = luma(light) >= luma(dark) ? [light, dark] : [dark, light];
      const stops = ordered.map(hex);
      if (accentCache.size >= ACCENT_CACHE_MAX) {
        const oldest = accentCache.keys().next().value;
        if (oldest !== undefined) {
          accentCache.delete(oldest);
        }
      }
      accentCache.set(coverId, stops);
      return stops;
    } catch {
      return [];
    } finally {
      accentPending.delete(coverId);
    }
  })();

  accentPending.set(coverId, p);
  return p;
}

/**
 * loadLyrics reads the lyric sheet of a track: the sidecar file for a local
 * track, the catalogue sheet for a streamed one.
 *
 * An untimed sheet is rejected as no lyrics. The player follows a line by its
 * timestamp, so every line of a plain sheet would sit at the same position and
 * the column would look stuck rather than read as text.
 */
export async function loadLyrics(path: string) {
  if (path === "") {
    return null;
  }
  try {
    const doc = await PlayerService.Lyrics(path);
    return doc?.synced ? doc : null;
  } catch {
    return null;
  }
}

export const DEFAULT_LYRIC_PROVIDERS = [
  "unison",
  "betterlyrics",
  "lyricsplus",
  "petitlyrics",
  "kugou",
  "lrclib",
  "native",
] as const;

const WIDE_LYRIC_PROVIDERS = [
  "unison",
  "petitlyrics",
  "betterlyrics",
  "lyricsplus",
  "kugou",
  "lrclib",
  "native",
] as const;

const KNOWN_LYRIC_PROVIDERS = new Set<string>(DEFAULT_LYRIC_PROVIDERS);

/** resolveLyricsProviderOrder returns the synchronized provider priority order from settings. */
export function resolveLyricsProviderOrder(lyrics?: {
  providerOrder?: readonly string[] | null;
  providerPreset?: string;
}): string[] {
  const fallback =
    lyrics?.providerPreset === "wide" ? [...WIDE_LYRIC_PROVIDERS] : [...DEFAULT_LYRIC_PROVIDERS];
  const custom = lyrics?.providerOrder;
  if (!custom || custom.length === 0) {
    return fallback;
  }

  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of custom) {
    const provider = raw.toLowerCase().trim();
    if (KNOWN_LYRIC_PROVIDERS.has(provider) && !seen.has(provider)) {
      seen.add(provider);
      out.push(provider);
    }
  }
  for (const provider of fallback) {
    if (!seen.has(provider)) {
      seen.add(provider);
      out.push(provider);
    }
  }

  return out;
}

/** resolveLyricsProviderPreset resolves the displayed preset key from lyrics settings. */
export function resolveLyricsProviderPreset(lyrics?: {
  providerPreset?: string;
  providers?: Record<string, boolean | undefined> | null;
}): "wide" | "balanced" | "quality" | "custom" {
  if (lyrics?.providerPreset === "custom") {
    return "custom";
  }
  const petitLyricsOn = lyrics?.providers?.petitlyrics ?? true;
  if (!petitLyricsOn) {
    return "quality";
  }
  if (lyrics?.providerPreset === "wide") {
    return "wide";
  }

  return "balanced";
}

export interface LyricProviderProbe {
  provider: string;
  available: boolean;
  /** failed is true when the check itself timed out or errored, as opposed to a provider with no lyrics. */
  failed: boolean;
  syncType: "word" | "line" | "";
  raw: string;
  doc: Lyrics | null;
}

/** LYRIC_PROBE_TIMEOUT_MS outlasts the backend's own probe budget, so it only fires on a stalled call. */
export const LYRIC_PROBE_TIMEOUT_MS = 10_000;

const PROBE_CACHE_MAX = 64;
const probeCache = new Map<string, LyricProviderProbe>();

function emptyProbe(provider: string, failed: boolean): LyricProviderProbe {
  return { provider, available: false, failed, syncType: "", raw: "", doc: null };
}

/** peekLyricsProbe returns a remembered hit without a backend call, so a row can render ready on its first frame. */
export function peekLyricsProbe(path: string, provider: string): LyricProviderProbe | undefined {
  return probeCache.get(`${path}|${provider}`);
}

/** clearLyricsProbeCache drops frontend-cached Switch lyrics hits after clearing the lyrics cache. */
export function clearLyricsProbeCache(): void {
  probeCache.clear();
}

type RawLyricWord = {
  text?: string;
  romanized?: string;
  startMs: number;
  endMs: number;
};

type RawLyricDocument = {
  lines?: Array<{
    timeMs: number;
    text: string;
    translation?: string;
    translationLang?: string;
    romanized?: string;
    words?: RawLyricWord[] | null;
    agent?: string;
    background?: { text: string; words?: RawLyricWord[] | null } | null;
  }> | null;
  synced: boolean;
  source: string;
  provider?: string;
  language?: string;
  unison?: {
    videoId?: string;
    submitter?: string;
    submitterKey?: string;
  } | null;
};

function mapLyricWords(words: RawLyricWord[] | null | undefined) {
  return words?.map((w) => ({
    text: w.text ?? "",
    romanized: w.romanized || undefined,
    startMs: w.startMs,
    endMs: w.endMs,
  }));
}

/** mapLyricsDocument normalizes a backend lyric document into the UI Lyrics model. */
export function mapLyricsDocument(doc: RawLyricDocument | null | undefined): Lyrics | null {
  if (!doc) {
    return null;
  }

  return {
    lines: (doc.lines ?? []).map((l) => ({
      timeMs: l.timeMs,
      text: l.text,
      translation: l.translation ?? "",
      translationLang: l.translationLang || undefined,
      romanized: l.romanized || undefined,
      words: mapLyricWords(l.words),
      agent: l.agent || undefined,
      background: l.background
        ? {
            text: l.background.text,
            words: mapLyricWords(l.background.words),
          }
        : undefined,
    })),
    synced: doc.synced,
    source: doc.source,
    provider: doc.provider || undefined,
    language: doc.language || undefined,
    unison: doc.unison ?? undefined,
  };
}

/** lyricsProviderOrder returns the configured provider chain order for Switch lyrics. */
export async function lyricsProviderOrder(): Promise<string[]> {
  try {
    const order = await PlayerService.LyricsProviderOrder();
    if (order && order.length > 0) {
      return order;
    }
  } catch {
    // Fall back to default order when backend order is unavailable.
  }

  return [...DEFAULT_LYRIC_PROVIDERS];
}

/**
 * probeLyricsProvider checks a single provider's timed availability and preview
 * doc. A call that outlives timeoutMs is cancelled and reported as failed, so a
 * stalled backend never leaves a row loading. Only hits are cached: a miss or a
 * failure may be a passing network problem, so reopening retries it.
 */
export async function probeLyricsProvider(
  path: string,
  provider: string,
  timeoutMs = LYRIC_PROBE_TIMEOUT_MS,
): Promise<LyricProviderProbe> {
  if (path === "" || provider === "") {
    return emptyProbe(provider, false);
  }
  const key = `${path}|${provider}`;
  const hit = probeCache.get(key);
  if (hit) {
    return hit;
  }

  const call = PlayerService.ProbeLyricsProvider(path, provider);
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    const res = await Promise.race([
      call,
      new Promise<never>((_, reject) => {
        timer = setTimeout(() => reject(new Error("probe timed out")), timeoutMs);
      }),
    ]);
    const mapped = res.available ? mapLyricsDocument(res.doc) : null;
    const syncType = res.syncType === "word" || res.syncType === "line" ? res.syncType : "";
    const probe: LyricProviderProbe = {
      provider: res.provider || provider,
      available: Boolean(res.available && mapped?.synced),
      failed: false,
      syncType,
      raw: res.raw ?? "",
      doc: mapped?.synced ? mapped : null,
    };
    if (probe.available) {
      if (probeCache.size >= PROBE_CACHE_MAX) {
        probeCache.delete(probeCache.keys().next().value as string);
      }
      probeCache.set(key, probe);
    }

    return probe;
  } catch {
    if (typeof call.cancel === "function") {
      call.cancel();
    }

    return emptyProbe(provider, true);
  } finally {
    clearTimeout(timer);
  }
}

/** setLyricsProviderOrder persists a custom provider priority order. */
export async function setLyricsProviderOrder(order: string[]): Promise<string[]> {
  try {
    const saved = await PlayerService.SetLyricsProviderOrder(order);
    if (saved && saved.length > 0) {
      return saved;
    }
  } catch {
    // Keep caller order when persistence fails.
  }

  return [...order];
}

/** selectLyricsProvider persists a manually chosen provider sheet for path. */
export async function selectLyricsProvider(
  path: string,
  provider: string,
  raw: string,
): Promise<Lyrics | null> {
  if (path === "" || provider === "" || raw.trim() === "") {
    return null;
  }
  const doc = await PlayerService.SelectLyricsProvider(path, provider, raw);
  const mapped = mapLyricsDocument(doc);

  return mapped?.synced ? mapped : null;
}

export async function translateLyrics(path: string): Promise<Lyrics | null> {
  if (path === "") {
    return null;
  }
  const doc = await PlayerService.TranslateLyrics(path);
  return doc?.synced ? (doc as Lyrics) : null;
}
