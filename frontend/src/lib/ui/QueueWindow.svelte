<script lang="ts">
  import { onDestroy, untrack } from "svelte";
  import Play from "phosphor-svelte/lib/Play";
  import type { QueueRow } from "../../../bindings/github.com/dlcuy22/molow/backend/models";
  import Cover from "./Cover.svelte";
  import CoverBars from "./CoverBars.svelte";
  import Marquee from "./Marquee.svelte";
  import OverlayScrollbar from "./OverlayScrollbar.svelte";
  import { rowScrollTopForCenter } from "./album-player-queue";
  import { contextMenu, openContextMenu } from "./context-menu.svelte";
  import { isLiked } from "../library";
  import {
    beginSlotDrag,
    capturePointer,
    classifyPendingDrag,
    DRAG_HOLD_MS,
    moveItem,
    queueRowKeys,
    refreshDragSlots,
    reindexQueueRows,
    releasePointer,
    reorderFlip,
    resolveDragCommit,
    sameQueuePaths,
    stepSlotDrag,
    type PendingSlotDrag,
    type VerticalDragSession,
  } from "./vertical-reorder";

  let {
    open = true,
    rows = [],
    playing = false,
    liked = false,
    showCoverBars = true,
    useSpectrumBars = false,
    onplay = (_i: number) => {},
    onmove = (_from: number, _to: number) => {},
    onopenArtist,
  }: {
    open?: boolean;
    rows?: QueueRow[];
    playing?: boolean;
    liked?: boolean;
    showCoverBars?: boolean;
    useSpectrumBars?: boolean;
    onplay?: (index: number) => void;
    onmove?: (from: number, to: number) => void;
    onopenArtist?: (path: string, artist: string) => void;
  } = $props();

  const EXIT_FALLBACK_MS = 200;

  // Occurrence keys stay put when only positions change, so a backend
  // confirmation snapshot never remounts a row or drops focus mid-drag.
  const keyList = $derived.by(() => queueRowKeys(displayRows));

  let rendered = $state(untrack(() => open));
  let animating = $state(false);
  let paneEl: HTMLElement | undefined = $state();
  let listEl: HTMLDivElement | undefined = $state();
  let queueRowsEl: HTMLDivElement | undefined = $state();
  let lastOpen = untrack(() => open);
  let wasOpen = false;
  let displayRows = $state<QueueRow[]>(untrack(() => rows));
  let pressedKey = $state<string | null>(null);
  let draggingKey = $state<string | null>(null);
  let suppressHoverPath = $state<string | null>(null);
  let dragTranslateY = $state(0);
  let dragSession: VerticalDragSession | null = null;
  let pendingDrag: PendingSlotDrag | null = null;
  let holdTimer: ReturnType<typeof setTimeout> | undefined;
  let suppressCoverClick = false;
  let dragPointerId: number | null = null;
  let dragHandleEl: HTMLButtonElement | null = null;
  let rowsShiftedDuringDrag = false;
  let lastRowsProp: readonly QueueRow[] = untrack(() => rows);
  let pendingSyncTimer: ReturnType<typeof setTimeout> | undefined;

  const dragging = $derived(draggingKey !== null);
  const activeIndex = $derived(displayRows.findIndex((r) => r.active));

  $effect(() => {
    const incoming = rows;
    if (incoming === lastRowsProp) {
      return;
    }
    lastRowsProp = incoming;
    // A pending (held, not yet dragging) press also freezes the sync, so a
    // snapshot cannot shift the press origin under the pointer.
    if (untrack(() => draggingKey) !== null || untrack(() => pendingDrag) !== null) {
      if (untrack(() => draggingKey) !== null && !sameQueuePaths(untrack(() => displayRows), incoming)) {
        rowsShiftedDuringDrag = true;
      }
      return;
    }
    clearTimeout(pendingSyncTimer);
    pendingSyncTimer = undefined;
    displayRows = incoming;
  });

  $effect(() => {
    if (typeof document === "undefined") {
      return;
    }
    const prev = document.body.style.cursor;
    if (dragging) {
      document.body.style.cursor = "grabbing";
    }
    return () => {
      document.body.style.cursor = prev;
    };
  });

  onDestroy(() => {
    clearTimeout(holdTimer);
    clearTimeout(pendingSyncTimer);
  });

  function rowFlip(node: Element, animation: { from: DOMRect; to: DOMRect }) {
    return reorderFlip(node, animation, dragging);
  }

  function clearPending() {
    clearTimeout(holdTimer);
    holdTimer = undefined;
    pendingDrag = null;
    pressedKey = null;
  }

  // A drag about to start wins over a queued backend resync, which would
  // otherwise rewrite displayRows under the pointer 600ms later.
  function cancelPendingSync() {
    clearTimeout(pendingSyncTimer);
    pendingSyncTimer = undefined;
  }

  function activateDrag(clientY: number) {
    if (!pendingDrag || !queueRowsEl) {
      clearPending();
      return;
    }
    const { key, index } = pendingDrag;
    clearPending();
    cancelPendingSync();
    const session = beginSlotDrag(queueRowsEl, ":scope > div[data-drag-key]", key, clientY, index);
    if (!session) {
      return;
    }
    dragSession = session;
    draggingKey = key;
    dragTranslateY = 0;
    rowsShiftedDuringDrag = false;
    if (dragHandleEl && dragPointerId !== null) {
      capturePointer(dragHandleEl, dragPointerId);
    }
  }

  function startDrag(e: PointerEvent, key: string, index: number) {
    if (e.button !== 0 || !queueRowsEl || displayRows.length < 2) {
      return;
    }
    cancelPendingSync();
    dragPointerId = e.pointerId;
    dragHandleEl = e.currentTarget as HTMLButtonElement;
    e.stopPropagation();
    suppressHoverPath = null;
    clearPending();
    pendingDrag = {
      key,
      index,
      startX: e.clientX,
      startY: e.clientY,
      clientY: e.clientY,
    };
    pressedKey = key;
    holdTimer = setTimeout(() => {
      if (pendingDrag) {
        activateDrag(pendingDrag.clientY);
      }
    }, DRAG_HOLD_MS);
  }

  function onPointerMove(e: PointerEvent) {
    if (pendingDrag && draggingKey === null) {
      pendingDrag.clientY = e.clientY;
      const decision = classifyPendingDrag(pendingDrag, e.clientX, e.clientY);
      if (decision === "cancel") {
        clearPending();
        return;
      }
      if (decision === "start") {
        activateDrag(e.clientY);
      } else {
        return;
      }
    }
    if (!dragSession || draggingKey === null) {
      return;
    }
    const currentIdx = keyList.indexOf(draggingKey);
    if (currentIdx < 0) {
      return;
    }
    const { targetIdx, translateY } = stepSlotDrag(dragSession, currentIdx, e.clientY);
    if (targetIdx !== currentIdx) {
      displayRows = reindexQueueRows(moveItem(displayRows, currentIdx, targetIdx));
    }
    dragTranslateY = translateY;
  }

  function stopDrag(commit = true) {
    const hadPending = pendingDrag !== null;
    clearPending();
    if (!dragSession) {
      if (hadPending && !commit) {
        suppressCoverClick = false;
      }
      dragPointerId = null;
      dragHandleEl = null;
      return;
    }
    const session = dragSession;
    const targetIdx = keyList.indexOf(session.key);
    const changed = targetIdx >= 0 && targetIdx !== session.startIndex;
    const droppedPath = targetIdx >= 0 ? displayRows[targetIdx].path : null;

    dragSession = null;
    draggingKey = null;
    dragTranslateY = 0;
    suppressHoverPath = droppedPath;

    // Release after an active hold/drag should never fire click-to-play.
    suppressCoverClick = true;
    requestAnimationFrame(() => {
      suppressCoverClick = false;
    });

    if (dragHandleEl && dragPointerId !== null) {
      releasePointer(dragHandleEl, dragPointerId);
    }
    dragPointerId = null;
    dragHandleEl = null;

    if (commit && changed) {
      const resolved =
        rowsShiftedDuringDrag || !sameQueuePaths(rows, displayRows)
          ? resolveDragCommit(rows, displayRows, session.key, targetIdx)
          : { from: session.startIndex, to: targetIdx };
      rowsShiftedDuringDrag = false;
      if (!resolved) {
        // The held track vanished from the backend queue mid-drag, so there
        // is no backend move to send; resync to the backend list instead.
        displayRows = rows;
        return;
      }
      if (resolved.from !== resolved.to) {
        clearTimeout(pendingSyncTimer);
        pendingSyncTimer = setTimeout(() => {
          pendingSyncTimer = undefined;
          displayRows = rows;
        }, 600);
        onmove(resolved.from, resolved.to);
      } else {
        displayRows = rows;
      }
    } else {
      rowsShiftedDuringDrag = false;
      if (!commit || changed) {
        displayRows = rows;
      }
    }
  }

  // Capture loss means the press ended outside the window; finish the drag
  // like a cancel so the grabbing cursor cannot stick.
  function onLostPointerCapture() {
    stopDrag(false);
  }

  function onHandleKey(e: KeyboardEvent, index: number) {
    let targetIdx = -1;
    if (e.key === "ArrowUp" && index > 0) {
      targetIdx = index - 1;
    } else if (e.key === "ArrowDown" && index < displayRows.length - 1) {
      targetIdx = index + 1;
    }
    if (targetIdx < 0) {
      return;
    }
    e.preventDefault();
    displayRows = reindexQueueRows(moveItem(displayRows, index, targetIdx));
    onmove(index, targetIdx);
  }

  // A mid-drag wheel scroll moves every slot; re-measuring keeps the drop
  // target aligned with what is on screen instead of the press-time layout.
  function onListScroll() {
    if (dragSession && queueRowsEl) {
      refreshDragSlots(dragSession, queueRowsEl, ":scope > div[data-drag-key]");
    }
  }

  function finishExit() {
    if (open) return;
    rendered = false;
    animating = false;
  }

  $effect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const reduced =
      typeof window !== "undefined" &&
      window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

    if (open !== lastOpen) {
      animating = !reduced;
      lastOpen = open;
    }

    if (open) {
      rendered = true;
    } else if (rendered) {
      if (
        reduced ||
        (paneEl && typeof getComputedStyle === "function" && getComputedStyle(paneEl).transitionDuration === "0s")
      ) {
        finishExit();
      } else {
        timer = setTimeout(finishExit, EXIT_FALLBACK_MS);
      }
    }

    return () => {
      if (timer !== undefined) clearTimeout(timer);
    };
  });

  $effect(() => {
    const total = rows.length;
    if (!open || !rendered || activeIndex < 0) {
      if (!open) {
        wasOpen = false;
      }
      return;
    }
    if (untrack(() => contextMenu.open || draggingKey !== null)) {
      return;
    }
    const list = listEl;
    const idx = activeIndex;
    if (!list) {
      return;
    }
    const rafId = requestAnimationFrame(() => {
      if (!list.isConnected || contextMenu.open || draggingKey !== null) {
        return;
      }
      const top = rowScrollTopForCenter(idx, total, list.clientHeight);
      const reduced =
        typeof window !== "undefined" &&
        window.matchMedia("(prefers-reduced-motion: reduce)").matches;
      if (!wasOpen || reduced || typeof list.scrollTo !== "function") {
        list.scrollTop = top;
      } else {
        list.scrollTo({ top, behavior: "smooth" });
      }
      wasOpen = true;
    });

    return () => cancelAnimationFrame(rafId);
  });

  function openRowMenu(e: MouseEvent, row: QueueRow, queueIndex = row.index) {
    const label = row.title || row.name || row.path;
    openContextMenu(e, {
      kind: "queueTrack",
      id: row.path,
      label,
      libraryId: "",
      queueIndex,
      liked: row.active ? liked : undefined,
    });
    if (!row.active) {
      const target = contextMenu.target;
      void isLiked(row.path).then((on) => {
        if (contextMenu.open && contextMenu.target === target) {
          contextMenu.target = { ...target!, liked: on };
        }
      });
    }
  }

  function openBlankMenu(e: MouseEvent) {
    if (rows.length === 0) {
      return;
    }
    openContextMenu(e, {
      kind: "queueEmpty",
      id: "queue",
      label: "Queue",
      libraryId: "",
    });
  }
