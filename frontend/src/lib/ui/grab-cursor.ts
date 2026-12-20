export const GRAB_CURSOR_CLASS = "cursor-grabbing";

export interface GrabCursorTarget {
  classList: {
    add(token: string): void;
    remove(token: string): void;
  };
}

const activeCounts = new WeakMap<GrabCursorTarget, number>();

/**
 * Applies `.cursor-grabbing` on target while a drag is active and returns an
 * idempotent release callback. Ref-counting prevents overlapping drags or
 * cleanups from stripping the class early or capturing transient edge cursors
 * via inline `style.cursor`.
 */
export function acquireGrabCursor(
  target: GrabCursorTarget | null | undefined = typeof document !== "undefined" ? document.body : null,
): () => void {
  if (!target) {
    return () => {};
  }
  const next = (activeCounts.get(target) ?? 0) + 1;
  activeCounts.set(target, next);
  if (next === 1) {
    target.classList.add(GRAB_CURSOR_CLASS);
  }

  let released = false;
  return () => {
    if (released) {
      return;
    }
    released = true;
    const prev = activeCounts.get(target) ?? 0;
    if (prev <= 1) {
      activeCounts.delete(target);
      target.classList.remove(GRAB_CURSOR_CLASS);
      return;
    }
    activeCounts.set(target, prev - 1);
  };
}
