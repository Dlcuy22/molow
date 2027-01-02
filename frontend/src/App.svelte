<script lang="ts">
  import { onMount } from "svelte";
  import { Events, Window } from "@wailsio/runtime";
  import { get } from "svelte/store";
  import { createLikedController } from "./lib/like-state";
  import { hasActiveModal } from "./lib/motion";
  import Check from "phosphor-svelte/lib/Check";
  import SpeakerHigh from "phosphor-svelte/lib/SpeakerHigh";
  import SpeakerSlash from "phosphor-svelte/lib/SpeakerSlash";
  import LinkIcon from "phosphor-svelte/lib/LinkIcon";
  import WarningCircle from "phosphor-svelte/lib/WarningCircle";
  import {
    connect,
    commands,
    player,
    appSettings,
    connectionFailed,
    sessionState,
    spectrumConfig,
    waitForSettingsSave,
    whenSessionStateReady,
  } from "./lib/store";
  import {
    connectLibrary,
    homePage,
    homeLoading,
    loadHome,
    refreshHome,
    libraryPage,
    libraryLoading,
    librarySyncRev,
    libraries,
    libraryId,
    libraryPlaylists,
    activePlaylist,
    activePlaylistTracks,
    activePlaylistLoading,
    activePlaylistError,
    loadLibrary,
    loadMoreLibraryTracks,
    loadMoreLibraryAlbums,
    loadMoreLibraryArtists,
    selectLibrary,
    openAlbumView,
    openArtistView,
    openPlaylist,
    closePlaylist,
    playTrack,
    playAlbum,
    playPlaylist,
    playRefs,
    albumRefs,
    playlistRefs,
    setLiked,
    setLikedBatch,
    queueNext,
    queueLast,
    queueAndPlayLast,
    addToPlaylist,
    removeFromPlaylist,
    createPlaylistAndAdd,
    renamePlaylist,
    deletePlaylist,
    likeRef,
    isLiked,
    cachedAccents,
    loadAccents,
    loadLyrics,
    clearLyricsProbeCache,
    mapLyricsDocument,
    translateLyrics,
    addLibrary,
    addNavidromeLibrary,
    createLibrary,
    getNavidromeConfig,
    testNavidromeConnection,
    updateLibrary,
    updateNavidromeLibrary,
    removeLibrary,
    rescanLibrary,
    setPlaylistWatched,
    importSongModal,
    closeImportSongModal,
    loadHistoryPage,
    deleteHistoryEntries,
    syncHistoryImport,
  } from "./lib/library";
  import type { Album, LibraryInfo, Lyrics, Playlist, Track } from "./lib/types";
  import { FLAG_PLAYABLE } from "./lib/types";
  import { isPlaylistQueueActive, type PlaylistPlayback } from "./lib/playlist-view";
  import { percent } from "./lib/format";
  import { installKeyboard, shouldIgnoreTarget, type ShortcutAction } from "./lib/shortcuts";
  import { clearToast, showToast, toasts } from "./lib/toast";
  import { formatUpdateKB, updateProgress } from "./lib/update";
  import { PlayerService } from "../bindings/github.com/dlcuy22/molow/backend";
  import type { UpdateProgressEvent } from "../bindings/github.com/dlcuy22/molow/backend/models";
  import DownloadSimple from "phosphor-svelte/lib/DownloadSimple";
  import { muted, toggleMute, volume, volumeBy } from "./lib/volume";
  import {
    normalizeVolumeAccelRampMs,
    normalizeVolumeStep,
    VolumeHoldController,
  } from "./lib/volume-hold";
  import { nextShuffleTarget, showShuffleToast } from "./lib/shuffle";
  import { nextRepeatTarget, showRepeatToast, type RepeatMode } from "./lib/repeat";
  import { isPinned as isPinnedRow, togglePin as togglePinRows, type Pin } from "./lib/pins";
  import Sidebar from "./lib/ui/Sidebar.svelte";
  import Dock from "./lib/ui/Dock.svelte";
  import SelectionBar from "./lib/ui/SelectionBar.svelte";
  import { activeSelection } from "./lib/track-selection";
  import AddMenu from "./lib/ui/AddMenu.svelte";
  import QueueWindow from "./lib/ui/QueueWindow.svelte";
  import ContextMenu from "./lib/ui/ContextMenu.svelte";
  import LibraryDialog from "./lib/ui/LibraryDialog.svelte";
  import YtmAuthDialog from "./lib/ui/YtmAuthDialog.svelte";
  import SignOutDialog from "./lib/ui/SignOutDialog.svelte";
  import ImportSongDialog from "./lib/ui/ImportSongDialog.svelte";
  import QueuePlaylistDialog from "./lib/ui/QueuePlaylistDialog.svelte";
  import RenameDialog from "./lib/ui/RenameDialog.svelte";
  import ConfirmDialog from "./lib/ui/ConfirmDialog.svelte";
  import ErrorModal, { isBotCheckError } from "./lib/ui/ErrorModal.svelte";
  import Modal from "./lib/ui/Modal.svelte";
  import ShortcutsModal from "./lib/ui/ShortcutsModal.svelte";
  import {
    authDialog,
    closeAuthDialog,
    closeSignOutDialog,
    connectedLibraries,
    loadConnectedLibraries,
    openReauthDialog,
    openSignOutDialog,
    signOutDialog,
    statusForLibrary,
  } from "./lib/auth";
  import { closeContextMenu, contextMenu } from "./lib/ui/context-menu.svelte";
  import { menuItemsFor, type MenuDeps } from "./lib/ui/menu-items";
  import HomePage from "./pages/HomePage.svelte";
  import LibraryPage from "./pages/LibraryPage.svelte";
  import SearchPage from "./pages/SearchPage.svelte";
  import AlbumPlayer from "./pages/AlbumPlayer.svelte";
  import PlaylistView from "./lib/ui/PlaylistView.svelte";
  import YtmArtistView from "./lib/ui/YtmArtistView.svelte";
  import {
    activeYtmArtist,
    activeYtmArtistError,
    activeYtmArtistLoading,
    activeYtmArtistOpen,
    backFromYtmArtist,
    closeYtmArtist,
    openYtmAlbumView,
    openYtmPlaylistView,
    openYtmArtistById,
    openYtmArtistForAlbum,
    openYtmArtistForTrack,
    openYtmLibraryArtist,
    playYtmAlbum,
    restoreYtmArtistFromAlbum,
    retryYtmArtist,
    shuffleYtmArtistTracks,
    ytmArtistLocalFallback,
    ytmArtistReturn,
    ytmArtistStack,
  } from "./lib/ytm-artist";
  import CommandPalette from "./lib/components/CommandPalette.svelte";
  import SettingsPanel from "./lib/components/settings/SettingsPanel.svelte";
  import type { SettingsTab } from "./lib/components/settings/settings-search";
  import Toaster from "./lib/components/Toaster.svelte";

  // One subscription to the Go push stream; connect returns its teardown.
  onMount(connect);
  onMount(connectLibrary);
  onMount(() => {
    void loadConnectedLibraries();
  });

  let ipFlagErrorOpen = $state(false);
  let lastBotErrorSeen = "";
  $effect(() => {
    const err = $player.error ?? "";
    if (err === "") {
      lastBotErrorSeen = "";
      return;
    }
    if (err !== lastBotErrorSeen && isBotCheckError(err)) {
      lastBotErrorSeen = err;
      ipFlagErrorOpen = true;
    }
  });

  const snap = $derived($player);
  const trackPath = $derived(snap.path);
  const queue = $derived(snap.queue ?? []);
  const hasQueue = $derived(queue.length > 0);

  let tab = $state<"home" | "library" | "search">("home");
  let searchFocusToken = $state(0);
  let devEmptyHome = $state(false);
  // The sidebar's size is session state, not a panel preference, so a restart
  // reopens the rail where the user left it. The store's copy is the truth;
  // the local state follows it and only commits back when the handle lets go.
  let sidebarWidth = $state(200);
  $effect(() => {
    sidebarWidth = $sessionState.sidebarWidth;
  });

  function openYtmArtistFromTrack(ref: string, artistName = "", artistId = "") {
    if (!ref.startsWith("ytm:")) {
      return;
    }
    if (playerOpen) {
      closePlayer();
    }
    void openYtmArtistForTrack(ref, artistName, artistId);
  }

  function openYtmArtistCredit(track: Track, artist?: { name: string; id?: string }) {
    openYtmArtistFromTrack(track.ref, artist?.name || track.artist, artist?.id ?? "");
  }

  function openLibraryArtist(artist: Artist) {
    const lib = $libraries.find((l) => l.id === artist.libraryId);
    if (lib?.kind === "ytm") {
      void openYtmLibraryArtist(artist);
      return;
    }
    void openArtistView(artist);
  }

  function commitSidebarWidth(w: number) {
    commands.setSidebarWidth(w);
  }

  let filter = $state("all");
  let addOpen = $state(false);
  let settingsInitialTab = $state<SettingsTab>("general");
  let queueOpen = $state(false);
  let playerOpen = $state(false);
  // Mounted stays true through the closing transition, so the sheet can
  // animate down before it is removed. Covered hides the background shell once
  // the opaque sheet has finished sliding in, stopping hidden layout/paint work.
  let playerMounted = $state(false);
  let playerCovered = $state(false);
  let playerTimer: ReturnType<typeof setTimeout> | undefined;

  let lyricsDoc = $state<{ path: string; doc: Lyrics | null }>({ path: "", doc: null });
  let lyricsSettledPath = $state("");
  const lyrics = $derived(lyricsDoc.path === snap.path ? lyricsDoc.doc : null);
  const lyricsLoading = $derived(
    snap.path !== "" && lyricsSettledPath !== snap.path,
  );
  let translateLoading = $state(false);
  let translateSeq = 0;
  let translatedKey = "";
  let accents = $state<string[]>([]);
  let liked = $state(false);

  const greeting = $derived.by(() => {    const h = new Date().getHours();
    if (h < 12) {
      return "For you this morning";
    }
    if (h < 18) {
      return "For you this afternoon";
    }

    return "For you this evening";
  });

  const filterTab = (f: string) => {    switch (f) {
      case "artists":
        return "artists";
      case "playlists":
        return "playlists";
      case "albums":
        return "albums";
      case "tracks":
        return "tracks";
      case "history":
        return "history";
      default:
        return "all";
    }
  };

  function setFilter(f: string) {
    filter = f;
    void loadLibrary(filterTab(f));
  }

  // The album player sheet is the only consumer of the lyric column and the
  // spectrum pane, so the Go pumps idle while it is down. The report follows
  // the mount, not the open flag: the sheet keeps drawing through its closing
  // transition and only unmounts once it has slid away.
  $effect(() => {
    commands.setAlbumPlayerOpen(playerMounted);
  });

  let lastLoggedRoute = "";
  $effect(() => {
    const route = $activeYtmArtistOpen
      ? `ytm-artist:${$activeYtmArtist?.id ?? "loading"}`
      : $activePlaylist
        ? `playlist:${$activePlaylist.id}`
        : tab;
    if (route !== lastLoggedRoute) {
      lastLoggedRoute = route;
      commands.logUIEvent("route", route);
    }
  });

  let lastPaletteOpen = false;
  $effect(() => {
    if (paletteOpen !== lastPaletteOpen) {
      lastPaletteOpen = paletteOpen;
      commands.logUIEvent(paletteOpen ? "search modal: opened" : "search modal: closed", paletteSource);
    }
  });

  let lastSettingsOpen = false;
  $effect(() => {
    if (settingsOpen !== lastSettingsOpen) {
      lastSettingsOpen = settingsOpen;
      commands.logUIEvent(settingsOpen ? "settings: opened" : "settings: closed");
    }
  });

  // The lyric column and the backdrop follow the track, not the page.
  let lyricPath = "";
  let lyricsFetchedWithMeta = "";
  let lyricsSeq = 0;
  let lyricsProbeTimer: ReturnType<typeof setTimeout> | undefined;

  // Backend syncLyrics waits for duration (and title on local files) before starting providers.
  const lyricsMetaReady = $derived(
    snap.path !== "" &&
      snap.duration > 0 &&
      (snap.title !== "" || snap.path.startsWith("ytm:")),
  );

  const setLyrics = (path: string, doc: Parameters<typeof mapLyricsDocument>[0]) => {
    lyricsDoc = {
      path,
      doc: mapLyricsDocument(doc),
    };
  };

  $effect(() => {
    const path = snap.path;
    const ready = lyricsMetaReady;
    const newTrack = path !== lyricPath;
    const metaJustReady = !newTrack && ready && lyricsFetchedWithMeta !== path && lyricsSettledPath !== path;
    if (!newTrack && !metaJustReady) {
      return;
    }

    clearTimeout(lyricsProbeTimer);
    if (newTrack) {
      lyricPath = path;
      lyricsFetchedWithMeta = "";
      lyricsSettledPath = "";
      lyricsDoc = { path, doc: null };
    }
    const seq = ++lyricsSeq;
    if (path === "") {
      lyricsSettledPath = "";
      return;
    }
    if (ready) {
      lyricsFetchedWithMeta = path;
    }
    void loadLyrics(path).then((doc) => {
      if (lyricPath !== path || lyricsSeq !== seq) {
        return;
      }
      if (doc !== null) {
        setLyrics(path, doc);
        lyricsSettledPath = path;
        return;
      }
      if (ready) {
        setLyrics(path, null);
        lyricsSettledPath = path;
        return;
      }
      // Keep loading until duration/tags land so the provider chain can run;
      // cap the wait in case a stream never reports a duration.
      lyricsProbeTimer = setTimeout(() => {
        if (lyricPath === path && lyricsSettledPath !== path) {
          setLyrics(path, null);
          lyricsSettledPath = path;
        }
      }, 4000);
    });
  });

  const romanizationKey = $derived(
    `${$appSettings.playback.lyrics.autoRomanization}:${$appSettings.playback.lyrics.romanizationLanguage}:${$appSettings.playback.lyrics.autoSpacing}`,
  );
  let lastRomanizationKey: string | undefined;

  // Reload the open sheet after romanization settings commit on Go.
  $effect(() => {
    const key = romanizationKey;
    if (lastRomanizationKey === undefined) {
      lastRomanizationKey = key;
      return;
    }
    if (key === lastRomanizationKey) {
      return;
    }
    lastRomanizationKey = key;
    // Cached probes carry romanized/spaced text from the old settings, so
    // Switch lyrics must re-probe instead of serving the stale sheet.
    clearLyricsProbeCache();
    if (lyricPath === "") {
      return;
    }
    const path = lyricPath;
    const seq = ++lyricsSeq;
    void waitForSettingsSave().then(() => {
      if (lyricPath !== path || lyricsSeq !== seq) {
        return;
      }
      return loadLyrics(path).then((doc) => {
        if (lyricPath === path && lyricsSeq === seq) {
          setLyrics(path, doc);
          lyricsSettledPath = path;
        }
      });
    });
  });

  const UPDATE_TOAST_WIDTH = 340;

  onMount(() =>
    Events.On("molo:update-available", (ev) => {
      const info = ev.data as { version: string };
      updateProgress.set(null);
      showToast({
        key: "app-update",
        kind: "message",
        label: `Nightly ${info.version} is available`,
        icon: DownloadSimple,
        width: UPDATE_TOAST_WIDTH,
        persistent: true,
        actionLabel: "Update",
        onAction: () => {
          void PlayerService.InstallAvailableUpdate().catch((err) => {
            showToast({
              key: "app-update",
              kind: "message",
              tone: "danger",
              width: UPDATE_TOAST_WIDTH,
              label: `Download failed: ${err instanceof Error ? err.message : String(err)}`,
              icon: WarningCircle,
            });
          });
        },
      });
    }),
  );

  onMount(() =>
    Events.On("molo:update-progress", (ev) => {
      const p = ev.data as UpdateProgressEvent | null;
      if (!p) return;
      updateProgress.set(p);
      if (p.state === "running") {
        const label = p.stage === "simple-ui" ? "Downloading Simple UI" : "Downloading update";
        const hasTotal = p.total > 0;
        const frac = hasTotal ? Math.min(1, Math.max(0, p.written / p.total)) : 0;
        const text = hasTotal
          ? `${Math.round(frac * 100)}%`
          : p.written > 0
            ? formatUpdateKB(p.written)
            : "";
        showToast({
          key: "app-update",
          kind: "progress",
          label,
          icon: DownloadSimple,
          width: UPDATE_TOAST_WIDTH,
          value: frac,
          text,
          indeterminate: !hasTotal,
          persistent: true,
        });
        return;
      }
      if (p.state === "done") {
        const actionLabel = p.installMethod ? "Install & restart" : "Restart & apply";
        showToast({
          key: "app-update",
          kind: "message",
          label: p.version ? `Nightly ${p.version} ready` : "Update ready",
          icon: Check,
          width: UPDATE_TOAST_WIDTH,
          persistent: true,
          actionLabel,
          onAction: () => {
            void PlayerService.RestartForUpdate()
              .then(() => {
                const cur = get(toasts).find((t) => t.key === "app-update");
                if (cur) clearToast(cur.id);
              })
              .catch((err) => {
                showToast({
                  key: "app-update",
                  kind: "message",
                  tone: "danger",
                  width: UPDATE_TOAST_WIDTH,
                  label: err instanceof Error ? err.message : String(err),
                  icon: WarningCircle,
                });
              });
          },
        });
        return;
      }
      if (p.state === "error") {
        showToast({
          key: "app-update",
          kind: "message",
          tone: "danger",
          width: UPDATE_TOAST_WIDTH,
          label: p.error ? `Download failed: ${p.error}` : "Download failed",
          icon: WarningCircle,
        });
      }
    }),
  );

  interface DownloadEventPayload {
    id: string;
    libraryId: string;
    action: "download" | "remove";
    state: "running" | "done" | "error";
    done: number;
    total: number;
    bytes: number;
    totalBytes: number;
    trackTitle?: string;
    detail?: string;
  }

  function formatDownloadBytes(bytes: number): string {
    if (bytes < 1024 * 1024) return `${Math.max(1, Math.round(bytes / 1024))} KB`;
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  }

  onMount(() =>
    Events.On("molo:download", (ev) => {
      const p = ev.data as DownloadEventPayload | null;
      if (!p) return;
      const key = "download";
      if (p.state === "running") {
        const title = p.trackTitle || (p.action === "remove" ? "Removing downloads" : "Downloading tracks");
        const count = p.total > 1 ? ` (${Math.min(p.done + 1, p.total)}/${p.total})` : "";
        let value = 0;
        let text = "";
        let indeterminate = false;
        if (p.totalBytes > 0) {
          const trackFrac = Math.min(1, p.bytes / p.totalBytes);
          value = p.total > 1 ? (p.done + trackFrac) / p.total : trackFrac;
          text = `${Math.round(trackFrac * 100)}%`;
        } else if (p.total > 1) {
          value = p.done / p.total;
          text = `${p.done}/${p.total}`;
          indeterminate = p.done === 0;
        } else {
          indeterminate = true;
          text = p.bytes > 0 ? formatDownloadBytes(p.bytes) : "";
        }
        showToast({
          key,
          kind: "progress",
          label: `${title}${count}`,
          icon: DownloadSimple,
          value,
          text,
          indeterminate,
          persistent: true,
        });
        return;
      }
      if (p.state === "error") {
        showToast({
          key,
          kind: "message",
          label: p.detail || "Download failed",
          icon: WarningCircle,
        });
        return;
      }
      showToast({
        key,
        kind: "message",
        label: p.detail || (p.action === "remove" ? "Download removed" : "Download saved"),
        icon: DownloadSimple,
      });
    }),
  );

  // Pick up a late sidecar write silently without re-triggering the spinner.
  onMount(() =>
    Events.On("molo:lyrics", (ev) => {
      const path = ev.data as string;
      if (path !== lyricPath || lyrics !== null) {
        return;
      }
      const seq = ++lyricsSeq;
      void loadLyrics(path).then((doc) => {
        if (lyricPath === path && lyricsSeq === seq) {
          setLyrics(path, doc);
          lyricsSettledPath = path;
        }
      });
    }),
  );

  const translationPrefsKey = $derived(
    `${$appSettings.playback.lyrics.translationLanguage ?? "en"}:${$appSettings.playback.lyrics.translationProvider ?? "auto"}`,
  );

  $effect(() => {
    const active = Boolean($sessionState.translateLyrics);
    const mounted = playerMounted;
    const path = lyricPath;
    const doc = lyrics;
    const prefs = translationPrefsKey;
    if (!active || !mounted || path === "" || doc === null) {
      if (!active) {
        translatedKey = "";
      }
      translateSeq++;
      translateLoading = false;
      return;
    }
    const key = `${path}|${doc.source}|${doc.provider ?? ""}|${prefs}`;
    if (translatedKey === key) {
      return;
    }
    translatedKey = key;
    const seq = ++translateSeq;
    translateLoading = true;
    void waitForSettingsSave()
      .then(() => {
        if (seq !== translateSeq || lyricPath !== path) {
          return null;
        }
        return translateLyrics(path);
      })
      .then((nextDoc) => {
        if (seq !== translateSeq || lyricPath !== path) {
          return;
        }
        translateLoading = false;
        if (nextDoc !== null) {
          setLyrics(path, nextDoc);
        }
      })
      .catch(() => {
        if (seq !== translateSeq || lyricPath !== path) {
          return;
        }
        translateLoading = false;
        showToast({
          key: "lyrics-translate",
          kind: "message",
          label: "Could not translate lyrics",
          icon: WarningCircle,
        });
      });
  });

  let accentId = "";
  $effect(() => {
    const id = snap.coverId;
    if (id === "") {
      // Hold the current backdrop across transient empty-metadata frames during
      // track switches; clear once idle/stopped or a loaded track has no cover.
      if (snap.path === "" || snap.title !== "") {
        accentId = "";
        accents = [];
      }
      return;
    }
    if (id === accentId) {
      return;
    }
    accentId = id;
    const hit = cachedAccents(id);
    if (hit) {
      if (hit[0] !== accents[0] || hit[1] !== accents[1]) {
        accents = hit;
      }
      return;
    }
    void loadAccents(id).then((hex) => {
      if (accentId === id && (hex[0] !== accents[0] || hex[1] !== accents[1])) {
        accents = hex;
      }
    });
  });

  const likedController = createLikedController({
    isLiked,
    toggleLike: likeRef,
    onChange: (on) => {
      liked = on;
    },
  });

  $effect(() => {
    likedController.sync($libraryId, trackPath, $librarySyncRev);
  });

  function toggleLike() {
    likedController.toggle($libraryId, snap.path);
  }

  function likeQueueTrack(ref: string) {
    if (ref === "") {
      return;
    }
    if (ref === snap.path) {
      toggleLike();
      return;
    }
    void likeRef(ref);
  }

  function showPlayer() {
    if (!playerOpen) get(activeSelection)?.clear();
    clearTimeout(playerTimer);
    playerCovered = false;
    playerOpen = true;
    playerMounted = true;
  }

  function finishEnterPlayer() {
    if (playerOpen) {
      playerCovered = true;
    }
  }

  function finishClosePlayer() {
    clearTimeout(playerTimer);
    if (!playerOpen) {
      playerMounted = false;
      playerVideoFullscreen = false;
    }
  }

  function openPlayer() {
    if (hasQueue) {
      closeQueue();
      showPlayer();
    }
  }

  function openAlbum(album: Album) {
    if (album.libraryId === "ytm") {
      void openYtmAlbumView(album);
      return;
    }
    void openAlbumView(album);
  }

  // closePlayer lowers the sheet before unmounting it: the CSS transition owns
  // the motion, and the timer only acts as a fallback if transitionend is skipped.
  function closePlayer() {
    get(activeSelection)?.clear();
    playerCovered = false;
    playerOpen = false;
    clearTimeout(playerTimer);
    playerTimer = setTimeout(finishClosePlayer, 600);
  }

  function playLibraryTrack(track: Track) {
    playlistPlayback = null;
    void playTrack(track);
  }

  function closeQueue() {
    queueOpen = false;
  }

  function toggleQueue() {
    if (queueOpen) {
      closeQueue();
    } else {
      queueOpen = true;
    }
  }

  let renaming = $state<Playlist | null>(null);
  let creatingPlaylist = $state<{
    refs: string[];
    open?: boolean;
    allowAppend?: boolean;
    afterCreate?: () => void;
  } | null>(null);
  const editablePlaylists = $derived(
    $libraryPlaylists.filter((p) => p.owned !== false && p.remoteId !== "LM" && p.remoteId !== "VLLM"),
  );
  let confirming = $state<{ title: string; body: string; confirmLabel?: string; run: () => void } | null>(null);
  let libraryDialog = $state<
    | { mode: "create"; initialKind: "local" | "ytm" | "navidrome" }
    | { mode: "edit"; library: LibraryInfo; serverUrl: string; username: string }
    | null
  >(null);
  let libraryDialogBusy = $state(false);
  let libraryDialogError = $state("");

  const activeLibraryInfo = $derived($libraries.find((l) => l.id === $libraryId) ?? null);
  const activeLibraryAuth = $derived(
    activeLibraryInfo ? (statusForLibrary($connectedLibraries, activeLibraryInfo.id) ?? null) : null,
  );

  function openCreateLibrary(initialKind: "local" | "ytm" | "navidrome" = "local") {
    addOpen = false;
    libraryDialogError = "";
    libraryDialogBusy = false;
    libraryDialog = { mode: "create", initialKind };
  }

  async function openEditLibrary(id: string) {
    const lib = $libraries.find((l) => l.id === id);
    if (!lib) {
      return;
    }
    libraryDialogError = "";
    libraryDialogBusy = false;
    let serverUrl = "";
    let username = "";
    if (lib.kind === "navidrome") {
      try {
        const cfg = await getNavidromeConfig(id);
        serverUrl = cfg.serverUrl;
        username = cfg.username;
      } catch (err) {
        libraryDialogError = err instanceof Error ? err.message : "Could not load Navidrome configuration";
      }
    }
    libraryDialog = { mode: "edit", library: lib, serverUrl, username };
  }

  function closeLibraryDialog() {
    if (libraryDialogBusy) {
      return;
    }
    libraryDialog = null;
    libraryDialogError = "";
  }

  async function submitLibraryDialog(name: string, description: string) {
    const dialog = libraryDialog;
    if (!dialog || libraryDialogBusy) {
      return;
    }
    libraryDialogBusy = true;
    libraryDialogError = "";
    try {
      const res =
        dialog.mode === "create"
          ? await createLibrary(name, description)
          : await updateLibrary(dialog.library.id, name, description);
      if (res.error !== "") {
        libraryDialogError = res.error;

        return;
      }
      libraryDialog = null;
      if (dialog.mode === "create") {
        filter = "all";
        tab = "library";
      }
    } finally {
      libraryDialogBusy = false;
    }
  }

  async function submitNavidromeDialog(payload: {
    name: string;
    description: string;
    serverUrl: string;
    username: string;
    password: string;
  }) {
    const dialog = libraryDialog;
    if (!dialog || libraryDialogBusy) {
      return;
    }
    libraryDialogBusy = true;
    libraryDialogError = "";
    try {
      const res =
        dialog.mode === "create"
          ? await addNavidromeLibrary(
              payload.name,
              payload.description,
              payload.serverUrl,
              payload.username,
              payload.password,
            )
          : await updateNavidromeLibrary(
              dialog.library.id,
              payload.name,
              payload.description,
              payload.serverUrl,
              payload.username,
              payload.password,
            );
      if (res.error !== "") {
        libraryDialogError = res.error;

        return;
      }
      libraryDialog = null;
      if (dialog.mode === "create") {
        filter = "all";
        tab = "library";
      }
    } finally {
      libraryDialogBusy = false;
    }
  }

  function handleLikeTrack(track: Track, nextLiked: boolean) {
    likedController.syncExternal(
      $libraryId,
      snap.path,
      track.ref === snap.path,
      nextLiked,
      setLiked(track, nextLiked),
    );
  }

  let playlistPlayback = $state<PlaylistPlayback | null>(null);

  const queuePaths = $derived(queue.map((row) => row.path));
  const playlistQueueActive = $derived(
    $activePlaylist
      ? isPlaylistQueueActive(
          $activePlaylist.id,
          $activePlaylistTracks,
          queuePaths,
          snap.state,
          playlistPlayback,
        )
      : false,
  );
  const playlistQueuePlaying = $derived(playlistQueueActive && snap.state === "playing");

  function playPlaylistTracks(tracks: Track[], startIndex = 0) {
    const refs = tracks.map((t) => (t.flags & FLAG_PLAYABLE) ? t.ref : "");
    if (!refs[startIndex]) return;
    playlistPlayback = $activePlaylist ? { playlistId: $activePlaylist.id, refs: refs.filter(Boolean) } : null;
    void PlayerService.PlayRefsAt(refs, startIndex).catch((error) =>
      showToast({key:"play-list", kind:"message", label:String(error), icon:WarningCircle}));
  }

  async function handleTogglePin(libraryId: string, kind: "album" | "playlist", id: string) {
    await whenSessionStateReady();
    sessionState.update((s) => {
      const curr = (s.pins ?? []) as Pin[];
      const pins = togglePinRows(curr, { libraryId, kind, id } as Pin) as never[];
      commands.setPins(pins as never[]);
      return { ...s, pins };
    });
  }

  // Capture the selection before activating a menu item closes the menu.
  function afterMenuAction(clear: (() => void) | undefined) {
    if (!clear) return;
    return () => {
      if (creatingPlaylist) creatingPlaylist.afterCreate = clear;
      else clear();
    };
  }

  const menuDeps = $derived<MenuDeps>({
    playlists: $libraryPlaylists,
    next: (refs) => void queueNext(refs),
    cachedRefs: async (refs, folder = "") =>
      (folder
        ? await PlayerService.DownloadedTrackRefsInFolder(refs, folder)
        : await PlayerService.DownloadedTrackRefs(refs)) ?? [],
    cache: async (refs, remove, folder = "") => {
      try {
        if (remove) {
          if (folder) {
            await PlayerService.RemoveDownloadedTracksFromFolder(refs, folder);
          } else {
            await PlayerService.RemoveDownloadedTracks(refs);
          }
        } else {
          await PlayerService.DownloadTracks(refs, folder);
        }
      } catch (error) {
        showToast({
          key: "download",
          kind: "message",
          label: error instanceof Error ? error.message : String(error),
          icon: WarningCircle,
        });
      }
    },
    last: (refs) => void queueLast(refs),
    like: (track, liked) => handleLikeTrack(track, liked),
    likeMany: async (tracks, liked) => {
      const failed = await setLikedBatch(tracks, liked);
      if (failed) showToast({key:"bulk-like", kind:"message", label:`${failed} of ${tracks.length} tracks failed`, icon:WarningCircle});
    },
    addToPlaylist: (id, refs) => void addToPlaylist(id, refs),
    removeFromPlaylist: (list, refs) => void removeFromPlaylist(list, refs),
    createPlaylistWithTracks:
      $libraryId !== ""
        ? (refs) => {
            creatingPlaylist = { refs };
          }
        : undefined,
    albumRefs,
    playlistRefs,
    play: (refs) => {
      playlistPlayback = null;
      void playRefs(refs);
      openPlayer();
    },
    openAlbum,
    openPlaylist: (id) => {
      tab = "library";
      void openPlaylist(id);
    },
    renamePlaylist: (list) => {
      renaming = list;
    },
    deletePlaylist: (list) => {
      const unsave = list.owned === false;
      confirming = {
        title: unsave ? "Remove from library" : "Delete playlist",
        body: unsave
          ? `"${list.name}" will be removed from your YouTube Music library.`
          : `"${list.name}" leaves Molow. Its songs stay in the library.`,
        confirmLabel: unsave ? "Remove" : "Delete",
        run: () => void deletePlaylist(list.id),
      };
    },
    copyLink: (url) => {
      void navigator.clipboard
        ?.writeText(url)
        .then(() =>
          showToast({ key: "copy-link", kind: "message", label: "Copied link", icon: LinkIcon }),
        )
        .catch(() =>
          showToast({
            key: "copy-link",
            kind: "message",
            label: "Could not copy link",
            icon: WarningCircle,
          }),
        );
    },
    openLibrary: (id) => {
      tab = "library";
      void selectLibrary(id);
    },
    editLibrary: (id) => openEditLibrary(id),
    rescanLibrary: (id) => void rescanLibrary(id),
    libraryKindFor: (id) => $libraries.find((l) => l.id === id)?.kind ?? "",
    libraryStatusFor: (id) => statusForLibrary($connectedLibraries, id),
    reSignInLibrary: (id) => {
      const lib = $libraries.find((l) => l.id === id);
      if (lib) {
        void openReauthDialog(lib.id, lib.name, lib.kind);
      }
    },
    signOutLibrary: (id) => {
      const lib = $libraries.find((l) => l.id === id);
      if (lib) {
        openSignOutDialog(lib.id, lib.name);
      }
    },
    togglePlaylistWatch: (list, watched) => void setPlaylistWatched(list.libraryId, list.id, watched),
    isPinned: (lid, kind, id) => isPinnedRow(($sessionState.pins ?? []) as Pin[], lid, kind, id),
    togglePin: (lid, kind, id) => void handleTogglePin(lid, kind, id),
    isDefaultLibrary: (id) =>
      Boolean($sessionState.defaultLibraryId && $sessionState.defaultLibraryId === id),
    setDefaultLibrary: (id) => commands.setDefaultLibraryId(id),
    likeQueueTrack,
    removeQueueTrack: (index) => void commands.removeQueue(index),
    removeQueueIndices: (indices) => void commands.removeQueueIndices(indices),
    insertNextUpNext: (index) => void commands.insertNextUpNext(index),
    appendUpNext: (index) => void commands.appendUpNext(index),
    removeUpNext: (index) => void commands.removeUpNext(index),
    clearQueue: () => void commands.clearQueue(),
    removeLibrary: (id) => {
      const name = $libraries.find((l) => l.id === id)?.name ?? "this library";
      confirming = {
        title: "Remove library",
        body: `${name} leaves Molow. The audio files on disk are not touched.`,
        run: () => void removeLibrary(id).then(() => loadConnectedLibraries()),
      };
    },
  });

  function outside(e: PointerEvent) {
    const target = e.target as HTMLElement | null;
    const inside = (sel: string) => target?.closest(sel) != null;
    if (addOpen && !inside('[data-add]')) {
      addOpen = false;
    }
  }

  // ---- existing feature surface: palette, settings, shortcuts ------------------

  let shuffleIntent = $state<boolean | null>(null);
  $effect(() => {
    if (shuffleIntent !== null && snap.shuffled === shuffleIntent) {
      shuffleIntent = null;
    }
  });

  let repeatIntent = $state<RepeatMode | null>(null);
  $effect(() => {
    if (repeatIntent !== null && snap.repeat === repeatIntent) {
      repeatIntent = null;
    }
  });

  let paletteOpen = $state(false);
  let paletteSource = $state<"queue" | "ytm">("queue");
  // paletteIntent is the verb the palette was opened with: the queue and the
  // ordinary search queue tracks, while the "+" menu's YouTube import adds the
  // highlighted hit to the open library.
  let paletteIntent = $state<"queue" | "import">("queue");
  let previewOnOpen = $state(false);
  const isMac = /mac/i.test(navigator.platform || navigator.userAgent);
  const shortcutLabel = isMac ? "⌘P" : "Ctrl P";
  let settingsOpen = $state(false);
  let settingsPanel = $state<SettingsPanel | undefined>(undefined);
  let shortcutsOpen = $state(false);
  let playerLyricsOpen = $state(true);
  let playerQueueOpen = $state(false);
  let playerVideoFullscreen = $state(false);
  let playerVideoActive = $state(false);

  function hasBlockingModalOpen(): boolean {
    return (
      paletteOpen ||
      settingsOpen ||
      shortcutsOpen ||
      ipFlagErrorOpen ||
      $authDialog !== null ||
      $signOutDialog !== null ||
      $importSongModal !== null ||
      libraryDialog !== null ||
      renaming !== null ||
      creatingPlaylist !== null ||
      confirming !== null
    );
  }

  function openPalette(
    source: "queue" | "ytm",
    preview: boolean,
    intent: "queue" | "import" = "queue",
  ) {
    paletteSource = source;
    paletteIntent = intent;
    previewOnOpen = preview;
    paletteOpen = true;
  }

  function closePalette() {
    paletteOpen = false;
    paletteIntent = "queue";
    previewOnOpen = false;
    commands.previewStop();
  }

  function closePaletteOrSwitch(source: "queue" | "ytm") {
    if (paletteOpen && paletteSource === source) {
      closePalette();

      return;
    }
    openPalette(source, false);
  }

  // The card shows on the first press and every press after updates it in
  // place, reading the optimistic value, so the bar moves with the key rather
  // than reporting once after the hold ends. The store restarts the card's
  // clock on each update, so the hold keeps it up.
  function showVolumeToast() {
    const v = volume();
    showToast({
      key: "volume",
      kind: "bar",
      label: "Volume",
      value: v,
      text: `${percent(v)}%`,
      icon: SpeakerHigh,
    });
  }

  // A held volume key steps through this controller, so the first press
  // applies at once and each accelerated tick updates the toast in place. The
  // config provider reads the settings live, so the toggle, step, and ramp
  // chosen in the panel apply without recreating the controller.
  const volumeHold = new VolumeHoldController(
    (delta) => {
      volumeBy(delta);
      showVolumeToast();
    },
    undefined,
    () => ({
      acceleration: $appSettings.playback.volumeStepAcceleration ?? true,
      baseStep: normalizeVolumeStep($appSettings.playback.volumeStep),
      rampMs: normalizeVolumeAccelRampMs($appSettings.playback.volumeAccelRampMs),
    }),
  );

  function showMuteToast() {
    const m = get(muted);
    showToast({
      key: "mute",
      kind: "tile",
      label: m ? "Muted" : "Unmuted",
      icon: m ? SpeakerSlash : SpeakerHigh,
    });
  }

  function toggleRepeat() {
    const mode = nextRepeatTarget(repeatIntent, snap.repeat);
    repeatIntent = mode;
    commands.setRepeat(mode);
    showRepeatToast(mode);
  }

  // Seek step per arrow keypress, 5 seconds.
  const SEEK_STEP_MS = 5000;

  function action(a: ShortcutAction) {
    switch (a) {
      case "play-pause":
        if (hasQueue) {
          commands.togglePause();
        }

        return;
      case "volume-up":
        volumeBy(normalizeVolumeStep($appSettings.playback.volumeStep));
        showVolumeToast();

        return;
      case "volume-down":
        volumeBy(-normalizeVolumeStep($appSettings.playback.volumeStep));
        showVolumeToast();

        return;
      case "mute":
        toggleMute();
        showMuteToast();

        return;
      case "next":
        commands.next();

        return;
      case "prev":
        commands.prev();

        return;
      case "seek-forward":
      case "seek-back": {
        // The engine seek is absolute, so the target is the snapshot position
        // plus the step, clamped to the track when its length is known.
        if (!hasQueue) {
          return;
        }
        const step = a === "seek-forward" ? SEEK_STEP_MS : -SEEK_STEP_MS;
        const at = Math.max(0, snap.position + step);
        commands.seek(snap.duration > 0 ? Math.min(at, snap.duration) : at);

        return;
      }
      case "shuffle": {
        const on = nextShuffleTarget(shuffleIntent, snap.shuffled);
        shuffleIntent = on;
        commands.shuffle(on);
        showShuffleToast(on);

        return;
      }
      case "visualizer": {
        const on = !$appSettings.general.visualizerEnabled;
        commands.setAppSettings({
          ...$appSettings,
          general: { ...$appSettings.general, visualizerEnabled: on },
        });
        const next = { ...$spectrumConfig, enabled: on };
        spectrumConfig.set(next);
        commands.configureSpectrum(next);

        return;
      }
      case "repeat":
        toggleRepeat();

        return;
      case "queue":
        if (playerOpen) {
          playerQueueOpen = !playerQueueOpen;
        } else {
          toggleQueue();
        }

        return;
      case "lyrics":
        if (playerOpen) {
          playerLyricsOpen = !playerLyricsOpen;
        }

        return;
      case "translate":
        commands.setTranslateLyrics(!($sessionState.translateLyrics ?? false));

        return;
      case "album-player":
        if (playerOpen) {
          closePlayer();
        } else {
          openPlayer();
        }

        return;
      case "fullscreen":
        void Window.ToggleFullscreen();

        return;
      case "video-fullscreen":
        if (playerOpen && (playerVideoFullscreen || playerVideoActive)) {
          playerVideoFullscreen = !playerVideoFullscreen;
        }

        return;
    }
  }

  onMount(() => {
    const stopKeyboard = installKeyboard({
      // The album player sheet is not a modal to the keyboard: it is the
      // playback view, so the playback keys belong to it. Only the surfaces
      // that actually take the keyboard (the palette, settings) gate it.
      isModalOpen: hasBlockingModalOpen,
      isPaletteOpen: () => paletteOpen,
      isSettingsOpen: () => settingsOpen,
      focusSettingsSearch: () => {
        if (!hasActiveModal()) settingsPanel?.focusSearch();
      },
      ownsKey: (k) => shouldIgnoreTarget(document.activeElement, k),
      openSettings: () => (settingsOpen = !settingsOpen),
      openShortcuts: () => (shortcutsOpen = !shortcutsOpen),
      openEffects: () => void commands.openEffectWindow(),
      openPalette,
      closePaletteOrSwitch,
      action,
      volumeKeyDown: (dir) => volumeHold.keyDown(dir),
      volumeKeyUp: (dir) => volumeHold.keyUp(dir),
      stopVolumeHold: () => volumeHold.stop(),
    });

    return () => {
      stopKeyboard();
      volumeHold.stop();
    };
  });
  function anyOverlayOpen(): boolean {
    return (
      contextMenu.open ||
      $importSongModal !== null ||
      $signOutDialog !== null ||
      $authDialog !== null ||
      libraryDialog !== null ||
      renaming !== null ||
      creatingPlaylist !== null ||
      confirming !== null ||
      ipFlagErrorOpen ||
      shortcutsOpen ||
      settingsOpen ||
      paletteOpen ||
      hasActiveModal()
    );
  }
