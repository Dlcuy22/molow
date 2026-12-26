<script module lang="ts">
  const searchScrollPositions = new Map<string, number>();
  let lastDispatchedLibKey = "";
  let lastDispatchedYtmKey = "";
  let lastDispatchedSugKey = "";
  let lastFocusToken = 0;
</script>

<script lang="ts">
  import { onDestroy, onMount, tick } from "svelte";
  import CaretRight from "phosphor-svelte/lib/CaretRight";
  import ClockCounterClockwise from "phosphor-svelte/lib/ClockCounterClockwise";
  import Disc from "phosphor-svelte/lib/Disc";
  import DotsThree from "phosphor-svelte/lib/DotsThree";
  import FilmStrip from "phosphor-svelte/lib/FilmStrip";
  import MagnifyingGlass from "phosphor-svelte/lib/MagnifyingGlass";
  import MusicNote from "phosphor-svelte/lib/MusicNote";
  import Play from "phosphor-svelte/lib/Play";
  import PlaylistIcon from "phosphor-svelte/lib/Playlist";
  import User from "phosphor-svelte/lib/User";
  import WarningCircle from "phosphor-svelte/lib/WarningCircle";
  import X from "phosphor-svelte/lib/X";
  import type { YTMSearchItem } from "../../bindings/github.com/dlcuy22/molow/backend/models";
  import { resizeRemoteArtUrl, ytmSearchArtUrl } from "../lib/artwork";
  import { formatTime } from "../lib/format";
  import { searchLibrary, searchLibraryLoading, searchPage } from "../lib/library";
  import {
    buildSearchDropdownItems,
    buildYtmLibraryRows,
    clearLibrarySearchHistory,
    clearYtmSearchResults,
    computeAdaptiveListLimit,
    extractLibrarySearchGroups,
    forgetLibrarySearchHistory,
    isYouTubeUrlQuery,
    LIBRARY_SEARCH_FILTERS,
    loadMoreYtmPageResults,
    loadRecentSearchResults,
    pushRecentSearchResult,
    recordLibrarySearchHistory,
    resetSearchView,
    runYtmPageSearch,
    runYtmSuggestions,
    saveRecentSearchResults,
    searchViewState,
    setSearchFilter,
    setSearchQuery,
    splitSuggestionHighlight,
    YTM_SEARCH_FILTERS,
    ytmSearchItemToAlbum,
    ytmSearchItemToTrack,
    type RecentSearchResult,
    type SearchFilter,
  } from "../lib/search-page";
  import { sessionState } from "../lib/store";
  import { FLAG_PLAYABLE, type Album, type Artist, type LibraryInfo, type Playlist, type Track } from "../lib/types";
  import Cover from "../lib/ui/Cover.svelte";
  import { openContextMenu } from "../lib/ui/context-menu.svelte";
  import LoadingSpinner from "../lib/ui/LoadingSpinner.svelte";
  import RetryImg from "../lib/ui/RetryImg.svelte";
  import ScrollBar from "../lib/ui/ScrollBar.svelte";
  import { SmoothScroll } from "../lib/ui/smooth-scroll";

  let {
    library = null,
    currentPath = "",
    focusToken = 0,
    onplay = (_t: Track) => {},
    onopenAlbum = (_a: Album) => {},
    onopenArtist = (_a: Artist) => {},
    onopenPlaylist = (_list: Playlist) => {},
    onopenYtmArtist = (_artistId: string, _trackRef?: string, _artistName?: string) => {},
    onopenYtmAlbum = (_a: Album) => {},
    onopenYtmPlaylist = (_pl: { id: string; name: string; creator?: string; trackCount?: number; imageUrl?: string }) => {},
    onplayYtmPlaylist = (_id: string) => {},
    oncreateLibrary = () => {},
  }: {
    library?: LibraryInfo | null;
    currentPath?: string;
    focusToken?: number;
    onplay?: (t: Track) => void;
    onopenAlbum?: (a: Album) => void;
    onopenArtist?: (a: Artist) => void;
    onopenPlaylist?: (list: Playlist) => void;
    onopenYtmArtist?: (artistId: string, trackRef?: string, artistName?: string) => void;
    onopenYtmAlbum?: (a: Album) => void;
    onopenYtmPlaylist?: (pl: { id: string; name: string; creator?: string; trackCount?: number; imageUrl?: string }) => void;
    onplayYtmPlaylist?: (id: string) => void;
    oncreateLibrary?: () => void;
  } = $props();

  const SONG_PREVIEW_LIMIT = 5;
  const ARTIST_PREVIEW_LIMIT = 5;
  const CARD_PREVIEW_LIMIT = 8;
  const DROPDOWN_ROW_PX = 40;
  const RECENT_RESULT_ROW_PX = 58;

  let scrollerEl = $state<HTMLDivElement | null>(null);
  let smoothInnerEl = $state<HTMLDivElement | null>(null);
  let searchBoxEl = $state<HTMLDivElement | null>(null);
  let inputEl = $state<HTMLInputElement | null>(null);
  let dropdownOpen = $state(false);
  let dropdownIndex = $state(-1);
  let availableBelowPx = $state(360);
  let recentResults = $state<RecentSearchResult[]>([]);

  const smoothScroll = new SmoothScroll();

  const activeLibraryId = $derived(library?.id ?? "");
  const isYtm = $derived(library?.kind === "ytm");
  const view = $derived($searchViewState);
  const query = $derived(view.query);
  const trimmedQuery = $derived(query.trim());
  const filter = $derived(view.filter);
  const isUrl = $derived(isYtm && isYouTubeUrlQuery(trimmedQuery));
  const filters = $derived(isYtm ? YTM_SEARCH_FILTERS : LIBRARY_SEARCH_FILTERS);
  const history = $derived(
    activeLibraryId !== "" ? ($sessionState.searchHistory?.[activeLibraryId] ?? []) : [],
  );

  const adaptiveDropdownLimit = $derived(
    computeAdaptiveListLimit(availableBelowPx, DROPDOWN_ROW_PX, 3, 10),
  );
  const adaptiveRecentResultsLimit = $derived(
    computeAdaptiveListLimit(Math.max(160, availableBelowPx - 110), RECENT_RESULT_ROW_PX, 3, 8),
  );
  const visibleRecentResults = $derived(recentResults.slice(0, adaptiveRecentResultsLimit));

  const dropdownItems = $derived(
    trimmedQuery !== "" && !isUrl
      ? buildSearchDropdownItems(
          trimmedQuery,
          history,
          isYtm ? view.suggestions : [],
          adaptiveDropdownLimit,
        )
      : [],
  );
  const showDropdown = $derived(dropdownOpen && dropdownItems.length > 0);

  const libraryGroups = $derived(extractLibrarySearchGroups($searchPage));
  const ytmResult = $derived(view.ytmResult);
  const ytmTop = $derived(ytmResult?.topResult ?? null);
  const ytmSections = $derived(ytmResult?.sections ?? []);
  const ytmItems = $derived(ytmResult?.items ?? []);
  const ytmContinuation = $derived(ytmResult?.continuation ?? "");
  const ytmCorrection = $derived(
    ytmResult?.suggestedCorrection &&
      ytmResult.suggestedCorrection.toLowerCase() !== trimmedQuery.toLowerCase()
      ? ytmResult.suggestedCorrection
      : "",
  );
  const ytmLibraryRows = $derived(
    isYtm && !isUrl
      ? buildYtmLibraryRows(libraryGroups, filter, ytmTop, filter === "all" ? 4 : 6)
      : [],
  );

  const ytmSongs = $derived(ytmSections.find((s) => s.kind === "songs")?.items ?? []);
  const ytmArtists = $derived(ytmSections.find((s) => s.kind === "artists")?.items ?? []);
  const ytmAlbums = $derived(ytmSections.find((s) => s.kind === "albums")?.items ?? []);
  const ytmVideos = $derived(ytmSections.find((s) => s.kind === "videos")?.items ?? []);
  const ytmPlaylists = $derived(ytmSections.find((s) => s.kind === "playlists")?.items ?? []);

  const localHasAnyResults = $derived(
    libraryGroups.tracks.length > 0 ||
      libraryGroups.albums.length > 0 ||
      libraryGroups.artists.length > 0 ||
      libraryGroups.playlists.length > 0,
  );

  const localEmptyForFilter = $derived.by(() => {
    if (filter === "all") return !localHasAnyResults;
    if (filter === "songs") return libraryGroups.tracks.length === 0;
    if (filter === "albums") return libraryGroups.albums.length === 0;
    if (filter === "artists") return libraryGroups.artists.length === 0;
    if (filter === "playlists") return libraryGroups.playlists.length === 0;
    return true;
  });

  const ytmEmptyForView = $derived.by(() => {
    if (!isYtm || view.ytmLoading || view.ytmError !== "") return false;
    if (isUrl) return !ytmTop && ytmItems.length === 0;
    const hasYtm =
      Boolean(ytmTop) ||
      ytmSections.some((sec) => (sec.items?.length ?? 0) > 0) ||
      ytmItems.length > 0;
    return !hasYtm && ytmLibraryRows.length === 0 && !$searchLibraryLoading;
  });

  let libTimer: ReturnType<typeof setTimeout> | null = null;
  let ytmTimer: ReturnType<typeof setTimeout> | null = null;
  let sugTimer: ReturnType<typeof setTimeout> | null = null;
  let skipNextFocusDropdown = false;

  function focusInputQuietly() {
    if (!inputEl || document.activeElement === inputEl) return;
    skipNextFocusDropdown = true;
    inputEl.focus();
    queueMicrotask(() => {
      skipNextFocusDropdown = false;
    });
  }

  function clearTimers() {
    if (libTimer !== null) {
      clearTimeout(libTimer);
      libTimer = null;
    }
    if (ytmTimer !== null) {
      clearTimeout(ytmTimer);
      ytmTimer = null;
    }
    if (sugTimer !== null) {
      clearTimeout(sugTimer);
      sugTimer = null;
    }
  }

  function updateAvailableBelow() {
    if (typeof window === "undefined") return;
    const scrollerRect = scrollerEl?.getBoundingClientRect();
    const boxRect = searchBoxEl?.getBoundingClientRect();
    const bottomEdge = scrollerRect ? scrollerRect.bottom : window.innerHeight - 95;
    const topEdge = boxRect ? boxRect.bottom + 24 : 180;
    availableBelowPx = Math.max(120, Math.round(bottomEdge - topEdge));
  }

  onDestroy(clearTimers);

  $effect(() => {
    const el = scrollerEl;
    if (!el) return;
    smoothScroll.attach(el, smoothInnerEl);
    return () => smoothScroll.destroy();
  });

  onMount(() => {
    const saved = searchScrollPositions.get(activeLibraryId) ?? 0;
    if (saved > 0 && scrollerEl) {
      void tick().then(() => {
        smoothScroll.restore(saved);
        updateAvailableBelow();
      });
    } else {
      updateAvailableBelow();
    }
    if (trimmedQuery === "") {
      inputEl?.focus();
    }

    const onResize = () => updateAvailableBelow();
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (target && searchBoxEl?.contains(target)) {
        return;
      }
      dropdownOpen = false;
      dropdownIndex = -1;
    };
    window.addEventListener("resize", onResize);
    window.addEventListener("pointerdown", onPointerDown, true);
    return () => {
      window.removeEventListener("resize", onResize);
      window.removeEventListener("pointerdown", onPointerDown, true);
    };
  });

  $effect(() => {
    const nextToken = focusToken;
    if (nextToken === lastFocusToken) return;
    lastFocusToken = nextToken;
    focusInputQuietly();
    updateAvailableBelow();
  });

  $effect(() => {
    if (dropdownIndex >= dropdownItems.length) {
      dropdownIndex = -1;
    }
  });

  $effect(() => {
    const id = activeLibraryId;
    recentResults = loadRecentSearchResults(id);
    if (view.libraryId !== id) {
      clearTimers();
      lastDispatchedLibKey = "";
      lastDispatchedYtmKey = "";
      lastDispatchedSugKey = "";
      dropdownOpen = false;
      dropdownIndex = -1;
      resetSearchView(id);
      void searchLibrary("");
    }
  });

  $effect(() => {
    if (!isYtm && filter === "videos") {
      setSearchFilter("all");
    }
  });

  $effect(() => {
    const libId = activeLibraryId;
    const q = trimmedQuery;
    const f = filter;
    const ytmMode = isYtm;
    const urlMode = isUrl;

    if (libId === "" || q === "") {
      clearTimers();
      lastDispatchedLibKey = "";
      lastDispatchedYtmKey = "";
      lastDispatchedSugKey = "";
      void searchLibrary("");
      clearYtmSearchResults();
      return;
    }

    const libKey = `${libId}\0${q}`;
    if (!urlMode && libKey !== lastDispatchedLibKey) {
      if (libTimer !== null) clearTimeout(libTimer);
      libTimer = setTimeout(() => {
        libTimer = null;
        lastDispatchedLibKey = libKey;
        void searchLibrary(q);
      }, 120);
    } else if (urlMode) {
      if (libTimer !== null) {
        clearTimeout(libTimer);
        libTimer = null;
      }
      lastDispatchedLibKey = "";
      void searchLibrary("");
    }

    if (!ytmMode) {
      if (ytmTimer !== null) {
        clearTimeout(ytmTimer);
        ytmTimer = null;
      }
      if (sugTimer !== null) {
        clearTimeout(sugTimer);
        sugTimer = null;
      }
      lastDispatchedYtmKey = "";
      lastDispatchedSugKey = "";
      clearYtmSearchResults();
      return;
    }

    const sugKey = `${libId}\0${q}`;
    if (!urlMode && q.length >= 2 && sugKey !== lastDispatchedSugKey) {
      if (sugTimer !== null) clearTimeout(sugTimer);
      sugTimer = setTimeout(() => {
        sugTimer = null;
        lastDispatchedSugKey = sugKey;
        void runYtmSuggestions(q);
      }, 140);
    } else if (urlMode || q.length < 2) {
      if (sugTimer !== null) {
        clearTimeout(sugTimer);
        sugTimer = null;
      }
      lastDispatchedSugKey = "";
      void runYtmSuggestions("");
    }

    const ytmKey = `${libId}\0${q}\0${urlMode ? "url" : f}`;
    if (ytmKey !== lastDispatchedYtmKey) {
      if (ytmTimer !== null) clearTimeout(ytmTimer);
      const delay = urlMode ? 0 : 280;
      ytmTimer = setTimeout(() => {
        ytmTimer = null;
        lastDispatchedYtmKey = ytmKey;
        void runYtmPageSearch(q, f);
      }, delay);
    }
  });

  function saveScroll(e: Event) {
    const el = e.currentTarget as HTMLDivElement;
    if (activeLibraryId !== "") {
      searchScrollPositions.set(activeLibraryId, Math.max(0, el.scrollTop));
    }
    if (dropdownOpen) {
      updateAvailableBelow();
    }
  }

  function submitNow(nextQuery?: string) {
    const q = (nextQuery ?? query).trim();
    if (nextQuery !== undefined) {
      setSearchQuery(q);
    }
    dropdownOpen = false;
    dropdownIndex = -1;
    if (q === "" || activeLibraryId === "") {
      return;
    }
    clearTimers();
    const urlMode = isYtm && isYouTubeUrlQuery(q);
    if (!urlMode) {
      void recordLibrarySearchHistory(activeLibraryId, q);
      lastDispatchedLibKey = `${activeLibraryId}\0${q}`;
      void searchLibrary(q);
    } else {
      lastDispatchedLibKey = "";
      void searchLibrary("");
    }
    if (isYtm) {
      lastDispatchedYtmKey = `${activeLibraryId}\0${q}\0${urlMode ? "url" : filter}`;
      lastDispatchedSugKey = `${activeLibraryId}\0${q}`;
      void runYtmPageSearch(q, filter);
      if (urlMode) {
        void runYtmSuggestions("");
      }
    }
  }

  function clearQuery() {
    clearTimers();
    lastDispatchedLibKey = "";
    lastDispatchedYtmKey = "";
    lastDispatchedSugKey = "";
    dropdownOpen = false;
    dropdownIndex = -1;
    setSearchQuery("");
    void searchLibrary("");
    clearYtmSearchResults();
    inputEl?.focus();
    updateAvailableBelow();
  }

  function pickFilter(next: SearchFilter) {
    if (next === filter) return;
    dropdownOpen = false;
    dropdownIndex = -1;
    setSearchFilter(next);
    if (isYtm && trimmedQuery !== "" && !isUrl) {
      if (ytmTimer !== null) {
        clearTimeout(ytmTimer);
        ytmTimer = null;
      }
      lastDispatchedYtmKey = `${activeLibraryId}\0${trimmedQuery}\0${next}`;
      void runYtmPageSearch(trimmedQuery, next);
    }
  }

  function rememberCurrentQuery() {
    if (activeLibraryId !== "" && trimmedQuery !== "" && !isUrl) {
      void recordLibrarySearchHistory(activeLibraryId, trimmedQuery);
    }
  }

  function rememberRecentResult(entry: RecentSearchResult) {
    if (activeLibraryId === "") return;
    recentResults = pushRecentSearchResult(recentResults, entry);
    saveRecentSearchResults(activeLibraryId, recentResults);
  }

  function removeRecentResult(key: string) {
    if (activeLibraryId === "") return;
    recentResults = recentResults.filter((r) => r.key !== key);
    saveRecentSearchResults(activeLibraryId, recentResults);
  }

  function handleClearRecentHistory() {
    if (activeLibraryId === "") return;
    void clearLibrarySearchHistory(activeLibraryId);
  }

  function handleInput(e: Event) {
    const val = (e.currentTarget as HTMLInputElement).value;
    setSearchQuery(val);
    dropdownIndex = -1;
    if (val.trim() !== "") {
      updateAvailableBelow();
      dropdownOpen = true;
    } else {
      dropdownOpen = false;
    }
  }

  function handleInputFocus() {
    updateAvailableBelow();
    if (skipNextFocusDropdown) {
      skipNextFocusDropdown = false;
      return;
    }
    if (trimmedQuery !== "" && !isUrl) {
      dropdownOpen = true;
    }
  }

  function handleInputKeydown(e: KeyboardEvent) {
    if (showDropdown && e.key === "ArrowDown") {
      e.preventDefault();
      dropdownIndex = dropdownIndex < dropdownItems.length - 1 ? dropdownIndex + 1 : 0;
      return;
    }
    if (showDropdown && e.key === "ArrowUp") {
      e.preventDefault();
      dropdownIndex = dropdownIndex > 0 ? dropdownIndex - 1 : dropdownItems.length - 1;
      return;
    }
    if (e.key === "Enter") {
      e.preventDefault();
      if (showDropdown && dropdownIndex >= 0 && dropdownItems[dropdownIndex]) {
        submitNow(dropdownItems[dropdownIndex].text);
        return;
      }
      submitNow();
      return;
    }
    if (e.key === "Escape") {
      if (showDropdown) {
        e.preventDefault();
        e.stopPropagation();
        dropdownOpen = false;
        dropdownIndex = -1;
        return;
      }
      if (query !== "") {
        e.preventDefault();
        e.stopPropagation();
        clearQuery();
      }
    }
  }

  function ytmArtSrc(item: { id?: string }, px: number): string {
    if (item.id) {
      return ytmSearchArtUrl(item.id, px);
    }
    return "";
  }

  function tabCount(id: SearchFilter): number | null {
    if (isYtm) return null;
    if (id === "songs") return libraryGroups.tracks.length;
    if (id === "albums") return libraryGroups.albums.length;
    if (id === "artists") return libraryGroups.artists.length;
    if (id === "playlists") return libraryGroups.playlists.length;
    return null;
  }

  function activateYtmItem(item: YTMSearchItem) {
    dropdownOpen = false;
    rememberCurrentQuery();
    const kind =
      item.kind === "Video" || item.kind === "Album" || item.kind === "Artist" || item.kind === "Playlist"
        ? item.kind
        : "Song";
    rememberRecentResult({
      key: `ytm:${kind}:${item.id}`,
      source: "ytm",
      kind,
      id: item.id,
      ref: item.ref || (item.playable ? `ytm:${item.id}` : ""),
      title: item.title,
      subtitle: item.subtitle || item.artist || kind,
      imageUrl: item.imageUrl || undefined,
      artist: item.artist,
      artistId: item.artistId,
      album: item.album,
      durationMs: item.durationMs,
      year: item.year,
      trackCount: item.trackCount,
      libraryId: activeLibraryId || "ytm",
    });
    if (item.kind === "Artist") {
      onopenYtmArtist(item.id);
      return;
    }
    if (item.kind === "Album") {
      const album = ytmSearchItemToAlbum(item);
      onopenYtmAlbum({
        ...album,
        imageUrl: ytmArtSrc(item, 240) || album.imageUrl,
      });
      return;
    }
    if (item.kind === "Playlist") {
      onopenYtmPlaylist({
        id: item.id,
        name: item.title,
        creator: item.artist,
        trackCount: item.trackCount,
        imageUrl: ytmArtSrc(item, 240) || item.imageUrl || undefined,
      });
      return;
    }
    if (item.playable) {
      onplay(ytmSearchItemToTrack(item, activeLibraryId || "ytm"));
    }
  }

  function playYtmTopAction(e: MouseEvent, item: YTMSearchItem) {
    e.stopPropagation();
    dropdownOpen = false;
    rememberCurrentQuery();
    if (item.kind === "Album" || item.kind === "Playlist") {
      onplayYtmPlaylist(item.id);
      return;
    }
    if (item.playable) {
      onplay(ytmSearchItemToTrack(item, activeLibraryId || "ytm"));
    }
  }

  function openYtmItemMenu(e: MouseEvent, item: YTMSearchItem) {
    if (item.kind === "Song" || item.kind === "Video") {
      const track = ytmSearchItemToTrack(item, activeLibraryId || "ytm");
      openContextMenu(e, {
        kind: "track",
        id: track.ref,
        label: track.title || "this track",
        libraryId: track.libraryId,
        track,
      });
      return;
    }
    if (item.kind === "Album") {
      const album = ytmSearchItemToAlbum(item);
      openContextMenu(e, {
        kind: "catalogue",
        id: album.id,
        label: album.name || "this album",
        libraryId: "ytm",
        album,
      });
    }
  }

  function activateLibraryTrack(track: Track) {
    dropdownOpen = false;
    rememberCurrentQuery();
    rememberRecentResult({
      key: `lib:Song:${track.ref}`,
      source: "library",
      kind: "Song",
      id: track.nativeId || track.ref,
      ref: track.ref,
      title: track.title,
      subtitle: track.artist || track.album || "Song",
      coverId: track.coverId,
      imageUrl: track.imageUrl,
      artist: track.artist,
      album: track.album,
      durationMs: track.durationMs,
      libraryId: track.libraryId,
    });
    onplay(track);
  }

  function activateLibraryAlbum(album: Album) {
    dropdownOpen = false;
    rememberCurrentQuery();
    rememberRecentResult({
      key: `lib:Album:${album.id}`,
      source: "library",
      kind: "Album",
      id: album.id,
      title: album.name,
      subtitle: album.artist || "Album",
      coverId: album.coverId,
      imageUrl: album.imageUrl,
      artist: album.artist,
      year: album.year,
      trackCount: album.songCount,
      libraryId: album.libraryId,
    });
    onopenAlbum(album);
  }

  function activateLibraryArtist(artist: Artist) {
    dropdownOpen = false;
    rememberCurrentQuery();
    rememberRecentResult({
      key: `lib:Artist:${artist.id}`,
      source: "library",
      kind: "Artist",
      id: artist.id,
      title: artist.name,
      subtitle: artistSubtitle(artist),
      coverId: artist.coverId,
      imageUrl: artist.imageUrl,
      browseId: artist.browseId,
      libraryId: artist.libraryId,
    });
    if (isYtm && artist.browseId) {
      onopenYtmArtist(artist.browseId);
      return;
    }
    onopenArtist(artist);
  }

  function activateLibraryPlaylist(list: Playlist) {
    dropdownOpen = false;
    rememberCurrentQuery();
    rememberRecentResult({
      key: `lib:Playlist:${list.id}`,
      source: "library",
      kind: "Playlist",
      id: list.id,
      title: list.name,
      subtitle: playlistSubtitle(list),
      coverId: list.coverId || list.coverIds?.[0] || "",
      trackCount: list.trackCount,
      libraryId: list.libraryId,
    });
    onopenPlaylist(list);
  }

  function activateRecentResult(r: RecentSearchResult) {
    if (r.source === "ytm") {
      if (r.kind === "Artist") {
        onopenYtmArtist(r.id);
        return;
      }
      if (r.kind === "Album") {
        onopenYtmAlbum({
          id: r.id,
          libraryId: "ytm",
          name: r.title,
          artist: r.artist ?? "",
          coverId: "",
          imageUrl: r.imageUrl || ytmSearchArtUrl(r.id, 240) || undefined,
          songCount: r.trackCount ?? 0,
          durationMs: 0,
          year: r.year ?? 0,
        });
        return;
      }
      if (r.kind === "Playlist") {
        onopenYtmPlaylist({
          id: r.id,
          name: r.title,
          creator: r.artist,
          trackCount: r.trackCount,
          imageUrl: r.imageUrl || ytmSearchArtUrl(r.id, 240) || undefined,
        });
        return;
      }
      const ref = r.ref || `ytm:${r.id}`;
      onplay({
        ref,
        libraryId: r.libraryId,
        nativeId: r.id,
        title: r.title,
        artist: r.artist ?? "",
        album: r.album ?? "",
        durationMs: r.durationMs ?? 0,
        coverId: "",
        liked: false,
        flags: FLAG_PLAYABLE,
        trackNo: 0,
      });
      return;
    }
    if (r.kind === "Song" && r.ref) {
      onplay({
        ref: r.ref,
        libraryId: r.libraryId,
        nativeId: r.id,
        title: r.title,
        artist: r.artist ?? "",
        album: r.album ?? "",
        durationMs: r.durationMs ?? 0,
        coverId: r.coverId ?? "",
        imageUrl: r.imageUrl,
        liked: false,
        flags: FLAG_PLAYABLE,
        trackNo: 0,
      });
    } else if (r.kind === "Album") {
      onopenAlbum({
        id: r.id,
        libraryId: r.libraryId,
        name: r.title,
        artist: r.artist ?? "",
        coverId: r.coverId ?? "",
        imageUrl: r.imageUrl,
        songCount: r.trackCount ?? 0,
        durationMs: 0,
        year: r.year ?? 0,
      });
    } else if (r.kind === "Artist") {
      if (isYtm && r.browseId) {
        onopenYtmArtist(r.browseId);
        return;
      }
      onopenArtist({
        id: r.id,
        libraryId: r.libraryId,
        name: r.title,
        coverId: r.coverId ?? "",
        imageUrl: r.imageUrl,
        browseId: r.browseId,
        songCount: 0,
        albumCount: 0,
      });
    } else if (r.kind === "Playlist") {
      onopenPlaylist({
        id: r.id,
        libraryId: r.libraryId,
        name: r.title,
        description: "",
        trackCount: r.trackCount ?? 0,
        coverId: r.coverId ?? "",
      });
    }
  }

  function openLibraryTrackMenu(e: MouseEvent, track: Track) {
    openContextMenu(e, {
      kind: "track",
      id: track.ref,
      label: track.title || "this track",
      libraryId: track.libraryId,
      track,
    });
  }

  function openLibraryAlbumMenu(e: MouseEvent, album: Album) {
    openContextMenu(e, {
      kind: "catalogue",
      id: album.id,
      label: album.name || "this album",
      libraryId: album.libraryId,
      album,
    });
  }

  function openLibraryPlaylistMenu(e: MouseEvent, list: Playlist) {
    openContextMenu(e, {
      kind: "playlist",
      id: list.id,
      label: list.name || "this playlist",
      libraryId: list.libraryId,
      playlist: list,
    });
  }

  function albumSubtitle(album: Album): string {
    const parts: string[] = [];
    if (album.artist) parts.push(album.artist);
    if (album.year > 0) parts.push(String(album.year));
    else if (album.songCount > 0) {
      parts.push(album.songCount === 1 ? "1 song" : `${album.songCount} songs`);
    }
    return parts.join(" · ") || "Album";
  }

  function artistSubtitle(artist: Artist): string {
    if (artist.subtitle) return artist.subtitle;
    if (artist.songCount > 0) {
      return artist.songCount === 1 ? "1 song" : `${artist.songCount} songs`;
    }
    return "Artist";
  }

  function playlistSubtitle(list: Playlist): string {
    if (list.trackCount > 0) {
      return list.trackCount === 1 ? "1 song" : `${list.trackCount} songs`;
    }
    return "Playlist";
  }

  function recentKindBadge(kind: RecentSearchResult["kind"]): string {
    if (kind === "Song") return "Songs";
    if (kind === "Video") return "Videos";
    if (kind === "Album") return "Albums";
    if (kind === "Artist") return "Artists";
    return "Playlists";
  }

  function isTrackPlaying(ref: string): boolean {
    return ref !== "" && currentPath === ref;
  }
