// Store: the one place that talks to the Go service.
//
// The frontend never polls the engine. Go pushes a whole Snapshot on every
// accepted change, so this module owns exactly one subscription and derives
// everything the components render from that single value. A component reads
// `player` and calls a command; it never reaches across the bridge itself.

import { derived, get, writable } from "svelte/store";
import { Events } from "@wailsio/runtime";
import { PlayerService } from "../../bindings/github.com/dlcuy22/molow/backend";
import type {
  EffectChainInfo,
  EffectKindInfo,
  EffectParamInfo,
  EffectStageInfo,
  Options,
  PlaybackSnapshot,
  PresetImportResult,
  PreviewConfig,
  QueueRow,
  QueueSnapshot,
  Snapshot,
  SpectrumConfig,
  YTMResult,
  DiscordStatus,
  AppSettings,
  SessionState,
} from "../../bindings/github.com/dlcuy22/molow/backend/models";
import type { Param } from "../../bindings/github.com/dlcuy22/molow/internal/spectrum/models";
import type { EffectKind, EffectPreset, EffectStage } from "./effect-types";
import { toEffectKind, toEffectPreset, toEffectStage } from "./effect-adapter";
import { initVolume, syncVolumeFromServer } from "./volume";
import { visualizerBars } from "./visualizer";
import { showOverlayToast } from "./overlay";

// The event names mirror the Go constants. They are repeated here rather than
// imported because the generator does not emit string constants for register
// calls; the payload types below are the compile-time check that they match.
const EVENT_PLAYBACK = "molo:playback";
const EVENT_QUEUE = "molo:queue";
const EVENT_FRAME = "molo:spectrum";
const EVENT_EFFECT_METERS = "molo:effect-meters";
const EVENT_SETTINGS = "molo:settings";
const EVENT_WINDOW_MINIMIZED = "molo:window-minimized";
const EVENT_CONNECTION_FAILED = "molo:connection-failed";

/** Empty is the honest initial state: nothing is playing and nothing is queued. */
export const EMPTY: Snapshot = {
  state: "idle",
  path: "",
  title: "",
  artist: "",
  album: "",
  artistId: "",
  coverId: "",
  coverMime: "",
  codec: "",
  container: "",
  position: 0,
  duration: 0,
  volume: 1,
  queue: [],
  queueIdx: -1,
  shuffled: false,
  repeat: "off",
  decoder: "",
  decoderPref: "",
  backend: "",
  sampleRate: 48000,
  channels: 2,
  bitrateKbps: 0,
  error: "",
  preview: { active: false, path: "", position: 0, duration: 0, loop: false },
  upNext: [],
  autoMixDisabled: false,
  autoMixLoading: false,
  retrying: false,
  buffering: false,
  hasVideo: false,
  musicVideoId: "",
  seekLoading: false,
  seekTargetMs: 0,
  streamDownloadedBytes: 0,
  streamTotalBytes: 0,
};

export const player = writable<Snapshot>(EMPTY);

/** connectionFailed is set when resolve retries exhaust on a connectivity
 *  error. The modal host clears it on dismiss. */
export const connectionFailed = writable<boolean>(false);
export const options = writable<Options>({ codecs: [], backends: [], effects: [] });
export const spectrumConfig = writable<SpectrumConfig>({
  bars: 150,
  minHz: 20,
  maxHz: 20000,
  fft: 8192,
  scale: "dynamic",
  rate: 60,
  enabled: true,
});
export const spectrumSchema = writable<Param[]>([]);
export const simpleUISupported = writable<boolean>(false);
export const overlaySupported = writable<boolean>(false);

/** previewConfig is the preview window the Go side holds. The UI edits it
 *  through SetPreviewConfig and mirrors the accepted value here. */
export const previewConfig = writable<PreviewConfig>({
  startMs: 50000,
  lengthMs: 30000,
  loop: true,
});

/** cover is the current track's artwork URL on the Wails asset server, or ""
 *  when the track has none. */
export const cover = derived(player, ($p) =>
  $p.coverId !== "" ? `/art/${encodeURIComponent($p.coverId)}` : "",
);

// Non-HTTP webview origins (such as Linux WebKitGTK's wails://) cannot stream
// <video> through the custom scheme handler, so wait for VideoBaseURL() before
// issuing a media request.
const needsHttpVideoBase =
  typeof window !== "undefined" &&
  window.location.protocol !== "http:" &&
  window.location.protocol !== "https:";

/** videoBaseUrl is the loopback HTTP origin used when the webview's own custom
 *  scheme cannot stream media ("" for same-origin /video/, null while loading). */
export const videoBaseUrl = writable<string | null>(needsHttpVideoBase ? null : "");

/** discordStatus mirrors the Discord Rich Presence integration: whether it is
 *  on and whether the IPC socket is open. It is read on connect and refreshed
 *  after a toggle, so the settings panel can show a truthful state line. */
export const discordStatus = writable<DiscordStatus>({ enabled: false, connected: false });

/** appSettings is the persisted settings document the Ctrl+I panel edits. It is
 *  read once on connect and written back whole through SetAppSettings, so the
 *  store and the file always describe the same document. The default mirrors
 *  the Go side: crossfade off at the default duration, repeat off, visualizer
 *  on, Discord presence off. */
