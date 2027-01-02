<script lang="ts">
  import { untrack } from "svelte";
  import { fade } from "svelte/transition";
  import { Browser } from "@wailsio/runtime";
  import ArrowsLeftRightIcon from "phosphor-svelte/lib/ArrowsLeftRightIcon";
  import CaretDown from "phosphor-svelte/lib/CaretDown";
  import CornersIn from "phosphor-svelte/lib/CornersIn";
  import CornersOut from "phosphor-svelte/lib/CornersOut";
  import Heart from "phosphor-svelte/lib/Heart";
  import MusicNote from "phosphor-svelte/lib/MusicNote";
  import Pause from "phosphor-svelte/lib/Pause";
  import Play from "phosphor-svelte/lib/Play";
  import SkipBack from "phosphor-svelte/lib/SkipBack";
  import SkipForward from "phosphor-svelte/lib/SkipForward";
  import type { Snapshot } from "../../bindings/github.com/dlcuy22/molow/backend/models";
  import type { Lyrics, LyricLine, LyricWord } from "../lib/types";
  import { commands, spectrumConfig, appSettings, sessionState, videoBaseUrl, windowMinimized } from "../lib/store";
  import { fillFrac, formatAudioQualityPill, formatDownloadProgress, formatTime } from "../lib/format";
import { resolveLyricsProviderOrder } from "../lib/library";
  import { cycleRepeatMode, repeatLabel } from "../lib/repeat";
  import {
    computeSyncAction,
    estimateAudioMs,
    isAudioSeekJump,
    releaseVideoElement,
    shouldClearVideoWaiting,
    shouldExecuteVideoSeek,
    supportsPlaybackRateSync,
    videoStreamUrl,
  } from "../lib/video-sync";
  import RepeatIcon from "../lib/ui/RepeatIcon.svelte";
  import ShuffleIcon from "../lib/ui/ShuffleIcon.svelte";