</script>

<svelte:window
  onpointerdown={outside}
  onkeydown={(e) => {
    if (e.defaultPrevented) return;
    if (e.key === "Delete" || e.key === "Backspace") {
      if (
        !e.ctrlKey &&
        !e.metaKey &&
        !e.altKey &&
        !anyOverlayOpen() &&
        !shouldIgnoreTarget(e.target, e.key) &&
        $activeSelection?.remove
      ) {
        e.preventDefault();
        void $activeSelection.remove();
      }
      return;
    }
    if (e.key !== "Escape") return;
    // A surface opened over the sheet owns Escape, so the sheet does not
    // minimize under it. A dialog with focus closes itself and stops the
    // event; this chain covers a press while focus sits outside the dialog.
    if (contextMenu.open) {
      closeContextMenu(true);
    } else if ($importSongModal !== null) {
      closeImportSongModal();
    } else if ($signOutDialog !== null) {
      closeSignOutDialog();
    } else if ($authDialog !== null) {
      closeAuthDialog();
    } else if (libraryDialog !== null) {
      closeLibraryDialog();
    } else if (renaming !== null) {
      renaming = null;
    } else if (creatingPlaylist !== null) {
      creatingPlaylist = null;
    } else if (confirming !== null) {
      confirming = null;
    } else if (ipFlagErrorOpen) {
      ipFlagErrorOpen = false;
    } else if (shortcutsOpen) {
      shortcutsOpen = false;
    } else if (settingsOpen) {
      settingsOpen = false;
    } else if (paletteOpen) {
      closePalette();
    } else if (hasActiveModal()) {
      return;
    } else if ($activeSelection) {
      $activeSelection.clear();
    } else if (playerOpen && playerVideoFullscreen) {
      playerVideoFullscreen = false;
    } else if (playerOpen) {
      closePlayer();
    } else if ($activePlaylist !== null) {
      closePlaylist();
    }
  }}
