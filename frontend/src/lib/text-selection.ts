export interface SelectionClearTarget {
  addEventListener(type: string, listener: EventListener, options?: AddEventListenerOptions | boolean): void;
  removeEventListener(type: string, listener: EventListener, options?: AddEventListenerOptions | boolean): void;
}

export interface SelectionLike {
  readonly isCollapsed: boolean;
  removeAllRanges(): void;
}

export interface ClosestElementLike {
  closest(selector: string): unknown;
}

const SELECTABLE_TEXT_SELECTOR =
  '.select-text, [contenteditable=""], [contenteditable="true"], [contenteditable="plaintext-only"]';

function targetElement(target: EventTarget | null): ClosestElementLike | null {
  if (!target || typeof target !== "object") {
    return null;
  }
  const el = target as { closest?: unknown; parentElement?: ClosestElementLike | null };
  if (typeof el.closest === "function") {
    return el as ClosestElementLike;
  }
  if (el.parentElement && typeof el.parentElement.closest === "function") {
    return el.parentElement;
  }
  return null;
}

/**
 * Clears active DOM text selections when pressing anywhere outside selectable
 * text elements. Chromium preserves selections on `user-select: none` surfaces,
 * so without this a selected track title stays highlighted until another text
 * selection starts.
 */
export function installSelectionClear(
  target: SelectionClearTarget = window,
  getSelectionFn: () => SelectionLike | null = () => window.getSelection(),
): () => void {
  const onPointerDown: EventListener = (event) => {
    const sel = getSelectionFn();
    if (!sel || sel.isCollapsed) {
      return;
    }
    const el = targetElement(event.target);
    if (el?.closest(SELECTABLE_TEXT_SELECTOR)) {
      return;
    }
    sel.removeAllRanges();
  };

  target.addEventListener("pointerdown", onPointerDown, { capture: true, passive: true });
  return () => {
    target.removeEventListener("pointerdown", onPointerDown, { capture: true });
  };
}
