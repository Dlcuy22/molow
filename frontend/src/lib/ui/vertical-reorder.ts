import { cubicOut } from "svelte/easing";

export const DRAG_THRESHOLD_PX = 5;
export const DRAG_HOLD_MS = 150;

export interface SlotMetric {
  key: string;
  top: number;
  height: number;
  center: number;
}

export interface PendingSlotDrag {
  key: string;
  index: number;
  startX: number;
  startY: number;
  clientY: number;
}

export interface VerticalDragSession {
  key: string;
  startY: number;
  grabOffsetY: number;
  height: number;
  slots: SlotMetric[];
  movedPx: number;
  startIndex: number;
}

/** Reports whether pointer movement crossed the vertical drag threshold or drifted horizontally away. */
export function classifyPendingDrag(
  pending: PendingSlotDrag,
  clientX: number,
  clientY: number,
): "wait" | "start" | "cancel" {
  if (Math.abs(clientY - pending.startY) >= DRAG_THRESHOLD_PX) {
    return "start";
  }
  if (Math.abs(clientX - pending.startX) >= DRAG_THRESHOLD_PX * 2) {
    return "cancel";
  }
  return "wait";
}

export function prefersReducedMotion(): boolean {
  return (
    typeof window !== "undefined" &&
    Boolean(window.matchMedia?.("(prefers-reduced-motion: reduce)").matches)
  );
}

/** Stable per-occurrence key: the nth row with a given path gets `${path}#${n}`. */
export function queueRowKeys(rows: readonly { path: string }[]): string[] {
  const counts = new Map<string, number>();
  return rows.map((row) => {
    const n = counts.get(row.path) ?? 0;
    counts.set(row.path, n + 1);
    return `${row.path}#${n}`;
  });
}

/** Rewrites each row's positional `index` to its array position, reusing rows already correct. */
export function reindexQueueRows<T extends { index: number }>(rows: readonly T[]): T[] {
  return rows.map((row, i) => (row.index === i ? row : { ...row, index: i }));
}

/** True when both lists hold the same paths in the same order. */
export function sameQueuePaths(
  a: readonly { path: string }[],
  b: readonly { path: string }[],
): boolean {
  return a.length === b.length && a.every((row, i) => row.path === b[i].path);
}

/**
 * resolveDragCommit maps a held row's optimistic drop onto a backend list that
 * may have shifted while dragging. Returns null when the held track is gone
 * from the backend list, so the caller can cancel and resync instead.
 */
export function resolveDragCommit<T extends { path: string }>(
  backendRows: readonly T[],
  displayRows: readonly T[],
  heldKey: string,
  targetIdx: number,
): { from: number; to: number } | null {
  const backendKeys = queueRowKeys(backendRows);
  const from = backendKeys.indexOf(heldKey);
  if (from < 0) {
    return null;
  }
  if (sameQueuePaths(backendRows, displayRows)) {
    return { from, to: targetIdx };
  }
  const displayKeys = queueRowKeys(displayRows);
  const successorKey = displayKeys[targetIdx + 1];
  let to = backendRows.length - 1;
  if (successorKey !== undefined) {
    const succIdx = backendKeys.indexOf(successorKey);
    if (succIdx >= 0) {
      to = from < succIdx ? succIdx - 1 : succIdx;
    }
  }
  return { from, to: Math.max(0, Math.min(backendRows.length - 1, to)) };
}

/** Re-measures slot geometry after scroll so a mid-drag wheel scroll never aims at stale tops. */
export function refreshDragSlots(
  session: VerticalDragSession,
  container: Element,
  selector: string,
  keyAttr = "dragKey",
): boolean {
  const slots = measureSlots(container, selector, keyAttr);
  if (slots.length === 0) {
    return false;
  }
  session.slots = slots;
  return true;
}

/** capturePointer requests pointer capture where the platform allows it (headless/SSR safe). */
export function capturePointer(
  el: { setPointerCapture?: (pointerId: number) => void } | null | undefined,
  pointerId: number,
): boolean {
  if (!el || typeof el.setPointerCapture !== "function") {
    return false;
  }
  try {
    el.setPointerCapture(pointerId);
    return true;
  } catch {
    return false;
  }
}

/** releasePointer drops pointer capture where held (headless/SSR safe). */
export function releasePointer(
  el: { releasePointerCapture?: (pointerId: number) => void } | null | undefined,
  pointerId: number,
): void {
  if (!el || typeof el.releasePointerCapture !== "function") {
    return;
  }
  try {
    el.releasePointerCapture(pointerId);
  } catch {
    // Capture was never held or the pointer already ended.
  }
}

