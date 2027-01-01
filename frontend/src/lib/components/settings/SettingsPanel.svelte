<script lang="ts">
  import { tick } from "svelte";
  import { appSettings, commands, discordStatus, overlaySupported, player, spectrumConfig, spectrumSchema } from "../../store";
  import { Browser, Events } from "@wailsio/runtime";
  import {
    authBusy,
    connectedLibraries,
    loadConnectedLibraries,
    openReauthDialog,
    openSignOutDialog,
    refreshLibraryAuth,
    type LibraryAuthStatus,
  } from "../../auth";
  import { removeLibrary } from "../../library";
  import { showToast } from "../../toast";
  import { showOverlayToast } from "../../overlay";
  import {
    formatUpdateDownloaded,
    formatUpdateSpeed,
    linuxManualPackages,
    updateProgress,
  } from "../../update";
  import ArrowDown from "phosphor-svelte/lib/ArrowDown";
  import ArrowUp from "phosphor-svelte/lib/ArrowUp";
  import CardsIcon from "phosphor-svelte/lib/CardsIcon";
  import Check from "phosphor-svelte/lib/Check";
  import Database from "phosphor-svelte/lib/Database";
  import DotsSixVerticalIcon from "phosphor-svelte/lib/DotsSixVerticalIcon";
  import Flask from "phosphor-svelte/lib/Flask";
  import HardDrives from "phosphor-svelte/lib/HardDrives";
  import Info from "phosphor-svelte/lib/Info";
  import MagnifyingGlass from "phosphor-svelte/lib/MagnifyingGlass";
  import Monitor from "phosphor-svelte/lib/Monitor";
  import MusicNotes from "phosphor-svelte/lib/MusicNotes";
  import Palette from "phosphor-svelte/lib/Palette";
  import Play from "phosphor-svelte/lib/Play";
  import Plug from "phosphor-svelte/lib/Plug";
  import Quotes from "phosphor-svelte/lib/Quotes";
  import Rows from "phosphor-svelte/lib/Rows";
  import Sliders from "phosphor-svelte/lib/Sliders";
  import SpeakerHigh from "phosphor-svelte/lib/SpeakerHigh";
  import WarningCircle from "phosphor-svelte/lib/WarningCircle";
  import WaveSine from "phosphor-svelte/lib/WaveSine";
  import Waveform from "phosphor-svelte/lib/Waveform";
  import X from "phosphor-svelte/lib/X";
  import { PlayerService } from "../../../../bindings/github.com/dlcuy22/molow/backend";
  import type {
    CrossfadeSettings,
    LyricsSettings,
    SpectrumConfig,
    UpdateStatus,
    VersionInfo,
  } from "../../../../bindings/github.com/dlcuy22/molow/backend/models";
  import type { Param } from "../../../../bindings/github.com/dlcuy22/molow/internal/spectrum/models";
  import { fftLabel } from "../../spectrum-fft";
  import { displayTitle, formatAudioQualityPill } from "../../format";
  import {
    activePlaylistTracks,
    cachedAccents,
    clearLyricsProbeCache,
    homePage,
    libraryPage,
    loadAccents,
    resolveLyricsProviderOrder,
    resolveLyricsProviderPreset,
    setLyricsProviderOrder,
  } from "../../library";
  import { lyricProviderInfo } from "../../lyric-clock";
  import { visualizerBars } from "../../visualizer";
  import DiscordCard from "../DiscordCard.svelte";
  import { dialogOut, scrimOut } from "../../motion";
  import { acquireGrabCursor } from "../../ui/grab-cursor";
  import ScrollBar from "../../ui/ScrollBar.svelte";
  import { SmoothScroll } from "../../ui/smooth-scroll";
  import {
    beginSlotDrag,
    moveItem,
    reorderFlip,
    stepSlotDrag,
    type VerticalDragSession,
  } from "../../ui/vertical-reorder";
  import Switch from "./Switch.svelte";
  import Slider from "./Slider.svelte";
  import Picker from "./Picker.svelte";
  import SettingGroup from "./SettingGroup.svelte";
  import SettingRow from "./SettingRow.svelte";
  import Button from "./Button.svelte";
  import VisualOptionCards from "./VisualOptionCards.svelte";
  import OverlayPreviewCard from "./OverlayPreviewCard.svelte";
  import {
    backgroundPreview,
    dockStylePreview,
    noLyricsPreview,
    playPausePreview,
    transitionPreview,
    visualizerPreview,
  } from "./SettingPreviews.svelte";
  import {
    normalizeSettingsTab,
    searchSettings,
    SETTINGS_NAV_ITEMS,
    TAB_LABELS,
    type SettingsSearchEntry,
    type SettingsTab,
  } from "./settings-search";

  // SettingsPanel: two-column modal with category sidebar, live search, and
  // grouped visual cards. Layout and visual transition pattern inspired by
  // Mochy-Desktop (https://github.com/ryukeicii/Mochy-Desktop), adapted to
  // MoLow's DESIGN.md palette and live scrub-to-preview behavior.
  let {
    open,
    livePreview = false,
    initialTab = "general",
    devEmptyHome = false,
    onclose,
    onaddlibrary,
    ontoggleDevEmptyHome,
  }: {
    open: boolean;
    livePreview?: boolean;
    initialTab?: SettingsTab | "integration";
    devEmptyHome?: boolean;
    onclose: () => void;
    onaddlibrary?: (kind?: "local" | "ytm") => void;
    ontoggleDevEmptyHome?: () => void;
  } = $props();

  const TAB_ICONS = {
    general: Sliders,
    appearance: Palette,
    playback: Play,
    lyrics: Quotes,
    integrations: Plug,
    stream: Database,
    experimental: Flask,
    about: Info,
  } as const;

  let tab = $state<SettingsTab>("general");
  let searchQuery = $state("");
  let scrollEl = $state<HTMLDivElement | null>(null);
  let smoothInnerEl = $state<HTMLDivElement | null>(null);
  const smoothScroll = new SmoothScroll();
  let sidebarScrollEl = $state<HTMLDivElement | null>(null);

  $effect(() => {
    const el = scrollEl;
    if (!el) return;
    smoothScroll.attach(el, smoothInnerEl);
    return () => smoothScroll.destroy();
  });
  let panelEl = $state<HTMLDivElement | null>(null);
  let searchInputEl = $state<HTMLInputElement | null>(null);

  export function focusSearch() {
    searchInputEl?.focus();
    searchInputEl?.select();
  }

  const searchHits = $derived(searchSettings(searchQuery));
  const crossfade = $derived($appSettings.playback.crossfade);
  const visualizerOn = $derived($appSettings.general.visualizerEnabled);
  const visualizerStyle = $derived($appSettings.general.visualizerStyle ?? "minimal");
  const visualizerStyleValue = $derived(visualizerOn ? visualizerStyle : "off");
  const dynamicScale = $derived(($spectrumConfig.scale ?? "dynamic") !== "fixed");
  const logFile = $derived($appSettings.general.logFile);
  const overlayEnabled = $derived($appSettings.general.overlayEnabled ?? false);
  const overlayOpacity = $derived($appSettings.general.overlayOpacity ?? 20);

  const discordStatusLine = $derived(
    !$discordStatus.enabled
      ? "Off"
      : $discordStatus.connected
        ? "Connected to Discord"
        : "Waiting for Discord",
  );

  function toggleDiscord() {
    commands.setDiscordEnabled(!$discordStatus.enabled);
  }

  $effect(() => {
    if (open && tab === "integrations") {
      void loadConnectedLibraries();
    }
    if (open && tab === "about") {
      void refreshAbout();
    }
  });

  function connectedStatusLine(lib: LibraryAuthStatus): string {
    if (lib.expired) {
      return "Session expired. Re-sign in to restore sync and playback.";
    }
    if (lib.guest) {
      return "Guest mode (likes and playlists saved locally)";
    }
    if (!lib.signedIn) {
      return "Signed out.";
    }
    if (lib.accountSubtext) {
      return `${lib.accountName || "Signed in"} (${lib.accountSubtext})`;
    }
    return lib.accountName || "Signed in";
  }

  async function removeConnectedLibrary(libraryID: string) {
    await removeLibrary(libraryID);
    await loadConnectedLibraries();
  }

  function spectrumValue(p: Param): number {
    const cfg = $spectrumConfig;
    if (p.key === "bars") return cfg.bars;
    if (p.key === "fft") return cfg.fft;
    if (p.key === "minHz") return cfg.minHz;
    if (p.key === "maxHz") return cfg.maxHz;
    if (p.key === "rate") return cfg.rate;

    return p.default;
  }

  function setSpectrum(patch: Partial<SpectrumConfig>) {
    const next = { ...$spectrumConfig, ...patch };
    spectrumConfig.set(next);
    commands.configureSpectrum(next);
  }

  function onSpectrumParam(p: Param, value: number) {
    const patch: Partial<SpectrumConfig> = {};
    if (p.key === "bars") patch.bars = value;
    if (p.key === "fft") patch.fft = value;
    if (p.key === "minHz") patch.minHz = value;
    if (p.key === "maxHz") patch.maxHz = value;
    if (p.key === "rate") patch.rate = value;
    setSpectrum(patch);
  }

  function setVisualizerDelay(ms: number) {
    commands.setAppSettings({
      ...$appSettings,
      general: { ...$appSettings.general, visualizerDelayMs: ms },
    });
  }

  function setLogFileEnabled(enabled: boolean) {
    commands.setAppSettings({
      ...$appSettings,
      general: { ...$appSettings.general, logFileEnabled: enabled },
    });
  }

  function setLogFile(path: string) {
    commands.setAppSettings({
      ...$appSettings,
      general: { ...$appSettings.general, logFile: path },
    });
  }

  async function browseLogFileFolder() {
    try {
      const path = await PlayerService.PickLogFileFolder();
      if (path) {
        setLogFile(path);
      }
    } catch {
      // Cancelled: no setting to write.
    }
  }

  async function openLogFileFolder() {
    try {
      await PlayerService.OpenLogFileFolder();
    } catch {
      showToast({
        key: "log-folder",
        kind: "message",
        stack: true,
        label: "Could not open the log file folder",
        icon: WarningCircle,
      });
    }
  }

  function setLogLevel(level: string) {
    commands.setAppSettings({
      ...$appSettings,
      general: { ...$appSettings.general, logLevel: level },
    });
  }

  function setCloseAction(action: string) {
    commands.setAppSettings({
      ...$appSettings,
      general: { ...$appSettings.general, closeAction: action },
    });
  }

  function setOverlayEnabled(enabled: boolean) {
    commands.setAppSettings({
      ...$appSettings,
      general: { ...$appSettings.general, overlayEnabled: enabled },
    });
    showOverlayToast(enabled);
  }

  function setOverlayOpacity(percent: number) {
    const opacity = Math.max(0, Math.min(100, Math.round(percent)));
    commands.setAppSettings({
      ...$appSettings,
      general: { ...$appSettings.general, overlayOpacity: opacity },
    });
  }

  function setYtmTrackAction(action: string) {
    commands.setAppSettings({
      ...$appSettings,
      general: { ...$appSettings.general, ytmTrackAction: action },
    });
  }

  async function clearLogFile() {
    try {
      const { files, bytes } = await PlayerService.ClearLogFile();
      showToast({
        key: "log-file",
        kind: "message",
        stack: true,
        label:
          files === 0
            ? "Log file is already empty"
            : `Log cleared, ${cacheSize(bytes)} freed`,
        icon: Check,
      });
    } catch {
      showToast({
        key: "log-file",
        kind: "message",
        stack: true,
        label: "Could not clear the log file",
        icon: WarningCircle,
      });
    }
  }

  let wasOpen = false;
  $effect(() => {
    if (open && !wasOpen) {
      tab = normalizeSettingsTab(initialTab);
      searchQuery = "";
      clearSearchHighlight();
      panelEl?.focus();
    } else if (!open && wasOpen) {
      clearSearchHighlight();
      stopProviderDrag(false);
    }
    wasOpen = open;
  });

  function setCrossfade(patch: Partial<CrossfadeSettings>) {
    commands.setAppSettings({
      ...$appSettings,
      playback: {
        ...$appSettings.playback,
        crossfade: { ...$appSettings.playback.crossfade, ...patch },
      },
    });
  }

  function setPlayPauseStyle(style: string) {
    commands.setAppSettings({
      ...$appSettings,
      playback: { ...$appSettings.playback, playPauseStyle: style },
    });
  }

  function setDockStyle(style: string) {
    commands.setAppSettings({
      ...$appSettings,
      playback: { ...$appSettings.playback, dockStyle: style === "slim" ? "slim" : "large" },
    });
  }

  function setDockProgressAnimation(mode: string) {
    commands.setAppSettings({
      ...$appSettings,
      playback: {
        ...$appSettings.playback,
        dockProgressAnimation: mode === "smooth" ? "smooth" : "step",
      },
    });
  }

  function setVolumeStepAcceleration(enabled: boolean) {
    commands.setAppSettings({
      ...$appSettings,
      playback: { ...$appSettings.playback, volumeStepAcceleration: enabled },
    });
  }

  function setVolumeStep(step: number) {
    commands.setAppSettings({
      ...$appSettings,
      playback: { ...$appSettings.playback, volumeStep: step },
    });
  }

  function setVolumeAccelRampMs(ms: number) {
    commands.setAppSettings({
      ...$appSettings,
      playback: { ...$appSettings.playback, volumeAccelRampMs: ms },
    });
  }

  function setNoLyricsBehaviour(behaviour: string) {
    commands.setAppSettings({
      ...$appSettings,
      playback: { ...$appSettings.playback, noLyricsBehaviour: behaviour },
    });
  }

  function setPlayerToolsVisibility(visibility: string) {
    commands.setAppSettings({
      ...$appSettings,
      playback: {
        ...$appSettings.playback,
        playerToolsVisibility: visibility === "hover" ? "hover" : "stay",
      },
    });
  }

  function setShowAudioQualityPill(enabled: boolean) {
    commands.setAppSettings({
      ...$appSettings,
      playback: { ...$appSettings.playback, showAudioQualityPill: enabled },
    });
  }

  function setQueueCoverBars(enabled: boolean) {
    commands.setAppSettings({
      ...$appSettings,
      playback: { ...$appSettings.playback, queueCoverBars: enabled },
    });
  }

  function setQueueCoverBarsAccuracy(accuracy: string) {
    commands.setAppSettings({
      ...$appSettings,
      playback: {
        ...$appSettings.playback,
        queueCoverBarsAccuracy: accuracy === "accurate" ? "accurate" : "partial",
      },
    });
  }

  function setPauseListenHistory(paused: boolean) {
    commands.setAppSettings({
      ...$appSettings,
      playback: { ...$appSettings.playback, pauseListenHistory: paused },
    });
  }

  function setDisableEffectsLevelMeter(disabled: boolean) {
    commands.setAppSettings({
      ...$appSettings,
      playback: { ...$appSettings.playback, disableEffectsLevelMeter: disabled },
    });
  }

  function setVideoQuality(quality: string) {
    commands.setAppSettings({
      ...$appSettings,
      playback: { ...$appSettings.playback, videoQuality: quality },
    });
  }

  function setImmersiveTheaterMv(enabled: boolean) {
    commands.setAppSettings({
      ...$appSettings,
      playback: { ...$appSettings.playback, immersiveTheaterMv: enabled },
    });
  }

  function setImmersiveBackdropBlurStyle(style: string) {
    commands.setAppSettings({
      ...$appSettings,
      playback: {
        ...$appSettings.playback,
        immersiveBackdropBlurStyle: style === "glass" ? "glass" : "normal",
      },
    });
  }

  function setImmersiveBackdropResolution(resolution: string) {
    const allowed = ["16", "32", "64", "128", "256", "source"];
    commands.setAppSettings({
      ...$appSettings,
      playback: {
        ...$appSettings.playback,
        immersiveBackdropResolution: allowed.includes(resolution) ? resolution : "64",
      },
    });
  }

  function setImmersiveBackdropFrameRate(frameRate: string) {
    const allowed = ["4", "8", "16", "30", "source"];
    commands.setAppSettings({
      ...$appSettings,
      playback: {
        ...$appSettings.playback,
        immersiveBackdropFrameRate: allowed.includes(frameRate) ? frameRate : "30",
      },
    });
  }

  function setSearchMusicVideo(enabled: boolean) {
    commands.setAppSettings({
      ...$appSettings,
      playback: { ...$appSettings.playback, searchMusicVideo: enabled },
    });
  }

  function setLyrics(patch: Partial<LyricsSettings>) {
    commands.setAppSettings({
      ...$appSettings,
      playback: {
        ...$appSettings.playback,
        lyrics: { ...$appSettings.playback.lyrics, ...patch },
      },
    });
  }

  function toggleProvider(name: string, on: boolean) {
    const nextProviders = { ...$appSettings.playback.lyrics.providers, [name]: on };
    if (name === "petitlyrics") {
      if (providerPreset === "custom") {
        setLyrics({ providers: nextProviders });
        return;
      }
      setLyrics({
        providerPreset: on ? (providerPreset === "quality" ? "balanced" : providerPreset) : "quality",
        providers: nextProviders,
      });
      return;
    }
    setLyrics({ providers: nextProviders });
  }

  function selectProviderPreset(preset: string) {
    if (preset === "custom") {
      return;
    }
    setLyrics({
      providerPreset: preset,
      providerOrder: [],
      providers: {
        ...$appSettings.playback.lyrics.providers,
        petitlyrics: preset !== "quality",
      },
    });
  }

  async function browseLyricsFolder() {
    try {
      const path = await PlayerService.PickLyricsFolder();
      if (path) {
        setLyrics({ folder: path });
      }
    } catch {
      // Cancelled: no setting to write.
    }
  }

  async function openLyricsCacheFolder() {
    try {
      await PlayerService.OpenLyricsFolder();
    } catch {
      showToast({
        key: "lyrics-folder",
        kind: "message",
        stack: true,
        label: "Could not open the lyrics cache folder",
        icon: WarningCircle,
      });
    }
  }

  async function clearLyricsCache() {
    try {
      const { files, bytes } = await PlayerService.ClearLyricsCache();
      clearLyricsProbeCache();
      showToast({
        key: "lyrics-cache",
        kind: "message",
        stack: true,
        label:
          files === 0
            ? "Lyrics cache is already empty"
            : `Cache cleared, ${cacheSize(bytes)} freed`,
        icon: Check,
      });
    } catch {
      showToast({
        key: "lyrics-cache",
        kind: "message",
        stack: true,
        label: "Could not clear the lyrics cache",
        icon: WarningCircle,
      });
    }
  }

  function cacheSize(bytes: number): string {
    if (bytes < 1024) {
      return `${bytes} B`;
    }
    if (bytes < 1024 * 1024) {
      return `${Math.round(bytes / 1024)} KB`;
    }

    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  }

  const trackCacheMaxMb = $derived($appSettings.stream?.trackCacheMaxMb ?? 1024);
  let cacheUsage = $state("");
  function refreshCacheUsage() {
    void PlayerService.TrackCacheUsage().then((usage) => {
      const mb = (bytes = 0) => (bytes / 1048576).toFixed(1);
      cacheUsage = `${mb(usage?.automatic)} MB cached`;
    }).catch(() => { cacheUsage = ""; });
  }
  $effect(() => {
    if (tab !== "stream") return;
    refreshCacheUsage();
    return Events.On("molo:cache", () => {
      refreshCacheUsage();
    });
  });
  const trackCacheOptions = $derived.by(() => {
    const base = [
      { value: "0", label: "Off" },
      { value: "256", label: "256 MB" },
      { value: "512", label: "512 MB" },
      { value: "1024", label: "1 GB" },
      { value: "2048", label: "2 GB" },
      { value: "4096", label: "4 GB" },
      { value: "-1", label: "Unlimited" },
    ];
    const current = String(trackCacheMaxMb);
    if (base.some((o) => o.value === current)) {
      return base;
    }

    return [...base, { value: current, label: `${trackCacheMaxMb} MB` }];
  });

  function setTrackCacheMaxMb(mb: number) {
    commands.setAppSettings({
      ...$appSettings,
      stream: { ...$appSettings.stream, trackCacheMaxMb: mb },
    });
  }

  const downloadSizeUnit = $derived($appSettings.stream?.downloadSizeUnit ?? "mb");
  function setDownloadSizeUnit(unit: string) {
    commands.setAppSettings({
      ...$appSettings,
      stream: { ...$appSettings.stream, downloadSizeUnit: unit },
    });
  }

  const searchYTMAnonymously = $derived($appSettings.stream?.searchYTMAnonymously ?? true);
  function setSearchYTMAnonymously(enabled: boolean) {
    commands.setAppSettings({
      ...$appSettings,
      stream: { ...$appSettings.stream, searchYTMAnonymously: enabled },
    });
  }

  function setShareHistoryToYTM(enabled: boolean) {
    commands.setAppSettings({
      ...$appSettings,
      playback: { ...$appSettings.playback, shareHistoryToYTM: enabled },
    });
  }

  const checkForUpdates = $derived($appSettings.general?.checkForUpdates ?? true);
  function setCheckForUpdates(enabled: boolean) {
    commands.setAppSettings({
      ...$appSettings,
      general: { ...$appSettings.general, checkForUpdates: enabled },
    });
  }

  let versionInfo = $state<VersionInfo | null>(null);
  let updateStatus = $state<UpdateStatus | null>(null);
  let updateError = $state("");

  function errorText(e: unknown): string {
    return e instanceof Error ? e.message : String(e);
  }

  async function refreshAbout() {
    try {
      versionInfo = await PlayerService.AppVersion();
      updateStatus = await PlayerService.GetUpdateStatus();
    } catch {
      // The rows fall back to their loading labels; nothing else to show.
    }
  }

  async function checkNow() {
    updateError = "";
    try {
      updateStatus = await PlayerService.CheckForUpdates();
    } catch (e) {
      updateError = errorText(e);
    }
  }

  async function installNow() {
    updateError = "";
    try {
      updateStatus = await PlayerService.InstallAvailableUpdate();
    } catch (e) {
      updateError = errorText(e);
    }
  }

  async function restartNow() {
    updateError = "";
    try {
      await PlayerService.RestartForUpdate();
    } catch (e) {
      updateError = errorText(e);
    }
  }

  async function skipNow() {
    updateError = "";
    try {
      await PlayerService.SkipAvailableUpdate();
      updateStatus = await PlayerService.GetUpdateStatus();
    } catch (e) {
      updateError = errorText(e);
    }
  }

  let devSimulating = $state(false);
  async function simulateUpdate(scenario: string) {
    if (!import.meta.env.DEV || devSimulating) {
      return;
    }
    devSimulating = true;
    updateError = "";
    try {
      updateStatus = await PlayerService.DevSimulateUpdate(scenario);
    } catch (e) {
      updateError = errorText(e);
    } finally {
      devSimulating = false;
    }
  }

  $effect(() => {
    const state = $updateProgress?.state;
    if (open && tab === "about" && (state === "done" || state === "error")) {
      void refreshAbout();
    }
  });

  const updateDownloading = $derived(
    $updateProgress?.state === "running" ||
      updateStatus?.state === "downloading" ||
      updateStatus?.state === "verifying" ||
      updateStatus?.state === "installing",
  );

  const updateFailed = $derived(
    !updateDownloading &&
      Boolean(updateError || updateStatus?.error || updateStatus?.state === "error"),
  );

  const updatePercent = $derived.by(() => {
    const p = $updateProgress;
    if (!p || p.total <= 0) {
      return null;
    }
    return Math.min(100, Math.max(0, Math.round((p.written / p.total) * 100)));
  });

  const manualReleaseUrl = $derived(
    updateStatus?.releaseUrl || "https://github.com/dlcuy22/molow/releases/latest",
  );

  const manualAssetName = $derived(
    updateStatus?.assetName ||
      `molow-windows-${updateStatus?.arch || "amd64"}-${updateStatus?.availableVersion || "<version>"}.exe`,
  );

  const manualWindowsInstallerName = $derived(
    manualAssetName.endsWith("-installer.exe")
      ? manualAssetName
      : manualAssetName.endsWith(".exe")
        ? `${manualAssetName.slice(0, -4)}-installer.exe`
        : `molow-windows-${updateStatus?.arch || "amd64"}-${updateStatus?.availableVersion || "<version>"}-installer.exe`,
  );

  const manualLinuxPkgs = $derived(
    linuxManualPackages(
      updateStatus?.installMethod || "",
      updateStatus?.availableVersion || "",
      updateStatus?.arch || "amd64",
      updateStatus?.assetName,
    ),
  );

  const versionLabel = $derived.by(() => {
    if (!versionInfo) {
      return "";
    }
    const base = versionInfo.version.split("-")[0].replace(/\.0$/, "");
    return versionInfo.commit ? `${base} build ${versionInfo.commit.slice(0, 7)}` : `${base} (dev build)`;
  });

  const commitUrl = $derived(versionInfo?.commitUrl ?? "");

  const updateDescription = $derived.by(() => {
    if (updateError) {
      return updateError;
    }
    if (!updateStatus) {
      return "Loading…";
    }
    if (!updateStatus.enabled) {
      return "Updates are not available in this build.";
    }
    if (updateStatus.error) {
      return `Download failed: ${updateStatus.error}`;
    }
    switch (updateStatus.state) {
      case "checking":
        return "Checking for updates…";
      case "downloading":
      case "verifying":
      case "installing":
        return "Downloading update…";
      case "available": {
        const pkg = updateStatus.installMethod ? ` (${updateStatus.installMethod})` : "";
        return `Nightly ${updateStatus.availableVersion} is available${pkg}.`;
      }
      case "ready":
        return updateStatus.installMethod
          ? "Update downloaded. Press Install & restart to apply."
          : "Update ready. Restart to apply.";
      case "error":
        return "Download failed.";
      default: {
        const at = updateStatus.lastCheckedAt;
        if (!at || at.startsWith("0001-01-01")) {
          return "Up to date.";
        }
        const when = new Date(at);
        return Number.isNaN(when.getTime()) ? "Up to date." : `Up to date · last checked ${when.toLocaleString()}`;
      }
    }
  });

  async function clearTrackCache() {
    try {
      const { files, bytes } = await PlayerService.ClearTrackCache();
      refreshCacheUsage();
      showToast({
        key: "track-cache",
        kind: "message",
        stack: true,
        label:
          files === 0
            ? "Track cache is already empty"
            : `Track cache cleared, ${cacheSize(bytes)} freed`,
        icon: Check,
      });
    } catch {
      showToast({
        key: "track-cache",
        kind: "message",
        stack: true,
        label: "Could not clear the track cache",
        icon: WarningCircle,
      });
    }
  }

  const providers = $derived($appSettings.playback.lyrics.providers ?? {});
  const providerPreset = $derived(resolveLyricsProviderPreset($appSettings.playback.lyrics));
  const switchSelectAction = $derived(
    $appSettings.playback.lyrics.switchSelectAction === "promote" ? "promote" : "select",
  );
  const lyricDelayMs = $derived($appSettings.playback.lyrics.lyricDelayMs ?? 0);

  let providerChain = $state<string[]>(resolveLyricsProviderOrder($appSettings.playback.lyrics));
  let providerListEl = $state<HTMLUListElement | null>(null);
  let draggingProvider = $state<string | null>(null);
  let providerDragTranslateY = $state(0);
  let providerDragSession: (VerticalDragSession & { initialOrder: string[] }) | null = null;

  $effect(() => {
    const nextOrder = resolveLyricsProviderOrder($appSettings.playback.lyrics);
    if (draggingProvider === null) {
      providerChain = nextOrder;
    }
  });

  $effect(() => {
    if (draggingProvider !== null) {
      return acquireGrabCursor();
    }
  });

  function providerRowFlip(node: Element, animation: { from: DOMRect; to: DOMRect }) {
    return reorderFlip(node, animation, true);
  }

  function moveProviderRow(fromIdx: number, toIdx: number) {
    if (toIdx < 0 || toIdx >= providerChain.length || fromIdx === toIdx) {
      return;
    }
    const next = moveItem(providerChain, fromIdx, toIdx);
    providerChain = next;
    void setLyricsProviderOrder(next);
  }

  function startProviderDrag(e: PointerEvent, provider: string) {
    if (e.button !== 0 || !providerListEl) {
      return;
    }
    e.preventDefault();
    e.stopPropagation();
    smoothScroll.stop();

    const startIndex = providerChain.indexOf(provider);
    const session = beginSlotDrag(
      providerListEl,
      ":scope > li[data-provider]",
      provider,
      e.clientY,
      startIndex,
      "provider",
    );
    if (!session) {
      return;
    }

    providerDragSession = {
      ...session,
      initialOrder: [...providerChain],
    };
    draggingProvider = provider;
    providerDragTranslateY = 0;
  }

  function onProviderPointerMove(e: PointerEvent) {
    if (!providerDragSession || draggingProvider === null) {
      return;
    }
    const currentIdx = providerChain.indexOf(draggingProvider);
    if (currentIdx < 0) {
      return;
    }
    const { targetIdx, translateY } = stepSlotDrag(providerDragSession, currentIdx, e.clientY);
    if (targetIdx !== currentIdx) {
      providerChain = moveItem(providerChain, currentIdx, targetIdx);
    }
    providerDragTranslateY = translateY;
  }

  function stopProviderDrag(persist = true) {
    if (!providerDragSession) {
      return;
    }
    const nextOrder = [...providerChain];
    const changed = nextOrder.some((provider, i) => provider !== providerDragSession!.initialOrder[i]);
    providerDragSession = null;
    draggingProvider = null;
    providerDragTranslateY = 0;

    if (persist && changed) {
      void setLyricsProviderOrder(nextOrder);
    }
  }

  function onProviderHandleKey(e: KeyboardEvent, index: number) {
    let targetIdx = -1;
    if (e.key === "ArrowUp" && index > 0) {
      targetIdx = index - 1;
    } else if (e.key === "ArrowDown" && index < providerChain.length - 1) {
      targetIdx = index + 1;
    }
    if (targetIdx < 0) {
      return;
    }
    e.preventDefault();
    moveProviderRow(index, targetIdx);
  }
  const saveLocation = $derived($appSettings.playback.lyrics.saveLocation);
  const lyricsFolder = $derived($appSettings.playback.lyrics.folder);
  const autoRomanization = $derived($appSettings.playback.lyrics.autoRomanization);
  const autoSpacing = $derived($appSettings.playback.lyrics.autoSpacing);
  const wordSweep = $derived($appSettings.playback.lyrics.wordSweep);
  const translationLanguage = $derived(
    $appSettings.playback.lyrics.translationLanguage || "en",
  );
  const translationProvider = $derived(
    $appSettings.playback.lyrics.translationProvider || "auto",
  );
  const showAudioQualityPill = $derived($appSettings.playback.showAudioQualityPill ?? false);
  const previewAudioQualityLabel = $derived(
    ($player.path !== "" &&
      formatAudioQualityPill($player.codec, $player.bitrateKbps ?? 0, $player.sampleRate)) ||
      "OPUS 133 Kbps 48 kHz",
  );
  const queueCoverBars = $derived($appSettings.playback.queueCoverBars ?? true);
  const queueCoverBarsAccuracy = $derived(
    $appSettings.playback.queueCoverBarsAccuracy === "accurate" ? "accurate" : "partial",
  );
  const playerToolsVisibility = $derived(
    $appSettings.playback.playerToolsVisibility === "hover" ? "hover" : "stay",
  );
  const videoQuality = $derived(
    $appSettings.playback.videoQuality || "480p",
  );
  const volumeStepAcceleration = $derived(
    $appSettings.playback.volumeStepAcceleration ?? true,
  );
  const volumeStep = $derived($appSettings.playback.volumeStep ?? 5);
  const volumeAccelRampMs = $derived($appSettings.playback.volumeAccelRampMs ?? 1500);
  const bgGenerator = $derived(
    $appSettings.general.bgGenerator === "gradient" ? "gradient" : "image",
  );
  const bgShader = $derived($appSettings.general.bgShader ?? false);

  let fallbackBackdropId = $state("");
  let previewStops = $state<string[]>([]);
  let shaderReady = $state(false);
  const previewCoverId = $derived($player.coverId || fallbackBackdropId || "stock");
  const previewMeta = $derived.by(() => {
    if ($player.path !== "" || $player.title !== "") {
      return {
        title: displayTitle($player.title, $player.path),
        artist: $player.artist,
        progress:
          $player.duration > 0
            ? Math.min(1, Math.max(0, $player.position / $player.duration))
            : 0.58,
        playing: $player.state === "playing",
      };
    }
    const cid = previewCoverId;
    if (cid !== "" && cid !== "stock") {
      const tracks = [
        ...$activePlaylistTracks,
        ...$homePage.shelves.flatMap((s) => s.items),
        ...$libraryPage.shelves.flatMap((s) => s.items),
      ];
      const hit = tracks.find((t) => t.coverId === cid && t.title !== "");
      if (hit) {
        return { title: hit.title, artist: hit.artist, progress: 0.58, playing: false };
      }
      const albums = [
        ...$homePage.shelves.flatMap((s) => s.albums),
        ...$libraryPage.shelves.flatMap((s) => s.albums),
      ];
      const albumHit = albums.find((a) => a.coverId === cid && a.name !== "");
      if (albumHit) {
        return { title: albumHit.name, artist: albumHit.artist, progress: 0.58, playing: false };
      }
    }
    return { title: "", artist: "", progress: 0.58, playing: false };
  });

  const overlayNext = $derived.by(() => {
    const q = $player.queue;
    const idx = $player.queueIdx;
    let row = undefined;
    if (q.length > 0 && idx >= 0 && idx < q.length) {
      if ($player.repeat === "one") {
        row = q[idx];
      } else if (idx + 1 < q.length) {
        row = q[idx + 1];
      } else if ($player.repeat === "all") {
        row = q[0];
      }
    }
    if (row) {
      return {
        coverId: row.coverId,
        path: row.path,
        title: displayTitle(row.title || row.name, row.path),
        artist: row.artist,
      };
    }
    return { coverId: "", path: "", title: "", artist: "" };
  });

  $effect(() => {
    if (!open) {
      return;
    }
    if ($player.coverId !== "" || fallbackBackdropId !== "") {
      return;
    }
    let cancelled = false;
    void PlayerService.RandomCachedBackdropID()
      .then((id) => {
        if (!cancelled) {
          fallbackBackdropId = id || "stock";
        }
      })
      .catch(() => {
        if (!cancelled) {
          fallbackBackdropId = "stock";
        }
      });
    return () => {
      cancelled = true;
    };
  });

  $effect(() => {
    if (!open || tab !== "appearance" || !bgShader || bgGenerator !== "image") {
      shaderReady = false;
      return;
    }
    let cancelled = false;
    let raf2 = 0;
    // Let the static backdrop paint first so switching tabs does not stall on WebGL compile.
    const raf1 = requestAnimationFrame(() => {
      raf2 = requestAnimationFrame(() => {
        if (!cancelled) {
          shaderReady = true;
        }
      });
    });
    return () => {
      cancelled = true;
      cancelAnimationFrame(raf1);
      cancelAnimationFrame(raf2);
    };
  });

  $effect(() => {
    if (!open) {
      fallbackBackdropId = "";
    }
  });

  $effect(() => {
    if (!open || tab !== "appearance") {
      return;
    }
    const id = previewCoverId;
    previewStops = cachedAccents(id) ?? [];
    let cancelled = false;
    void loadAccents(id).then((stops) => {
      if (!cancelled && previewCoverId === id) {
        previewStops = stops;
      }
    });
    return () => {
      cancelled = true;
    };
  });

  function setBgGenerator(mode: string) {
    commands.setAppSettings({
      ...$appSettings,
      general: {
        ...$appSettings.general,
        bgGenerator: mode === "image" ? "image" : "gradient",
      },
    });
  }

  function setBgShader(enabled: boolean) {
    commands.setAppSettings({
      ...$appSettings,
      general: {
        ...$appSettings.general,
        bgShader: enabled,
      },
    });
  }

  function formatLyricDelay(ms: number): string {
    return ms > 0 ? `+${ms} ms` : `${ms} ms`;
  }

  function setVisualizerStyle(style: string) {
    const enabled = style !== "off";
    commands.setAppSettings({
      ...$appSettings,
      general: {
        ...$appSettings.general,
        visualizerEnabled: enabled,
        visualizerStyle: enabled ? style : visualizerStyle,
      },
    });
    setSpectrum({
      enabled,
      bars: visualizerBars(enabled ? style : visualizerStyle),
    });
  }

  let highlightTargetEl: HTMLElement | null = null;
  let highlightTimer: ReturnType<typeof setTimeout> | undefined;

  function clearSearchHighlight() {
    clearTimeout(highlightTimer);
    highlightTimer = undefined;
    if (highlightTargetEl) {
      highlightTargetEl.removeAttribute("data-search-hit");
      highlightTargetEl = null;
    }
  }

  $effect(() => () => clearSearchHighlight());

  async function jumpToHit(hit: SettingsSearchEntry) {
    clearSearchHighlight();
    smoothScroll.stop();
    tab = hit.tab;
    searchQuery = "";
    await tick();
    const target =
      (hit.targetId ? scrollEl?.querySelector<HTMLElement>(`#${hit.targetId}`) : null) ??
      scrollEl?.querySelector<HTMLElement>(`#${hit.sectionId} .scrub-card`) ??
      scrollEl?.querySelector<HTMLElement>(`#${hit.sectionId}`);
    if (target) {
      target.scrollIntoView({ block: "center" });
      smoothScroll.stop();
      void target.offsetWidth;
      target.setAttribute("data-search-hit", "true");
      highlightTargetEl = target;
      highlightTimer = setTimeout(() => {
        if (highlightTargetEl === target) {
          clearSearchHighlight();
        }
      }, 2000);
    }
  }

  function selectTab(next: SettingsTab) {
    clearSearchHighlight();
    stopProviderDrag(false);
    tab = next;
    smoothScroll.restore(0);
  }

  let scrubTarget = $state<string | null>(null);
  const scrubbing = $derived(scrubTarget !== null);
  let backdropPress = false;

  function startScrub(id: string) {
    if (!livePreview) return;
    scrubTarget = id;
  }

  function endScrub(id: string) {
    if (scrubTarget === id) {
      scrubTarget = null;
    }
  }

  $effect(() => {
    void open;
    void tab;
    void livePreview;
    scrubTarget = null;
  });

  function onKeydown(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      onclose();
      return;
    }
    if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === "f") {
      e.preventDefault();
      e.stopPropagation();
      focusSearch();
    }
  }
