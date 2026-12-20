export interface WailsResizeBridge {
  setResizable?: (value: boolean) => void;
}

const guarded = new WeakSet<WailsResizeBridge>();

function defaultWailsBridge(): WailsResizeBridge | undefined {
  if (typeof window === "undefined") {
    return undefined;
  }
  return (window as { _wails?: WailsResizeBridge })._wails;
}

/**
 * Keeps Wails v3's JS 5px client-border resize listener disabled on native
 * bordered windows so OS window frames handle resizing without mutating
 * `document.body.style.cursor` or hijacking scrollbar edge drags, even after
 * asynchronous `wails:runtime:ready` calls invoke `setResizable(true)`.
 */
export function disableWailsEdgeResize(
  wails: WailsResizeBridge | undefined = defaultWailsBridge(),
): void {
  if (!wails || typeof wails.setResizable !== "function") {
    return;
  }
  if (guarded.has(wails)) {
    wails.setResizable(false);
    return;
  }
  const rawSetResizable = wails.setResizable;
  rawSetResizable(false);
  wails.setResizable = () => {
    rawSetResizable(false);
  };
  guarded.add(wails);
}
