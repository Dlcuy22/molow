<script lang="ts">
  import { backOut, cubicInOut, cubicOut } from "svelte/easing";
  import type { TransitionConfig } from "svelte/transition";
  import Play from "phosphor-svelte/lib/Play";
  import QueueIcon from "phosphor-svelte/lib/QueueIcon";
  import Trash from "phosphor-svelte/lib/Trash";
  import DotsThree from "phosphor-svelte/lib/DotsThree";
  import X from "phosphor-svelte/lib/X";
  import { activeSelection } from "../track-selection";
  import { contextMenu } from "./context-menu.svelte";

  let { expanded, append }: {
    expanded: boolean;
    append: (refs: string[]) => void;
  } = $props();

  const reduced = () =>
    typeof window !== "undefined" &&
    window.matchMedia("(prefers-reduced-motion: reduce)").matches;

  function popIn(node: HTMLElement): TransitionConfig {
    void node;
    if (reduced()) {
      return {
        duration: 120,
        easing: cubicOut,
        css: (t) => `opacity: ${t};`,
      };
    }
    return {
      duration: 200,
      easing: backOut,
      css: (t, u) =>
        `opacity: ${Math.min(1, t * 1.4)}; transform: translate3d(0, ${16 * u}px, 0) scale(${0.92 + 0.08 * t});`,
    };
  }

  function popOut(node: HTMLElement): TransitionConfig {
    node.style.pointerEvents = "none";
    if (reduced()) {
      return {
        duration: 120,
        easing: cubicOut,
        css: (t) => `opacity: ${t};`,
      };
    }
    return {
      duration: 160,
      easing: cubicInOut,
      css: (t, u) =>
        `opacity: ${t}; transform: translate3d(0, ${20 * u}px, 0) scale(${0.95 + 0.05 * t});`,
    };
  }
</script>

{#if $activeSelection && $activeSelection.count > 1}
  {@const selection = $activeSelection}
  <div
    class="pointer-events-none fixed left-1/2 z-40 max-w-[calc(100vw-16px)] -translate-x-1/2 {expanded ? 'bottom-5' : 'bottom-[107px]'}"
  >
    <div
      data-selection-bar
      role="group"
      aria-label="Selected tracks"
      in:popIn
      out:popOut
      class="pointer-events-auto flex max-w-full items-center gap-1 whitespace-nowrap rounded-full border border-line bg-surface p-1.5 text-xs font-medium text-fg shadow-menu will-change-transform"
    >
      <span class="px-2 tabular-nums" aria-live="polite">{selection.count} selected</span>
      {#if selection.remove}
        <button
          type="button"
          class="flex h-8 items-center gap-1.5 rounded-full px-3 font-semibold text-danger hover:bg-danger/15"
          aria-label="Remove from queue"
          title="Remove from queue (Delete)"
          onclick={() => selection.remove?.()}
        >
          <Trash size="15" weight="bold" />
          <span class="hidden min-[440px]:inline">Remove from queue</span>
        </button>
      {:else}
        <button
          type="button"
          class="flex h-8 items-center gap-1.5 rounded-full bg-fg px-3 font-semibold text-bg-dark hover:opacity-90"
          disabled={!selection.enabled}
          aria-label="Play selected"
          title="Play selected"
          onclick={() => selection.play()}
        >
          <Play size="14" weight="fill" />
          <span class="hidden min-[440px]:inline">Play selected</span>
        </button>
        <button
          type="button"
          class="flex h-8 items-center gap-1.5 rounded-full px-2.5 hover:bg-hover"
          disabled={!selection.enabled}
          aria-label="Add to queue"
          title="Add to queue"
          onclick={() => selection.queue(append)}
        >
          <QueueIcon size="16" weight="bold" />
          <span class="hidden min-[440px]:inline">Add to queue</span>
        </button>
      {/if}
      <button
        type="button"
        class="grid size-8 place-items-center rounded-full hover:bg-hover"
        disabled={!selection.enabled}
        aria-label="More"
        title="More"
        aria-haspopup="menu"
        aria-expanded={!!contextMenu.target?.moreOnly}
        onclick={(e) => selection.menu(e, true)}
      >
        <DotsThree size="20" weight="bold" />
      </button>
      <span class="mx-0.5 h-4 w-px bg-line"></span>
      <button
        type="button"
        class="grid size-8 place-items-center rounded-full text-muted hover:bg-hover hover:text-fg"
        aria-label="Clear selection"
        title="Clear selection"
        onclick={selection.clear}
      >
        <X size="14" weight="bold" />
      </button>
    </div>
  </div>
{/if}

<style>
  button { cursor: pointer; }
  button:disabled { cursor: default; opacity: 0.45; }
</style>
