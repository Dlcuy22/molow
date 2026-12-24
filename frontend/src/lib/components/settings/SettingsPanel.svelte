<script lang="ts">
  import { appSettings, commands, discordStatus, overlaySupported, spectrumConfig, spectrumSchema } from "../../store";
  import { get } from "svelte/store";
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
  import { clearToast, showToast, toasts } from "../../toast";
  import { showOverlayToast } from "../../overlay";
  import Check from "phosphor-svelte/lib/Check";
  import WarningCircle from "phosphor-svelte/lib/WarningCircle";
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
  import { clearLyricsProbeCache, resolveLyricsProviderPreset } from "../../library";
  import { visualizerBars } from "../../visualizer";
  import DiscordCard from "../DiscordCard.svelte";
  import ScrollBar from "../../ui/ScrollBar.svelte";
  import Switch from "./Switch.svelte";
  import Slider from "./Slider.svelte";
  import Picker from "./Picker.svelte";
  import SettingGroup from "./SettingGroup.svelte";
  import SettingRow from "./SettingRow.svelte";
  import TextField from "./TextField.svelte";
  import Button from "./Button.svelte";

  // The settings panel: a modal overlay opened with Ctrl+I, with a tab per
  // category. livePreview enables the slider scrub fade-out when the album
  // player is open behind the panel.
  let {
    open,
    livePreview = false,
    initialTab = "general",
    onclose,
    onaddlibrary,
  }: {
    open: boolean;
    livePreview?: boolean;
    initialTab?: Tab;
    onclose: () => void;
    onaddlibrary?: (kind?: "local" | "ytm") => void;
  } = $props();

  type Tab = "general" | "playback" | "integration" | "stream" | "about";
  let tab = $state<Tab>("general");
  let scrollEl = $state<HTMLDivElement | null>(null);
  let panelEl = $state<HTMLDivElement | null>(null);

  const crossfade = $derived($appSettings.playback.crossfade);
  // The visualizer switch reads the persisted flag, not the live pump's flag,
  // so the two cannot disagree after a reload: the pump is rebuilt from this
  // value on startup.
  const visualizerOn = $derived($appSettings.general.visualizerEnabled);
  // Off is not a stored style: the panel shows Off when the switch is off, and
  // the chosen layout stays ready for the next turn-on, including the v key.
  const visualizerStyle = $derived($appSettings.general.visualizerStyle ?? "minimal");
  const visualizerStyleValue = $derived(visualizerOn ? visualizerStyle : "off");
  const dynamicScale = $derived(($spectrumConfig.scale ?? "dynamic") !== "fixed");
  const logFile = $derived($appSettings.general.logFile);

  // The Discord status line and toggle read the store the same way the panel
  // read them when they lived in the main window's right column.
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
    if (open && tab === "integration") {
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
      return "Signed out. Cached library kept locally.";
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

  // spectrumValue reads one visualizer knob. The panel is built from the schema
  // the engine reports, so a new knob is one Go entry and no frontend change.
  function spectrumValue(p: Param): number {
    const cfg = $spectrumConfig;
    if (p.key === "bars") return cfg.bars;
    if (p.key === "fft") return cfg.fft;
    if (p.key === "minHz") return cfg.minHz;
    if (p.key === "maxHz") return cfg.maxHz;
    if (p.key === "rate") return cfg.rate;

    return p.default;
  }

  // The spectrum setters are optimistic like the crossfade ones: the store
  // drives the control, and the engine confirms on the next snapshot tick.
  // These knobs cannot fail server-side (low cut tops out below high cut's
  // floor, and the transform size falls back to the default if it is not on
  // the list), so there is no rollback path to maintain.
  function setSpectrum(patch: Partial<SpectrumConfig>) {
    const next = { ...$spectrumConfig, ...patch };
    spectrumConfig.set(next);
    commands.configureSpectrum(next);
  }

  // onSpectrumParam writes one schema knob back. A knob the engine adds needs a
  // matching line here, the same as spectrumValue above.
  function onSpectrumParam(p: Param, value: number) {
    const patch: Partial<SpectrumConfig> = {};
    if (p.key === "bars") patch.bars = value;
    if (p.key === "fft") patch.fft = value;
    if (p.key === "minHz") patch.minHz = value;
    if (p.key === "maxHz") patch.maxHz = value;
    if (p.key === "rate") patch.rate = value;
    setSpectrum(patch);
  }

  // setVisualizerDelay persists the compensating delay in the document. Go
  // reads the delay from the document on every runner rebuild and the save
  // reconfigures the spectrum (the same path the crossfade uses), so no second
  // call is needed; the shape payload does not carry the field, so the knob
  // cannot be erased by echoing the shape back.
  function setVisualizerDelay(ms: number) {
    commands.setAppSettings({
      ...$appSettings,
      general: { ...$appSettings.general, visualizerDelayMs: ms },
    });
  }

  // The log file rows persist in the document; the backend arms or disarms
  // the sink on the save path, so no second call is needed. An empty location
  // keeps the default molow.log in the config folder.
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

  // browseLogFileFolder opens the native picker and stores the choice with
  // the default file name; a custom name is typed instead. Cancelling
  // changes nothing.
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

  // The level moves the console and the log file together on the save path,
  // so a Debug choice reads like a MOLOW_DEBUG run without the env.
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

  // The clear empties the file in place, so it never goes away. The freed
  // size answers like the lyrics cache clear does. Each press is its own
  // answer, so it gets its own card.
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

  // Reset to the default tab each time the panel opens, so it does not reopen
  // on a tab the user left it on.
  let wasOpen = false;
  $effect(() => {
    if (open && !wasOpen) {
      tab = initialTab;
      panelEl?.focus();
    }
    wasOpen = open;
  });

  // setCrossfade writes the whole settings document back with one field
  // changed. The panel holds no draft state: the store is the one place a
  // setting lives, and the Go side persists what it is given.
  function setCrossfade(patch: Partial<CrossfadeSettings>) {
    commands.setAppSettings({
      ...$appSettings,
      playback: {
        ...$appSettings.playback,
        crossfade: { ...$appSettings.playback.crossfade, ...patch },
      },
    });
  }

  // setPlayPauseStyle writes which play/pause control the dock draws: the
  // inverted disc it shipped with, or the album player's bare glyph.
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

  // setLyrics updates one field of the lyric-provider group: a toggle, the
  // save location, or the YouTube Music cache folder.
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

  // browseLyricsFolder opens the native picker and stores the choice.
  // Cancelling changes nothing.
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

  // The result goes to a toast, so the row description stays fixed. Each press
  // is its own answer, so it gets its own card.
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
      cacheUsage = `${mb(usage?.automatic)} MB automatic · ${mb(usage?.downloaded)} MB Downloaded`;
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
      if (updateStatus?.state === "ready") {
        const card = get(toasts).find((t) => t.key === "app-update");
        if (card) {
          clearToast(card.id);
        }
      }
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
      return `Last attempt failed: ${updateStatus.error}`;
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
        return "The last update attempt failed.";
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
  const petitLyricsOn = $derived(providers.petitlyrics ?? true);
  const providerPreset = $derived(resolveLyricsProviderPreset($appSettings.playback.lyrics));
  const switchSelectAction = $derived(
    $appSettings.playback.lyrics.switchSelectAction === "promote" ? "promote" : "select",
  );
  const petitLyricsDelayMs = $derived($appSettings.playback.lyrics.petitLyricsDelayMs ?? 0);
  const saveLocation = $derived($appSettings.playback.lyrics.saveLocation);
  const lyricsFolder = $derived($appSettings.playback.lyrics.folder);
  const autoRomanization = $derived($appSettings.playback.lyrics.autoRomanization);
  const romanizationLanguage = $derived($appSettings.playback.lyrics.romanizationLanguage);
  const autoSpacing = $derived($appSettings.playback.lyrics.autoSpacing);
  const wordSweep = $derived($appSettings.playback.lyrics.wordSweep);
  const karaokeStyle = $derived(
    $appSettings.playback.lyrics.karaokeStyle === "quality" ? "quality" : "performance",
  );
  const translationLanguage = $derived(
    $appSettings.playback.lyrics.translationLanguage || "en",
  );
  const translationProvider = $derived(
    $appSettings.playback.lyrics.translationProvider || "auto",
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

  // setVisualizerStyle persists the chosen layout and pokes the running pump
  // at once. Off is the same switch the v key flips, and the layout is kept so
  // turning the visualizer back on restores it. The point count follows the
  // layout, so switching to full fills the wider sheet.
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

  // Live-preview scrub: grabbing a lyric or visualizer slider fades out the
  // rest of the settings window so the user can see the live effect underneath.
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
      // The panel sits over the album player, which also closes on Escape.
      // Stopping here keeps the press from reaching that handler.
      e.stopPropagation();
      onclose();
    }
  }
