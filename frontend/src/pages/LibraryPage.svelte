<script module lang="ts">
  // Scroll positions survive the page unmounting for a playlist or artist view.
  // The map keys by library and filter, so returning shows the last position
  // in that library and tab instead of another one's.
  const libraryScrollPositions = new Map<string, number>();

  function libraryScrollKey(libraryId: string, filterName: string): string {
    return `${libraryId}\0${filterName}`;
  }
</script>

<script lang="ts">
  import { tick } from "svelte";
  import { trackList } from "../lib/track-selection";
  import { fade } from "svelte/transition";
  import CaretDown from "phosphor-svelte/lib/CaretDown";
  import Clock from "phosphor-svelte/lib/Clock";
  import Heart from "phosphor-svelte/lib/Heart";
  import MagnifyingGlass from "phosphor-svelte/lib/MagnifyingGlass";
  import Play from "phosphor-svelte/lib/Play";
  import Plus from "phosphor-svelte/lib/Plus";
  import WarningCircle from "phosphor-svelte/lib/WarningCircle";
  import X from "phosphor-svelte/lib/X";
  import { activityStore } from "../lib/activity";
  import { formatHistoryDate, formatTime } from "../lib/format";
  import { showToast } from "../lib/toast";
  import type { Album, Artist, HistoryEntry, HistoryResult, LibraryInfo, Playlist, Shelf, Track } from "../lib/types";
  import AlbumCard from "../lib/ui/AlbumCard.svelte";
  import BigArtistCard from "../lib/ui/BigArtistCard.svelte";
  import Chip from "../lib/ui/Chip.svelte";
  import Cover from "../lib/ui/Cover.svelte";
  import LibraryActivity from "../lib/ui/LibraryActivity.svelte";
  import LoadingSpinner from "../lib/ui/LoadingSpinner.svelte";
  import ScrollBar from "../lib/ui/ScrollBar.svelte";
  import { SmoothScroll } from "../lib/ui/smooth-scroll";
  import type { LibraryAuthStatus } from "../lib/auth";
  import PlaylistCard from "../lib/ui/PlaylistCard.svelte";
  import PlaylistView from "../lib/ui/PlaylistView.svelte";
  import TrackTile from "../lib/ui/TrackTile.svelte";
  import { openContextMenu } from "../lib/ui/context-menu.svelte";
  import {
    albumGridMetrics,
    TRACK_OVERSCAN,
    TRACK_PREFETCH_AHEAD,
    TRACK_ROW_HEIGHT,
    computeVirtualWindow,
    formatTrackYear,
    hasTrackYears,
    shouldLoadMoreTracks,
    virtualWindowChanged,
  } from "../lib/ui/virtual-list";
  import { historyEntryToTrack, librarySyncRev, setTrackQuery } from "../lib/library";
  import { PLAYLIST_SORTS } from "../lib/playlist-view";
  import DownloadSimple from "phosphor-svelte/lib/DownloadSimple";
  import { stabilizeSyncedOrder } from "../lib/catalogue-order";
  import { matchesSearchQuery } from "../lib/search-query";
  import { sessionState } from "../lib/store";
  import { orderPinned, type Pin } from "../lib/pins";

  let {
    library = null,
    shelves = [],
    filter = "all",
    loading = false,
    activePlaylist = null,
    playlistTracks = [],
    playlistLoading = false,
    playlistError = "",
    currentPath = "",
    playlistActive = false,
    playlistPlaying = false,
    authStatus = null,
    onresignin,
    onfilter = (_f: string) => {},
    onadd = () => {},
    onrefresh = () => {},
    oncreateLibrary = () => {},
    onimportFolder = () => {},
    onimportYTM = () => {},
    onopenAlbum = (_a: Album) => {},
    onplayAlbum = (_a: Album) => {},
    onopenArtist = (_a: Artist) => {},
    onopenTrackArtist,
    onplay = (_t: Track) => {},
    onopenPlaylist = (_list: Playlist) => {},
    onplayPlaylistCard = (_list: Playlist) => {},
    onclosePlaylist = () => {},
    onretryPlaylist = () => {},
    onplayPlaylist = (_tracks: Track[]) => {},
    onaddNextTracks = (_tracks: Track[]) => {},
    onaddQueueTracks = (_tracks: Track[]) => {},
    ontogglePlaylistPause = () => {},
    onplayPlaylistTrack = (_track: Track, _index: number, _ordered: Track[]) => {},
    onlikeTrack = (_track: Track, _liked: boolean) => {},
    onrenamePlaylist = (_list: Playlist) => {},
    onloadMoreTracks = (_minLoaded?: number) => {},
    onloadMoreArtists = () => {},
    onloadMoreAlbums = () => {},
    onloadHistory = async (_libraryId: string, _limit: number, _offset: number) =>
      ({ entries: [], total: 0 }) as HistoryResult,
    ondeleteHistory = async (_ids: number[]) => {},
    onsyncHistory,
  }: {
    library?: LibraryInfo | null;
    shelves?: Shelf[];
    filter?: string;
    loading?: boolean;
    activePlaylist?: Playlist | null;
    playlistTracks?: Track[];
    playlistLoading?: boolean;
    playlistError?: string;
    currentPath?: string;
    playlistActive?: boolean;
    playlistPlaying?: boolean;
    authStatus?: LibraryAuthStatus | null;
    onresignin?: () => void;
    onfilter?: (f: string) => void;
    onadd?: () => void;
    onrefresh?: () => boolean | Promise<boolean> | void;
    oncreateLibrary?: () => void;
    onimportFolder?: () => void;
    onimportYTM?: () => void;
    onopenAlbum?: (a: Album) => void;
    onplayAlbum?: (a: Album) => void;
    onopenArtist?: (a: Artist) => void;
    onopenTrackArtist?: (t: Track) => void;
    onplay?: (t: Track) => void;
    onopenPlaylist?: (list: Playlist) => void;
    onplayPlaylistCard?: (list: Playlist) => void;
    onclosePlaylist?: () => void;
    onretryPlaylist?: () => void;
    onplayPlaylist?: (tracks: Track[]) => void;
    onaddNextTracks?: (tracks: Track[]) => void;
    onaddQueueTracks?: (tracks: Track[]) => void;
    ontogglePlaylistPause?: () => void;
    onplayPlaylistTrack?: (track: Track, index: number, ordered: Track[]) => void;
    onlikeTrack?: (track: Track, liked: boolean) => void;
    onrenamePlaylist?: (list: Playlist) => void;
    onloadMoreTracks?: (minLoaded?: number) => Promise<void> | void;
    onloadMoreArtists?: () => Promise<void> | void;
    onloadMoreAlbums?: () => Promise<void> | void;
    onloadHistory?: (libraryId: string, limit: number, offset: number) => Promise<HistoryResult>;
    ondeleteHistory?: (ids: number[]) => Promise<void>;
    onsyncHistory?: () => Promise<void>;
  } = $props();

  const filters = [
    { id: "all", label: "All" },
    { id: "playlists", label: "Playlists" },
    { id: "albums", label: "Albums" },
    { id: "artists", label: "Artists" },
    { id: "tracks", label: "Tracks" },
    { id: "history", label: "History" },
  ];

  const canRefresh = $derived(Boolean(library?.capabilities.includes("refresh")));
  const isRefreshing = $derived(
    Boolean(
      library &&
        (library.status === "scanning" ||
          ($activityStore[library.id]?.items.some(
            (item) => item.state === "running" && (item.kind === "sync" || item.kind === "scan"),
          ) ??
            false)),
    ),
  );
  const refreshDesc = $derived(
    library?.kind === "local" ? "Refresh watched library" : "Refresh from remote library",
  );
  const refreshBlockedReason = $derived.by(() => {
    if (!library || library.kind === "local") {
      return "";
    }
    if (library.kind === "ytm") {
      if (authStatus?.guest) {
        return "";
      }
      if (authStatus?.expired) {
        return "Session expired. Re-sign in to refresh this library.";
      }
      if (library.status === "signedOut" || (authStatus && !authStatus.signedIn)) {
        return "Signed out of YouTube Music. Sign in to refresh this library.";
      }
      if (authStatus?.error) {
        return authStatus.error;
      }
    } else if (library.status === "signedOut" || library.status === "error") {
      return library.message || "Reconnect this library in Edit to refresh.";
    }
    return "";
  });

  let refreshShaking = $state(false);
  let refreshShakeTimer: ReturnType<typeof setTimeout> | undefined;

  async function triggerRefreshShake() {
    clearTimeout(refreshShakeTimer);
    refreshShaking = false;
    await tick();
    refreshShaking = true;
    refreshShakeTimer = setTimeout(() => {
      refreshShaking = false;
    }, 380);
  }

  async function handleRefreshClick(e: MouseEvent) {
    if (e.detail !== 0) {
      (e.currentTarget as HTMLButtonElement).blur();
    }
    if (refreshBlockedReason !== "") {
      void triggerRefreshShake();
      showToast({
        key: "library-refresh",
        kind: "message",
        label: refreshBlockedReason,
        icon: WarningCircle,
      });
      return;
    }
    const ok = await onrefresh();
    if (ok === false) {
      void triggerRefreshShake();
    }
  }
  let albums = $state.raw<Album[]>([]);
  let artists = $state.raw<Artist[]>([]);
  let playlists = $state.raw<Playlist[]>([]);
  let tracks = $state.raw<Track[]>([]);
  let tracksTotal = $state(0);
  let tracksCursor = $state("");
  let artistsTotal = $state(0);
  let artistsCursor = $state("");
  let loadingMoreArtists = $state(false);
  let albumsTotal = $state(0);
  let albumsCursor = $state("");

  let prevLibId = "";
  let prevFilter = "";
  let prevShelves: Shelf[] | undefined;
  let prevRefreshing = false;
  let lastSyncRev = -1;
  let stabilizeNextShelves = false;
  let albumOrder: string[] = [];
  let artistOrder: string[] = [];
  let playlistOrder: string[] = [];

  // Keep existing catalogue order when a sync finishes without adding or
  // removing entries so untouched rows do not jump behind pinned items.
  $effect.pre(() => {
    const curLibId = library?.id ?? "";
    const curFilter = filter;
    const curShelves = shelves;
    const curRefreshing = isRefreshing;
    const curSyncRev = $librarySyncRev;

    if (curRefreshing && !prevRefreshing) {
      stabilizeNextShelves = true;
    }
    prevRefreshing = curRefreshing;

    if (lastSyncRev < 0) {
      lastSyncRev = curSyncRev;
    } else if (curSyncRev !== lastSyncRev) {
      lastSyncRev = curSyncRev;
      stabilizeNextShelves = true;
    }

    const nextAlbums = curShelves.find((s) => s.kind === "albums")?.albums ?? [];
    const nextArtists = curShelves.find((s) => s.kind === "artists")?.artists ?? [];
    const nextPlaylists = curShelves.find((s) => s.kind === "playlists")?.playlists ?? [];
    const trackShelf = curShelves.find((s) => s.kind === "tracks");
    const nextTracks = trackShelf?.items ?? curShelves.flatMap((s) => s.items);
    const nextTracksTotal = Math.max(nextTracks.length, trackShelf?.total ?? nextTracks.length);
    const nextTracksCursor = trackShelf?.cursor ?? "";
    const artistShelf = curShelves.find((s) => s.kind === "artists");
    const nextArtistsTotal = Math.max(nextArtists.length, artistShelf?.total ?? nextArtists.length);
    const nextArtistsCursor = artistShelf?.cursor ?? "";
    const albumShelf = curShelves.find((s) => s.kind === "albums");
    const nextAlbumsTotal = Math.max(nextAlbums.length, albumShelf?.total ?? nextAlbums.length);
    const nextAlbumsCursor = albumShelf?.cursor ?? "";

    const contextChanged = curLibId !== prevLibId || curFilter !== prevFilter;
    if (contextChanged) {
      prevLibId = curLibId;
      prevFilter = curFilter;
      prevShelves = curShelves;
      stabilizeNextShelves = curRefreshing;
      albums = nextAlbums;
      albumsTotal = nextAlbumsTotal;
      albumsCursor = nextAlbumsCursor;
      artists = nextArtists;
      playlists = nextPlaylists;
      tracks = nextTracks;
      tracksTotal = nextTracksTotal;
      tracksCursor = nextTracksCursor;
      artistsTotal = nextArtistsTotal;
      artistsCursor = nextArtistsCursor;
      albumOrder = nextAlbums.map((a) => a.id);
      artistOrder = nextArtists.map((a) => a.id);
      playlistOrder = nextPlaylists.map((p) => p.id);
      return;
    }

    if (curShelves !== prevShelves) {
      const preserve = stabilizeNextShelves || curRefreshing;
      stabilizeNextShelves = false;
      prevShelves = curShelves;

      const al = stabilizeSyncedOrder(albumOrder, nextAlbums, (a) => a.id, preserve);
      albums = al.items;
      albumsTotal = nextAlbumsTotal;
      albumsCursor = nextAlbumsCursor;
      albumOrder = al.keys;

      const ar = stabilizeSyncedOrder(artistOrder, nextArtists, (a) => a.id, preserve);
      artists = ar.items;
      artistOrder = ar.keys;

      const pl = stabilizeSyncedOrder(playlistOrder, nextPlaylists, (p) => p.id, preserve);
      playlists = pl.items;
      playlistOrder = pl.keys;

      tracks = nextTracks;
      tracksTotal = nextTracksTotal;
      tracksCursor = nextTracksCursor;
      artistsTotal = nextArtistsTotal;
      artistsCursor = nextArtistsCursor;
    }
  });

  const pins = $derived(($sessionState.pins ?? []) as Pin[]);

  // One search text per tab, kept apart so a query typed on Albums never
  // filters Artists or All. Each clears when its tab is left, like tracks.
  let artistQuery = $state("");
  let albumQuery = $state("");
  let playlistQuery = $state("");
  let allQuery = $state("");
  let cardDesc = $state(false);
  let playlistSortBy = $state("Recently added");
  const trimmedArtistQuery = $derived(artistQuery.trim());
  const trimmedAlbumQuery = $derived(albumQuery.trim());
  const trimmedPlaylistQuery = $derived(playlistQuery.trim());
  const trimmedAllQuery = $derived(allQuery.trim());
  const albumCardQuery = $derived(filter === "albums" ? trimmedAlbumQuery : filter === "all" ? trimmedAllQuery : "");
  const playlistCardQuery = $derived(
    filter === "playlists" ? trimmedPlaylistQuery : filter === "all" ? trimmedAllQuery : "",
  );
  const cardQuery = $derived(
    filter === "artists"
      ? trimmedArtistQuery
      : filter === "albums"
        ? trimmedAlbumQuery
        : filter === "playlists"
          ? trimmedPlaylistQuery
          : filter === "all"
            ? trimmedAllQuery
            : "",
  );
  const searchingArtists = $derived(filter === "artists" && trimmedArtistQuery !== "");
  const searchingAlbums = $derived(filter === "albums" && trimmedAlbumQuery !== "");
  const searchingPlaylists = $derived(filter === "playlists" && trimmedPlaylistQuery !== "");
  const searchingAll = $derived(filter === "all" && trimmedAllQuery !== "");

  const pinnedAlbums = $derived(
    orderPinned(albums, pins, library?.id ?? "", (a) => ({ kind: "album", id: a.id })),
  );
  const pinnedPlaylists = $derived(
    orderPinned(playlists, pins, library?.id ?? "", (l) => ({ kind: "playlist", id: l.id })),
  );

  const filteredArtists = $derived(
    searchingArtists ? artists.filter((a) => matchesSearchQuery(a.name, trimmedArtistQuery)) : artists,
  );
  const visibleAlbums = $derived(
    albumCardQuery
      ? pinnedAlbums.filter((a) => matchesSearchQuery(`${a.name} ${a.artist}`, albumCardQuery))
      : pinnedAlbums,
  );
  const visiblePlaylists = $derived(
    playlistCardQuery
      ? pinnedPlaylists.filter((p) => matchesSearchQuery(`${p.name} ${p.creator ?? ""}`, playlistCardQuery))
      : pinnedPlaylists,
  );
  const displayedPlaylists = $derived.by(() => {
    const libId = library?.id ?? "";
    const pinnedSet = new Set(
      pins.filter((p) => p.libraryId === libId && p.kind === "playlist").map((p) => p.id),
    );
    const kept: Playlist[] = [];
    const rest: Playlist[] = [];
    for (const list of visiblePlaylists) {
      (pinnedSet.has(list.id) ? kept : rest).push(list);
    }
    if (playlistSortBy === "Title A–Z") {
      rest.sort((a, b) => a.name.localeCompare(b.name));
    } else if (playlistSortBy === "Most tracks") {
      rest.sort((a, b) => b.trackCount - a.trackCount);
    }
    if (cardDesc) {
      rest.reverse();
    }
    return [...kept, ...rest];
  });

  const albumSorts = ["Recently added", "Title A–Z", "Artist A–Z"].map(label => ({id: label, label}));
  const playlistSorts = ["Recently added", "Title A–Z", "Most tracks"].map(label => ({id: label, label}));
  const trackSorts = $derived([
    ...PLAYLIST_SORTS.map(({id, label}) => ({
      id,
      label: id === "order" ? "Library order" : label.replace(/ A-Z| first/, ""),
    })),
    {id: "added", label: "Date added"},
    ...(library?.kind === "local" ? [] : [{id: "cached", label: "Cached"}]),
  ]);
  let sortBy = $state("Recently added");
  let sortOpen = $state(false);
  let scroller = $state<HTMLDivElement | null>(null);
  const smoothScroll = new SmoothScroll();
  let smoothInnerEl: HTMLDivElement | null = null;

  $effect(() => {
    const el = scroller;
    if (!el) return;
    smoothScroll.attach(el, smoothInnerEl);
    return () => smoothScroll.destroy();
  });
  let tracksHeaderEl = $state<HTMLDivElement | null>(null);
  let tracksScrollTop = $state(0);
  let tracksViewportHeight = $state(600);
  let tracksHeaderHeight = $state(36);
  let loadingMoreTracks = $state(false);
  let trackQuery = $state("");
  let field = $state("order");
  let desc = $state(false);
  const sorts = $derived(filter === "tracks" ? trackSorts : filter === "playlists" ? playlistSorts : albumSorts);
  const activeSort = $derived(filter === "tracks" ? field : filter === "playlists" ? playlistSortBy : sortBy);
  const activeOption = $derived(sorts.find(s => s.id === activeSort)!);
  let sortTrigger = $state<HTMLButtonElement>();

  function dismissSort(e: Event) {
    if (sortOpen && !sortTrigger?.parentElement?.contains(e.target as Node)) sortOpen = false;
  }

  function chooseSort(id: string) {
    if (filter === "tracks") {
      if (library?.kind === "local" && id === "cached") return;
      field = id;
      desc = ["added", "liked", "cached"].includes(id);
    } else if (filter === "playlists") {
      playlistSortBy = id;
    } else {
      sortBy = id;
    }
    sortOpen = false;
    sortTrigger?.focus();
  }

  function sortKeydown(e: KeyboardEvent) {
    if (!sortOpen || !sortTrigger) return;
    if (e.key === "Escape") {
      e.preventDefault();
      sortOpen = false;
      sortTrigger.focus();
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const items = Array.from(
        sortTrigger.parentElement!.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]'),
      );
      const index = items.indexOf(document.activeElement as HTMLButtonElement);
      const step = e.key === "ArrowDown" ? 1 : -1;
      const next = index < 0 ? sorts.indexOf(activeOption) : (index + step + items.length) % items.length;
      items[next]?.focus();
    }
  }
  let liked = $state(false);
  let offline = $state(false);

  const SPINNER_FADE_MS = 180;
  let spinnerMounted = $state(false);
  let spinnerLeaving = $state(false);
  let spinnerTimer: ReturnType<typeof setTimeout> | undefined;

  $effect(() => {
    clearTimeout(spinnerTimer);
    if (loading) {
      spinnerMounted = true;
      spinnerLeaving = false;

      return;
    }
    if (!spinnerMounted) {
      return;
    }
    spinnerLeaving = true;
    spinnerTimer = setTimeout(() => {
      spinnerLeaving = false;
      spinnerMounted = false;
    }, SPINNER_FADE_MS);

    return () => clearTimeout(spinnerTimer);
  });

  const showSpinner = $derived(loading || spinnerMounted);

  // The reset effects compare against these markers to spot a library,
  // filter or track-search change. They start at the mount values, so their
  // first run on a fresh mount reads as nothing changed and leaves the
  // restored scroll alone.
  // svelte-ignore state_referenced_locally
  let lastFilter = filter;
  // svelte-ignore state_referenced_locally
  let lastScrollLibId = library?.id ?? "";
  $effect(() => {
    const curLib = library?.id ?? "";
    if (filter !== lastFilter || curLib !== lastScrollLibId) {
      const leftTracksContext = lastFilter === "tracks" && filter !== "tracks";
      const switchedLibrary = curLib !== lastScrollLibId;
      const prevFilterForQuery = lastFilter;
      lastFilter = filter;
      sortOpen = false;
      lastScrollLibId = curLib;
      tracksScrollTop = 0;
      albumsScrollTop = 0;
      historyScrollTop = 0;
      if (leftTracksContext || switchedLibrary) {
        trackQuery = "";
        field = "order";
        desc = liked = offline = false;
      }
      if (switchedLibrary || (prevFilterForQuery === "artists" && filter !== "artists")) {
        artistQuery = "";
      }
      if (switchedLibrary || (prevFilterForQuery === "albums" && filter !== "albums")) {
        albumQuery = "";
      }
      if (switchedLibrary || (prevFilterForQuery === "playlists" && filter !== "playlists")) {
        playlistQuery = "";
      }
      if (switchedLibrary || (prevFilterForQuery === "all" && filter !== "all")) {
        allQuery = "";
      }
      if (
        switchedLibrary ||
        (["albums", "playlists", "all"].includes(prevFilterForQuery) &&
          !["albums", "playlists", "all"].includes(filter))
      ) {
        cardDesc = false;
      }
      if (library?.kind === "local") {
        offline = false;
        if (field === "cached") field = "order";
      }
      if (scroller) {
        smoothScroll.restore(0);
      }
    }
  });

  const trimmedTrackQuery = $derived(trackQuery.trim());
  const isSearchingTracks = $derived(filter === "tracks" && (trimmedTrackQuery !== "" || liked || offline));
  const queryKey = $derived(JSON.stringify({field, desc, liked, offline, search: trimmedTrackQuery}));
  let lastQuery = JSON.stringify({field:"order", desc:false, liked:false, offline:false, search:""});

  $effect(() => {
    if (filter !== "tracks") return;
    const query = {field, desc, liked, offline, search: trimmedTrackQuery};
    if (queryKey !== lastQuery) {
      lastQuery = queryKey;
      tracksScrollTop = 0;
      if (scroller) smoothScroll.restore(0);
    }
    const timer = setTimeout(() => setTrackQuery(query), query.search ? 140 : 0);
    return () => clearTimeout(timer);
  });
  const displayedTracks = $derived(tracks);
  const effectiveTracksTotal = $derived(tracksTotal);

  $effect(() => {
    const el = scroller;
    const headerEl = tracksHeaderEl;
    if (!el || filter !== "tracks") {
      return;
    }
    const measure = () => {
      tracksViewportHeight = el.clientHeight || 600;
      tracksHeaderHeight = headerEl?.offsetHeight || 36;
    };
    measure();
    if (typeof ResizeObserver === "undefined") {
      return;
    }
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    if (headerEl) {
      ro.observe(headerEl);
    }
    return () => ro.disconnect();
  });

  // Albums measure the scroller like tracks: grid geometry derives from the
  // content width.
  const isCardGridFilter = $derived(
    filter === "all" || filter === "albums" || filter === "playlists" || filter === "artists",
  );

  $effect(() => {
    const el = scroller;
    if (!el || !isCardGridFilter) {
      return;
    }
    const measure = () => {
      albumsViewportHeight = el.clientHeight || 600;
      albumsContentWidth = Math.max(0, el.clientWidth - 48);
    };
    measure();
    if (typeof ResizeObserver === "undefined") {
      return;
    }
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  });

  const showTrackYear = $derived(hasTrackYears(displayedTracks));
  const trackRowCols = $derived(
    showTrackYear
      ? "grid-cols-[40px_minmax(0,2.2fr)_minmax(0,1.4fr)_56px]"
      : "grid-cols-[40px_minmax(0,2.2fr)_minmax(0,1.4fr)]",
  );

  let albumsScrollTop = $state(0);
  let albumsViewportHeight = $state(600);
  let albumsContentWidth = $state(0);
  let loadingMoreAlbums = $state(false);

  const HISTORY_ROW_STEP = 54;
  const HISTORY_PAGE_SIZE = 60;
  let historyEntries = $state.raw<HistoryEntry[]>([]);
  let historyTotal = $state(0);
  let historyLoading = $state(false);
  let historyFailed = $state(false);
  let historyScrollTop = $state(0);
  let historyViewportHeight = $state(600);
  let historyHeaderEl = $state<HTMLDivElement | null>(null);
  let historyHeaderHeight = $state(36);
  let historySeq = 0;
  let historyLoadInFlight = false;
  let historyMoreInFlight = false;

  const virtualTracksWindow = $derived(
    filter === "tracks"
      ? computeVirtualWindow({
          scrollTop: tracksScrollTop,
          viewportHeight: tracksViewportHeight,
          itemHeight: TRACK_ROW_HEIGHT,
          totalCount: effectiveTracksTotal,
          headerHeight: tracksHeaderHeight,
          overscan: TRACK_OVERSCAN,
        })
      : { startIndex: 0, endIndex: 0, offsetY: 0, totalHeight: 0 },
  );

  const visibleTrackIndices = $derived.by(() => {
    const { startIndex, endIndex } = virtualTracksWindow;
    const count = Math.max(0, endIndex - startIndex);
    return Array.from({ length: count }, (_, idx) => startIndex + idx);
  });

  function maybeLoadMoreTracks() {
    if (filter !== "tracks") {
      return;
    }
    if (
      !shouldLoadMoreTracks({
        endIndex: virtualTracksWindow.endIndex,
        loadedCount: tracks.length,
        totalCount: tracksTotal,
        cursor: tracksCursor,
        prefetch: TRACK_PREFETCH_AHEAD,
        loading: loadingMoreTracks,
      })
    ) {
      return;
    }
    loadingMoreTracks = true;
    const targetMin = Math.max(
      tracks.length + 60,
      virtualTracksWindow.endIndex + TRACK_PREFETCH_AHEAD,
    );
    void Promise.resolve(onloadMoreTracks(targetMin)).finally(() => {
      loadingMoreTracks = false;
    });
  }

  $effect(() => {
    if (filter === "tracks" && !loading) {
      maybeLoadMoreTracks();
    }
  });

  function maybeLoadMoreAlbums() {
    if (filter !== "albums") {
      return;
    }
    if (
      !shouldLoadMoreTracks({
        endIndex: albumsWindow.endIndex * Math.max(1, albumsGrid.columns),
        loadedCount: albums.length,
        totalCount: albumsTotal,
        cursor: albumsCursor,
        prefetch: 24,
        loading: loadingMoreAlbums,
      })
    ) {
      return;
    }
    loadingMoreAlbums = true;
    void Promise.resolve(onloadMoreAlbums()).finally(() => {
      loadingMoreAlbums = false;
    });
  }

  $effect(() => {
    if (filter === "albums" && !loading) {
      maybeLoadMoreAlbums();
    }
  });

  // A search must cover the whole tab, not only the pages already loaded, so
  // an active query keeps pulling pages until the cursor runs out. The count
  // guard stops a failing fetch from spinning: a failed page changes neither
  // the count nor the cursor, so the effect does not run again for it.
  let autoLoadAlbumsAt = -1;
  $effect(() => {
    if (!searchingAlbums || loading || loadingMoreAlbums || albumsCursor === "") {
      return;
    }
    if (albums.length === autoLoadAlbumsAt) {
      return;
    }
    autoLoadAlbumsAt = albums.length;
    void onloadMoreAlbums();
  });

  let autoLoadArtistsAt = -1;
  $effect(() => {
    if (!searchingArtists || loading || loadingMoreArtists || artistsCursor === "") {
      return;
    }
    if (artists.length === autoLoadArtistsAt) {
      return;
    }
    autoLoadArtistsAt = artists.length;
    void onloadMoreArtists();
  });

  function onTabQuery(tab: string, value: string) {
    if (tab === "artists") {
      artistQuery = value;
    } else if (tab === "albums") {
      albumQuery = value;
    } else if (tab === "playlists") {
      playlistQuery = value;
    } else if (tab === "all") {
      allQuery = value;
    }
    if (isCardGridFilter) {
      albumsScrollTop = 0;
    }
    if (scroller) {
      smoothScroll.restore(0);
    }
  }

  async function loadHistory(libId: string) {
    if (historyLoadInFlight) {
      return;
    }
    historyLoadInFlight = true;
    const seq = ++historySeq;
    historyLoading = true;
    historyFailed = false;
    try {
      if (onsyncHistory) {
        await onsyncHistory().catch(() => {});
      }
      if (seq !== historySeq) {
        return;
      }
      const res = await onloadHistory(libId, HISTORY_PAGE_SIZE, 0);
      if (seq !== historySeq) {
        return;
      }
      historyEntries = res.entries;
      historyTotal = res.total;
    } catch {
      if (seq === historySeq) {
        historyFailed = true;
      }
    } finally {
      historyLoadInFlight = false;
      if (seq === historySeq) {
        historyLoading = false;
      }
    }
  }

  function reloadHistory() {
    const libId = library?.id ?? "";
    if (libId !== "") {
      void loadHistory(libId);
    }
  }

  $effect(() => {
    if (filter !== "history") {
      return;
    }
    const libId = library?.id ?? "";
    if (libId === "") {
      return;
    }
    void loadHistory(libId);
  });

  // History measures the scroller like tracks: the window slices rows from
  // the scroll offset.
  $effect(() => {
    const el = scroller;
    const headerEl = historyHeaderEl;
    if (!el || filter !== "history") {
      return;
    }
    const measure = () => {
      historyViewportHeight = el.clientHeight || 600;
      historyHeaderHeight = headerEl?.offsetHeight || 36;
    };
    measure();
    if (typeof ResizeObserver === "undefined") {
      return;
    }
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    if (headerEl) {
      ro.observe(headerEl);
    }
    return () => ro.disconnect();
  });

  const virtualHistoryWindow = $derived(
    filter === "history"
      ? computeVirtualWindow({
          scrollTop: historyScrollTop,
          viewportHeight: historyViewportHeight,
          itemHeight: HISTORY_ROW_STEP,
          totalCount: historyEntries.length,
          headerHeight: historyHeaderHeight,
          overscan: 5,
        })
      : { startIndex: 0, endIndex: 0, offsetY: 0, totalHeight: 0 },
  );
  const visibleHistoryEntries = $derived(
    historyEntries.slice(virtualHistoryWindow.startIndex, virtualHistoryWindow.endIndex),
  );

  async function loadMoreHistory() {
    const libId = library?.id ?? "";
    if (libId === "" || historyMoreInFlight) {
      return;
    }
    historyMoreInFlight = true;
    const seq = historySeq;
    const offset = historyEntries.length;
    try {
      const res = await onloadHistory(libId, HISTORY_PAGE_SIZE, offset);
      if (seq !== historySeq) {
        return;
      }
      historyEntries = [...historyEntries, ...res.entries];
      historyTotal = res.total;
    } catch {
      // Keep the shown rows; the next scroll retries.
    } finally {
      historyMoreInFlight = false;
    }
  }

  $effect(() => {
    if (filter !== "history" || historyLoading || historyMoreInFlight) {
      return;
    }
    if (historyEntries.length >= historyTotal) {
      return;
    }
    if (virtualHistoryWindow.endIndex < historyEntries.length - 10) {
      return;
    }
    void loadMoreHistory();
  });

  async function removeHistoryEntry(entry: HistoryEntry) {
    await ondeleteHistory([entry.id]);
    historyEntries = historyEntries.filter((e) => e.id !== entry.id);
    historyTotal = Math.max(0, historyTotal - 1);
  }

  function historyPlayedLabel(entry: HistoryEntry): string {
    if (entry.origin === "ytm" && entry.remoteLabel) {
      return entry.remoteLabel;
    }
    return formatHistoryDate(entry.playedAt);
  }

  // Teardown removes the scroller's content first. By the time a destroy
  // handler runs, scrollTop reads 0, so a save there would overwrite the
  // position the scroll events already saved.
  function rememberScroll(scrollTop: number) {
    const libId = library?.id ?? "";
    if (libId === "") {
      return;
    }
    libraryScrollPositions.set(libraryScrollKey(libId, filter), Math.max(0, scrollTop));
  }

  function handleScrollerScroll(e: Event) {
    const el = e.currentTarget as HTMLDivElement;
    const top = el.scrollTop;
    rememberScroll(top);
    if (isCardGridFilter) {
      const grid =
        filter === "albums"
          ? albumsGrid
          : filter === "all"
            ? allGrid
            : filter === "playlists"
              ? playlistsGrid
              : artistsGrid;
      const win =
        filter === "albums"
          ? albumsWindow
          : filter === "all"
            ? allWindow
            : filter === "playlists"
              ? playlistsWindow
              : artistsWindow;
      if (
        virtualWindowChanged(win, {
          scrollTop: top,
          viewportHeight: albumsViewportHeight,
          itemHeight: grid.rowHeight,
          totalCount: grid.rowCount,
          overscan: 2,
        })
      ) {
        albumsScrollTop = top;
      }
      if (filter !== "artists") {
        return;
      }
    }
    if (filter === "tracks") {
      if (
        virtualWindowChanged(virtualTracksWindow, {
          scrollTop: top,
          viewportHeight: tracksViewportHeight,
          itemHeight: TRACK_ROW_HEIGHT,
          totalCount: effectiveTracksTotal,
          headerHeight: tracksHeaderHeight,
          overscan: TRACK_OVERSCAN,
        })
      ) {
        tracksScrollTop = top;
      }
      return;
    }
    if (filter === "history") {
      if (
        virtualWindowChanged(virtualHistoryWindow, {
          scrollTop: top,
          viewportHeight: historyViewportHeight,
          itemHeight: HISTORY_ROW_STEP,
          totalCount: historyEntries.length,
          headerHeight: historyHeaderHeight,
          overscan: 5,
        })
      ) {
        historyScrollTop = top;
      }
      return;
    }
    if (filter !== "artists" || loadingMoreArtists || artistsCursor === "" || artists.length >= artistsTotal) {
      return;
    }
    if (el.scrollHeight - top - el.clientHeight > 480) {
      return;
    }
    loadingMoreArtists = true;
    void Promise.resolve(onloadMoreArtists()).finally(() => {
      loadingMoreArtists = false;
    });
  }

  // Restore runs once per mount, after the spinner clears. While the content
  // is short the browser clamps scrollTop to the reachable range, so wait a
  // few frames until the scroller can hold the saved offset. The virtual
  // Tracks window reads tracksScrollTop, so it gets the same value.
  let scrollRestored = false;
  $effect(() => {
    if (scrollRestored || showSpinner) {
      return;
    }
    const libId = library?.id ?? "";
    if (libId === "" || !scroller) {
      return;
    }
    const el = scroller;
    const saved = libraryScrollPositions.get(libraryScrollKey(libId, filter)) ?? 0;
    if (saved <= 0) {
      scrollRestored = true;
      return;
    }

    let rafId: number | undefined;
    let cancelled = false;
    let attempts = 0;

    const tryRestore = () => {
      if (cancelled || scrollRestored) {
        return;
      }
      attempts++;
      const maxScroll = Math.max(0, el.scrollHeight - el.clientHeight);
      if (maxScroll >= saved || attempts >= 60) {
        scrollRestored = true;
        tracksScrollTop = saved;
        if (isCardGridFilter) {
          albumsScrollTop = saved;
        }
        if (filter === "history") {
          historyScrollTop = saved;
        }
        smoothScroll.restore(saved);
        return;
      }
      rafId = requestAnimationFrame(tryRestore);
    };

    void tick().then(() => {
      if (!cancelled && !scrollRestored) {
        rafId = requestAnimationFrame(tryRestore);
      }
    });

    return () => {
      cancelled = true;
      if (rafId !== undefined) cancelAnimationFrame(rafId);
    };
  });

  const selectionRows = $derived(filter === "history" ? historyEntries.map(historyEntryToTrack) : displayedTracks);
  async function fullList(): Promise<Track[]> {
    if (filter !== "history") {
      if (tracksCursor && !isSearchingTracks) {
        await onloadMoreTracks(tracksTotal);
        await tick();
      }
      return displayedTracks;
    }
    const id = library?.id ?? "";
    const entries = [...historyEntries];
    while (entries.length < historyTotal) {
      const page = await onloadHistory(id, 200, entries.length);
      if (!page.entries.length) break;
      entries.push(...page.entries);
    }
    return entries.map(historyEntryToTrack);
  }

  function handleLikeTrackRow(track: Track, nextLiked: boolean) {
    onlikeTrack(track, nextLiked);
  }

  function openTrackMenu(e: MouseEvent, track: Track) {
    openContextMenu(e, {
      kind: "track",
      id: track.ref,
      label: track.title || "this track",
      libraryId: track.libraryId,
      track,
    });
  }

  function openTrackAlbum(track: Track) {
    const albumName = track.album.trim();
    const libId = track.libraryId || library?.id || "";
    if (albumName === "" || libId === "") {
      return;
    }
    const albumArtist = (track.albumArtist || track.artist || "").trim();
    const existing = albums.find(
      (a) => a.name === albumName && (albumArtist === "" || a.artist === albumArtist),
    );
    if (existing) {
      onopenAlbum(existing);
      return;
    }
    onopenAlbum({
      id: `${libId}\0${albumName}\0${albumArtist}`,
      libraryId: libId,
      name: albumName,
      artist: albumArtist,
      coverId: track.coverId,
      imageUrl: track.imageUrl,
      songCount: 0,
      durationMs: track.durationMs,
      year: track.year ?? 0,
    });
  }

  const sortedAlbums = $derived.by(() => {
    const libId = library?.id ?? "";
    const pinnedSet = new Set(
      pins.filter((p) => p.libraryId === libId && p.kind === "album").map((p) => p.id),
    );
    const kept: Album[] = [];
    const rest: Album[] = [];
    for (const a of visibleAlbums) {
      (pinnedSet.has(a.id) ? kept : rest).push(a);
    }
    if (sortBy === "Recently added") {
      if (cardDesc) {
        rest.reverse();
      }
      return [...kept, ...rest];
    }
    const sorted = [...rest].sort((a, b) => {
      if (sortBy === "Title A–Z") {
        return a.name.localeCompare(b.name);
      }
      return a.artist.localeCompare(b.artist) || a.name.localeCompare(b.name);
    });
    if (cardDesc) {
      sorted.reverse();
    }
    return [...kept, ...sorted];
  });

  function sliceGridRows<T>(items: T[], cols: number, startRow: number, endRow: number): T[][] {
    const rows: T[][] = [];
    const stride = Math.max(1, cols);
    for (let r = startRow; r < endRow; r++) {
      rows.push(items.slice(r * stride, (r + 1) * stride));
    }
    return rows;
  }

  const albumsGrid = $derived(albumGridMetrics(albumsContentWidth, sortedAlbums.length));
  const albumsWindow = $derived(
    filter === "albums"
      ? computeVirtualWindow({
          scrollTop: albumsScrollTop,
          viewportHeight: albumsViewportHeight,
          itemHeight: albumsGrid.rowHeight,
          totalCount: albumsGrid.rowCount,
          overscan: 2,
        })
      : { startIndex: 0, endIndex: 0, offsetY: 0, totalHeight: 0 },
  );
  const visibleAlbumRows = $derived(
    sliceGridRows(sortedAlbums, albumsGrid.columns, albumsWindow.startIndex, albumsWindow.endIndex),
  );

  const playlistsGrid = $derived(albumGridMetrics(albumsContentWidth, displayedPlaylists.length));
  const playlistsWindow = $derived(
    filter === "playlists"
      ? computeVirtualWindow({
          scrollTop: albumsScrollTop,
          viewportHeight: albumsViewportHeight,
          itemHeight: playlistsGrid.rowHeight,
          totalCount: playlistsGrid.rowCount,
          overscan: 2,
        })
      : { startIndex: 0, endIndex: 0, offsetY: 0, totalHeight: 0 },
  );
  const visiblePlaylistRows = $derived(
    sliceGridRows(displayedPlaylists, playlistsGrid.columns, playlistsWindow.startIndex, playlistsWindow.endIndex),
  );

  const artistsGrid = $derived(albumGridMetrics(albumsContentWidth, filteredArtists.length));
  const artistsWindow = $derived(
    filter === "artists"
      ? computeVirtualWindow({
          scrollTop: albumsScrollTop,
          viewportHeight: albumsViewportHeight,
          itemHeight: artistsGrid.rowHeight,
          totalCount: artistsGrid.rowCount,
          overscan: 2,
        })
      : { startIndex: 0, endIndex: 0, offsetY: 0, totalHeight: 0 },
  );
  const visibleArtistRows = $derived(
    sliceGridRows(filteredArtists, artistsGrid.columns, artistsWindow.startIndex, artistsWindow.endIndex),
  );

  type AllGridItem =
    | { key: string; kind: "playlist"; list: Playlist }
    | { key: string; kind: "album"; album: Album }
    | { key: string; kind: "track"; track: Track };

  const allGridItems = $derived<AllGridItem[]>([
    ...displayedPlaylists.map((list) => ({ key: `pl:${list.id}`, kind: "playlist" as const, list })),
    ...sortedAlbums.map((album) => ({ key: `al:${album.id}`, kind: "album" as const, album })),
    ...tracks
      .slice(0, 5)
      .filter(
        (track) =>
          trimmedAllQuery === "" ||
          matchesSearchQuery(`${track.title} ${track.artist} ${track.album}`, trimmedAllQuery),
      )
      .map((track) => ({ key: `tr:${track.ref}`, kind: "track" as const, track })),
  ]);

  const orderedAllGridItems = $derived(
    orderPinned(
      allGridItems,
      pins,
      library?.id ?? "",
      (row) => {
        if (row.kind === "track") return null;
        if (row.kind === "album") return { kind: "album" as const, id: row.album.id };
        return { kind: "playlist" as const, id: row.list.id };
      },
    ),
  );

  const allGrid = $derived(albumGridMetrics(albumsContentWidth, orderedAllGridItems.length));
  const allWindow = $derived(
    filter === "all"
      ? computeVirtualWindow({
          scrollTop: albumsScrollTop,
          viewportHeight: albumsViewportHeight,
          itemHeight: allGrid.rowHeight,
          totalCount: allGrid.rowCount,
          overscan: 2,
        })
      : { startIndex: 0, endIndex: 0, offsetY: 0, totalHeight: 0 },
  );
  const visibleAllRows = $derived(
    sliceGridRows(orderedAllGridItems, allGrid.columns, allWindow.startIndex, allWindow.endIndex),
  );
