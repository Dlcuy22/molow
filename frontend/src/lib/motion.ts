import { cubicOut } from "svelte/easing";
import type { TransitionConfig } from "svelte/transition";

const DIALOG_EXIT_MS = 160;

function prefersReducedMotion(): boolean {
  return (
    typeof window !== "undefined" &&
    Boolean(window.matchMedia?.("(prefers-reduced-motion: reduce)").matches)
  );
}

/** scrimOut fades a modal backdrop out cleanly to pair with motion-scrim-in. */
export function scrimOut(node: Element): TransitionConfig {
  if (typeof HTMLElement !== "undefined" && node instanceof HTMLElement) {
    node.style.pointerEvents = "none";
  }

  return {
    duration: prefersReducedMotion() ? 0 : DIALOG_EXIT_MS,
    easing: cubicOut,
    css: (t) => `opacity: ${t};`,
  };
}

const ACTIVE_MODAL_SELECTOR = '[role="dialog"][aria-modal="true"]:not([data-closing="true"])';

/** hasActiveModal reports whether any non-closing modal dialog is currently mounted. */
export function hasActiveModal(): boolean {
  return typeof document !== "undefined" && document.querySelector(ACTIVE_MODAL_SELECTOR) !== null;
}

/** dialogOut fades and gently lifts/shrinks a dialog out on close. */
export function dialogOut(node: Element): TransitionConfig {
  if (typeof HTMLElement !== "undefined" && node instanceof HTMLElement) {
    node.style.pointerEvents = "none";
    node.setAttribute("data-closing", "true");
  }

  return {
    duration: prefersReducedMotion() ? 0 : DIALOG_EXIT_MS,
    easing: cubicOut,
    css: (t, u) =>
      `opacity: ${t}; transform: translate3d(0, ${-4 * u}px, 0) scale(${1 - 0.03 * u});`,
  };
}
