// Shortcuts: one keyboard listener for the whole app.
//
// The playback keys and the three modal chords share a single handler on
// purpose. Two listeners means two places that can each forget the gating, and
// the gating is the whole feature: a shortcut that fires while a text field has
// focus, or while a modal owns the keyboard, is worse than no shortcut. Keeping
// the matcher pure and DOM-free lets the keymap and the gates be tested without
// a browser.

import type { VolumeDirection } from "./volume-hold";

export type ShortcutAction =
  | "play-pause"
  | "volume-up"
  | "volume-down"
  | "next"
  | "prev"
  | "shuffle"
  | "visualizer"
  | "mute"
  | "repeat"
  | "queue"
  | "lyrics"
  | "translate"
  | "album-player"
  | "seek-forward"
  | "seek-back"
  | "fullscreen"
  | "video-fullscreen";

/** ShortcutKeyEvent is the slice of KeyboardEvent the shortcut layer reads. A
 *  plain object works, so a test drives the keymap without constructing an
 *  event. repeat is true while the OS auto-repeats a held key. */
export interface ShortcutKeyEvent {
  key: string;
  code: string;
  shiftKey: boolean;
  repeat?: boolean;
}

/** ShortcutGateEvent adds the modifiers the gate reads. It is separate from the
 *  matcher's event so the matcher cannot accidentally start rejecting on a
 *  modifier: `*` is Shift+8 and `<` is Shift+comma, so a blanket shift check
 *  would eat two real keys. */
export interface ShortcutGateEvent extends ShortcutKeyEvent {
  ctrlKey: boolean;
  metaKey: boolean;
  altKey: boolean;
}

/**
 * matchShortcut maps a keydown to a playback action, or null.
 *
 * The numpad is checked by `e.code` and the symbols by `e.key`, both, because
 * neither alone is enough: a non-US layout puts a different symbol on the
 * numpad keys, and `e.code` only spells the physical key for the numpad and the
 * digit row. The digit-row codes are gated on `!e.shiftKey`, because Shift+9
 * and Shift+0 type `(` and `)`: those are not the bound keys, and without the
 * guard the code fallback would fire volume on a user reaching for a paren. The
 * numpad codes need no such guard (Shift does not change them), and `*` and `/`
 * still arrive through `e.key` on their own. A shifted key is otherwise never
 * rejected here: Shift+8 is `*`, Shift+comma is `<`, and `L` is Shift+L.
 */
export function matchShortcut(e: ShortcutKeyEvent): ShortcutAction | null {
  switch (e.key) {
    case " ":
      return "play-pause";
    case "*":
    case "0":
      return "volume-up";
    case "/":
    case "9":
      return "volume-down";
    case ">":
    case ".":
      return "next";
    case "<":
    case ",":
      return "prev";
    // The arrows are the transport's own keys: right and left nudge the
    // position, up and down the level. A shift does not change an arrow's
    // key, so unlike the digit row they need no shifted guard.
    case "ArrowRight":
      return "seek-forward";
    case "ArrowLeft":
      return "seek-back";
    case "ArrowUp":
      return "volume-up";
    case "ArrowDown":
      return "volume-down";
    case "F11":
      if (!e.shiftKey) {
        return "fullscreen";
      }

      return null;
  }

  switch (e.code) {
    case "F11":
      if (!e.shiftKey) {
        return "fullscreen";
      }

      return null;
    case "Space":
      // e.key is the space character on every layout, but the code fallback
      // keeps the binding independent of what the layout puts on the key.
      return "play-pause";
    case "NumpadMultiply":
      return "volume-up";
    case "NumpadDivide":
      return "volume-down";
    case "Digit0":
      if (!e.shiftKey) {
        return "volume-up";
      }

      return null;
    case "Digit9":
      if (!e.shiftKey) {
        return "volume-down";
      }

      return null;
  }

  switch (e.key.toLowerCase()) {
    case "a":
      return "album-player";
    case "n":
      return "next";
    case "s":
      return "shuffle";
    case "v":
      return "visualizer";
    case "m":
      return "mute";
    case "l":
      return "repeat";
    case "q":
      return "queue";
    case "c":
      return "lyrics";
    case "t":
      return "translate";
    case "f":
      return "video-fullscreen";
  }

  return null;
}

// The input types that mean "the user is typing". Everything else an input can
// be (range, checkbox, radio, button, file) never takes a letter, so a bare
// shortcut over one still fires. An input with no type reads as text in the
// DOM, so absence is text-like here too.
const TEXT_INPUT_TYPES = new Set([
  "text",
  "search",
  "url",
  "email",
  "number",
  "password",
]);