</script>

<svelte:window
  onpointerdown={dismissSort}
  onfocusin={dismissSort}
  onkeydown={sortKeydown}
/>

{#snippet noMatch(tab: string, text: string)}
  <div class="max-w-[380px]">
    <p class="text-[12px] text-muted">{text}</p>
    <button
      type="button"
      class="mt-3 h-7 cursor-pointer rounded-md border border-line bg-surface px-2.5 text-[12px] font-medium text-fg transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
      onclick={() => onTabQuery(tab, "")}
    >
      Clear search
    </button>
  </div>
{/snippet}

{#snippet playlistCard(list: Playlist)}
  <PlaylistCard list={list} fluid onopen={() => onopenPlaylist(list)} onplay={onplayPlaylistCard} />
{/snippet}

{#if activePlaylist}
  <PlaylistView
    playlist={activePlaylist}
    tracks={playlistTracks}
    loading={playlistLoading}
    error={playlistError}
    {currentPath}
    isActiveQueue={playlistActive}
    isPlaying={playlistPlaying}
    onback={onclosePlaylist}
    onretry={onretryPlaylist}
    onplayAll={onplayPlaylist}
    onaddNext={onaddNextTracks}
    onaddQueue={onaddQueueTracks}
    ontogglePause={ontogglePlaylistPause}
    onplayTrack={onplayPlaylistTrack}
    onlike={onlikeTrack}
    onrename={onrenamePlaylist}
    {onopenTrackArtist}
  />
{:else}
<div class="flex h-full flex-col overflow-hidden pt-6">
  <div class="flex items-start justify-between gap-4 px-6">
    <div class="min-w-0">
      <h1 class="truncate font-display text-[40px] font-bold leading-none tracking-tight">
        {library ? library.name : "Your Library"}
      </h1>
      {#if library?.description}
        <p class="mt-2 max-w-[600px] text-[12px] leading-relaxed text-muted">
          {library.description}
        </p>
      {/if}
      {#if library?.kind === "ytm" && authStatus?.guest}
        <div class="mt-2 flex flex-wrap items-center gap-2 text-[12px] text-muted">
          <span>Guest mode (likes and playlists saved locally)</span>
          {#if onresignin}
            <button
              type="button"
              class="cursor-pointer font-medium text-fg underline-offset-2 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
              onclick={onresignin}
            >
              Sign in
            </button>
          {/if}
        </div>
      {/if}
    </div>
    {#if library}
      <div class="mt-1.5 flex shrink-0 items-center">
        <div class:animate-refresh-shake={refreshShaking} class:motion-reduce:animate-none={refreshShaking}>
          <LibraryActivity
            libraryId={library.id}
            refreshing={isRefreshing}
            refreshLabel={refreshDesc}
            blocked={refreshBlockedReason}
            onrefresh={canRefresh ? handleRefreshClick : undefined}
          />
        </div>
        <button
          class="flex h-8 shrink-0 items-center gap-2 rounded-md bg-fg px-3 text-bg-dark focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
          aria-haspopup="menu"
          data-add
          onclick={onadd}
        >
          <Plus size="14" weight="bold" />
          <span class="text-[12px] font-medium leading-none">Add</span>
        </button>
      </div>
    {/if}
  </div>

  {#if !library}
    <div class="mt-10 max-w-[468px] px-6">
      <p class="text-[12px] leading-relaxed text-muted">
        No libraries yet. Create a library to organize your albums, folders with songs, or YouTube Music playlists.
      </p>
      <button
        class="mt-4 h-8 rounded-md bg-fg px-3 text-[12px] font-medium text-bg-dark focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
        onclick={oncreateLibrary}
      >
        Create a library
      </button>
    </div>
  {:else}
  {#if library.kind === "ytm" && !authStatus?.guest && (authStatus?.expired || library.status === "signedOut" || (authStatus && !authStatus.signedIn))}
    <div
      class="mx-6 mt-4 flex flex-wrap items-center justify-between gap-3 rounded-md border border-line bg-surface px-3.5 py-2.5 text-[12px]"
      role="status"
    >
      <span class="text-fg">
        {authStatus?.expired
          ? "Session expired. Re-sign in to play uncached tracks and refresh playlists."
          : "Signed out of YouTube Music. Cached items stay available offline."}
      </span>
      {#if onresignin}
        <button
          type="button"
          class="h-7 shrink-0 rounded-[6px] bg-fg px-2.5 text-[12px] font-medium text-bg-dark transition-opacity hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
          onclick={onresignin}
        >
          {authStatus?.expired ? "Re-sign in" : "Sign in"}
        </button>
      {/if}
    </div>
  {:else if library.kind === "navidrome" && (library.status === "signedOut" || library.status === "error")}
    <div
      class="mx-6 mt-4 flex flex-wrap items-center justify-between gap-3 rounded-md border border-line bg-surface px-3.5 py-2.5 text-[12px]"
      role="status"
    >
      <span class="text-fg">
        {library.message || "Navidrome credentials unavailable. Reconnect this library in Edit."}
      </span>
    </div>
  {/if}
  <div class="mt-4 flex flex-wrap items-center justify-between gap-2 px-6">
    <div class="flex gap-2">
      {#each filters as f (f.id)}
        <Chip
          label={f.label}
          selected={filter === f.id}
          onclick={() => onfilter(f.id)}
        />
      {/each}
    </div>
    {#snippet searchBox(tab: string, value: string, label: string)}
      <div
        class="flex h-7 w-[220px] items-center gap-2 rounded-[2px] border border-line bg-bg-dark px-2.5 transition-colors focus-within:border-muted"
      >
        <MagnifyingGlass size="14" class="shrink-0 text-muted" aria-hidden="true" />
        <input
          {value}
          type="text"
          placeholder={label}
          aria-label={label}
          autocomplete="off"
          spellcheck="false"
          class="min-w-0 flex-1 bg-transparent text-[12px] text-fg placeholder:text-muted/65 focus:outline-none"
          oninput={(e) => onTabQuery(tab, e.currentTarget.value)}
          onkeydown={(e) => {
            if (e.key === "Escape" && value !== "") {
              e.stopPropagation();
              onTabQuery(tab, "");
            }
          }}
        />
        {#if value !== ""}
          <button
            type="button"
            class="grid size-4 shrink-0 cursor-pointer place-items-center rounded text-muted transition-colors hover:text-fg focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-focus"
            aria-label="Clear search"
            onclick={() => onTabQuery(tab, "")}
          >
            <X size="12" weight="bold" aria-hidden="true" />
          </button>
        {/if}
      </div>
    {/snippet}
    {#snippet descToggle()}
      <button type="button" aria-label={cardDesc ? "Sort ascending" : "Sort descending"}
        class="size-7 rounded-md bg-surface text-fg" onclick={() => (cardDesc = !cardDesc)}>{cardDesc ? "↓" : "↑"}</button>
    {/snippet}
    {#snippet sortMenu()}
      <div class="relative">
        <button
          bind:this={sortTrigger}
          type="button"
          class="flex h-7 cursor-pointer items-center gap-2 rounded-md px-2 text-[12px] text-muted hover:bg-hover hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
          aria-label="Sort {filter}: {activeOption.label}"
          aria-haspopup="menu"
          aria-expanded={sortOpen}
          onclick={() => (sortOpen = !sortOpen)}
        >
          {activeOption.label}
          <CaretDown size="14" weight="bold" />
        </button>
        {#if sortOpen}
          <div
            class="motion-popover absolute top-8 z-30 max-h-[min(50vh,300px)] w-[160px] overflow-y-auto rounded-lg bg-surface p-1.5 shadow-menu"
            class:origin-top-left={filter === "tracks"}
            class:origin-top-right={filter !== "tracks"}
            class:left-0={filter === "tracks"}
            class:right-0={filter !== "tracks"}
            role="menu"
            aria-label="Sort {filter}"
          >
            {#each sorts as option (option.id)}
              <button
                type="button"
                class="flex h-[30px] w-full cursor-pointer items-center rounded-md px-2.5 text-left text-[12px] text-fg hover:bg-hover focus-visible:ring-2 focus-visible:ring-focus"
                class:bg-selected={option.id === activeSort}
                role="menuitemradio"
                aria-checked={option.id === activeSort}
                onclick={() => chooseSort(option.id)}
              >
                {option.label}
              </button>
            {/each}
          </div>
        {/if}
      </div>
    {/snippet}
    {#if filter === "tracks"}
      <div class="flex flex-wrap items-center gap-2">
        {@render sortMenu()}
        <button type="button" aria-label={desc ? "Sort ascending" : "Sort descending"} disabled={field === "order"}
          class="size-7 rounded-md bg-surface text-fg disabled:opacity-40" onclick={() => desc = !desc}>{desc ? "↓" : "↑"}</button>
        <button type="button" title="Liked only" aria-label="Liked only" aria-pressed={liked} onclick={() => liked = !liked}
          class="grid size-7 place-items-center rounded-md bg-surface aria-pressed:text-accent"><Heart size="16" weight={liked ? "fill" : "regular"} /></button>
        {#if library?.kind !== "local"}
          <button type="button" title="Available offline" aria-label="Available offline" aria-pressed={offline} onclick={() => offline = !offline}
            class="grid size-7 place-items-center rounded-md bg-surface aria-pressed:text-accent"><DownloadSimple size="16" /></button>
        {/if}
        <div
          class="flex h-7 w-[220px] items-center gap-2 rounded-[2px] border border-line bg-bg-dark px-2.5 transition-colors focus-within:border-muted"
        >
          <MagnifyingGlass size="14" class="shrink-0 text-muted" aria-hidden="true" />
          <input
            bind:value={trackQuery}
            type="text"
            placeholder="Search tracks"
            aria-label="Search tracks"
            autocomplete="off"
            spellcheck="false"
            class="min-w-0 flex-1 bg-transparent text-[12px] text-fg placeholder:text-muted/65 focus:outline-none"
            onkeydown={(e) => {
              if (e.key === "Escape" && trackQuery !== "") {
                e.stopPropagation();
                trackQuery = "";
              }
            }}
          />
          {#if trackQuery !== ""}
            <button
              type="button"
              class="grid size-4 shrink-0 cursor-pointer place-items-center rounded text-muted transition-colors hover:text-fg focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-focus"
              aria-label="Clear track search"
              onclick={() => {
                trackQuery = "";
              }}
            >
              <X size="12" weight="bold" aria-hidden="true" />
            </button>
          {/if}
        </div>
        {#if effectiveTracksTotal > 0 || isSearchingTracks}
          <span class="shrink-0 text-[12px] tabular-nums text-muted">
            {effectiveTracksTotal} {effectiveTracksTotal === 1 ? "song" : "songs"}
          </span>
        {/if}
      </div>
    {:else if filter === "history"}
      {#if historyTotal > 0}
        <span class="shrink-0 text-[12px] tabular-nums text-muted">
          {historyTotal} {historyTotal === 1 ? "play" : "plays"}
        </span>
      {/if}
    {:else if filter === "artists"}
      <div class="flex flex-wrap items-center gap-2">
        {@render searchBox("artists", artistQuery, "Search artists")}
        {#if searchingArtists}
          <span class="shrink-0 text-[12px] tabular-nums text-muted">
            {filteredArtists.length} {filteredArtists.length === 1 ? "artist" : "artists"}
          </span>
        {/if}
      </div>
    {:else if filter === "albums"}
      <div class="flex flex-wrap items-center gap-2">
        {@render sortMenu()}
        {@render descToggle()}
        {@render searchBox("albums", albumQuery, "Search albums")}
        {#if searchingAlbums}
          <span class="shrink-0 text-[12px] tabular-nums text-muted">
            {sortedAlbums.length} {sortedAlbums.length === 1 ? "album" : "albums"}
          </span>
        {/if}
      </div>
    {:else if filter === "playlists"}
      <div class="flex flex-wrap items-center gap-2">
        {@render sortMenu()}
        {@render descToggle()}
        {@render searchBox("playlists", playlistQuery, "Search playlists")}
        {#if searchingPlaylists}
          <span class="shrink-0 text-[12px] tabular-nums text-muted">
            {displayedPlaylists.length} {displayedPlaylists.length === 1 ? "playlist" : "playlists"}
          </span>
        {/if}
      </div>
    {:else}
      <div class="flex flex-wrap items-center gap-2">
        {@render sortMenu()}
        {@render descToggle()}
        {@render searchBox("all", allQuery, "Search library")}
        {#if searchingAll}
          <span class="shrink-0 text-[12px] tabular-nums text-muted">
            {allGridItems.length} {allGridItems.length === 1 ? "result" : "results"}
          </span>
        {/if}
      </div>
    {/if}
  </div>

  <div class="relative mt-4 min-h-0 flex-1">
    <div
      id="library-page-list"
      bind:this={scroller}
      use:trackList={{
        scope: `${library?.id}:${filter}:${trimmedTrackQuery}:${cardQuery}`,
        rows: selectionRows,
        total: filter === "history" ? historyTotal : effectiveTracksTotal,
        all: fullList,
        play: i => onplay(selectionRows[i]),
        playGroup: rows => onplayPlaylistTrack(rows[0], 0, rows),
      }}
      class="scroll-none h-full overflow-y-auto px-6 pb-6"
      onscroll={handleScrollerScroll}
      onpointerdown={() => smoothScroll.stop()}
      ontouchstart={() => smoothScroll.stop()}
    >
    {#if filter === "tracks" && !showSpinner && !(isSearchingTracks && displayedTracks.length === 0) && !(effectiveTracksTotal === 0 && displayedTracks.length === 0)}
      <div
        bind:this={tracksHeaderEl}
        class="sticky top-0 z-10 flex items-center gap-3 border-b border-line/60 bg-bg-dark px-2 py-2 text-[11px] font-medium uppercase tracking-wider text-muted"
      >
        <div class="grid min-w-0 flex-1 items-center gap-3 {trackRowCols}">
          <span class="text-right pr-2">#</span>
          <span>Title</span>
          <span>Album</span>
          {#if showTrackYear}
            <span>Year</span>
          {/if}
        </div>
        <span class="grid w-[44px] shrink-0 place-items-center" aria-label="Liked" title="Liked">
          <Heart size="14" aria-hidden="true" />
        </span>
        <span class="flex w-[60px] shrink-0 justify-end" aria-label="Duration" title="Duration">
          <Clock size="14" aria-hidden="true" />
        </span>
      </div>
    {:else if filter === "history" && historyEntries.length > 0}
      <div
        bind:this={historyHeaderEl}
        class="sticky top-0 z-10 flex items-center gap-3 border-b border-line/60 bg-bg-dark px-2 py-2 text-[11px] font-medium uppercase tracking-wider text-muted"
      >
        <span class="min-w-0 flex-1 pl-[52px]">Title</span>
        <span class="w-[118px] shrink-0 text-right">Played</span>
        <span class="flex w-[60px] shrink-0 justify-end" aria-label="Duration" title="Duration">
          <Clock size="14" aria-hidden="true" />
        </span>
        <span class="w-8 shrink-0"></span>
      </div>
    {/if}
    <div bind:this={smoothInnerEl} class="w-full shrink-0">
    {#if showSpinner}
      <div
        class="flex h-full min-h-[240px] items-center justify-center transition-opacity duration-[180ms] ease-out"
        class:opacity-0={spinnerLeaving}
        class:opacity-100={!spinnerLeaving}
        in:fade={{ duration: 160 }}
      >
        <LoadingSpinner label="Loading catalogue ../\/\/\...." />
      </div>
    {:else}
      {#key filter}
        <div in:fade={{ duration: 160 }}>
          {#if filter === "artists"}
            {#if searchingArtists && filteredArtists.length === 0 && artistsCursor === ""}
              {@render noMatch("artists", "No artists match this search.")}
            {:else if artists.length === 0}
              <p class="text-[12px] text-muted">No artists in this library yet.</p>
            {:else}
              <div class="relative w-full" style="height: {artistsWindow.totalHeight}px;">
                <div style="transform: translateY({artistsWindow.offsetY}px);">
                  {#each visibleArtistRows as rowArtists (rowArtists[0]?.id ?? "")}
                    <div
                      class="grid grid-cols-[repeat(auto-fill,minmax(156px,1fr))] gap-x-2"
                      style="height: {artistsGrid.rowHeight}px;"
                    >
                      {#each rowArtists as artist (artist.id)}
                        <BigArtistCard
                          {artist}
                          fluid
                          lazyAvatar
                          subtitle="{artist.songCount} {artist.songCount === 1 ? 'song' : 'songs'}"
                          onopen={onopenArtist}
                        />
                      {/each}
                    </div>
                  {/each}
                </div>
              </div>
            {/if}
          {:else if filter === "playlists"}
            {#if searchingPlaylists && displayedPlaylists.length === 0}
              {@render noMatch("playlists", "No playlists match this search.")}
            {:else if playlists.length === 0}
              <p class="text-[12px] text-muted">No playlists yet.</p>
            {:else}
              <div class="relative w-full" style="height: {playlistsWindow.totalHeight}px;">
                <div style="transform: translateY({playlistsWindow.offsetY}px);">
                  {#each visiblePlaylistRows as rowLists (rowLists[0]?.id ?? "")}
                    <div
                      class="grid grid-cols-[repeat(auto-fill,minmax(156px,1fr))] gap-x-2"
                      style="height: {playlistsGrid.rowHeight}px;"
                    >
                      {#each rowLists as list (list.id)}
                        {@render playlistCard(list)}
                      {/each}
                    </div>
                  {/each}
                </div>
              </div>
            {/if}
          {:else if filter === "all"}
            {#if searchingAll && allGridItems.length === 0}
              {@render noMatch("all", "No albums, playlists or tracks match this search.")}
            {:else if tracks.length === 0 && albums.length === 0 && playlists.length === 0}
              <div class="max-w-[440px]">
                <p class="text-[12px] leading-relaxed text-muted">
                  This library is empty. Import a folder from your computer or add tracks from YouTube Music.
                </p>
                <div class="mt-4 flex flex-wrap gap-2">
                  <button
                    class="h-8 rounded-md bg-fg px-3 text-[12px] font-medium text-bg-dark focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                    onclick={onimportFolder}
                  >
                    Import from computer
                  </button>
                  <button
                    class="h-8 rounded-md border border-line bg-surface px-3 text-[12px] text-fg transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                    onclick={onimportYTM}
                  >
                    Import from YTM
                  </button>
                </div>
              </div>
            {:else}
              <div class="relative w-full" style="height: {allWindow.totalHeight}px;">
                <div style="transform: translateY({allWindow.offsetY}px);">
                  {#each visibleAllRows as rowItems (rowItems[0]?.key ?? "")}
                    <div
                      class="grid grid-cols-[repeat(auto-fill,minmax(156px,1fr))] gap-x-2"
                      style="height: {allGrid.rowHeight}px;"
                    >
                      {#each rowItems as item (item.key)}
                        {#if item.kind === "playlist"}
                          {@render playlistCard(item.list)}
                        {:else if item.kind === "album"}
                          <AlbumCard
                            album={item.album}
                            variant="library"
                            fluid
                            onopen={onopenAlbum}
                            onplay={onplayAlbum}
                          />
                        {:else}
                          <TrackTile track={item.track} fluid onplay={onplay} onopenArtist={onopenTrackArtist} />
                        {/if}
                      {/each}
                    </div>
                  {/each}
                </div>
              </div>
            {/if}
          {:else if filter === "tracks"}
            {#if isSearchingTracks && displayedTracks.length === 0}
              {#if loading}
                <p class="text-[12px] text-muted">Searching tracks...</p>
              {:else}
                <div class="max-w-[380px]">
                  <p class="text-[12px] text-muted">
                    No tracks match these filters.
                  </p>
                  <button
                    type="button"
                    class="mt-3 h-7 cursor-pointer rounded-md border border-line bg-surface px-2.5 text-[12px] font-medium text-fg transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                    onclick={() => {
                      trackQuery = "";
                      liked = offline = false;
                    }}
                  >
                    Clear filters
                  </button>
                </div>
              {/if}
            {:else if effectiveTracksTotal === 0 && displayedTracks.length === 0}
              <p class="text-[12px] text-muted">No tracks in this library yet.</p>
            {:else}
              <div class="min-w-0">
                <div class="relative w-full" style="height: {virtualTracksWindow.totalHeight}px;">
                  <ul
                    class="absolute inset-x-0 top-0 flex flex-col"
                    style="transform: translateY({virtualTracksWindow.offsetY}px);"
                    role="list"
                  >
                    {#each visibleTrackIndices as rowIndex (rowIndex)}
                      {@const track = displayedTracks[rowIndex]}
                      {#if track}
                        {@const active = currentPath !== "" && track.ref === currentPath}
                        {@const artistLabel = track.artist}
                        {@const ytmArtistClickable = Boolean(onopenTrackArtist && track.ref.startsWith("ytm:") && artistLabel)}
                        {@const yearText = formatTrackYear(track.year)}
                        <li
                          class="group flex items-center gap-3 px-2 transition-colors {active
                          ? 'bg-fg/[0.07]'
                          : 'hover:bg-row-hover'}"
                          style="height: {TRACK_ROW_HEIGHT}px;"
                          data-track-index={rowIndex}
                          oncontextmenu={(e) => openTrackMenu(e, track)}
                        >
                          <button
                            type="button"
                            class="grid min-w-0 flex-1 cursor-pointer items-center gap-3 rounded-sm py-1.5 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {trackRowCols}"
                            data-pick
                          >
                            <span
                              class="pr-2 text-right text-[12px] tabular-nums {active
                                ? 'font-medium text-accent'
                                : 'text-muted'}"
                            >
                              {rowIndex + 1}
                            </span>

                            <span class="flex min-w-0 items-center gap-3">
                              <span data-play class="group/cover relative size-10 shrink-0 overflow-hidden rounded-[4px]">
                                <Cover id={track.coverId} src={track.imageUrl ?? ""} size={40} radius={0} class="block" />
                                <span
                                  class="pointer-events-none absolute inset-0 grid place-items-center bg-black/50 text-fg opacity-0 transition-opacity group-hover/cover:opacity-100"
                                  aria-hidden="true"
                                >
                                  <Play size="16" weight="fill" class="-translate-x-[1px]" />
                                </span>
                              </span>
                              <span class="flex min-w-0 flex-1 flex-col gap-0.5">
                                <span
                                  class="truncate font-content text-[13px] font-bold leading-snug {active
                                    ? 'text-accent'
                                    : 'text-fg'}"
                                >
                                  {track.title}
                                </span>
                                {#if ytmArtistClickable}
                                  <span class="flex min-w-0 items-center">
                                    <span
                                      role="link"
                                      tabindex="0"
                                      class="max-w-full cursor-pointer truncate text-[11px] leading-snug text-muted transition-colors hover:text-fg hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                                      onclick={(e) => {
                                        e.stopPropagation();
                                        onopenTrackArtist?.(track);
                                      }}
                                      onkeydown={(e) => {
                                        if (e.key === "Enter" || e.key === " ") {
                                          e.preventDefault();
                                          e.stopPropagation();
                                          onopenTrackArtist?.(track);
                                        }
                                      }}
                                    >
                                      {artistLabel}
                                    </span>
                                  </span>
                                {:else if artistLabel !== ""}
                                  <span class="truncate text-[11px] leading-snug text-muted">
                                    {artistLabel}
                                  </span>
                                {/if}
                              </span>
                            </span>

                            {#if track.album.trim() !== ""}
                              <span class="flex min-w-0 items-center">
                                <span
                                  role="link"
                                  tabindex="0"
                                  title={track.album}
                                  class="max-w-full cursor-pointer truncate text-[12px] text-muted transition-colors hover:text-fg hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                                  onclick={(e) => {
                                    e.stopPropagation();
                                    openTrackAlbum(track);
                                  }}
                                  onkeydown={(e) => {
                                    if (e.key === "Enter" || e.key === " ") {
                                      e.preventDefault();
                                      e.stopPropagation();
                                      openTrackAlbum(track);
                                    }
                                  }}
                                >
                                  {track.album}
                                </span>
                              </span>
                            {:else}
                              <span></span>
                            {/if}

                            {#if showTrackYear}
                              <span class="text-[12px] tabular-nums text-muted">
                                {yearText}
                              </span>
                            {/if}
                          </button>

                          <div class="grid w-[44px] shrink-0 place-items-center">
                            <button
                              type="button"
                              class="dock-btn grid size-8 place-items-center rounded-md transition-colors hover:bg-row-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {track.liked
                                ? 'text-fg'
                                : 'text-muted hover:text-fg'}"
                              aria-label={track.liked ? `Unlike ${track.title}` : `Like ${track.title}`}
                              title={track.liked ? "Unlike" : "Like"}
                              aria-pressed={track.liked}
                              onclick={(e) => {
                                e.stopPropagation();
                                handleLikeTrackRow(track, !track.liked);
                              }}
                            >
                              <Heart size="17" weight={track.liked ? "fill" : "regular"} />
                            </button>
                          </div>

                          <button
                            type="button"
                            tabindex="-1"
                            class="w-[60px] shrink-0 cursor-pointer text-right text-[12px] tabular-nums text-muted"
                            data-pick
                          >
                            {track.durationMs > 0 ? formatTime(track.durationMs) : "--:--"}
                          </button>
                        </li>
                      {:else}
                        <li
                          class="flex items-center gap-3 px-2 text-muted/60"
                          style="height: {TRACK_ROW_HEIGHT}px;"
                          aria-hidden="true"
                        >
                          <div class="grid min-w-0 flex-1 items-center gap-3 {trackRowCols}">
                            <span class="pr-2 text-right text-[12px] tabular-nums">{rowIndex + 1}</span>
                            <span class="flex min-w-0 items-center gap-3">
                              <span class="size-10 shrink-0 rounded-[4px] bg-surface/50"></span>
                              <span class="flex min-w-0 flex-1 flex-col gap-1.5">
                                <span class="h-3 w-40 max-w-full rounded bg-surface/50"></span>
                                <span class="h-2.5 w-24 max-w-full rounded bg-surface/40"></span>
                              </span>
                            </span>
                            <span class="h-3 w-28 max-w-full rounded bg-surface/40"></span>
                            {#if showTrackYear}
                              <span class="h-3 w-9 rounded bg-surface/40"></span>
                            {/if}
                          </div>
                          <span class="w-[44px] shrink-0"></span>
                          <span class="w-[60px] shrink-0"></span>
                        </li>
                      {/if}
                    {/each}
                  </ul>
                </div>
              </div>
            {/if}
          {:else if filter === "history"}
            {#if historyLoading && historyEntries.length === 0}
              <div class="flex min-h-[200px] items-center justify-center">
                <LoadingSpinner label="Loading history..." />
              </div>
            {:else if historyFailed && historyEntries.length === 0}
              <div class="max-w-[380px]">
                <p class="text-[12px] text-muted">Could not load your history.</p>
                <button
                  type="button"
                  class="mt-3 h-7 cursor-pointer rounded-md border border-line bg-surface px-2.5 text-[12px] font-medium text-fg transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                  onclick={reloadHistory}
                >
                  Try again
                </button>
              </div>
            {:else if historyEntries.length === 0}
              <p class="text-[12px] text-muted">No listening history in this library yet.</p>
            {:else}
              <div class="relative w-full" style="height: {virtualHistoryWindow.totalHeight}px;">
                <ul
                  class="absolute inset-x-0 top-0 flex flex-col gap-0.5"
                  style="transform: translateY({virtualHistoryWindow.offsetY}px);"
                  role="list"
                >
                  {#each visibleHistoryEntries as entry, localIndex (entry.id)}
                    {@const historyIndex = virtualHistoryWindow.startIndex + localIndex}
                    {@const track = historyEntryToTrack(entry)}
                    {@const active = currentPath !== "" && entry.ref === currentPath}
                    {@const ytmArtistClickable = Boolean(onopenTrackArtist && entry.ref.startsWith("ytm:") && entry.artist)}
                    <li
                      class="group flex items-center gap-3 rounded-md px-2 py-1.5 transition-colors {active
                        ? 'bg-fg/[0.07]'
                        : 'hover:bg-row-hover'}"
                      style="height: 52px;"
                      data-track-index={historyIndex}
                      oncontextmenu={(e) => openTrackMenu(e, track)}
                    >
                      <button
                        type="button"
                        class="flex min-w-0 flex-1 cursor-pointer items-center gap-3 rounded-sm text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                        data-pick
                      >
                        <span data-play class="group/cover relative size-10 shrink-0 overflow-hidden rounded-[4px]">
                          <Cover id={entry.coverId} src={entry.imageUrl ?? ""} size={40} radius={0} class="block" />
                          <span
                            class="pointer-events-none absolute inset-0 grid place-items-center bg-black/50 text-fg opacity-0 transition-opacity group-hover/cover:opacity-100"
                            aria-hidden="true"
                          >
                            <Play size="16" weight="fill" class="-translate-x-[1px]" />
                          </span>
                        </span>
                        <span class="flex min-w-0 flex-1 flex-col gap-0.5">
                          <span
                            class="truncate font-content text-[13px] font-bold leading-snug {active
                              ? 'text-accent'
                              : 'text-fg'}"
                          >
                            {entry.title}
                          </span>
                          {#if ytmArtistClickable}
                            <span class="flex min-w-0 items-center truncate text-[11px] leading-snug text-muted">
                              <span
                                role="link"
                                tabindex="0"
                                class="max-w-full cursor-pointer truncate transition-colors hover:text-fg hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                                onclick={(e) => {
                                  e.stopPropagation();
                                  onopenTrackArtist?.(track);
                                }}
                                onkeydown={(e) => {
                                  if (e.key === "Enter" || e.key === " ") {
                                    e.preventDefault();
                                    e.stopPropagation();
                                    onopenTrackArtist?.(track);
                                  }
                                }}
                              >
                                {entry.artist}
                              </span>
                              {#if entry.album}
                                <span class="truncate">&nbsp;· {entry.album}</span>
                              {/if}
                            </span>
                          {:else if entry.artist !== ""}
                            <span class="truncate text-[11px] leading-snug text-muted">
                              {entry.artist}{entry.album ? ` · ${entry.album}` : ""}
                            </span>
                          {/if}
                        </span>
                      </button>

                      <span class="w-[118px] shrink-0 text-right text-[11px] tabular-nums text-muted">
                        {historyPlayedLabel(entry)}
                      </span>
                      <span class="w-[60px] shrink-0 text-right text-[12px] tabular-nums text-muted">
                        {entry.durationMs > 0 ? formatTime(entry.durationMs) : "--:--"}
                      </span>
                      <button
                        type="button"
                        class="dock-btn grid size-8 shrink-0 cursor-pointer place-items-center rounded-md text-muted opacity-0 transition-opacity hover:bg-row-hover hover:text-fg focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus group-hover:opacity-100"
                        aria-label="Remove from history"
                        title="Remove from history"
                        onclick={() => void removeHistoryEntry(entry)}
                      >
                        <X size="15" weight="bold" />
                      </button>
                    </li>
                  {/each}
                </ul>
              </div>
            {/if}
          {:else if searchingAlbums && sortedAlbums.length === 0 && albumsCursor === ""}
            {@render noMatch("albums", "No albums match this search.")}
          {:else if albums.length === 0}
            <p class="text-[12px] text-muted">No albums in this library yet.</p>
          {:else}
            <div class="relative w-full" style="height: {albumsWindow.totalHeight}px;">
              <div style="transform: translateY({albumsWindow.offsetY}px);">
                {#each visibleAlbumRows as rowAlbums (rowAlbums[0]?.id ?? "")}
                  <div
                    class="grid grid-cols-[repeat(auto-fill,minmax(156px,1fr))] gap-x-2"
                    style="height: {albumsGrid.rowHeight}px;"
                  >
                    {#each rowAlbums as album (album.id)}
                      <AlbumCard {album} variant="library" fluid onopen={onopenAlbum} onplay={onplayAlbum} />
                    {/each}
                  </div>
                {/each}
              </div>
            </div>
          {/if}
        </div>
      {/key}
    {/if}
    </div>
    </div>

    <ScrollBar
      target={scroller ?? undefined}
      controlsId="library-page-list"
      label="Library scroll"
      contentKey={`${filter}:${library?.id ?? ""}:${playlists.length}:${albums.length}:${artists.length}:${displayedTracks.length}:${effectiveTracksTotal}:${trimmedTrackQuery}:${cardQuery}:${loading}:${historyEntries.length}:${historyTotal}`}
    />
  </div>
  {/if}
</div>
{/if}

<style>
  @keyframes refresh-shake {
    0%,
    100% {
      transform: translateX(0);
    }
    20% {
      transform: translateX(-4px);
    }
    40% {
      transform: translateX(4px);
    }
    60% {
      transform: translateX(-3px);
    }
    80% {
      transform: translateX(3px);
    }
  }

  .animate-refresh-shake {
    animation: refresh-shake 340ms cubic-bezier(0.36, 0.07, 0.19, 0.97) both;
  }
</style>
