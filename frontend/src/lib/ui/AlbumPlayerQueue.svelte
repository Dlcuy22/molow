<script lang="ts">
  import { trackList, TrackSelectionHandle } from "../track-selection";
  import { onDestroy, untrack } from "svelte";
  import ListPlusIcon from "phosphor-svelte/lib/ListPlusIcon";
  import Play from "phosphor-svelte/lib/Play";
  import type { QueueRow } from "../../../bindings/github.com/dlcuy22/molow/backend/models";
  import Cover from "./Cover.svelte";
  import CoverBars from "./CoverBars.svelte";
  import LoadingSpinner from "./LoadingSpinner.svelte";
  import Marquee from "./Marquee.svelte";
  import ScrollBar from "./ScrollBar.svelte";
  import { computeVirtualRange, QUEUE_ROW_STEP, rowScrollTopForCenter, type VirtualRange } from "./album-player-queue";
  import { contextMenu, openContextMenu } from "./context-menu.svelte";
  import { ytmSearchArtUrl } from "../artwork";
  import { ytmVideoId } from "../format";
  import { isLiked } from "../library";
  import { QueueDragController } from "./queue-drag.svelte";
  import { acquireGrabCursor } from "./grab-cursor";
  import { prefersReducedMotion, queueRowKeys, reorderFlip } from "./vertical-reorder";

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
    onpromoteUpNext = (_indices: number[], _to: number) => {},
    onmoveUpNext = (_from: number, _to: number) => {},
    onmoveUpNextGroup = (_indices: number[], _to: number) => {},
    onmove = (_from: number, _to: number) => {},
    onmoveGroup = (_indices: number[], _to: number) => {},
    onremoveGroup = (_indices: number[]) => {},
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
    onpromoteUpNext?: (indices: number[], to: number) => void;
    onmoveUpNext?: (from: number, to: number) => void;
    onmoveUpNextGroup?: (indices: number[], to: number) => void;
    onmove?: (from: number, to: number) => void;
    onmoveGroup?: (indices: number[], to: number) => void;
    onremoveGroup?: (indices: number[]) => void;
    ontoggleAutoMix?: (disabled: boolean) => void;
    onopenArtist?: (path: string, artist: string) => void;
    oncreatePlaylist?: (refs: string[]) => void;
  } = $props();

  const EXIT_FALLBACK_MS = 200;
  const SINGLE_PLAY_OUT_MS = 140;
  const listFade = [
    "-webkit-mask-image: linear-gradient(to bottom, #000 calc(100% - 96px), transparent 100%)",
    "mask-image: linear-gradient(to bottom, #000 calc(100% - 96px), transparent 100%)",
  ].join("; ");

  const selection = new TrackSelectionHandle();
  const upNextSelection = new TrackSelectionHandle();
  let rendered = $state(untrack(() => open));
  let animating = $state(false);
  let paneEl: HTMLElement | undefined = $state();
  let listEl: HTMLDivElement | undefined = $state();
  let queueRowsEl: HTMLDivElement | undefined = $state();
  let upNextSectionEl: HTMLElement | undefined = $state();
  let upNextRowsEl: HTMLDivElement | undefined = $state();
  let lastOpen = untrack(() => open);
  let wasOpen = false;
  let range = $state<VirtualRange>(computeVirtualRange(untrack(() => rows.length), 0, 0));

  function upNextCoverSrc(row: QueueRow): string {
    const vid = ytmVideoId(row.path);
    return vid ? ytmSearchArtUrl(vid, 40) : "";
  }

  let departingUpNextKey = $state<string | null>(null);
  let enteringQueueKey = $state<string | null>(null);
  let pendingEnterQueue: { path: string; baselineLen: number; token: number } | null = null;
  let playAnimToken = 0;
  let singlePlayTimer: ReturnType<typeof setTimeout> | undefined;
  let playCleanupTimer: ReturnType<typeof setTimeout> | undefined;

  const drag: QueueDragController = new QueueDragController({
    initialRows: untrack(() => rows),
    selection,
    getRows: () => rows,
    getRowsContainer: () => queueRowsEl,
    getIndexOffset: () => range.start,
    onBeforeGroupCollapse: (grabbedIdx, slotIdx, collapsedLen) => {
      const delta = grabbedIdx - slotIdx;
      if (listEl && delta > 0) {
        listEl.scrollTop = Math.max(0, listEl.scrollTop - delta * QUEUE_ROW_STEP);
      }
      range = computeVirtualRange(collapsedLen, listEl?.scrollTop ?? 0, listEl?.clientHeight ?? 0);
    },
    onBeforeAdoptExternal: (newLen) => {
      if (range.end < newLen) {
        range = { ...range, end: newLen, bottomPad: 0 };
      }
    },
    shouldCrossBottom: (cardCenterY) => {
      const top = upNextSectionEl?.getBoundingClientRect().top;
      return top !== undefined && cardCenterY >= top + 14;
    },
    onCrossBottom: (transfer) => upNextDrag.adoptExternalDrag(transfer, false),
    onPromoteExternal: (sourceIndices, to) => {
      upNextSelection.clear();
      upNextDrag.confirmExternalRemoval();
      onpromoteUpNext(sourceIndices, to);
    },
    onCancelExternal: (preSourceRows, selectedIndices) => {
      upNextDrag.restoreFromCancelledExternal(preSourceRows, selectedIndices);
    },
    onMove: (from, to) => onmove(from, to),
    onMoveGroup: (indices, to) => onmoveGroup(indices, to),
  });

  const upNextDrag: QueueDragController = new QueueDragController({
    initialRows: untrack(() => upNext),
    selection: upNextSelection,
    getRows: () => upNext,
    getRowsContainer: () => upNextRowsEl,
    allowSingleRow: true,
    shouldCrossTop: (cardCenterY) => {
      const top = upNextSectionEl?.getBoundingClientRect().top;
      return top !== undefined && cardCenterY < top;
    },
    onCrossTop: (transfer) => drag.adoptExternalDrag(transfer, true),
    onMove: (from, to) => onmoveUpNext(from, to),
    onMoveGroup: (indices, to) => onmoveUpNextGroup(indices, to),
  });

  const visibleRows = $derived(drag.displayRows.slice(range.start, range.end));

  $effect(() => {
    drag.syncRows(rows);
  });

  $effect(() => {
    upNextDrag.syncRows(upNext);
  });

  function clearSinglePlayState() {
    clearTimeout(singlePlayTimer);
    clearTimeout(playCleanupTimer);
    singlePlayTimer = undefined;
    playCleanupTimer = undefined;
    departingUpNextKey = null;
    enteringQueueKey = null;
    pendingEnterQueue = null;
  }

  function triggerPlayUpNext(listIdx: number) {
    const row = upNextDrag.displayRows[listIdx];
    const key = upNextDrag.keyList[listIdx];
    if (!row || !key) {
      return;
    }
    if (prefersReducedMotion()) {
      onplayUpNext(row.index);
      return;
    }
    if (departingUpNextKey === key) {
      return;
    }
    clearSinglePlayState();
    const token = ++playAnimToken;
    const targetBackendIndex = row.index;
    const targetPath = row.path;
    const baselineLen = drag.displayRows.length;
    departingUpNextKey = key;
    pendingEnterQueue = { path: targetPath, baselineLen, token };

    singlePlayTimer = setTimeout(() => {
      singlePlayTimer = undefined;
      if (token !== playAnimToken) {
        return;
      }
      onplayUpNext(targetBackendIndex);
      playCleanupTimer = setTimeout(() => {
        if (token === playAnimToken) {
          departingUpNextKey = null;
          pendingEnterQueue = null;
          enteringQueueKey = null;
        }
      }, 800);
    }, SINGLE_PLAY_OUT_MS);
  }

  $effect(() => {
    const keys = upNextDrag.keyList;
    if (departingUpNextKey && !keys.includes(departingUpNextKey)) {
      departingUpNextKey = null;
    }
  });

  $effect(() => {
    const currentRows = drag.displayRows;
    const pending = pendingEnterQueue;
    if (!pending) {
      return;
    }
    const lastIdx = currentRows.length - 1;
    if (
      lastIdx >= 0 &&
      currentRows.length > pending.baselineLen &&
      currentRows[lastIdx]?.path === pending.path
    ) {
      enteringQueueKey = queueRowKeys(currentRows)[lastIdx] ?? null;
      pendingEnterQueue = null;
    }
  });

  $effect(() => {
    if (drag.dragging || upNextDrag.dragging) {
      return acquireGrabCursor();
    }
  });

  onDestroy(() => {
    clearSinglePlayState();
    drag.cleanup();
    upNextDrag.cleanup();
  });

  function rowFlip(node: Element, animation: { from: DOMRect; to: DOMRect }) {
    return reorderFlip(node, animation, drag.dragging || drag.merging, drag.merging ? 160 : 250);
  }

  function upNextFlip(node: Element, animation: { from: DOMRect; to: DOMRect }) {
    return reorderFlip(
      node,
      animation,
      upNextDrag.dragging || upNextDrag.merging,
      upNextDrag.merging ? 160 : 250,
    );
  }

  function syncRange(total: number) {
    // A pending press freezes the virtual window too, so a snapshot landing
    // between press and drag-start cannot re-window rows under the pointer.
    if (drag.isGestureActive) {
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
    const total = drag.displayRows.length;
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
    } else {
      selection.clear();
      upNextSelection.clear();
      clearSinglePlayState();
      if (rendered) {
        if (
          reduced ||
          (paneEl && typeof getComputedStyle === "function" && getComputedStyle(paneEl).transitionDuration === "0s")
        ) {
          finishExit();
        } else {
          timer = setTimeout(finishExit, EXIT_FALLBACK_MS);
        }
      }
    }

    return () => {
      if (timer !== undefined) clearTimeout(timer);
    };
  });

  $effect(() => {
    const total = rows.length;
    if (!open || !rendered || drag.activeIndex < 0) {
      if (!open) {
        wasOpen = false;
      }
      return;
    }
    if (untrack(() => contextMenu.open || drag.draggingKey !== null)) {
      return;
    }
    const list = listEl;
    const idx = drag.activeIndex;
    if (!list) {
      return;
    }
    const rafId = requestAnimationFrame(() => {
      if (!list.isConnected || contextMenu.open || drag.draggingKey !== null) {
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
  onpointermove={(e) => {
    drag.onPointerMove(e);
    upNextDrag.onPointerMove(e);
  }}
  onpointerup={() => {
    drag.stopDrag(true);
    upNextDrag.stopDrag(true);
  }}
  onpointercancel={() => {
    drag.stopDrag(false);
    upNextDrag.stopDrag(false);
  }}
  onblur={() => {
    drag.stopDrag(false);
    upNextDrag.stopDrag(false);
  }}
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
      {#if oncreatePlaylist && drag.displayRows.length > 0}
        <button
          type="button"
          class="grid size-7 place-items-center rounded-md text-fg/65 transition-colors hover:bg-fg/10 hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
          aria-label="Create playlist from queue"
          title="Create playlist from queue"
          onclick={() =>
            oncreatePlaylist([...new Set(drag.displayRows.map((r) => r.path).filter((p) => p !== ""))])}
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
        onscroll={() => {
          drag.onListScroll();
          upNextDrag.onListScroll();
        }}
      >
        {#if drag.displayRows.length === 0}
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
                <span class="mt-0.5 block truncate text-[11px] leading-tight text-fg/55">
                  {row.artist}
                </span>
              {/if}
            </span>
          {/snippet}

          {#if drag.displayRows.length > 0}
            <div
              bind:this={queueRowsEl}
              use:trackList={{
                scope: "queue",
                rows: drag.displayRows,
                play: onplay,
                removeFromQueue: onremoveGroup,
                shiftDrag: true,
                shouldIgnoreClick: drag.shouldIgnoreClick,
                menuVariant: "translucent",
                handle: selection,
                scroller: listEl,
              }}
              role="list"
              class="relative flex flex-col gap-0.5 select-none {drag.dragging ? 'z-20' : ''}"
              style="padding-top: {range.topPad}px; padding-bottom: {range.bottomPad}px;"
              onlostpointercapture={() => drag.onLostPointerCapture()}
            >
              {#each visibleRows as row, localIdx (drag.keyList[range.start + localIdx])}
                {@const key = drag.keyList[range.start + localIdx]}
                {@const fullIdx = range.start + localIdx}
                {@const isDragging = drag.draggingKey === key}
                {@const isPressed = drag.pressedKey === key}
                {@const isActive = row.active}
                {@const label = row.title || row.name}
                <div
                  animate:rowFlip
                  role="listitem"
                  data-drag-key={key}
                  data-dragging={isDragging ? "true" : undefined}
                  data-merging-target={drag.mergingKey === key ? "true" : undefined}
                  data-enter-anim={enteringQueueKey === key ? "true" : undefined}
                  class="queue-row group/row relative flex h-[52px] w-full shrink-0 touch-none items-center gap-2.5 rounded-lg px-2 {isDragging
                    ? 'z-10 cursor-grabbing bg-fg/[0.16]' + (drag.activeGroupCount > 1 ? ' ring-1 ring-fg/15' : '')
                    : isActive
                      ? 'bg-fg/[0.08]'
                      : 'hover:bg-fg/[0.08]'} {enteringQueueKey === key ? 'queue-row-enter' : ''}"
                  style={isDragging
                    ? `transform: translate3d(0, ${drag.dragTranslateY}px, 0) scale(1.01)`
                    : undefined}
                  aria-current={isActive ? "true" : undefined}
                  onanimationend={(e) => {
                    if (
                      e.target === e.currentTarget &&
                      e.animationName === "queue-pop-in" &&
                      enteringQueueKey === key
                    ) {
                      enteringQueueKey = null;
                    }
                  }}
                  onpointerleave={() => {
                    if (drag.suppressHoverPath === row.path) {
                      drag.suppressHoverPath = null;
                    }
                  }}
                  onpointerdown={(e) => drag.startDrag(e, key, fullIdx)}
                  oncontextmenu={(e) => openRowMenu(e, row, "queueTrack", fullIdx)}
                  data-track-index={fullIdx}
                >
                  <button
                    type="button"
                    data-pick
                    data-play
                    class="relative shrink-0 touch-none rounded-[6px] transition-transform duration-120 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {isDragging
                      ? 'cursor-grabbing'
                      : 'cursor-pointer'} {isPressed ? 'scale-[0.96]' : ''}"
                    aria-label="Click to play or drag to reorder {label}, position {fullIdx + 1} of {drag.displayRows.length}."
                    title="Click to play, hold & drag to reorder"
                  >
                    <Cover id={row.coverId} path={row.path} size={40} radius={6} />
                    {#if isActive && showCoverBars}
                      <span
                        class="pointer-events-none absolute inset-0 grid place-items-center rounded-[6px] text-fg"
                        aria-hidden="true"
                      >
                        {#if playing}
                          <CoverBars {playing} useSpectrum={useSpectrumBars} />
                        {/if}
                      </span>
                    {:else if !isActive && !drag.dragging && drag.suppressHoverPath !== row.path}
                      <span
                        class="pointer-events-none absolute inset-0 grid place-items-center rounded-[6px] bg-black/45 opacity-0 transition-opacity duration-120 group-hover/row:opacity-100"
                        aria-hidden="true"
                      >
                        <Play size="14" weight="fill" class="text-fg" />
                      </span>
                    {/if}
                  </button>

                  <button
                    type="button"
                    class="min-w-0 flex-1 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {isDragging
                      ? 'cursor-grabbing'
                      : 'cursor-pointer'}"
                    data-pick
                    data-play
                  >
                    {@render trackContent(row, isActive)}
                  </button>
                  {#if isDragging && drag.activeGroupCount > 1}
                    <span
                      class="shrink-0 rounded-full bg-fg/14 px-2 py-0.5 text-[11px] font-semibold tabular-nums text-fg/90"
                    >
                      {drag.activeGroupCount} tracks
                    </span>
                  {/if}
                </div>
              {/each}
            </div>
          {/if}

          <section
            bind:this={upNextSectionEl}
            class="mt-4 flex flex-col gap-1.5"
            aria-label="Up Next"
          >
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
              {#if upNextDrag.displayRows.length > 0 || upNextDrag.isGestureActive}
                <div
                  bind:this={upNextRowsEl}
                  role="list"
                  class="relative flex flex-col gap-0.5 pt-0.5 select-none {upNextDrag.dragging ? 'z-20' : ''}"
                  onlostpointercapture={() => upNextDrag.onLostPointerCapture()}
                  use:trackList={{
                    scope: "upNext",
                    rows: upNextDrag.displayRows,
                    play: (i) => triggerPlayUpNext(i),
                    shiftDrag: true,
                    shouldIgnoreClick: upNextDrag.shouldIgnoreClick,
                    menuVariant: "translucent",
                    handle: upNextSelection,
                    scroller: listEl,
                  }}
                >
                  {#each upNextDrag.displayRows as row, i (upNextDrag.keyList[i])}
                    {@const key = upNextDrag.keyList[i]}
                    {@const isDragging = upNextDrag.draggingKey === key}
                    {@const isPressed = upNextDrag.pressedKey === key}
                    {@const isDeparting = departingUpNextKey === key}
                    {@const label = row.title || row.name}
                    <div
                      animate:upNextFlip
                      role="listitem"
                      data-drag-key={key}
                      data-dragging={isDragging ? "true" : undefined}
                      data-merging-target={upNextDrag.mergingKey === key ? "true" : undefined}
                      data-departing={isDeparting ? "true" : undefined}
                      data-track-index={i}
                      class="queue-row group/row relative flex h-[52px] w-full shrink-0 touch-none items-center gap-2.5 rounded-lg px-2 {isDragging
                        ? 'z-10 cursor-grabbing bg-fg/[0.16]' + (upNextDrag.activeGroupCount > 1 ? ' ring-1 ring-fg/15' : '')
                        : 'hover:bg-fg/[0.08]'} {isDeparting
                        ? 'upnext-row-depart pointer-events-none'
                        : ''}"
                      style={isDragging
                        ? `transform: translate3d(0, ${upNextDrag.dragTranslateY}px, 0) scale(1.01)`
                        : undefined}
                      onpointerleave={() => {
                        if (upNextDrag.suppressHoverPath === row.path) {
                          upNextDrag.suppressHoverPath = null;
                        }
                      }}
                      onpointerdown={(e) => upNextDrag.startDrag(e, key, i)}
                      oncontextmenu={(e) => openRowMenu(e, row, "upNextTrack", row.index)}
                    >
                      <button
                        type="button"
                        data-pick
                        data-play
                        class="relative shrink-0 touch-none rounded-[6px] transition-transform duration-120 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {isDragging
                          ? 'cursor-grabbing'
                          : 'cursor-pointer'} {isPressed ? 'scale-[0.96]' : ''}"
                        aria-label="Click to play or drag to reorder {label}, position {i + 1} of {upNextDrag.displayRows.length}."
                        title="Click to play, hold & drag to reorder or move into queue"
                      >
                        <Cover id={row.coverId} path={row.path} src={upNextCoverSrc(row)} size={40} radius={6} />
                        {#if !upNextDrag.dragging && upNextDrag.suppressHoverPath !== row.path}
                          <span
                            class="pointer-events-none absolute inset-0 grid place-items-center rounded-[6px] bg-black/45 opacity-0 transition-opacity duration-120 group-hover/row:opacity-100"
                            aria-hidden="true"
                          >
                            <Play size="14" weight="fill" class="text-fg" />
                          </span>
                        {/if}
                      </button>

                      <button
                        type="button"
                        class="min-w-0 flex-1 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {isDragging
                          ? 'cursor-grabbing'
                          : 'cursor-pointer'}"
                        data-pick
                        data-play
                      >
                        {@render trackContent(row, false)}
                      </button>
                      {#if isDragging && upNextDrag.activeGroupCount > 1}
                        <span
                          class="shrink-0 rounded-full bg-fg/14 px-2 py-0.5 text-[11px] font-semibold tabular-nums text-fg/90"
                        >
                          {upNextDrag.activeGroupCount} tracks
                        </span>
                      {/if}
                    </div>
                  {/each}
                </div>
              {:else if autoMixLoading}
                <div
                  class="flex items-center justify-center px-2 py-2.5 text-fg/70"
                  role="status"
                  aria-live="polite"
                >
                  <LoadingSpinner inline size={16} label={"Loading suggestions ../\\.."} />
                </div>
              {/if}
            {/if}
          </section>
        {/if}
      </div>

      <ScrollBar
        target={listEl}
        controlsId="album-player-queue-list"
        label="Queue scroll"
        contentKey={`${drag.displayRows.length}:${upNextDrag.displayRows.length}:${autoMixDisabled}`}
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

  .upnext-row-depart {
    transform-origin: center;
    animation: upnext-pop-out 140ms cubic-bezier(0.22, 1, 0.36, 1) forwards;
  }

  .queue-row-enter {
    transform-origin: center;
    animation: queue-pop-in 140ms cubic-bezier(0.22, 1, 0.36, 1) both;
  }

  @keyframes upnext-pop-out {
    from {
      transform: scale(1);
      opacity: 1;
    }
    to {
      transform: scale(0.84);
      opacity: 0;
    }
  }

  @keyframes queue-pop-in {
    from {
      transform: scale(0.84);
      opacity: 0;
    }
    to {
      transform: scale(1);
      opacity: 1;
    }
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
    .upnext-row-depart,
    .queue-row-enter {
      animation: none;
    }
  }
</style>