</script>

<svelte:window
  onpointermove={onPointerMove}
  onpointerup={() => stopDrag(true)}
  onpointercancel={() => stopDrag(false)}
  onblur={() => stopDrag(false)}
/>

{#if rendered}
  <aside
    bind:this={paneEl}
    class="queue-pane absolute inset-y-0 right-0 z-20 flex flex-col border-l border-line bg-bg pt-2"
    class:open
    class:queue-pane-animating={animating}
    class:pointer-events-none={!open}
    aria-label="Queue"
    aria-hidden={!open}
    inert={!open}
    data-queue
    onpointerdown={(e) => e.stopPropagation()}
    oncontextmenu={openBlankMenu}
    onanimationend={(e) => {
      if (e.target === e.currentTarget && e.animationName === "queue-in" && open) {
        animating = false;
      }
    }}
    ontransitionend={(e) => {
      if (e.target === e.currentTarget && e.propertyName === "transform" && !open) {
        finishExit();
      }
    }}
  >
    <div class="relative min-h-0 flex-1">
      <div
        id="queue-window-list"
        bind:this={listEl}
        class="scroll-none h-full overflow-y-auto overscroll-contain pl-2 pr-5 pb-2"
        onscroll={onListScroll}
      >
        {#if displayRows.length === 0}
          <p class="px-2 pt-2 text-[12px] text-muted">Nothing queued</p>
        {:else}
          <div bind:this={queueRowsEl} role="list" class="flex flex-col gap-0.5 select-none">
            {#each displayRows as row, i (keyList[i])}
              {@const key = keyList[i]}
              {@const isDragging = draggingKey === key}
              {@const isPressed = pressedKey === key}
              {@const isActive = row.active}
              {@const label = row.title || row.name}
              <div
                animate:rowFlip
                role="listitem"
                data-drag-key={key}
                data-dragging={isDragging ? "true" : undefined}
                class="queue-row group/row relative flex h-[52px] w-full shrink-0 items-center gap-2.5 rounded-lg px-2 {isDragging
                  ? 'z-10 bg-fg/[0.16] shadow-lift'
                  : isActive
                    ? 'bg-surface hover:bg-hover'
                    : 'hover:bg-hover'}"
                style={isDragging
                  ? `transform: translate3d(0, ${dragTranslateY}px, 0) scale(1.01)`
                  : undefined}
                aria-current={isActive ? "true" : undefined}
                onpointerleave={() => {
                  if (suppressHoverPath === row.path) {
                    suppressHoverPath = null;
                  }
                }}
                oncontextmenu={(e) => openRowMenu(e, row, i)}
              >
                <button
                  type="button"
                  class="relative shrink-0 touch-none rounded-[6px] transition-transform duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {isDragging
                    ? 'cursor-grabbing'
                    : 'cursor-pointer'} {isPressed ? 'scale-[0.96]' : ''}"
                  aria-label="Click to play or drag cover to reorder {label}, position {i + 1} of {displayRows.length}. Use ArrowUp and ArrowDown to move."
                  title="Click to play, hold & drag to reorder"
                  onpointerdown={(e) => startDrag(e, key, i)}
                  onlostpointercapture={onLostPointerCapture}
                  onkeydown={(e) => onHandleKey(e, i)}
                  onclick={(e) => {
                    e.stopPropagation();
                    if (suppressCoverClick) {
                      suppressCoverClick = false;
                      return;
                    }
                    onplay(i);
                  }}
                >
                  <Cover id={row.coverId} path={row.path} size={40} radius={6} />
                  {#if isActive && showCoverBars}
                    <span
                      class="pointer-events-none absolute inset-0 grid place-items-center rounded-[6px] text-white"
                      aria-hidden="true"
                    >
                      {#if playing}
                        <CoverBars {playing} useSpectrum={useSpectrumBars} />
                      {/if}
                    </span>
                  {:else if !isActive && !dragging && suppressHoverPath !== row.path}
                    <span
                      class="pointer-events-none absolute inset-0 grid place-items-center rounded-[6px] bg-black/45 opacity-0 transition-opacity duration-150 group-hover/row:opacity-100"
                      aria-hidden="true"
                    >
                      <Play size="14" weight="fill" class="text-white" />
                    </span>
                  {/if}
                </button>

                <button
                  type="button"
                  class="min-w-0 flex-1 cursor-pointer text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                  onclick={() => onplay(i)}
                >
                  <span class="block {isActive ? 'text-[#a5c8f3]' : 'text-fg'}">
                    {#if isActive}
                      <Marquee
                        text={label}
                        class="font-display text-[13px] font-semibold leading-tight"
                      />
                    {:else}
                      <span
                        class="block truncate font-display text-[13px] font-semibold leading-tight"
                        title={label}
                      >
                        {label}
                      </span>
                    {/if}
                  </span>
                  {#if onopenArtist && row.path.startsWith("ytm:") && row.artist}
                    <span
                      role="link"
                      tabindex="0"
                      class="mt-0.5 block w-fit max-w-full cursor-pointer truncate text-[11px] leading-tight text-muted transition-colors hover:text-fg hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                      onpointerdown={(e) => e.stopPropagation()}
                      onclick={(e) => {
                        e.stopPropagation();
                        onopenArtist(row.path, row.artist);
                      }}
                      onkeydown={(e) => {
                        if (e.key === "Enter" || e.key === " ") {
                          e.preventDefault();
                          e.stopPropagation();
                          onopenArtist(row.path, row.artist);
                        }
                      }}
                    >
                      {row.artist}
                    </span>
                  {:else}
                    <span class="mt-0.5 block truncate text-[11px] leading-tight text-muted">
                      {row.artist}
                    </span>
                  {/if}
                </button>
              </div>
            {/each}
          </div>
        {/if}
      </div>

      <OverlayScrollbar
        target={listEl}
        controlsId="queue-window-list"
        label="Queue scroll"
        contentKey={displayRows.length}
      />
    </div>
  </aside>
{/if}

<style>
  .queue-pane {
    width: var(--queue-pane-w, clamp(256px, 21vw, 310px));
    transform: translate3d(100%, 0, 0);
    transition: transform var(--queue-duration, 120ms) var(--queue-exit-ease, cubic-bezier(0.42, 0, 1, 1));
  }

  .queue-pane.open {
    transform: translate3d(0, 0, 0);
    animation: queue-in var(--queue-duration, 120ms) var(--queue-enter-ease, cubic-bezier(0, 0, 0.58, 1));
  }

  @keyframes queue-in {
    from {
      transform: translate3d(100%, 0, 0);
    }
    to {
      transform: translate3d(0, 0, 0);
    }
  }

  .queue-pane-animating {
    will-change: transform;
    backface-visibility: hidden;
  }

  .queue-row:not([data-dragging="true"]) {
    transition: background-color var(--dur-fast) ease;
  }

  @media (prefers-reduced-motion: reduce) {
    .queue-pane {
      transition: none;
    }
    .queue-pane.open {
      animation: none;
    }
    .queue-row:not([data-dragging="true"]) {
      transition: none;
    }
  }
</style>