/>

<div
  class="flex h-full flex-col bg-bg-dark text-fg"
  style={playerCovered ? "content-visibility: hidden" : ""}
  inert={playerMounted}
>
  <div class="flex min-h-0 flex-1">
    <Sidebar
      bind:width={sidebarWidth}
      active={tab}
      libraries={$libraries.map((l) => ({
        id: l.id,
        kind: l.kind,
        name: l.name,
        description: l.description,
        status: l.status,
        guest: statusForLibrary($connectedLibraries, l.id)?.guest ?? false,
        capabilities: l.capabilities,
        coverId: l.coverId || l.logoCovers[0] || "",
        trackCount: l.trackCount,
      }))}
      activeLibrary={$libraryId}
      playlists={$libraryPlaylists}
      playlistsLoading={$libraryLoading}
      activePlaylistId={$activePlaylist?.id ?? ""}
      onswitch={(id) => {
        closeYtmArtist();
        closePlaylist();
        void selectLibrary(id);
      }}
      onopenplaylist={(list) => {
        closeYtmArtist();
        void openPlaylist(list);
      }}
      onnewlibrary={() => openCreateLibrary("local")}
      onnewplaylist={() => {
        if ($libraryId !== "") {
          creatingPlaylist = { refs: [], open: true };
        }
      }}
      onwidthcommit={commitSidebarWidth}
      onnav={(next) => {
        closeYtmArtist();
        closePlaylist();
        addOpen = false;
        tab = next;
        if (next === "search") {
          searchFocusToken += 1;
        }
      }}
      onsettings={() => {
        settingsInitialTab = "general";
        settingsOpen = true;
      }}
      oneffects={() => void commands.openEffectWindow()}
    />

    <main class="relative min-w-0 flex-1 overflow-hidden">
      {#if $activeYtmArtistOpen}
        <YtmArtistView
          artist={$activeYtmArtist}
          loading={$activeYtmArtistLoading}
          error={$activeYtmArtistError}
          currentPath={snap.path}
          backLabel={$ytmArtistStack.length > 0
            ? $ytmArtistStack[$ytmArtistStack.length - 1].name
            : $activePlaylist
              ? $activePlaylist.name
              : tab === "home"
                ? "Home"
                : tab === "search"
                  ? "Search"
                  : "Your Library"}
          onback={backFromYtmArtist}
          onretry={() => void retryYtmArtist()}
          canShowLocalTracks={$ytmArtistLocalFallback !== null}
          onshowLocalTracks={() => {
            const fallback = $ytmArtistLocalFallback;
            closeYtmArtist();
            if (fallback) {
              void openArtistView(fallback);
            }
          }}
          onshuffle={() => {
            if ($activeYtmArtist) {
              playlistPlayback = null;
              void shuffleYtmArtistTracks($activeYtmArtist.topSongs);
            }
          }}
          onplayTrack={(_track, index, tracks) => playPlaylistTracks(tracks, index)}
          onlike={handleLikeTrack}
          onopenAlbum={(album) => void openYtmAlbumView(album)}
          onplayAlbum={(album) => {
            playlistPlayback = null;
            void playYtmAlbum(album);
          }}
          onplayVideo={(video) => {
            playlistPlayback = null;
            if (video.track) {
              void playTrack(video.track);
            } else if (video.id) {
              void commands.chooseYTM(video.id);
            }
          }}
          onopenArtist={(artist) => void openYtmArtistById(artist.id)}
        />
      {:else if $activePlaylist}
        <PlaylistView
          playlist={$activePlaylist}
          tracks={$activePlaylistTracks}
          loading={$activePlaylistLoading}
          error={$activePlaylistError}
          currentPath={snap.path}
          isActiveQueue={playlistQueueActive}
          isPlaying={playlistQueuePlaying}
          backLabel={$ytmArtistReturn
            ? $ytmArtistReturn.name
            : tab === "home"
              ? "Home"
              : tab === "search"
                ? "Search"
                : "Your Library"}
          onback={() => {
            closePlaylist();
            restoreYtmArtistFromAlbum();
          }}
          onretry={() => {
            if ($activePlaylist?.libraryId === "ytm" && $activePlaylist.album) {
              void openYtmAlbumView($activePlaylist.album);
            } else if ($activePlaylist?.libraryId === "ytm" && $activePlaylist.remoteId) {
              void openYtmPlaylistView({
                id: $activePlaylist.remoteId,
                name: $activePlaylist.name,
                creator: $activePlaylist.creator,
                trackCount: $activePlaylist.trackCount,
                coverId: $activePlaylist.coverId,
                imageUrl: $activePlaylist.imageUrl,
              });
            } else if ($activePlaylist) {
              void openPlaylist($activePlaylist);
            }
          }}
          onplayAll={(tracks) => playPlaylistTracks(tracks, 0)}
          onaddNext={(tracks) => void queueNext(tracks.map((t) => t.ref))}
          onaddQueue={(tracks) => void queueAndPlayLast(tracks.map((t) => t.ref))}
          ontogglePause={() => commands.togglePause()}
          onplayTrack={(_track, index, ordered) => playPlaylistTracks(ordered, index)}
          onlike={handleLikeTrack}
          onrename={(list) => (renaming = list)}
          onopenTrackArtist={openYtmArtistCredit}
        />
      {:else if tab === "home"}
        {#if !playerCovered}
          <HomePage
          hasLibraries={!(import.meta.env.DEV && devEmptyHome) && $libraries.length > 0}
          shelves={$homePage.shelves}
          {greeting}
          loading={$homeLoading}
          failed={$homePage.directFailed ?? false}
          libraryId={$libraryId}
          onretry={() => void loadHome({ showLoading: true })}
          onrefresh={() => {
            devEmptyHome = false;
            void refreshHome();
          }}
          onplay={playLibraryTrack}
          onopenAlbum={(a) => {
            if ($libraries.find((l) => l.id === a.libraryId)?.kind === "ytm" && a.id.startsWith("MPRE")) {
              void openYtmAlbumView(a);
            } else {
              void openAlbum(a);
            }
          }}
          onopenArtist={openLibraryArtist}
          onopenYtmArtist={(a, artist) => {
            if (artist?.id) {
              void openYtmArtistById(artist.id);
              return;
            }
            void openYtmArtistForAlbum(a, artist?.name ?? "");
          }}
          onplayVideo={(video) => {
            playlistPlayback = null;
            if (video.track) {
              void playTrack(video.track);
            } else if (video.id) {
              void commands.chooseYTM(video.id);
            }
          }}
          onopenSpeedPlaylist={(p) => {
            const lib = $libraries.find((l) => l.id === p.libraryId);
            if (p.id.startsWith("playlist:") || p.id === "__cached__" || (lib && lib.kind !== "ytm")) {
              void openPlaylist(p);
              return;
            }
            void openYtmAlbumView({
              id: p.remoteId || p.id,
              libraryId: "ytm",
              name: p.name,
              artist: p.creator ?? "",
              coverId: p.coverId ?? "",
              songCount: 0,
              durationMs: 0,
              year: 0,
            });
          }}
          onopenTrackArtist={openYtmArtistCredit}
          onplayAlbum={(a) => {
            playlistPlayback = null;
            void playAlbum(a);
          }}
          onadd={() => void addLibrary()}
          oncreateLibrary={openCreateLibrary}
        />
        {/if}
      {:else if tab === "search"}
        <SearchPage
          library={activeLibraryInfo}
          currentPath={snap.path}
          focusToken={searchFocusToken}
          onplay={playLibraryTrack}
          onopenAlbum={openAlbum}
          onopenArtist={openLibraryArtist}
          onopenPlaylist={(list) => void openPlaylist(list)}
          onopenYtmArtist={(artistId, trackRef, artistName) => {
            if (artistId) {
              void openYtmArtistById(artistId);
            } else if (trackRef) {
              openYtmArtistFromTrack(trackRef, artistName ?? "");
            }
          }}
          onopenYtmAlbum={(album) => void openYtmAlbumView(album)}
          onopenYtmPlaylist={(pl) => void openYtmPlaylistView(pl)}
          onplayYtmPlaylist={(id) => {
            playlistPlayback = null;
            void playYtmAlbum({
              id,
              libraryId: "ytm",
              name: "",
              artist: "",
              coverId: "",
              songCount: 0,
              durationMs: 0,
              year: 0,
            });
          }}
          oncreateLibrary={() => openCreateLibrary("local")}
        />
      {:else}
        <LibraryPage
          library={activeLibraryInfo}
          shelves={$libraryPage.shelves}
          {filter}
          loading={$libraryLoading}
          activePlaylist={$activePlaylist}
          playlistTracks={$activePlaylistTracks}
          playlistLoading={$activePlaylistLoading}
          playlistError={$activePlaylistError}
          currentPath={snap.path}
          playlistActive={playlistQueueActive}
          playlistPlaying={playlistQueuePlaying}
          authStatus={activeLibraryAuth}
          onresignin={() => {
            if (activeLibraryInfo) {
              void openReauthDialog(
                activeLibraryInfo.id,
                activeLibraryInfo.name,
                activeLibraryInfo.kind,
              );
            }
          }}
          onfilter={setFilter}
          onadd={() => (addOpen = !addOpen)}
          onrefresh={() => rescanLibrary(activeLibraryInfo?.id)}
          oncreateLibrary={() => openCreateLibrary("local")}
          onimportFolder={() => void addLibrary()}
          onimportYTM={() => openPalette("ytm", false, "import")}
          onopenAlbum={openAlbum}
          onopenArtist={openLibraryArtist}
          onopenTrackArtist={openYtmArtistCredit}
          onplayAlbum={(a) => {
            playlistPlayback = null;
            void playAlbum(a);
          }}
          onplay={playLibraryTrack}
          onopenPlaylist={(list) => void openPlaylist(list)}
          onplayPlaylistCard={(list) => {
            playlistPlayback = null;
            void playPlaylist(list);
          }}
          onclosePlaylist={closePlaylist}
          onretryPlaylist={() => {
            if ($activePlaylist) {
              void openPlaylist($activePlaylist);
            }
          }}
          onplayPlaylist={(tracks) => playPlaylistTracks(tracks, 0)}
          onaddNextTracks={(tracks) => void queueNext(tracks.map((t) => t.ref))}
          onaddQueueTracks={(tracks) => void queueAndPlayLast(tracks.map((t) => t.ref))}
          ontogglePlaylistPause={() => commands.togglePause()}
          onplayPlaylistTrack={(_track, index, ordered) => playPlaylistTracks(ordered, index)}
          onlikeTrack={handleLikeTrack}
          onrenamePlaylist={(list) => (renaming = list)}
          onloadHistory={loadHistoryPage}
          ondeleteHistory={deleteHistoryEntries}
          onsyncHistory={syncHistoryImport}
          onloadMoreTracks={(minLoaded) => loadMoreLibraryTracks(minLoaded)}
          onloadMoreArtists={() => loadMoreLibraryArtists()}
          onloadMoreAlbums={() => loadMoreLibraryAlbums()}
        />
      {/if}

      <QueueWindow
        open={queueOpen}
        rows={queue}
        playing={snap.state === "playing"}
        {liked}
        showCoverBars={$appSettings.playback.queueCoverBars ?? true}
        onplay={(i) => commands.playIndex(i)}
        onmove={(from, to) => commands.moveQueue(from, to)}
        onmoveGroup={(indices, to) => commands.moveQueueIndices(indices, to)}
        onremoveGroup={(indices) => commands.removeQueueIndices(indices)}
        onopenArtist={openYtmArtistFromTrack}
      />
    </main>
  </div>

  <Dock
    {snap}
    mode="docked"
    {queueOpen}
    {liked}
    playStyle={$appSettings.playback.playPauseStyle === "simple" ? "simple" : "default"}
    dockStyle={$appSettings.playback.dockStyle === "slim" ? "slim" : "large"}
    progressAnimation={$appSettings.playback.dockProgressAnimation === "smooth" ? "smooth" : "step"}
    onexpand={openPlayer}
    onqueue={toggleQueue}
    onlyrics={openPlayer}
    onlike={toggleLike}
    onopenArtist={openYtmArtistFromTrack}
  />

  {#if addOpen}
    <AddMenu
      onimport={() => {
        void addLibrary();
        addOpen = false;
      }}
      onytm={() => {
        openPalette("ytm", false, "import");
        addOpen = false;
      }}
      onclose={() => (addOpen = false)}
    />
  {/if}
</div>

{#if playerMounted}
  <AlbumPlayer
    {snap}
    {lyrics}
    {lyricsLoading}
    {translateLoading}
    stops={accents}
    open={playerOpen}
    {liked}
    bind:lyricsVisible={playerLyricsOpen}
    bind:queueVisible={playerQueueOpen}
    bind:videoFullscreen={playerVideoFullscreen}
    bind:videoAvailable={playerVideoActive}
    onlyricschange={(doc) => {
      // A manual Switch lyrics pick wins over any in-flight initial load or
      // translation for the same track, so fence both before committing.
      clearTimeout(lyricsProbeTimer);
      lyricsSeq++;
      translateSeq++;
      translateLoading = false;
      setLyrics(snap.path, doc);
      lyricsSettledPath = snap.path;
      translatedKey = "";
    }}
    onclose={closePlayer}
    onentered={finishEnterPlayer}
    onexited={finishClosePlayer}
    onseek={(ms) => commands.seek(ms)}
    onlike={toggleLike}
    onopenArtist={openYtmArtistFromTrack}
    oncreatePlaylist={$libraryId !== "" ? (refs) => { creatingPlaylist = { refs, allowAppend: true }; } : undefined}
    oneffects={() => void commands.openEffectWindow()}
    onsettings={() => {
      settingsInitialTab = "general";
      settingsOpen = true;
    }}
  />
{/if}

<CommandPalette
  open={paletteOpen}
  source={paletteSource}
  intent={paletteIntent}
  {queue}
  preview={snap.preview}
  startPreview={previewOnOpen}
  onclose={closePalette}
/>

<SettingsPanel
  bind:this={settingsPanel}
  open={settingsOpen}
  initialTab={settingsInitialTab}
  livePreview={playerOpen}
  {devEmptyHome}
  ontoggleDevEmptyHome={() => {
    if (!import.meta.env.DEV) return;
    devEmptyHome = !devEmptyHome;
    if (devEmptyHome) {
      closeYtmArtist();
      closePlaylist();
      tab = "home";
      settingsOpen = false;
    }
  }}
  onaddlibrary={(kind) => {
    settingsOpen = false;
    openCreateLibrary(kind ?? "ytm");
  }}
  onclose={() => {
    settingsOpen = false;
    settingsInitialTab = "general";
  }}
/>
{#if $authDialog}
  <YtmAuthDialog />
{/if}
{#if $signOutDialog}
  <SignOutDialog />
{/if}
{#if $importSongModal}
  <ImportSongDialog />
{/if}
<SelectionBar expanded={playerOpen} append={queueLast} />
<Toaster />

<!-- One menu for the whole app. It sits outside the sheet's inert wrapper so a
     row inside the sheet still gets a working menu. -->
{#if contextMenu.open && contextMenu.target}
  {@const clearSelection = contextMenu.target.onAction ??
    (contextMenu.anchor?.closest("[data-picked]") ? $activeSelection?.clear : undefined)}
  <ContextMenu
    target={contextMenu.target}
    items={menuItemsFor(contextMenu.target, menuDeps)}
    onaction={afterMenuAction(clearSelection)}
  />
{/if}

{#if libraryDialog}
  <LibraryDialog
    mode={libraryDialog.mode}
    initialKind={libraryDialog.mode === "create"
      ? libraryDialog.initialKind
      : (libraryDialog.library.kind as "local" | "ytm" | "navidrome")}
    initialName={libraryDialog.mode === "edit" ? libraryDialog.library.name : ""}
    initialDescription={libraryDialog.mode === "edit" ? libraryDialog.library.description : ""}
    initialServerUrl={libraryDialog.mode === "edit" ? libraryDialog.serverUrl : ""}
    initialUsername={libraryDialog.mode === "edit" ? libraryDialog.username : ""}
    busy={libraryDialogBusy}
    error={libraryDialogError}
    ontest={testNavidromeConnection}
    onsubmitnavidrome={(payload) => void submitNavidromeDialog(payload)}
    onsubmit={(name, description) => void submitLibraryDialog(name, description)}
    oncreated={() => {
      libraryDialog = null;
      filter = "all";
      tab = "library";
    }}
    oncancel={closeLibraryDialog}
  />
{/if}

{#if renaming}
  <RenameDialog
    title="Rename playlist"
    label="Playlist name"
    value={renaming.name}
    onsubmit={(name) => {
      const list = renaming;
      renaming = null;
      if (list) {
        void renamePlaylist(list.id, name);
      }
    }}
    oncancel={() => (renaming = null)}
  />
{/if}

{#if creatingPlaylist?.allowAppend}
  <QueuePlaylistDialog
    playlists={editablePlaylists}
    trackCount={creatingPlaylist.refs.length}
    privacyOptions={activeLibraryInfo?.kind === "ytm" && !activeLibraryAuth?.guest
      ? [
          { value: "private", label: "Private" },
          { value: "unlisted", label: "Unlisted" },
          { value: "public", label: "Public" },
        ]
      : []}
    onappend={(playlistId) => {
      const req = creatingPlaylist;
      creatingPlaylist = null;
      if (req) {
        void addToPlaylist(playlistId, req.refs);
      }
    }}
    oncreate={(name, privacy) => {
      const req = creatingPlaylist;
      creatingPlaylist = null;
      if (req) {
        void createPlaylistAndAdd(name, req.refs, privacy);
      }
    }}
    oncancel={() => (creatingPlaylist = null)}
  />
{:else if creatingPlaylist}
  <RenameDialog
    title="New playlist"
    label="Playlist name"
    value=""
    confirmLabel="Create"
    privacyOptions={activeLibraryInfo?.kind === "ytm" && !activeLibraryAuth?.guest
      ? [
          { value: "private", label: "Private" },
          { value: "unlisted", label: "Unlisted" },
          { value: "public", label: "Public" },
        ]
      : []}
    onsubmit={(name, privacy) => {
      const req = creatingPlaylist;
      const targetLib = $libraryId;
      creatingPlaylist = null;
      if (req) {
        void createPlaylistAndAdd(name, req.refs, privacy).then((created) => {
          if (created) req.afterCreate?.();
          if (req.open && created && created.id !== "" && $libraryId === targetLib) {
            closeYtmArtist();
            void openPlaylist(created);
          }
        });
      }
    }}
    oncancel={() => (creatingPlaylist = null)}
  />
{/if}

{#if confirming}
  <ConfirmDialog
    title={confirming.title}
    body={confirming.body}
    confirmLabel={confirming.confirmLabel}
    onconfirm={() => {
      const pick = confirming;
      confirming = null;
      pick?.run();
    }}
    oncancel={() => (confirming = null)}
  />
{/if}

{#if shortcutsOpen}
  <ShortcutsModal {isMac} onclose={() => (shortcutsOpen = false)} />
{/if}

{#if ipFlagErrorOpen}
  <ErrorModal onclose={() => (ipFlagErrorOpen = false)} />
{/if}

{#if $connectionFailed}
  <Modal
    title="Connection problem"
    body="Can't connect to the YTM library. Your internet may be the problem."
    onclose={() => connectionFailed.set(false)}
  />
{/if}
