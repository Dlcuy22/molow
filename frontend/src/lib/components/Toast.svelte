<script lang="ts">
  import { untrack } from "svelte";
  import type { Component } from "svelte";
  import X from "phosphor-svelte/lib/X";

  /**
   * Toast is the message card. It keeps its own clock, calls onclose when the
   * lifetime ends, and leaves motion to the host, since only the host knows the
   * card's place in the stack. The bar is the time left, so it reaches zero
   * exactly at the lifetime. Hovering freezes both.
   *
   * With progress set the card turns interactive: the bottom bar is a level
   * meter for a live value instead of a countdown, and the value reads out
   * beside the label. A new level restarts the lifetime in step with the
   * store's timer, so a held key keeps the card up. The host still owns the
   * stack.
   *
   * The card carries no live region: the host's role="status" announces, and a
   * second one would double the announcement.
   */

  interface Props {
    /** The card's line. */
    message: string;
    /** A phosphor glyph, 16 px inline and 20 stacked. */
    icon?: Component;
    /** Extra props for the icon, when the glyph needs more than its size. */
    iconProps?: Record<string, unknown>;
    /** Inline is one row; stacked puts the icon over the text. */
    layout?: "inline" | "stacked";
    /** The surface behind the card. On a light plane the card takes the darkest
     *  step, so it stays the darker shape against a bright field. */
    plane?: "dark" | "light";
    /** Lifetime in milliseconds. */
    duration?: number;
    /** Caps an inline card so a long message wraps into a block. */
    maxWidth?: number;
    /** Fixed pixel width for inline or meter cards so stage transitions do not shift size. */
    width?: number;
    /** The live level, 0..1. Its presence switches the card to meter mode. */
    progress?: number;
    /** Indeterminate sliding fill when total progress is unknown. */
    indeterminate?: boolean;
    /** Fixed pixel width override for meter mode. */
    meterWidth?: number;
    /** The readout beside the message, e.g. the percentage. Meter mode only. */
    value?: string;
    /** Eases the meter between levels. The countdown bar never takes it: it is
     *  a clock, and easing a clock lies about the time left. */
    eased?: boolean;
    /** Visual tone; danger renders failures in red. */
    tone?: "default" | "danger";
    /** Optional inline action button shown on message cards. */
    actionLabel?: string;
    /** Runs when the inline action button is clicked. */
    onaction?: () => void;
    /** Runs when the lifetime ends, so the host can remove the card. */
    onclose?: () => void;
  }

  let {
    message,
    icon,
    iconProps,
    layout = "inline",
    plane = "dark",
    duration = 3000,
    maxWidth,
    width,
    progress,
    indeterminate = false,
    meterWidth: meterWidthProp = 176,
    value,
    eased = false,
    tone = "default",
    actionLabel,
    onaction,
    onclose,
  }: Props = $props();

  const danger = $derived(tone === "danger");

  const stacked = $derived(layout === "stacked");
  // Meter mode has its own row shape and its own bottom bar; it never stacks.
  const meter = $derived(progress !== undefined || indeterminate);
  const fixedWidth = $derived(meter ? (width ?? meterWidthProp) : width);
  // One style attribute, because a second would replace the first.
  const style = $derived(
    `--toast-duration: ${duration}ms${
      maxWidth && !fixedWidth ? `; max-width: ${maxWidth}px` : ""
    }${fixedWidth ? `; width: ${fixedWidth}px` : ""}`,
  );

  let paused = $state(false);

  // A plain binding, not a signal, so spending it down does not re-run the
  // effect; untrack keeps duration an initial value only.
  let remaining = untrack(() => duration);
  let startedAt = 0;
  // The level this clock is running for. A change is new content, so the
  // lifetime restarts in step with the store's timer; pausing and resuming
  // must not, or hover would hand the card a fresh life it did not earn.
  let lastProgress: number | undefined;

  $effect(() => {
    if (progress !== lastProgress) {
      lastProgress = progress;
      remaining = duration;
    }
    if (duration <= 0 || paused) {
      return;
    }
    startedAt = performance.now();
    const close = setTimeout(() => onclose?.(), remaining);

    return () => {
      clearTimeout(close);
      remaining = Math.max(0, remaining - (performance.now() - startedAt));
    };
  });
</script>

