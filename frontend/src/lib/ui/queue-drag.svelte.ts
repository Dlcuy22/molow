import { tick, untrack } from "svelte";
import type { QueueRow } from "../../../bindings/github.com/dlcuy22/molow/backend/models";
import type { TrackSelectionHandle } from "../track-selection";
import {
  beginSlotDrag,
  capturePointer,
  classifyPendingDrag,
  collapseSelectionForDrag,
  DRAG_HOLD_MS,
  expandSelectionAfterDrag,
  isContiguousBlockAt,
  measureSlots,
  moveItem,
  prefersReducedMotion,
  queueRowKeys,
  refreshDragSlots,
  reindexQueueRows,
  releasePointer,
  resolveDragCommit,
  resolveGroupDragCommit,
  sameQueuePaths,
  stepSlotDrag,
  type CollapsedGroupDrag,
  type PendingSlotDrag,
  type VerticalDragSession,
} from "./vertical-reorder";

export interface QueueDragOptions {
  initialRows: readonly QueueRow[];
  selection: TrackSelectionHandle;
  getRows: () => readonly QueueRow[];
  getRowsContainer: () => HTMLElement | undefined;
  getIndexOffset?: () => number;
  onBeforeGroupCollapse?: (grabbedIdx: number, slotIndex: number, collapsedLen: number) => void;
  onMove: (from: number, to: number) => void;
  onMoveGroup: (indices: number[], to: number) => void;
}

/**
 * Manages full-row hold-and-drag reordering for a queue list, collapsing
 * multi-selected rows into a single movable group slot once a drag starts.
 */
export class QueueDragController {
  displayRows = $state<QueueRow[]>([]);
  pressedKey = $state<string | null>(null);
  draggingKey = $state<string | null>(null);
  suppressHoverPath = $state<string | null>(null);
  dragTranslateY = $state(0);
  activeGroupCount = $state(0);
  mergingKey = $state<string | null>(null);

  private activeGroup: CollapsedGroupDrag<QueueRow> | null = null;
  private activeGroupKeys = $state<string[] | null>(null);
  readonly keyList = $derived.by(() => this.activeGroupKeys ?? queueRowKeys(this.displayRows));
  readonly dragging = $derived(this.draggingKey !== null);
  readonly merging = $derived(this.mergingKey !== null);
  readonly activeIndex = $derived(this.displayRows.findIndex((r) => r.active));

  private opts: QueueDragOptions;
  private lastRowsProp: readonly QueueRow[];
  private dragSession: VerticalDragSession | null = null;
  private pendingDrag: PendingSlotDrag | null = null;
  private holdTimer: ReturnType<typeof setTimeout> | undefined;
  private pendingSyncTimer: ReturnType<typeof setTimeout> | undefined;
  private pendingCommitRows: readonly QueueRow[] | null = null;
  private suppressClickAfterDrag = false;
  private dragPointerId: number | null = null;
  private rowsShiftedDuringDrag = false;
  private activatingGroup = false;
  private activationToken = 0;
  private latestClientY = 0;
  private singleSelectedOnStart = false;
  private mergeGhosts: HTMLElement[] = [];

  constructor(opts: QueueDragOptions) {
    this.opts = opts;
    this.displayRows = [...opts.initialRows];
    this.lastRowsProp = opts.initialRows;
  }

  readonly shouldIgnoreClick = (): boolean => this.suppressClickAfterDrag;

  get isGestureActive(): boolean {
    return this.draggingKey !== null || this.pendingDrag !== null || this.activatingGroup;
  }

  syncRows(incoming: readonly QueueRow[]): void {
    if (incoming === this.lastRowsProp) {
      return;
    }
    this.lastRowsProp = incoming;
    // Freeze incoming snapshots while holding or dragging so slot indices cannot shift mid-gesture.
    if (untrack(() => this.draggingKey !== null || this.pendingDrag !== null || this.activatingGroup)) {
      const baseline = this.activeGroup?.preDragRows ?? untrack(() => this.displayRows);
      if (
        (untrack(() => this.draggingKey) !== null || this.activatingGroup) &&
        !sameQueuePaths(baseline, incoming)
      ) {
        this.rowsShiftedDuringDrag = true;
      }
      return;
    }
    // Hold optimistic order until molo's control loop publishes the moved queue,
    // ignoring the synchronous pre-move snapshot from PlayerService.command.
    if (this.pendingSyncTimer !== undefined && this.pendingCommitRows !== null) {
      if (!sameQueuePaths(this.pendingCommitRows, incoming)) {
        return;
      }
      this.cancelPendingSync();
      this.displayRows = [...incoming];
      return;
    }
    this.cancelPendingSync();
    this.displayRows = [...incoming];
  }

