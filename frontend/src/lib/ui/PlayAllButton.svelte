<script lang="ts">
  import CaretDown from "phosphor-svelte/lib/CaretDown";
  import Pause from "phosphor-svelte/lib/Pause";
  import Play from "phosphor-svelte/lib/Play";

  let {
    label = "Play all",
    icon = "play",
    size = "md",
    disabled = false,
    onmain = () => {},
    onnext = () => {},
    onqueue = () => {},
    onclear = () => {},
  }: {
    label?: string;
    icon?: "play" | "pause";
    size?: "md" | "lg";
    disabled?: boolean;
    onmain?: () => void;
    onnext?: () => void;
    onqueue?: () => void;
    onclear?: () => void;
  } = $props();

  let rootEl = $state<HTMLDivElement | null>(null);
  let open = $state(false);

  const large = $derived(size === "lg");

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

<div class="relative inline-flex" bind:this={rootEl}>
  <div
    class="flex items-center overflow-hidden rounded-full bg-fg text-bg-dark transition-opacity {large
      ? 'h-12'
      : 'h-10'} {disabled ? 'opacity-60' : ''}"
  >
    <button
      type="button"
      class="flex h-full cursor-pointer items-center gap-2 font-semibold transition-opacity hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {large
        ? 'pl-5 pr-3 text-[14px]'
        : 'pl-4 pr-2.5 text-[13px]'} disabled:cursor-default"
      {disabled}
      aria-label={label}
      onclick={() => onmain()}
    >
      {#if icon === "pause"}
        <Pause size={large ? 18 : 15} weight="fill" />
      {:else}
        <Play size={large ? 18 : 15} weight="fill" />
      {/if}
      <span>{label}</span>
    </button>
    <button
      type="button"
      class="grid h-full cursor-pointer place-items-center px-2.5 transition-opacity hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:cursor-default"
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
      class="absolute right-0 top-full z-40 mt-2 w-[232px] rounded-lg bg-surface p-1.5 text-fg shadow-menu"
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
</div>
