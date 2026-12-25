<script lang="ts">
  import type { Snippet } from "svelte";
  import Check from "phosphor-svelte/lib/Check";

  export interface VisualOption {
    value: string;
    label: string;
    description?: string | null;
  }

  let {
    id,
    ariaLabel,
    value,
    options,
    columns = 2,
    preview,
    onchange,
  }: {
    id?: string;
    ariaLabel: string;
    value: string;
    options: readonly VisualOption[];
    columns?: 2 | 3;
    preview: Snippet<[VisualOption, boolean]>;
    onchange: (value: string) => void;
  } = $props();
</script>

<div
  {id}
  class="grid gap-2 p-2 {columns === 3 ? 'grid-cols-1 sm:grid-cols-3' : 'grid-cols-1 sm:grid-cols-2'}"
  role="radiogroup"
  aria-label={ariaLabel}
>
  {#each options as opt (opt.value)}
    {@const selected = opt.value === value}
    <button
      type="button"
      role="radio"
      aria-checked={selected}
      class="group flex cursor-pointer flex-col overflow-hidden rounded-[calc(var(--radius-xl)-8px)] border text-left transition-[background-color,border-color,transform] duration-120 active:scale-[0.98] motion-reduce:transition-none motion-reduce:active:scale-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {selected
        ? 'border-fg/85 bg-selected/55'
        : 'border-line/60 bg-bg-dark/45 hover:border-muted/60 hover:bg-row-hover'}"
      onclick={() => onchange(opt.value)}
    >
      <div class="w-full overflow-hidden border-b border-line/40 bg-bg-dark/80 px-3 py-2.5">
        {@render preview(opt, selected)}
      </div>
      <div
        class="flex flex-1 justify-between gap-2 px-3 py-2.5 {opt.description
          ? 'items-start'
          : 'items-center'}"
      >
        <div class="min-w-0">
          <p
            class="leading-tight text-fg {opt.description
              ? 'text-[12px] font-medium'
              : 'text-[13px] font-medium'}"
          >
            {opt.label}
          </p>
          {#if opt.description}
            <p class="mt-0.5 text-[11px] leading-snug text-muted">{opt.description}</p>
          {/if}
        </div>
        <span
          class="grid size-4 shrink-0 place-items-center rounded-full border transition-colors {opt.description
            ? 'mt-0.5'
            : ''} {selected
            ? 'border-fg bg-fg text-bg-dark'
            : 'border-line bg-transparent text-transparent'}"
          aria-hidden="true"
        >
          <Check size="10" weight="bold" />
        </span>
      </div>
    </button>
  {/each}
</div>