  cleanup(): void {
    clearTimeout(this.holdTimer);
    this.cancelPendingSync();
    this.clearMergeGhosts();
  }

  private clearMergeGhosts(): void {
    for (const ghost of this.mergeGhosts) {
      for (const anim of ghost.getAnimations?.() ?? []) {
        anim.cancel();
      }
      ghost.remove();
    }
    this.mergeGhosts = [];
  }

  private captureMergeGhosts(
    container: HTMLElement,
    group: CollapsedGroupDrag<QueueRow>,
  ): Array<{ clone: HTMLElement; rect: DOMRect }> {
    if (
      prefersReducedMotion() ||
      typeof HTMLElement === "undefined" ||
      typeof container.appendChild !== "function" ||
      typeof container.getBoundingClientRect !== "function"
    ) {
      return [];
    }
    const heldSet = new Set(group.heldKeys);
    const out: Array<{ clone: HTMLElement; rect: DOMRect }> = [];
    for (const el of container.querySelectorAll<HTMLElement>(":scope > div[data-drag-key]")) {
      const rowKey = el.dataset.dragKey ?? "";
      if (!rowKey || rowKey === group.grabbedKey || !heldSet.has(rowKey)) {
        continue;
      }
      if (typeof el.cloneNode !== "function" || typeof el.getBoundingClientRect !== "function") {
        continue;
      }
      const clone = el.cloneNode(true) as HTMLElement;
      clone.removeAttribute("data-drag-key");
      clone.removeAttribute("data-track-index");
      clone.removeAttribute("data-dragging");
      clone.removeAttribute("data-merging-target");
      clone.removeAttribute("data-picked");
      clone.setAttribute("aria-hidden", "true");
      clone
        .querySelectorAll?.("[data-pick],[data-play],[data-drag-key],[data-track-index]")
        .forEach((node) => {
          node.removeAttribute("data-pick");
          node.removeAttribute("data-play");
          node.removeAttribute("data-drag-key");
          node.removeAttribute("data-track-index");
        });
      clone.querySelectorAll?.("button,[tabindex]").forEach((node) => {
        (node as HTMLElement).tabIndex = -1;
      });
      out.push({ clone, rect: el.getBoundingClientRect() });
    }
    return out;
  }

  private playMergeGhosts(
    container: HTMLElement,
    ghosts: Array<{ clone: HTMLElement; rect: DOMRect }>,
    targetViewportTop: number,
  ): void {
    this.clearMergeGhosts();
    if (ghosts.length === 0) {
      return;
    }
    const containerRect = container.getBoundingClientRect();
    for (const { clone, rect } of ghosts) {
      clone.style.position = "absolute";
      clone.style.left = `${rect.left - containerRect.left}px`;
      clone.style.top = `${rect.top - containerRect.top}px`;
      clone.style.width = `${rect.width}px`;
      clone.style.height = `${rect.height}px`;
      clone.style.zIndex = "9";
      clone.style.pointerEvents = "none";
      clone.style.margin = "0";
      container.appendChild(clone);
      if (typeof clone.animate !== "function") {
        clone.remove();
        continue;
      }
      this.mergeGhosts.push(clone);
      const dy = targetViewportTop - rect.top;
      const anim = clone.animate(
        [
          { transform: "translate3d(0, 0, 0) scale(1)", opacity: 0.92 },
          { transform: `translate3d(0, ${dy}px, 0) scale(0.96)`, opacity: 0 },
        ],
        { duration: 160, easing: "cubic-bezier(0.22, 1, 0.36, 1)", fill: "forwards" },
      );
      anim.onfinish = () => {
        clone.remove();
        const idx = this.mergeGhosts.indexOf(clone);
        if (idx >= 0) {
          this.mergeGhosts.splice(idx, 1);
        }
      };
    }
  }

  private clearPending(): void {
    clearTimeout(this.holdTimer);
    this.holdTimer = undefined;
    this.pendingDrag = null;
    this.pressedKey = null;
  }

  private cancelPendingSync(): void {
    clearTimeout(this.pendingSyncTimer);
    this.pendingSyncTimer = undefined;
    this.pendingCommitRows = null;
  }

