export type SyncAction =
  | { kind: "none"; playbackRate: number }
  | { kind: "rate"; playbackRate: number }
  | { kind: "seek"; targetSec: number; playbackRate: number };

const DEADBAND_MS = 60;
const HARD_SEEK_MS = 400;
const HARD_SEEK_NO_RATE_MS = 1000;
const MIN_RATE = 0.94;
const MAX_RATE = 1.06;

/**
 * Reports whether the current browser can adjust playbackRate smoothly without
 * flushing the media pipeline. Linux WebKitGTK (GStreamer) triggers a flushing
 * seek on every playbackRate change, which stalls playback and flashes frames.
 */
export function supportsPlaybackRateSync(
  userAgent = typeof navigator !== "undefined" ? navigator.userAgent : "",
): boolean {
  if (!userAgent) return true;
  const isLinux = /Linux/i.test(userAgent);
  const isChromiumOrFirefox = /Chrome|Chromium|Edg|Firefox/i.test(userAgent);
  return !(isLinux && !isChromiumOrFirefox);
}

/**
 * Estimates the live Go audio position in milliseconds between 4 Hz Snapshot
 * ticks using monotonic performance.now() timestamps.
 */
export function estimateAudioMs(
  snapPosMs: number,
  snapAtMs: number,
  nowMs: number,
  playing: boolean,
): number {
  if (!playing) return Math.max(0, snapPosMs);
  return Math.max(0, snapPosMs + Math.max(0, nowMs - snapAtMs));
}

const AUDIO_JUMP_THRESHOLD_MS = 600;
const SEEK_TARGET_SHIFT_SEC = 1.5;
const SEEK_STUCK_MS = 6000;

/**
 * Reports whether an updated audio snapshot jumped away from continuous
 * playback (e.g. user seek or scrub), rather than advancing normally.
 */
export function isAudioSeekJump(
  prevPosMs: number,
  prevAtMs: number,
  prevPlaying: boolean,
  nextPosMs: number,
  nowMs: number,
  thresholdMs = AUDIO_JUMP_THRESHOLD_MS,
): boolean {
  const expectedMs = estimateAudioMs(prevPosMs, prevAtMs, nowMs, prevPlaying);
  return Math.abs(nextPosMs - expectedMs) >= thresholdMs;
}

export interface VideoSeekGateInput {
  readyState: number;
  seeking: boolean;
  targetSec: number;
  lastSeekAtMs: number;
  lastSeekTargetSec: number | null;
  nowMs: number;
  cooldownMs: number;
  pendingAudioJump: boolean;
  stuckMs?: number;
}

/**
 * Decides whether a video seek should be issued now. Real audio jumps bypass
 * the drift cooldown so seeking never leaves stale video playing behind.
 */
export function shouldExecuteVideoSeek({
  readyState,
  seeking,
  targetSec,
  lastSeekAtMs,
  lastSeekTargetSec,
  nowMs,
  cooldownMs,
  pendingAudioJump,
  stuckMs = SEEK_STUCK_MS,
}: VideoSeekGateInput): boolean {
  if (readyState < 1) return false;
  const seekStuck = seeking && lastSeekAtMs > 0 && nowMs - lastSeekAtMs >= stuckMs;
  const targetShifted =
    lastSeekTargetSec !== null && Math.abs(targetSec - lastSeekTargetSec) >= SEEK_TARGET_SHIFT_SEC;

  if (pendingAudioJump || (seeking && targetShifted)) {
    return true;
  }

  if (seeking && !seekStuck) return false;
  return lastSeekAtMs === 0 || nowMs - lastSeekAtMs >= cooldownMs;
}

export interface VideoWaitingCheckInput {
  waiting: boolean;
  playing: boolean;
  paused: boolean;
  seeking: boolean;
  readyState: number;
  currentTimeSec: number;
  waitingAtSec: number | null;
}

/**
 * Reports whether an active buffering overlay should clear because playback has
 * enough buffered data (readyState >= 3) or currentTime has advanced past where
 * buffering began (WebKitGTK often plays smoothly while remaining at readyState 2).
 */
export function shouldClearVideoWaiting({
  waiting,
  playing,
  paused,
  seeking,
  readyState,
  currentTimeSec,
  waitingAtSec,
}: VideoWaitingCheckInput): boolean {
  if (!waiting) return false;
  if (seeking) return false;
  if (!playing) return readyState >= 2;
  if (paused) return false;
  if (readyState >= 3) return true;
  return waitingAtSec !== null && Math.abs(currentTimeSec - waitingAtSec) >= 0.05;
}

/**
 * Computes the drift-correction action for a muted <video> slave against the
 * Go audio master clock.
 */
export function computeSyncAction(
  audioMs: number,
  videoSec: number,
  playing: boolean,
  allowRateNudge = true,
): SyncAction {
  const targetSec = Math.max(0, audioMs / 1000);
  const driftMs = audioMs - videoSec * 1000;
  const absDrift = Math.abs(driftMs);
  const hardSeekMs = allowRateNudge ? HARD_SEEK_MS : HARD_SEEK_NO_RATE_MS;

  if (!playing) {
    if (absDrift >= 150) {
      return { kind: "seek", targetSec, playbackRate: 1 };
    }
    return { kind: "none", playbackRate: 1 };
  }

  if (absDrift >= hardSeekMs) {
    return { kind: "seek", targetSec, playbackRate: 1 };
  }

  if (allowRateNudge && absDrift >= DEADBAND_MS) {
    const rawRate = 1 + (driftMs / 1000) * 0.25;
    const playbackRate = Math.min(MAX_RATE, Math.max(MIN_RATE, Number(rawRate.toFixed(3))));
    return { kind: "rate", playbackRate };
  }

  return { kind: "none", playbackRate: 1 };
}

/**
 * Builds the /video/ proxy URL for a YTM video track ref, or null for songs /
 * local / non-YTM tracks, when video quality is "off", or while a platform HTTP
 * video base URL is still resolving (baseUrl === null).
 */
export function videoStreamUrl(
  path: string,
  quality: string,
  baseUrl: string | null = "",
  hasVideo = true,
): string | null {
  if (!hasVideo) return null;
  if (baseUrl === null) return null;
  if (!path.startsWith("ytm:")) return null;
  const q = quality || "480p";
  if (q === "off") return null;
  const prefix = baseUrl.replace(/\/+$/, "");
  return `${prefix}/video/${encodeURIComponent(path)}?q=${encodeURIComponent(q)}`;
}

/**
 * Detaches an HTMLVideoElement's media source and forces an empty load so the
 * browser releases buffered ranges and decoder memory immediately.
 */
export function releaseVideoElement(el: {
  pause?: () => void;
  removeAttribute?: (name: string) => void;
  load?: () => void;
}): void {
  if (typeof el.pause === "function") el.pause();
  if (typeof el.removeAttribute === "function") el.removeAttribute("src");
  if (typeof el.load === "function") el.load();
}
