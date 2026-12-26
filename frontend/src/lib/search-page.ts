import { get, writable } from "svelte/store";
import { PlayerService } from "../../bindings/github.com/dlcuy22/molow/backend";
import type {
  YTMSearchItem,
  YTMSearchPageResult,
} from "../../bindings/github.com/dlcuy22/molow/backend/models";
import { FLAG_PLAYABLE, type Album, type Artist, type Page, type Playlist, type Track } from "./types";
import { commands, sessionState, whenSessionStateReady } from "./store";

export type SearchFilter = "all" | "songs" | "videos" | "albums" | "artists" | "playlists";

export interface SearchFilterOption {
  id: SearchFilter;
  label: string;
}

export const YTM_SEARCH_FILTERS: readonly SearchFilterOption[] = [
  { id: "all", label: "All" },
  { id: "songs", label: "Songs" },
  { id: "videos", label: "Videos" },
  { id: "albums", label: "Albums" },
  { id: "artists", label: "Artists" },
  { id: "playlists", label: "Playlists" },
];

export const LIBRARY_SEARCH_FILTERS: readonly SearchFilterOption[] = [
  { id: "all", label: "All" },
  { id: "songs", label: "Songs" },
  { id: "albums", label: "Albums" },
  { id: "artists", label: "Artists" },
  { id: "playlists", label: "Playlists" },
];

export const SEARCH_HISTORY_MAX = 20;

export interface LibrarySearchGroups {
  tracks: Track[];
  albums: Album[];
  artists: Artist[];
  playlists: Playlist[];
}

export type LibraryMixedRow =
  | { kind: "track"; key: string; track: Track }
  | { kind: "album"; key: string; album: Album }
  | { kind: "artist"; key: string; artist: Artist }
  | { kind: "playlist"; key: string; playlist: Playlist };

export interface SearchDropdownItem {
  kind: "history" | "suggestion";
  text: string;
  historyIndex?: number;
}

export interface RecentSearchResult {
  key: string;
  source: "library" | "ytm";
  kind: "Song" | "Video" | "Album" | "Artist" | "Playlist";
  id: string;
  ref?: string;
  title: string;
  subtitle: string;
  coverId?: string;
  imageUrl?: string;
  artist?: string;
  artistId?: string;
  album?: string;
  durationMs?: number;
  year?: number;
  trackCount?: number;
  browseId?: string;
  libraryId: string;
}

const RECENT_RESULTS_PREFIX = "molow:search-recent-results:";
const RECENT_RESULTS_MAX = 8;

export function loadRecentSearchResults(libraryId: string): RecentSearchResult[] {
  if (libraryId === "" || typeof window === "undefined" || !window.localStorage) {
    return [];
  }
  try {
    const raw = window.localStorage.getItem(RECENT_RESULTS_PREFIX + libraryId);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter((r): r is RecentSearchResult => Boolean(r && typeof r.key === "string" && typeof r.title === "string"));
  } catch {
    return [];
  }
}

export function pushRecentSearchResult(
  list: readonly RecentSearchResult[],
  entry: RecentSearchResult,
  max = RECENT_RESULTS_MAX,
): RecentSearchResult[] {
  const next = [entry, ...list.filter((item) => item.key !== entry.key)];
  return next.slice(0, max);
}

export function saveRecentSearchResults(libraryId: string, entries: readonly RecentSearchResult[]): void {
  if (libraryId === "" || typeof window === "undefined" || !window.localStorage) {
    return;
  }
  try {
    if (entries.length === 0) {
      window.localStorage.removeItem(RECENT_RESULTS_PREFIX + libraryId);
    } else {
      window.localStorage.setItem(RECENT_RESULTS_PREFIX + libraryId, JSON.stringify(entries));
    }
  } catch {
    // Ignore storage quota errors.
  }
}

/**
 * Computes how many rows fit cleanly inside the remaining viewport height below
 * the search bar, bounded between minItems and maxItems so short windows never
 * clip and tall windows stay scannable.
 */
