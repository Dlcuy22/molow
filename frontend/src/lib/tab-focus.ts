export const TAB_FOCUS_ATTR = "data-tab-focus";

export interface TabFocusRoot {
  setAttribute(name: string, value: string): void;
  removeAttribute(name: string): void;
}

export interface TabFocusTarget {
  addEventListener(type: string, listener: EventListener, options?: AddEventListenerOptions | boolean): void;
  removeEventListener(type: string, listener: EventListener, options?: AddEventListenerOptions | boolean): void;
}

export interface TabFocusDocument extends TabFocusTarget {
  readonly hidden: boolean;
}

/**
 * Restricts visual focus rings (`[data-tab-focus]`) to unmodified Tab/Shift+Tab
 * navigation so Space, Alt, WinKey (Meta), and pointer interactions never show them.
 */
export function installTabFocusRing(
  root: TabFocusRoot = document.documentElement,
  target: TabFocusTarget = window,
  doc: TabFocusDocument = document,
): () => void {
  const enable = () => root.setAttribute(TAB_FOCUS_ATTR, "");
  const disable = () => root.removeAttribute(TAB_FOCUS_ATTR);

  const onKeyDown: EventListener = (event) => {
    const e = event as KeyboardEvent;
    if (e.key === "Tab" && !e.altKey && !e.ctrlKey && !e.metaKey) {
      enable();
      return;
    }
    if (e.key === "Alt" || e.key === "Meta" || e.key === "OS" || e.key === "Escape") {
      disable();
    }
  };

  const onPointerDown: EventListener = () => disable();
  const onBlur: EventListener = () => disable();
  const onVisibilityChange: EventListener = () => {
    if (doc.hidden) {
      disable();
    }
  };

  target.addEventListener("keydown", onKeyDown, { capture: true });
  target.addEventListener("pointerdown", onPointerDown, { capture: true, passive: true });
  target.addEventListener("blur", onBlur);
  doc.addEventListener("visibilitychange", onVisibilityChange);

  return () => {
    target.removeEventListener("keydown", onKeyDown, { capture: true });
    target.removeEventListener("pointerdown", onPointerDown, { capture: true });
    target.removeEventListener("blur", onBlur);
    doc.removeEventListener("visibilitychange", onVisibilityChange);
    disable();
  };
}
