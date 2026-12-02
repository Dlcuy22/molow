export type SyncAction =
  | { kind: "none"; playbackRate: number }
  | { kind: "rate"; playbackRate: number }
  | { kind: "seek"; targetSec: number; playbackRate: number };

const DEADBAND_MS = 60;
const HARD_SEEK_MS = 400;
const MIN_RATE = 0.94;
const MAX_RATE = 1.06;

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

/**
 * Computes the drift-correction action for a muted <video> slave against the
 * Go audio master clock.
 */
export function computeSyncAction(
  audioMs: number,
  videoSec: number,
  playing: boolean,
): SyncAction {
  const targetSec = Math.max(0, audioMs / 1000);
  const driftMs = audioMs - videoSec * 1000;
  const absDrift = Math.abs(driftMs);

  if (!playing) {
    if (absDrift >= 150) {
      return { kind: "seek", targetSec, playbackRate: 1 };
    }
    return { kind: "none", playbackRate: 1 };
  }

  if (absDrift >= HARD_SEEK_MS) {
    return { kind: "seek", targetSec, playbackRate: 1 };
  }

  if (absDrift >= DEADBAND_MS) {
    const rawRate = 1 + (driftMs / 1000) * 0.25;
    const playbackRate = Math.min(MAX_RATE, Math.max(MIN_RATE, Number(rawRate.toFixed(3))));
    return { kind: "rate", playbackRate };
  }

  return { kind: "none", playbackRate: 1 };
}

/**
 * Builds the same-origin /video/ proxy URL for a YTM track ref, or null for
 * local/non-YTM tracks or when video quality is "off".
 */
export function videoStreamUrl(path: string, quality: string): string | null {
  if (!path.startsWith("ytm:")) return null;
  const q = quality || "480p";
  if (q === "off") return null;
  return `/video/${encodeURIComponent(path)}?q=${encodeURIComponent(q)}`;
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