export const appSettings = writable<AppSettings>({
  version: 1,
  playback: {
    crossfade: { enabled: false, durationMs: 5000, skipSameAlbum: true },
    repeat: "off",
    playPauseStyle: "default",
    dockStyle: "large",
    dockProgressAnimation: "step",
    noLyricsBehaviour: "stay",
    playerToolsVisibility: "stay",
    showAudioQualityPill: false,
    queueCoverBars: true,
    queueCoverBarsAccuracy: "partial",
    disableEffectsLevelMeter: false,
    videoQuality: "480p",
    immersiveTheaterMv: false,
    immersiveBackdropBlurStyle: "normal",
    immersiveBackdropResolution: "64",
    immersiveBackdropFrameRate: "30",
    searchMusicVideo: false,
    volumeStepAcceleration: true,
    volumeStep: 5,
    volumeAccelRampMs: 1500,
    lyrics: {
      providerPreset: "balanced",
      switchSelectAction: "select",
      providers: { unison: true, betterlyrics: true, lyricsplus: true, petitlyrics: true, kugou: true, lrclib: true, native: true },
      lyricDelayMs: 0,
      saveLocation: "lyrics",
      folder: "",
      autoRomanization: false,
      romanizationLanguage: "jp",
      autoSpacing: false,
      wordSweep: "both",
      translationLanguage: "en",
      translationProvider: "auto",
    },
    pauseListenHistory: false,
    shareHistoryToYTM: false,
  },
  stream: { trackCacheMaxMb: 1024, downloadSizeUnit: "mb", searchYTMAnonymously: true },
  general: { bgGenerator: "image", bgShader: false, visualizerEnabled: true, visualizerStyle: "minimal", visualizerDelayMs: 25, logLevel: "info", logFileEnabled: false, logFile: "", ytmTrackAction: "play", closeAction: "tray", checkForUpdates: true, overlayEnabled: false, overlayOpacity: 20 },
  discord: { enabled: false },
});

/** sessionState is the machine-written document the settings panel never
 *  edits: the last audible volume and the sidebar's width. It is read once on
 *  connect and written through its own debounced calls, so a slider drag does
 *  not touch the settings file. The default mirrors the Go side. */
export const sessionState = writable<SessionState>({
  version: 1,
  volume: 1,
  sidebarWidth: 200,
  pins: [],
  searchHistory: {},
  defaultLibraryId: "",
  translateLyrics: false,
  autoMixDisabled: false,
  updateSkippedVersion: "",
  updateLastCheckedAt: "0001-01-01T00:00:00Z",
});

// The effect window is the same bundle as the main window, so it is told apart
// by the route rather than a second build.
export const isEffectWindow =
  typeof window !== "undefined" &&
  new URLSearchParams(window.location.search).get("window") === "effects";

/** effectChain is the chain the effect window renders. It is refreshed on the
 *  snapshot tick and after every editor command, so the panel and its meters
 *  track the engine without a second subscription. */
export const effectChain = writable<EffectStage[]>([]);

/** effectKinds is the catalogue the registry tab offers. It is static once
 *  loaded, so it is fetched once on connect. */
export const effectKinds = writable<EffectKind[]>([]);

/** appliedPresets caches the full preset object, with values for the dirty
 *  check, keyed by stage ID. The backend persists only the source and name
 *  beside the chain (see EffectStage.preset), so after a restart the panel
 *  resolves values from its loaded preset list. A stage that leaves the
 *  chain is pruned. */
export const appliedPresets = writable<Record<string, EffectPreset>>({});

/** pruneAppliedPresets drops labels for stages that are no longer in the chain. */
function pruneAppliedPresets(stageIDs: string[]) {
  const keep = new Set(stageIDs);
  appliedPresets.update((m) => {
    let changed = false;
    const next: Record<string, EffectPreset> = {};
    for (const [id, preset] of Object.entries(m)) {
      if (keep.has(id)) {
        next[id] = preset;
      } else {
        changed = true;
      }
    }

    return changed ? next : m;
  });
}

/** syncEffectChain reads the chain once and maps it into the frozen shape. */
async function syncEffectChain(): Promise<void> {
  try {
    const chain = await PlayerService.EffectChain();
    const stages = (chain.stages ?? []).map(toEffectStage);
    effectChain.set(stages);
    pruneAppliedPresets(stages.map((s) => s.id));
  } catch {
    // A read failure is not worth the error line; the next tick retries.
  }
}

/** ytmSearch memoises a settled query's results, so arrowing back through a
 *  half-typed query and returning does not spend a request. A failure is not
 *  cached, so a retry reaches the network. */
const ytmSearchCache = new Map<string, Promise<YTMResult[]>>();
const ytmSearchCacheMax = 32;

/** searchYTM runs a YouTube Music search. The caller owns the debounce; this is
 *  the deduplicated call underneath it. */
export function searchYTM(query: string): Promise<YTMResult[]> {
  const key = query.trim().toLowerCase();
  if (key === "") {
    return Promise.resolve([]);
  }
  const hit = ytmSearchCache.get(key);
  if (hit) {
    return hit;
  }

  const p = commands.searchYTM(query).then(
    (rows) => rows ?? [],
    (err) => {
      // Drop the failure so the next attempt is not served a rejection.
      ytmSearchCache.delete(key);
      throw err;
    },
  );
  if (ytmSearchCache.size >= ytmSearchCacheMax) {
    const oldest = ytmSearchCache.keys().next().value;
    if (oldest !== undefined) {
      ytmSearchCache.delete(oldest);
    }
  }
  ytmSearchCache.set(key, p);

  return p;
}

/** busy is true while a file or folder is being resolved, which is the one slow
 *  command: opening a dialog and walking a directory tree. */
export const busy = writable(false);

/** ready flips once the first snapshot has arrived, so the UI can tell "not yet
 *  loaded" apart from "nothing playing" (R-27). */
export const ready = writable(false);

/** windowMinimized mirrors the main window's native minimize state from Go. */
export const windowMinimized = writable(false);

/** EffectMetersInfo is the lean fast-tick payload: one stage's live meters. */
export interface EffectMetersInfo {
  id: string;
  meters: Record<string, number> | null;
}

/**
 * applyEffectMeters merges a fast-tick meter payload into the chain store
 * without touching schema or values. It only updates stages the payload names,
 * so a stage added between ticks keeps the meters it already had until the next
 * full snapshot. The panel's curve and readings read from here, which is what
 * lets the gain-reduction needle move at ~30 Hz instead of the 4 Hz snapshot.
 */