export function computeAdaptiveListLimit(
  availableHeightPx: number,
  rowHeightPx = 42,
  minItems = 3,
  maxItems = 10,
): number {
  if (!Number.isFinite(availableHeightPx) || availableHeightPx <= 0 || rowHeightPx <= 0) {
    return minItems;
  }
  const fit = Math.floor(availableHeightPx / rowHeightPx);
  return Math.max(minItems, Math.min(maxItems, fit));
}

/**
 * Combines matching per-library search history and live suggestions into one
 * ordered dropdown list capped to maxItems, deduplicating case-insensitively.
 */
export function buildSearchDropdownItems(
  query: string,
  history: readonly string[],
  suggestions: readonly string[],
  maxItems: number,
): SearchDropdownItem[] {
  const limit = Math.max(0, maxItems);
  if (limit === 0) {
    return [];
  }
  const q = query.trim().toLowerCase();
  const seen = new Set<string>();
  const out: SearchDropdownItem[] = [];

  for (let i = 0; i < history.length && out.length < limit; i++) {
    const raw = history[i]?.trim() ?? "";
    if (raw === "") continue;
    const lower = raw.toLowerCase();
    if (q !== "" && !lower.includes(q)) continue;
    if (seen.has(lower)) continue;
    seen.add(lower);
    out.push({ kind: "history", text: raw, historyIndex: i });
  }

  if (q !== "") {
    for (const raw of suggestions) {
      if (out.length >= limit) break;
      const text = raw.trim();
      if (text === "") continue;
      const lower = text.toLowerCase();
      if (seen.has(lower)) continue;
      seen.add(lower);
      out.push({ kind: "suggestion", text });
    }
  }

  return out;
}

/**
 * Splits a suggestion into a plain matched prefix and a bold completion suffix
 * (YouTube search style) when the suggestion starts with the typed query.
 */
export function splitSuggestionHighlight(
  suggestion: string,
  query: string,
): { prefix: string; rest: string } {
  const q = query.trim();
  if (q === "") {
    return { prefix: "", rest: suggestion };
  }
  if (suggestion.toLowerCase().startsWith(q.toLowerCase())) {
    return {
      prefix: suggestion.slice(0, q.length),
      rest: suggestion.slice(q.length),
    };
  }
  return { prefix: "", rest: suggestion };
}

export interface SearchViewState {
  libraryId: string;
  query: string;
  filter: SearchFilter;
  ytmResult: YTMSearchPageResult | null;
  ytmLoading: boolean;
  ytmLoadingMore: boolean;
  ytmError: string;
  suggestions: string[];
  libraryLoading: boolean;
}

const initialSearchViewState: SearchViewState = {
  libraryId: "",
  query: "",
  filter: "all",
  ytmResult: null,
  ytmLoading: false,
  ytmLoadingMore: false,
  ytmError: "",
  suggestions: [],
  libraryLoading: false,
};

export const searchViewState = writable<SearchViewState>({ ...initialSearchViewState });

/**
 * Reports whether the input looks like a direct YouTube/YouTube Music URL or
 * bare prefixed playlist/album ID. Mirrors backend parseYouTubeURL so the UI
 * skips autocomplete, filter tabs, debounce, and search history recording.
 */
export function isYouTubeUrlQuery(raw: string): boolean {
  const q = raw.trim();
  if (q === "" || /\s/.test(q)) {
    return false;
  }
  if (/^MPREb_[A-Za-z0-9_-]+$/.test(q)) {
    return true;
  }
  if (/^(?:PL|VL|OLAK5uy_)[A-Za-z0-9_-]{8,}$/.test(q)) {
    return true;
  }
  const lower = q.toLowerCase();
  if (!lower.includes("youtu.be") && !lower.includes("youtube.com")) {
    return false;
  }
  const normalized =
    lower.startsWith("http://") || lower.startsWith("https://") ? q : `https://${q}`;
  try {
    const u = new URL(normalized);
    const host = u.hostname.toLowerCase();
    if (host !== "youtu.be" && host !== "youtube.com" && !host.endsWith(".youtube.com")) {
      return false;
    }
    if (u.searchParams.get("v") || u.searchParams.get("list")) {
      return true;
    }
    const segs = u.pathname.split("/").filter(Boolean);
    if (host === "youtu.be") {
      return segs.length > 0 && /^[A-Za-z0-9_-]{11}$/.test(segs[0]);
    }
    if (segs.length >= 2) {
      if (["shorts", "live", "embed"].includes(segs[0])) {
        return /^[A-Za-z0-9_-]{11}$/.test(segs[1]);
      }
      if (segs[0] === "channel") {
        return segs[1].startsWith("UC") && segs[1].length >= 10;
      }
      if (segs[0] === "browse") {
        return (
          segs[1].startsWith("MPREb_") ||
          segs[1].startsWith("UC") ||
          segs[1].startsWith("VL")
        );
      }
    }
    return false;
  } catch {
    return false;
  }
}