/**
 * shouldIgnoreTarget reports whether a keydown on this element belongs to the
 * element rather than to a shortcut. A text-like field claims every key; a
 * range slider claims only its own arrows, which the key argument identifies,
 * so `s` or `m` over a focused slider still fires while the arrows move the
 * slider instead of the volume behind it. It reads only the properties a
 * target carries, so a test can pass a plain object; the live caller passes
 * document.activeElement.
 */
export function shouldIgnoreTarget(target: EventTarget | null, key?: string): boolean {
  if (target === null) {
    return false;
  }
  const el = target as {
    tagName?: string;
    type?: string;
    isContentEditable?: boolean;
  };
  const tag = (el.tagName ?? "").toUpperCase();

  // A select or a textarea is either typing or arrow navigation, and neither
  // wants a playback key.
  if (tag === "SELECT" || tag === "TEXTAREA") {
    return true;
  }
  if (tag === "INPUT") {
    const type = (el.type ?? "text").toLowerCase();

    // The arrows are bound to the transport now, so a focused slider must
    // claim them or one press would move the slider and the volume.
    if (type === "range") {
      return (
        key === "ArrowUp" ||
        key === "ArrowDown" ||
        key === "ArrowLeft" ||
        key === "ArrowRight"
      );
    }

    return type === "" || TEXT_INPUT_TYPES.has(type);
  }
  // isContentEditable is true on an editable node and on its descendants, so a
  // caret inside a rich field is caught without walking up the tree.
  return el.isContentEditable === true;
}

/**
 * ShortcutContext is everything the handler needs and nothing it owns. The
 * palette and settings stay in App.svelte; this module only decides whether a
 * key is a shortcut and calls back.
 */
export interface ShortcutContext {
  isModalOpen(): boolean;
  isPaletteOpen(): boolean;
  isSettingsOpen?(): boolean;
  focusSettingsSearch?(): void;
  /** ownsKey reports whether the focused element claims this key for itself:
   *  a text field claims everything, a slider only its arrows. */
  ownsKey(key: string): boolean;
  openSettings(): void;
  openShortcuts(): void;
  openEffects(): void;
  openPalette(source: "queue" | "ytm", preview: boolean): void;
  closePaletteOrSwitch(source: "queue" | "ytm"): void;
  action(a: ShortcutAction): void;
  /** volumeKeyDown takes a volume press when present. Volume actions route
   *  here instead of action, and auto repeat keydowns route here too: the
   *  hold ignores repeats in the held direction and drives its own steps,
   *  so a held key accelerates instead of following the operating system
   *  repeat rate. */
  volumeKeyDown?(dir: VolumeDirection): void;
  /** volumeKeyUp ends a volume hold for the released direction. */
  volumeKeyUp?(dir: VolumeDirection): void;
  /** stopVolumeHold ends any volume hold. Blur and hiding call it, because
   *  a keyup never arrives for a key released outside the focused window. */
  stopVolumeHold?(): void;
}

/** FocusEnv is the window state the gate reads, lifted out so the gate is
 *  testable without a document. */
export interface FocusEnv {
  hasFocus: boolean;
  visible: boolean;
}
/**
 * shortcutFor applies every gate and returns the action a keydown should run,
 * or null. The order is the plan's: a modal owns the keyboard, then a held
 * modifier means a chord, then a typing target, then the window must be focused
 * and visible. hasFocus is the seatbelt for a future regression, not the main
 * guard: the webview only delivers keydown while its window is focused.
 */
export function shortcutFor(
  e: ShortcutGateEvent,
  ctx: ShortcutContext,
  env: FocusEnv,
): ShortcutAction | null {
  if (e.ctrlKey || e.metaKey || e.altKey) {
    return null;
  }
  if (!env.hasFocus || !env.visible) {
    return null;
  }
  const action = matchShortcut(e);
  if (action === "fullscreen") {
    return action;
  }
  if (ctx.isModalOpen()) {
    return null;
  }
  if (ctx.ownsKey(e.key)) {
    return null;
  }

  return action;
}

/**
 * KeydownEventLike is the slice of KeyboardEvent the full handler reads: the
 * gate's fields plus the one method it calls. A plain object with a spy
 * preventDefault works, so the whole dispatch is testable without a DOM.
 */
export interface KeydownEventLike extends ShortcutGateEvent {
  preventDefault(): void;
}

/**
 * handleKeydown is the whole decision: modal chords first, then the playback
 * gate, and preventDefault only when something actually dispatched. Returning
 * whether it dispatched lets installKeyboard stay a thin attach, and lets a
 * test drive every branch with a plain event object. The modal chords are tried
 * before the gate on purpose: a chord must reach its modal even while a modal
 * owns the keyboard (that is how the modal is closed), so the gate cannot
 * precede them.
 */