function applyEffectMeters(rows: EffectMetersInfo[]): void {
  if (rows.length === 0) {
    return;
  }
  const byId = new Map(rows.map((r) => [r.id, r.meters]));
  effectChain.update((stages) =>
    stages.map((s) => {
      const meters = byId.get(s.id);
      return meters === undefined ? s : { ...s, meters };
    }),
  );
}

// withLayoutBars returns the config unchanged when its point count already
// matches the layout, so a load that finds the shipped values configures
// nothing.
function withLayoutBars(cfg: SpectrumConfig, style: string | undefined): SpectrumConfig {
  const bars = visualizerBars(style);
  if (cfg.bars === bars) {
    return cfg;
  }

  return { ...cfg, bars };
}

const PLAY_SETTLE_MS = 2000;
let pendingToggles = 0;
let optimisticPlayState: "playing" | "paused" | null = null;
let playSettleTimer: ReturnType<typeof setTimeout> | undefined;
let pendingRepeats = 0;
let optimisticRepeat: string | null = null;
let repeatSettleTimer: ReturnType<typeof setTimeout> | undefined;
let pendingShuffles = 0;
let optimisticShuffle: boolean | null = null;
let shuffleSettleTimer: ReturnType<typeof setTimeout> | undefined;
let lastServerSnap: Snapshot | null = null;

function clearOptimisticPlay(): void {
  clearTimeout(playSettleTimer);
  playSettleTimer = undefined;
  optimisticPlayState = null;
}

function clearOptimisticRepeat(): void {
  clearTimeout(repeatSettleTimer);
  repeatSettleTimer = undefined;
  optimisticRepeat = null;
}

function clearOptimisticShuffle(): void {
  clearTimeout(shuffleSettleTimer);
  shuffleSettleTimer = undefined;
  optimisticShuffle = null;
}

async function runOptimisticMode<T>(
  value: T,
  setOptimistic: (v: T) => void,
  getOptimistic: () => T | null,
  incPending: () => void,
  decPending: () => number,
  clearTimer: () => void,
  setTimer: (t: ReturnType<typeof setTimeout> | undefined) => void,
  clearOptimistic: () => void,
  applyField: (s: Snapshot, v: T) => Snapshot,
  readServer: (s: Snapshot) => T,
  call: () => Promise<void>,
): Promise<void> {
  clearTimer();
  setTimer(undefined);
  setOptimistic(value);
  incPending();
  player.update((s) => applyField(s, value));
  let failed = false;
  try {
    await call();
  } catch (err) {
    failed = true;
    player.update((s) => ({ ...s, error: errorText(err) }));
  } finally {
    const pending = decPending();
    if (pending === 0 && getOptimistic() !== null) {
      if (failed) {
        clearOptimistic();
        if (lastServerSnap) {
          player.update((s) => applyField(s, readServer(lastServerSnap!)));
        }
      } else if (lastServerSnap && readServer(lastServerSnap) === getOptimistic()) {
        clearOptimistic();
      } else {
        setTimer(
          setTimeout(() => {
            setTimer(undefined);
            if (getOptimistic() !== null) {
              clearOptimistic();
              if (lastServerSnap) {
                player.update((s) => applyField(s, readServer(lastServerSnap!)));
              }
            }
          }, PLAY_SETTLE_MS),
        );
      }
    }
  }
}

/** Reports whether two QueueRow slices carry identical visible queue state. */
export function sameArtistRefs(
  a: QueueRow["artists"] | undefined,
  b: QueueRow["artists"] | undefined,
): boolean {
  const al = a ?? [];
  const bl = b ?? [];
  if (al.length !== bl.length) {
    return false;
  }
  for (let i = 0; i < al.length; i++) {
    if (al[i].name !== bl[i].name || (al[i].id ?? "") !== (bl[i].id ?? "")) {
      return false;
    }
  }
  return true;
}

export function sameQueueRows(
  a: QueueRow[] | null | undefined,
  b: QueueRow[] | null | undefined,
): boolean {
  if (a === b) {
    return true;
  }
  if (!a || !b || a.length !== b.length) {
    return false;
  }
  for (let i = 0; i < a.length; i++) {
    const x = a[i];
    const y = b[i];
    if (
      x.index !== y.index ||
      x.path !== y.path ||
      x.name !== y.name ||
      x.title !== y.title ||
      x.artist !== y.artist ||
      x.album !== y.album ||
      x.coverId !== y.coverId ||
      x.active !== y.active ||
      !sameArtistRefs(x.artists, y.artists)
    ) {
      return false;
    }
  }
  return true;
}

/**
 * applySnapshot applies a server Snapshot to the player store while holding
 * any in-flight optimistic play/pause state until the engine catches up.
 */
export function applySnapshot(snap: Snapshot): void {
  const prevQueue = lastServerSnap?.queue;
  const prevUpNext = lastServerSnap?.upNext;
  const nextUpNext = snap.upNext ?? [];
  if (prevQueue && sameQueueRows(prevQueue, snap.queue)) {
    snap = { ...snap, queue: prevQueue };
  }
  if (prevUpNext && sameQueueRows(prevUpNext, nextUpNext)) {
    snap = { ...snap, upNext: prevUpNext };
  } else if (snap.upNext !== nextUpNext) {
    snap = { ...snap, upNext: nextUpNext };
  }
  lastServerSnap = snap;
  let effective = snap;
  if (optimisticPlayState !== null) {
    if (pendingToggles === 0 && snap.state === optimisticPlayState) {
      clearOptimisticPlay();
    } else {
      effective = { ...effective, state: optimisticPlayState };
    }
  }
  if (optimisticRepeat !== null) {
    if (pendingRepeats === 0 && snap.repeat === optimisticRepeat) {
      clearOptimisticRepeat();
    } else {
      effective = { ...effective, repeat: optimisticRepeat };
    }
  }
  if (optimisticShuffle !== null) {
    if (pendingShuffles === 0 && snap.shuffled === optimisticShuffle) {
      clearOptimisticShuffle();
    } else {
      effective = { ...effective, shuffled: optimisticShuffle };
    }
  }
  player.set(effective);
  // The volume override reconciles here, on the one place a server value
  // lands, so the slider and the shortcuts drop it together.
  syncVolumeFromServer(snap.volume);
  ready.set(true);
  // The effect window reads the chain on the same tick, so its meters move
  // without a subscription of its own.
  if (isEffectWindow) {
    void syncEffectChain();
  }
}