/** Moves the element at `fromIdx` to `toIdx`, returning a new array. */
export function moveItem<T>(items: readonly T[], fromIdx: number, toIdx: number): T[] {
  if (
    fromIdx === toIdx ||
    fromIdx < 0 ||
    toIdx < 0 ||
    fromIdx >= items.length ||
    toIdx >= items.length
  ) {
    return [...items];
  }
  const next = [...items];
  const [moved] = next.splice(fromIdx, 1);
  next.splice(toIdx, 0, moved);
  return next;
}

/** Measures bounding boxes of reorderable children for smooth pointer drag swapping. */
export function measureSlots(
  container: Element,
  selector: string,
  keyAttr = "dragKey",
): SlotMetric[] {
  const items = Array.from(container.querySelectorAll<HTMLElement>(selector));
  return items.map((el) => {
    const rect = el.getBoundingClientRect();
    return {
      key: el.dataset[keyAttr] ?? "",
      top: rect.top,
      height: rect.height,
      center: rect.top + rect.height / 2,
    };
  });
}

/** Captures initial slot metrics for a pointer-driven vertical drag. */
export function beginSlotDrag(
  container: Element,
  selector: string,
  key: string,
  clientY: number,
  startIndex: number,
  keyAttr = "dragKey",
): VerticalDragSession | null {
  const slots = measureSlots(container, selector, keyAttr);
  const currentSlot = slots.find((slot) => slot.key === key);
  if (!currentSlot) {
    return null;
  }

  return {
    key,
    startY: clientY,
    grabOffsetY: clientY - currentSlot.top,
    height: currentSlot.height,
    slots,
    movedPx: 0,
    startIndex,
  };
}

/** Updates target slot index and transform offset from the pointer's vertical position. */
export function stepSlotDrag(
  session: VerticalDragSession,
  currentSlotIdx: number,
  clientY: number,
): { targetIdx: number; translateY: number } {
  const { slots, grabOffsetY, height } = session;
  session.movedPx = Math.max(session.movedPx, Math.abs(clientY - session.startY));
  if (slots.length === 0) {
    return { targetIdx: currentSlotIdx, translateY: 0 };
  }
  const minTop = slots[0].top - 6;
  const maxTop = slots[slots.length - 1].top + 6;
  const desiredTop = Math.max(minTop, Math.min(maxTop, clientY - grabOffsetY));
  const desiredCenter = desiredTop + height / 2;

  let bestIdx = 0;
  let bestDist = Infinity;
  for (let i = 0; i < slots.length; i++) {
    const dist = Math.abs(slots[i].center - desiredCenter);
    if (dist < bestDist) {
      bestDist = dist;
      bestIdx = i;
    }
  }

  let targetIdx = bestIdx;
  if (currentSlotIdx >= 0 && currentSlotIdx < slots.length && bestIdx !== currentSlotIdx) {
    const curDist = Math.abs(slots[currentSlotIdx].center - desiredCenter);
    // Require a clear margin past the midpoint so boundary jitter or fast passes do not ping-pong.
    const hysteresisPx = Math.min(12, Math.max(4, height * 0.2));
    if (bestDist + hysteresisPx >= curDist) {
      targetIdx = currentSlotIdx;
    }
  }

  const anchorIdx = targetIdx !== currentSlotIdx ? targetIdx : currentSlotIdx;
  const anchorTop = slots[anchorIdx]?.top ?? desiredTop;
  return {
    targetIdx,
    translateY: desiredTop - anchorTop,
  };
}

/** Applies the 250ms cubicOut FLIP transition to neighbor rows while skipping the dragged node. */
export function reorderFlip(
  node: Element,
  animation: { from: DOMRect; to: DOMRect },
  animateNeighbors = true,
  durationMs = 250,
): { duration: number; easing?: (t: number) => number; css?: (t: number, u: number) => string } {
  if (!animateNeighbors || node.getAttribute("data-dragging") === "true" || prefersReducedMotion()) {
    return { duration: 0 };
  }

  const dy = animation.from.top - animation.to.top;
  if (Math.abs(dy) < 0.5) {
    return { duration: 0 };
  }

  return {
    duration: durationMs,
    easing: cubicOut,
    // Omit Svelte flip()'s computed transform prefix so rapid back-to-back swaps never compound mid-flight offsets.
    css: (_t, u) => `transform: translate3d(0, ${u * dy}px, 0);`,
  };
}
