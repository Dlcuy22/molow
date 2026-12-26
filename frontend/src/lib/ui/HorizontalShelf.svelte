<script lang="ts">
  import { untrack } from "svelte";
  import type { Snippet } from "svelte";
  import CaretLeft from "phosphor-svelte/lib/CaretLeft";
  import CaretRight from "phosphor-svelte/lib/CaretRight";
  import { acquireGrabCursor } from "./grab-cursor";

  let {
    title = "",
    titleSnippet,
    headerAction,
    leading,
    rows = 1,
    exactRows = false,
    squareTiles = false,
    hideHeader = false,
    oncontrols,
    onviewportwidth,
    children,
  }: {
    title?: string;
    titleSnippet?: Snippet;
    headerAction?: Snippet;
    leading?: Snippet;
    rows?: number;
    exactRows?: boolean;
    squareTiles?: boolean;
    hideHeader?: boolean;
    oncontrols?: (controls: { prev: () => void; next: () => void; canPrev: boolean; canNext: boolean }) => void;
    onviewportwidth?: (width: number) => void;
    children: Snippet;
  } = $props();

  let scroller = $state<HTMLDivElement | null>(null);
  let contentEl = $state<HTMLDivElement | null>(null);
  let canPrev = $state(false);
  let canNext = $state(false);
  let isDragging = $state(false);

  const canScroll = $derived(canPrev || canNext);

  // Only while dragging; via class so inline body.style.cursor is never captured.
  $effect(() => {
    if (isDragging) {
      return acquireGrabCursor();
    }
  });
  const DRAG_THRESHOLD = 5;
  const DRAG_LERP_RATE = 24;
  const COAST_DAMPING = 3.6;
  const SAMPLE_WINDOW_MS = 100;
  const MAX_COAST_SPEED = 3200;
  const MAX_OVERSCROLL = 56;
  const OVERSCROLL_RESISTANCE = 140;
  const SPRING_STIFFNESS = 260;
  const SPRING_DAMPING = 24;

  let dragStartX = 0;
  let dragStartScrollLeft = 0;
  let didDrag = false;
  let suppressClick = false;
  let targetScrollLeft = 0;
  let currentScrollLeft = 0;
  let coastVx = 0;
  let wheelGliding = false;
  let samples: Array<{ x: number; t: number }> = [];
  let glideRaf = 0;
  let lastFrameTime = 0;
  let targetOverscroll = 0;
  let overscrollX = 0;
  let subPixelX = 0;
  let overscrollVx = 0;
  let lastTransform = "";
  let cachedViewportWidth = 0;
  let cachedMaxScroll = 0;
  let reducedMotion = false;

  function measureBounds() {
    if (!scroller) {
      cachedViewportWidth = 0;
      cachedMaxScroll = 0;
      return;
    }
    cachedViewportWidth = scroller.clientWidth;
    // offsetWidth is the layout width: the transform on the content
    // (overscroll/sub-pixel compensation) must not move this bound.
    const width = contentEl ? contentEl.offsetWidth : scroller.scrollWidth;
    cachedMaxScroll = Math.max(0, width - cachedViewportWidth);
  }

  function maxScrollLeft(): number {
    return cachedMaxScroll;
  }

  function clampScroll(value: number): number {
    return Math.min(cachedMaxScroll, Math.max(0, value));
  }

  function rubberBand(over: number): number {
    if (over === 0) {
      return 0;
    }
    const sign = over < 0 ? -1 : 1;
    const abs = Math.abs(over);
    // Negative scroll-over (past start) shifts content right (+X); positive shifts left (-X).
    return -sign * ((MAX_OVERSCROLL * abs) / (abs + OVERSCROLL_RESISTANCE));
  }

  function applyContentTransform(clear = false) {
    if (!contentEl) {
      return;
    }
    const total = overscrollX + subPixelX;
    const next = clear && total === 0 ? "" : `translate3d(${total.toFixed(3)}px, 0, 0)`;
    if (next !== lastTransform) {
      contentEl.style.transform = next;
      lastTransform = next;
    }
  }

  function stopGlide() {
    if (glideRaf !== 0) {
      cancelAnimationFrame(glideRaf);
      glideRaf = 0;
    }
    lastFrameTime = 0;
    coastVx = 0;
    wheelGliding = false;
    targetOverscroll = 0;
    overscrollX = 0;
    subPixelX = 0;
    overscrollVx = 0;
    applyContentTransform(true);
  }

  function applyScrollPosition() {
    if (!scroller) {
      return;
    }
    scroller.scrollLeft = currentScrollLeft;
    // Compensate for integer scrollLeft quantization so slow motion stays sub-pixel smooth on the GPU.
    subPixelX = scroller.scrollLeft - currentScrollLeft;
  }

  function startGlide() {
    if (glideRaf !== 0 || !scroller) {
      return;
    }
    lastFrameTime = 0;

    const step = (now: number) => {
      if (!scroller) {
        glideRaf = 0;
        return;
      }
      const dt =
        lastFrameTime === 0
          ? 1 / 60
          : Math.min(0.05, Math.max(0.001, (now - lastFrameTime) / 1000));
      lastFrameTime = now;

      if (isDragging) {
        const alpha = 1 - Math.exp(-DRAG_LERP_RATE * dt);
        currentScrollLeft += (targetScrollLeft - currentScrollLeft) * alpha;
        applyScrollPosition();
        overscrollX += (targetOverscroll - overscrollX) * alpha;
        overscrollVx = 0;
      } else if (wheelGliding) {
        const alpha = 1 - Math.exp(-DRAG_LERP_RATE * dt);
        currentScrollLeft += (targetScrollLeft - currentScrollLeft) * alpha;
        if (Math.abs(targetScrollLeft - currentScrollLeft) < 0.05) {
          currentScrollLeft = targetScrollLeft;
          wheelGliding = false;
        }
        applyScrollPosition();
      } else {
        if (Math.abs(coastVx) >= 2) {
          const decay = Math.exp(-COAST_DAMPING * dt);
          // Integrate velocity over dt using average decay factor for frame-rate independence.
          const avgScale = (1 - decay) / (COAST_DAMPING * dt);
          const next = currentScrollLeft + coastVx * dt * avgScale;
          coastVx *= decay;

          const max = maxScrollLeft();
          if (next <= 0) {
            currentScrollLeft = 0;
            if (coastVx < -40) {
              overscrollVx = Math.min(650, -coastVx * 0.45);
            }
            coastVx = 0;
          } else if (next >= max) {
            currentScrollLeft = max;
            if (coastVx > 40) {
              overscrollVx = Math.max(-650, -coastVx * 0.45);
            }
            coastVx = 0;
          } else {
            currentScrollLeft = next;
          }
          applyScrollPosition();
        } else {
          coastVx = 0;
        }

        const force = -SPRING_STIFFNESS * overscrollX - SPRING_DAMPING * overscrollVx;
        overscrollVx += force * dt;
        overscrollX += overscrollVx * dt;
        if (Math.abs(overscrollX) < 0.2 && Math.abs(overscrollVx) < 1) {
          overscrollX = 0;
          overscrollVx = 0;
        }
      }

      const scrollSettled = coastVx === 0 && !wheelGliding;
      const springSettled = overscrollX === 0 && overscrollVx === 0;
      if (!isDragging && scrollSettled && springSettled) {
        applyContentTransform(true);
        glideRaf = 0;
        return;
      }

      applyContentTransform(false);
      glideRaf = requestAnimationFrame(step);
    };

    glideRaf = requestAnimationFrame(step);
  }

  let lastViewportWidth = -1;
  let lastObservedScroller: HTMLDivElement | null = null;
  let lastControlsPrev: boolean | null = null;
  let lastControlsNext: boolean | null = null;

  function gridRowsClass(rowCount: number, keepExact: boolean): string {
    if (rowCount >= 6) {
      return keepExact
        ? "grid-rows-[repeat(6,auto)]"
        : "grid-rows-[repeat(6,auto)] @max-[900px]:grid-rows-[repeat(3,auto)]";
    }
    if (rowCount === 5) {
      return keepExact
        ? "grid-rows-[repeat(5,auto)]"
        : "grid-rows-[repeat(5,auto)] @max-[900px]:grid-rows-[repeat(3,auto)]";
    }
    if (rowCount === 4) {
      return keepExact
        ? "grid-rows-[repeat(4,auto)]"
        : "grid-rows-[repeat(4,auto)] @max-[900px]:grid-rows-[repeat(2,auto)]";
    }
    if (rowCount === 3) {
      return "grid-rows-[repeat(3,auto)]";
    }
    return "grid-rows-[repeat(2,auto)]";
  }

  function syncBounds() {
    if (!scroller) {
      canPrev = false;
      canNext = false;
      lastControlsPrev = null;
      lastControlsNext = null;

      return;
    }
    const vw = cachedViewportWidth || scroller.clientWidth;
    if (vw !== lastViewportWidth) {
      lastViewportWidth = vw;
      onviewportwidth?.(vw);
    }
    const nextPrev = scroller.scrollLeft > 2;
    const nextNext = cachedMaxScroll - scroller.scrollLeft > 2;
    canPrev = nextPrev;
    canNext = nextNext;
    if (nextPrev !== lastControlsPrev || nextNext !== lastControlsNext) {
      lastControlsPrev = nextPrev;
      lastControlsNext = nextNext;
      oncontrols?.({
        prev: () => scrollByPage(-1),
        next: () => scrollByPage(1),
        canPrev: nextPrev,
        canNext: nextNext,
      });
    }
  }

  // Notched wheels jump natively; glide toward an accumulated target like the drag path does. Trackpad pixel deltas keep the native direct path.
  function handleWheel(e: WheelEvent) {
    if (!scroller || e.deltaMode === 0 || reducedMotion) return;
    const delta = e.deltaX !== 0 ? e.deltaX : e.shiftKey ? e.deltaY : 0;
    if (delta === 0) return;
    e.preventDefault();
    if (glideRaf === 0) {
      measureBounds();
      currentScrollLeft = scroller.scrollLeft;
      targetScrollLeft = currentScrollLeft;
    }
    const unit = e.deltaMode === 1 ? 48 : cachedViewportWidth || scroller.clientWidth;
    targetScrollLeft = clampScroll(targetScrollLeft + delta * unit);
    wheelGliding = true;
    startGlide();
  }

  $effect(() => {
    const el = scroller;
    const content = contentEl;
    if (!el) {
      return;
    }
    if (el !== lastObservedScroller) {
      lastObservedScroller = el;
      lastViewportWidth = -1;
      lastControlsPrev = null;
      lastControlsNext = null;
      lastTransform = "";
    }
    let mql: MediaQueryList | null = null;
    const onMotionChange = (e: MediaQueryListEvent) => {
      reducedMotion = e.matches;
    };
    if (typeof window !== "undefined" && typeof window.matchMedia === "function") {
      mql = window.matchMedia("(prefers-reduced-motion: reduce)");
      reducedMotion = mql.matches;
      mql.addEventListener?.("change", onMotionChange);
    }
    untrack(() => {
      measureBounds();
      syncBounds();
    });
    el.addEventListener("wheel", handleWheel, { passive: false });
    if (typeof ResizeObserver === "undefined") {
      return () => {
        el.removeEventListener("wheel", handleWheel);
        mql?.removeEventListener?.("change", onMotionChange);
        stopGlide();
      };
    }
    const observer = new ResizeObserver(() => {
      measureBounds();
      syncBounds();
    });
    observer.observe(el);
    if (content) {
      observer.observe(content);
    }

    return () => {
      el.removeEventListener("wheel", handleWheel);
      mql?.removeEventListener?.("change", onMotionChange);
      observer.disconnect();
      stopGlide();
    };
  });

  function scrollByPage(direction: -1 | 1) {
    if (!scroller) {
      return;
    }
    stopGlide();
    const vw = cachedViewportWidth || scroller.clientWidth;
    const step = Math.max(240, Math.round(vw * 0.75));
    scroller.scrollBy({ left: direction * step, behavior: "smooth" });
  }

  function handlePointerDown(e: PointerEvent) {
    if (e.button !== 0 || e.pointerType === "touch" || !scroller) {
      return;
    }
    measureBounds();
    if (maxScrollLeft() <= 0) {
      return;
    }

    stopGlide();
    dragStartX = e.clientX;
    dragStartScrollLeft = scroller.scrollLeft;
    currentScrollLeft = scroller.scrollLeft;
    targetScrollLeft = scroller.scrollLeft;
    samples = [{ x: e.clientX, t: performance.now() }];
    didDrag = false;

    const onMove = (moveEvent: PointerEvent) => {
      if (!scroller) {
        return;
      }
      const now = performance.now();
      samples.push({ x: moveEvent.clientX, t: now });
      const cutoff = now - SAMPLE_WINDOW_MS;
      while (samples.length > 2 && samples[0].t < cutoff) {
        samples.shift();
      }

      const dx = moveEvent.clientX - dragStartX;
      if (!didDrag && Math.abs(dx) > DRAG_THRESHOLD) {
        didDrag = true;
        isDragging = true;
      }
      if (didDrag) {
        const rawTarget = dragStartScrollLeft - dx;
        const max = maxScrollLeft();
        targetScrollLeft = clampScroll(rawTarget);
        const over = rawTarget < 0 ? rawTarget : rawTarget > max ? rawTarget - max : 0;
        targetOverscroll = reducedMotion ? 0 : rubberBand(over);
        if (reducedMotion) {
          scroller.scrollLeft = targetScrollLeft;
        } else {
          startGlide();
        }
      }
    };

    const onUp = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onUp);
      isDragging = false;
      targetOverscroll = 0;
      if (didDrag) {
        if (!reducedMotion) {
          const now = performance.now();
          const newest = samples[samples.length - 1];
          const oldest = samples[0];
          const dtMs = newest && oldest ? newest.t - oldest.t : 0;
          const stale = !newest || now - newest.t > 90;
          if (!stale && dtMs >= 8 && Math.abs(overscrollX) < 1) {
            const rawVx = -((newest.x - oldest.x) / (dtMs / 1000));
            coastVx = Math.max(-MAX_COAST_SPEED, Math.min(MAX_COAST_SPEED, rawVx));
          } else {
            coastVx = 0;
          }
          startGlide();
        }
        suppressClick = true;
        requestAnimationFrame(() => {
          suppressClick = false;
        });
      }
      samples = [];
      didDrag = false;
    };

    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onUp);
  }

  function handleClickCapture(e: MouseEvent) {
    if (suppressClick) {
      e.preventDefault();
      e.stopPropagation();
      suppressClick = false;
    }
  }