let sessionStatePromise: Promise<void> | null = null;

export function whenSessionStateReady(): Promise<void> {
  return sessionStatePromise ?? Promise.resolve();
}

/**
 * connect subscribes to the Go push stream and loads the static data. It is
 * called once from the root component's onMount and returns the teardown.
 */
export function applyPlaybackSnapshot(pb: PlaybackSnapshot): void {
  const base = lastServerSnap ?? EMPTY;
  applySnapshot({ ...base, ...pb, artists: pb.artists ?? undefined });
}

export function applyQueueSnapshot(qs: QueueSnapshot): void {
  const base = lastServerSnap ?? EMPTY;
  applySnapshot({ ...base, ...qs });
}

export function connect(): () => void {
  const apply = applySnapshot;

  const offPlayback = Events.On(EVENT_PLAYBACK, (ev) => {
    applyPlaybackSnapshot(ev.data as PlaybackSnapshot);
  });

  const offQueue = Events.On(EVENT_QUEUE, (ev) => {
    applyQueueSnapshot(ev.data as QueueSnapshot);
  });

  // The fast meter tick is a lean payload, so it only touches the chain store.
  // It is registered regardless of window and filters itself: a non-effect
  // window has an empty chain, so the merge is a no-op.
  const offMeters = Events.On(EVENT_EFFECT_METERS, (ev) => {
    applyEffectMeters(ev.data as EffectMetersInfo[]);
  });
  const offSettings = Events.On(EVENT_SETTINGS, (ev) => {
    if (ev.data) {
      const next = ev.data as AppSettings;
      const prev = get(appSettings);
      const wasOn = Boolean(prev.general?.overlayEnabled);
      const isOn = Boolean(next.general?.overlayEnabled);
      if (!isEffectWindow && wasOn !== isOn) {
        showOverlayToast(isOn);
      }
      appSettings.set(next);
    }
  });
  const offWindowMinimized = Events.On(EVENT_WINDOW_MINIMIZED, (ev) => {
    windowMinimized.set(Boolean(ev.data));
  });
  const offConnectionFailed = Events.On(EVENT_CONNECTION_FAILED, () => {
    connectionFailed.set(true);
  });

  // The first read catches up on anything the engine did before the listener
  // was attached.
  PlayerService.Snapshot().then(apply);
  const windowMinFn = (PlayerService as { WindowMinimized?: () => Promise<boolean> }).WindowMinimized;
  if (typeof windowMinFn === "function") {
    windowMinFn()
      .then((minimized) => {
        windowMinimized.set(Boolean(minimized));
      })
      .catch(() => {});
  }
  const videoBaseFn = (PlayerService as { VideoBaseURL?: () => Promise<string> }).VideoBaseURL;
  if (typeof videoBaseFn === "function") {
    videoBaseFn()
      .then((url) => {
        videoBaseUrl.set(url ?? "");
      })
      .catch(() => {
        videoBaseUrl.set("");
      });
  } else {
    videoBaseUrl.set("");
  }
  PlayerService.Options().then(options.set);
  // A layout owns its point count, and the two reads settle in any order, so
  // each response is mapped against the style the store holds at that moment.
  // The second one to land is the one that corrects the first.
  PlayerService.SpectrumConfig().then((cfg) => {
    const next = withLayoutBars(cfg, get(appSettings).general.visualizerStyle);
    spectrumConfig.set(next);
    if (!isEffectWindow && next !== cfg) {
      void commands.configureSpectrum(next);
    }
  });
  PlayerService.SpectrumSchema().then((schema) => spectrumSchema.set(schema ?? []));
  PlayerService.PreviewConfig().then(previewConfig.set);
  PlayerService.DiscordStatus().then(discordStatus.set);
  PlayerService.SimpleUISupported().then(simpleUISupported.set).catch(() => {});
  PlayerService.OverlaySupported().then(overlaySupported.set).catch(() => {});
  sessionStatePromise = PlayerService.SessionState()
    .then((s) => {
      sessionState.set(s);
    })
    .catch(() => {});
  PlayerService.AppSettings().then((cfg) => {
    appSettings.set(cfg);
    const current = get(spectrumConfig);
    const next = withLayoutBars(current, cfg.general.visualizerStyle);
    if (next !== current) {
      spectrumConfig.set(next);
      if (!isEffectWindow) {
        void commands.configureSpectrum(next);
      }
    }
  });
  if (isEffectWindow) {
    void syncEffectChain();
    PlayerService.EffectKinds().then((kinds) => {
      effectKinds.set((kinds ?? []).map(toEffectKind));
    });
  }

  return () => {
    offPlayback();
    offQueue();
    offMeters();
    offSettings();
    offWindowMinimized();
    offConnectionFailed();
  };
}

export type SpectrumBands = Float32Array | Float64Array;