</script>

{#if open}
  <!-- The gutter grows with the window: a narrow window keeps a tight margin,
       a wide one gives the panel room to sit in. All of it is padding on this
       flex container, so the panel's max-h-full counts the gutter and can never
       overflow the viewport. -->
  <div
    class="settings-backdrop fixed inset-0 z-50 flex justify-center px-[clamp(0.75rem,2vw,1.5rem)] pb-[clamp(0.75rem,2vw,1.5rem)] pt-[clamp(1rem,6vh,3.5rem)] {scrubbing ? 'bg-black/0' : 'bg-black/50'}"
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
      class="settings-panel flex max-h-full w-full max-w-[clamp(28rem,56vw,52rem)] flex-col overflow-hidden border {scrubbing ? 'scrubbing border-transparent bg-transparent' : 'border-line bg-surface'}"
      role="dialog"
      aria-modal="true"
      aria-label="Settings"
      tabindex="-1"
      onkeydown={onKeydown}
    >
      <!-- Tabs across the top -->
      <div
        class="scrub-chrome flex shrink-0 items-center gap-1 border-b border-line px-[clamp(0.5rem,1.6vw,1.25rem)] py-[clamp(0.375rem,1vh,0.75rem)]"
        role="tablist"
        aria-label="Settings categories"
      >
        {#each [["general", "General"], ["playback", "Playback"], ["integration", "Integration"], ["stream", "Stream"], ["about", "About"]] as const as [id, label] (id)}
          <button
            class="rounded-[4px] px-2.5 py-1 text-xs transition-colors"
            class:bg-selected={tab === id}
            class:text-fg={tab === id}
            class:text-muted={tab !== id}
            role="tab"
            aria-selected={tab === id}
            aria-controls="settings-panel-body"
            onclick={() => (tab = id)}
          >
            {label}
          </button>
        {/each}
      </div>

      <div class="relative flex min-h-0 flex-1 flex-col">
      <div
        id="settings-panel-body"
        bind:this={scrollEl}
        class="scroll-none min-h-0 flex-1 overflow-y-auto px-[clamp(0.5rem,1.6vw,1.25rem)] py-[clamp(0.5rem,1.2vh,1rem)]"
        role="tabpanel"
      >
        {#if tab === "playback"}
          <div class="scrub-groups divide-y divide-line">
            <SettingGroup label="Crossfade" description={null}>
              <!-- One feature's rows: the switch, the length it runs for, and
                   the case it leaves alone. -->
              <div class="divide-y divide-line">
                <SettingRow
                  label="Crossfade"
                  description="Fade the end of a track into the start of the next."
                >
                  {#snippet control()}
                    <Switch
                      checked={crossfade.enabled}
                      label="Crossfade"
                      onchange={(enabled) => setCrossfade({ enabled })}
                    />
                  {/snippet}
                </SettingRow>

                <div class="py-2.5" class:opacity-40={!crossfade.enabled}>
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
                  description="Leave tracks from the same album unblended"
                >
                  {#snippet control()}
                    <Switch
                      checked={crossfade.skipSameAlbum}
                      label="Skip for consecutive album tracks"
                      onchange={(skipSameAlbum) => setCrossfade({ skipSameAlbum })}
                    />
                  {/snippet}
                </SettingRow>
              </div>
            </SettingGroup>

            <SettingGroup label="Controls" description={null}>
              <!-- How the main control is drawn. Repeat lives on the dock's own
                   button and the l/L keys, so the panel does not repeat it. -->
              <div class="divide-y divide-line">
                <SettingRow
                  label="Play/Pause control style"
                  description={null}
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      value={$appSettings.playback.playPauseStyle}
                      options={[
                        { value: "default", label: "Default" },
                        { value: "simple", label: "Simple" },
                      ]}
                      onchange={(v) => setPlayPauseStyle(v)}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Dock Style"
                  description={null}
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="Dock Style"
                      value={$appSettings.playback.dockStyle ?? "large"}
                      options={[
                        { value: "large", label: "Large" },
                        { value: "slim", label: "Slim" },
                      ]}
                      onchange={(v) => setDockStyle(v)}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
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
                      onchange={(v) => setDockProgressAnimation(v)}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow label="Volume step" description={null}>
                  {#snippet control()}
                    <div class="w-48 self-center">
                      <Slider
                        label={null}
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
                      onchange={(on) => setVolumeStepAcceleration(on)}
                    />
                  {/snippet}
                </SettingRow>

                {#if volumeStepAcceleration}
                  <SettingRow label="Accel ramp" description={null}>
                    {#snippet control()}
                      <div class="w-48 self-center">
                        <Slider
                          label={null}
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
              </div>
            </SettingGroup>

            <SettingGroup label="Fullscreen player" description={null}>
              <div class="divide-y divide-line">
                <SettingRow
                  label="Player behaviour when there's no lyric"
                  description={null}
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      value={$appSettings.playback.noLyricsBehaviour}
                      options={[
                        { value: "stay", label: "Stay in place" },
                        { value: "center", label: "Center" },
                      ]}
                      onchange={(v) => setNoLyricsBehaviour(v)}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Player tools visibility"
                  description={null}
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="Player tools visibility"
                      value={playerToolsVisibility}
                      options={[
                        { value: "stay", label: "Stay in place" },
                        { value: "hover", label: "Appear on hover" },
                      ]}
                      onchange={(v) => setPlayerToolsVisibility(v)}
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
                      onchange={(v) => setVideoQuality(v)}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Draw bars on top of cover in queue"
                  description={null}
                >
                  {#snippet control()}
                    <Switch
                      checked={queueCoverBars}
                      label="Draw bars on top of cover in queue"
                      onchange={(on) => setQueueCoverBars(on)}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Pause listening history"
                  description="Stops recording plays and importing YouTube Music history on this device."
                >
                  {#snippet control()}
                    <Switch
                      checked={$appSettings.playback.pauseListenHistory ?? false}
                      label="Pause listening history"
                      onchange={(on) => setPauseListenHistory(on)}
                    />
                  {/snippet}
                </SettingRow>

                <div class:opacity-40={!queueCoverBars}>
                  <SettingRow
                    label="Queue current playing bars accuracy"
                    description="Partial follows the audio only while the visualizer is on and animates randomly when off. Accurate always taps the audio stream."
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
                        onchange={(v) => setQueueCoverBarsAccuracy(v)}
                      />
                    {/snippet}
                  </SettingRow>
                </div>
              </div>
            </SettingGroup>

            <SettingGroup label="Effects" description={null}>
              <div class="divide-y divide-line">
                <SettingRow
                  label="Disable level meter in Effects window"
                  description={null}
                >
                  {#snippet control()}
                    <Switch
                      checked={$appSettings.playback.disableEffectsLevelMeter}
                      label="Disable level meter in Effects window"
                      onchange={(on) => setDisableEffectsLevelMeter(on)}
                    />
                  {/snippet}
                </SettingRow>
              </div>
            </SettingGroup>

            <SettingGroup label="Lyrics" description={null}>
              <!-- Where a sheet comes from, and where the app keeps what it
                   fetched: the providers first, then storage. -->
              <div class="scrub-rows divide-y divide-line">
                <SettingRow
                  label="Lyrics provider preset"
                  description={null}
                >
                  {#snippet control()}
                    <div class="max-w-[300px]">
                      <Picker
                        label={null}
                        ariaLabel="Lyrics provider preset"
                        value={providerPreset}
                        options={[
                          { value: "wide", label: "Widest coverange but timings can be off" },
                          { value: "balanced", label: "Better quality and timings but lower coverange" },
                          { value: "quality", label: "Good quality with lowest coverage" },
                          ...(providerPreset === "custom" ? [{ value: "custom", label: "Custom" }] : []),
                        ]}
                        onchange={(v) => selectProviderPreset(v)}
                      />
                    </div>
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="When you select a provider in switch lyrics"
                  description={null}
                >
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

                <SettingRow
                  label="Unison"
                  description="Syllable-synced, multi-agent"
                >
                  {#snippet control()}
                    <Switch checked={providers.unison ?? true} label="Unison" onchange={(on) => toggleProvider("unison", on)} />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="BetterLyrics"
                  description="Word or line timing from a YouTube-anchored search."
                >
                  {#snippet control()}
                    <Switch checked={providers.betterlyrics ?? true} label="BetterLyrics" onchange={(on) => toggleProvider("betterlyrics", on)} />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="LyricsPlus"
                  description="Word or line synced"
                >
                  {#snippet control()}
                    <Switch checked={providers.lyricsplus ?? true} label="LyricsPlus" onchange={(on) => toggleProvider("lyricsplus", on)} />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="PetitLyrics"
                  description="Word-synced"
                >
                  {#snippet control()}
                    <Switch checked={petitLyricsOn} label="PetitLyrics" onchange={(on) => toggleProvider("petitlyrics", on)} />
                  {/snippet}
                </SettingRow>

                <div
                  class:opacity-40={!petitLyricsOn}
                  data-scrub-keep={scrubTarget === "petitlyrics-delay" ? "" : undefined}
                >
                  <SettingRow
                    label="PetitLyrics delay"
                    description="Adjust if the lyric is late vice versa"
                  >
                    {#snippet control()}
                      <div class="w-48 self-center">
                        <Slider
                          label="Delay"
                          value={petitLyricsDelayMs}
                          min={-10000}
                          max={10000}
                          step={50}
                          unit="ms"
                          disabled={!petitLyricsOn}
                          format={formatLyricDelay}
                          onchange={(ms) => setLyrics({ petitLyricsDelayMs: ms })}
                          onscrubstart={() => startScrub("petitlyrics-delay")}
                          onscrubend={() => endScrub("petitlyrics-delay")}
                        />
                      </div>
                    {/snippet}
                  </SettingRow>
                </div>

                <SettingRow
                  label="KuGou"
                  description="Line-synced"
                >
                  {#snippet control()}
                    <Switch checked={providers.kugou ?? true} label="KuGou" onchange={(on) => toggleProvider("kugou", on)} />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="LrcLib"
                  description="Line-synced"
                >
                  {#snippet control()}
                    <Switch checked={providers.lrclib ?? true} label="LrcLib" onchange={(on) => toggleProvider("lrclib", on)} />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Native"
                  description="Lyrics returned by source like YTM and Navidrome"
                >
                  {#snippet control()}
                    <Switch checked={providers.native ?? true} label="Native" onchange={(on) => toggleProvider("native", on)} />
                  {/snippet}
                </SettingRow>

                <SettingRow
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
                  description="Where streamed tracks cache their lyric."
                >
                  {#snippet control()}
                    <div class="flex items-end gap-1.5">
                      <TextField
                        label={null}
                        ariaLabel="YouTube Music lyrics folder"
                        value={lyricsFolder}
                        placeholder="Default"
                        onchange={(v) => setLyrics({ folder: v })}
                      />
                      <Button label="Browse" onclick={browseLyricsFolder} />
                    </div>
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Clear lyrics cache"
                  description="Clear Fetched YouTube Music Lyric cache"
                >
                  {#snippet control()}
                    <Button label="Clear" busyLabel="Clearing" onclick={clearLyricsCache} />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Auto romanization"
                  description="Show romaji line under the lyric line"
                >
                  {#snippet control()}
                    <Switch
                      checked={autoRomanization}
                      label="Auto romanization"
                      onchange={(on) => setLyrics({ autoRomanization: on })}
                    />
                  {/snippet}
                </SettingRow>

                <!-- JP is the only engine today; more options land here later. -->
                <div class:opacity-40={!autoRomanization}>
                  <SettingRow label="Language" description={null}>
                    {#snippet control()}
                      <Picker
                        label={null}
                        ariaLabel="Romanization language"
                        value={romanizationLanguage}
                        disabled={!autoRomanization}
                        options={[{ value: "jp", label: "JP" }]}
                        onchange={(v) => setLyrics({ romanizationLanguage: v })}
                      />
                    {/snippet}
                  </SettingRow>
                </div>

                <div class:opacity-40={!autoRomanization}>
                  <SettingRow
                    label="Auto spacing"
                    description="Separate words with a space, so a line reads like prose."
                  >
                    {#snippet control()}
                      <Switch
                        checked={autoSpacing}
                        label="Auto spacing"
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
                  label="Karaoke style"
                  description="Performance fades words by opacity, Quality sweeps a left-to-right gradient across each word."
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="Karaoke style"
                      value={karaokeStyle}
                      options={[
                        { value: "performance", label: "Performance" },
                        { value: "quality", label: "Quality" },
                      ]}
                      onchange={(v) => setLyrics({ karaokeStyle: v })}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Translation language"
                  description="Target language for translated lyrics"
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
              </div>
            </SettingGroup>

            <SettingGroup label="Experimental" description={null}>
              <div class="divide-y divide-line">
                <SettingRow label="Search MV for a Youtube Music track" description={null}>
                  {#snippet control()}
                    <Switch
                      checked={$appSettings.playback.searchMusicVideo ?? false}
                      label="Search MV for a Youtube Music track"
                      onchange={(on) => setSearchMusicVideo(on)}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Immersive theater MV"
                  description="Experimental feature, it's HEAVY and is GPU bound."
                >
                  {#snippet control()}
                    <Switch
                      checked={$appSettings.playback.immersiveTheaterMv ?? false}
                      label="Immersive theater mv"
                      onchange={(on) => setImmersiveTheaterMv(on)}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Immersive Backdrop blur style"
                  description="Glass version is HEAVIER than normal"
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
                      onchange={(v) => setImmersiveBackdropBlurStyle(v)}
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
                      onchange={(v) => setImmersiveBackdropResolution(v)}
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
                      onchange={(v) => setImmersiveBackdropFrameRate(v)}
                    />
                  {/snippet}
                </SettingRow>
              </div>
            </SettingGroup>
          </div>
        {:else if tab === "integration"}
          <div class="scrub-groups divide-y divide-line">
            <div>
              <SettingRow
                label="Discord Rich Presence"
                description={discordStatusLine}
              >
                {#snippet control()}
                  <Switch
                    checked={$discordStatus.enabled}
                    label="Discord Rich Presence"
                    onchange={toggleDiscord}
                  />
                {/snippet}
              </SettingRow>

              <div class="py-2.5">
                <DiscordCard />
              </div>
            </div>

            <SettingGroup label="Connected Libraries" description={null}>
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
                <div class="divide-y divide-line">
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
                </div>
                {#if onaddlibrary}
                  <div class="mt-2 flex justify-end">
                    <Button label="Add library" onclick={() => onaddlibrary?.("ytm")} />
                  </div>
                {/if}
              {/if}
            </SettingGroup>
          </div>
        {:else if tab === "stream"}
          <div class="scrub-groups divide-y divide-line">
            <SettingGroup label="Cache" description={null}>
              <div class="divide-y divide-line">
                <SettingRow
                  label="Track cache limit"
                  description={cacheUsage || "Limit automatic cache only."}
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
                  label="Clear automatic cache"
                  description="Keep Downloaded tracks and tracks currently playing."
                >
                  {#snippet control()}
                    <Button label="Clear" busyLabel="Clearing" onclick={clearTrackCache} />
                  {/snippet}
                </SettingRow>

                <SettingRow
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

                <SettingRow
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
                  label="Share plays with YouTube Music"
                  description="Reports plays to your signed-in account so they appear in its listening history."
                >
                  {#snippet control()}
                    <Switch
                      checked={$appSettings.playback.shareHistoryToYTM ?? false}
                      label="Share plays with YouTube Music"
                      onchange={(on) => setShareHistoryToYTM(on)}
                    />
                  {/snippet}
                </SettingRow>
              </div>
            </SettingGroup>
          </div>
        {:else if tab === "about"}
          <div class="scrub-groups divide-y divide-line">
            <SettingGroup label="MoLow" description={null}>
              <div class="divide-y divide-line">
                <SettingRow label="Version" description={versionInfo?.version ?? "Loading…"}>
                  {#snippet control()}
                    {#if commitUrl}
                      <Button label={versionLabel} onclick={() => void Browser.OpenURL(commitUrl)} />
                    {:else}
                      <span class="text-sm text-fg">{versionLabel}</span>
                    {/if}
                  {/snippet}
                </SettingRow>

                <SettingRow label="Nightly updates" description={updateDescription}>
                  {#snippet control()}
                    {#if !updateStatus}
                      <span class="text-sm text-muted">Loading…</span>
                    {:else if !updateStatus.enabled}
                      <span class="text-sm text-muted">Unavailable</span>
                    {:else if updateStatus.state === "ready"}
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
                    {:else if updateStatus.state === "downloading" || updateStatus.state === "verifying" || updateStatus.state === "installing"}
                      <Button label="Downloading" disabled onclick={() => {}} />
                    {:else}
                      <Button label="Check now" busyLabel="Checking" onclick={checkNow} />
                    {/if}
                  {/snippet}
                </SettingRow>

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
              </div>
            </SettingGroup>
          </div>
        {:else}
          <div class="scrub-groups divide-y divide-line">
            <SettingGroup label="Album player" description={null}>
              <div class="divide-y divide-line">
                <SettingRow
                  label="Background"
                  description="Choose between a two-stop colour gradient or a blurred cover backdrop."
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      ariaLabel="Album player background"
                      value={bgGenerator}
                      options={[
                        { value: "gradient", label: "Gradient" },
                        { value: "image", label: "Image" },
                      ]}
                      onchange={setBgGenerator}
                    />
                  {/snippet}
                </SettingRow>

                {#if bgGenerator === "image"}
                  <SettingRow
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
              </div>
            </SettingGroup>

            <SettingGroup label="Visualizer" description={null}>
              <!-- The rows keep their own labels and dividers inside the
                   group; the shell only names the block, so a later knob is
                   one more row here rather than a new section. -->
              <div class="scrub-rows divide-y divide-line">
                <SettingRow
                  label="Album player visualizer"
                  description="Album player's Visualizer width. Turn this off if you are having a performance issue."
                >
                  {#snippet control()}
                    <Picker
                      label={null}
                      value={visualizerStyleValue}
                      options={[
                        { value: "full", label: "Full" },
                        { value: "minimal", label: "Minimal" },
                        { value: "off", label: "Off" },
                      ]}
                      onchange={setVisualizerStyle}
                    />
                  {/snippet}
                </SettingRow>

                <div data-scrub-keep={scrubTarget === "visualizer-delay" ? "" : undefined}>
                  <SettingRow
                    label="Visualizer delay"
                    description="Adjust if the visualizer runs ahead of the beat vice versa"
                  >
                    {#snippet control()}
                      <div class="w-48 self-center">
                        <Slider
                          label="Delay"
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

                <div class="py-2.5">
                  <!-- The knobs dim together when the visualizer is off,
                       because none of them changes anything the user can see
                       while it is hidden. -->
                  <div
                    class="scrub-grid grid grid-cols-2 gap-x-4 gap-y-3"
                    class:opacity-40={!$spectrumConfig.enabled}
                  >
                    {#each $spectrumSchema as p (p.key)}
                      {@const scrubId = `visualizer:${p.key}`}
                      <div data-scrub-keep={scrubTarget === scrubId ? "" : undefined}>
                        {#if p.kind === "choice"}
                          <!-- A choice has no continuous range, so the set the
                               schema names is rendered instead of a slider over a
                               span it cannot take. -->
                          <Picker
                            label={p.label}
                            value={String(spectrumValue(p))}
                            disabled={!$spectrumConfig.enabled}
                            options={(p.choices ?? []).map((c) => ({ value: String(c), label: fftLabel(c) }))}
                            onchange={(v) => onSpectrumParam(p, Number(v))}
                          />
                        {:else if p.kind === "steps"}
                          <!-- Steps are deliberate non-uniform stops (the rate
                               dial: 30, 60, 120, 180), so the slider runs over
                               list indexes and the index picks the value the
                               engine gets. -->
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
              </div>
            </SettingGroup>

            {#if $overlaySupported}
              <SettingGroup label="Overlay" description={null}>
                <div class="divide-y divide-line">
                  <SettingRow
                    label="Now Playing Overlay"
                    description="Show the current and next track in the top-right corner of the active monitor. Press Ctrl+Alt+O to toggle."
                  >
                    {#snippet control()}
                      <Switch
                        checked={$appSettings.general.overlayEnabled ?? false}
                        label="Now Playing Overlay"
                        onchange={setOverlayEnabled}
                      />
                    {/snippet}
                  </SettingRow>

                  <div data-scrub-keep={scrubTarget === "overlay-opacity" ? "" : undefined}>
                    <SettingRow
                      label="Opacity"
                      description="Background opacity of the overlay card."
                    >
                      {#snippet control()}
                        <div class="w-48 self-center">
                          <Slider
                            label="Overlay opacity"
                            value={$appSettings.general.overlayOpacity ?? 20}
                            min={0}
                            max={100}
                            step={5}
                            unit="%"
                            format={(v) => `${v}%`}
                            onchange={setOverlayOpacity}
                            onscrubstart={() => startScrub("overlay-opacity")}
                            onscrubend={() => endScrub("overlay-opacity")}
                          />
                        </div>
                      {/snippet}
                    </SettingRow>
                  </div>
                </div>
              </SettingGroup>
            {/if}

            <SettingGroup label="Window" description={null}>
              <div class="divide-y divide-line">
                <SettingRow
                  label="When closing window"
                  description={null}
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
              </div>
            </SettingGroup>

            <SettingGroup label="Misc" description={null}>
              <div class="divide-y divide-line">
                <SettingRow
                  label="Enable log file"
                  description={null}
                >
                  {#snippet control()}
                    <Switch
                      checked={$appSettings.general.logFileEnabled}
                      label="Enable log file"
                      onchange={setLogFileEnabled}
                    />
                  {/snippet}
                </SettingRow>

                <SettingRow
                  label="Log level"
                  description={null}
                >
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
                    label="Log file location"
                    description="Where log file is written, Default is in app config"
                  >
                    {#snippet control()}
                      <div class="flex items-end gap-1.5">
                        <TextField
                          label={null}
                          ariaLabel="Log file location"
                          value={logFile}
                          placeholder="Default"
                          disabled={!$appSettings.general.logFileEnabled}
                          onchange={setLogFile}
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
                  label="Clear log file"
                  description="Empty the log file on disk"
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
              </div>
            </SettingGroup>

            <SettingGroup label="YouTube Music" description={null}>
              <div class="divide-y divide-line">
                <SettingRow
                  label="When choosing a track from YouTube Music"
                  description="Add to next leaves the current track playing; Play immediately skips to it while keeping the queue; Clear queue and play replaces the queue."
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
              </div>
            </SettingGroup>
          </div>
        {/if}
      </div>
      <ScrollBar
        target={scrollEl ?? undefined}
        controlsId="settings-panel-body"
        label="Settings scroll"
        contentKey={tab}
      />
      </div>

      <div class="scrub-chrome flex shrink-0 items-center gap-3 border-t border-line px-[clamp(0.5rem,1.6vw,1.25rem)] py-[clamp(0.375rem,1vh,0.75rem)] text-[11px] text-muted">
        <span>Settings apply as you change them.</span>
        <span class="ml-auto"><kbd class="font-sans text-fg">Esc</kbd> to close</span>
      </div>
    </div>
  </div>
{/if}

<style>
  .settings-backdrop {
    transition: background-color 180ms var(--ease-panel);
  }

  .settings-panel {
    transition:
      background-color 180ms var(--ease-panel),
      border-color 180ms var(--ease-panel);
  }

  .settings-panel .scrub-chrome,
  .settings-panel :global(.scrub-group),
  .settings-panel :global(.scrub-group > p),
  .settings-panel :global(.scrub-group > .scrub-rule),
  .settings-panel :global(.scrub-rows > *),
  .settings-panel :global(.scrub-grid > *) {
    transition:
      opacity 180ms var(--ease-panel),
      border-color 180ms var(--ease-panel);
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

  .settings-panel.scrubbing :global(.scrub-groups > *),
  .settings-panel.scrubbing :global(.scrub-rows > *) {
    border-color: transparent;
  }

  .settings-panel.scrubbing :global(.scrub-group:not(:has([data-scrub-keep]))),
  .settings-panel.scrubbing :global(.scrub-group:has([data-scrub-keep]) > p),
  .settings-panel.scrubbing :global(.scrub-group:has([data-scrub-keep]) > .scrub-rule),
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

  @media (prefers-reduced-motion: reduce) {
    .settings-backdrop,
    .settings-panel,
    .settings-panel .scrub-chrome,
    .settings-panel :global(.scrub-group),
    .settings-panel :global(.scrub-group > p),
    .settings-panel :global(.scrub-group > .scrub-rule),
    .settings-panel :global(.scrub-rows > *),
    .settings-panel :global(.scrub-grid > *) {
      transition: none;
    }

    .settings-panel :global([data-scrub-keep]::before) {
      animation: none;
    }
  }
</style>