</script>

<svelte:window
  onpointermove={onProviderPointerMove}
  onpointerup={() => stopProviderDrag(true)}
  onpointercancel={() => stopProviderDrag(true)}
  onblur={() => stopProviderDrag(true)}
/>

{#if open}
  <div
    out:scrimOut
    class="motion-scrim settings-backdrop fixed inset-0 z-50 flex items-center justify-center p-4 {scrubbing ? 'bg-black/0' : 'bg-black/55'}"
    role="presentation"
    onpointerdown={(e) => {
      backdropPress = e.target === e.currentTarget;
    }}
    onclick={(e) => {
      if (backdropPress && e.target === e.currentTarget) onclose();
      backdropPress = false;
    }}
  >
    <div
      bind:this={panelEl}
      out:dialogOut
      class="motion-dialog settings-panel flex h-[min(680px,calc(100vh-32px))] w-[min(920px,calc(100vw-32px))] flex-col overflow-hidden rounded-2xl border md:flex-row {scrubbing
        ? 'scrubbing border-transparent bg-transparent shadow-none'
        : 'border-line bg-bg shadow-menu'}"
      role="dialog"
      aria-modal="true"
      aria-label="Settings"
      tabindex="-1"
      onkeydown={onKeydown}
    >
      <!-- Left sidebar: title, search, grouped category tabs -->
      <aside
        class="scrub-chrome flex shrink-0 flex-col border-b border-line/70 bg-bg md:w-[236px] md:border-b-0 md:border-r"
      >
        <div class="flex items-center justify-between px-4 pb-3 pt-4">
          <h1 class="font-display text-[20px] font-bold tracking-tight text-fg">Settings</h1>
          <button
            type="button"
            class="grid size-7 cursor-pointer place-items-center rounded-md text-muted transition-[background-color,color,transform] duration-120 hover:bg-hover hover:text-fg active:scale-[0.95] md:hidden"
            aria-label="Close settings"
            onclick={onclose}
          >
            <X size="15" weight="bold" aria-hidden="true" />
          </button>
        </div>

        <div class="px-3 pb-3">
          <div class="flex h-8 items-center gap-2 rounded-lg border border-line/70 bg-bg-dark px-2.5 transition-colors focus-within:border-muted">
            <MagnifyingGlass size="14" class="shrink-0 text-muted" aria-hidden="true" />
            <input
              bind:this={searchInputEl}
              bind:value={searchQuery}
              type="text"
              placeholder="Search settings"
              aria-label="Search settings"
              autocomplete="off"
              spellcheck="false"
              class="min-w-0 flex-1 bg-transparent text-[12px] text-fg placeholder:text-muted/65 focus:outline-none"
            />
            {#if searchQuery !== ""}
              <button
                type="button"
                class="grid size-4 shrink-0 cursor-pointer place-items-center rounded text-muted transition-colors hover:text-fg"
                aria-label="Clear search"
                onclick={() => (searchQuery = "")}
              >
                <X size="12" weight="bold" aria-hidden="true" />
              </button>
            {/if}
          </div>
        </div>

        {#if searchQuery.trim() !== ""}
          <div class="relative flex min-h-0 flex-1 flex-col">
            <div
              bind:this={sidebarScrollEl}
              class="scroll-none flex max-h-44 flex-col gap-1 overflow-y-auto px-3 pb-3 md:max-h-none md:flex-1"
            >
              {#if searchHits.length === 0}
                <p class="px-2 py-3 text-[12px] text-muted">No settings match that.</p>
              {:else}
                {#each searchHits as hit (hit.sectionId + ":" + hit.title)}
                  <button
                    type="button"
                    class="flex w-full cursor-pointer flex-col rounded-lg px-2.5 py-2 text-left transition-[background-color,transform] duration-120 hover:bg-hover active:scale-[0.98]"
                    onclick={() => void jumpToHit(hit)}
                  >
                    <span class="truncate text-[12px] font-medium text-fg">{hit.title}</span>
                    <span class="mt-0.5 truncate text-[10px] text-muted">
                      {TAB_LABELS[hit.tab]} · {hit.sectionLabel}
                    </span>
                  </button>
                {/each}
              {/if}
            </div>
          </div>
        {:else}
          <div class="relative flex min-h-0 flex-1 flex-col">
            <div
              bind:this={sidebarScrollEl}
              class="scroll-none flex gap-1 overflow-x-auto px-3 pb-3 md:flex-1 md:flex-col md:overflow-x-visible md:overflow-y-auto"
              role="tablist"
              aria-label="Settings categories"
            >
              {#each SETTINGS_NAV_ITEMS as item (item.id)}
                {@const Icon = TAB_ICONS[item.id]}
                {@const selected = tab === item.id}
                <button
                  type="button"
                  role="tab"
                  aria-selected={selected}
                  aria-controls="settings-panel-body"
                  class="flex shrink-0 cursor-pointer items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-[12px] transition-[background-color,color,transform] duration-120 active:scale-[0.98] motion-reduce:transition-none motion-reduce:active:scale-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {selected
                    ? 'bg-selected font-medium text-fg'
                    : 'text-muted hover:bg-row-hover hover:text-fg'}"
                  onclick={() => selectTab(item.id)}
                >
                  <Icon
                    size="16"
                    weight={selected ? "fill" : "regular"}
                    class="shrink-0"
                    aria-hidden="true"
                  />
                  <span class="truncate">{item.label}</span>
                </button>
              {/each}
            </div>
          </div>
        {/if}

        <div class="hidden items-center justify-between border-t border-line/60 px-4 py-2.5 text-[10px] text-muted md:flex">
          <span>Applies immediately</span>
          <span><kbd class="font-sans text-fg">Esc</kbd> close</span>
        </div>
      </aside>

      <!-- Right content pane -->
      <div class="relative flex min-h-0 flex-1 flex-col {scrubbing ? 'bg-transparent' : 'bg-bg-dark/70'}">
        <div class="scrub-chrome flex shrink-0 items-center justify-between px-6 pb-3 pt-4">
          <h2 class="font-display text-[20px] font-bold tracking-tight text-fg">
            {TAB_LABELS[tab]}
          </h2>
          <button
            type="button"
            class="hidden size-8 cursor-pointer place-items-center rounded-lg border border-line/60 bg-surface text-muted transition-[background-color,color,transform] duration-120 hover:bg-hover hover:text-fg active:scale-[0.95] motion-reduce:transition-none motion-reduce:active:scale-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus md:grid"
            aria-label="Close settings"
            onclick={onclose}
          >
            <X size="15" weight="bold" aria-hidden="true" />
          </button>
        </div>

        <div
          class="relative flex min-h-0 flex-1 flex-col"
          role="presentation"
          onpointerdown={() => smoothScroll.stop()}
          ontouchstart={() => smoothScroll.stop()}
        >
          <div
            id="settings-panel-body"
            bind:this={scrollEl}
            class="scroll-none min-h-0 flex-1 overflow-y-auto px-6 pb-6 pt-1"
            role="tabpanel"
          >
          <div bind:this={smoothInnerEl} class="w-full">
          {#if tab === "general"}
            <div class="scrub-groups flex flex-col gap-5">
              <SettingGroup id="sec-window" label="Window" icon={Monitor}>
                <SettingRow
                  id="set-close-action"
                  label="When closing window"
                  description="Choose whether closing the window hides to the system tray or quits MoLow."
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="When closing window"
                      value={$appSettings.general.closeAction || "tray"}
                      options={[
                        { value: "tray", label: "Minimize to tray" },
                        { value: "exit", label: "Exit app" },
                      ]}
                      onchange={setCloseAction}
                    />
                  {/snippet}
                </SettingRow>
              </SettingGroup>

              <SettingGroup id="sec-ytm-behavior" label="YouTube Music" icon={MusicNotes}>
                <SettingRow
                  id="set-ytm-click"
                  label="When choosing/clicking a track from YouTube Music"
                  description={null}
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="When choosing a track from YouTube Music"
                      value={$appSettings.general.ytmTrackAction || "play"}
                      options={[
                        { value: "next", label: "Add to next" },
                        { value: "play", label: "Play immediately" },
                        { value: "clear", label: "Clear queue and play" },
                      ]}
                      onchange={setYtmTrackAction}
                    />
                  {/snippet}
                </SettingRow>
              </SettingGroup>

              <SettingGroup id="sec-logging" label="Logging" icon={HardDrives}>
                <SettingRow
                  id="set-log-file-enabled"
                  label="Enable log file"
                  description="Write diagnostic logs to disk."
                >
                  {#snippet control()}
                    <Switch
                      checked={$appSettings.general.logFileEnabled}
                      label="Enable log file"
                      onchange={setLogFileEnabled}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow id="set-log-level" label="Log level" description={null}>
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="Log level"
                      value={$appSettings.general.logLevel}
                      options={[
                        { value: "info", label: "Info" },
                        { value: "debug", label: "Debug" },
                      ]}
                      onchange={setLogLevel}
                    />
                  {/snippet}
                </SettingRow>

                <div class:opacity-40={!$appSettings.general.logFileEnabled}>
                  <SettingRow
                    id="set-log-location"
                    label="Log file location"
                    description={logFile || "Where log file is written. Default is inside app config."}
                  >
                    {#snippet control()}
                      <div class="flex items-center gap-1.5">
                        <Button
                          label="Open log folder"
                          disabled={!$appSettings.general.logFileEnabled}
                          onclick={openLogFileFolder}
                        />
                        <Button
                          label="Browse"
                          disabled={!$appSettings.general.logFileEnabled}
                          onclick={browseLogFileFolder}
                        />
                      </div>
                    {/snippet}
                  </SettingRow>
                </div>

                <SettingRow
                  id="set-log-clear"
                  label="Clear log file"
                  description="Empty the log file on disk."
                >
                  {#snippet control()}
                    <Button
                      label="Clear"
                      busyLabel="Clearing"
                      disabled={!$appSettings.general.logFileEnabled}
                      onclick={clearLogFile}
                    />
                  {/snippet}
                </SettingRow>
              </SettingGroup>
            </div>
          {:else if tab === "appearance"}
            <div class="scrub-groups flex flex-col gap-5">
              <SettingGroup id="sec-fullscreen" label="Fullscreen player" icon={Monitor}>
                <VisualOptionCards
                  id="set-bg-generator"
                  ariaLabel="Fullscreen player background"
                  value={bgGenerator}
                  options={[
                    {
                      value: "gradient",
                      label: "Gradient",
                      description: "Two-stop cover colour wash",
                    },
                    {
                      value: "image",
                      label: "Image",
                      description: "Blurred cover backdrop",
                    },
                  ]}
                  onchange={setBgGenerator}
                >
                  {#snippet preview(opt, selected)}
                    {@render backgroundPreview(
                      opt.value,
                      selected,
                      bgShader && shaderReady,
                      previewCoverId,
                      previewStops,
                      open && tab === "appearance" && shaderReady,
                    )}
                  {/snippet}
                </VisualOptionCards>

                {#if bgGenerator === "image"}
                  <SettingRow
                    id="set-bg-shader"
                    label="Use shader"
                    description="Animate the blurred cover with a warp shader. Turn off to use a static image."
                  >
                    {#snippet control()}
                      <Switch
                        checked={bgShader}
                        label="Use shader"
                        onchange={setBgShader}
                      />
                    {/snippet}
                  </SettingRow>
                {/if}

                <div id="set-no-lyrics">
                  <div class="px-4 pt-3">
                    <p class="text-[13px] font-medium text-fg">
                      Player behaviour when there's no lyric
                    </p>
                  </div>
                  <VisualOptionCards
                    ariaLabel="Player behaviour when there's no lyric"
                    value={$appSettings.playback.noLyricsBehaviour}
                    options={[
                      { value: "stay", label: "Stay in place", description: null },
                      { value: "center", label: "Center", description: null },
                    ]}
                    onchange={setNoLyricsBehaviour}
                  >
                    {#snippet preview(opt, selected)}
                      {@render noLyricsPreview(
                        opt.value,
                        selected,
                        bgGenerator,
                        previewCoverId,
                        previewStops,
                        showAudioQualityPill,
                        previewAudioQualityLabel,
                      )}
                    {/snippet}
                  </VisualOptionCards>
                </div>

                <SettingRow
                  id="set-audio-quality-pill"
                  label="Show audio format and quality"
                  description={null}
                >
                  {#snippet control()}
                    <Switch
                      checked={showAudioQualityPill}
                      label="Show audio format and quality"
                      onchange={setShowAudioQualityPill}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow label="Player tools visibility" description={null}>
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="Player tools visibility"
                      value={playerToolsVisibility}
                      options={[
                        { value: "stay", label: "Stay in place" },
                        { value: "hover", label: "Appear on hover" },
                      ]}
                      onchange={setPlayerToolsVisibility}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Video quality"
                  description="Replace album cover with the track's video in fullscreen player when available."
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="Video quality"
                      value={videoQuality}
                      options={[
                        { value: "off", label: "Off" },
                        { value: "360p", label: "360p" },
                        { value: "480p", label: "480p" },
                        { value: "720p", label: "720p" },
                        { value: "1080p", label: "1080p" },
                      ]}
                      onchange={setVideoQuality}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow label="Draw bars on top of cover in queue" description={null}>
                  {#snippet control()}
                    <Switch
                      checked={queueCoverBars}
                      label="Draw bars on top of cover in queue"
                      onchange={setQueueCoverBars}
                    />
                  {/snippet}
                </SettingRow>

                <div class:opacity-40={!queueCoverBars}>
                  <SettingRow
                    label="Queue current playing bars accuracy"
                    description="Partial follows the audio only while the visualizer is on and animates randomly when off. Accurate is self-explanatory."
                  >
                    {#snippet control()}
                      <Picker
                        label={null}
                        ariaLabel="Queue current playing bars accuracy"
                        value={queueCoverBarsAccuracy}
                        disabled={!queueCoverBars}
                        options={[
                          { value: "partial", label: "Partial" },
                          { value: "accurate", label: "Accurate" },
                        ]}
                        onchange={setQueueCoverBarsAccuracy}
                      />
                    {/snippet}
                  </SettingRow>
                </div>
              </SettingGroup>

              <SettingGroup id="sec-visualizer" label="Visualizer" icon={Waveform}>
                <VisualOptionCards
                  id="set-visualizer-style"
                  ariaLabel="Album player visualizer"
                  columns={3}
                  value={visualizerStyleValue}
                  options={[
                    { value: "full", label: "Full", description: "Wide bars" },
                    { value: "minimal", label: "Minimal", description: "Compact bars" },
                    { value: "off", label: "Off", description: "Disabled" },
                  ]}
                  onchange={setVisualizerStyle}
                >
                  {#snippet preview(opt, selected)}
                    {@render visualizerPreview(opt.value, selected)}
                  {/snippet}
                </VisualOptionCards>

                <div data-scrub-keep={scrubTarget === "visualizer-delay" ? "" : undefined}>
                  <SettingRow
                    id="set-visualizer-delay"
                    label="Visualizer delay"
                    description="Adjust if the visualizer runs ahead of the beat vice versa"
                  >
                    {#snippet control()}
                      <div class="w-48 self-center">
                        <Slider
                          label={null}
                          ariaLabel="Visualizer delay"
                          value={$appSettings.general.visualizerDelayMs}
                          min={0}
                          max={500}
                          step={5}
                          unit="ms"
                          format={(v) => `${v} ms`}
                          onchange={setVisualizerDelay}
                          onscrubstart={() => startScrub("visualizer-delay")}
                          onscrubend={() => endScrub("visualizer-delay")}
                        />
                      </div>
                    {/snippet}
                  </SettingRow>
                </div>

                <SettingRow
                  label="Dynamic scale"
                  description="When enabled the bars become more 'Punchy'"
                >
                  {#snippet control()}
                    <Switch
                      checked={dynamicScale}
                      label="Dynamic scale"
                      onchange={(on) => setSpectrum({ scale: on ? "dynamic" : "fixed" })}
                    />
                  {/snippet}
                </SettingRow>

                <div class="px-4 py-3.5">
                  <div
                    class="scrub-grid grid grid-cols-1 gap-x-4 gap-y-3 sm:grid-cols-2"
                    class:opacity-40={!$spectrumConfig.enabled}
                  >
                    {#each $spectrumSchema as p (p.key)}
                      {@const scrubId = `visualizer:${p.key}`}
                      <div data-scrub-keep={scrubTarget === scrubId ? "" : undefined}>
                        {#if p.kind === "choice"}
                          <Picker
                            label={p.label}
                            value={String(spectrumValue(p))}
                            disabled={!$spectrumConfig.enabled}
                            options={(p.choices ?? []).map((c) => ({ value: String(c), label: fftLabel(c) }))}
                            onchange={(v) => onSpectrumParam(p, Number(v))}
                          />
                        {:else if p.kind === "steps"}
                          <Slider
                            label={p.label}
                            value={Math.max(0, (p.choices ?? []).indexOf(spectrumValue(p)))}
                            min={0}
                            max={(p.choices ?? []).length - 1}
                            step={1}
                            disabled={!$spectrumConfig.enabled}
                            format={(i) => `${(p.choices ?? [])[i] ?? p.default} Hz`}
                            onchange={(i) => onSpectrumParam(p, (p.choices ?? [])[i] ?? p.default)}
                            onscrubstart={() => startScrub(scrubId)}
                            onscrubend={() => endScrub(scrubId)}
                          />
                        {:else}
                          <Slider
                            label={p.label}
                            value={spectrumValue(p)}
                            min={p.min}
                            max={p.max}
                            step={p.step}
                            disabled={!$spectrumConfig.enabled}
                            format={(v) => (p.key === "minHz" || p.key === "maxHz" ? `${v} Hz` : String(v))}
                            onchange={(v) => onSpectrumParam(p, v)}
                            onscrubstart={() => startScrub(scrubId)}
                            onscrubend={() => endScrub(scrubId)}
                          />
                        {/if}
                      </div>
                    {/each}
                  </div>
                </div>
              </SettingGroup>

              <SettingGroup id="sec-dock" label="Dock & Controls" icon={Rows}>
                <VisualOptionCards
                  id="set-play-pause-style"
                  ariaLabel="Play/Pause control style"
                  value={$appSettings.playback.playPauseStyle}
                  options={[
                    { value: "default", label: "Default", description: null },
                    { value: "simple", label: "Simple", description: null },
                  ]}
                  onchange={setPlayPauseStyle}
                >
                  {#snippet preview(opt, selected)}
                    {@render playPausePreview(opt.value, selected)}
                  {/snippet}
                </VisualOptionCards>

                <VisualOptionCards
                  id="set-dock-style"
                  ariaLabel="Dock style"
                  value={$appSettings.playback.dockStyle ?? "large"}
                  options={[
                    { value: "large", label: "Large", description: null },
                    { value: "slim", label: "Slim", description: null },
                  ]}
                  onchange={setDockStyle}
                >
                  {#snippet preview(opt, selected)}
                    {@render dockStylePreview(
                      opt.value,
                      selected,
                      previewCoverId,
                      previewMeta.title,
                      previewMeta.artist,
                      previewMeta.progress,
                      $appSettings.playback.playPauseStyle,
                      previewMeta.playing,
                    )}
                  {/snippet}
                </VisualOptionCards>

                <SettingRow
                  id="set-dock-progress"
                  label="Dock's progressbar animation"
                  description="Smooth eases progress continuously and uses more GPU while playing."
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="Dock's progressbar animation"
                      value={$appSettings.playback.dockProgressAnimation ?? "step"}
                      options={[
                        { value: "step", label: "Step" },
                        { value: "smooth", label: "Smooth" },
                      ]}
                      onchange={setDockProgressAnimation}
                    />
                  {/snippet}
                </SettingRow>
              </SettingGroup>

              {#if $overlaySupported}
                <SettingGroup id="sec-overlay" label="Now Playing Overlay" icon={CardsIcon}>
                  <SettingRow
                    id="set-overlay-enabled"
                    label="Now Playing Overlay"
                    description="Show the current and next track in the top-right corner of the active monitor. Press Ctrl+Alt+O to toggle."
                  >
                    {#snippet control()}
                      <Switch
                        checked={overlayEnabled}
                        label="Now Playing Overlay"
                        onchange={setOverlayEnabled}
                      />
                    {/snippet}
                  </SettingRow>

                  <OverlayPreviewCard
                    enabled={overlayEnabled}
                    opacity={overlayOpacity}
                    coverId={previewCoverId}
                    path={$player.path}
                    title={previewMeta.title}
                    artist={previewMeta.artist}
                    nextCoverId={overlayNext.coverId}
                    nextPath={overlayNext.path}
                    nextTitle={overlayNext.title}
                    nextArtist={overlayNext.artist}
                  />

                  <div
                    class="px-4 py-2"
                    data-scrub-keep={scrubTarget === "overlay-opacity" ? "" : undefined}
                  >
                    <Slider
                      label="Overlay background opacity"
                      value={overlayOpacity}
                      min={0}
                      max={100}
                      step={5}
                      unit="%"
                      format={(v) => `${v}%`}
                      onchange={setOverlayOpacity}
                      onscrubstart={() => {
                        if (overlayEnabled) startScrub("overlay-opacity");
                      }}
                      onscrubend={() => endScrub("overlay-opacity")}
                    />
                  </div>
                </SettingGroup>
              {/if}
            </div>
          {:else if tab === "playback"}
            <div class="scrub-groups flex flex-col gap-5">
              <SettingGroup id="sec-crossfade" label="Transition" icon={WaveSine}>
                <VisualOptionCards
                  id="set-crossfade"
                  ariaLabel="Track transition"
                  value={crossfade.enabled ? "crossfade" : "gapless"}
                  options={[
                    {
                      value: "gapless",
                      label: "Gapless",
                      description: "Switch cleanly at track end",
                    },
                    {
                      value: "crossfade",
                      label: "Crossfade",
                      description: "Blend tracks smoothly together",
                    },
                  ]}
                  onchange={(mode) => setCrossfade({ enabled: mode === "crossfade" })}
                >
                  {#snippet preview(opt, selected)}
                    {@render transitionPreview(opt.value, selected, crossfade.durationMs / 1000)}
                  {/snippet}
                </VisualOptionCards>

                <div class="px-4 py-2" class:opacity-40={!crossfade.enabled}>
                  <Slider
                    label="Duration"
                    value={crossfade.durationMs / 1000}
                    min={1}
                    max={12}
                    step={1}
                    unit="s"
                    disabled={!crossfade.enabled}
                    format={(v) => `${v} s`}
                    onchange={(seconds) => setCrossfade({ durationMs: Math.round(seconds) * 1000 })}
                  />
                </div>

                <SettingRow
                  label="Skip for consecutive album tracks"
                  description="Leave tracks from the same album unblended."
                >
                  {#snippet control()}
                    <Switch
                      checked={crossfade.skipSameAlbum}
                      label="Skip for consecutive album tracks"
                      onchange={(skipSameAlbum) => setCrossfade({ skipSameAlbum })}
                    />
                  {/snippet}
                </SettingRow>
              </SettingGroup>

              <SettingGroup id="sec-volume" label="Volume" icon={SpeakerHigh}>
                <SettingRow id="set-volume-step" label="Volume step" description={null}>
                  {#snippet control()}
                    <div class="w-48 self-center">
                      <Slider
                        label={null}
                        ariaLabel="Volume step"
                        value={volumeStep}
                        min={1}
                        max={100}
                        step={1}
                        unit="%"
                        onchange={setVolumeStep}
                      />
                    </div>
                  {/snippet}
                </SettingRow>

                <SettingRow label="Volume step acceleration" description={null}>
                  {#snippet control()}
                    <Switch
                      checked={volumeStepAcceleration}
                      label="Volume step acceleration"
                      onchange={setVolumeStepAcceleration}
                    />
                  {/snippet}
                </SettingRow>

                {#if volumeStepAcceleration}
                  <SettingRow label="Accel ramp" description={null}>
                    {#snippet control()}
                      <div class="w-48 self-center">
                        <Slider
                          label={null}
                          ariaLabel="Accel ramp"
                          value={volumeAccelRampMs}
                          min={500}
                          max={5000}
                          step={100}
                          unit="ms"
                          format={(v) => `${v} ms`}
                          onchange={setVolumeAccelRampMs}
                        />
                      </div>
                    {/snippet}
                  </SettingRow>
                {/if}
              </SettingGroup>

              <SettingGroup id="sec-history-effects" label="History & Effects" icon={Sliders}>
                <SettingRow
                  id="set-pause-history"
                  label="Pause listening history"
                  description="Stops recording plays and importing YouTube Music history on this device."
                >
                  {#snippet control()}
                    <Switch
                      checked={$appSettings.playback.pauseListenHistory ?? false}
                      label="Pause listening history"
                      onchange={setPauseListenHistory}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  id="set-disable-meter"
                  label="Disable level meter in Effects window"
                  description={null}
                >
                  {#snippet control()}
                    <Switch
                      checked={$appSettings.playback.disableEffectsLevelMeter}
                      label="Disable level meter in Effects window"
                      onchange={setDisableEffectsLevelMeter}
                    />
                  {/snippet}
                </SettingRow>
              </SettingGroup>
            </div>
          {:else if tab === "lyrics"}
            <div class="scrub-groups flex flex-col gap-5">
              <SettingGroup id="sec-lyrics-providers" label="Providers" icon={MusicNotes}>
                <SettingRow id="set-lyrics-preset" label="Lyrics provider preset" description={null}>
                  {#snippet control()}
                    <div class="max-w-[300px]">
                      <Picker
                        label={null}
                        ariaLabel="Lyrics provider preset"
                        value={providerPreset}
                        options={[
                          { value: "wide", label: "Widest coverage but timings can be off" },
                          { value: "balanced", label: "Better quality and timings but lower coverage" },
                          { value: "quality", label: "Good quality with lowest coverage" },
                          ...(providerPreset === "custom" ? [{ value: "custom", label: "Custom" }] : []),
                        ]}
                        onchange={selectProviderPreset}
                      />
                    </div>
                  {/snippet}
                </SettingRow>

                <SettingRow label="When you select a provider in switch lyrics" description={null}>
                  {#snippet control()}
                    <div class="max-w-[300px]">
                      <Picker
                        label={null}
                        ariaLabel="When you select a provider in switch lyrics"
                        value={switchSelectAction}
                        options={[
                          { value: "select", label: "Just select" },
                          { value: "promote", label: "Move provider to top of the chain" },
                        ]}
                        onchange={(v) => setLyrics({ switchSelectAction: v })}
                      />
                    </div>
                  {/snippet}
                </SettingRow>

                <ul bind:this={providerListEl} class="divide-y divide-line/40" aria-label="Lyrics providers">
                  {#each providerChain as provider, index (provider)}
                    {@const displayName = lyricProviderInfo(provider)?.name ?? provider}
                    {@const isDragging = draggingProvider === provider}
                    <li
                      animate:providerRowFlip
                      data-provider={provider}
                      data-dragging={isDragging ? "true" : undefined}
                      class="relative flex items-center justify-between gap-4 px-4 py-2 transition-colors {isDragging
                        ? 'z-10 bg-selected/65'
                        : 'hover:bg-row-hover'}"
                      style={isDragging ? `transform: translate3d(0, ${providerDragTranslateY}px, 0)` : undefined}
                    >
                      <div class="flex min-w-0 items-center gap-2">
                        <button
                          type="button"
                          class="grid size-5 shrink-0 touch-none place-items-center rounded text-muted/65 transition-colors hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {isDragging
                            ? 'cursor-grabbing text-fg'
                            : 'cursor-grab'}"
                          aria-label="Drag to reorder {displayName}, position {index + 1} of {providerChain.length}. Use ArrowUp and ArrowDown to move."
                          title="Drag to reorder"
                          onpointerdown={(e) => startProviderDrag(e, provider)}
                          onkeydown={(e) => onProviderHandleKey(e, index)}
                        >
                          <DotsSixVerticalIcon size={14} weight="bold" aria-hidden="true" />
                        </button>
                        <span class="truncate text-[13px] font-medium text-fg">
                          {displayName}
                        </span>
                      </div>

                      <div class="flex shrink-0 items-center gap-1.5">
                        <button
                          type="button"
                          class="grid size-7 shrink-0 cursor-pointer place-items-center rounded-md border border-line/60 bg-surface/75 text-muted transition-[background-color,color,transform] duration-120 hover:border-muted/70 hover:bg-hover hover:text-fg active:scale-[0.95] disabled:cursor-default disabled:opacity-30 disabled:hover:border-line/60 disabled:hover:bg-surface/75 disabled:hover:text-muted disabled:active:scale-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                          disabled={index === 0}
                          aria-label="Move {displayName} up"
                          title="Move up"
                          onclick={() => moveProviderRow(index, index - 1)}
                        >
                          <ArrowUp size={13} weight="bold" aria-hidden="true" />
                        </button>
                        <button
                          type="button"
                          class="grid size-7 shrink-0 cursor-pointer place-items-center rounded-md border border-line/60 bg-surface/75 text-muted transition-[background-color,color,transform] duration-120 hover:border-muted/70 hover:bg-hover hover:text-fg active:scale-[0.95] disabled:cursor-default disabled:opacity-30 disabled:hover:border-line/60 disabled:hover:bg-surface/75 disabled:hover:text-muted disabled:active:scale-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                          disabled={index === providerChain.length - 1}
                          aria-label="Move {displayName} down"
                          title="Move down"
                          onclick={() => moveProviderRow(index, index + 1)}
                        >
                          <ArrowDown size={13} weight="bold" aria-hidden="true" />
                        </button>
                        <div class="pl-1">
                          <Switch
                            checked={providers[provider] ?? true}
                            label={displayName}
                            onchange={(on) => toggleProvider(provider, on)}
                          />
                        </div>
                      </div>
                    </li>
                  {/each}
                </ul>

                <div
                  id="set-lyric-delay"
                  class="px-4 py-2"
                  data-scrub-keep={scrubTarget === "lyric-delay" ? "" : undefined}
                >
                  <Slider
                    label="Lyric timing"
                    value={lyricDelayMs}
                    min={-10000}
                    max={10000}
                    step={50}
                    unit="ms"
                    format={formatLyricDelay}
                    onchange={(ms) => setLyrics({ lyricDelayMs: ms })}
                    onscrubstart={() => startScrub("lyric-delay")}
                    onscrubend={() => endScrub("lyric-delay")}
                  />
                </div>
              </SettingGroup>

              <SettingGroup id="sec-lyrics-storage" label="Storage" icon={HardDrives}>
                <SettingRow
                  id="set-save-lyrics"
                  label="Save fetched lyrics"
                  description={
                    saveLocation === "beside"
                      ? "The .lrc lands beside the audio, one file per track in the album's own folder."
                      : "The .lrc lands in a lyrics/ folder inside the album's own folder."
                  }
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      value={saveLocation}
                      options={[
                        { value: "lyrics", label: "Lyrics folder" },
                        { value: "beside", label: "Beside the track" },
                      ]}
                      onchange={(v) => setLyrics({ saveLocation: v })}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="YouTube Music lyrics folder"
                  description={lyricsFolder || "Where streamed tracks cache their lyric."}
                >
                  {#snippet control()}
                    <div class="flex items-center gap-1.5">
                      <Button label="Open cache folder" onclick={openLyricsCacheFolder} />
                      <Button label="Browse" onclick={browseLyricsFolder} />
                    </div>
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Clear lyrics cache"
                  description="Clear fetched YouTube Music lyric cache."
                >
                  {#snippet control()}
                    <Button label="Clear" busyLabel="Clearing" onclick={clearLyricsCache} />
                  {/snippet}
                </SettingRow>
              </SettingGroup>

              <SettingGroup id="sec-lyrics-display" label="Display & Translation" icon={Sliders}>
                <SettingRow
                  id="set-auto-romaji"
                  label="Auto romanization"
                  description="Show romaji line under the lyric line."
                >
                  {#snippet control()}
                    <Switch
                      checked={autoRomanization}
                      label="Auto romanization"
                      onchange={(on) => setLyrics({ autoRomanization: on })}
                    />
                  {/snippet}
                </SettingRow>

                <div class:opacity-40={!autoRomanization}>
                  <SettingRow
                    label="Romanization auto spacing"
                    description="So the words will not stay in chunk"
                  >
                    {#snippet control()}
                      <Switch
                        checked={autoSpacing}
                        label="Romanization auto spacing"
                        disabled={!autoRomanization}
                        onchange={(on) => setLyrics({ autoSpacing: on })}
                      />
                    {/snippet}
                  </SettingRow>
                </div>

                <div class:opacity-40={!autoRomanization}>
                  <SettingRow
                    label="Word sweep"
                    description="Highlight the romaji with the line, or keep it a static caption."
                  >
                    {#snippet control()}
                      <Picker
                        label={null}
                        ariaLabel="Word sweep"
                        value={wordSweep}
                        disabled={!autoRomanization}
                        options={[
                          { value: "both", label: "Both" },
                          { value: "original", label: "Original" },
                        ]}
                        onchange={(v) => setLyrics({ wordSweep: v })}
                      />
                    {/snippet}
                  </SettingRow>
                </div>

                <SettingRow
                  label="Translation language"
                  description="Target language for translated lyrics."
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="Translation language"
                      value={translationLanguage}
                      options={[
                        { value: "en", label: "English" },
                        { value: "id", label: "Indonesian" },
                        { value: "ja", label: "Japanese" },
                        { value: "ko", label: "Korean" },
                        { value: "zh-CN", label: "Chinese (Simplified)" },
                        { value: "zh-TW", label: "Chinese (Traditional)" },
                        { value: "es", label: "Spanish" },
                        { value: "fr", label: "French" },
                        { value: "de", label: "German" },
                        { value: "pt", label: "Portuguese" },
                        { value: "vi", label: "Vietnamese" },
                        { value: "th", label: "Thai" },
                      ]}
                      onchange={(v) => setLyrics({ translationLanguage: v })}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Translation provider"
                  description="Auto tries Unison first and falls back to Google Translate."
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="Translation provider"
                      value={translationProvider}
                      options={[
                        { value: "auto", label: "Auto" },
                        { value: "unison", label: "Unison" },
                        { value: "google", label: "Google Translate" },
                      ]}
                      onchange={(v) => setLyrics({ translationProvider: v })}
                    />
                  {/snippet}
                </SettingRow>
              </SettingGroup>
            </div>
          {:else if tab === "integrations"}
            <div class="scrub-groups flex flex-col gap-5">
              <SettingGroup id="sec-discord" label="Discord" icon={Plug}>
                <SettingRow id="set-discord" label="Discord Rich Presence" description={discordStatusLine}>
                  {#snippet control()}
                    <Switch
                      checked={$discordStatus.enabled}
                      label="Discord Rich Presence"
                      onchange={toggleDiscord}
                    />
                  {/snippet}
                </SettingRow>

                <div class="px-4 pb-3.5 pt-1">
                  <DiscordCard />
                </div>
              </SettingGroup>

              <SettingGroup id="sec-connected-libraries" label="Connected Libraries" icon={MusicNotes}>
                {#if $connectedLibraries.length === 0}
                  <SettingRow
                    label="Remote sources"
                    description="No connected remote libraries yet."
                  >
                    {#snippet control()}
                      {#if onaddlibrary}
                        <Button label="Add library" onclick={() => onaddlibrary?.("ytm")} />
                      {/if}
                    {/snippet}
                  </SettingRow>
                {:else}
                  {#each $connectedLibraries as lib (lib.libraryId)}
                    <SettingRow label={lib.libraryName} description={connectedStatusLine(lib)}>
                      {#snippet control()}
                        {#if lib.expired}
                          <div class="flex items-center gap-2">
                            <Button
                              label="Re-sign in"
                              busyLabel="Opening"
                              disabled={$authBusy}
                              onclick={() => void openReauthDialog(lib.libraryId, lib.libraryName, lib.kind)}
                            />
                            <Button
                              label="Sign out"
                              busyLabel="Signing out"
                              disabled={$authBusy}
                              onclick={() => openSignOutDialog(lib.libraryId, lib.libraryName)}
                            />
                          </div>
                        {:else if lib.signedIn}
                          <div class="flex items-center gap-2">
                            <Button
                              label="Check"
                              busyLabel="Checking"
                              disabled={$authBusy}
                              onclick={() => void refreshLibraryAuth(lib.libraryId)}
                            />
                            <Button
                              label="Sign out"
                              busyLabel="Signing out"
                              disabled={$authBusy}
                              onclick={() => openSignOutDialog(lib.libraryId, lib.libraryName)}
                            />
                          </div>
                        {:else}
                          <div class="flex items-center gap-2">
                            <Button
                              label="Sign in"
                              busyLabel="Opening"
                              disabled={$authBusy}
                              onclick={() => void openReauthDialog(lib.libraryId, lib.libraryName, lib.kind)}
                            />
                            <Button
                              label="Remove"
                              busyLabel="Removing"
                              disabled={$authBusy}
                              onclick={() => void removeConnectedLibrary(lib.libraryId)}
                            />
                          </div>
                        {/if}
                      {/snippet}
                    </SettingRow>
                  {/each}
                  {#if onaddlibrary}
                    <div class="flex justify-end px-4 py-2">
                      <Button label="Add library" onclick={() => onaddlibrary?.("ytm")} />
                    </div>
                  {/if}
                {/if}
              </SettingGroup>
            </div>
          {:else if tab === "stream"}
            <div class="scrub-groups flex flex-col gap-5">

              <SettingGroup id="sec-ytm-stream" label="YouTube Music" icon={MusicNotes}>
                <SettingRow
                  id="set-ytm-anon"
                  label="Search YouTube Music anonymously"
                  description="Run Ctrl+F YouTube Music searches without your signed-in account. Turn off to search with your account."
                >
                  {#snippet control()}
                    <Switch
                      checked={searchYTMAnonymously}
                      label="Search YouTube Music anonymously"
                      onchange={setSearchYTMAnonymously}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  id="set-ytm-share"
                  label="Sync Youtube Music History"
                  description="Sync Your history in molow with Youtube music's."
                >
                  {#snippet control()}
                    <Switch
                      checked={$appSettings.playback.shareHistoryToYTM ?? false}
                      label="Share plays with YouTube Music"
                      onchange={setShareHistoryToYTM}
                    />
                  {/snippet}
                </SettingRow>
              </SettingGroup>
              <SettingGroup id="sec-cache" label="Cache" icon={Database}>
                <SettingRow
                  id="set-cache-limit"
                  label="Track cache limit"
                  description={cacheUsage || "Limit track cache size."}
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="Track cache limit"
                      value={String(trackCacheMaxMb)}
                      options={trackCacheOptions}
                      onchange={(v) => setTrackCacheMaxMb(Number(v))}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Clear cache"
                  description="Clear cached tracks."
                >
                  {#snippet control()}
                    <Button label="Clear" busyLabel="Clearing" onclick={clearTrackCache} />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  id="set-download-unit"
                  label="Download progress unit"
                  description="Unit used under the seek spinner while buffering uncached tracks."
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="Download progress unit"
                      value={downloadSizeUnit}
                      options={[
                        { value: "kb", label: "KB" },
                        { value: "mb", label: "MB" },
                        { value: "gb", label: "GB" },
                      ]}
                      onchange={setDownloadSizeUnit}
                    />
                  {/snippet}
                </SettingRow>
              </SettingGroup>
            </div>
          {:else if tab === "experimental"}
            <div class="scrub-groups flex flex-col gap-5">
              <SettingGroup id="sec-experimental" label="Experimental" icon={Flask}>
                <SettingRow
                  id="set-ytm-mv"
                  label="Search MV for a Youtube Music track"
                  description={null}
                >
                  {#snippet control()}
                    <Switch
                      checked={$appSettings.playback.searchMusicVideo ?? false}
                      label="Search MV for a Youtube Music track"
                      onchange={setSearchMusicVideo}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  id="set-immersive-mv"
                  label="Immersive theater MV"
                  description="Experimental feature, it's HEAVY and is GPU bound."
                >
                  {#snippet control()}
                    <Switch
                      checked={$appSettings.playback.immersiveTheaterMv ?? false}
                      label="Immersive theater mv"
                      onchange={setImmersiveTheaterMv}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Immersive Backdrop blur style"
                  description="Glass version is HEAVIER than normal."
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="Immersive blur style"
                      value={$appSettings.playback.immersiveBackdropBlurStyle === "glass" ? "glass" : "normal"}
                      options={[
                        { value: "normal", label: "Normal" },
                        { value: "glass", label: "Glass" },
                      ]}
                      onchange={setImmersiveBackdropBlurStyle}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow label="Immersive Backdrop resolution" description={null}>
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="Immersive Backdrop resolution"
                      value={["16", "32", "64", "128", "256", "source"].includes(
                        $appSettings.playback.immersiveBackdropResolution,
                      )
                        ? $appSettings.playback.immersiveBackdropResolution
                        : "64"}
                      options={[
                        { value: "16", label: "16" },
                        { value: "32", label: "32" },
                        { value: "64", label: "64" },
                        { value: "128", label: "128" },
                        { value: "256", label: "256" },
                        { value: "source", label: "Source" },
                      ]}
                      onchange={setImmersiveBackdropResolution}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow label="Immersive Backdrop frame rate" description={null}>
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="Immersive Backdrop frame rate"
                      value={["4", "8", "16", "30", "source"].includes(
                        $appSettings.playback.immersiveBackdropFrameRate,
                      )
                        ? $appSettings.playback.immersiveBackdropFrameRate
                        : "30"}
                      options={[
                        { value: "4", label: "4" },
                        { value: "8", label: "8" },
                        { value: "16", label: "16" },
                        { value: "30", label: "30" },
                        { value: "source", label: "Source" },
                      ]}
                      onchange={setImmersiveBackdropFrameRate}
                    />
                  {/snippet}
                </SettingRow>
              </SettingGroup>
            </div>
          {:else if tab === "about"}
            <div class="scrub-groups flex flex-col gap-5">
              <SettingGroup id="sec-about" label="MoLow" icon={Info}>
                <SettingRow id="set-version" label="Version" description={versionInfo?.version ?? "Loading…"}>
                  {#snippet control()}
                    {#if commitUrl}
                      <Button label={versionLabel} onclick={() => void Browser.OpenURL(commitUrl)} />
                    {:else}
                      <span class="text-sm text-fg">{versionLabel}</span>
                    {/if}
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Nightly updates"
                  description={updateDescription}
                  descriptionTone={updateFailed ? "danger" : "muted"}
                >
                  {#snippet control()}
                    {#if !updateStatus}
                      <span class="text-sm text-muted">Loading…</span>
                    {:else if !updateStatus.enabled}
                      <span class="text-sm text-muted">Unavailable</span>
                    {:else if updateDownloading}
                      <Button label="Downloading" disabled onclick={() => {}} />
                    {:else if updateStatus.state === "ready" && !updateStatus.error}
                      {#if updateStatus.installMethod}
                        <Button label="Install & restart" busyLabel="Installing" onclick={restartNow} />
                      {:else}
                        <Button label="Restart & apply" busyLabel="Restarting" onclick={restartNow} />
                      {/if}
                    {:else if updateStatus.state === "available"}
                      <div class="flex gap-2">
                        <Button label="Download update" busyLabel="Downloading" onclick={installNow} />
                        <Button label="Skip this version" onclick={skipNow} />
                      </div>
                    {:else if updateFailed && updateStatus.availableVersion}
                      <div class="flex gap-2">
                        <Button label="Retry download" busyLabel="Downloading" onclick={installNow} />
                        <Button label="Check now" busyLabel="Checking" onclick={checkNow} />
                      </div>
                    {:else}
                      <Button label="Check now" busyLabel="Checking" onclick={checkNow} />
                    {/if}
                  {/snippet}
                </SettingRow>

                {#if updateDownloading}
                  <div class="px-4 py-2.5">
                    <div class="flex items-center justify-between gap-2 text-[11px]">
                      <span class="truncate text-muted">
                        {$updateProgress?.stage === "simple-ui"
                          ? "Downloading Simple UI…"
                          : "Downloading update…"}
                        {#if updatePercent !== null}
                          <span class="ml-1 tabular-nums text-fg">{updatePercent}%</span>
                        {/if}
                      </span>
                      <span class="shrink-0 tabular-nums text-fg">
                        {formatUpdateDownloaded(
                          $updateProgress?.written ?? 0,
                          $updateProgress?.total ?? 0,
                        )}
                        <span class="mx-1 text-muted">·</span>
                        {formatUpdateSpeed($updateProgress?.bytesPerSec ?? 0)}
                      </span>
                    </div>
                    <div class="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-track">
                      {#if updatePercent !== null}
                        <span
                          class="block h-full rounded-full bg-accent transition-[width] duration-120 ease-out motion-reduce:transition-none"
                          style="width: {updatePercent}%"
                        ></span>
                      {:else}
                        <span class="update-progress-indeterminate block h-full w-1/3 rounded-full bg-accent"></span>
                      {/if}
                    </div>
                  </div>
                {/if}

                {#if updateFailed}
                  <div class="px-4 py-2.5 text-[11px] leading-relaxed text-muted">
                    <p class="font-semibold text-fg">Having trouble? Here is how to update it manually:</p>
                    {#if updateStatus?.platform === "windows"}
                      <p class="mt-1.5">
                        Go to
                        <button
                          type="button"
                          class="cursor-pointer font-medium text-accent underline underline-offset-2 hover:opacity-85"
                          onclick={() => void Browser.OpenURL(manualReleaseUrl)}
                        >
                          GitHub Releases
                        </button>, download
                        <code class="rounded bg-surface px-1 py-0.5 font-mono text-[10.5px] text-fg">{manualWindowsInstallerName}</code>,
                        and run it to update automatically.
                      </p>
                    {:else if updateStatus?.platform === "linux"}
                      <p class="mt-1.5">
                        Go to
                        <button
                          type="button"
                          class="cursor-pointer font-medium text-accent underline underline-offset-2 hover:opacity-85"
                          onclick={() => void Browser.OpenURL(manualReleaseUrl)}
                        >
                          GitHub Releases
                        </button>
                        and download the package below, then install it with your package manager:
                      </p>
                      <ul class="mt-1.5 flex flex-col gap-1">
                        {#each manualLinuxPkgs as pkg (pkg.ext)}
                          <li class="flex flex-wrap items-center gap-1.5">
                            <span class="font-medium text-fg">{pkg.label}:</span>
                            <code class="rounded bg-surface px-1 py-0.5 font-mono text-[10.5px] text-fg">{pkg.filename}</code>
                            <span>then run</span>
                            <code class="rounded bg-surface px-1 py-0.5 font-mono text-[10.5px] text-fg">{pkg.command}</code>
                          </li>
                        {/each}
                      </ul>
                    {:else}
                      <p class="mt-1.5">
                        Go to
                        <button
                          type="button"
                          class="cursor-pointer font-medium text-accent underline underline-offset-2 hover:opacity-85"
                          onclick={() => void Browser.OpenURL(manualReleaseUrl)}
                        >
                          GitHub Releases
                        </button>
                        and download the latest build manually.
                      </p>
                    {/if}
                  </div>
                {/if}

                <SettingRow
                  label="Check for updates on startup"
                  description="Look for a new nightly build when MoLow starts. Nothing downloads until you press Download update."
                >
                  {#snippet control()}
                    <Switch
                      checked={checkForUpdates}
                      label="Check for updates on startup"
                      onchange={setCheckForUpdates}
                    />
                  {/snippet}
                </SettingRow>
              </SettingGroup>

              {#if import.meta.env.DEV}
                <SettingGroup id="sec-about-dev" label="Dev testing" icon={Flask}>
                  <SettingRow label="Homepage empty state" description={null}>
                    {#snippet control()}
                      <div class="flex max-w-[380px] flex-wrap justify-end gap-1.5">
                        <Button
                          label={devEmptyHome ? "Exit app empty state" : "Test app empty state"}
                          onclick={() => ontoggleDevEmptyHome?.()}
                        />
                      </div>
                    {/snippet}
                  </SettingRow>

                  <SettingRow label="Download edge cases" description={null}>
                    {#snippet control()}
                      <div class="flex max-w-[380px] flex-wrap justify-end gap-1.5">
                        <Button
                          label="Test there is update"
                          busyLabel="Running"
                          disabled={devSimulating}
                          onclick={() => simulateUpdate("update-available")}
                        />
                        <Button
                          label="Test successful download"
                          busyLabel="Running"
                          disabled={devSimulating}
                          onclick={() => simulateUpdate("successful-download")}
                        />
                        <Button
                          label="Test failed download"
                          busyLabel="Running"
                          disabled={devSimulating}
                          onclick={() => simulateUpdate("failed-download")}
                        />
                        <Button
                          label="Test slow internet & fail"
                          busyLabel="Running"
                          disabled={devSimulating}
                          onclick={() => simulateUpdate("slow-fail")}
                        />
                        <Button
                          label="Test slow CDN & timeout"
                          busyLabel="Running"
                          disabled={devSimulating}
                          onclick={() => simulateUpdate("slow-timeout")}
                        />
                      </div>
                    {/snippet}
                  </SettingRow>

                  <SettingRow label="Manual update tutorial" description={null}>
                    {#snippet control()}
                      <div class="flex max-w-[380px] flex-wrap justify-end gap-1.5">
                        <Button
                          label="Test failed Windows"
                          disabled={devSimulating}
                          onclick={() => simulateUpdate("failed-windows")}
                        />
                        <Button
                          label="Test failed Ubuntu"
                          disabled={devSimulating}
                          onclick={() => simulateUpdate("failed-ubuntu")}
                        />
                        <Button
                          label="Test failed Fedora"
                          disabled={devSimulating}
                          onclick={() => simulateUpdate("failed-fedora")}
                        />
                        <Button
                          label="Test failed Arch"
                          disabled={devSimulating}
                          onclick={() => simulateUpdate("failed-arch")}
                        />
                      </div>
                    {/snippet}
                  </SettingRow>
                </SettingGroup>
              {/if}
            </div>
          {/if}
          </div>
          </div>
          <ScrollBar
            target={scrollEl ?? undefined}
            controlsId="settings-panel-body"
            label="Settings scroll"
            contentKey={tab}
          />
        </div>
      </div>
    </div>
  </div>
{/if}

<style>
  .settings-backdrop {
    transition: background-color 180ms var(--ease-panel);
  }

/* the difference of this panel having +1 level on font weight is intentional, do not
correct" .*/
  .settings-panel {
    font-weight: 500;
    transition:
      background-color 250ms var(--ease-panel),
      border-color 250ms var(--ease-panel);
  }

  .settings-panel :global(.font-medium) {
    font-weight: 600;
  }

  .settings-panel :global(.font-semibold) {
    font-weight: 700;
  }

  .settings-panel .scrub-chrome,
  .settings-panel :global(.scrub-group),
  .settings-panel :global(.scrub-group-head),
  .settings-panel :global(.scrub-card),
  .settings-panel :global(.scrub-group > p),
  .settings-panel :global(.scrub-rows > *),
  .settings-panel :global(.scrub-grid > *) {
    transition:
      opacity 180ms var(--ease-panel),
      border-color 180ms var(--ease-panel),
      background-color 180ms var(--ease-panel);
  }

  .settings-panel.scrubbing .scrub-chrome {
    opacity: 0;
    pointer-events: none;
  }

  .settings-panel.scrubbing #settings-panel-body {
    scrollbar-color: transparent transparent;
  }

  .settings-panel.scrubbing #settings-panel-body::-webkit-scrollbar-thumb {
    background-color: transparent;
  }

  .settings-panel.scrubbing :global(.scrub-card) {
    overflow: visible;
    border-color: transparent;
    background-color: transparent;
  }

  .settings-panel.scrubbing :global(.scrub-groups > *),
  .settings-panel.scrubbing :global(.scrub-rows > *) {
    border-color: transparent;
  }

  .settings-panel.scrubbing :global(.scrub-group:not(:has([data-scrub-keep]))),
  .settings-panel.scrubbing :global(.scrub-group:has([data-scrub-keep]) > .scrub-group-head),
  .settings-panel.scrubbing :global(.scrub-group:has([data-scrub-keep]) > p),
  .settings-panel.scrubbing :global(.scrub-rows > :not([data-scrub-keep]):not(:has([data-scrub-keep]))),
  .settings-panel.scrubbing :global(.scrub-grid > :not([data-scrub-keep])) {
    opacity: 0;
    pointer-events: none;
  }

  /* Keep the floating row readable over album art without shifting the range input. */
  .settings-panel :global([data-scrub-keep]) {
    position: relative;
    isolation: isolate;
  }

  .settings-panel :global([data-scrub-keep]::before) {
    content: "";
    position: absolute;
    inset: -2px -8px;
    z-index: -1;
    border-radius: var(--radius-md);
    background-color: color-mix(in srgb, var(--color-surface) 92%, transparent);
    border: 1px solid var(--color-line);
    box-shadow: 0 4px 12px hsl(0 0% 0% / 0.35);
    pointer-events: none;
    animation: scrub-pill-in 180ms var(--ease-panel) both;
  }

  .settings-panel :global(.scrub-grid > [data-scrub-keep]::before) {
    inset: -6px -8px;
  }

  @keyframes scrub-pill-in {
    from {
      opacity: 0;
    }
    to {
      opacity: 1;
    }
  }

  .settings-panel :global([data-search-hit="true"]) {
    animation: search-hit-blink 500ms ease-in-out 4;
  }

  .settings-panel :global(.scrub-rows > :first-child[data-search-hit="true"]),
  .settings-panel :global(.scrub-rows > :first-child > [data-search-hit="true"]) {
    border-top-left-radius: calc(var(--radius-xl) - 1px);
    border-top-right-radius: calc(var(--radius-xl) - 1px);
  }

  .settings-panel :global(.scrub-rows > :last-child[data-search-hit="true"]),
  .settings-panel :global(.scrub-rows > :last-child > [data-search-hit="true"]) {
    border-bottom-left-radius: calc(var(--radius-xl) - 1px);
    border-bottom-right-radius: calc(var(--radius-xl) - 1px);
  }

  .update-progress-indeterminate {
    animation: update-progress-sweep 1.2s ease-in-out infinite;
  }

  @keyframes update-progress-sweep {
    from {
      transform: translateX(-100%);
    }
    to {
      transform: translateX(300%);
    }
  }

  @keyframes search-hit-blink {
    0%,
    100% {
      box-shadow: inset 0 0 0 2px transparent;
      background-color: transparent;
    }
    40%,
    60% {
      box-shadow:
        inset 0 0 0 2.5px var(--color-accent),
        inset 0 0 14px color-mix(in srgb, var(--color-accent) 22%, transparent);
      background-color: color-mix(in srgb, var(--color-accent) 10%, transparent);
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .settings-backdrop,
    .settings-panel,
    .settings-panel .scrub-chrome,
    .settings-panel :global(.scrub-group),
    .settings-panel :global(.scrub-group-head),
    .settings-panel :global(.scrub-card),
    .settings-panel :global(.scrub-group > p),
    .settings-panel :global(.scrub-rows > *),
    .settings-panel :global(.scrub-grid > *) {
      transition: none;
    }

    .settings-panel :global([data-search-hit="true"]) {
      animation: none;
      box-shadow: inset 0 0 0 2.5px var(--color-accent);
      background-color: color-mix(in srgb, var(--color-accent) 10%, transparent);
    }

    .settings-panel :global([data-scrub-keep]::before),
    .update-progress-indeterminate {
      animation: none;
    }
  }
</style>