const spectrumListeners = new Set<(bands: SpectrumBands) => void>();
let spectrumUnsub: (() => void) | null = null;
let spectrumBuf = new Float64Array(0);
let spectrumFloat32 = new Float32Array(0);
let spectrumSocket: WebSocket | null = null;
let spectrumSocketGen = 0;
let spectrumReconnectTimer: ReturnType<typeof setTimeout> | undefined;
let spectrumRetryMs = 250;
let spectrumWsOpen = false;

const IS_LITTLE_ENDIAN =
  typeof Uint32Array !== "undefined" &&
  typeof Uint8Array !== "undefined" &&
  new Uint8Array(new Uint32Array([1]).buffer)[0] === 1;

function decodeSpectrumBinary(buf: ArrayBuffer): Float32Array | null {
  if (buf.byteLength === 0 || buf.byteLength % 4 !== 0) {
    return null;
  }
  if (IS_LITTLE_ENDIAN) {
    return new Float32Array(buf);
  }
  const count = buf.byteLength / 4;
  if (spectrumFloat32.length !== count) {
    spectrumFloat32 = new Float32Array(count);
  }
  const view = new DataView(buf);
  for (let i = 0; i < count; i++) {
    spectrumFloat32[i] = view.getFloat32(i * 4, true);
  }
  return spectrumFloat32;
}

function dispatchSpectrumBands(bands: SpectrumBands): void {
  for (const fn of spectrumListeners) {
    fn(bands);
  }
}

function stopSpectrumSocket(): void {
  spectrumSocketGen++;
  spectrumWsOpen = false;
  clearTimeout(spectrumReconnectTimer);
  spectrumReconnectTimer = undefined;
  spectrumRetryMs = 250;
  if (spectrumSocket !== null) {
    const ws = spectrumSocket;
    spectrumSocket = null;
    ws.onopen = null;
    ws.onmessage = null;
    ws.onclose = null;
    ws.onerror = null;
    ws.close();
  }
}

function scheduleSpectrumReconnect(gen: number): void {
  if (spectrumReconnectTimer !== undefined || gen !== spectrumSocketGen || spectrumListeners.size === 0) {
    return;
  }
  const delay = spectrumRetryMs;
  spectrumRetryMs = Math.min(2000, spectrumRetryMs * 2);
  spectrumReconnectTimer = setTimeout(() => {
    spectrumReconnectTimer = undefined;
    if (gen === spectrumSocketGen && spectrumListeners.size > 0) {
      connectSpectrumSocket(gen);
    }
  }, delay);
}

function connectSpectrumSocket(gen: number): void {
  if (typeof WebSocket !== "function") {
    return;
  }
  const streamUrlFn = (PlayerService as { SpectrumStreamURL?: () => Promise<string> }).SpectrumStreamURL;
  if (typeof streamUrlFn !== "function") {
    return;
  }
  void streamUrlFn()
    .then((url) => {
      if (gen !== spectrumSocketGen || spectrumListeners.size === 0 || !url) {
        return;
      }
      const ws = new WebSocket(url);
      ws.binaryType = "arraybuffer";
      spectrumSocket = ws;
      ws.onopen = () => {
        if (gen !== spectrumSocketGen) {
          ws.close();
          return;
        }
        spectrumWsOpen = true;
        spectrumRetryMs = 250;
      };
      ws.onmessage = (ev) => {
        if (gen !== spectrumSocketGen || !(ev.data instanceof ArrayBuffer)) {
          return;
        }
        const bands = decodeSpectrumBinary(ev.data);
        if (bands) {
          dispatchSpectrumBands(bands);
        }
      };
      ws.onclose = () => {
        if (spectrumSocket === ws) {
          spectrumSocket = null;
        }
        if (gen !== spectrumSocketGen) {
          return;
        }
        spectrumWsOpen = false;
        scheduleSpectrumReconnect(gen);
      };
      ws.onerror = () => {};
    })
    .catch(() => {
      if (gen === spectrumSocketGen && spectrumListeners.size > 0) {
        scheduleSpectrumReconnect(gen);
      }
    });
}

/**
 * onSpectrum registers the visualizer frame listener. It opens an authenticated
 * binary loopback WebSocket when available so 60 Hz frames avoid Wails script
 * evaluation and JSON boxing, while keeping the molo:spectrum event as fallback.
 */
export function onSpectrum(handler: (bands: SpectrumBands) => void): () => void {
  spectrumListeners.add(handler);
  if (spectrumUnsub === null) {
    spectrumUnsub = Events.On(EVENT_FRAME, (ev) => {
      if (spectrumWsOpen) {
        return;
      }
      const data = ev.data as number[] | Float32Array | Float64Array;
      let buf: SpectrumBands;
      if (data instanceof Float32Array || data instanceof Float64Array) {
        buf = data;
      } else {
        if (spectrumBuf.length !== data.length) {
          spectrumBuf = new Float64Array(data.length);
        }
        for (let i = 0; i < data.length; i++) {
          spectrumBuf[i] = data[i];
        }
        buf = spectrumBuf;
      }
      dispatchSpectrumBands(buf);
    });
    connectSpectrumSocket(++spectrumSocketGen);
  }

  return () => {
    spectrumListeners.delete(handler);
    if (spectrumListeners.size === 0) {
      if (spectrumUnsub !== null) {
        spectrumUnsub();
        spectrumUnsub = null;
      }
      stopSpectrumSocket();
    }
  };
}

/**
 * onEffectMeters registers the fast meter listener. It is separate from connect
 * for the same reason onSpectrum is: a component that plots the meters owns the
 * subscription, so a window with no such plot does not pay for the tick. The
 * payload is passed through as-is; the caller filters the rows it wants.
 */
export function onEffectMeters(
  handler: (rows: { id: string; meters: Record<string, number> | null }[]) => void,
): () => void {
  return Events.On(EVENT_EFFECT_METERS, (ev) => {
    handler(ev.data as EffectMetersInfo[]);
  });
}

