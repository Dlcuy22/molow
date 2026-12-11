// repeat.ts: the repeat toggle's target value.
//
// Repeat has no optimistic store of its own, and the snapshot's `repeat` lags
// the round trip. Reading it directly makes two keypresses inside one snapshot
// window compute the same target, so a fast double press never turns repeat
// back off. The caller holds the pending intent and this decides the target,
// the same shape as the shuffle toggle.

import RepeatIcon from "./ui/RepeatIcon.svelte";
import { showToast } from "./toast";

/** RepeatMode is the engine's three repeat states. */
export type RepeatMode = "off" | "all" | "one";

/** cycleRepeatMode advances repeat through off -> all -> one -> off. */
export function cycleRepeatMode(current: string): RepeatMode {
  switch (current) {
    case "off":
      return "all";
    case "all":
      return "one";
    default:
      return "off";
  }
}

/** repeatLabel returns the accessible label for the active repeat mode. */
export function repeatLabel(mode: string): string {
  switch (mode) {
    case "all":
      return "Repeat queue";
    case "one":
      return "Repeat one";
    default:
      return "Repeat off";
  }
}

export function showRepeatToast(mode: RepeatMode): void {
  showToast({
    key: "repeat",
    kind: "tile",
    label: repeatLabel(mode),
    icon: RepeatIcon,
    iconProps: { mode },
  });
}

/**
 * nextRepeatTarget returns the next mode in the off -> all -> one -> off
 * cycle, using any in-flight intent when the snapshot has not caught up yet.
 */
export function nextRepeatTarget(
  intent: RepeatMode | null,
  server: string,
): RepeatMode {
  return cycleRepeatMode(intent ?? server);
}