export function handleKeydown(
  e: KeydownEventLike,
  ctx: ShortcutContext,
  env: FocusEnv,
): boolean {
  if (handleModalChord(e, ctx)) {
    return true;
  }
  const action = shortcutFor(e, ctx, env);
  if (action === null) {
    return false;
  }
  // Space, F11, and F are latches, not repeaters: holding them must not flip
  // the transport or fullscreen state on every OS repeat. The default is still
  // suppressed on the repeats, so a focused button never receives the
  // activation its own keyup would fire.
  e.preventDefault();
  if (
    (action === "play-pause" || action === "fullscreen" || action === "video-fullscreen") &&
    e.repeat
  ) {
    return true;
  }
  if (action === "volume-up" || action === "volume-down") {
    if (ctx.volumeKeyDown) {
      ctx.volumeKeyDown(action === "volume-up" ? 1 : -1);

      return true;
    }
  }
  ctx.action(action);

  return true;
}

/**
 * handleModalChord runs the Ctrl/Cmd chords and reports whether it consumed the
 * event. It is the exact behaviour the inline App.svelte handler had, kept here
 * so there is one keyboard path: Ctrl+I toggles settings, Ctrl+Alt+P opens the
 * queue palette straight into preview (or is left to the open palette), Ctrl+F
 * opens the YouTube palette, and Ctrl+P opens the queue palette or closes it
 * when the queue source is already showing. ctrlKey and metaKey are the same
 * chord on purpose, so a mac user gets Command without a second table.
 */
function handleModalChord(e: KeydownEventLike, ctx: ShortcutContext): boolean {
  if (!e.ctrlKey && !e.metaKey) {
    return false;
  }
  const key = e.key.toLowerCase();

  if (!e.altKey && key === "i") {
    e.preventDefault();
    ctx.openSettings();

    return true;
  }
  if (!e.altKey && key === "e") {
    e.preventDefault();
    ctx.openEffects();

    return true;
  }
  if (!e.altKey && (e.key === "/" || e.code === "Slash")) {
    e.preventDefault();
    ctx.openShortcuts();

    return true;
  }
  if (e.altKey && key === "p") {
    e.preventDefault();
    if (ctx.isPaletteOpen()) {
      // Already open: the palette owns this chord and toggles its own preview
      // mode, so the app must not double-handle it.
      return true;
    }
    ctx.openPalette("queue", true);

    return true;
  }
  if (!e.altKey && key === "f") {
    e.preventDefault();
    if (ctx.isSettingsOpen?.()) {
      ctx.focusSettingsSearch?.();

      return true;
    }
    ctx.openPalette("ytm", false);

    return true;
  }
  if (!e.altKey && key === "p") {
    e.preventDefault();
    // Ctrl+P always means the queue search: open it, or close it when that
    // source is already showing; from the YouTube source it is a switch back.
    ctx.closePaletteOrSwitch("queue");

    return true;
  }

  return false;
}

/**
 * handleKeyup routes a released volume key to the hold. It matches the same
 * table as keydown and reports whether it consumed the release, so the
 * dispatch stays testable without a DOM. No other action needs keyup: the
 * rest are single presses, and the latches ignore auto repeat on keydown.
 */
export function handleKeyup(e: ShortcutKeyEvent, ctx: ShortcutContext): boolean {
  const action = matchShortcut(e);
  if (action === "volume-up") {
    ctx.volumeKeyUp?.(1);

    return true;
  }
  if (action === "volume-down") {
    ctx.volumeKeyUp?.(-1);

    return true;
  }

  return false;
}

/**
 * installKeyboard attaches the window keydown and keyup listeners and
 * returns their teardown. It only supplies the live window state; the
 * decisions live in handleKeydown and handleKeyup, which tests can run
 * without a browser. Blur and hiding the window stop a volume hold, because
 * the keyup for a key released outside the window never arrives.
 */
export function installKeyboard(ctx: ShortcutContext): () => void {
  const onKey = (e: KeyboardEvent) => {
    handleKeydown(e, ctx, {
      hasFocus: document.hasFocus(),
      visible: document.visibilityState === "visible",
    });
  };
  const onKeyUp = (e: KeyboardEvent) => {
    handleKeyup(e, ctx);
  };
  const stopHold = () => {
    ctx.stopVolumeHold?.();
  };
  const onVisibility = () => {
    if (document.visibilityState !== "visible") {
      stopHold();
    }
  };
  window.addEventListener("keydown", onKey);
  window.addEventListener("keyup", onKeyUp);
  window.addEventListener("blur", stopHold);
  document.addEventListener("visibilitychange", onVisibility);

  return () => {
    window.removeEventListener("keydown", onKey);
    window.removeEventListener("keyup", onKeyUp);
    window.removeEventListener("blur", stopHold);
    document.removeEventListener("visibilitychange", onVisibility);
  };
}