// The command wrappers below keep every engine call in one module, so a
// component never builds a binding import of its own. Every one goes through
// invoke, so a rejection is surfaced in the error line and never becomes an
// unhandled promise.
export const commands = {
  togglePause: async () => {
    const cur = get(player);
    if (cur.queue.length === 0) {
      return invoke(PlayerService.TogglePause());
    }
    const next = cur.state === "playing" ? "paused" : "playing";
    optimisticPlayState = next;
    pendingToggles++;
    clearTimeout(playSettleTimer);
    playSettleTimer = undefined;
    player.update((s) => ({ ...s, state: next }));
    let failed = false;
    try {
      await PlayerService.SetPaused(next === "paused");
    } catch (err) {
      failed = true;
      player.update((s) => ({ ...s, error: errorText(err) }));
    } finally {
      pendingToggles = Math.max(0, pendingToggles - 1);
      if (pendingToggles === 0 && optimisticPlayState !== null) {
        if (failed) {
          clearOptimisticPlay();
          if (lastServerSnap) {
            player.update((s) => ({ ...s, state: lastServerSnap!.state }));
          }
        } else if (lastServerSnap && lastServerSnap.state === optimisticPlayState) {
          clearOptimisticPlay();
        } else {
          playSettleTimer = setTimeout(() => {
            playSettleTimer = undefined;
            if (pendingToggles === 0 && optimisticPlayState !== null) {
              optimisticPlayState = null;
              if (lastServerSnap) {
                player.update((s) => ({ ...s, state: lastServerSnap!.state }));
              }
            }
          }, PLAY_SETTLE_MS);
        }
      }
    }
  },
  next: () => {
    clearOptimisticPlay();
    return invoke(PlayerService.Next());
  },
  prev: () => {
    clearOptimisticPlay();
    return invoke(PlayerService.Prev());
  },
  moveQueue: (from: number, to: number) => invoke(PlayerService.MoveQueue(from, to)),
  moveQueueIndices: (indices: number[], to: number) =>
    invoke(PlayerService.MoveQueueIndices(indices, to)),
  removeQueue: (index: number) => invoke(PlayerService.RemoveQueue(index)),
  removeQueueIndices: (indices: number[]) => invoke(PlayerService.RemoveQueueIndices(indices)),
  clearQueue: () => {
    clearOptimisticPlay();
    return invoke(PlayerService.ClearQueue());
  },
  shuffle: (on: boolean) =>
    runOptimisticMode(
      on,
      (v) => {
        optimisticShuffle = v;
      },
      () => optimisticShuffle,
      () => {
        pendingShuffles++;
      },
      () => {
        pendingShuffles = Math.max(0, pendingShuffles - 1);
        return pendingShuffles;
      },
      () => clearTimeout(shuffleSettleTimer),
      (t) => {
        shuffleSettleTimer = t;
      },
      clearOptimisticShuffle,
      (s, v) => ({ ...s, shuffled: v }),
      (snap) => snap.shuffled,
      () => PlayerService.SetShuffle(on),
    ),
  // setRepeat updates the engine's repeat mode and persists it to settings.json
  // on the backend so Dock, AlbumPlayer, shortcuts, and OS media controls stay in sync.
  setRepeat: (mode: string) =>
    runOptimisticMode(
      mode,
      (v) => {
        optimisticRepeat = v;
      },
      () => optimisticRepeat,
      () => {
        pendingRepeats++;
      },
      () => {
        pendingRepeats = Math.max(0, pendingRepeats - 1);
        return pendingRepeats;
      },
      () => clearTimeout(repeatSettleTimer),
      (t) => {
        repeatSettleTimer = t;
      },
      clearOptimisticRepeat,
      (s, v) => ({ ...s, repeat: v }),
      (snap) => snap.repeat,
      () => PlayerService.SetRepeat(mode),
    ),
  stop: () => {
    clearOptimisticPlay();
    return invoke(PlayerService.Stop());
  },
  seek: (ms: number) => invoke(PlayerService.SeekTo(Math.max(0, Math.round(ms)))),
  setVolume: (v: number) => invoke(PlayerService.SetVolume(v)),
  // setSidebarWidth mirrors the width locally first so the rail tracks the
  // drag, then persists through the debounced state write. The read side is
  // SessionState, loaded once on connect.
  setSidebarWidth: (px: number) => {
    sessionState.update((s) => ({ ...s, sidebarWidth: px }));
    PlayerService.SetSidebarWidth(px).catch(() => {});
  },
  setPins: (pins: { libraryId: string; kind: string; id: string }[]) => {
    PlayerService.SetPins(pins as never).catch(() => {});
  },
  setSearchHistory: (libraryId: string, entries: string[]) => {
    sessionState.update((s) => {
      const next = { ...(s.searchHistory ?? {}) };
      if (entries.length === 0) {
        delete next[libraryId];
      } else {
        next[libraryId] = entries;
      }
      return { ...s, searchHistory: next };
    });
    PlayerService.SetSearchHistory(libraryId, entries).catch(() => {});
  },
  setDefaultLibraryId: (id: string) => {
    sessionState.update((s) => ({ ...s, defaultLibraryId: id }));
    PlayerService.SetDefaultLibraryId(id).catch(() => {});
  },
  setTranslateLyrics: (on: boolean) => {
    sessionState.update((s) => ({ ...s, translateLyrics: on }));
    PlayerService.SetTranslateLyrics(on).catch(() => {});
  },
  setAutoMixDisabled: (disabled: boolean) => {
    sessionState.update((s) => ({ ...s, autoMixDisabled: disabled }));
    player.update((s) => ({
      ...s,
      autoMixDisabled: disabled,
      upNext: disabled ? [] : s.upNext,
      autoMixLoading: disabled ? false : s.autoMixLoading,
    }));
    return invoke(PlayerService.SetAutoMixDisabled(disabled));
  },
  playUpNext: (index: number) => {
    clearOptimisticPlay();
    return invoke(PlayerService.PlayUpNext(index));
  },
  insertNextUpNext: (index: number) => invoke(PlayerService.InsertNextUpNext(index)),
  appendUpNext: (index: number) => invoke(PlayerService.AppendUpNext(index)),
  moveUpNext: (from: number, to: number) => invoke(PlayerService.MoveUpNext(from, to)),
  moveUpNextIndices: (indices: number[], to: number) =>
    invoke(PlayerService.MoveUpNextIndices(indices, to)),
  promoteUpNextIndices: (indices: number[], to: number) =>
    invoke(PlayerService.PromoteUpNextIndices(indices, to)),
  removeUpNext: (index: number) => invoke(PlayerService.RemoveUpNext(index)),
  playYTMNow: (videoID: string) => {
    clearOptimisticPlay();
    return invoke(PlayerService.PlayYTMNow(videoID));
  },
  queueAndPlayYTM: (videoID: string) => {
    clearOptimisticPlay();
    return invoke(PlayerService.QueueAndPlayYTM(videoID));
  },
  chooseYTM: (videoID: string) => {
    const action = get(appSettings).general.ytmTrackAction || "play";
    if (action === "clear") {
      return commands.playYTMNow(videoID);
    }
    if (action === "next") {
      return commands.insertNextYTM(videoID);
    }
    return commands.queueAndPlayYTM(videoID);
  },
  playIndex: (i: number) => {
    clearOptimisticPlay();
    return invoke(PlayerService.PlayIndex(i));
  },
  setCodec: (name: string) => invoke(PlayerService.SetCodec(name)),
  setBackend: (name: string) => invoke(PlayerService.SetBackend(name)),
  configureSpectrum: (cfg: SpectrumConfig) =>
    invoke(PlayerService.ConfigureSpectrum(cfg)),
  // setAlbumPlayerOpen tells Go whether the sheet is up, so the spectrum pump
  // idles while nothing is mounted to draw its frames. It is a plain notify:
  // a rejection means the bridge is gone, not a user-visible failure.
  setAlbumPlayerOpen: (open: boolean) => {
    PlayerService.SetAlbumPlayerOpen(open).catch(() => {});
  },
  // setAlbumPlayerQueueOpen lets Go feed accurate queue cover bars while the
  // main visualizer is off, without changing the visualizer enabled flag.
  setAlbumPlayerQueueOpen: (open: boolean) => {
    PlayerService.SetAlbumPlayerQueueOpen(open).catch(() => {});
  },
  logUIEvent: (event: string, detail = "") => {
    PlayerService.LogUIEvent(event, detail).catch(() => {});
  },
  // The two pickers are the slow commands: they open a native dialog and may
  // walk a folder tree, so they also drive the busy flag.
  openFiles: () => run(() => PlayerService.OpenFiles()),
  openFolder: () => run(() => PlayerService.OpenFolder()),
  // YouTube Music is catalogue work, not engine work. A search is a plain read
  // whose failure the palette reports in its own body, next to the query; a
  // play is an engine command like any other, so it goes through invoke and
  // lands on the error line.
  searchYTM: (query: string) => PlayerService.SearchYTMSongs(query),
  ytmArtistAvatarCover: (artistID: string) => PlayerService.YTMArtistAvatarCover(artistID),
  insertNextYTM: (videoID: string) => invoke(PlayerService.InsertNextYTM(videoID)),
  appendYTM: (videoID: string) => invoke(PlayerService.AppendYTM(videoID)),
  // addYTMPlaylist resolves a playlist or album URL/id and appends its tracks.
  // It is an engine command like a play, so a rejection lands on the error line;
  // the catalogue fetch happens on the Go side.
  addYTMPlaylist: (input: string) => invoke(PlayerService.AddYTMPlaylist(input)),
  // setDiscordEnabled flips Rich Presence. The status is re-read after the
  // call so the panel shows the true connection state rather than a guess.
  // The settings document is re-read too: the backend records the toggle in
  // its Discord group, and a stale store copy would write the old value back
  // on the next whole-document save.
  setDiscordEnabled: async (on: boolean): Promise<void> => {
    try {
      await PlayerService.SetDiscordEnabled(on);
    } catch (err) {
      player.update((s) => ({ ...s, error: errorText(err) }));
    }
    PlayerService.DiscordStatus().then(discordStatus.set);
    PlayerService.AppSettings().then(appSettings.set);
  },
  // The preview calls are plain too: a preview is an audition, so a rejected
  // one should quietly do nothing rather than take over the error line. The
  // config setter mirrors the value locally so a slider stays responsive.
  previewStart: (path: string) => PlayerService.PreviewStart(path).catch(() => {}),
  previewStop: () => PlayerService.PreviewStop().catch(() => {}),
  setPreviewConfig: (cfg: PreviewConfig) => {
    previewConfig.set(cfg);
    PlayerService.SetPreviewConfig(cfg).catch(() => {});
  },

  // setAppSettings mirrors locally for instant UI feedback, then persists through Go.
  setAppSettings: (next: AppSettings) => {
    pendingSettingsSave = PlayerService.SetAppSettings(next)
      .then((stored) => {
        if (stored) appSettings.set(stored);
      })
      .catch((err) => {
        player.update((s) => ({ ...s, error: errorText(err) }));
      });
    appSettings.set(next);
  },

  // Effect commands. openEffectWindow is the main window's entry point; the
  // rest are the effect window's editor calls.
  openEffectWindow: () => invoke(PlayerService.OpenEffectWindow()),
  openSimpleUI: () => invoke(PlayerService.OpenSimpleUI()),
  addEffect: (kind: string, impl: string) => editEffect(() => PlayerService.AddEffect(kind, impl)),
  removeEffect: (id: string) => editEffect(() => PlayerService.RemoveEffect(id)),
  moveEffect: (id: string, to: number) => editEffect(() => PlayerService.MoveEffect(id, to)),

  // Presets are a per-effect file store on the Go side. The list is a read;
  // save and delete write files; apply edits the live stage in one engine call
  // and then re-reads the chain, so the panel does not wait for the next tick.
  effectPresets: (impl: string): Promise<EffectPreset[]> =>
    PlayerService.EffectPresets(impl).then((list) => (list ?? []).map(toEffectPreset)),
  saveEffectPreset: async (id: string, name: string): Promise<EffectPreset | null> => {
    try {
      const p = await PlayerService.SaveEffectPreset(id, name);
      if (!p) {
        return null;
      }
      const saved = toEffectPreset(p);
      // Saving captures the curve that is live now, so the saved preset is
      // also the one in force on this stage.
      appliedPresets.update((m) => ({ ...m, [id]: saved }));

      return saved;
    } catch (err) {
      player.update((s) => ({ ...s, error: errorText(err) }));

      return null;
    }
  },
  applyEffectPreset: async (id: string, preset: EffectPreset): Promise<boolean> => {
    try {
      await PlayerService.ApplyEffectPreset(id, preset.source, preset.name);
      appliedPresets.update((m) => ({ ...m, [id]: preset }));
      await syncEffectChain();

      return true;
    } catch (err) {
      player.update((s) => ({ ...s, error: errorText(err) }));

      return false;
    }
  },
  deleteEffectPreset: async (id: string, name: string): Promise<boolean> => {
    try {
      await PlayerService.DeleteEffectPreset(name);
      appliedPresets.update((m) => {
        if (!(id in m)) {
          return m;
        }
        const next = { ...m };
        delete next[id];

        return next;
      });

      return true;
    } catch (err) {
      player.update((s) => ({ ...s, error: errorText(err) }));

      return false;
    }
  },
  openEffectPresetFolder: () => invoke(PlayerService.OpenEffectPresetFolder()),
  // importPreset opens the native picker and installs the chosen EasyEffects
  // preset, replacing the chain. It resolves with the stage count and the
  // warnings the importer skipped, or null when the dialog was cancelled, so
  // the caller can report what changed instead of guessing.
  importPreset: async (): Promise<PresetImportResult | null> => {
    try {
      const res = await PlayerService.ImportEasyEffectsPreset();
      if (res.stages === 0 && (res.warnings?.length ?? 0) === 0) {
        return null; // cancelled, chain untouched
      }
      await syncEffectChain();

      return res;
    } catch (err) {
      player.update((s) => ({ ...s, error: errorText(err) }));

      return null;
    }
  },
  setEffectBypass: (id: string, bypassed: boolean) => {
    // Optimistic: the checkbox and the panel must react on the click, not on
    // the next snapshot. The 4 Hz tick reconciles the true value.
    effectChain.update((stages) =>
      stages.map((s) =>
        s.id === id
          ? { ...s, bypassed, values: { ...s.values, bypass: bypassed } }
          : s,
      ),
    );
    invoke(PlayerService.SetEffectBypass(id, bypassed));
  },
  // setEffectParam is called on every slider input, so it updates the store
  // first and does not await a chain read. The engine call still lands, and the
  // snapshot tick reconciles any value the effect clamped differently.
  setEffectParam: (id: string, key: string, value: unknown) => {
    effectChain.update((stages) =>
      stages.map((s) =>
        s.id === id ? { ...s, values: { ...s.values, [key]: value } } : s,
      ),
    );
    invoke(PlayerService.SetEffectParam(id, key, value));
  },
};