export function pushSearchHistory(
  list: readonly string[],
  rawQuery: string,
  max = SEARCH_HISTORY_MAX,
): string[] {
  const q = rawQuery.trim();
  if (q === "" || isYouTubeUrlQuery(q)) {
    return [...list];
  }
  const lower = q.toLowerCase();
  const next = [q, ...list.filter((item) => item.trim().toLowerCase() !== lower)];
  return next.slice(0, max);
}

export function removeSearchHistoryItem(list: readonly string[], index: number): string[] {
  if (index < 0 || index >= list.length) {
    return [...list];
  }
  return [...list.slice(0, index), ...list.slice(index + 1)];
}

export async function recordLibrarySearchHistory(libraryId: string, query: string): Promise<void> {
  if (libraryId === "" || query.trim() === "" || isYouTubeUrlQuery(query)) {
    return;
  }
  await whenSessionStateReady();
  const cur = get(sessionState).searchHistory?.[libraryId] ?? [];
  const next = pushSearchHistory(cur, query);
  if (next.length === cur.length && next.every((v, i) => v === cur[i])) {
    return;
  }
  commands.setSearchHistory(libraryId, next);
}

export async function forgetLibrarySearchHistory(libraryId: string, index: number): Promise<void> {
  if (libraryId === "") {
    return;
  }
  await whenSessionStateReady();
  const cur = get(sessionState).searchHistory?.[libraryId] ?? [];
  const next = removeSearchHistoryItem(cur, index);
  commands.setSearchHistory(libraryId, next);
}

export async function clearLibrarySearchHistory(libraryId: string): Promise<void> {
  if (libraryId === "") {
    return;
  }
  await whenSessionStateReady();
  commands.setSearchHistory(libraryId, []);
}

export function extractLibrarySearchGroups(page: Page): LibrarySearchGroups {
  const groups: LibrarySearchGroups = {
    tracks: [],
    albums: [],
    artists: [],
    playlists: [],
  };
  for (const shelf of page.shelves ?? []) {
    if (shelf.kind === "tracks" && shelf.items?.length) {
      groups.tracks.push(...shelf.items);
    } else if (shelf.kind === "albums" && shelf.albums?.length) {
      groups.albums.push(...shelf.albums);
    } else if (shelf.kind === "artists" && shelf.artists?.length) {
      groups.artists.push(...shelf.artists);
    } else if (shelf.kind === "playlists" && shelf.playlists?.length) {
      groups.playlists.push(...shelf.playlists);
    }
  }
  return groups;
}

/**
 * Selects library rows for the "From your library" block on YTM libraries,
 * honoring the active filter tab and excluding any item already shown as the
 * YTM Top Result.
 */
