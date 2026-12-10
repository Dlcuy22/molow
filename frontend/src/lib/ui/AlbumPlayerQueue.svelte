<script lang="ts">
  import { onDestroy, untrack } from "svelte";
  import ListPlusIcon from "phosphor-svelte/lib/ListPlusIcon";
  import Play from "phosphor-svelte/lib/Play";
  import type { QueueRow } from "../../../bindings/github.com/dlcuy22/molow/backend/models";
  import Cover from "./Cover.svelte";
  import CoverBars from "./CoverBars.svelte";
  import Marquee from "./Marquee.svelte";
  import OverlayScrollbar from "./OverlayScrollbar.svelte";
  import { computeVirtualRange, rowScrollTopForCenter, type VirtualRange } from "./album-player-queue";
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
    open = false,
    rows = [],
    upNext = [],
    autoMixDisabled = false,
    autoMixLoading = false,
    playing = false,
    liked = false,
    showCoverBars = true,
    useSpectrumBars = false,
    accent = "",
    fadeBottom = false,
    translucentBg = false,
    onplay = (_index: number) => {},
    onplayUpNext = (_index: number) => {},
    onmove = (_from: number, _to: number) => {},
    ontoggleAutoMix = (_disabled: boolean) => {},
    onopenArtist,
    oncreatePlaylist,
  }: {
    open?: boolean;
    rows?: QueueRow[];
    upNext?: QueueRow[];
    autoMixDisabled?: boolean;
    autoMixLoading?: boolean;
    playing?: boolean;
    liked?: boolean;
    showCoverBars?: boolean;
    useSpectrumBars?: boolean;
    accent?: string;
    fadeBottom?: boolean;
    translucentBg?: boolean;
    onplay?: (index: number) => void;
    onplayUpNext?: (index: number) => void;
    onmove?: (from: number, to: number) => void;
    ontoggleAutoMix?: (disabled: boolean) => void;
    onopenArtist?: (path: string, artist: string) => void;
    oncreatePlaylist?: (refs: string[]) => void;
  } = $props();

  const EXIT_FALLBACK_MS = 200;
  const listFade = [
    "-webkit-mask-image: linear-gradient(to bottom, #000 calc(100% - 96px), transparent 100%)",
    "mask-image: linear-gradient(to bottom, #000 calc(100% - 96px), transparent 100%)",
  ].join("; ");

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
  let lastRowsProp: readonly QueueRow[] = untrack(() => rows);
  let pendingSyncTimer: ReturnType<typeof setTimeout> | undefined;
  let pressedKey = $state<string | null>(null);
  let draggingKey = $state<string | null>(null);
  let suppressHoverPath = $state<string | null>(null);
  let dragTranslateY = $state(0);
  let dragSession: VerticalDragSession | null = null;
  let pendingDrag: PendingSlotDrag | null = null;
  let holdTimer: ReturnType<typeof setTimeout> | undefined;
  let suppressCoverClick = false;
  let dragPointerId: number | null = null;
  let rowsShiftedDuringDrag = false;
  let range = $state<VirtualRange>(computeVirtualRange(untrack(() => rows.length), 0, 0));

  const dragging = $derived(draggingKey !== null);
  const activeIndex = $derived(displayRows.findIndex((r) => r.active));
  const visibleRows = $derived(displayRows.slice(range.start, range.end));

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
    dragSession = session;
    draggingKey = key;
    dragTranslateY = 0;
    rowsShiftedDuringDrag = false;
    // Capture on the stationary list container: capturing on the row button
    // drops capture in Chromium whenever Svelte's {#each} insertBefore moves
    // the row downward.
    if (dragPointerId !== null) {
      capturePointer(queueRowsEl, dragPointerId);
    }
  }

  function startDrag(e: PointerEvent, key: string, fullIndex: number) {
    if (e.button !== 0 || !queueRowsEl || displayRows.length < 2) {
      return;
    }
    cancelPendingSync();
    dragPointerId = e.pointerId;
    e.stopPropagation();
    suppressHoverPath = null;
    clearPending();
    pendingDrag = {
      key,
      index: fullIndex,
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
    if ((e.buttons & 1) === 0) {
      stopDrag(true);
      return;
    }
    const currentFullIdx = keyList.indexOf(draggingKey);
    const visibleIdx = currentFullIdx - range.start;
    if (visibleIdx < 0) {
      return;
    }
    const { targetIdx, translateY } = stepSlotDrag(dragSession, visibleIdx, e.clientY);
    if (targetIdx !== visibleIdx) {
      const toFullIdx = range.start + targetIdx;
      displayRows = reindexQueueRows(moveItem(displayRows, currentFullIdx, toFullIdx));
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

    if (queueRowsEl && dragPointerId !== null) {
      releasePointer(queueRowsEl, dragPointerId);
    }
    dragPointerId = null;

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

  function onHandleKey(e: KeyboardEvent, fullIndex: number) {
    let targetIdx = -1;
    if (e.key === "ArrowUp" && fullIndex > 0) {
      targetIdx = fullIndex - 1;
    } else if (e.key === "ArrowDown" && fullIndex < displayRows.length - 1) {
      targetIdx = fullIndex + 1;
    }
    if (targetIdx < 0) {
      return;
    }
    e.preventDefault();
    displayRows = reindexQueueRows(moveItem(displayRows, fullIndex, targetIdx));
    onmove(fullIndex, targetIdx);
  }

  // A mid-drag wheel scroll moves every slot; re-measuring keeps the drop
  // target aligned with what is on screen instead of the press-time layout.
  function onListScroll() {
    if (dragSession && queueRowsEl) {
      refreshDragSlots(dragSession, queueRowsEl, ":scope > div[data-drag-key]");
    }
  }

  function syncRange(total: number) {
    // A pending press freezes the virtual window too, so a snapshot landing
    // between press and drag-start cannot re-window rows under the pointer.
    if (dragSession || pendingDrag !== null) {
      return;
    }
    const next = computeVirtualRange(total, listEl?.scrollTop ?? 0, listEl?.clientHeight ?? 0);
    if (
      next.start !== range.start ||
      next.end !== range.end ||
      next.topPad !== range.topPad ||
      next.bottomPad !== range.bottomPad
    ) {
      range = next;
    }
  }

  $effect(() => {
    const list = listEl;
    const isRendered = rendered;
    const total = displayRows.length;
    if (!isRendered || !list) {
      syncRange(total);
      return;
    }

    let rafId: number | undefined;
    const update = () => syncRange(total);
    const scheduleUpdate = () => {
      if (rafId !== undefined) return;
      rafId = requestAnimationFrame(() => {
        rafId = undefined;
        update();
      });
    };

    update();
    list.addEventListener("scroll", scheduleUpdate, { passive: true });
    let ro: ResizeObserver | undefined;
    if (typeof ResizeObserver !== "undefined") {
      ro = new ResizeObserver(scheduleUpdate);
      ro.observe(list);
    }

    return () => {
      list.removeEventListener("scroll", scheduleUpdate);
      ro?.disconnect();
      if (rafId !== undefined) cancelAnimationFrame(rafId);
    };
  });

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
        syncRange(total);
      } else {
        list.scrollTo({ top, behavior: "smooth" });
      }
      wasOpen = true;
    });

    return () => cancelAnimationFrame(rafId);
  });

  function openRowMenu(
    e: MouseEvent,
    row: QueueRow,
    kind: "queueTrack" | "upNextTrack",
    queueIndex = row.index,
  ) {
    const label = row.title || row.name || row.path;
    openContextMenu(e, {
      kind,
      id: row.path,
      label,
      libraryId: "",
      variant: "translucent",
      queueIndex,
      liked: kind === "queueTrack" && row.active ? liked : undefined,
    });
    if (kind === "queueTrack" && !row.active) {
      const target = contextMenu.target;
      void isLiked(row.path).then((on) => {
        if (contextMenu.open && contextMenu.target === target) {
          contextMenu.target = { ...target!, liked: on };
        }
      });
    }
  }

  function openBlankMenu(e: MouseEvent) {
    if (rows.length === 0 && upNext.length === 0) {
      return;
    }
    openContextMenu(e, {
      kind: "queueEmpty",
      id: "queue",
      label: "Queue",
      libraryId: "",
      variant: "translucent",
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
    class="queue-pane absolute inset-y-0 right-0 z-10 flex flex-col pt-[54px] pb-[72px] pl-3 pr-3"
    class:open
    class:queue-pane-animating={animating}
    class:queue-pane-backdrop={translucentBg}
    class:pointer-events-none={!open}
    aria-label="Queue"
    aria-hidden={!open}
    inert={!open}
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
    <div class="flex shrink-0 items-center gap-1.5 px-2 pb-3">
      <h2 class="font-display text-[17px] font-bold tracking-tight text-fg">
        Queue
      </h2>
      {#if oncreatePlaylist && displayRows.length > 0}
        <button
          type="button"
          class="grid size-7 place-items-center rounded-md text-fg/65 transition-colors hover:bg-fg/10 hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
          aria-label="Create playlist from queue"
          title="Create playlist from queue"
          onclick={() =>
            oncreatePlaylist([...new Set(displayRows.map((r) => r.path).filter((p) => p !== ""))])}
        >
          <ListPlusIcon size={17} weight="bold" aria-hidden="true" />
        </button>
      {/if}
    </div>

    <div class="relative min-h-0 flex-1">
      <div
        id="album-player-queue-list"
        bind:this={listEl}
        class="queue-scroll scroll-none h-full overflow-y-auto overscroll-contain pr-5"
        style={fadeBottom ? listFade : ""}
        onscroll={onListScroll}
      >
        {#if displayRows.length === 0}
          <p class="px-2 pt-2 text-[12px] text-fg/50">Nothing in the queue.</p>
        {:else}
          {#snippet trackContent(row: QueueRow, isActive: boolean)}
            <span class="min-w-0 flex-1">
              <span
                class="block {isActive ? 'text-fg' : 'text-fg/92'}"
                style={isActive && accent ? `color: ${accent}` : undefined}
              >
                {#if isActive}
                  <Marquee
                    text={row.title || row.name}
                    class="font-display text-[13px] font-semibold leading-tight"
                  />
                {:else}
                  <span
                    class="block truncate font-display text-[13px] font-semibold leading-tight"
                    title={row.title || row.name}
                  >
                    {row.title || row.name}
                  </span>
                {/if}
              </span>
              {#if onopenArtist && row.path.startsWith("ytm:") && row.artist}
                <span
                  role="link"
                  tabindex="0"
                  class="mt-0.5 block w-fit max-w-full cursor-pointer truncate text-[11px] leading-tight text-fg/55 transition-colors hover:text-fg hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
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
                <span class="mt-0.5 block truncate text-[11px] leading-tight text-fg/55">
                  {row.artist}
                </span>
              {/if}
            </span>
          {/snippet}

          <div
            bind:this={queueRowsEl}
            role="list"
            class="flex flex-col gap-0.5"
            style="padding-top: {range.topPad}px; padding-bottom: {range.bottomPad}px;"
            onlostpointercapture={onLostPointerCapture}
          >
            {#each visibleRows as row, localIdx (keyList[range.start + localIdx])}
              {@const key = keyList[range.start + localIdx]}
              {@const fullIdx = range.start + localIdx}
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
                  ? 'z-10 bg-fg/[0.16]'
                  : isActive
                    ? 'bg-fg/[0.08]'
                    : 'hover:bg-fg/[0.08]'}"
                style={isDragging
                  ? `transform: translate3d(0, ${dragTranslateY}px, 0) scale(1.01)`
                  : undefined}
                aria-current={isActive ? "true" : undefined}
                onpointerleave={() => {
                  if (suppressHoverPath === row.path) {
                    suppressHoverPath = null;
                  }
                }}
                oncontextmenu={(e) => openRowMenu(e, row, "queueTrack", fullIdx)}
              >
                <button
                  type="button"
                  class="relative shrink-0 touch-none rounded-[6px] transition-transform duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {isDragging
                    ? 'cursor-grabbing'
                    : 'cursor-pointer'} {isPressed ? 'scale-[0.96]' : ''}"
                  aria-label="Click to play or drag cover to reorder {label}, position {fullIdx + 1} of {displayRows.length}. Use ArrowUp and ArrowDown to move."
                  title="Click to play, hold & drag to reorder"
                  onpointerdown={(e) => startDrag(e, key, fullIdx)}
                  onkeydown={(e) => onHandleKey(e, fullIdx)}
                  onclick={(e) => {
                    e.stopPropagation();
                    if (suppressCoverClick) {
                      suppressCoverClick = false;
                      return;
                    }
                    onplay(fullIdx);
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
                  onclick={() => onplay(fullIdx)}
                >
                  {@render trackContent(row, isActive)}
                </button>
              </div>
            {/each}
          </div>

          <section class="mt-4 flex flex-col gap-1.5" aria-label="Up Next">
            <h3 class="px-2 font-display text-[17px] font-bold tracking-tight text-fg">
              Up Next
            </h3>
            <label
              class="flex cursor-pointer items-center justify-between gap-3 rounded-lg px-2 py-1.5 transition-colors hover:bg-fg/[0.06]"
              oncontextmenu={(e) => {
                e.preventDefault();
                e.stopPropagation();
              }}
            >
              <span class="text-[12px] font-medium text-fg/75">Enable auto mix</span>
              <span class="relative inline-flex shrink-0 items-center">
                <input
                  type="checkbox"
                  class="peer h-4 w-7 cursor-pointer appearance-none rounded-full bg-fg/20 transition-colors checked:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                  checked={!autoMixDisabled}
                  onchange={(e) => ontoggleAutoMix(!e.currentTarget.checked)}
                />
                <span
                  class="pointer-events-none absolute left-0.5 size-3 rounded-full bg-fg transition-transform peer-checked:translate-x-3"
                  aria-hidden="true"
                ></span>
              </span>
            </label>
            {#if !autoMixDisabled}
              {#if upNext.length > 0}
                <div class="flex flex-col gap-0.5 pt-0.5">
                  {#each upNext as row (row.index + ":" + row.path)}
                    <button
                      type="button"
                      class="flex h-[52px] w-full shrink-0 cursor-pointer items-center gap-2.5 rounded-lg px-2 text-left transition-colors hover:bg-fg/[0.08] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                      onclick={() => onplayUpNext(row.index)}
                      oncontextmenu={(e) => openRowMenu(e, row, "upNextTrack")}
                    >
                      <span class="relative shrink-0">
                        <Cover id={row.coverId} path={row.path} size={40} radius={6} />
                      </span>
                      {@render trackContent(row, false)}
                    </button>
                  {/each}
                </div>
              {:else if autoMixLoading}
                <p class="px-2 py-1.5 text-[12px] text-fg/50">Loading suggestions...</p>
              {/if}
            {/if}
          </section>
        {/if}
      </div>

      <OverlayScrollbar
        target={listEl}
        controlsId="album-player-queue-list"
        label="Queue scroll"
        contentKey={`${rows.length}:${upNext.length}:${autoMixDisabled}`}
      />
    </div>
  </aside>
{/if}

<style>
  .queue-pane {
    width: var(--queue-pane-w, clamp(256px, 21vw, 310px));
    transform: translate3d(100%, 0, 0);
    transition:
      transform var(--queue-duration, 120ms) var(--queue-exit-ease, cubic-bezier(0.42, 0, 1, 1)),
      background-color 120ms ease-out;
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

  .queue-pane-backdrop {
    background: rgba(0, 0, 0, 0.42);
    backdrop-filter: blur(12px);
    -webkit-backdrop-filter: blur(12px);
    border-left: 1px solid rgba(255, 255, 255, 0.08);
  }

  .queue-pane-animating {
    will-change: transform;
    backface-visibility: hidden;
  }

  .queue-scroll {
    overflow-anchor: none;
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