// Wire the volume engine call into volume.ts. The dependency runs one way
// (store -> volume) so there is no import cycle: volume.ts holds the optimistic
// state and this injects the one thing it cannot reach, the binding.
initVolume(commands.setVolume);

/** invoke awaits one engine call and folds a rejection into the error line. */
async function invoke(p: Promise<unknown>): Promise<void> {
  try {
    await p;
  } catch (err) {
    player.update((s) => ({ ...s, error: errorText(err) }));
  }
}

/**
 * editEffect runs an editor command and then re-reads the chain. The engine
 * rebuilds the chain for add, remove and move, so the store's copy is stale
 * until the read lands; awaiting it keeps the sidebar in step with what the
 * engine actually installed. It returns the command's own result, so a caller
 * that needs the new stage's id (add) gets it after the chain is in sync.
 */
async function editEffect<T>(fn: () => Promise<T>): Promise<T | null> {
  let result: T | null = null;
  try {
    result = await fn();
  } catch (err) {
    player.update((s) => ({ ...s, error: errorText(err) }));
  }
  await syncEffectChain();

  return result;
}

/** run is invoke plus the busy flag, for the commands that can take a while. */
async function run(fn: () => Promise<void>): Promise<void> {
  busy.set(true);
  try {
    await fn();
  } catch (err) {
    player.update((s) => ({ ...s, error: errorText(err) }));
  } finally {
    busy.set(false);
  }
}

/** errorText unwraps the message the engine sends. The binding rejects with a
 *  plain string, not an Error, so both shapes are read. */
function errorText(err: unknown): string {
  if (err instanceof Error) {
    return err.message;
  }
  if (typeof err === "string" && err.length > 0) {
    return err;
  }

  return "the player rejected that action";
}


// Tracks the latest SetAppSettings RPC so dependent reads wait for Go to commit it.
let pendingSettingsSave: Promise<unknown> = Promise.resolve();

/** waitForSettingsSave resolves once the latest SetAppSettings RPC has settled. */
export function waitForSettingsSave(): Promise<unknown> {
  return pendingSettingsSave;
}

/** current reads the store without subscribing, for event handlers. */
export function current(): Snapshot {
  return get(player);
}