export function buildYtmLibraryRows(
  groups: LibrarySearchGroups,
  filter: SearchFilter,
  topResult: YTMSearchItem | null | undefined,
  limit = 5,
): LibraryMixedRow[] {
  if (filter === "videos") {
    return [];
  }
  const topKind = topResult?.kind ?? "";
  const topId = topResult?.id ?? "";
  const topTitle = (topResult?.title ?? "").trim().toLowerCase();

  const matchesTopTrack = (t: Track) =>
    (topKind === "Song" || topKind === "Video") &&
    topId !== "" &&
    (t.nativeId === topId || t.ref.endsWith(`:${topId}`));
  const matchesTopArtist = (a: Artist) =>
    topKind === "Artist" &&
    ((a.browseId && a.browseId === topId) ||
      (topTitle !== "" && a.name.trim().toLowerCase() === topTitle));
  const matchesTopAlbum = (a: Album) =>
    topKind === "Album" &&
    (a.id === topId || (topTitle !== "" && a.name.trim().toLowerCase() === topTitle));
  const matchesTopPlaylist = (p: Playlist) =>
    topKind === "Playlist" &&
    ((p.remoteId && p.remoteId === topId) ||
      (topTitle !== "" && p.name.trim().toLowerCase() === topTitle));

  const rows: LibraryMixedRow[] = [];

  if (filter === "songs") {
    for (const track of groups.tracks) {
      if (matchesTopTrack(track)) continue;
      rows.push({ kind: "track", key: `t:${track.ref}`, track });
      if (rows.length >= limit) break;
    }
    return rows;
  }
  if (filter === "albums") {
    for (const album of groups.albums) {
      if (matchesTopAlbum(album)) continue;
      rows.push({ kind: "album", key: `al:${album.id}`, album });
      if (rows.length >= limit) break;
    }
    return rows;
  }
  if (filter === "artists") {
    for (const artist of groups.artists) {
      if (matchesTopArtist(artist)) continue;
      rows.push({ kind: "artist", key: `ar:${artist.id}`, artist });
      if (rows.length >= limit) break;
    }
    return rows;
  }
  if (filter === "playlists") {
    for (const playlist of groups.playlists) {
      if (matchesTopPlaylist(playlist)) continue;
      rows.push({ kind: "playlist", key: `pl:${playlist.id}`, playlist });
      if (rows.length >= limit) break;
    }
    return rows;
  }

  // "all" tab: prioritize tracks, then playlists, albums, artists up to limit.
  for (const track of groups.tracks) {
    if (matchesTopTrack(track)) continue;
    rows.push({ kind: "track", key: `t:${track.ref}`, track });
    if (rows.length >= limit) return rows;
  }
  for (const playlist of groups.playlists) {
    if (matchesTopPlaylist(playlist)) continue;
    rows.push({ kind: "playlist", key: `pl:${playlist.id}`, playlist });
    if (rows.length >= limit) return rows;
  }
  for (const album of groups.albums) {
    if (matchesTopAlbum(album)) continue;
    rows.push({ kind: "album", key: `al:${album.id}`, album });
    if (rows.length >= limit) return rows;
  }
  for (const artist of groups.artists) {
    if (matchesTopArtist(artist)) continue;
    rows.push({ kind: "artist", key: `ar:${artist.id}`, artist });
    if (rows.length >= limit) return rows;
  }
  return rows;
}

export function ytmSearchItemToTrack(item: YTMSearchItem, libraryId = "ytm"): Track {
  const ref = item.ref || (item.id ? `ytm:${item.id}` : "");
  return {
    ref,
    libraryId,
    nativeId: item.id,
    title: item.title,
    artist: item.artist ?? "",
    album: item.album ?? "",
    durationMs: item.durationMs ?? 0,
    coverId: "",
    imageUrl: item.imageUrl || undefined,
    liked: false,
    flags: item.playable && ref !== "" ? FLAG_PLAYABLE : 0,
    trackNo: 0,
    year: item.year || undefined,
  };
}

export function ytmSearchItemToAlbum(item: YTMSearchItem): Album {
  return {
    id: item.id,
    libraryId: "ytm",
    name: item.title,
    artist: item.artist ?? "",
    coverId: "",
    imageUrl: item.imageUrl || undefined,
    songCount: item.trackCount ?? 0,
    durationMs: 0,
    year: item.year ?? 0,
  };
}

export function ytmSearchItemToArtist(item: YTMSearchItem): Artist {
  return {
    id: item.id,
    libraryId: "ytm",
    name: item.title,
    coverId: "",
    imageUrl: item.imageUrl || undefined,
    subtitle: item.subtitle || undefined,
    songCount: 0,
    albumCount: 0,
    browseId: item.id,
  };
}

export function appendUniqueYtmItems(
  existing: readonly YTMSearchItem[],
  incoming: readonly YTMSearchItem[],
): YTMSearchItem[] {
  const seen = new Set(existing.map((it) => `${it.kind}:${it.id || it.title}`));
  const out = [...existing];
  for (const item of incoming) {
    const key = `${item.kind}:${item.id || item.title}`;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(item);
  }
  return out;
}