  private scheduleCommitSync(committedRows: readonly QueueRow[]): void {
    this.cancelPendingSync();
    this.pendingCommitRows = [...committedRows];
    this.pendingSyncTimer = setTimeout(() => {
      this.pendingSyncTimer = undefined;
      this.pendingCommitRows = null;
      this.displayRows = [...this.opts.getRows()];
    }, 600);
  }

  startDrag(e: PointerEvent, key: string, fullIndex: number): void {
    const queueRowsEl = this.opts.getRowsContainer();
    if (
      e.button !== 0 ||
      e.shiftKey ||
      e.ctrlKey ||
      e.metaKey ||
      !queueRowsEl ||
      this.displayRows.length < 2
    ) {
      return;
    }
    if (
      typeof Element !== "undefined" &&
      e.target instanceof Element &&
      e.target.closest('[role="link"],a,input,textarea,select,[contenteditable]')
    ) {
      return;
    }
    this.suppressClickAfterDrag = false;
    this.clearMergeGhosts();
    this.cancelPendingSync();
    this.dragPointerId = e.pointerId;
    this.latestClientY = e.clientY;
    e.stopPropagation();
    this.suppressHoverPath = null;
    this.clearPending();
    this.pendingDrag = {
      key,
      index: fullIndex,
      startX: e.clientX,
      startY: e.clientY,
      clientY: e.clientY,
    };
    this.pressedKey = key;
    this.holdTimer = setTimeout(() => {
      if (this.pendingDrag) {
        void this.activateDrag(this.pendingDrag.clientY);
      }
    }, DRAG_HOLD_MS);
  }

  private async activateDrag(clientY: number): Promise<void> {
    const queueRowsEl = this.opts.getRowsContainer();
    if (!this.pendingDrag || !queueRowsEl) {
      this.clearPending();
      return;
    }
    const { key, index } = this.pendingDrag;
    this.clearPending();
    this.cancelPendingSync();

    const selectedIndices = this.opts.selection.selectedIndices();
    if (selectedIndices.length > 0 && !selectedIndices.includes(index)) {
      this.opts.selection.clear();
    }

    const group =
      selectedIndices.length > 1 && selectedIndices.includes(index)
        ? collapseSelectionForDrag(this.displayRows, selectedIndices, index)
        : null;

    if (!group) {
      const session = beginSlotDrag(
        queueRowsEl,
        ":scope > div[data-drag-key]",
        key,
        clientY,
        index,
      );
      if (!session) {
        return;
      }
      this.singleSelectedOnStart = selectedIndices.length === 1 && selectedIndices[0] === index;
      this.dragSession = session;
      this.draggingKey = key;
      this.dragTranslateY = 0;
      this.rowsShiftedDuringDrag = false;
      if (this.dragPointerId !== null) {
        capturePointer(queueRowsEl, this.dragPointerId);
      }
      return;
    }

    const preSlots = measureSlots(queueRowsEl, ":scope > div[data-drag-key]");
    const grabbedSlot = preSlots.find((s) => s.key === key);
    const grabOffsetInRow = grabbedSlot ? clientY - grabbedSlot.top : undefined;
    const ghosts = this.captureMergeGhosts(queueRowsEl, group);

    const token = ++this.activationToken;
    this.activatingGroup = true;
    this.mergingKey = group.grabbedKey;
    this.singleSelectedOnStart = false;
    this.opts.selection.setDraggingGroup(true, group.grabbedKey);
    this.activeGroup = group;
    this.activeGroupKeys = group.collapsedKeys;
    this.activeGroupCount = group.heldRows.length;
    this.displayRows = group.collapsedRows;
    this.opts.onBeforeGroupCollapse?.(index, group.slotIndex, group.collapsedRows.length);

    // Wait for Svelte to flush the collapsed slot DOM before measuring rects.
    await tick();
    if (!this.activatingGroup || token !== this.activationToken) {
      return;
    }
    this.activatingGroup = false;

    const postSlots = measureSlots(queueRowsEl, ":scope > div[data-drag-key]");
    const newSlot = postSlots.find((s) => s.key === group.grabbedKey);
    const clampedOffset =
      grabOffsetInRow !== undefined && newSlot
        ? Math.max(0, Math.min(newSlot.height, grabOffsetInRow))
        : undefined;

    const currentY = this.latestClientY;
    const session = beginSlotDrag(
      queueRowsEl,
      ":scope > div[data-drag-key]",
      group.grabbedKey,
      currentY,
      group.slotIndex,
      "dragKey",
      clampedOffset,
    );
    if (!session) {
      this.restoreGroup(group, false);
      return;
    }

    this.dragSession = session;
    this.draggingKey = group.grabbedKey;
    this.mergingKey = null;
    this.rowsShiftedDuringDrag = false;
    const offset = this.opts.getIndexOffset?.() ?? 0;
    const visibleIdx = group.slotIndex - offset;
    const step = visibleIdx >= 0 ? stepSlotDrag(session, visibleIdx, currentY) : { targetIdx: visibleIdx, translateY: 0 };
    if (visibleIdx >= 0 && step.targetIdx !== visibleIdx) {
      const toFullIdx = offset + step.targetIdx;
      this.displayRows = reindexQueueRows(moveItem(this.displayRows, group.slotIndex, toFullIdx));
      if (this.activeGroupKeys) {
        this.activeGroupKeys = moveItem(this.activeGroupKeys, group.slotIndex, toFullIdx);
      }
    }
    if (visibleIdx >= 0 && postSlots.length > 0) {
      const finalSlotTop = postSlots[step.targetIdx]?.top ?? newSlot?.top ?? currentY;
      const rawDesiredTop = currentY - session.grabOffsetY;
      const minTop = postSlots[0].top - 6;
      const maxTop = postSlots[postSlots.length - 1].top + 6;
      if (rawDesiredTop > maxTop) {
        session.grabOffsetY += rawDesiredTop - maxTop;
        this.dragTranslateY = maxTop - finalSlotTop;
      } else if (rawDesiredTop < minTop) {
        session.grabOffsetY -= minTop - rawDesiredTop;
        this.dragTranslateY = minTop - finalSlotTop;
      } else {
        this.dragTranslateY = step.translateY;
      }
    } else {
      this.dragTranslateY = step.translateY;
    }
    const currentSlotIdx = this.keyList.indexOf(group.grabbedKey) - offset;
    const targetTop = (postSlots[currentSlotIdx]?.top ?? newSlot?.top ?? currentY) + this.dragTranslateY;
    this.playMergeGhosts(queueRowsEl, ghosts, targetTop);
    if (this.dragPointerId !== null) {
      capturePointer(queueRowsEl, this.dragPointerId);
    }
  }

