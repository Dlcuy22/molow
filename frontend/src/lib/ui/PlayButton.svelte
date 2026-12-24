<script lang="ts">
  import CaretDown from "phosphor-svelte/lib/CaretDown";
  import Pause from "phosphor-svelte/lib/Pause";

  let {
    label = "Play all",
    icon = "play",
    size = "md",
    circular = false,
    disabled = false,
    onmain = () => {},
    onnext = () => {},
    onqueue = () => {},
    onclear = () => {},
  }: {
    label?: string;
    icon?: "play" | "pause";
    size?: "md" | "lg";
    circular?: boolean;
    disabled?: boolean;
    onmain?: () => void;
    onnext?: () => void;
    onqueue?: () => void;
    onclear?: () => void;
  } = $props();

  let rootEl = $state<HTMLDivElement | null>(null);
  let open = $state(false);

  const large = $derived(size === "lg");
  const iconSize = $derived(circular ? (large ? 26 : 22) : large ? 18 : 15);

  $effect(() => {
    if (!open) {
      return;
    }
    function onPointerDown(e: PointerEvent) {
      if (rootEl && !rootEl.contains(e.target as Node)) {
        open = false;
      }
    }
    function onKeyDown(e: KeyboardEvent) {
      if (e.key === "Escape") {
        open = false;
      }
    }
    window.addEventListener("pointerdown", onPointerDown, true);
    window.addEventListener("keydown", onKeyDown);
    return () => {
      window.removeEventListener("pointerdown", onPointerDown, true);
      window.removeEventListener("keydown", onKeyDown);
    };
  });

  function pick(action: () => void) {
    open = false;
    action();
  }
</script>

{#snippet mainIcon()}
  {#if icon === "pause"}
    <Pause size={iconSize} weight="fill" />
  {:else}
    <svg
      width={iconSize}
      height={iconSize}
      viewBox="0 0 24 24"
      fill="currentColor"
      stroke="currentColor"
      stroke-width="2"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <path d="M7 4.8v14.4c0 .8.9 1.3 1.5.9l10.7-7.2c.6-.4.6-1.4 0-1.8L8.5 3.9c-.6-.4-1.5.1-1.5.9Z" />
    </svg>
  {/if}
{/snippet}

<div class="relative inline-flex" bind:this={rootEl}>
  {#if circular}
    <button
      type="button"
      class="grid {large ? 'size-12' : 'size-10'} cursor-pointer place-items-center rounded-full bg-fg text-bg-dark transition-opacity hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:cursor-default {disabled
        ? 'opacity-60'
        : ''}"
      {disabled}
      aria-label={label}
      title={label}
      onclick={() => onmain()}
    >
      <span class="grid place-items-center {icon === 'play' ? 'translate-x-[1px]' : ''}">
        {@render mainIcon()}
      </span>
    </button>
  {:else}
  <div
    class="flex items-center overflow-hidden rounded-full bg-fg text-bg-dark transition-opacity {large
      ? 'h-12'
      : 'h-8'} {disabled ? 'opacity-60' : ''}"
  >
      <button
        type="button"
        class="flex h-full cursor-pointer items-center gap-2 font-semibold transition-opacity hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {large
          ? 'pl-5 pr-1 text-[14px]'
          : 'pl-4 pr-1 text-[13px]'} disabled:cursor-default"
        {disabled}
        aria-label={label}
        onclick={() => onmain()}
      >
        {@render mainIcon()}
        <span>{label}</span>
      </button>
      <button
        type="button"
        class="grid h-full cursor-pointer place-items-center {large
          ? 'pl-1 pr-3.5'
          : 'pl-1 pr-3'} transition-opacity hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:cursor-default"
        {disabled}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-label="{label} options"
        onclick={() => (open = !open)}
      >
        <CaretDown size="15" weight="bold" />
      </button>
  </div>

  {#if open}
    <div
      class="motion-popover origin-top-right absolute right-0 top-full z-40 mt-2 w-[232px] rounded-lg bg-surface p-1.5 text-fg shadow-menu"
      role="menu"
    >
      <button
        type="button"
        class="flex h-9 w-full cursor-pointer items-center rounded-md px-2.5 text-left text-[12px] font-medium transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
        role="menuitem"
        onclick={() => pick(onnext)}
      >
        Add to next
      </button>
      <button
        type="button"
        class="flex h-9 w-full cursor-pointer items-center rounded-md px-2.5 text-left text-[12px] font-medium transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
        role="menuitem"
        onclick={() => pick(onqueue)}
      >
        Add to Queue
      </button>
      <button
        type="button"
        class="flex h-9 w-full cursor-pointer items-center rounded-md px-2.5 text-left text-[12px] font-medium transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
        role="menuitem"
        onclick={() => pick(onclear)}
      >
        Clear current queue and play
      </button>
    </div>
  {/if}
  {/if}
</div>
