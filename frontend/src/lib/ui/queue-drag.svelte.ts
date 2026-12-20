import { tick, untrack } from "svelte";
import type { QueueRow } from "../../../bindings/github.com/dlcuy22/molow/backend/models";
import type { TrackSelectionHandle } from "../track-selection";
import {
  beginSlotDrag,
  captureMergeGhosts,
  capturePointer,
  classifyPendingDrag,
  clearMergeGhosts,
  collapseSelectionForDrag,
  DRAG_HOLD_MS,
  expandSelectionAfterDrag,
  isContiguousBlockAt,
  measureSlots,
  moveItem,
  playMergeGhosts,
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

export interface ExternalQueueTransfer {
  heldRows: QueueRow[];
  heldKeys: string[];
  sourceIndices: number[];
  preSourceRows: QueueRow[];
  grabbedRow: QueueRow;
  grabbedKey: string;
  selectedSourceIndices: number[];
  pointerId: number | null;
  grabOffsetY: number;
  clientY: number;
}

export interface QueueDragOptions {
  initialRows: readonly QueueRow[];
  selection: TrackSelectionHandle;
  getRows: () => readonly QueueRow[];
  getRowsContainer: () => HTMLElement | undefined;
  getIndexOffset?: () => number;
  allowSingleRow?: boolean;
  onBeforeGroupCollapse?: (grabbedIdx: number, slotIndex: number, collapsedLen: number) => void;
  onBeforeAdoptExternal?: (newLen: number) => void;
  shouldCrossTop?: (cardCenterY: number, desiredTop: number) => boolean;
  onCrossTop?: (transfer: ExternalQueueTransfer) => Promise<boolean> | boolean;
  shouldCrossBottom?: (cardCenterY: number, desiredTop: number) => boolean;
  onCrossBottom?: (transfer: ExternalQueueTransfer) => Promise<boolean> | boolean;
  onPromoteExternal?: (
    sourceIndices: number[],
    toQueueIndex: number,
    promotedRows: readonly QueueRow[],
  ) => void;
  onCancelExternal?: (preSourceRows: readonly QueueRow[], selectedIndices: readonly number[]) => void;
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
  private externalTransfer: ExternalQueueTransfer | null = null;
  private handoffInFlight = false;
  private sourceDetached = false;

  constructor(opts: QueueDragOptions) {
    this.opts = opts;
    this.displayRows = [...opts.initialRows];
    this.lastRowsProp = opts.initialRows;
  }

  readonly shouldIgnoreClick = (): boolean => this.suppressClickAfterDrag;

  get isGestureActive(): boolean {
    return (
      this.draggingKey !== null ||
      this.pendingDrag !== null ||
      this.activatingGroup ||
      this.sourceDetached
    );
  }

  syncRows(incoming: readonly QueueRow[]): void {
    if (incoming === this.lastRowsProp) {
      return;
    }
    this.lastRowsProp = incoming;
    // Freeze incoming snapshots while holding or dragging so slot indices cannot shift mid-gesture.
    if (
      untrack(
        () =>
          this.draggingKey !== null ||
          this.pendingDrag !== null ||
          this.activatingGroup ||
          this.sourceDetached,
      )
    ) {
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
    clearMergeGhosts(this.mergeGhosts);
  }

  confirmExternalRemoval(): void {
    this.handoffInFlight = false;
    this.sourceDetached = false;
    this.scheduleCommitSync(this.displayRows);
  }

  restoreFromCancelledExternal(
    preSourceRows: readonly QueueRow[],
    selectedIndices: readonly number[],
  ): void {
    this.handoffInFlight = false;
    this.sourceDetached = false;
    this.cancelPendingSync();
    this.displayRows = [...preSourceRows];
    if (selectedIndices.length > 0) {
      this.opts.selection.commitGroupReorder(
        preSourceRows.map((r) => r.path),
        selectedIndices,
      );
    } else {
      this.opts.selection.clear();
    }
  }

  private clearExternalAdoption(): void {
    this.externalTransfer = null;
    this.draggingKey = null;
    this.activeGroupCount = 0;
    this.displayRows = [...this.opts.getRows()];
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
      this.displayRows.length === 0 ||
      (!this.opts.allowSingleRow && this.displayRows.length < 2)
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
    clearMergeGhosts(this.mergeGhosts);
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
    const { key, index, startY } = this.pendingDrag;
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
        startY,
        index,
      );
      if (!session) {
        return;
      }
      this.singleSelectedOnStart = selectedIndices.length === 1 && selectedIndices[0] === index;
      this.dragSession = session;
      this.draggingKey = key;
      this.activeGroupCount = 0;
      const offset = this.opts.getIndexOffset?.() ?? 0;
      const visibleIdx = index - offset;
      const step = stepSlotDrag(session, visibleIdx, clientY, {
        unclampedTop: Boolean(this.opts.shouldCrossTop && this.opts.onCrossTop),
      });
      this.dragTranslateY = step.translateY;
      this.rowsShiftedDuringDrag = false;
      if (this.dragPointerId !== null) {
        capturePointer(queueRowsEl, this.dragPointerId);
      }
      return;
    }

    const preSlots = measureSlots(queueRowsEl, ":scope > div[data-drag-key]");
    const grabbedSlot = preSlots.find((s) => s.key === key);
    const grabOffsetInRow = grabbedSlot ? startY - grabbedSlot.top : undefined;
    const ghosts = captureMergeGhosts(queueRowsEl, group.grabbedKey, group.heldKeys);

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
    playMergeGhosts(queueRowsEl, ghosts, targetTop, this.mergeGhosts);
    if (this.dragPointerId !== null) {
      capturePointer(queueRowsEl, this.dragPointerId);
    }
  }

  private restoreGroup(group: CollapsedGroupDrag<QueueRow>, clearSelection: boolean): void {
    clearMergeGhosts(this.mergeGhosts);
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
    if (!this.dragSession || this.draggingKey === null || this.handoffInFlight) {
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

    const desiredTop = e.clientY - this.dragSession.grabOffsetY;
    const cardCenterY = desiredTop + this.dragSession.height / 2;
    if (
      this.opts.onCrossTop &&
      this.opts.shouldCrossTop?.(cardCenterY, desiredTop)
    ) {
      void this.triggerHandoff("top", e.clientY);
      return;
    }
    if (
      this.externalTransfer &&
      this.opts.onCrossBottom &&
      this.opts.shouldCrossBottom?.(cardCenterY, desiredTop)
    ) {
      void this.triggerHandoff("bottom", e.clientY);
      return;
    }

    const { targetIdx, translateY } = stepSlotDrag(this.dragSession, visibleIdx, e.clientY, {
      unclampedTop: Boolean(this.opts.shouldCrossTop && this.opts.onCrossTop),
      unclampedBottom: this.externalTransfer !== null && Boolean(this.opts.onCrossBottom),
    });
    if (targetIdx !== visibleIdx) {
      const toFullIdx = offset + targetIdx;
      this.displayRows = reindexQueueRows(moveItem(this.displayRows, currentFullIdx, toFullIdx));
      if (this.activeGroupKeys) {
        this.activeGroupKeys = moveItem(this.activeGroupKeys, currentFullIdx, toFullIdx);
      }
    }
    this.dragTranslateY = translateY;
  }

  private async triggerHandoff(direction: "top" | "bottom", clientY: number): Promise<void> {
    if (!this.dragSession || !this.draggingKey || this.handoffInFlight) {
      return;
    }
    const key = this.draggingKey;
    const currentFullIdx = this.keyList.indexOf(key);
    const session = this.dragSession;
    const pointerId = this.dragPointerId;
    const rowsEl = this.opts.getRowsContainer();
    const backendRows = this.opts.getRows();
    const backendKeys = queueRowKeys(backendRows);

    let transfer: ExternalQueueTransfer;
    if (this.externalTransfer) {
      transfer = {
        ...this.externalTransfer,
        pointerId,
        grabOffsetY: session.grabOffsetY,
        clientY,
      };
    } else if (this.activeGroup) {
      const g = this.activeGroup;
      const sourceIndices = g.heldKeys
        .map((k) => {
          const bIdx = backendKeys.indexOf(k);
          return bIdx >= 0 ? backendRows[bIdx].index : g.preDragKeys.indexOf(k);
        })
        .filter((i) => i >= 0)
        .sort((a, b) => a - b);
      const grabbedRow =
        g.heldRows[g.heldKeys.indexOf(g.grabbedKey)] ??
        this.displayRows[currentFullIdx] ??
        g.heldRows[0];
      transfer = {
        heldRows: g.heldRows,
        heldKeys: g.heldKeys,
        sourceIndices,
        preSourceRows: g.preDragRows,
        grabbedRow,
        grabbedKey: g.grabbedKey,
        selectedSourceIndices: g.heldKeys
          .map((k) => g.preDragKeys.indexOf(k))
          .filter((i) => i >= 0),
        pointerId,
        grabOffsetY: session.grabOffsetY,
        clientY,
      };
    } else {
      const grabbedRow = this.displayRows[currentFullIdx];
      const bIdx = backendKeys.indexOf(session.key);
      const origIdx = bIdx >= 0 ? bIdx : session.startIndex;
      const sourceIndex = backendRows[origIdx]?.index ?? origIdx;
      transfer = {
        heldRows: grabbedRow ? [grabbedRow] : [],
        heldKeys: [session.key],
        sourceIndices: [sourceIndex],
        preSourceRows: [...backendRows],
        grabbedRow,
        grabbedKey: session.key,
        selectedSourceIndices: this.singleSelectedOnStart ? [origIdx] : [],
        pointerId,
        grabOffsetY: session.grabOffsetY,
        clientY,
      };
    }

    if (rowsEl && pointerId !== null) {
      releasePointer(rowsEl, pointerId);
    }

    const wasExternal = this.externalTransfer !== null;
    this.handoffInFlight = true;
    this.dragSession = null;
    this.draggingKey = null;
    this.dragPointerId = null;
    this.dragTranslateY = 0;
    this.activeGroup = null;
    this.activeGroupKeys = null;
    this.activeGroupCount = 0;
    this.externalTransfer = null;
    this.singleSelectedOnStart = false;
    this.opts.selection.setDraggingGroup(false);
    this.displayRows = wasExternal
      ? [...backendRows]
      : reindexQueueRows(this.displayRows.filter((_, i) => i !== currentFullIdx));
    if (direction === "top" && !wasExternal) {
      this.sourceDetached = true;
    }

    let accepted: boolean | undefined = false;
    try {
      accepted =
        direction === "top"
          ? await this.opts.onCrossTop?.(transfer)
          : await this.opts.onCrossBottom?.(transfer);
    } finally {
      this.handoffInFlight = false;
    }
    if (!accepted) {
      this.sourceDetached = false;
      this.displayRows = transfer.preSourceRows;
    }
  }

  async adoptExternalDrag(transfer: ExternalQueueTransfer, insertAtTop = false): Promise<boolean> {
    const queueRowsEl = this.opts.getRowsContainer();
    const token = ++this.activationToken;
    this.clearPending();
    this.cancelPendingSync();
    clearMergeGhosts(this.mergeGhosts);
    this.sourceDetached = false;

    const isReturningToSource = !insertAtTop;
    this.latestClientY = transfer.clientY;
    this.dragPointerId = transfer.pointerId;

    if (isReturningToSource && transfer.heldRows.length > 1) {
      const heldSet = new Set(transfer.selectedSourceIndices);
      const remaining = transfer.preSourceRows.filter((_, i) => !heldSet.has(i));
      const allKeys = queueRowKeys(transfer.preSourceRows);
      const unselectedKeys = allKeys.filter((_, i) => !heldSet.has(i));
      const collapsedRows = reindexQueueRows([transfer.grabbedRow, ...remaining]);
      const collapsedKeys = [transfer.grabbedKey, ...unselectedKeys];
      this.activeGroup = {
        collapsedRows,
        collapsedKeys,
        heldKeys: transfer.heldKeys,
        heldRows: transfer.heldRows,
        preDragRows: transfer.preSourceRows,
        preDragKeys: allKeys,
        grabbedKey: transfer.grabbedKey,
        slotIndex: 0,
      };
      this.activeGroupKeys = collapsedKeys;
      this.activeGroupCount = transfer.heldRows.length;
      this.displayRows = collapsedRows;
      this.opts.selection.setDraggingGroup(true, transfer.grabbedKey);
      this.activatingGroup = true;
    } else if (isReturningToSource) {
      const heldKeySet = new Set(transfer.heldKeys);
      const allKeys = queueRowKeys(transfer.preSourceRows);
      const remaining = transfer.preSourceRows.filter((_, i) => !heldKeySet.has(allKeys[i]));
      const next = reindexQueueRows([transfer.grabbedRow, ...remaining]);
      const remainingKeys = allKeys.filter((k) => !heldKeySet.has(k));
      this.activeGroup = null;
      this.activeGroupKeys = [transfer.grabbedKey, ...remainingKeys];
      this.activeGroupCount = 0;
      this.singleSelectedOnStart = transfer.selectedSourceIndices.length > 0;
      this.displayRows = next;
    } else {
      const base = [...this.opts.getRows()];
      const insertIdx = base.length;
      const next = reindexQueueRows([
        ...base,
        { ...transfer.grabbedRow, active: false },
      ]);
      const adoptedKey = queueRowKeys(next)[insertIdx];
      this.externalTransfer = transfer;
      this.activeGroup = null;
      this.activeGroupKeys = null;
      this.activeGroupCount = transfer.heldRows.length > 1 ? transfer.heldRows.length : 0;
      this.displayRows = next;
      this.draggingKey = adoptedKey;
      this.opts.onBeforeAdoptExternal?.(next.length);
    }

    const abort = (): false => {
      if (this.externalTransfer === transfer) {
        this.clearExternalAdoption();
      } else if (isReturningToSource) {
        this.activeGroup = null;
        this.activeGroupKeys = null;
        this.activeGroupCount = 0;
        this.opts.selection.setDraggingGroup(false);
        this.displayRows = [...this.opts.getRows()];
      }
      return false;
    };

    await tick();
    this.activatingGroup = false;
    if (token !== this.activationToken) {
      return abort();
    }

    const activeEl = queueRowsEl ?? this.opts.getRowsContainer();
    if (!activeEl) {
      return abort();
    }
    const targetKey = isReturningToSource ? transfer.grabbedKey : this.draggingKey;
    if (!targetKey) {
      return abort();
    }
    const slotIdx = this.keyList.indexOf(targetKey);
    const session = beginSlotDrag(
      activeEl,
      ":scope > div[data-drag-key]",
      targetKey,
      transfer.clientY,
      isReturningToSource
        ? Math.max(0, transfer.selectedSourceIndices[0] ?? transfer.sourceIndices[0] ?? 0)
        : slotIdx,
      "dragKey",
      transfer.grabOffsetY,
    );
    if (!session) {
      return abort();
    }
    if (isReturningToSource && transfer.heldRows.length === 1) {
      session.key = transfer.grabbedKey;
    }
    this.dragSession = session;
    this.draggingKey = targetKey;
    const offset = this.opts.getIndexOffset?.() ?? 0;
    const visibleIdx = slotIdx - offset;
    const step =
      visibleIdx >= 0
        ? stepSlotDrag(session, visibleIdx, this.latestClientY, {
            unclampedTop: Boolean(this.opts.shouldCrossTop && this.opts.onCrossTop),
            unclampedBottom: this.externalTransfer !== null && Boolean(this.opts.onCrossBottom),
          })
        : { targetIdx: visibleIdx, translateY: 0 };
    if (visibleIdx >= 0 && step.targetIdx !== visibleIdx) {
      const toFullIdx = offset + step.targetIdx;
      this.displayRows = reindexQueueRows(moveItem(this.displayRows, slotIdx, toFullIdx));
      if (this.activeGroupKeys) {
        this.activeGroupKeys = moveItem(this.activeGroupKeys, slotIdx, toFullIdx);
      }
    }
    this.dragTranslateY = step.translateY;
    if (this.dragPointerId !== null) {
      capturePointer(activeEl, this.dragPointerId);
    }
    return true;
  }

  stopDrag(commit = true): void {
    const hadPending = this.pendingDrag !== null;
    this.clearPending();
    clearMergeGhosts(this.mergeGhosts);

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
      if (this.externalTransfer) {
        const ext = this.externalTransfer;
        this.activationToken++;
        this.clearExternalAdoption();
        this.opts.onCancelExternal?.(ext.preSourceRows, ext.selectedSourceIndices);
      }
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

    if (this.externalTransfer) {
      const ext = this.externalTransfer;
      this.externalTransfer = null;
      this.activeGroupCount = 0;

      if (!commit || targetIdx < 0) {
        this.displayRows = [...backendRows];
        this.opts.onCancelExternal?.(ext.preSourceRows, ext.selectedSourceIndices);
        return;
      }
      const next = [...this.displayRows];
      next.splice(targetIdx, 1, ...ext.heldRows.map((r) => ({ ...r, active: false })));
      const expandedRows = reindexQueueRows(next);
      this.displayRows = expandedRows;
      this.scheduleCommitSync(expandedRows);
      this.opts.onPromoteExternal?.(ext.sourceIndices, targetIdx, ext.heldRows);
      return;
    }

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
        this.rowsShiftedDuringDrag ||
        this.activeGroupKeys !== null ||
        !sameQueuePaths(backendRows, this.displayRows)
          ? resolveDragCommit(backendRows, this.displayRows, session.key, targetIdx)
          : { from: session.startIndex, to: targetIdx };
      this.activeGroupKeys = null;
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
      this.activeGroupKeys = null;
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