<div
  class="pointer-events-auto relative flex items-center overflow-hidden rounded-lg border px-4 text-xs leading-4 shadow-menu {plane ===
  'light'
    ? 'bg-bg-dark/[0.96]'
    : 'bg-surface/90'} {danger ? 'border-danger/40 text-danger' : 'border-transparent text-fg'}"
  role="presentation"
  class:flex-col={stacked}
  class:w-[200px]={stacked}
  class:gap-1.5={stacked}
  class:pt-2.5={stacked}
  class:pb-3={stacked}
  class:w-fit={!stacked && !fixedWidth}
  class:min-h-[36px]={!stacked}
  class:gap-2.5={!stacked}
  class:pt-[7px]={!stacked}
  class:pb-[9px]={!stacked}
  {style}
  onmouseenter={() => (paused = true)}
  onmouseleave={() => (paused = false)}
>
  {#if meter}
    {#if icon}
      {@const Icon = icon}
      <span class="shrink-0 leading-none">
        <Icon size={16} {...iconProps} aria-hidden="true" />
      </span>
    {/if}
    <span class="min-w-0 truncate text-muted">{message}</span>
    {#if value}
      <span class="ml-auto shrink-0 tabular-nums">{value}</span>
    {/if}
  {:else}
    {#if icon}
      {@const Icon = icon}
      <span class="shrink-0 leading-none">
        <Icon size={stacked ? 20 : 16} {...iconProps} aria-hidden="true" />
      </span>
    {/if}

    <span
      class:text-center={stacked}
      class:min-w-0={Boolean(fixedWidth)}
      class:flex-1={Boolean(fixedWidth) && (Boolean(actionLabel) || duration <= 0)}
      class:truncate={Boolean(fixedWidth)}
    >{message}</span>

    {#if actionLabel && onaction}
      <button
        type="button"
        class="ml-1 shrink-0 cursor-pointer rounded-md bg-fg px-2.5 py-0.5 text-[11px] leading-4 font-semibold text-bg-dark transition-[opacity,transform] duration-120 hover:opacity-90 active:scale-[0.97] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
        onclick={() => onaction?.()}
      >
        {actionLabel}
      </button>
    {/if}

    {#if duration <= 0 && onclose}
      <button
        type="button"
        class="-mr-1 grid size-5 shrink-0 cursor-pointer place-items-center rounded text-muted transition-colors hover:bg-hover hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
        aria-label="Dismiss"
        onclick={() => onclose?.()}
      >
        <X size={12} weight="bold" aria-hidden="true" />
      </button>
    {/if}
  {/if}

  {#if meter}
    <!-- The level, not the time. The fill eases between values when the card
         opts in; the countdown bar is an animation on its own class and never
         takes that rule. -->
    <span class="absolute inset-x-0 bottom-0 h-[3px] bg-track overflow-hidden" aria-hidden="true">
      {#if indeterminate}
        <span class="toast-fill-indeterminate block h-full w-1/3 bg-accent"></span>
      {:else}
        <span
          class="toast-fill block h-full bg-accent"
          class:eased={eased}
          style="width: {Math.round((progress ?? 0) * 100)}%"
        ></span>
      {/if}
    </span>
  {:else if duration > 0}
    <span
      class="toast-bar absolute inset-x-0 bottom-0 h-[3px] {danger ? 'bg-danger' : 'bg-fg'}"
      class:paused
      aria-hidden="true"
    ></span>
  {/if}
</div>

<style>
  .toast-bar {
    transform-origin: left;
    animation: toast-drain var(--toast-duration, 3000ms) linear forwards;
  }

  /* The bar and the timeout are two clocks on one lifetime, so pausing both
     keeps them in step: the bar holds its place and the timeout is restarted
     with the time the bar has left. */
  .toast-bar.paused {
    animation-play-state: paused;
  }

  /* The meter eases between levels, so a held key glides instead of stepping.
     The countdown bar is a keyframe animation, not a width, so this rule
     cannot reach it. */
  .toast-fill.eased {
    transition: width 120ms ease-out;
  }

  .toast-fill-indeterminate {
    animation: toast-sweep 1.2s ease-in-out infinite;
  }

  @keyframes toast-sweep {
    from {
      transform: translateX(-100%);
    }
    to {
      transform: translateX(300%);
    }
  }

  @keyframes toast-drain {
    from {
      transform: scaleX(1);
    }
    to {
      transform: scaleX(0);
    }
  }
</style>