let ytmSearchSeq = 0;
let ytmSuggestSeq = 0;
let ytmMoreSeq = 0;

export function resetSearchView(libraryId: string): void {
  ytmSearchSeq++;
  ytmSuggestSeq++;
  ytmMoreSeq++;
  searchViewState.set({
    ...initialSearchViewState,
    libraryId,
  });
}

export function setSearchQuery(query: string): void {
  searchViewState.update((s) => ({ ...s, query }));
}

export function setSearchFilter(filter: SearchFilter): void {
  searchViewState.update((s) => ({
    ...s,
    filter,
    ytmLoadingMore: false,
  }));
}

export function clearYtmSearchResults(): void {
  ytmSearchSeq++;
  ytmSuggestSeq++;
  ytmMoreSeq++;
  searchViewState.update((s) => ({
    ...s,
    ytmResult: null,
    ytmLoading: false,
    ytmLoadingMore: false,
    ytmError: "",
    suggestions: [],
  }));
}

function errorText(err: unknown, fallback: string): string {
  if (err instanceof Error && err.message.trim() !== "") {
    return err.message;
  }
  if (typeof err === "string" && err.trim() !== "") {
    return err;
  }
  return fallback;
}

export async function runYtmPageSearch(
  query: string,
  filter: SearchFilter,
): Promise<boolean> {
  const q = query.trim();
  if (q === "") {
    clearYtmSearchResults();
    return false;
  }
  const seq = ++ytmSearchSeq;
  ytmMoreSeq++;
  searchViewState.update((s) => ({
    ...s,
    ytmLoading: true,
    ytmLoadingMore: false,
    ytmError: "",
  }));
  try {
    const res = await PlayerService.SearchYTMPage(q, filter);
    if (seq !== ytmSearchSeq) {
      return false;
    }
    searchViewState.update((s) => ({
      ...s,
      ytmResult: res,
      ytmLoading: false,
      ytmError: "",
    }));
    return true;
  } catch (err) {
    if (seq !== ytmSearchSeq) {
      return false;
    }
    searchViewState.update((s) => ({
      ...s,
      ytmResult: null,
      ytmLoading: false,
      ytmError: errorText(err, "YouTube Music search failed."),
    }));
    return false;
  }
}

export async function loadMoreYtmPageResults(): Promise<void> {
  const cur = get(searchViewState);
  const continuation = cur.ytmResult?.continuation ?? "";
  if (cur.ytmLoading || cur.ytmLoadingMore || continuation === "" || cur.filter === "all") {
    return;
  }
  const seq = ++ytmMoreSeq;
  const searchSeq = ytmSearchSeq;
  searchViewState.update((s) => ({ ...s, ytmLoadingMore: true }));
  try {
    const more = await PlayerService.SearchYTMPageMore(cur.filter, continuation);
    if (seq !== ytmMoreSeq || searchSeq !== ytmSearchSeq) {
      return;
    }
    searchViewState.update((s) => {
      if (!s.ytmResult) {
        return { ...s, ytmLoadingMore: false };
      }
      return {
        ...s,
        ytmLoadingMore: false,
        ytmResult: {
          ...s.ytmResult,
          items: appendUniqueYtmItems(s.ytmResult.items ?? [], more.items ?? []),
          continuation: more.continuation ?? "",
        },
      };
    });
  } catch {
    if (seq === ytmMoreSeq) {
      searchViewState.update((s) => ({ ...s, ytmLoadingMore: false }));
    }
  }
}

export async function runYtmSuggestions(query: string): Promise<void> {
  const q = query.trim();
  if (q.length < 2 || isYouTubeUrlQuery(q)) {
    ytmSuggestSeq++;
    searchViewState.update((s) => (s.suggestions.length === 0 ? s : { ...s, suggestions: [] }));
    return;
  }
  const seq = ++ytmSuggestSeq;
  try {
    const list = (await PlayerService.YTMSearchSuggestions(q)) ?? [];
    if (seq !== ytmSuggestSeq) {
      return;
    }
    searchViewState.update((s) => ({ ...s, suggestions: list }));
  } catch {
    if (seq === ytmSuggestSeq) {
      searchViewState.update((s) => ({ ...s, suggestions: [] }));
    }
  }
}
