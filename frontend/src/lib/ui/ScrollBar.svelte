<script lang="ts">
  import {
    computeScrollbarMetrics,
    scrollTopFromDrag,
    scrollTopFromTrackClick,
    wheelDeltaPixels,
    type ScrollbarMetrics,
  } from "./scrollbar";

  let {
    target = undefined,
    controlsId,
    label = "Scroll",
    contentKey,
  }: {
    target?: HTMLElement | undefined;
    controlsId?: string;
    label?: string;
    contentKey?: unknown;
  } = $props();

  const stableContentKey = $derived(contentKey);

  let containerHovered = $state(false);
  let railHovered = $state(false);
  let dragging = $state(false);
  let focused = $state(false);
  let linger = $state(false);
  const expanded = $derived(railHovered || dragging || focused);
  let idleHidden = $state(false);
  const visible = $derived(dragging || focused || (!idleHidden && (containerHovered || expanded || linger)));
  let leaveTimer: ReturnType<typeof setTimeout> | undefined;
  let idleTimer: ReturnType<typeof setTimeout> | undefined;

  function clearLinger() {
    if (leaveTimer) {
      clearTimeout(leaveTimer);
      leaveTimer = undefined;
    }
    linger = false;
  }

  function startLinger() {
    if (leaveTimer) {
      clearTimeout(leaveTimer);
    }
    linger = true;
    leaveTimer = setTimeout(() => {
      linger = false;
      leaveTimer = undefined;
    }, 2000);
  }

  function stopIdleTimer() {
    if (idleTimer) {
      clearTimeout(idleTimer);
      idleTimer = undefined;
    }
  }

  function noteActivity() {
    idleHidden = false;
    stopIdleTimer();
    idleTimer = setTimeout(() => {
      idleTimer = undefined;
      idleHidden = true;
    }, 4000);
  }

  function onContainerEnter() {
    containerHovered = true;
    clearLinger();
    noteActivity();
  }

  function onContainerLeave() {
    containerHovered = false;
    stopIdleTimer();
    idleHidden = false;
    if (!railHovered && !dragging) {
      startLinger();
    }
  }

  function onRailEnter() {
    railHovered = true;
    clearLinger();
    noteActivity();
  }

  function onRailLeave() {
    railHovered = false;
    if (!containerHovered && !dragging) {
      stopIdleTimer();
      idleHidden = false;
      startLinger();
    }
  }

  let railEl: HTMLDivElement | undefined = $state();
  let trackEl: HTMLDivElement | undefined = $state();
  let thumbEl: HTMLDivElement | undefined = $state();
  let metrics = $state<ScrollbarMetrics>({
    scrollable: false,
    thumbHeight: 0,
    thumbOffset: 0,
    maxScroll: 0,
    maxThumbOffset: 0,
    scrollPercent: 0,
  });

  let dragStartY = 0;
  let dragStartScrollTop = 0;

  $effect(() => {
    const el = target;
    const track = trackEl;
    void stableContentKey;

    if (!el) {
      metrics = computeScrollbarMetrics(0, 0, 0, 0);
      return;
    }

    let rafId: number | undefined;
    const sync = () => {
      const trackHeight = track ? track.clientHeight : Math.max(0, el.clientHeight - 8);
      metrics = computeScrollbarMetrics(el.scrollTop, el.clientHeight, el.scrollHeight, trackHeight);
    };

    const scheduleSync = () => {
      noteActivity();
      if (rafId !== undefined) return;
      rafId = requestAnimationFrame(() => {
        rafId = undefined;
        sync();
      });
    };

    sync();
    el.addEventListener("scroll", scheduleSync, { passive: true });
    el.addEventListener("pointerenter", onContainerEnter);
    el.addEventListener("pointerleave", onContainerLeave);
    el.addEventListener("pointermove", noteActivity, { passive: true });

    let ro: ResizeObserver | undefined;
    if (typeof ResizeObserver !== "undefined") {
      ro = new ResizeObserver(sync);
      ro.observe(el);
      if (el.firstElementChild) {
        ro.observe(el.firstElementChild);
      }
    }

    return () => {
      el.removeEventListener("scroll", scheduleSync);
      el.removeEventListener("pointerenter", onContainerEnter);
      el.removeEventListener("pointerleave", onContainerLeave);
      el.removeEventListener("pointermove", noteActivity);
      stopIdleTimer();
      idleHidden = false;
      if (leaveTimer) {
        clearTimeout(leaveTimer);
        leaveTimer = undefined;
      }
      linger = false;
      ro?.disconnect();
      if (rafId !== undefined) cancelAnimationFrame(rafId);
    };
  });

  function beginDrag(e: PointerEvent, startScrollTop: number) {
    dragging = true;
    dragStartY = e.clientY;
    dragStartScrollTop = startScrollTop;
    railEl?.setPointerCapture?.(e.pointerId);
  }

  function onRailPointerDown(e: PointerEvent) {
    if (e.button !== 0 || !target || !trackEl) return;
    e.preventDefault();
    if (thumbEl && (e.target === thumbEl || thumbEl.contains(e.target as Node))) {
      beginDrag(e, target.scrollTop);
      return;
    }
    const trackRect = trackEl.getBoundingClientRect();
    const nextTop = scrollTopFromTrackClick(
      e.clientY - trackRect.top,
      metrics.thumbHeight,
      trackRect.height,
      metrics.maxScroll,
    );
    target.scrollTop = nextTop;
    beginDrag(e, nextTop);
  }

  function onRailPointerMove(e: PointerEvent) {
    noteActivity();
    if (!dragging || !target) return;
    target.scrollTop = scrollTopFromDrag(
      dragStartScrollTop,
      e.clientY - dragStartY,
      metrics.maxScroll,
      metrics.maxThumbOffset,
    );
  }

  function endDrag() {
    dragging = false;
    if (containerHovered || railHovered) {
      noteActivity();
    } else {
      startLinger();
    }
  }

  function onRailWheel(e: WheelEvent) {
    if (!target) return;
    e.preventDefault();
    target.scrollTop += wheelDeltaPixels(e.deltaY, e.deltaMode, target.clientHeight);
  }

  function onRailKeyDown(e: KeyboardEvent) {
    if (!target) return;
    const step = 48;
    const page = Math.max(step, target.clientHeight * 0.85);
    switch (e.key) {
      case "ArrowUp":
        e.preventDefault();
        target.scrollTop = Math.max(0, target.scrollTop - step);
        break;
      case "ArrowDown":
        e.preventDefault();
        target.scrollTop = Math.min(metrics.maxScroll, target.scrollTop + step);
        break;
      case "PageUp":
        e.preventDefault();
        target.scrollTop = Math.max(0, target.scrollTop - page);
        break;
      case "PageDown":
        e.preventDefault();
        target.scrollTop = Math.min(metrics.maxScroll, target.scrollTop + page);
        break;
      case "Home":
        e.preventDefault();
        target.scrollTop = 0;
        break;
      case "End":
        e.preventDefault();
        target.scrollTop = metrics.maxScroll;
        break;
    }
  }