</script>

<section class="flex flex-col gap-2" aria-label={title}>
  {#if !hideHeader}
  <div class="flex items-center justify-between gap-4">
    {#if titleSnippet}
      {@render titleSnippet()}
    {:else if title}
      <h2 class="font-display text-[20px] font-bold leading-tight text-fg">
        {title}
      </h2>
    {:else}
      <span></span>
    {/if}
    <div class="flex shrink-0 items-center gap-2">
    {#if headerAction}
      {@render headerAction()}
    {/if}
    {#if canScroll}
      <div class="flex shrink-0 items-center gap-2">
        <button
          type="button"
          class="grid size-8 place-items-center rounded-full border border-line bg-bg text-fg transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:cursor-default disabled:opacity-35 disabled:hover:bg-bg"
          aria-label="Scroll {title} left"
          disabled={!canPrev}
          onclick={() => scrollByPage(-1)}
        >
          <CaretLeft size="15" weight="bold" />
        </button>
        <button
          type="button"
          class="grid size-8 place-items-center rounded-full border border-line bg-bg text-fg transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:cursor-default disabled:opacity-35 disabled:hover:bg-bg"
          aria-label="Scroll {title} right"
          disabled={!canNext}
          onclick={() => scrollByPage(1)}
        >
          <CaretRight size="15" weight="bold" />
        </button>
      </div>
    {/if}
    </div>
  </div>
  {/if}

  <div class="flex gap-5 @max-[900px]:flex-col">
  {#if leading}
    <div class="shrink-0 @max-[900px]:w-full">
      {@render leading()}
    </div>
  {/if}
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    bind:this={scroller}
    onscroll={syncBounds}
    onpointerdown={handlePointerDown}
    onclickcapture={handleClickCapture}
    ondragstart={(e) => e.preventDefault()}
    class="scroll-none shelf-scroll flex min-w-0 flex-1 select-none overflow-x-auto pb-2 {squareTiles
      ? '-mx-1.5 -mt-1.5'
      : ''}"
    class:is-dragging={isDragging}
  >
    {#if rows > 1}
      <div bind:this={contentEl}
        class="grid w-max content-start grid-flow-col {squareTiles
          ? 'gap-2 px-1.5 pt-1.5 [grid-auto-columns:168px]'
          : 'gap-x-2 [grid-auto-columns:200px] [&>button]:h-[44px]'} {gridRowsClass(rows, exactRows)}"
      >
        {@render children()}
      </div>
    {:else}
      <div bind:this={contentEl}
        class="flex shrink-0 gap-4"
      >
        {@render children()}
      </div>
    {/if}
  </div>
  </div>
</section>

<style>
  .shelf-scroll.is-dragging,
  .shelf-scroll.is-dragging :global(*) {
    cursor: grabbing !important;
  }
</style>
