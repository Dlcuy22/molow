<script lang="ts">
  import { flushSync } from "svelte";

  // A single-line label that only scrolls when it does not fit. Two copies of
  // the text are laid side by side; the animation moves exactly one copy, so the
  // wrap is invisible. The duration follows the distance, so a short overflow
  // does not crawl and a long one does not race.
  let {
    text,
    class: cls = "",
    selectable = false,
  }: { text: string; class?: string; selectable?: boolean } = $props();

  const GAP = 32;
  const SCROLL_EDGE_PAD = 6;
  const HIT_BOX_PAD = "py-[5px] -my-[5px] px-[6px] -mx-[6px]";
  const HIT_BOX_PAD_Y = "py-[5px] -my-[5px]";
  const HIT_SPAN_PAD = "select-text cursor-text py-[5px] -my-[5px] px-[6px] -mx-[6px]";

  let box: HTMLDivElement | undefined = $state();
  let track: HTMLDivElement | undefined = $state();
  let first: HTMLSpanElement | undefined = $state();
  let clone: HTMLSpanElement | undefined = $state();
  let overflow = $state(false);
  let shift = $state(0);

  let hovered = $state(false);
  let dragging = $state(false);
  let engaged = $state(false);
  let hasSelection = $state(false);
  let tailPad = $state(0);
  let resumeDelay = $state(0);
  const duration = $derived(Math.max(7, shift / 30));
  const paused = $derived(selectable && overflow && hovered);
  const scrollMode = $derived(selectable && overflow && (dragging || engaged || hasSelection));

  let boxWidth = 0;
  let firstWidth = 0;
  let wasScrollActive = false;

  function resumeDelayForOffset(offset: number): number {
    if (offset <= 0 || shift <= 0) {
      return 0;
    }
    const clamped = Math.min(offset, shift);
    // Keyframes hold 0%..10% at 0 and sweep linearly to -shift across 10%..90%.
    const progress = 0.1 + 0.8 * (clamped / shift);
    return -(progress * duration);
  }

  function selectionInsideFirst(): boolean {
    if (!first || typeof window === "undefined") {
      return false;
    }
    const sel = window.getSelection();
    if (!sel || sel.isCollapsed) {
      return false;
    }
    return Boolean(
      (sel.anchorNode && first.contains(sel.anchorNode)) ||
      (sel.focusNode && first.contains(sel.focusNode)),
    );
  }

  function rawMarqueeOffset(): number {
    if (!track || typeof window === "undefined") {
      return 0;
    }
    const raw = window.getComputedStyle(track).transform;
    if (!raw || raw === "none") {
      return 0;
    }
    const m = new DOMMatrix(raw);
    const offset = -m.m41;
    if (!Number.isFinite(offset) || offset <= 0) {
      return 0;
    }
    return offset;
  }

  function beginDragSelection(event: PointerEvent) {
    if (!selectable || !overflow) {
      return;
    }
    resumeDelay = 0;
    if (scrollMode) {
      dragging = true;
      engaged = true;
      return;
    }
    const rawOffset = rawMarqueeOffset();
    const clickedClone = Boolean(clone && event.target instanceof Node && clone.contains(event.target));
    const naturalMax = Math.max(0, firstWidth - boxWidth);
    const targetScroll = clickedClone || rawOffset >= firstWidth ? 0 : rawOffset;
    const neededTailPad = targetScroll > naturalMax ? targetScroll - naturalMax : 0;

    // Flush scrollMode + exact tail padding synchronously on pointerdown so
    // the paused text stays at the exact same pixel under the cursor while
    // still capping drag-selection at the end of `first`.
    flushSync(() => {
      tailPad = neededTailPad;
      dragging = true;
      engaged = true;
    });
    if (box) {
      box.scrollLeft = Math.min(targetScroll, Math.max(0, box.scrollWidth - box.clientWidth));
    }
  }

  $effect(() => {
    if (!box || !first || typeof ResizeObserver === "undefined") {
      return;
    }
    const container = box;
    const label = first;
    const ro = new ResizeObserver((entries) => {
      for (const entry of entries) {
        if (entry.target === container) {
          boxWidth = entry.contentRect.width;
        } else if (entry.target === label) {
          firstWidth = entry.contentRect.width;
        }
      }
      shift = firstWidth + GAP;
      overflow = boxWidth > 0 && firstWidth > boxWidth + 1;
    });
    ro.observe(container);
    ro.observe(label);

    return () => ro.disconnect();
  });

  $effect(() => {
    if (!selectable || typeof document === "undefined" || typeof window === "undefined") {
      hovered = false;
      dragging = false;
      engaged = false;
      hasSelection = false;
      tailPad = 0;
      resumeDelay = 0;
      return;
    }
    const onPointerEnter = () => {
      hovered = true;
    };
    const onPointerLeave = () => {
      hovered = false;
      if (!dragging) {
        engaged = false;
      }
    };
    const onPointerDown = (event: PointerEvent) => {
      beginDragSelection(event);
    };
    const onScroll = () => {
      if (!scrollMode || tailPad <= 0 || !box) {
        return;
      }
      const naturalMax = Math.max(0, firstWidth - boxWidth);
      const needed = Math.max(0, box.scrollLeft - naturalMax);
      if (needed < tailPad) {
        tailPad = needed;
      }
    };
    const onSelectionChange = () => {
      hasSelection = selectionInsideFirst();
    };
    const onPointerEnd = () => {
      dragging = false;
      if (!hovered) {
        engaged = false;
      }
      hasSelection = selectionInsideFirst();
    };
    const container = box;
    container?.addEventListener("pointerenter", onPointerEnter);
    container?.addEventListener("pointerleave", onPointerLeave);
    container?.addEventListener("pointerdown", onPointerDown);
    container?.addEventListener("scroll", onScroll, { passive: true });
    document.addEventListener("selectionchange", onSelectionChange);
    window.addEventListener("pointerup", onPointerEnd, true);
    window.addEventListener("pointercancel", onPointerEnd, true);
    return () => {
      container?.removeEventListener("pointerenter", onPointerEnter);
      container?.removeEventListener("pointerleave", onPointerLeave);
      container?.removeEventListener("pointerdown", onPointerDown);
      container?.removeEventListener("scroll", onScroll);
      document.removeEventListener("selectionchange", onSelectionChange);
      window.removeEventListener("pointerup", onPointerEnd, true);
      window.removeEventListener("pointercancel", onPointerEnd, true);
    };
  });

  $effect(() => {
    const _text = text;
    wasScrollActive = false;
    dragging = false;
    engaged = false;
    hasSelection = false;
    tailPad = 0;
    resumeDelay = 0;
    if (box && box.scrollLeft !== 0) {
      box.scrollLeft = 0;
    }
    void _text;
  });

  $effect.pre(() => {
    const active = selectable && overflow && (dragging || engaged || hasSelection);
    if (active) {
      wasScrollActive = true;
      return;
    }
    if (!wasScrollActive) {
      return;
    }
    wasScrollActive = false;
    tailPad = 0;
    // Preserve position in place by resuming CSS marquee from the current
    // scrollLeft offset rather than resetting back to 0 on unselect or unhover.
    resumeDelay = resumeDelayForOffset(box?.scrollLeft ?? 0);
  });

  $effect(() => {
    if (!scrollMode && box && box.scrollLeft !== 0) {
      box.scrollLeft = 0;
    }
  });
</script>

<div
  bind:this={box}
  class="{scrollMode ? 'overflow-x-auto overflow-y-hidden scroll-none' : 'overflow-hidden'} {selectable ? (overflow && !scrollMode ? HIT_BOX_PAD_Y : HIT_BOX_PAD) : ''} {cls}"
  title={selectable ? undefined : text}
>
  <div
    bind:this={track}
    class="flex w-max items-center"
    class:marquee={overflow && !scrollMode}
    style:--marquee-shift="{shift}px"
    style:--marquee-duration="{duration}s"
    style:gap="{GAP}px"
    style:padding-right={scrollMode ? `${SCROLL_EDGE_PAD + tailPad}px` : null}
    style:animation-play-state={paused && !scrollMode ? "paused" : "running"}
    style:animation-delay={resumeDelay !== 0 ? `${resumeDelay}s` : null}
  >
    <span
      bind:this={first}
      class="block whitespace-nowrap {selectable ? HIT_SPAN_PAD : ''}"
    >{text}</span>
    {#if overflow && !scrollMode}
      <span bind:this={clone} class="select-none whitespace-nowrap" aria-hidden="true">{text}</span>
    {/if}
  </div>
</div>