  private restoreGroup(group: CollapsedGroupDrag<QueueRow>, clearSelection: boolean): void {
    this.clearMergeGhosts();
    this.activatingGroup = false;
    this.mergingKey = null;
    this.activeGroup = null;
    this.activeGroupKeys = null;
    this.activeGroupCount = 0;
    this.displayRows = group.preDragRows;
    if (clearSelection) {
      this.opts.selection.clear();
    } else {
      this.opts.selection.setDraggingGroup(false);
    }
  }

  onPointerMove(e: PointerEvent): void {
    this.latestClientY = e.clientY;
    if (this.pendingDrag && this.draggingKey === null && !this.activatingGroup) {
      this.pendingDrag.clientY = e.clientY;
      const decision = classifyPendingDrag(this.pendingDrag, e.clientX, e.clientY);
      if (decision === "cancel") {
        this.clearPending();
        return;
      }
      if (decision === "start") {
        void this.activateDrag(e.clientY);
      } else {
        return;
      }
    }
    if (!this.dragSession || this.draggingKey === null) {
      return;
    }
    if ((e.buttons & 1) === 0) {
      this.stopDrag(true);
      return;
    }
    const offset = this.opts.getIndexOffset?.() ?? 0;
    const currentFullIdx = this.keyList.indexOf(this.draggingKey);
    const visibleIdx = currentFullIdx - offset;
    if (visibleIdx < 0) {
      return;
    }
    const { targetIdx, translateY } = stepSlotDrag(this.dragSession, visibleIdx, e.clientY);
    if (targetIdx !== visibleIdx) {
      const toFullIdx = offset + targetIdx;
      this.displayRows = reindexQueueRows(moveItem(this.displayRows, currentFullIdx, toFullIdx));
      if (this.activeGroupKeys) {
        this.activeGroupKeys = moveItem(this.activeGroupKeys, currentFullIdx, toFullIdx);
      }
    }
    this.dragTranslateY = translateY;
  }