import { showShuffleToast } from "../lib/shuffle";
  import {
    activeLineAt,
    instrumentalNoteProgress,
    isRTLText,
    JITTER_HOLD_MS,
    lyricOffsetFor,
    lyricProviderInfo,
    lyricHasMultiAgent,
    lyricSyncLabel,
    nextClockWakeMs,
    reanchorClock,
    seekTargetMs,
    wordSweepBackgroundPosition,
  } from "../lib/lyric-clock";
  import { sweepSegments } from "../lib/word-sweep";
  import ArtistLinks from "../lib/ui/ArtistLinks.svelte";
  import SeekBar from "../lib/ui/SeekBar.svelte";
  import Marquee from "../lib/ui/Marquee.svelte";
  import Spectrum from "../lib/components/Spectrum.svelte";
  import PlayerBackdrop from "../lib/components/PlayerBackdrop.svelte";
  import VideoBackdrop from "../lib/components/VideoBackdrop.svelte";
  import Cover from "../lib/ui/Cover.svelte";
  import LoadingSpinner from "../lib/ui/LoadingSpinner.svelte";
  import AlbumPlayerTools from "../lib/ui/AlbumPlayerTools.svelte";
  import AlbumPlayerQueue from "../lib/ui/AlbumPlayerQueue.svelte";
  import SwitchLyricsModal from "../lib/ui/SwitchLyricsModal.svelte";
  import { hasActiveModal } from "../lib/motion";
  import { readableAccent } from "../lib/ui/album-player-queue";

  let {
    snap,
    lyrics = null,
    lyricsLoading = false,
    translateLoading = false,
    stops = [],
    open = true,
    liked = false,
    lyricsVisible = $bindable(true),
    queueVisible = $bindable(false),
    videoFullscreen = $bindable(false),
    videoAvailable = $bindable(false),
    onclose = () => {},
    onseek = (_ms: number) => {},
    onlike = () => {},
    onopenArtist,
    onlyricschange = (_doc: Lyrics | null) => {},
    oneffects = () => {},
    onsettings = () => {},
    onentered = () => {},
    onexited = () => {},
    oncreatePlaylist,
  }: {
    snap: Snapshot;
    lyrics?: Lyrics | null;
    lyricsLoading?: boolean;
    translateLoading?: boolean;
    stops?: string[];
    open?: boolean;
    liked?: boolean;
    lyricsVisible?: boolean;
    queueVisible?: boolean;
    videoFullscreen?: boolean;
    videoAvailable?: boolean;
    onclose?: () => void;
    onseek?: (ms: number) => void;
    onlike?: () => void;
    onopenArtist?: (path: string, artist: string, artistId: string) => void;
    onlyricschange?: (doc: Lyrics | null) => void;
    oneffects?: () => void;
    onsettings?: () => void;
    onentered?: () => void;
    onexited?: () => void;
    oncreatePlaylist?: (refs: string[]) => void;
  } = $props();

  const queue = $derived(snap.queue ?? []);
  const upNext = $derived(snap.upNext ?? []);
  const autoMixDisabled = $derived(snap.autoMixDisabled ?? false);
  const autoMixLoading = $derived(snap.autoMixLoading ?? false);
  const duration = $derived(snap.duration > 0 ? snap.duration : 0);
  const seekLoading = $derived(Boolean(snap.seekLoading));
  const retrying = $derived(Boolean(snap.retrying));
  const buffering = $derived(Boolean(snap.buffering));
  let lyricSeekHold = $state<{ path: string; targetMs: number } | null>(null);
  const activeSeekTargetMs = $derived(
    lyricSeekHold !== null && lyricSeekHold.path === snap.path
      ? lyricSeekHold.targetMs
      : seekLoading && snap.seekTargetMs >= 0
        ? snap.seekTargetMs
        : null,
  );
  const position = $derived(activeSeekTargetMs ?? snap.position);
  const remaining = $derived(duration > 0 ? Math.max(0, duration - position) : 0);
  const buffered = $derived(
    fillFrac(snap.streamDownloadedBytes ?? 0, 0, snap.streamTotalBytes ?? 0),
  );
  const downloadProgress = $derived(
    seekLoading || (buffering && ((snap.streamDownloadedBytes ?? 0) > 0 || (snap.streamTotalBytes ?? 0) > 0))
      ? formatDownloadProgress(
          snap.streamDownloadedBytes ?? 0,
          snap.streamTotalBytes ?? 0,
          $appSettings.stream?.downloadSizeUnit,
        )
      : "",
  );
  const showAudioQualityPill = $derived($appSettings.playback.showAudioQualityPill ?? false);
  const audioQualityLabel = $derived(
    showAudioQualityPill && snap.path !== ""
      ? formatAudioQualityPill(snap.codec, snap.bitrateKbps ?? 0, snap.sampleRate)
      : "",
  );

  $effect(() => {
    if (lyricSeekHold === null) return;
    if (lyricSeekHold.path !== snap.path) {
      lyricSeekHold = null;
      return;
    }
    if (seekLoading && snap.seekTargetMs === lyricSeekHold.targetMs) {
      lyricSeekHold = null;
      return;
    }
    if (!seekLoading && Math.abs(snap.position - lyricSeekHold.targetMs) < 750) {
      lyricSeekHold = null;
    }
  });

  $effect(() => {
    if (lyricSeekHold === null || seekLoading) return;
    const timer = setTimeout(() => (lyricSeekHold = null), 1500);
    return () => clearTimeout(timer);
  });

  // Hold the current cover across transient empty-metadata frames during track
  // switches; clear once idle/stopped or a loaded track genuinely has no cover.
  let heldCoverId = $state("");
  $effect.pre(() => {
    if (snap.coverId !== "") {
      heldCoverId = snap.coverId;
      return;
    }
    if (snap.path === "" || snap.title !== "") {
      heldCoverId = "";
    }
  });

  const background = $derived(
    stops.length >= 2
      ? `linear-gradient(180deg, ${stops[0]} 11.66%, ${stops[1]} 75.95%)`
      : "linear-gradient(180deg, var(--color-selected) 11.66%, var(--color-bg) 75.95%)",
  );
  const bgGenerator = $derived(
    $appSettings.general.bgGenerator === "gradient" ? "gradient" : "image",
  );
  const bgShader = $derived($appSettings.general.bgShader ?? false);
  const videoQuality = $derived($appSettings.playback.videoQuality || "480p");
  const trackVideoSrc = $derived.by(() => {
    const mvID = $appSettings.playback.searchMusicVideo && !snap.hasVideo ? snap.musicVideoId : "";
    const ref = mvID ? `ytm:${mvID}` : snap.path;
    return videoStreamUrl(ref, videoQuality, $videoBaseUrl, Boolean(snap.hasVideo || mvID));
  });
  const videoSrc = $derived(!$windowMinimized ? trackVideoSrc : null);

  let stageEl = $state<HTMLDivElement | null>(null);
  let mediaEl = $state<HTMLDivElement | null>(null);
  let videoWrapEl = $state<HTMLDivElement | null>(null);
  let videoEl = $state<HTMLVideoElement | null>(null);
  let videoReady = $state(false);
  let videoWaiting = $state(false);
  let videoFailed = $state(false);
  let videoDims = $state<{ width: number; height: number } | null>(null);
  let videoCrop = $state<{ top: number; right: number; bottom: number; left: number } | null>(null);
  let winSize = $state({ w: 0, h: 0 });
  let snapAtMs = $state(performance.now());
  let lastVideoSeekAtMs = 0;
  let lastVideoSeekTargetSec: number | null = null;
  let waitingVideoSec: number | null = null;
  let pendingAudioSeek = false;
  let prevSnapPath = untrack(() => snap.path);
  let prevSnapPos = untrack(() => snap.position);
  let prevSnapPlaying = untrack(() => snap.state === "playing");
  let prevSnapAtMs = untrack(() => snapAtMs);
  let initialSeekTimer: ReturnType<typeof setTimeout> | undefined;
  const allowRateNudge = supportsPlaybackRateSync();
  const videoSeekCooldownMs = allowRateNudge ? 1500 : 3000;

  const videoActive = $derived(Boolean(videoSrc && videoReady && !videoFailed));
  const videoLoading = $derived(Boolean(videoSrc && !videoFailed && (!videoReady || videoWaiting)));
  const inlineVideo = $derived(videoActive && !videoFullscreen);
  const videoAspectRatio = $derived(
    videoDims && videoDims.width > 0 && videoDims.height > 0
      ? videoDims.width / videoDims.height
      : 1,
  );
  const videoAspect = $derived(
    videoDims ? `${videoDims.width} / ${videoDims.height}` : "1 / 1",
  );

  $effect.pre(() => {
    videoAvailable = videoActive;
  });

  $effect(() => {
    if (videoFullscreen && (!trackVideoSrc || videoFailed)) {
      videoFullscreen = false;
    }
  });

  // Ease the video seamlessly between its stage box and full-sheet size using
  // FLIP over the visible object-contain dimensions so aspect ratio stays true.
  const VIDEO_FULLSCREEN_DURATION_MS = 500;
  let prevVideoFullscreen = untrack(() => videoFullscreen);
  let prevVideoRect: DOMRect | null = null;
  let videoFlipAnim: Animation | null = null;
  let cleanupVideoFlip: (() => void) | null = null;
  let stageTxRaf: number | undefined;
  let dissolveWasActive = false;
  let dissolveAtToggle = false;
  $effect.pre(() => {
    const nextFs = videoFullscreen;
    if (nextFs === prevVideoFullscreen) return;
    if (stageTxRaf !== undefined) {
      cancelAnimationFrame(stageTxRaf);
      stageTxRaf = undefined;
    }
    dissolveAtToggle = dissolveWasActive;
    prevVideoRect =
      videoEl && videoEl.isConnected && videoEl.videoWidth > 0 && videoEl.videoHeight > 0
        ? videoEl.getBoundingClientRect()
        : null;
    if (stageEl) {
      // Prevent .player-stage's CSS transform transition from animating from `none`
      // (bottom-right of left-1/2 top-1/2) when toggling fullscreen.
      stageEl.style.transition = "none";
    }
  });
  $effect(() => {
    const nextFs = videoFullscreen;
    if (nextFs === prevVideoFullscreen) return;
    prevVideoFullscreen = nextFs;
    const fromRect = prevVideoRect;
    prevVideoRect = null;
    const skipDissolveFlip = dissolveAtToggle;
    dissolveAtToggle = false;
    const stage = stageEl;
    const media = mediaEl;
    const wrap = videoWrapEl;
    const el = videoEl;

    if (videoFlipAnim) {
      videoFlipAnim.cancel();
      videoFlipAnim = null;
    }
    cleanupVideoFlip?.();
    cleanupVideoFlip = null;

    if (stage) {
      void stage.offsetWidth;
      if (stageTxRaf !== undefined) {
        cancelAnimationFrame(stageTxRaf);
      }
      stageTxRaf = requestAnimationFrame(() => {
        stageTxRaf = requestAnimationFrame(() => {
          stageTxRaf = undefined;
          stage.style.transition = "";
        });
      });
    }

    if (
      skipDissolveFlip ||
      !fromRect ||
      !el ||
      !el.isConnected ||
      el.videoWidth <= 0 ||
      el.videoHeight <= 0 ||
      (typeof window !== "undefined" &&
        window.matchMedia("(prefers-reduced-motion: reduce)").matches) ||
      typeof el.animate !== "function"
    ) {
      return;
    }
    const toRect = el.getBoundingClientRect();
    if (toRect.width <= 0 || toRect.height <= 0) return;

    const aspect = el.videoWidth / el.videoHeight;
    const containedWidth = (r: DOMRect) => Math.min(r.width, r.height * aspect);
    const fromW = containedWidth(fromRect);
    const toW = containedWidth(toRect);
    if (fromW <= 0 || toW <= 0) return;

    const dx = fromRect.left + fromRect.width / 2 - (toRect.left + toRect.width / 2);
    const dy = fromRect.top + fromRect.height / 2 - (toRect.top + toRect.height / 2);
    const scale = fromW / toW;

    if (!nextFs) {
      if (media) media.style.overflow = "visible";
      if (wrap) wrap.style.overflow = "visible";
      if (stage) stage.style.zIndex = "20";
      el.style.position = "relative";
      el.style.zIndex = "10";
      cleanupVideoFlip = () => {
        if (media) media.style.overflow = "";
        if (wrap) wrap.style.overflow = "";
        if (stage) stage.style.zIndex = "";
        el.style.position = "";
        el.style.zIndex = "";
      };
    }

    const anim = el.animate(
      [
        { transform: `translate3d(${dx}px, ${dy}px, 0) scale(${scale})` },
        { transform: "translate3d(0, 0, 0) scale(1)" },
      ],
      { duration: VIDEO_FULLSCREEN_DURATION_MS, easing: "cubic-bezier(0.22, 1, 0.36, 1)" },
    );
    videoFlipAnim = anim;
    const finish = () => {
      if (videoFlipAnim !== anim) return;
      videoFlipAnim = null;
      cleanupVideoFlip?.();
      cleanupVideoFlip = null;
    };
    anim.onfinish = finish;
    anim.oncancel = finish;
  });

  $effect.pre(() => {
    const pos = snap.position;
    const playing = snap.state === "playing";
    const path = snap.path;
    const now = performance.now();
    if (path === prevSnapPath && isAudioSeekJump(prevSnapPos, prevSnapAtMs, prevSnapPlaying, pos, now)) {
      pendingAudioSeek = true;
    } else if (path !== prevSnapPath) {
      pendingAudioSeek = false;
    }
    prevSnapPath = path;
    prevSnapPos = pos;
    prevSnapPlaying = playing;
    prevSnapAtMs = now;
    snapAtMs = now;
  });

  $effect.pre(() => {
    void videoSrc;
    clearTimeout(initialSeekTimer);
    initialSeekTimer = undefined;
    videoReady = false;
    setVideoWaiting(false);
    videoFailed = false;
    videoDims = null;
    videoCrop = null;
    lastVideoSeekAtMs = 0;
    lastVideoSeekTargetSec = null;
    pendingAudioSeek = false;
  });

  function setVideoWaiting(waiting: boolean) {
    videoWaiting = waiting;
    waitingVideoSec = waiting && videoEl ? videoEl.currentTime || 0 : null;
  }

  function maybeClearVideoWaiting() {
    if (!videoEl) return;
    if (
      shouldClearVideoWaiting({
        waiting: videoWaiting,
        playing: snap.state === "playing",
        paused: videoEl.paused,
        seeking: videoEl.seeking,
        readyState: videoEl.readyState,
        currentTimeSec: videoEl.currentTime || 0,
        waitingAtSec: waitingVideoSec,
      })
    ) {
      setVideoWaiting(false);
    }
  }

  function seekVideoElement(targetSec: number, nowMs = performance.now()) {
    if (!videoEl) return;
    lastVideoSeekAtMs = nowMs;
    lastVideoSeekTargetSec = targetSec;
    pendingAudioSeek = false;
    videoEl.playbackRate = 1;
    videoEl.currentTime = targetSec;
    setVideoWaiting(true);
  }

  // Baked letterbox bars survive object-cover because cover fits the whole
  // frame. Sample the playing frame for near-black edge rows/columns so
  // theater mode can zoom past them to the actual content.
  function detectVideoCrop() {
    const el = videoEl;
    if (!el || el.readyState < 2 || el.videoWidth === 0 || el.videoHeight === 0) return;
    const w = 160;
    const h = Math.max(16, Math.round((w * el.videoHeight) / el.videoWidth));
    const canvas = document.createElement("canvas");
    canvas.width = w;
    canvas.height = h;
    const ctx = canvas.getContext("2d", { willReadFrequently: true });
    if (!ctx) return;
    let data: Uint8ClampedArray;
    try {
      ctx.drawImage(el, 0, 0, w, h);
      data = ctx.getImageData(0, 0, w, h).data;
    } catch {
      return;
    }
    const lum = (i: number) => (data[i] * 2126 + data[i + 1] * 7152 + data[i + 2] * 722) / 10000;
    const isBar = (vals: number[]) => {
      let max = 0;
      let sum = 0;
      for (const l of vals) {
        if (l > max) max = l;
        sum += l;
      }
      return max <= 24 && sum / vals.length <= 10;
    };
    const rowIsBar = (y: number) => {
      const vals: number[] = [];
      for (let x = 0; x < w; x++) vals.push(lum((y * w + x) * 4));
      return isBar(vals);
    };
    const colIsBar = (x: number) => {
      const vals: number[] = [];
      for (let y = 0; y < h; y++) vals.push(lum((y * w + x) * 4));
      return isBar(vals);
    };
    let top = 0;
    while (top < h && rowIsBar(top)) top++;
    let bottom = 0;
    while (bottom < h - top && rowIsBar(h - 1 - bottom)) bottom++;
    let left = 0;
    while (left < w && colIsBar(left)) left++;
    let right = 0;
    while (right < w - left && colIsBar(w - 1 - right)) right++;
    const vbar = Math.min(top / h, bottom / h);
    const hbar = Math.min(left / w, right / w);
    const crop = { top: vbar, bottom: vbar, left: hbar, right: hbar };
    if (crop.top > 0.4 || crop.bottom > 0.4 || crop.left > 0.4 || crop.right > 0.4) return;
    if (crop.top + crop.bottom > 0.5 || crop.left + crop.right > 0.5) return;
    if (crop.top + crop.bottom + crop.left + crop.right < 0.02) return;
    const prev = videoCrop;
    const merged = prev
      ? {
          top: Math.max(prev.top, crop.top),
          right: Math.max(prev.right, crop.right),
          bottom: Math.max(prev.bottom, crop.bottom),
          left: Math.max(prev.left, crop.left),
        }
      : crop;
    if (
      !prev ||
      merged.top !== prev.top ||
      merged.right !== prev.right ||
      merged.bottom !== prev.bottom ||
      merged.left !== prev.left
    ) {
      videoCrop = merged;
    }
  }

  function syncVideo() {
    if (!videoEl || !videoReady || videoFailed || !open || !videoSrc) return;
    const nowMs = performance.now();
    const playing = snap.state === "playing";
    const audioMs = estimateAudioMs(snap.position, snapAtMs, nowMs, playing);
    const action = computeSyncAction(audioMs, videoEl.currentTime || 0, playing, allowRateNudge);
    const seekStuck = videoEl.seeking && lastVideoSeekAtMs > 0 && nowMs - lastVideoSeekAtMs >= 6000;

    if (action.kind === "seek") {
      if (
        shouldExecuteVideoSeek({
          readyState: videoEl.readyState,
          seeking: videoEl.seeking,
          targetSec: action.targetSec,
          lastSeekAtMs: lastVideoSeekAtMs,
          lastSeekTargetSec: lastVideoSeekTargetSec,
          nowMs,
          cooldownMs: videoSeekCooldownMs,
          pendingAudioJump: pendingAudioSeek,
        })
      ) {
        seekVideoElement(action.targetSec, nowMs);
      }
    } else if (videoEl.playbackRate !== action.playbackRate) {
      videoEl.playbackRate = action.playbackRate;
    }

    if (playing) {
      if (videoEl.paused && videoEl.readyState >= 2 && (!videoEl.seeking || seekStuck)) {
        void videoEl.play().catch(() => {});
      }
    } else if (!videoEl.paused) {
      videoEl.pause();
    }
    maybeClearVideoWaiting();
  }

  function mountVideoPipeline(el: HTMLVideoElement) {
    return {
      destroy() {
        clearTimeout(initialSeekTimer);
        initialSeekTimer = undefined;
        releaseVideoElement(el);
      },
    };
  }

  $effect(() => {
    void snap.position;
    void snap.state;
    void videoReady;
    void open;
    if (!videoReady && open && videoSrc && !videoFailed && videoEl && videoEl.readyState >= 1) {
      if (pendingAudioSeek) {
        const playing = snap.state === "playing";
        const audioMs = estimateAudioMs(snap.position, snapAtMs, performance.now(), playing);
        seekVideoElement(Math.max(0, audioMs / 1000));
      } else if (snap.state === "playing" && !videoEl.seeking && videoEl.paused) {
        void videoEl.play().catch(() => {});
      }
    }
    syncVideo();
  });

  $effect(() => {
    if (!open || !videoActive || snap.state !== "playing") return;
    const id = setInterval(syncVideo, 120);
    return () => clearInterval(id);
  });

  let previewLyrics = $state<Lyrics | null>(null);
  const displayedLyrics = $derived(previewLyrics ?? lyrics);

  const lines = $derived(displayedLyrics?.lines ?? []);
  const providerCredit = $derived(lyricProviderInfo(displayedLyrics?.provider, snap.path));
  const syncLabel = $derived(displayedLyrics ? lyricSyncLabel(lines, displayedLyrics.synced) : null);
  const translateVisible = $derived($sessionState.translateLyrics ?? false);
  const hasMultiAgent = $derived(lyricHasMultiAgent(lines));
  function lineAlign(agent: string | undefined): "left" | "center" | "right" {
    if (agent === "v1000" || agent === "v2000") {
      return hasMultiAgent ? "center" : "left";
    }
    if (agent && agent !== "v1") {
      return "right";
    }
    return "left";
  }
  const unisonSongUrl = $derived(
    displayedLyrics?.provider === "unison" && displayedLyrics.unison?.videoId
      ? `https://unison.betterlyrics.org/song/${encodeURIComponent(displayedLyrics.unison.videoId)}`
      : providerCredit?.url,
  );
  const unisonCuratorUrl = $derived(
    displayedLyrics?.provider === "unison" && displayedLyrics.unison?.submitterKey
      ? `https://unison.betterlyrics.org/curator/${encodeURIComponent(displayedLyrics.unison.submitterKey)}`
      : null,
  );

  // Hold the loading state long enough for the player to park on the left and
  // the spinner to enter cleanly, then fade the spinner out before mounting
  // lyrics or moving the player to center.
  const SPINNER_MIN_MS = 480;
  const SPINNER_FADE_MS = 300;
  let spinnerMounted = false;
  let spinnerStartedAt = 0;
  let spinnerHolding = $state(false);
  let spinnerLeaving = $state(false);
  let spinnerHoldTimer: ReturnType<typeof setTimeout> | undefined;
  let spinnerTimer: ReturnType<typeof setTimeout> | undefined;
  const showSpinner = $derived(lyricsLoading || spinnerHolding || spinnerLeaving);

  $effect.pre(() => {
    clearTimeout(spinnerHoldTimer);
    clearTimeout(spinnerTimer);
    if (lyricsLoading) {
      if (!spinnerMounted) {
        spinnerStartedAt = performance.now();
      }
      spinnerMounted = true;
      spinnerHolding = false;
      spinnerLeaving = false;
      return;
    }
    if (!spinnerMounted) {
      return;
    }
    const hold = Math.max(0, SPINNER_MIN_MS - (performance.now() - spinnerStartedAt));
    if (hold > 0) {
      spinnerHolding = true;
      spinnerHoldTimer = setTimeout(() => {
        spinnerHolding = false;
        spinnerLeaving = true;
        spinnerTimer = setTimeout(() => {
          spinnerLeaving = false;
          spinnerMounted = false;
        }, SPINNER_FADE_MS);
      }, hold);
      return;
    }
    spinnerLeaving = true;
    spinnerTimer = setTimeout(() => {
      spinnerLeaving = false;
      spinnerMounted = false;
    }, SPINNER_FADE_MS);
  });

  const lyricOffsetMs = $derived(
    lyricOffsetFor(displayedLyrics?.provider, $appSettings.playback.lyrics.lyricDelayMs),
  );

  // Cap word-sweep DOM writes to ~30 fps and sleep rAF between words/lines so
  // high-refresh displays do not repaint idle frames or line-synced tracks.
  const SWEEP_INTERVAL_MS = 33;

  type WordEntry = {
    el: HTMLSpanElement;
    startMs: number;
    endMs: number;
    rtl: boolean;
    lastMaskPos: string;
  };

  let active = $state(0);
  let clockTime = $state(0);
  let clockBase = 0;
  let clockAt = 0;
  let clockPath = "";
  let clockRaf: number | undefined;
  let clockTimer: ReturnType<typeof setTimeout> | undefined;
  let lastWordPaint = 0;
  const activeWords = new Set<WordEntry>();

  const clockNow = (): number =>
    snap.state === "playing" && activeSeekTargetMs === null
      ? clockBase + (performance.now() - clockAt)
      : clockBase;

  function applyWordStyle(entry: WordEntry, t: number) {
    const pos = wordSweepBackgroundPosition(t, entry.startMs, entry.endMs, entry.rtl);
    if (pos !== entry.lastMaskPos) {
      entry.lastMaskPos = pos;
      entry.el.style.maskPosition = pos;
      entry.el.style.webkitMaskPosition = pos;
    }
  }

  function paintWords(t: number) {
    for (const entry of activeWords) {
      applyWordStyle(entry, t);
    }
  }

  function trackWord(el: HTMLSpanElement, word: LyricWord) {
    const entry: WordEntry = {
      el,
      startMs: word.startMs,
      endMs: word.endMs,
      rtl: isRTLText(word.text),
      lastMaskPos: "",
    };
    activeWords.add(entry);
    applyWordStyle(entry, clockNow() - lyricOffsetMs);

    return {
      update(next: LyricWord) {
        entry.startMs = next.startMs;
        entry.endMs = next.endMs;
        entry.rtl = isRTLText(next.text);
        entry.lastMaskPos = "";
        applyWordStyle(entry, clockNow() - lyricOffsetMs);
      },
      destroy() {
        activeWords.delete(entry);
      },
    };
  }

  function stopClock() {
    if (clockRaf !== undefined) {
      cancelAnimationFrame(clockRaf);
      clockRaf = undefined;
    }
    if (clockTimer !== undefined) {
      clearTimeout(clockTimer);
      clockTimer = undefined;
    }
  }

  function syncClock(holdJitter: boolean, forcePaint: boolean): { t: number; idx: number } {
    const t = clockNow() - lyricOffsetMs;
    const idx = activeLineAt(lines, t, active, holdJitter ? JITTER_HOLD_MS : 0);
    if (idx !== active) {
      active = idx;
    }
    if (lines[idx]?.text === instrumentalMark) {
      clockTime = t;
    }
    if (forcePaint) {
      paintWords(t);
      lastWordPaint = performance.now();
    }

    return { t, idx };
  }

  function scheduleClock(t: number, idx: number) {
    stopClock();
    if (!open || !lyricsPaneActive || snap.state !== "playing" || activeSeekTargetMs !== null) {
      return;
    }
    let wake = nextClockWakeMs(lines, idx, t);
    if (wake === null) {
      return;
    }
    if (wake > 0 && lines[idx]?.text === instrumentalMark) {
      const cur = lines[idx];
      const gapEnd = lines.slice(idx + 1).find((l) => l.timeMs >= 0 && l.text.trim() !== instrumentalMark && l.text.trim() !== "")?.timeMs ?? -1;
      if (gapEnd > cur.timeMs) {
        const span = gapEnd - cur.timeMs;
        for (const threshold of [0.05, 0.33, 0.66]) {
          const at = cur.timeMs + span * threshold;
          if (at > t) {
            wake = Math.min(wake, at - t);
            break;
          }
        }
      }
    }
    if (wake === 0) {
      clockRaf = requestAnimationFrame(stepClock);
      return;
    }
    clockTimer = setTimeout(() => {
      clockTimer = undefined;
      const next = syncClock(true, true);
      scheduleClock(next.t, next.idx);
    }, Math.ceil(wake));
  }

  function stepClock(now: number) {
    clockRaf = undefined;
    const shouldPaint = now - lastWordPaint >= SWEEP_INTERVAL_MS;
    const { t, idx } = syncClock(true, shouldPaint);
    const wake = nextClockWakeMs(lines, idx, t);
    if (wake !== 0 && !shouldPaint) {
      // Snap finished words before sleeping rAF.
      paintWords(t);
      lastWordPaint = now;
    }
    scheduleClock(t, idx);
  }

  // Re-anchor only on snapshot updates; tracking active here would stamp a stale position.
  $effect(() => {
    const heldTarget = activeSeekTargetMs;
    const pos = heldTarget ?? snap.position;
    const sameTrack = snap.path === clockPath;
    const playing = sameTrack && snap.state === "playing" && heldTarget === null;
    const now = performance.now();
    const prevNow = playing ? clockBase + (now - clockAt) : clockBase;
    clockPath = snap.path;
    clockBase = reanchorClock(prevNow, pos, sameTrack, playing);
    clockAt = now;
    untrack(() => {
      const forcePaint = !playing || clockRaf === undefined;
      const { t, idx } = syncClock(playing, forcePaint);
      if (!playing) {
        stopClock();
      } else if (clockRaf === undefined) {
        scheduleClock(t, idx);
      }
    });
  });

  // Sync active and words when lyrics mount/reload, the spinner clears, or settings change.
  $effect(() => {
    void lines;
    void lyricOffsetMs;
    void showSpinner;
    untrack(() => {
      const { t, idx } = syncClock(false, true);
      scheduleClock(t, idx);
    });
  });

  const lyricsPaneActive = $derived(lyricsVisible || previewLyrics !== null);

  $effect(() => {
    stopClock();
    if (!open || !lyricsPaneActive || snap.state !== "playing" || activeSeekTargetMs !== null) {
      if (lyricsPaneActive) {
        untrack(() => syncClock(false, true));
      }
      return;
    }
    untrack(() => {
      const { t, idx } = syncClock(false, true);
      scheduleClock(t, idx);
    });
    return stopClock;
  });

  // instrumentalMark is the line text the TTML pre-processing leaves in a long
  // instrumental gap. The pane draws notes for it instead of the character.
  const instrumentalMark = "♪";

  type LyricTier = { text: string; words?: LyricWord[] };

  // Original line first, then romaji when present; empty word texts drop from sweepSegments.
  const lyricTiers = (line: LyricLine): LyricTier[] => {
    const tiers: LyricTier[] = [{ text: line.text, words: line.words }];
    if (line.romanized) {
      tiers.push({
        text: line.romanized,
        words: line.words?.map((w) => ({ ...w, text: w.romanized ?? "" })),
      });
    }

    return tiers;
  };

  const sweepBoth = $derived($appSettings.playback.lyrics.wordSweep !== "original");
  const instrumentalProgress = $derived(
    lines[active]?.text === instrumentalMark
      ? instrumentalNoteProgress(lines, active, clockTime, instrumentalMark)
      : 0,
  );

  const queueCoverBars = $derived($appSettings.playback.queueCoverBars ?? true);
  const queueUseSpectrum = $derived(
    $spectrumConfig.enabled || $appSettings.playback.queueCoverBarsAccuracy === "accurate",
  );
  const playerToolsVisibility = $derived(
    $appSettings.playback.playerToolsVisibility === "hover" ? "hover" : "stay",
  );

  $effect(() => {
    commands.setAlbumPlayerQueueOpen(queueVisible);
  });

  $effect(() => {
    return () => {
      commands.setAlbumPlayerQueueOpen(false);
    };
  });

  const visualizerStyle = $derived($appSettings.general.visualizerStyle ?? "minimal");
  const visualizerFull = $derived($spectrumConfig.enabled && visualizerStyle === "full");
  const centerPlayer = $derived(
    $appSettings.playback.noLyricsBehaviour === "center" &&
      (!lyricsPaneActive || (!showSpinner && lines.length === 0)),
  );
  const lyricsPaneHidden = $derived(!lyricsPaneActive || centerPlayer);
  const queueAccent = $derived(readableAccent(stops[0]));
  const openQueueArtist = $derived(
    onopenArtist
      ? (path: string, artist: string, artistId = "") => onopenArtist(path, artist, artistId)
      : undefined,
  );
  const playerStageX = $derived.by(() => {
    if (centerPlayer) {
      return queueVisible ? "calc(50vw - 50% - var(--queue-pane-w) / 2)" : "calc(50vw - 50%)";
    }
    return queueVisible && !lyricsPaneHidden ? "calc(22vw - 50%)" : "calc(25vw - 50%)";
  });
  const spectrumStageX = $derived.by(() => {
    if (centerPlayer) {
      return queueVisible ? "calc(50vw - 50% - var(--queue-pane-w) / 2)" : "calc(50vw - 50%)";
    }
    return "0";
  });
  const immersiveTheaterMv = $derived($appSettings.playback.immersiveTheaterMv ?? false);
  const immersiveBackdropBlurStyle = $derived(
    $appSettings.playback.immersiveBackdropBlurStyle === "glass" ? "glass" : "normal",
  );
  const immersiveBackdropResolution = $derived(
    $appSettings.playback.immersiveBackdropResolution ?? "64",
  );
  const immersiveBackdropFrameRate = $derived(
    $appSettings.playback.immersiveBackdropFrameRate ?? "30",
  );
  const centerForNoLyrics = $derived(
    $appSettings.playback.noLyricsBehaviour === "center" && !showSpinner && lines.length === 0,
  );
  const mvDissolve = $derived(inlineVideo && immersiveTheaterMv && !centerForNoLyrics);
  const mvBackdropActive = $derived(immersiveTheaterMv && videoActive && !videoFullscreen && !$windowMinimized);
  let mvBackdropSettled = $state(false);
  $effect(() => {
    if (!mvBackdropActive) {
      mvBackdropSettled = false;
      return;
    }
    const timer = setTimeout(() => {
      mvBackdropSettled = true;
    }, 600);
    return () => clearTimeout(timer);
  });
  const videoTransform = $derived.by(() => {
    if (!mvDissolve || !videoCrop || !videoDims || !winSize.w) return undefined;
    const W = videoDims.width;
    const H = videoDims.height;
    const Bw = 0.475 * winSize.w;
    const Bh = Math.min(Bw, 0.63 * winSize.h);
    if (!W || !H || !Bw || !Bh) return undefined;
    const cw = W * (1 - videoCrop.left - videoCrop.right);
    const ch = H * (1 - videoCrop.top - videoCrop.bottom);
    if (cw <= 0 || ch <= 0) return undefined;
    const frameScale = Math.max(Bw / W, Bh / H);
    const contentScale = Math.max(Bw / cw, Bh / ch);
    const k = contentScale / frameScale;
    if (k <= 1.01) return undefined;
    const cx = (1 + videoCrop.left - videoCrop.right) / 2;
    const cy = (1 + videoCrop.top - videoCrop.bottom) / 2;
    const tx = -k * (cx - 0.5) * (W * frameScale);
    const ty = -k * (cy - 0.5) * (H * frameScale);
    return `translate3d(${tx.toFixed(1)}px, ${ty.toFixed(1)}px, 0) scale(${k.toFixed(4)})`;
  });

  $effect(() => {
    const el = videoEl;
    if (el) el.style.transform = videoTransform ?? "";
  });

  $effect(() => {
    const update = () => {
      winSize = { w: innerWidth, h: innerHeight };
    };
    update();
    addEventListener("resize", update);
    return () => removeEventListener("resize", update);
  });

  $effect(() => {
    if (!mvDissolve || !videoActive) return;
    detectVideoCrop();
    const id = setInterval(detectVideoCrop, 4000);
    return () => clearInterval(id);
  });
  // dissolveWasActive stays set through fullscreen because mvDissolve turns
  // false there. The FLIP math assumes a 16:9 inline box, so a toggle that
  // starts or ends in dissolve mode skips the animation.
  $effect(() => {
    if (mvDissolve) {
      dissolveWasActive = true;
    } else if (!videoFullscreen) {
      dissolveWasActive = false;
    }
  });

  // Keep left-0 top-0 fixed across all non-fullscreen states so cover and
  // immersive theater mode share one CSS origin and transition smoothly in both
  // directions without jumping across the viewport.
  const stageWidthClass = $derived.by(() => {
    if (videoFullscreen) {
      return "absolute inset-0 z-10";
    }
    if (mvDissolve) {
      return "player-stage absolute left-0 top-0 z-10 w-[47.5vw]";
    }
    if (videoActive) {
      if (centerPlayer) {
        return queueVisible
          ? "player-stage absolute left-0 top-0 w-[clamp(320px,42vw,760px)]"
          : "player-stage absolute left-0 top-0 w-[clamp(320px,48vw,820px)]";
      }
      return "player-stage absolute left-0 top-0 w-[clamp(300px,38vw,700px)]";
    }
    return "player-stage absolute left-0 top-0 w-[clamp(240px,min(28.2vw,50vh),520px)]";
  });
  const videoMaxH = $derived(
    centerPlayer ? "clamp(240px, 56vh, 560px)" : "clamp(220px, 52vh, 520px)",
  );
  // lyricsFade masks the bottom of the lyrics column, transparent under the
  // band and solid above it, so scrolled text dissolves into the visualizer.
  const lyricsFade = [
    "-webkit-mask-image: linear-gradient(to bottom, #000 calc(100% - 170px), transparent calc(100% - 8px))",
    "mask-image: linear-gradient(to bottom, #000 calc(100% - 170px), transparent calc(100% - 8px))",
  ].join("; ");

  let viewport: HTMLDivElement | undefined = $state();
  let lyricsListEl: HTMLDivElement | undefined = $state();
  const pairEls: Array<HTMLDivElement | undefined> = [];

  function registerPair(node: HTMLDivElement, index: number) {
    let idx = index;
    pairEls[idx] = node;
    return {
      update(nextIndex: number) {
        if (nextIndex === idx) return;
        if (pairEls[idx] === node) pairEls[idx] = undefined;
        idx = nextIndex;
        pairEls[idx] = node;
      },
      destroy() {
        if (pairEls[idx] === node) pairEls[idx] = undefined;
      },
    };
  }

  // The lyric column scrolls like a document: any wheel, touch drag or scroll
  // key hands control to the user for as long as they keep moving, and two
  // seconds after the movement stops the pane glides back to the sung line.
  // While the session is live the auto-follow stands down, so the pane never
  // fights the hand that is scrolling it.
  let userScrolling = $state(false);
  let idleTimer: ReturnType<typeof setTimeout> | undefined;

  // The glides, both the auto-follow and the two-second return are timed
  // here rather than left to CSS, so the pane's easing never fights a glide
  // the rAF loop is driving. Any user input cancels the flight immediately.
  let glideRaf: number | undefined;
  const GLIDE_MS = 700;

  function stopGlide() {
    if (glideRaf !== undefined) {
      cancelAnimationFrame(glideRaf);
      glideRaf = undefined;
    }
  }

  function glideTo(target: number) {
    if (!viewport) return;
    stopGlide();
    const vp = viewport;
    const from = vp.scrollTop;
    if (Math.abs(target - from) < 2) {
      vp.scrollTop = target;
      return;
    }
    const start = performance.now();
    // Ease in-out cubic: the pane leaves and arrives without a jerk, which a
    // single-ease curve reads as the sheet settling rather than snapping.
    const step = (now: number) => {
      const t = Math.min(1, (now - start) / GLIDE_MS);
      const eased = t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2;
      vp.scrollTop = from + (target - from) * eased;
      glideRaf = t < 1 ? requestAnimationFrame(step) : undefined;
    };
    glideRaf = requestAnimationFrame(step);
  }

  function beginUserScroll() {
    userScrolling = true;
    stopGlide();
    clearTimeout(idleTimer);
    idleTimer = setTimeout(returnToLine, 2000);
  }

  function endUserScroll() {
    userScrolling = false;
    clearTimeout(idleTimer);
  }

  function returnToLine() {
    endUserScroll();
    const el = pairEls[active];
    if (el && el.isConnected && viewport) {
      centerOn(el);
    }
  }

  // A line's scroll target puts it in the vertical centre of the pane, the
  // same spot the old transform put the active line at. The positions are
  // captured once at glide start, so mid-flight frames stay on the line
  // originally aimed at.
  function centerOn(el: HTMLElement) {
    if (!viewport) return;
    const vp = viewport.getBoundingClientRect();
    const r = el.getBoundingClientRect();
    glideTo(viewport.scrollTop + (r.top - vp.top) - vp.height / 2 + r.height / 2);
  }

  function snapCenterOn(el: HTMLElement) {
    if (!viewport) return;
    stopGlide();
    const vp = viewport.getBoundingClientRect();
    const r = el.getBoundingClientRect();
    viewport.scrollTop = Math.max(
      0,
      viewport.scrollTop + (r.top - vp.top) - vp.height / 2 + r.height / 2,
    );
  }

  // Wheel, touch and the page scroll keys arm the user session. A CSS smooth
  // scroll the pane's own gliding fires scroll events too, so raw scroll
  // events never count as user intent. The arrows and space are transport
  // keys now: the shortcut layer consumes them, so they can no longer scroll
  // the pane and must not read as browsing.
  const armKeys = new Set(["PageUp", "PageDown", "Home", "End"]);

  function onwheel(e: WheelEvent) {
    if (e.deltaY !== 0) beginUserScroll();
  }

  function onkey(e: KeyboardEvent) {
    if (armKeys.has(e.key)) beginUserScroll();
  }

  // A fresh track or preview switch clears any browse session and any flight in progress.
  $effect(() => {
    void displayedLyrics;
    endUserScroll();
    stopGlide();
  });

  // The idle timer, the glide, the spinner fade and the sweep clock must not outlive the pane.
  $effect(() => {
    return () => {
      clearTimeout(idleTimer);
      clearTimeout(spinnerHoldTimer);
      clearTimeout(spinnerTimer);
      stopGlide();
      stopClock();
    };
  });

  // Auto-follow: scroll the active line to centre whenever the song moves and
  // the user is not browsing. Clicks are handled by their own handler, which
  // seeks first, so the line the user chose has become the active one.
  $effect(() => {
    void displayedLyrics;
    if (!lyricsPaneActive) {
      stopGlide();
      return;
    }
    if (userScrolling || showSpinner) return;
    const el = pairEls[active];
    if (el && el.isConnected) {
      centerOn(el);
    }
  });

  // Re-anchor the active lyric immediately when queueVisible reflows the column
  // width or while the padding ease wraps lines, so the viewport never jumps
  // or drifts off the active line.
  function anchorActiveLyric() {
    if (!lyricsPaneActive || userScrolling || showSpinner || glideRaf !== undefined) return;
    const el = pairEls[active];
    if (el && el.isConnected) {
      snapCenterOn(el);
    }
  }

  let prevQueueVisible = untrack(() => queueVisible);
  $effect(() => {
    const nextQueue = queueVisible;
    if (nextQueue === prevQueueVisible) return;
    prevQueueVisible = nextQueue;
    untrack(() => {
      if (!lyricsPaneActive || userScrolling || showSpinner) return;
      const el = pairEls[active];
      if (el && el.isConnected) {
        snapCenterOn(el);
      }
    });
  });

  $effect(() => {
    const list = lyricsListEl;
    if (!list || typeof ResizeObserver === "undefined") return;
    let first = true;
    const ro = new ResizeObserver(() => {
      // Skip initial observe fire; the active-line $effect handles mount positioning.
      if (first) {
        first = false;
        return;
      }
      untrack(anchorActiveLyric);
    });
    ro.observe(list);
    return () => ro.disconnect();
  });

  // The pointer dims out when the mouse rests: the artwork shows clean while
  // the hand is still. Any input, a move, a press, a wheel turn or a key
  // wakes it again.
  const CURSOR_IDLE_MS = 2000;
  let cursorIdle = $state(false);
  let cursorTimer: ReturnType<typeof setTimeout> | undefined;

  const modalBlockingIdle = () => switchLyricsModalOpen || hasActiveModal();

  function wakeCursor() {
    cursorIdle = false;
    clearTimeout(cursorTimer);
    if (modalBlockingIdle()) {
      return;
    }
    cursorTimer = setTimeout(() => {
      if (!modalBlockingIdle()) {
        cursorIdle = true;
      }
    }, CURSOR_IDLE_MS);
  }

  let sheetEl = $state<HTMLDivElement | null>(null);
  let enterRaf = 0;

  function cancelEnterRaf() {
    if (enterRaf !== 0) {
      cancelAnimationFrame(enterRaf);
      enterRaf = 0;
    }
  }

  function handleSheetAnimationEnd(e: AnimationEvent) {
    if (e.target !== e.currentTarget || e.animationName !== "sheet-in" || !open) {
      return;
    }
    cancelEnterRaf();
    // Wait one compositor frame after animationend so the final translateY(0)
    // frame has painted before the caller hides the background shell.
    enterRaf = requestAnimationFrame(() => {
      enterRaf = 0;
      if (open) onentered();
    });
  }

  function handleSheetTransitionEnd(e: TransitionEvent) {
    if (e.target !== e.currentTarget || e.propertyName !== "transform" || open) {
      return;
    }
    onexited();
  }

  $effect(() => {
    const el = sheetEl;
    if (!el) return;
    if (open) {
      if (
        getComputedStyle(el).animationName === "none" ||
        window.matchMedia?.("(prefers-reduced-motion: reduce)").matches
      ) {
        onentered();
      }
    } else {
      cancelEnterRaf();
      if (
        getComputedStyle(el).transitionDuration === "0s" ||
        window.matchMedia?.("(prefers-reduced-motion: reduce)").matches
      ) {
        onexited();
      }
    }
    return cancelEnterRaf;
  });

  let switchLyricsModalOpen = $state(false);
  const lyricsProviderOrder = $derived(
    resolveLyricsProviderOrder($appSettings.playback.lyrics),
  );
  let switchLyricsToolsMenu = $derived({
    lyrics: [
      {
        kind: "item" as const,
        label: "Switch lyrics",
        icon: ArrowsLeftRightIcon,
        weight: "regular" as const,
        run: () => {
          switchLyricsModalOpen = true;
        },
      },
    ],
  });

  // The idle clock runs from the moment the sheet is up and is torn down with
  // it, so a closing sheet never leaves the pointer hidden.
  wakeCursor();
  $effect(() => {
    void switchLyricsModalOpen;
    wakeCursor();
  });
  $effect(() => {
    if (!open) {
      wakeCursor();
      switchLyricsModalOpen = false;
      previewLyrics = null;
    }
    return () => clearTimeout(cursorTimer);
  });