</script>

{#if metrics.scrollable}
  <div
    bind:this={railEl}
    role="scrollbar"
    tabindex={visible ? 0 : -1}
    aria-orientation="vertical"
    aria-label={label}
    aria-controls={controlsId}
    aria-valuemin={0}
    aria-valuemax={100}
    aria-valuenow={metrics.scrollPercent}
    data-scrollbar="custom"
    data-expanded={expanded ? "true" : "false"}
    class="scrollbar absolute inset-y-0 right-0 z-10 flex w-[18px] cursor-pointer justify-center py-1 select-none touch-none focus-visible:outline-none"
    class:opacity-0={!visible}
    class:pointer-events-none={!visible}
    onpointerenter={onRailEnter}
    onpointerleave={onRailLeave}
    onpointerdown={onRailPointerDown}
    onpointermove={onRailPointerMove}
    onpointerup={endDrag}
    onpointercancel={endDrag}
    onlostpointercapture={endDrag}
    onwheel={onRailWheel}
    onfocus={() =>
      (focused =
        typeof document !== "undefined" && document.documentElement.hasAttribute("data-tab-focus"))}
    onblur={() => (focused = false)}
    onkeydown={onRailKeyDown}
  >
    <div
      bind:this={trackEl}
      class="scrollbar-track relative h-full rounded-full"
      class:expanded
    >
      <div
        bind:this={thumbEl}
        class="scrollbar-thumb absolute inset-x-0 top-0 rounded-full"
        class:expanded
        style="height: {metrics.thumbHeight}px; transform: translate3d(0, {metrics.thumbOffset}px, 0);"
      ></div>
    </div>
  </div>
{/if}

<style>
  .scrollbar {
    transition: opacity 200ms ease;
  }

  .scrollbar-track {
    width: 2px;
    background-color: color-mix(in srgb, var(--color-fg) 14%, transparent);
    transition:
      width 180ms cubic-bezier(0.2, 0.9, 0.2, 1),
      background-color 180ms ease;
  }

  .scrollbar-track.expanded {
    width: 10px;
    background-color: color-mix(in srgb, var(--color-fg) 18%, transparent);
  }

  :global(html[data-tab-focus]) .scrollbar:focus-visible .scrollbar-track {
    box-shadow: 0 0 0 2px var(--color-focus);
  }

  .scrollbar-thumb {
    background-color: color-mix(in srgb, var(--color-fg) 38%, transparent);
    transition: background-color 180ms ease;
    will-change: transform;
  }

  .scrollbar-thumb.expanded {
    background-color: color-mix(in srgb, var(--color-fg) 95%, transparent);
  }

  @media (prefers-reduced-motion: reduce) {
    .scrollbar,
    .scrollbar-track,
    .scrollbar-thumb {
      transition: none;
    }
  }
</style>