  stopDrag(commit = true): void {
    const hadPending = this.pendingDrag !== null;
    this.clearPending();
    this.clearMergeGhosts();

    if (this.activatingGroup) {
      this.activationToken++;
      this.activatingGroup = false;
      if (this.activeGroup) {
        this.restoreGroup(this.activeGroup, false);
      }
      this.dragPointerId = null;
      return;
    }

    if (!this.dragSession) {
      if (hadPending && !commit) {
        this.suppressClickAfterDrag = false;
      }
      this.dragPointerId = null;
      return;
    }

    const session = this.dragSession;
    const currentKeys = this.keyList;
    const targetIdx = currentKeys.indexOf(session.key);
    const queueRowsEl = this.opts.getRowsContainer();

    this.dragSession = null;
    this.draggingKey = null;
    this.dragTranslateY = 0;
    this.suppressHoverPath = targetIdx >= 0 ? (this.displayRows[targetIdx]?.path ?? null) : null;

    // Release after an active hold/drag should never fire click-to-play.
    if (typeof requestAnimationFrame === "function") {
      this.suppressClickAfterDrag = true;
      requestAnimationFrame(() => {
        this.suppressClickAfterDrag = false;
      });
    } else {
      this.suppressClickAfterDrag = false;
    }

    if (queueRowsEl && this.dragPointerId !== null) {
      releasePointer(queueRowsEl, this.dragPointerId);
    }
    this.dragPointerId = null;

    const backendRows = this.opts.getRows();

    if (this.activeGroup) {
      const group = this.activeGroup;
      const keysBeforeExpand = this.activeGroupKeys ?? group.collapsedKeys;
      this.activeGroup = null;
      this.activeGroupKeys = null;
      this.activeGroupCount = 0;

      if (!commit) {
        this.rowsShiftedDuringDrag = false;
        this.displayRows = group.preDragRows;
        this.opts.selection.setDraggingGroup(false);
        return;
      }

      const { expandedRows, targetSlotIdx, nextSelectedIndices, orderChanged } =
        expandSelectionAfterDrag(group, this.displayRows, keysBeforeExpand);

      if (!orderChanged) {
        this.rowsShiftedDuringDrag = false;
        this.displayRows = expandedRows;
        this.opts.selection.setDraggingGroup(false);
        return;
      }

      this.displayRows = expandedRows;
      this.opts.selection.commitGroupReorder(
        expandedRows.map((r) => r.path),
        nextSelectedIndices,
      );

      const resolved = resolveGroupDragCommit(backendRows, group, keysBeforeExpand, targetSlotIdx);
      this.rowsShiftedDuringDrag = false;
      if (!resolved) {
        this.opts.selection.clear();
        this.displayRows = [...backendRows];
        return;
      }
      if (!isContiguousBlockAt(resolved.indices, resolved.to)) {
        this.scheduleCommitSync(expandedRows);
        this.opts.onMoveGroup(resolved.indices, resolved.to);
      } else {
        this.displayRows = [...backendRows];
      }
      return;
    }

    const changed = targetIdx >= 0 && targetIdx !== session.startIndex;
    const singleSelected = this.singleSelectedOnStart;
    this.singleSelectedOnStart = false;

    if (commit && changed) {
      const resolved =
        this.rowsShiftedDuringDrag || !sameQueuePaths(backendRows, this.displayRows)
          ? resolveDragCommit(backendRows, this.displayRows, session.key, targetIdx)
          : { from: session.startIndex, to: targetIdx };
      this.rowsShiftedDuringDrag = false;
      if (!resolved) {
        if (singleSelected) {
          this.opts.selection.clear();
        }
        this.displayRows = [...backendRows];
        return;
      }
      if (resolved.from !== resolved.to) {
        if (singleSelected) {
          this.opts.selection.commitGroupReorder(
            this.displayRows.map((r) => r.path),
            [targetIdx],
          );
        }
        this.scheduleCommitSync(this.displayRows);
        this.opts.onMove(resolved.from, resolved.to);
      } else {
        this.displayRows = [...backendRows];
      }
    } else {
      this.rowsShiftedDuringDrag = false;
      if (!commit || changed) {
        this.displayRows = [...backendRows];
      }
    }
  }

  onLostPointerCapture(): void {
    this.stopDrag(false);
  }

  onListScroll(): void {
    const queueRowsEl = this.opts.getRowsContainer();
    if (this.dragSession && queueRowsEl) {
      refreshDragSlots(this.dragSession, queueRowsEl, ":scope > div[data-drag-key]");
    }
  }
}