</script>

<svelte:window
  onmousemove={wakeCursor}
  onpointerdown={wakeCursor}
  onwheel={wakeCursor}
  onkeydown={wakeCursor}
/>

{#snippet tier(text: string, words: LyricWord[] | undefined, swept: boolean)}
  {#if swept && words && words.length > 0}
    {@const segments = sweepSegments(text, words)}
    {#if segments}
      {#each segments as segment, j (j)}
        {#if segment.word}
          <span
            class="lyric-word"
            class:lyric-word-rtl={isRTLText(segment.text)}
            use:trackWord={segment.word}
          >{segment.text}</span>
        {:else}{segment.text}{/if}
      {/each}
    {:else}
      {text}
    {/if}
  {:else}
    {text}
  {/if}
{/snippet}

<div
  bind:this={sheetEl}
  class="album-sheet relative h-full w-full overflow-clip text-fg"
  class:open
  class:cursor-idle={cursorIdle && !switchLyricsModalOpen}
  style="background:{background}; --video-fs-duration:{VIDEO_FULLSCREEN_DURATION_MS}ms"
  onanimationend={handleSheetAnimationEnd}
  ontransitionend={handleSheetTransitionEnd}
>
  {#if bgGenerator === "image" && (heldCoverId !== "" || mvBackdropActive)}
    {#if heldCoverId !== "" && !videoFullscreen && !mvBackdropSettled && !$windowMinimized}
      <PlayerBackdrop
        src={`/art/bg/${heldCoverId}`}
        active={open && snap.state === "playing" && !videoFullscreen && !mvBackdropActive && !$windowMinimized}
        useShader={bgShader}
      />
    {/if}
    {#if mvBackdropActive}
      <VideoBackdrop
        video={videoEl}
        active={open && !videoFullscreen && !$windowMinimized}
        blurStyle={immersiveBackdropBlurStyle}
        resolution={immersiveBackdropResolution}
        frameRate={immersiveBackdropFrameRate}
      />
    {/if}
    <div
      class="pointer-events-none absolute inset-0"
      style="background: linear-gradient(180deg, rgba(0, 0, 0, 0.18) 0%, rgba(0, 0, 0, 0.62) 100%);"
      aria-hidden="true"
    ></div>
  {/if}

  <div
    class="video-fs-backdrop pointer-events-none absolute inset-0 bg-black {videoFullscreen ? 'opacity-100' : 'opacity-0'}"
    aria-hidden="true"
  ></div>

  <div
    class="absolute right-[13px] top-[13px] z-20 flex items-center gap-1.5 {videoFullscreen
      ? `transition-opacity duration-200 ${cursorIdle ? 'pointer-events-none opacity-0' : 'opacity-100'}`
      : ''}"
  >
    {#if videoFullscreen}
      <button
        type="button"
        class="dock-btn dock-chip grid size-8 place-items-center rounded-md text-fg transition-colors"
        aria-label="Exit fullscreen"
        title="Exit fullscreen (F)"
        onclick={() => (videoFullscreen = false)}
      >
        <CornersIn size="18" weight="bold" />
      </button>
    {/if}
    <button
      class="dock-btn dock-chip grid size-8 place-items-center rounded-md text-fg transition-colors"
      aria-label="Close the full player"
      title="Close"
      onclick={onclose}
    >
      <CaretDown size="18" weight="bold" />
    </button>
  </div>

  <div
    bind:this={stageEl}
    class={stageWidthClass}
    style={videoFullscreen
      ? undefined
      : mvDissolve
        ? "transform: translate3d(0px, 0px, 0);"
        : `transform: translate3d(${playerStageX}, calc(50vh - 50%), 0)`}
  >
      <div
        bind:this={mediaEl}
        class={videoFullscreen
          ? "contents"
          : `stage-media relative mx-auto overflow-hidden ${mvDissolve ? "" : inlineVideo ? "bg-black/40" : ""}`}
        style:width={videoFullscreen
          ? undefined
          : mvDissolve
            ? "100%"
            : inlineVideo
              ? `min(100%, calc(${videoMaxH} * ${videoAspectRatio}))`
              : "100%"}
        style:height={videoFullscreen
          ? undefined
          : mvDissolve
            ? "min(47.5vw, 63vh)"
            : !videoActive
              ? "clamp(240px, min(28.2vw, 50vh), 520px)"
              : undefined}
        style:aspect-ratio={videoFullscreen
          ? undefined
          : mvDissolve
            ? "auto"
            : inlineVideo
              ? videoAspect
              : undefined}
        style:border-radius={videoFullscreen
          ? undefined
          : mvDissolve || inlineVideo
            ? "0px"
            : "16px"}
      >
      {#if videoFullscreen}
        {#if !videoActive}
          <div class="grid h-full w-full place-items-center" aria-hidden={!videoLoading}>
            {#if videoLoading}
              <LoadingSpinner size={32} label="Loading video" />
            {/if}
          </div>
        {/if}
      {:else}
        <div
          class="absolute inset-0 transition-opacity duration-300 {videoActive
            ? 'pointer-events-none opacity-0'
            : 'opacity-100'}"
          aria-hidden={videoActive}
        >
          <Cover id={heldCoverId} alt={snap.album} size={520} radius={0} fill class="h-full w-full" />
          {#if videoLoading && !videoActive}
            <div
              class="pointer-events-none absolute inset-0 grid place-items-center bg-black/35"
              aria-hidden="true"
            >
              <LoadingSpinner size={28} label="Loading video" />
            </div>
          {/if}
        </div>
      {/if}
      {#if videoSrc && !videoFailed}
        <div
          bind:this={videoWrapEl}
          class={videoFullscreen
            ? videoActive
              ? "absolute inset-0 overflow-hidden"
              : "pointer-events-none absolute h-px w-px overflow-hidden opacity-0"
            : `group absolute inset-0 overflow-hidden transition-opacity duration-300 ${
                videoActive ? "opacity-100" : "pointer-events-none opacity-0"
              }`}
        >
        <div class={mvDissolve ? "mv-mask-bottom absolute inset-0" : "h-full w-full"}>
          <div class={mvDissolve ? "mv-mask-right h-full w-full" : "h-full w-full"}>
        {#key videoSrc}
          <video
            bind:this={videoEl}
            use:mountVideoPipeline
            src={videoSrc}
            muted
            playsinline
            preload="metadata"
            class={`h-full w-full ${mvDissolve ? "object-cover" : "object-contain"}`}
            ondblclick={() => {
              if (videoActive) {
                videoFullscreen = !videoFullscreen;
              }
            }}
            onloadedmetadata={() => {
              if (!videoEl) return;
              if (videoEl.videoWidth > 0 && videoEl.videoHeight > 0) {
                videoDims = { width: videoEl.videoWidth, height: videoEl.videoHeight };
              }
              const playing = snap.state === "playing";
              const audioMs = estimateAudioMs(snap.position, snapAtMs, performance.now(), playing);
              const action = computeSyncAction(audioMs, videoEl.currentTime || 0, playing, allowRateNudge);
              if (action.kind === "seek" && !videoEl.seeking) {
                seekVideoElement(action.targetSec);
                clearTimeout(initialSeekTimer);
                initialSeekTimer = setTimeout(() => {
                  initialSeekTimer = undefined;
                  if (videoEl && !videoReady && !videoFailed && videoEl.readyState >= 2) {
                    videoReady = true;
                    setVideoWaiting(videoEl.seeking);
                    syncVideo();
                  }
                }, 2500);
              } else if (playing && videoEl.paused) {
                void videoEl.play().catch(() => {});
              }
            }}
            oncanplay={() => {
              if (videoEl?.seeking) return;
              clearTimeout(initialSeekTimer);
              initialSeekTimer = undefined;
              videoReady = true;
              setVideoWaiting(false);
              syncVideo();
            }}
            onplaying={() => {
              if (!videoEl?.seeking) {
                setVideoWaiting(false);
              }
            }}
            ontimeupdate={maybeClearVideoWaiting}
            onseeking={() => {
              setVideoWaiting(true);
            }}
            onwaiting={() => {
              setVideoWaiting(true);
            }}
            onseeked={() => {
              clearTimeout(initialSeekTimer);
              initialSeekTimer = undefined;
              setVideoWaiting(false);
              if (videoEl && videoEl.readyState >= 2) {
                videoReady = true;
              }
              syncVideo();
            }}
            onerror={() => {
              clearTimeout(initialSeekTimer);
              initialSeekTimer = undefined;
              videoFailed = true;
              videoReady = false;
              setVideoWaiting(false);
            }}
          ></video>
        {/key}
          </div>
        </div>
          {#if videoActive && videoWaiting}
            <div
              class={`pointer-events-none absolute inset-0 grid place-items-center ${mvDissolve ? "" : "bg-black/35"}`}
              aria-hidden="true"
            >
              <LoadingSpinner size={28} label="Buffering video" />
            </div>
          {/if}
          {#if videoActive && !videoFullscreen}
            <button
              type="button"
              class="dock-btn dock-chip absolute right-2 bottom-2 z-10 grid size-8 place-items-center rounded-md bg-black/55 text-fg opacity-0 transition-opacity {cursorIdle
                ? 'pointer-events-none'
                : 'group-hover:opacity-100'} focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
              aria-label="Fullscreen video"
              title="Fullscreen (F)"
              onclick={() => (videoFullscreen = true)}
            >
              <CornersOut size="16" weight="bold" />
            </button>
          {/if}
        </div>
      {/if}
      </div>

      <div
        class={videoFullscreen
          ? `video-fs-hud absolute bottom-0 left-0 z-10 bg-gradient-to-t from-black/85 via-black/45 to-transparent px-6 pt-16 pb-5 ${cursorIdle ? 'pointer-events-none opacity-0' : 'opacity-100'}`
          : `stage-controls relative z-10 ${mvDissolve ? 'px-6' : 'px-0'}`}
        class:queue-open={videoFullscreen && queueVisible}
      >
      <div class="{videoFullscreen ? '' : 'mt-[clamp(12px,1.6vh,20px)]'} flex items-center gap-2">
        <div class="min-w-0 flex-1">
          <Marquee
            text={snap.title || "Nothing playing"}
            selectable={snap.title !== ""}
            class="font-display {inlineVideo
              ? 'text-[clamp(22px,1.85vw,34px)]'
              : 'text-[clamp(20px,1.55vw,28px)]'} font-[600] leading-tight"
          />
        </div>
        <button
          type="button"
          class="dock-btn dock-chip -mr-[0.4em] -my-[0.3em] grid size-[1.7em] shrink-0 place-items-center rounded-md {inlineVideo
            ? 'text-[clamp(20px,1.7vw,28px)]'
            : 'text-[clamp(18px,1.45vw,22px)]'} text-fg transition-[color,opacity,background-color] hover:opacity-100 disabled:text-disabled disabled:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
          class:opacity-65={!liked}
          disabled={snap.path === ""}
          aria-label={liked ? "Unlike" : "Like"}
          title={liked ? "Unlike" : "Like"}
          aria-pressed={liked}
          onclick={onlike}
        >
          <Heart size="1em" weight={liked ? "fill" : "regular"} />
        </button>
      </div>
      {#if onopenArtist && snap.path.startsWith("ytm:") && snap.artist}
        <ArtistLinks
          artists={snap.artists}
          fallbackText={snap.artist}
          class="mt-1 block max-w-full truncate text-left {inlineVideo
            ? 'text-[clamp(13px,1.1vw,19px)]'
            : 'text-[clamp(12px,0.95vw,16px)]'} leading-tight text-fg/56"
          onselect={(artist) => onopenArtist(snap.path, artist.name, artist.id || (snap.artists?.length ? "" : snap.artistId))}
        />
      {:else}
        <p
          class="mt-1 truncate {inlineVideo
            ? 'text-[clamp(13px,1.1vw,19px)]'
            : 'text-[clamp(12px,0.95vw,16px)]'} leading-tight text-fg/56"
        >
          {snap.artist}
        </p>
      {/if}

      <div
        class="flex items-center justify-between tabular-nums {inlineVideo
          ? 'mt-[clamp(14px,1.8vh,22px)] text-[clamp(11px,0.92vw,15px)]'
          : 'mt-[clamp(12px,1.6vh,20px)] text-[clamp(10px,0.8vw,13px)]'}"
      >
        <span>{formatTime(position)}</span>
        <span>{formatTime(remaining)}</span>
      </div>
      <div class="mt-0">
        <SeekBar
          position={snap.position}
          {duration}
          {buffered}
          {seekLoading}
          seekTarget={activeSeekTargetMs}
          tone="fg"
          onseek={(ms) => onseek(ms)}
        />
      </div>

      <div
        class="mx-auto flex max-w-full items-center justify-between {inlineVideo
          ? 'mt-[clamp(10px,1.3vh,16px)] w-[clamp(280px,28vw,460px)] text-[clamp(28px,2.5vw,40px)]'
          : 'mt-[clamp(8px,1.1vh,14px)] w-[clamp(240px,22vw,340px)] text-[clamp(24px,2.05vw,32px)]'}"
      >
        <button
          class="dock-btn dock-chip -m-[0.22em] grid size-[1.5em] place-items-center rounded-md text-fg transition-[color,opacity,background-color] hover:opacity-100 disabled:text-disabled disabled:opacity-100"
          class:opacity-50={!snap.shuffled}
          disabled={queue.length === 0}
          aria-label={snap.shuffled ? "Shuffle on" : "Shuffle off"}
          aria-pressed={snap.shuffled}
          title={snap.shuffled ? "Shuffle on" : "Shuffle off"}
          onclick={() => {
            const next = !snap.shuffled;
            commands.shuffle(next);
            showShuffleToast(next);
          }}
        >
          <ShuffleIcon active={snap.shuffled} size="1em" />
        </button>
        <button
          class="dock-btn -m-[0.22em] grid size-[1.5em] place-items-center text-fg transition-colors disabled:text-disabled"
          disabled={queue.length === 0}
          aria-label="Previous track"
          onclick={() => commands.prev()}
        >
          <SkipBack size="1em" weight="fill" />
        </button>
        <div class="relative -m-[0.16em] grid size-[1.65em] place-items-center">
          {#if seekLoading}
            <div
              class="grid size-full place-items-center text-fg"
              role="status"
              aria-live="polite"
              aria-label="Buffering seek target"
            >
              <LoadingSpinner inline size={inlineVideo ? 26 : 22} />
            </div>
            {#if downloadProgress}
              <span
                class="pointer-events-none absolute left-1/2 top-full mt-1 -translate-x-1/2 whitespace-nowrap text-[11px] leading-none tabular-nums text-fg/70"
              >
                {downloadProgress}
              </span>
            {/if}
          {:else if retrying}
            <div
              class="grid size-full place-items-center text-fg"
              role="status"
              aria-live="polite"
              aria-label="Retrying connection"
            >
              <LoadingSpinner inline size={inlineVideo ? 26 : 22} />
            </div>
          {:else if buffering}
            <div
              class="grid size-full place-items-center text-fg"
              role="status"
              aria-live="polite"
              aria-label="Buffering audio"
            >
              <LoadingSpinner inline size={inlineVideo ? 26 : 22} />
            </div>
            {#if downloadProgress}
              <span
                class="pointer-events-none absolute left-1/2 top-full mt-1 -translate-x-1/2 whitespace-nowrap text-[11px] leading-none tabular-nums text-fg/70"
              >
                {downloadProgress}
              </span>
            {/if}
          {:else}
            <button
              class="dock-btn dock-chip grid size-[1.65em] place-items-center rounded-md text-fg transition-colors disabled:text-disabled"
              disabled={queue.length === 0}
              aria-label={snap.state === "playing" ? "Pause" : "Play"}
              onclick={() => commands.togglePause()}
            >
              {#if snap.state === "playing"}
                <Pause size="1.3em" weight="fill" />
              {:else}
                <Play size="1.3em" weight="fill" class="-translate-x-[1.5px]" />
              {/if}
            </button>
          {/if}
        </div>
        <button
          class="dock-btn -m-[0.22em] grid size-[1.5em] place-items-center text-fg transition-colors disabled:text-disabled"
          disabled={queue.length === 0}
          aria-label="Next track"
          onclick={() => commands.next()}
        >
          <SkipForward size="1em" weight="fill" />
        </button>
        <button
          class="dock-btn dock-chip -m-[0.22em] grid size-[1.5em] place-items-center rounded-md text-fg transition-[color,opacity,background-color] hover:opacity-100 disabled:text-disabled disabled:opacity-100"
          class:opacity-50={snap.repeat === "off"}
          aria-label={repeatLabel(snap.repeat)}
          aria-pressed={snap.repeat !== "off"}
          title={repeatLabel(snap.repeat)}
          onclick={() => commands.setRepeat(cycleRepeatMode(snap.repeat))}
        >
          <RepeatIcon mode={snap.repeat} size="1em" />
        </button>
      </div>
      {#if audioQualityLabel !== "" && !((seekLoading || buffering) && downloadProgress !== "")}
        <div class="mt-[clamp(12px,1.6vh,20px)] flex justify-center">
          <span
            class="rounded-md bg-fg/10 px-2.5 py-1 text-[11px] font-medium leading-none tabular-nums text-muted"
          >
            {audioQualityLabel}
          </span>
        </div>
      {/if}
      </div>
    </div>

  <div
    class="lyrics-pane absolute inset-y-0 left-[44%] right-0 {lyricsPaneHidden || videoFullscreen ? 'pointer-events-none opacity-0' : 'opacity-100'}"
    class:queue-open={queueVisible}
    class:mv-open={mvDissolve}
    aria-hidden={lyricsPaneHidden || videoFullscreen}
  >
    <!-- A scroll container: the touch and key handlers exist to detect the
         user taking over the scroll, not to change the page. -->
    <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
    <div
      bind:this={viewport}
      class="scroll-none h-full overflow-y-auto overscroll-contain [overflow-anchor:none]"
      style={visualizerFull ? lyricsFade : ""}
      role="region"
      aria-label="Lyrics"
      tabindex="-1"
      onwheel={onwheel}
      ontouchmove={beginUserScroll}
      onkeydown={onkey}
    >
      {#if showSpinner}
        <div
          class="flex h-full items-center justify-center transition-opacity duration-[180ms] ease-in-out"
          class:opacity-0={spinnerLeaving}
          class:opacity-100={!spinnerLeaving}
          in:fade={{ duration: 240, delay: 120 }}
        >
          <LoadingSpinner label="Fetching the lyrics for you..." />
        </div>
      {:else if !centerPlayer && lines.length === 0}
        <div
          class="flex h-full items-center pl-2 text-[12px] text-fg/50"
          in:fade={{ duration: SPINNER_FADE_MS }}
        >
          No lyrics for this track.
        </div>
      {:else if lines.length > 0}
        <div
          bind:this={lyricsListEl}
          class="flex flex-col gap-[clamp(20px,2.6vh,34px)] py-[calc(50vh-22px)] pl-2 pr-[clamp(8px,2vw,40px)]"
          in:fade={{ duration: SPINNER_FADE_MS }}
        >
          {#each lines as line, i (line.timeMs + ":" + i)}
            {@const tiers = lyricTiers(line)}
            {@const align = lineAlign(line.agent)}
            <div
              use:registerPair={i}
              class="flex flex-col gap-[2px]"
              class:items-end={align === "right"}
              class:items-center={align === "center"}
              class:text-right={align === "right"}
              class:text-center={align === "center"}
              class:lyric-line-active={i === active}
              class:opacity-100={i === active}
              class:opacity-[0.28]={i !== active}
            >
              {#if line.timeMs >= 0}
                <!-- A timed line is a seek control: choosing it jumps the track
                     to that second, ends any browse session and centres the
                     chosen line. -->
                <button
                  class="cursor-pointer rounded-md border-0 bg-transparent p-0 font-jp text-[clamp(24px,2.3vw,40px)] font-medium leading-[1.4] text-inherit transition-opacity hover:opacity-80 {align ===
                  'right'
                    ? 'text-right'
                    : align === 'center'
                      ? 'text-center'
                      : 'text-left'}"
                  onclick={() => {
                    const target = seekTargetMs(line.timeMs, lyricOffsetMs);
                    lyricSeekHold = { path: snap.path, targetMs: target };
                    active = i;
                    clockPath = snap.path;
                    clockBase = target;
                    clockAt = performance.now();
                    stopClock();
                    paintWords(target - lyricOffsetMs);
                    onseek(target);
                    endUserScroll();
                    const el = pairEls[i];
                    if (el && el.isConnected) centerOn(el);
                  }}
                >
                  {#if line.text === instrumentalMark}
                    <span class="inline-flex items-center gap-[2px]" aria-hidden="true">
                      {#if i === active}
                        {#each [0.05, 0.33, 0.66] as threshold (threshold)}
                          <span
                            class="inline-flex transition-[opacity,transform] duration-300 ease-out"
                            class:opacity-100={instrumentalProgress >= threshold}
                            class:scale-100={instrumentalProgress >= threshold}
                            class:opacity-35={instrumentalProgress < threshold}
                            class:scale-75={instrumentalProgress < threshold}
                          >
                            <MusicNote size="1em" weight="fill" />
                          </span>
                        {/each}
                      {:else}
                        <MusicNote size="1em" weight="fill" />
                        <MusicNote size="1em" weight="fill" />
                        <MusicNote size="1em" weight="fill" />
                      {/if}
                    </span>
                  {:else}
                    <span class="block">{@render tier(tiers[0].text, tiers[0].words, i === active)}</span>
                    {#if tiers[1]}
                      <span class="mt-[3px] block font-jp text-[clamp(15px,1.45vw,24px)] font-normal italic leading-[1.4] text-fg/56">
                        {@render tier(tiers[1].text, tiers[1].words, i === active && sweepBoth)}
                      </span>
                    {/if}
                    {#if line.background?.text}
                      <span class="mt-[2px] block font-jp text-[clamp(16px,1.5vw,26px)] font-medium leading-[1.4] text-fg/65">
                        {@render tier(line.background.text, line.background.words, i === active)}
                      </span>
                    {/if}
                  {/if}
                </button>
              {:else}
                <p class="font-jp text-[clamp(24px,2.3vw,40px)] font-medium leading-[1.4]">
                  {@render tier(tiers[0].text, tiers[0].words, false)}
                </p>
                {#if tiers[1]}
                  <p class="mt-[3px] font-jp text-[clamp(15px,1.45vw,24px)] font-normal italic leading-[1.4] text-fg/56">
                    {@render tier(tiers[1].text, tiers[1].words, false)}
                  </p>
                {/if}
                {#if line.background?.text}
                  <p class="mt-[2px] font-jp text-[clamp(16px,1.5vw,26px)] font-medium leading-[1.4] text-fg/65">
                    {@render tier(line.background.text, line.background.words, false)}
                  </p>
                {/if}
              {/if}
              {#if translateVisible && line.translation}
                <p
                  class="text-[clamp(15px,1.45vw,24px)] font-semibold leading-[1.4]"
                  class:opacity-[0.65]={i === active}
                  class:opacity-20={i !== active}
                >
                  {line.translation}
                </p>
              {/if}
            </div>
          {/each}
          {#if providerCredit}
            {@const creditUrl = unisonSongUrl || providerCredit.url}
            <p class="mt-6 text-center text-[13px] text-fg/50">
              Lyrics provided by
              {#if creditUrl}<a
                href={creditUrl}
                class="underline decoration-fg/30 underline-offset-2 transition-colors hover:text-fg/85 hover:decoration-fg/70 focus-visible:rounded-sm focus-visible:text-fg/85 focus-visible:outline focus-visible:outline-1 focus-visible:outline-fg/60"
                onclick={(e) => {
                  e.preventDefault();
                  void Browser.OpenURL(creditUrl);
                }}
              >{providerCredit.name}</a>{:else}{providerCredit.name}{/if}{#if displayedLyrics?.provider === "unison" && displayedLyrics.unison?.submitter}, submitted by {#if unisonCuratorUrl}<a
                href={unisonCuratorUrl}
                class="underline decoration-fg/30 underline-offset-2 transition-colors hover:text-fg/85 hover:decoration-fg/70 focus-visible:rounded-sm focus-visible:text-fg/85 focus-visible:outline focus-visible:outline-1 focus-visible:outline-fg/60"
                onclick={(e) => {
                  e.preventDefault();
                  void Browser.OpenURL(unisonCuratorUrl);
                }}
              >{displayedLyrics.unison.submitter}</a>{:else}{displayedLyrics.unison.submitter}{/if}{/if}{#if syncLabel} ({syncLabel}){/if}
            </p>
          {/if}
        </div>
      {/if}
    </div>
    {#if visualizerFull}
      <!-- The lyrics run on behind the band; this veil blurs them strongest at
           the bottom and lets go upward, so the join reads as depth. -->
      <div
        class="pointer-events-none absolute inset-x-0 bottom-0"
        style="height: 168px; -webkit-backdrop-filter: blur(7px); backdrop-filter: blur(7px); -webkit-mask-image: linear-gradient(to top, #000 0%, rgba(0, 0, 0, 0.7) 45%, transparent 100%); mask-image: linear-gradient(to top, #000 0%, rgba(0, 0, 0, 0.7) 45%, transparent 100%);"
        aria-hidden="true"
      ></div>
    {/if}
  </div>

  <!-- The visualizer: full runs across the bottom of the sheet, minimal keeps
       the strip under the art column. -->
  {#if $spectrumConfig.enabled && !videoFullscreen}
    {#if visualizerFull}
      <div class="pointer-events-none absolute inset-x-0 bottom-0">
        <Spectrum height={72} opacity={0.5} chrome={false} />
      </div>
    {:else}
      <div
        class="player-stage pointer-events-none absolute left-0 bottom-0 w-[calc(50%-1.5rem)]"
        style="transform: translate3d({spectrumStageX}, 0, 0)"
      >
        <Spectrum height={72} opacity={0.5} chrome={false} />
      </div>
    {/if}
  {/if}

  {#if videoFullscreen && lyricsPaneActive && active >= 0 && lines[active] && lines[active].text !== instrumentalMark}
    {@const activeLine = lines[active]}
    {@const activeTiers = lyricTiers(activeLine)}
    <div
      class="video-fs-lyrics pointer-events-none absolute left-0 z-10 flex justify-center px-6 {cursorIdle
        ? 'bottom-5'
        : 'bottom-[clamp(132px,19vh,168px)]'}"
      class:queue-open={queueVisible}
      aria-live="off"
    >
      <div
        class="max-w-[min(92%,680px)] rounded-lg bg-black/45 px-3.5 py-1.5 text-center backdrop-blur-[6px]"
      >
        <p class="font-jp text-[clamp(13px,1.2vw,17px)] font-medium leading-[1.35] text-fg">
          {@render tier(activeTiers[0].text, activeTiers[0].words, true)}
        </p>
        {#if activeTiers[1]}
          <p class="mt-0.5 font-jp text-[clamp(11px,0.95vw,13px)] font-normal italic leading-[1.3] text-fg/75">
            {@render tier(activeTiers[1].text, activeTiers[1].words, sweepBoth)}
          </p>
        {/if}
        {#if translateVisible && activeLine.translation}
          <p class="mt-0.5 text-[clamp(11px,0.95vw,13px)] font-medium leading-[1.3] text-fg/75">
            {activeLine.translation}
          </p>
        {/if}
      </div>
    </div>
  {/if}

  <AlbumPlayerQueue
    open={queueVisible}
    rows={queue}
    {upNext}
    {autoMixDisabled}
    {autoMixLoading}
    playing={snap.state === "playing"}
    {liked}
    showCoverBars={queueCoverBars}
    useSpectrumBars={queueUseSpectrum}
    accent={queueAccent}
    fadeBottom={visualizerFull}
    translucentBg={videoFullscreen}
    onplay={(i) => commands.playIndex(i)}
    onplayUpNext={(i) => commands.playUpNext(i)}
    onpromoteUpNext={(indices, to) => commands.promoteUpNextIndices(indices, to)}
    onmoveUpNext={(from, to) => commands.moveUpNext(from, to)}
    onmoveUpNextGroup={(indices, to) => commands.moveUpNextIndices(indices, to)}
    onmove={(from, to) => commands.moveQueue(from, to)}
    onmoveGroup={(indices, to) => commands.moveQueueIndices(indices, to)}
    onremoveGroup={(indices) => commands.removeQueueIndices(indices)}
    ontoggleAutoMix={(disabled) => commands.setAutoMixDisabled(disabled)}
    onopenArtist={openQueueArtist}
    {oncreatePlaylist}
  />

  <div
    class="transition-opacity duration-200 {videoFullscreen && cursorIdle ? 'pointer-events-none opacity-0' : 'opacity-100'}"
  >
    <AlbumPlayerTools
      bind:lyricsActive={lyricsVisible}
      bind:queueActive={queueVisible}
      translateActive={$sessionState.translateLyrics ?? false}
      {translateLoading}
      visibility={playerToolsVisibility}
      contextMenus={switchLyricsToolsMenu}
      ontranslatechange={(on) => commands.setTranslateLyrics(on)}
      {oneffects}
      {onsettings}
    />
  </div>

  {#if switchLyricsModalOpen}
    <SwitchLyricsModal
      trackPath={snap.path}
      activeProvider={lyrics?.provider ?? ""}
      currentDoc={lyrics}
      providerOrder={lyricsProviderOrder}
      promoteOnSelect={$appSettings.playback.lyrics.switchSelectAction === "promote"}
      onpreview={(doc) => {
        previewLyrics = doc;
      }}
      onselected={(doc, path) => {
        // A track switch while the select call was in flight fences the
        // commit: the sheet belongs to the track it was picked for.
        if (path !== snap.path) {
          return;
        }
        previewLyrics = null;
        onlyricschange(doc);
      }}
      onclose={() => {
        previewLyrics = null;
        switchLyricsModalOpen = false;
      }}
    />
  {/if}
</div>

<style>
  .album-sheet {
    --queue-pane-w: clamp(256px, 21vw, 310px);
    --queue-duration: 120ms;
    --queue-enter-ease: cubic-bezier(0, 0, 0.58, 1);
    --queue-exit-ease: cubic-bezier(0.42, 0, 1, 1);
  }

  .video-fs-backdrop {
    transition: opacity var(--video-fs-duration, 420ms) cubic-bezier(0.22, 1, 0.36, 1);
  }

  .video-fs-hud {
    right: 0;
    transition:
      opacity 200ms ease,
      right var(--queue-duration) var(--queue-exit-ease);
  }

  .video-fs-hud.queue-open {
    right: var(--queue-pane-w);
    transition:
      opacity 200ms ease,
      right var(--queue-duration) var(--queue-enter-ease);
  }

  .video-fs-lyrics {
    right: 0;
    transition:
      bottom 200ms ease-out,
      opacity 200ms ease-out,
      right var(--queue-duration) var(--queue-exit-ease);
  }

  .video-fs-lyrics.queue-open {
    right: var(--queue-pane-w);
    transition:
      bottom 200ms ease-out,
      opacity 200ms ease-out,
      right var(--queue-duration) var(--queue-enter-ease);
  }

  .player-stage {
    will-change: transform;
    backface-visibility: hidden;
    transition:
      transform 420ms cubic-bezier(0.22, 1, 0.36, 1),
      width 420ms cubic-bezier(0.22, 1, 0.36, 1);
  }

  .stage-media {
    transition:
      height 420ms cubic-bezier(0.22, 1, 0.36, 1),
      border-radius 420ms cubic-bezier(0.22, 1, 0.36, 1);
  }

  .stage-controls {
    transition: padding 420ms cubic-bezier(0.22, 1, 0.36, 1);
  }

  .mv-mask-right {
    -webkit-mask-image: linear-gradient(
      to right,
      #000 0,
      #000 calc(100% - 280px),
      rgb(0 0 0 / 0.5) calc(100% - 140px),
      transparent calc(100% - 2px)
    );
    mask-image: linear-gradient(
      to right,
      #000 0,
      #000 calc(100% - 280px),
      rgb(0 0 0 / 0.5) calc(100% - 140px),
      transparent calc(100% - 2px)
    );
    -webkit-mask-repeat: no-repeat;
    mask-repeat: no-repeat;
  }

  .mv-mask-bottom {
    -webkit-mask-image: linear-gradient(
      to bottom,
      #000 0,
      #000 calc(100% - clamp(48px, 10vh, 88px)),
      rgb(0 0 0 / 0.45) calc(100% - clamp(24px, 5vh, 44px)),
      transparent calc(100% - 2px)
    );
    mask-image: linear-gradient(
      to bottom,
      #000 0,
      #000 calc(100% - clamp(48px, 10vh, 88px)),
      rgb(0 0 0 / 0.45) calc(100% - clamp(24px, 5vh, 44px)),
      transparent calc(100% - 2px)
    );
    -webkit-mask-repeat: no-repeat;
    mask-repeat: no-repeat;
  }

  .lyrics-pane {
    padding-left: 6vw;
    padding-right: 2.25rem;
    transition:
      opacity 300ms ease-out,
      padding-left var(--queue-duration) var(--queue-exit-ease),
      padding-right var(--queue-duration) var(--queue-exit-ease);
  }

  .lyrics-pane.queue-open {
    padding-left: 0;
    padding-right: calc(var(--queue-pane-w) + 1.5rem);
    transition:
      opacity 300ms ease-out,
      padding-left var(--queue-duration) var(--queue-enter-ease),
      padding-right var(--queue-duration) var(--queue-enter-ease);
  }

  .lyrics-pane.mv-open.queue-open {
    /* Clear the flush-left theater stage, which ends at 47.5vw. */
    padding-left: calc(3.5vw + 1.5rem);
  }

  @media (prefers-reduced-motion: reduce) {
    .video-fs-backdrop,
    .video-fs-hud,
    .video-fs-lyrics,
    .player-stage,
    .stage-media,
    .stage-controls,
    .lyrics-pane {
      transition: none;
    }
  }

  .lyric-word {
    -webkit-mask-image: linear-gradient(
      to right,
      #000,
      #000 45%,
      rgb(0 0 0 / 0.3) 55%,
      rgb(0 0 0 / 0.3)
    );
    mask-image: linear-gradient(
      to right,
      #000,
      #000 45%,
      rgb(0 0 0 / 0.3) 55%,
      rgb(0 0 0 / 0.3)
    );
    -webkit-mask-size: 225% 100%;
    mask-size: 225% 100%;
    -webkit-mask-position: 100% 0;
    mask-position: 100% 0;
    -webkit-mask-repeat: no-repeat;
    mask-repeat: no-repeat;
  }

  .lyric-word-rtl {
    -webkit-mask-image: linear-gradient(
      to left,
      #000,
      #000 45%,
      rgb(0 0 0 / 0.3) 55%,
      rgb(0 0 0 / 0.3)
    );
    mask-image: linear-gradient(
      to left,
      #000,
      #000 45%,
      rgb(0 0 0 / 0.3) 55%,
      rgb(0 0 0 / 0.3)
    );
    -webkit-mask-position: 0% 0;
    mask-position: 0% 0;
  }

  /* CSS mask-image clips each span to its border box, slicing off the right
   * overhang of italic glyphs (romaji). Expanding the mask box with matching
   * negative inline margins preserves glyph overhang with zero layout shift. */
  .italic .lyric-word {
    padding-block: 0.04em;
    padding-inline: 0.08em 0.22em;
    margin-inline: -0.08em -0.22em;
    -webkit-box-decoration-break: clone;
    box-decoration-break: clone;
  }

  /* Isolate only the active line onto its own layer so word-sweep repaints do
   * not invalidate the entire multi-thousand-pixel lyrics scroll layer. */
  .lyric-line-active {
    transform: translateZ(0);
    contain: layout paint;
  }
</style>