</script>

{#snippet ytmThumb(item: { id?: string; kind?: string }, size: number, fill = false, wide = false, srcOverride = "")}
  {@const src = srcOverride || ytmArtSrc(item, fill ? 240 : size)}
  {@const isArtist = item.kind === "Artist"}
  <span
    class="relative grid shrink-0 place-items-center overflow-hidden bg-surface text-muted {fill
      ? wide
        ? 'aspect-video w-full rounded-lg'
        : isArtist
          ? 'aspect-square w-full rounded-full'
          : 'aspect-square w-full rounded-lg'
      : isArtist
        ? 'rounded-full'
        : size >= 72
          ? 'rounded-xl'
          : 'rounded-[6px]'}"
    style={fill ? undefined : `width:${size}px;height:${size}px`}
  >
    <RetryImg {src} class="size-full object-cover">
      {#snippet fallback()}
        {#if item.kind === "Artist"}
          <User size={fill ? 44 : Math.round(size * 0.45)} />
        {:else if item.kind === "Album"}
          <Disc size={fill ? 40 : Math.round(size * 0.45)} />
        {:else if item.kind === "Playlist"}
          <PlaylistIcon size={fill ? 40 : Math.round(size * 0.45)} />
        {:else if item.kind === "Video"}
          <FilmStrip size={fill ? 40 : Math.round(size * 0.45)} />
        {:else}
          <MusicNote size={fill ? 40 : Math.round(size * 0.45)} />
        {/if}
      {/snippet}
    </RetryImg>
  </span>
{/snippet}

{#snippet ytmTopCard(item: YTMSearchItem)}
  {@const playing = item.ref ? isTrackPlaying(item.ref) : false}
  {@const showPlay = item.kind !== "Artist"}
  <div
    role="button"
    tabindex="0"
    class="group flex w-full cursor-pointer items-center gap-4 rounded-2xl border border-line/60 bg-surface p-4 text-left transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
    onclick={() => activateYtmItem(item)}
    onkeydown={(e) => {
      if (e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        activateYtmItem(item);
      }
    }}
    oncontextmenu={(e) => openYtmItemMenu(e, item)}
  >
    {@render ytmThumb(item, 84)}
    <div class="min-w-0 flex-1">
      <div class="line-clamp-2 font-display text-[20px] font-bold leading-snug {playing ? 'text-accent' : 'text-fg'}">
        {item.title}
      </div>
      <div class="mt-2 flex flex-wrap items-center gap-2 text-[12px] text-muted">
        <span class="rounded-full bg-bg/85 px-2.5 py-0.5 text-[11px] font-medium text-fg">
          {item.kind}
        </span>
        {#if item.explicit}
          <span class="grid size-4 place-items-center rounded-[3px] bg-bg/85 text-[10px] font-bold text-muted" title="Explicit">
            E
          </span>
        {/if}
        {#if item.subtitle}
          <span class="min-w-0 truncate">{item.subtitle}</span>
        {/if}
        {#if item.durationMs && item.durationMs > 0}
          <span class="shrink-0 tabular-nums">· {formatTime(item.durationMs)}</span>
        {/if}
      </div>
    </div>
    {#if showPlay}
      <button
        type="button"
        class="grid size-11 shrink-0 cursor-pointer place-items-center rounded-full bg-fg text-bg-dark transition-transform duration-120 hover:scale-[1.04] active:scale-[0.96] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
        aria-label="Play {item.title}"
        onclick={(e) => playYtmTopAction(e, item)}
      >
        <Play size="18" weight="fill" class="translate-x-[1px]" />
      </button>
    {/if}
  </div>
{/snippet}

{#snippet ytmSongRow(item: YTMSearchItem, showAlbumCol = true)}
  {@const playing = item.ref ? isTrackPlaying(item.ref) : false}
  {@const hasMenu = item.kind === "Song" || item.kind === "Video" || item.kind === "Album"}
  <div
    role="button"
    tabindex="0"
    class="group flex h-[56px] w-full cursor-pointer items-center gap-3 rounded-lg px-2 text-left transition-colors hover:bg-row-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
    onclick={() => activateYtmItem(item)}
    onkeydown={(e) => {
      if (e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        activateYtmItem(item);
      }
    }}
    oncontextmenu={(e) => {
      if (hasMenu) openYtmItemMenu(e, item);
    }}
  >
    {@render ytmThumb(item, 42)}
    <div class="flex min-w-0 flex-1 flex-col gap-0.5">
      <span class="truncate font-content text-[14px] font-medium leading-tight {playing ? 'text-accent' : 'text-fg'}">
        {item.title}
      </span>
      <span class="flex items-center gap-1.5 text-[12px] leading-tight text-muted">
        {#if item.explicit}
          <span class="grid size-[15px] shrink-0 place-items-center rounded-[3px] bg-surface text-[9px] font-bold text-muted" title="Explicit">
            E
          </span>
        {/if}
        {#if (item.kind === "Song" || item.kind === "Video") && item.artist}
          <span
            role="link"
            tabindex="0"
            class="w-fit max-w-full cursor-pointer truncate transition-colors hover:text-fg hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
            onclick={(e) => {
              e.stopPropagation();
              rememberCurrentQuery();
              onopenYtmArtist(item.artistId ?? "", item.ref || `ytm:${item.id}`, item.artist);
            }}
            onkeydown={(e) => {
              if (e.key === "Enter" || e.key === " ") {
                e.preventDefault();
                e.stopPropagation();
                rememberCurrentQuery();
                onopenYtmArtist(item.artistId ?? "", item.ref || `ytm:${item.id}`, item.artist);
              }
            }}
          >
            {item.artist}
          </span>
        {:else}
          <span class="truncate">{item.subtitle || item.kind}</span>
        {/if}
      </span>
    </div>
    {#if showAlbumCol && item.album && item.album.toLowerCase() !== item.title.toLowerCase()}
      <span class="hidden w-[32%] shrink-0 truncate text-[12px] text-muted @min-[960px]:block">
        {item.album}
      </span>
    {/if}
    {#if item.durationMs && item.durationMs > 0}
      <span class="shrink-0 text-[12px] tabular-nums text-muted">
        {formatTime(item.durationMs)}
      </span>
    {/if}
    {#if hasMenu}
      <button
        type="button"
        class="grid size-7 shrink-0 cursor-pointer place-items-center rounded-md text-muted opacity-0 transition-opacity hover:bg-hover hover:text-fg focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus group-hover:opacity-100"
        aria-label="More options for {item.title}"
        onclick={(e) => {
          e.stopPropagation();
          openYtmItemMenu(e, item);
        }}
      >
        <DotsThree size="18" weight="bold" />
      </button>
    {/if}
  </div>
{/snippet}

{#snippet ytmArtistRow(item: YTMSearchItem)}
  <button
    type="button"
    class="group flex h-[56px] w-full cursor-pointer items-center gap-3 rounded-lg px-2 text-left transition-colors hover:bg-row-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
    onclick={() => activateYtmItem(item)}
  >
    {@render ytmThumb(item, 44)}
    <span class="flex min-w-0 flex-1 flex-col gap-0.5">
      <span class="truncate font-content text-[14px] font-semibold leading-tight text-fg">
        {item.title}
      </span>
      <span class="truncate text-[12px] leading-tight text-muted">
        {item.subtitle || "Artist"}
      </span>
    </span>
    <CaretRight size="14" class="shrink-0 text-muted opacity-0 transition-opacity group-hover:opacity-100" />
  </button>
{/snippet}

{#snippet ytmSquareCard(item: YTMSearchItem)}
  <div
    role="button"
    tabindex="0"
    class="group card-tile flex cursor-pointer flex-col rounded-xl p-2 text-left transition-colors hover:bg-row-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
    onclick={() => activateYtmItem(item)}
    onkeydown={(e) => {
      if (e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        activateYtmItem(item);
      }
    }}
    oncontextmenu={(e) => {
      if (item.kind === "Album") openYtmItemMenu(e, item);
    }}
  >
    <div class="relative w-full">
      {@render ytmThumb(item, 166, true, false)}
      <button
        type="button"
        class="absolute bottom-2 right-2 grid size-9 cursor-pointer place-items-center rounded-full bg-fg text-bg-dark opacity-0 shadow-menu transition-all duration-150 group-hover:opacity-100 focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
        aria-label="Play {item.title}"
        onclick={(e) => playYtmTopAction(e, item)}
      >
        <Play size="15" weight="fill" class="translate-x-[1px]" />
      </button>
    </div>
    <span class="mt-2.5 truncate font-display text-[14px] font-bold leading-snug text-fg">
      {item.title}
    </span>
    <span class="mt-0.5 truncate text-[12px] text-muted">
      {item.subtitle || item.kind}
    </span>
  </div>
{/snippet}

{#snippet ytmArtistCard(item: YTMSearchItem)}
  <button
    type="button"
    class="group card-tile flex cursor-pointer flex-col items-center rounded-xl p-2.5 text-center transition-colors hover:bg-row-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
    onclick={() => activateYtmItem(item)}
  >
    <div class="w-full px-1">
      {@render ytmThumb(item, 156, true, false)}
    </div>
    <span class="mt-2.5 w-full truncate font-display text-[14px] font-bold leading-snug text-fg">
      {item.title}
    </span>
    <span class="mt-0.5 w-full truncate text-[12px] text-muted">
      {item.subtitle || "Artist"}
    </span>
  </button>
{/snippet}

{#snippet ytmVideoCard(item: YTMSearchItem)}
  <div
    role="button"
    tabindex="0"
    class="group card-tile flex cursor-pointer flex-col rounded-xl p-2 text-left transition-colors hover:bg-row-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
    onclick={() => activateYtmItem(item)}
    onkeydown={(e) => {
      if (e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        activateYtmItem(item);
      }
    }}
    oncontextmenu={(e) => openYtmItemMenu(e, item)}
  >
    <div class="relative w-full">
      {@render ytmThumb(item, 240, true, true)}
      {#if item.durationMs && item.durationMs > 0}
        <span class="absolute bottom-2 right-2 rounded bg-bg-dark/85 px-1.5 py-0.5 text-[11px] font-medium tabular-nums text-fg">
          {formatTime(item.durationMs)}
        </span>
      {/if}
    </div>
    <span class="mt-2 line-clamp-2 font-display text-[14px] font-bold leading-snug text-fg">
      {item.title}
    </span>
    <span class="mt-0.5 truncate text-[12px] text-muted">
      {item.artist || item.subtitle || "Video"}
    </span>
  </div>
{/snippet}

{#snippet libraryTrackRow(track: Track, showAlbumCol = true)}
  {@const playing = isTrackPlaying(track.ref)}
  <div
    role="button"
    tabindex="0"
    class="group flex h-[56px] w-full cursor-pointer items-center gap-3 rounded-lg px-2 text-left transition-colors hover:bg-row-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
    onclick={() => activateLibraryTrack(track)}
    onkeydown={(e) => {
      if (e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        activateLibraryTrack(track);
      }
    }}
    oncontextmenu={(e) => openLibraryTrackMenu(e, track)}
  >
    <Cover id={track.coverId} src={track.imageUrl ?? ""} size={42} radius={6} class="shrink-0" />
    <div class="flex min-w-0 flex-1 flex-col gap-0.5">
      <span class="truncate font-content text-[14px] font-medium leading-tight {playing ? 'text-accent' : 'text-fg'}">
        {track.title}
      </span>
      <span class="flex items-center gap-1.5 text-[12px] leading-tight text-muted">
        {#if isYtm && track.ref.startsWith("ytm:") && track.artist}
          <span
            role="link"
            tabindex="0"
            class="w-fit max-w-full cursor-pointer truncate transition-colors hover:text-fg hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
            onclick={(e) => {
              e.stopPropagation();
              rememberCurrentQuery();
              onopenYtmArtist("", track.ref, track.artist);
            }}
            onkeydown={(e) => {
              if (e.key === "Enter" || e.key === " ") {
                e.preventDefault();
                e.stopPropagation();
                rememberCurrentQuery();
                onopenYtmArtist("", track.ref, track.artist);
              }
            }}
          >
            {track.artist}
          </span>
        {:else}
          <span class="truncate">{track.artist || track.album}</span>
        {/if}
      </span>
    </div>
    {#if showAlbumCol && track.album && track.album.toLowerCase() !== track.title.toLowerCase()}
      <span class="hidden w-[32%] shrink-0 truncate text-[12px] text-muted @min-[960px]:block">
        {track.album}
      </span>
    {/if}
    {#if track.durationMs > 0}
      <span class="shrink-0 text-[12px] tabular-nums text-muted">
        {formatTime(track.durationMs)}
      </span>
    {/if}
    <button
      type="button"
      class="grid size-7 shrink-0 cursor-pointer place-items-center rounded-md text-muted opacity-0 transition-opacity hover:bg-hover hover:text-fg focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus group-hover:opacity-100"
      aria-label="More options for {track.title}"
      onclick={(e) => {
        e.stopPropagation();
        openLibraryTrackMenu(e, track);
      }}
    >
      <DotsThree size="18" weight="bold" />
    </button>
  </div>
{/snippet}

{#snippet libraryAlbumCard(album: Album)}
  <div
    role="button"
    tabindex="0"
    class="group card-tile flex cursor-pointer flex-col rounded-xl p-2 text-left transition-colors hover:bg-row-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
    onclick={() => activateLibraryAlbum(album)}
    onkeydown={(e) => {
      if (e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        activateLibraryAlbum(album);
      }
    }}
    oncontextmenu={(e) => openLibraryAlbumMenu(e, album)}
  >
    <div class="relative aspect-square w-full overflow-hidden rounded-lg bg-surface">
      <Cover id={album.coverId} src={album.imageUrl ?? ""} size={240} fill radius={0} />
    </div>
    <span class="mt-2.5 truncate font-display text-[14px] font-bold leading-snug text-fg">
      {album.name}
    </span>
    <span class="mt-0.5 truncate text-[12px] text-muted">
      {albumSubtitle(album)}
    </span>
  </div>
{/snippet}

{#snippet libraryArtistRow(artist: Artist)}
  <button
    type="button"
    class="group flex h-[56px] w-full cursor-pointer items-center gap-3 rounded-lg px-2 text-left transition-colors hover:bg-row-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
    onclick={() => activateLibraryArtist(artist)}
  >
    {#if artist.coverId || artist.imageUrl}
      <Cover id={artist.coverId} src={artist.imageUrl ?? ""} size={44} radius={999} class="shrink-0" />
    {:else}
      <span class="grid size-[44px] shrink-0 place-items-center rounded-full bg-surface text-muted" aria-hidden="true">
        <User size="20" />
      </span>
    {/if}
    <span class="flex min-w-0 flex-1 flex-col gap-0.5">
      <span class="truncate font-content text-[14px] font-semibold leading-tight text-fg">
        {artist.name}
      </span>
      <span class="truncate text-[12px] leading-tight text-muted">
        {artistSubtitle(artist)}
      </span>
    </span>
    <CaretRight size="14" class="shrink-0 text-muted opacity-0 transition-opacity group-hover:opacity-100" />
  </button>
{/snippet}

{#snippet libraryArtistCard(artist: Artist)}
  <button
    type="button"
    class="group card-tile flex cursor-pointer flex-col items-center rounded-xl p-2.5 text-center transition-colors hover:bg-row-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
    onclick={() => activateLibraryArtist(artist)}
  >
    <span class="relative aspect-square w-full overflow-hidden rounded-full bg-surface">
      {#if artist.coverId || artist.imageUrl}
        <Cover id={artist.coverId} src={artist.imageUrl ?? ""} size={200} fill radius={999} />
      {:else}
        <span class="grid size-full place-items-center text-muted" aria-hidden="true">
          <User size="44" />
        </span>
      {/if}
    </span>
    <span class="mt-2.5 w-full truncate font-display text-[14px] font-bold leading-snug text-fg">
      {artist.name}
    </span>
    <span class="mt-0.5 w-full truncate text-[12px] text-muted">
      {artistSubtitle(artist)}
    </span>
  </button>
{/snippet}

{#snippet libraryPlaylistCard(list: Playlist)}
  {@const coverId = list.coverId || list.coverIds?.[0] || ""}
  <div
    role="button"
    tabindex="0"
    class="group card-tile flex cursor-pointer flex-col rounded-xl p-2 text-left transition-colors hover:bg-row-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
    onclick={() => activateLibraryPlaylist(list)}
    onkeydown={(e) => {
      if (e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        activateLibraryPlaylist(list);
      }
    }}
    oncontextmenu={(e) => openLibraryPlaylistMenu(e, list)}
  >
    <div class="relative aspect-square w-full overflow-hidden rounded-lg bg-surface">
      {#if coverId}
        <Cover id={coverId} size={240} fill radius={0} />
      {:else}
        <span class="grid size-full place-items-center text-muted" aria-hidden="true">
          <PlaylistIcon size="40" />
        </span>
      {/if}
    </div>
    <span class="mt-2.5 truncate font-display text-[14px] font-bold leading-snug text-fg">
      {list.name}
    </span>
    <span class="mt-0.5 truncate text-[12px] text-muted">
      {playlistSubtitle(list)}
    </span>
  </div>
{/snippet}

{#snippet libraryMixedRow(row: { kind: "track"; track: Track } | { kind: "album"; album: Album } | { kind: "artist"; artist: Artist } | { kind: "playlist"; playlist: Playlist })}
  {#if row.kind === "track"}
    {@render libraryTrackRow(row.track, false)}
  {:else if row.kind === "album"}
    <div
      role="button"
      tabindex="0"
      class="group flex h-[56px] w-full cursor-pointer items-center gap-3 rounded-lg px-2 text-left transition-colors hover:bg-row-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
      onclick={() => activateLibraryAlbum(row.album)}
      onkeydown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          activateLibraryAlbum(row.album);
        }
      }}
      oncontextmenu={(e) => openLibraryAlbumMenu(e, row.album)}
    >
      <Cover id={row.album.coverId} src={row.album.imageUrl ?? ""} size={42} radius={6} class="shrink-0" />
      <div class="flex min-w-0 flex-1 flex-col gap-0.5">
        <span class="truncate font-content text-[14px] font-medium leading-tight text-fg">{row.album.name}</span>
        <span class="truncate text-[12px] leading-tight text-muted">Album · {albumSubtitle(row.album)}</span>
      </div>
    </div>
  {:else if row.kind === "artist"}
    {@render libraryArtistRow(row.artist)}
  {:else}
    {@const coverId = row.playlist.coverId || row.playlist.coverIds?.[0] || ""}
    <div
      role="button"
      tabindex="0"
      class="group flex h-[56px] w-full cursor-pointer items-center gap-3 rounded-lg px-2 text-left transition-colors hover:bg-row-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
      onclick={() => activateLibraryPlaylist(row.playlist)}
      onkeydown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          activateLibraryPlaylist(row.playlist);
        }
      }}
      oncontextmenu={(e) => openLibraryPlaylistMenu(e, row.playlist)}
    >
      {#if coverId}
        <Cover id={coverId} size={42} radius={6} class="shrink-0" />
      {:else}
        <span class="grid size-[42px] shrink-0 place-items-center rounded-[6px] bg-surface text-muted" aria-hidden="true">
          <PlaylistIcon size="20" />
        </span>
      {/if}
      <div class="flex min-w-0 flex-1 flex-col gap-0.5">
        <span class="truncate font-content text-[14px] font-medium leading-tight text-fg">{row.playlist.name}</span>
        <span class="truncate text-[12px] leading-tight text-muted">Playlist · {playlistSubtitle(row.playlist)}</span>
      </div>
    </div>
  {/if}
{/snippet}

{#snippet sectionHeader(title: string, targetFilter: SearchFilter | null, countLabel = "")}
  <div class="mb-2 flex items-center justify-between gap-2 px-1">
    <h2 class="font-display text-[17px] font-bold text-fg">{title}</h2>
    {#if targetFilter}
      <button
        type="button"
        class="inline-flex cursor-pointer items-center gap-1 rounded-full px-2.5 py-1 text-[12px] font-medium text-muted transition-colors hover:bg-hover hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
        onclick={() => pickFilter(targetFilter)}
      >
        <span>{countLabel || "See all"}</span>
        <CaretRight size="12" weight="bold" />
      </button>
    {/if}
  </div>
{/snippet}

<div class="relative flex h-full min-h-0 flex-col [container-type:inline-size]">
  <div
    id="search-page-scroll"
    bind:this={scrollerEl}
    onscroll={saveScroll}
    class="scroll-none min-h-0 flex-1 overflow-y-auto px-7 pb-10 pt-6"
  >
    <div bind:this={smoothInnerEl} class="mx-auto flex min-h-full w-full max-w-[1440px] flex-col">
      {#if !library}
        <h1 class="font-display text-[36px] font-bold leading-none text-fg">Search</h1>
        <div class="mt-6 flex max-w-[440px] flex-col items-start gap-3 rounded-xl border border-line bg-bg p-5">
          <p class="text-[14px] text-fg">No library selected.</p>
          <p class="text-[12px] text-muted">
            Create or connect a library to search your music or YouTube Music.
          </p>
          <button
            type="button"
            class="cursor-pointer rounded-md bg-fg px-3.5 py-2 text-[12px] font-medium text-bg-dark transition-opacity hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
            onclick={oncreateLibrary}
          >
            Create library
          </button>
        </div>
      {:else}
        <div bind:this={searchBoxEl} class="relative w-full">
          <div
            class="flex h-[48px] w-full items-center gap-3 rounded-full border border-line/70 bg-surface px-5 transition-colors focus-within:border-focus focus-within:ring-2 focus-within:ring-focus"
          >
            <MagnifyingGlass size="18" class="shrink-0 text-muted" aria-hidden="true" />
            <input
              bind:this={inputEl}
              type="text"
              value={query}
              oninput={handleInput}
              onfocus={handleInputFocus}
              onkeydown={handleInputKeydown}
              class="min-w-0 flex-1 bg-transparent text-[15px] text-fg outline-none! placeholder:text-muted"
              placeholder={isYtm
                ? "Songs, artists, albums, playlists, or a YouTube link"
                : "Search songs, albums, artists, and playlists"}
              aria-label="Search"
              role="combobox"
              aria-expanded={showDropdown}
              aria-controls="search-suggestions-listbox"
              aria-activedescendant={showDropdown && dropdownIndex >= 0
                ? `search-suggestion-${dropdownIndex}`
                : undefined}
              autocomplete="off"
              spellcheck="false"
            />
            {#if query !== ""}
              <button
                type="button"
                class="grid size-7 shrink-0 cursor-pointer place-items-center rounded-full text-muted transition-colors hover:bg-hover hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                aria-label="Clear search"
                onclick={clearQuery}
              >
                <X size="15" weight="bold" />
              </button>
            {/if}
          </div>

          {#if showDropdown}
            <ul
              id="search-suggestions-listbox"
              role="listbox"
              aria-label="Search suggestions"
              class="absolute left-0 right-0 top-[calc(100%+6px)] z-30 overflow-hidden rounded-xl border border-line bg-surface py-1.5 shadow-menu"
            >
              {#each dropdownItems as item, i (`${item.kind}:${item.text}`)}
                {@const parts = splitSuggestionHighlight(item.text, trimmedQuery)}
                <li
                  id={`search-suggestion-${i}`}
                  role="option"
                  aria-selected={i === dropdownIndex}
                  class="group flex h-[40px] items-center gap-3 px-4 transition-colors {i === dropdownIndex
                    ? 'bg-selected'
                    : 'hover:bg-row-hover'}"
                  onmouseenter={() => (dropdownIndex = i)}
                  onmousedown={(e) => {
                    e.preventDefault();
                    submitNow(item.text);
                  }}
                >
                  {#if item.kind === "history"}
                    <ClockCounterClockwise size="17" class="shrink-0 text-muted" aria-hidden="true" />
                  {:else}
                    <MagnifyingGlass size="16" class="shrink-0 text-muted" aria-hidden="true" />
                  {/if}
                  <span class="min-w-0 flex-1 truncate font-content text-[14px] text-fg">
                    {#if parts.prefix}
                      <span class="font-normal">{parts.prefix}</span><span class="font-semibold">{parts.rest}</span>
                    {:else}
                      <span class="font-semibold">{parts.rest}</span>
                    {/if}
                  </span>
                  {#if item.kind === "history" && item.historyIndex !== undefined}
                    <button
                      type="button"
                      class="grid size-7 shrink-0 cursor-pointer place-items-center rounded-full text-muted opacity-0 transition-opacity hover:bg-hover hover:text-fg focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus group-hover:opacity-100"
                      aria-label="Remove {item.text} from search history"
                      title="Remove"
                      onmousedown={(e) => {
                        e.preventDefault();
                        e.stopPropagation();
                        void forgetLibrarySearchHistory(activeLibraryId, item.historyIndex!);
                      }}
                    >
                      <X size="13" weight="bold" />
                    </button>
                  {/if}
                </li>
              {/each}
            </ul>
          {/if}
        </div>

        {#if trimmedQuery === ""}
          <div class="mt-7 flex flex-col gap-7">
            {#if history.length > 0}
              <section aria-label="Recent searches">
                <div class="mb-3 flex items-center justify-between">
                  <h2 class="font-display text-[17px] font-bold text-fg">Recent Searches</h2>
                  <button
                    type="button"
                    class="cursor-pointer rounded-md px-2 py-1 text-[12px] font-medium text-muted transition-colors hover:bg-hover hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                    onclick={handleClearRecentHistory}
                  >
                    Clear
                  </button>
                </div>
                <div class="flex flex-wrap items-center gap-2" role="list">
                  {#each history as item, i (item)}
                    <div
                      role="listitem"
                      class="group inline-flex h-8 items-center gap-1 rounded-full border border-line/60 bg-surface pl-3.5 pr-1.5 transition-colors hover:bg-hover"
                    >
                      <button
                        type="button"
                        class="cursor-pointer text-[13px] font-semibold text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus rounded-sm"
                        onclick={() => submitNow(item)}
                      >
                        {item}
                      </button>
                      <button
                        type="button"
                        class="grid size-5 cursor-pointer place-items-center rounded-full text-muted opacity-70 transition-opacity hover:bg-bg/60 hover:text-fg hover:opacity-100 focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                        aria-label="Remove {item} from search history"
                        title="Remove"
                        onclick={() => void forgetLibrarySearchHistory(activeLibraryId, i)}
                      >
                        <X size="11" weight="bold" />
                      </button>
                    </div>
                  {/each}
                </div>
              </section>
            {/if}

            {#if visibleRecentResults.length > 0}
              <section aria-label="Recent results">
                <div class="mb-2 flex items-center justify-between">
                  <h2 class="font-display text-[17px] font-bold text-fg">Recent Results</h2>
                  <button
                    type="button"
                    class="cursor-pointer rounded-md px-2 py-1 text-[12px] font-medium text-muted transition-colors hover:bg-hover hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                    onclick={() => {
                      recentResults = [];
                      saveRecentSearchResults(activeLibraryId, []);
                    }}
                  >
                    Clear
                  </button>
                </div>
                <div class="flex flex-col gap-0.5" role="list">
                  {#each visibleRecentResults as entry (entry.key)}
                    <div
                      role="listitem"
                      class="group flex h-[56px] w-full items-center gap-3 rounded-lg px-2 transition-colors hover:bg-row-hover"
                    >
                      <button
                        type="button"
                        class="flex min-w-0 flex-1 cursor-pointer items-center gap-3 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus rounded-md"
                        onclick={() => activateRecentResult(entry)}
                      >
                        {#if entry.source === "ytm"}
                          {@render ytmThumb(
                            { id: entry.id, kind: entry.kind },
                            42,
                            false,
                            false,
                            entry.imageUrl ? resizeRemoteArtUrl(entry.imageUrl, 42) : ytmArtSrc(entry, 42),
                          )}
                        {:else if entry.coverId || entry.imageUrl}
                          <Cover
                            id={entry.coverId ?? ""}
                            src={entry.imageUrl ?? ""}
                            size={42}
                            radius={entry.kind === "Artist" ? 999 : 6}
                            class="shrink-0"
                          />
                        {:else}
                          <span
                            class="grid size-[42px] shrink-0 place-items-center bg-surface text-muted {entry.kind === 'Artist'
                              ? 'rounded-full'
                              : 'rounded-[6px]'}"
                          >
                            {#if entry.kind === "Artist"}
                              <User size="18" />
                            {:else if entry.kind === "Playlist"}
                              <PlaylistIcon size="18" />
                            {:else}
                              <MusicNote size="18" />
                            {/if}
                          </span>
                        {/if}
                        <span class="flex min-w-0 flex-1 flex-col gap-0.5">
                          <span class="truncate font-content text-[14px] font-semibold leading-tight text-fg">
                            {entry.title}
                          </span>
                          <span class="truncate text-[12px] leading-tight text-muted">
                            {entry.subtitle}
                          </span>
                        </span>
                        <span class="shrink-0 rounded-md bg-surface px-2.5 py-1 text-[11px] font-medium text-muted">
                          {recentKindBadge(entry.kind)}
                        </span>
                      </button>
                      <button
                        type="button"
                        class="grid size-7 shrink-0 cursor-pointer place-items-center rounded-full text-muted opacity-0 transition-opacity hover:bg-hover hover:text-fg focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus group-hover:opacity-100"
                        aria-label="Remove {entry.title} from recent results"
                        title="Remove"
                        onclick={() => removeRecentResult(entry.key)}
                      >
                        <X size="13" weight="bold" />
                      </button>
                    </div>
                  {/each}
                </div>
              </section>
            {/if}

            {#if history.length === 0 && visibleRecentResults.length === 0}
              <p class="px-1 text-[13px] text-muted">
                {isYtm
                  ? "Search your library and YouTube Music, or paste a YouTube song or playlist link."
                  : `Search songs, albums, artists, and playlists in ${library.name}.`}
              </p>
            {/if}
          </div>
        {:else}
          {#if !isUrl}
            <div
              class="mt-5 flex items-center gap-6 border-b border-line/80"
              role="tablist"
              aria-label="Search filters"
            >
              {#each filters as tabOption (tabOption.id)}
                {@const active = filter === tabOption.id}
                {@const count = tabCount(tabOption.id)}
                <button
                  type="button"
                  role="tab"
                  aria-selected={active}
                  class="relative flex cursor-pointer items-baseline gap-1 pb-2.5 text-[16px] font-display font-bold transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {active
                    ? 'text-fg'
                    : 'text-muted hover:text-fg'}"
                  onclick={() => pickFilter(tabOption.id)}
                >
                  <span>{tabOption.label}</span>
                  {#if count !== null}
                    <span class="text-[11px] font-sans font-medium tabular-nums text-muted">{count}</span>
                  {/if}
                  {#if active}
                    <span class="absolute bottom-0 left-0 right-0 h-[2px] rounded-full bg-fg"></span>
                  {/if}
                </button>
              {/each}
            </div>
          {/if}

          {#if isYtm && !isUrl && ytmCorrection !== ""}
            <div class="mt-4 flex items-center gap-2 px-1 text-[13px] text-muted">
              <span>Did you mean</span>
              <button
                type="button"
                class="cursor-pointer rounded-full bg-surface px-3 py-1 text-[13px] font-semibold text-fg transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                onclick={() => submitNow(ytmCorrection)}
              >
                {ytmCorrection}
              </button>
            </div>
          {/if}

          <div class="mt-6 flex flex-1 flex-col gap-7">
            {#if isYtm}
              {#if isUrl}
                {#if view.ytmLoading && !ytmTop && ytmItems.length === 0}
                  <div class="flex flex-1 items-center justify-center py-12">
                    <LoadingSpinner label="Resolving YouTube link..." />
                  </div>
                {:else if view.ytmError !== ""}
                  <div class="flex max-w-[640px] items-start gap-3 rounded-xl border border-line bg-bg p-4" role="alert">
                    <WarningCircle size="18" class="mt-0.5 shrink-0 text-danger" />
                    <div class="min-w-0 flex-1">
                      <p class="text-[13px] font-medium text-fg">Could not load this YouTube link</p>
                      <p class="mt-0.5 text-[12px] text-muted">{view.ytmError}</p>
                    </div>
                    <button
                      type="button"
                      class="cursor-pointer rounded-md bg-surface px-3 py-1.5 text-[12px] font-medium text-fg hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                      onclick={() => submitNow()}
                    >
                      Retry
                    </button>
                  </div>
                {:else}
                  {#if ytmTop}
                    <section class="max-w-[720px]">
                      <h2 class="mb-2 px-1 font-display text-[17px] font-bold text-fg">Direct link</h2>
                      {@render ytmTopCard(ytmTop)}
                    </section>
                  {/if}
                  {#if ytmItems.length > 0}
                    <section class="max-w-[720px]">
                      <h2 class="mb-2 px-1 font-display text-[17px] font-bold text-fg">From this link</h2>
                      {#each ytmItems as item (item.kind + ":" + item.id)}
                        {@render ytmSongRow(item, false)}
                      {/each}
                    </section>
                  {/if}
                {/if}
              {:else}
                {#if view.ytmError !== ""}
                  <div class="flex max-w-[640px] items-start gap-3 rounded-xl border border-line bg-bg p-4" role="alert">
                    <WarningCircle size="18" class="mt-0.5 shrink-0 text-danger" />
                    <div class="min-w-0 flex-1">
                      <p class="text-[13px] font-medium text-fg">YouTube Music search failed</p>
                      <p class="mt-0.5 text-[12px] text-muted">{view.ytmError}</p>
                    </div>
                    <button
                      type="button"
                      class="cursor-pointer rounded-md bg-surface px-3 py-1.5 text-[12px] font-medium text-fg hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                      onclick={() => submitNow()}
                    >
                      Retry
                    </button>
                  </div>
                {/if}

                {#if view.ytmLoading && !ytmTop && ytmSections.length === 0 && ytmItems.length === 0}
                  {#if ytmLibraryRows.length > 0}
                    <section>
                      <h2 class="mb-2 px-1 font-display text-[17px] font-bold text-fg">From your library</h2>
                      <div class="flex flex-col">
                        {#each ytmLibraryRows as row (row.key)}
                          {@render libraryMixedRow(row)}
                        {/each}
                      </div>
                    </section>
                  {/if}
                  <div class="flex flex-1 items-center justify-center py-12">
                    <LoadingSpinner label="Searching YouTube Music..." />
                  </div>
                {:else if filter === "all"}
                  {@const hasLeftTop = Boolean(ytmTop)}
                  {@const hasRightContent = ytmLibraryRows.length > 0 || ytmArtists.length > 0}
                  <div class:opacity-60={view.ytmLoading} class="flex flex-col gap-7 transition-opacity duration-150">
                    {#if hasLeftTop && hasRightContent}
                      <div class="grid grid-cols-1 items-start gap-8 @min-[860px]:grid-cols-2">
                        <div class="flex min-w-0 flex-col gap-7">
                          {#if ytmTop}
                            <section class="flex min-w-0 flex-col">
                              <h2 class="mb-2 px-1 font-display text-[17px] font-bold text-fg">Top result</h2>
                              {@render ytmTopCard(ytmTop)}
                            </section>
                          {/if}
                          {#if ytmSongs.length > 0}
                            <section class="flex min-w-0 flex-col">
                              {@render sectionHeader("Songs", "songs", "See all")}
                              {#each ytmSongs.slice(0, SONG_PREVIEW_LIMIT) as song (song.id)}
                                {@render ytmSongRow(song, false)}
                              {/each}
                            </section>
                          {/if}
                        </div>

                        <div class="flex min-w-0 flex-col gap-7">
                          {#if ytmLibraryRows.length > 0}
                            <section class="flex min-w-0 flex-col">
                              <h2 class="mb-2 px-1 font-display text-[17px] font-bold text-fg">From your library</h2>
                              <div class="flex flex-col">
                                {#each ytmLibraryRows as row (row.key)}
                                  {@render libraryMixedRow(row)}
                                {/each}
                              </div>
                            </section>
                          {/if}
                          {#if ytmArtists.length > 0}
                            <section class="flex min-w-0 flex-col">
                              {@render sectionHeader("Artists", "artists", "See all")}
                              {#each ytmArtists.slice(0, ARTIST_PREVIEW_LIMIT) as artist (artist.id)}
                                {@render ytmArtistRow(artist)}
                              {/each}
                            </section>
                          {/if}
                        </div>
                      </div>
                    {:else if hasLeftTop && ytmSongs.length > 0}
                      <div class="grid grid-cols-1 items-start gap-8 @min-[860px]:grid-cols-2">
                        <section class="flex min-w-0 flex-col">
                          <h2 class="mb-2 px-1 font-display text-[17px] font-bold text-fg">Top result</h2>
                          {@render ytmTopCard(ytmTop!)}
                        </section>
                        <section class="flex min-w-0 flex-col">
                          {@render sectionHeader("Songs", "songs", "See all")}
                          {#each ytmSongs.slice(0, SONG_PREVIEW_LIMIT) as song (song.id)}
                            {@render ytmSongRow(song, false)}
                          {/each}
                        </section>
                      </div>
                    {:else}
                      {#if ytmTop}
                        <section class="max-w-[720px]">
                          <h2 class="mb-2 px-1 font-display text-[17px] font-bold text-fg">Top result</h2>
                          {@render ytmTopCard(ytmTop)}
                        </section>
                      {/if}
                      {#if ytmLibraryRows.length > 0}
                        <section>
                          <h2 class="mb-2 px-1 font-display text-[17px] font-bold text-fg">From your library</h2>
                          {#each ytmLibraryRows as row (row.key)}
                            {@render libraryMixedRow(row)}
                          {/each}
                        </section>
                      {/if}
                      {#if ytmSongs.length > 0 && ytmArtists.length > 0}
                        <div class="grid grid-cols-1 items-start gap-8 @min-[860px]:grid-cols-2">
                          <section class="flex min-w-0 flex-col">
                            {@render sectionHeader("Songs", "songs", "See all")}
                            {#each ytmSongs.slice(0, SONG_PREVIEW_LIMIT) as song (song.id)}
                              {@render ytmSongRow(song, false)}
                            {/each}
                          </section>
                          <section class="flex min-w-0 flex-col">
                            {@render sectionHeader("Artists", "artists", "See all")}
                            {#each ytmArtists.slice(0, ARTIST_PREVIEW_LIMIT) as artist (artist.id)}
                              {@render ytmArtistRow(artist)}
                            {/each}
                          </section>
                        </div>
                      {:else if ytmSongs.length > 0}
                        <section>
                          {@render sectionHeader("Songs", "songs", "See all")}
                          {#each ytmSongs.slice(0, SONG_PREVIEW_LIMIT) as song (song.id)}
                            {@render ytmSongRow(song, true)}
                          {/each}
                        </section>
                      {:else if ytmArtists.length > 0}
                        <section>
                          {@render sectionHeader("Artists", "artists", "See all")}
                          <div class="grid grid-cols-[repeat(auto-fill,minmax(156px,1fr))] gap-3">
                            {#each ytmArtists.slice(0, CARD_PREVIEW_LIMIT) as artist (artist.id)}
                              {@render ytmArtistCard(artist)}
                            {/each}
                          </div>
                        </section>
                      {/if}
                    {/if}

                    {#if ytmAlbums.length > 0}
                      <section>
                        {@render sectionHeader("Albums", "albums", "See all")}
                        <div class="grid grid-cols-[repeat(auto-fill,minmax(164px,1fr))] gap-4">
                          {#each ytmAlbums.slice(0, CARD_PREVIEW_LIMIT) as album (album.id)}
                            {@render ytmSquareCard(album)}
                          {/each}
                        </div>
                      </section>
                    {/if}

                    {#if ytmPlaylists.length > 0}
                      <section>
                        {@render sectionHeader("Playlists", "playlists", "See all")}
                        <div class="grid grid-cols-[repeat(auto-fill,minmax(164px,1fr))] gap-4">
                          {#each ytmPlaylists.slice(0, CARD_PREVIEW_LIMIT) as pl (pl.id)}
                            {@render ytmSquareCard(pl)}
                          {/each}
                        </div>
                      </section>
                    {/if}

                    {#if ytmVideos.length > 0}
                      <section>
                        {@render sectionHeader("Videos", "videos", "See all")}
                        <div class="grid grid-cols-[repeat(auto-fill,minmax(230px,1fr))] gap-4">
                          {#each ytmVideos.slice(0, 6) as video (video.id)}
                            {@render ytmVideoCard(video)}
                          {/each}
                        </div>
                      </section>
                    {/if}
                  </div>
                {:else}
                  <div class:opacity-60={view.ytmLoading} class="flex flex-col gap-6 transition-opacity duration-150">
                    {#if ytmLibraryRows.length > 0}
                      <section>
                        <h2 class="mb-2 px-1 font-display text-[17px] font-bold text-fg">From your library</h2>
                        {#if filter === "albums"}
                          <div class="grid grid-cols-[repeat(auto-fill,minmax(164px,1fr))] gap-4">
                            {#each ytmLibraryRows as row (row.key)}
                              {#if row.kind === "album"}
                                {@render libraryAlbumCard(row.album)}
                              {/if}
                            {/each}
                          </div>
                        {:else if filter === "playlists"}
                          <div class="grid grid-cols-[repeat(auto-fill,minmax(164px,1fr))] gap-4">
                            {#each ytmLibraryRows as row (row.key)}
                              {#if row.kind === "playlist"}
                                {@render libraryPlaylistCard(row.playlist)}
                              {/if}
                            {/each}
                          </div>
                        {:else if filter === "artists"}
                          <div class="grid grid-cols-[repeat(auto-fill,minmax(156px,1fr))] gap-3">
                            {#each ytmLibraryRows as row (row.key)}
                              {#if row.kind === "artist"}
                                {@render libraryArtistCard(row.artist)}
                              {/if}
                            {/each}
                          </div>
                        {:else}
                          {#each ytmLibraryRows as row (row.key)}
                            {#if row.kind === "track"}
                              {@render libraryTrackRow(row.track, true)}
                            {/if}
                          {/each}
                        {/if}
                      </section>
                    {/if}

                    {#if ytmItems.length > 0}
                      <section>
                        {#if ytmLibraryRows.length > 0}
                          <h2 class="mb-2 px-1 font-display text-[17px] font-bold text-fg">YouTube Music</h2>
                        {/if}
                        {#if filter === "albums" || filter === "playlists"}
                          <div class="grid grid-cols-[repeat(auto-fill,minmax(164px,1fr))] gap-4">
                            {#each ytmItems as item (item.kind + ":" + item.id)}
                              {@render ytmSquareCard(item)}
                            {/each}
                          </div>
                        {:else if filter === "artists"}
                          <div class="grid grid-cols-[repeat(auto-fill,minmax(156px,1fr))] gap-3">
                            {#each ytmItems as item (item.kind + ":" + item.id)}
                              {@render ytmArtistCard(item)}
                            {/each}
                          </div>
                        {:else if filter === "videos"}
                          <div class="grid grid-cols-[repeat(auto-fill,minmax(230px,1fr))] gap-4">
                            {#each ytmItems as item (item.kind + ":" + item.id)}
                              {@render ytmVideoCard(item)}
                            {/each}
                          </div>
                        {:else}
                          {#each ytmItems as item (item.kind + ":" + item.id)}
                            {@render ytmSongRow(item, true)}
                          {/each}
                        {/if}
                      </section>
                    {/if}

                    {#if ytmContinuation !== ""}
                      <div class="flex justify-center pt-2">
                        <button
                          type="button"
                          disabled={view.ytmLoadingMore}
                          class="inline-flex h-9 cursor-pointer items-center gap-2 rounded-full border border-line bg-surface px-4 text-[13px] font-medium text-fg transition-colors hover:bg-hover disabled:cursor-default disabled:opacity-60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                          onclick={() => void loadMoreYtmPageResults()}
                        >
                          {#if view.ytmLoadingMore}
                            <LoadingSpinner size={14} />
                            <span>Loading more...</span>
                          {:else}
                            <span>Load more</span>
                          {/if}
                        </button>
                      </div>
                    {/if}
                  </div>
                {/if}

                {#if ytmEmptyForView}
                  <p class="px-2 py-4 text-[13px] text-muted">
                    No results for "{trimmedQuery}". Try different words.
                  </p>
                {/if}
              {/if}
            {:else}
              {#if $searchLibraryLoading && !localHasAnyResults}
                <div class="flex flex-1 items-center justify-center py-12">
                  <LoadingSpinner label="Searching {library.name}..." />
                </div>
              {:else if localEmptyForFilter}
                <p class="px-2 py-4 text-[13px] text-muted">
                  No matches in {library.name} for "{trimmedQuery}".
                </p>
              {:else if filter === "all"}
                {#if libraryGroups.tracks.length > 0 && libraryGroups.artists.length > 0}
                  <div class="grid grid-cols-1 gap-8 @min-[860px]:grid-cols-2">
                    <section class="flex min-w-0 flex-col">
                      {@render sectionHeader("Songs", "songs", `All ${libraryGroups.tracks.length}`)}
                      {#each libraryGroups.tracks.slice(0, SONG_PREVIEW_LIMIT) as track (track.ref)}
                        {@render libraryTrackRow(track, false)}
                      {/each}
                    </section>
                    <section class="flex min-w-0 flex-col">
                      {@render sectionHeader("Artists", "artists", `All ${libraryGroups.artists.length}`)}
                      {#each libraryGroups.artists.slice(0, ARTIST_PREVIEW_LIMIT) as artist (artist.id)}
                        {@render libraryArtistRow(artist)}
                      {/each}
                    </section>
                  </div>
                {:else if libraryGroups.tracks.length > 0}
                  <section>
                    {@render sectionHeader("Songs", "songs", `All ${libraryGroups.tracks.length}`)}
                    {#each libraryGroups.tracks.slice(0, SONG_PREVIEW_LIMIT) as track (track.ref)}
                      {@render libraryTrackRow(track, true)}
                    {/each}
                  </section>
                {:else if libraryGroups.artists.length > 0}
                  <section>
                    {@render sectionHeader("Artists", "artists", `All ${libraryGroups.artists.length}`)}
                    <div class="grid grid-cols-[repeat(auto-fill,minmax(156px,1fr))] gap-3">
                      {#each libraryGroups.artists.slice(0, CARD_PREVIEW_LIMIT) as artist (artist.id)}
                        {@render libraryArtistCard(artist)}
                      {/each}
                    </div>
                  </section>
                {/if}

                {#if libraryGroups.albums.length > 0}
                  <section>
                    {@render sectionHeader("Albums", "albums", `All ${libraryGroups.albums.length}`)}
                    <div class="grid grid-cols-[repeat(auto-fill,minmax(164px,1fr))] gap-4">
                      {#each libraryGroups.albums.slice(0, CARD_PREVIEW_LIMIT) as album (album.id)}
                        {@render libraryAlbumCard(album)}
                      {/each}
                    </div>
                  </section>
                {/if}

                {#if libraryGroups.playlists.length > 0}
                  <section>
                    {@render sectionHeader("Playlists", "playlists", `All ${libraryGroups.playlists.length}`)}
                    <div class="grid grid-cols-[repeat(auto-fill,minmax(164px,1fr))] gap-4">
                      {#each libraryGroups.playlists.slice(0, CARD_PREVIEW_LIMIT) as list (list.id)}
                        {@render libraryPlaylistCard(list)}
                      {/each}
                    </div>
                  </section>
                {/if}
              {:else if filter === "songs"}
                <section>
                  {#each libraryGroups.tracks as track (track.ref)}
                    {@render libraryTrackRow(track, true)}
                  {/each}
                </section>
              {:else if filter === "albums"}
                <section class="grid grid-cols-[repeat(auto-fill,minmax(164px,1fr))] gap-4">
                  {#each libraryGroups.albums as album (album.id)}
                    {@render libraryAlbumCard(album)}
                  {/each}
                </section>
              {:else if filter === "artists"}
                <section class="grid grid-cols-[repeat(auto-fill,minmax(156px,1fr))] gap-3">
                  {#each libraryGroups.artists as artist (artist.id)}
                    {@render libraryArtistCard(artist)}
                  {/each}
                </section>
              {:else if filter === "playlists"}
                <section class="grid grid-cols-[repeat(auto-fill,minmax(164px,1fr))] gap-4">
                  {#each libraryGroups.playlists as list (list.id)}
                    {@render libraryPlaylistCard(list)}
                  {/each}
                </section>
              {/if}
            {/if}
          </div>
        {/if}
      {/if}
    </div>
  </div>
  <ScrollBar
    target={scrollerEl ?? undefined}
    controlsId="search-page-scroll"
    label="Search page scroll"
    contentKey={`${activeLibraryId}:${trimmedQuery}:${filter}:${ytmItems.length}:${ytmSections.length}:${libraryGroups.tracks.length}`}
  />
</div>
