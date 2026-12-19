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

/** Measures bounding boxes of reorderable children, using layout offsets when container is the offsetParent so active FLIP transforms do not skew slot anchors. */
export function measureSlots(
  container: Element,
  selector: string,
  keyAttr = "dragKey",
): SlotMetric[] {
  const items = Array.from(container.querySelectorAll<HTMLElement>(selector));
  const containerEl = container as Partial<HTMLElement>;
  const canUseLayout =
    items.length > 0 &&
    typeof containerEl.getBoundingClientRect === "function" &&
    items.every(
      (el) =>
        typeof el.offsetTop === "number" &&
        typeof el.offsetHeight === "number" &&
        el.offsetParent === container,
    );
  const containerTop = canUseLayout
    ? containerEl.getBoundingClientRect!().top + (containerEl.clientTop ?? 0)
    : 0;

  return items.map((el) => {
    if (canUseLayout) {
      const top = containerTop + el.offsetTop;
      const height = el.offsetHeight;
      return {
        key: el.dataset[keyAttr] ?? "",
        top,
        height,
        center: top + height / 2,
      };
    }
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
  grabOffsetYOverride?: number,
): VerticalDragSession | null {
  const slots = measureSlots(container, selector, keyAttr);
  const currentSlot = slots.find((slot) => slot.key === key);
  if (!currentSlot) {
    return null;
  }

  return {
    key,
    startY: clientY,
    grabOffsetY: grabOffsetYOverride ?? clientY - currentSlot.top,
    height: currentSlot.height,
    slots,
    movedPx: 0,
    startIndex,
  };
}

export interface CollapsedGroupDrag<T> {
  collapsedRows: T[];
  collapsedKeys: string[];
  heldKeys: string[];
  heldRows: T[];
  preDragRows: T[];
  preDragKeys: string[];
  grabbedKey: string;
  slotIndex: number;
}

/** Collapses selected rows into a single slot at the grabbed row's relative position. */
export function collapseSelectionForDrag<T extends { index: number; path: string }>(
  rows: readonly T[],
  selectedIndices: readonly number[],
  grabbedIdx: number,
): CollapsedGroupDrag<T> | null {
  if (grabbedIdx < 0 || grabbedIdx >= rows.length || rows.length < 2) {
    return null;
  }
  const unique = [...new Set(selectedIndices.filter((i) => i >= 0 && i < rows.length))].sort(
    (a, b) => a - b,
  );
  if (unique.length < 2 || unique.length >= rows.length) {
    return null;
  }
  const selectedSet = new Set(unique);
  if (!selectedSet.has(grabbedIdx)) {
    return null;
  }

  const allKeys = queueRowKeys(rows);
  const heldKeys = unique.map((i) => allKeys[i]);
  const heldRows = unique.map((i) => rows[i]);
  const grabbedKey = allKeys[grabbedIdx];

  let unselectedBefore = 0;
  const unselectedRows: T[] = [];
  const unselectedKeys: string[] = [];
  for (let i = 0; i < rows.length; i++) {
    if (selectedSet.has(i)) {
      continue;
    }
    if (i < grabbedIdx) {
      unselectedBefore++;
    }
    unselectedRows.push(rows[i]);
    unselectedKeys.push(allKeys[i]);
  }

  const collapsedRows = [...unselectedRows];
  collapsedRows.splice(unselectedBefore, 0, rows[grabbedIdx]);
  const collapsedKeys = [...unselectedKeys];
  collapsedKeys.splice(unselectedBefore, 0, grabbedKey);

  return {
    collapsedRows: reindexQueueRows(collapsedRows),
    collapsedKeys,
    heldKeys,
    heldRows,
    preDragRows: [...rows],
    preDragKeys: allKeys,
    grabbedKey,
    slotIndex: unselectedBefore,
  };
}

/** Expands a collapsed group card back into contiguous queue rows at its drop slot. */
export function expandSelectionAfterDrag<T extends { index: number }>(
  group: CollapsedGroupDrag<T>,
  collapsedRows: readonly T[],
  collapsedKeys: readonly string[],
): {
  expandedRows: T[];
  expandedKeys: string[];
  targetSlotIdx: number;
  nextSelectedIndices: number[];
  orderChanged: boolean;
} {
  const foundIdx = collapsedKeys.indexOf(group.grabbedKey);
  const targetSlotIdx = foundIdx >= 0 ? foundIdx : group.slotIndex;

  const remainingRows = collapsedRows.filter((_, i) => i !== targetSlotIdx);
  const remainingKeys = collapsedKeys.filter((_, i) => i !== targetSlotIdx);

  const expandedRows = [...remainingRows];
  expandedRows.splice(targetSlotIdx, 0, ...group.heldRows);
  const expandedKeys = [...remainingKeys];
  expandedKeys.splice(targetSlotIdx, 0, ...group.heldKeys);

  const nextSelectedIndices = group.heldRows.map((_, k) => targetSlotIdx + k);
  const orderChanged =
    expandedKeys.length !== group.preDragKeys.length ||
    expandedKeys.some((key, i) => key !== group.preDragKeys[i]);

  return {
    expandedRows: reindexQueueRows(expandedRows),
    expandedKeys,
    targetSlotIdx,
    nextSelectedIndices,
    orderChanged,
  };
}

/** Checks whether sorted indices already form one contiguous block starting at `to`. */
export function isContiguousBlockAt(indices: readonly number[], to: number): boolean {
  return (
    indices.length > 0 &&
    indices[0] === to &&
    indices[indices.length - 1] === to + indices.length - 1
  );
}

/** Resolves a group drop onto the latest backend queue, handling mid-drag shifts. */
export function resolveGroupDragCommit<T extends { path: string }>(
  backendRows: readonly T[],
  group: Pick<CollapsedGroupDrag<T>, "preDragRows" | "heldKeys">,
  collapsedKeys: readonly string[],
  targetSlotIdx: number,
): { indices: number[]; to: number } | null {
  const backendKeys = queueRowKeys(backendRows);
  const indices = group.heldKeys
    .map((key) => backendKeys.indexOf(key))
    .filter((idx) => idx >= 0)
    .sort((a, b) => a - b);
  if (indices.length === 0) {
    return null;
  }

  const maxTo = Math.max(0, backendRows.length - indices.length);
  if (sameQueuePaths(backendRows, group.preDragRows)) {
    return { indices, to: Math.max(0, Math.min(maxTo, targetSlotIdx)) };
  }

  const heldSet = new Set(group.heldKeys);
  let to = maxTo;
  for (let i = targetSlotIdx + 1; i < collapsedKeys.length; i++) {
    const candidateKey = collapsedKeys[i];
    if (heldSet.has(candidateKey)) {
      continue;
    }
    const succIdx = backendKeys.indexOf(candidateKey);
    if (succIdx >= 0) {
      const heldBefore = indices.filter((idx) => idx < succIdx).length;
      to = succIdx - heldBefore;
      break;
    }
  }

  return { indices, to: Math.max(0, Math.min(maxTo, to)) };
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
  if (
    !animateNeighbors ||
    node.getAttribute("data-dragging") === "true" ||
    node.getAttribute("data-merging-target") === "true" ||
    prefersReducedMotion()
  ) {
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
