<script lang="ts">
  import { fillFrac, formatTime } from "../format";

  // One seek control for the dock and the player. The native range stays
  // underneath for pointer travel, keyboard steps and assistive technology;
  // the line, fill and thumb are painted from the same local value, so a drag
  // tracks the pointer and the 4 Hz snapshot only clears the held value once
  // the engine agrees.
  let {
    position = 0,
    duration = 0,
    buffered = 0,
    seekLoading = false,
    seekTarget = null,
    onseek = (_ms: number) => {},
    variant = "bar",
    tone = "accent",
    side = "top",
  }: {
    position?: number;
    duration?: number;
    buffered?: number;
    seekLoading?: boolean;
    seekTarget?: number | null;
    onseek?: (ms: number) => void;
    variant?: "edge" | "bar";
    tone?: "accent" | "fg";
    side?: "top" | "bottom";
  } = $props();

  let scrubbing = $state(false);
  let scrubValue = $state(0);
  let pendingSeek = $state<number | null>(null);
  let hovered = $state(false);
  let focused = $state(false);
  let inputEl: HTMLInputElement | undefined = $state();
  let pointerActive = false;

  const heldTarget = $derived(
    seekLoading && seekTarget !== null && seekTarget >= 0 ? seekTarget : pendingSeek,
  );
  const value = $derived(scrubbing ? scrubValue : (heldTarget ?? position));
  const fill = $derived(fillFrac(value, 0, duration));
  const bufferedFill = $derived(fillFrac(buffered, 0, 1));
  const disabled = $derived(duration === 0);

  function blurIfFocused() {
    if (inputEl && typeof document !== "undefined" && document.activeElement === inputEl) {
      inputEl.blur();
    }
  }

  function releasePointerFocus() {
    if (!pointerActive) return;
    pointerActive = false;
    blurIfFocused();
  }

  function onPointerDown() {
    pointerActive = true;
  }

  function onClick(e: MouseEvent) {
    // Drop pointer-acquired focus so ArrowUp/ArrowDown keep adjusting volume
    // instead of seeking the range input; keyboard Tab focus is untouched.
    if (e.detail > 0 || pointerActive) {
      pointerActive = false;
      blurIfFocused();
    }
  }

  // Only reposition the thumb while the user is interacting with the bar, so
  // 4 Hz playback ticks do not mutate `left` on an invisible (opacity: 0) node.
  let thumbFill = $state(0);
  $effect(() => {
    if (hovered || focused || scrubbing) {
      thumbFill = fill;
    }
  });

  // A seek the engine clamped or rejected must not hold the bar forever, so the
  // pending value also expires on its own once not waiting on stream chunks.
  $effect(() => {
    if (!seekLoading && pendingSeek !== null && Math.abs(position - pendingSeek) < 750) {
      pendingSeek = null;
    }
  });
  $effect(() => {
    if (pendingSeek === null || seekLoading) {
      return;
    }
    const timer = setTimeout(() => (pendingSeek = null), 1500);

    return () => clearTimeout(timer);
  });

  function seekTo(ms: number) {
    const target = Math.min(Math.max(ms, 0), duration);
    pendingSeek = target;
    onseek(target);
  }

  function onInput(e: Event) {
    scrubbing = true;
    pendingSeek = null;
    scrubValue = Number((e.currentTarget as HTMLInputElement).value);
  }

  function onCommit(e: Event) {
    scrubbing = false;
    seekTo(Number((e.currentTarget as HTMLInputElement).value));
  }

  const fillColor = $derived(tone === "fg" ? "bg-fg" : "bg-accent");
  const bufferedColor = $derived(tone === "fg" ? "bg-fg/30" : "bg-fg/20");
  // The album player's rail is translucent so the artwork shows through; the
  // dock and floating bars keep the solid track.
  const trackColor = $derived(tone === "fg" ? "bg-track/27" : "bg-track");
</script>

<svelte:window
  onpointerup={releasePointerFocus}
  onpointercancel={releasePointerFocus}
  onblur={releasePointerFocus}
/>

{#snippet seekInput()}
  <input
    bind:this={inputEl}
    class="seek-input absolute inset-0 m-0 h-full w-full cursor-pointer appearance-none bg-transparent opacity-0 disabled:cursor-default"
    type="range"
    min="0"
    max={duration || 1}
    step="1000"
    value={value}
    {disabled}
    aria-label="Seek"
    aria-valuetext="{formatTime(value)} of {formatTime(duration)}"
    onpointerenter={() => (hovered = true)}
    onpointerleave={() => (hovered = false)}
    onpointerdown={onPointerDown}
    onclick={onClick}
    onfocus={() => (focused = true)}
    onblur={() => {
      focused = false;
      pointerActive = false;
    }}
    oninput={onInput}
    onchange={onCommit}
  />
{/snippet}

{#if variant === "edge"}
  <!-- Docked bars have no second row, so the progress is the top edge. The hit
       area is taller than the line and the line grows on hover, which is where
       the thumb becomes available. -->
  <div
    class="seek group/seek absolute inset-x-0 h-3.5 {side === 'top' ? 'top-0' : 'bottom-0'}"
    class:seek-instant={scrubbing}
  >
    <div
      class="pointer-events-none absolute inset-x-0 top-0 h-[3px] bg-track transition-[height] duration-150 group-hover/seek:h-[5px]"
    >
      {#if bufferedFill > 0}
        <div
          class="seek-buffered pointer-events-none absolute inset-0 {bufferedColor}"
          style="transform: scaleX({bufferedFill})"
          aria-hidden="true"
        ></div>
      {/if}
      <div class="seek-fill relative h-full {fillColor}" style="transform: scaleX({fill})"></div>
    </div>
    <div class="pointer-events-none absolute inset-x-[5px] top-[2px] h-0">
      <div
        class="seek-thumb absolute size-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full {fillColor}"
        style="left: {thumbFill * 100}%"
      ></div>
    </div>
    {@render seekInput()}
  </div>
{:else}
  <div
    class="seek relative flex h-4 w-full items-center"
    class:seek-instant={scrubbing}
    class:opacity-40={disabled}
  >
    <div class="pointer-events-none absolute inset-x-0 top-1/2 h-1 -translate-y-1/2 overflow-hidden rounded-[2px] {trackColor}">
      {#if bufferedFill > 0}
        <div
          class="seek-buffered pointer-events-none absolute inset-0 {bufferedColor}"
          style="transform: scaleX({bufferedFill})"
          aria-hidden="true"
        ></div>
      {/if}
      <div class="seek-fill relative h-full {fillColor}" style="transform: scaleX({fill})"></div>
    </div>
    <div class="pointer-events-none absolute inset-x-[5px] top-1/2 h-0">
      <div
        class="seek-thumb absolute size-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full {fillColor}"
        style="left: {thumbFill * 100}%"
      ></div>
    </div>
    {@render seekInput()}
  </div>
{/if}
