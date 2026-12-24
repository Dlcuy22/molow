<script lang="ts">
  import CaretDown from "phosphor-svelte/lib/CaretDown";

  // Picker: a labelled dropdown over a fixed set of choices. Each option is a
  // value plus the label shown for it; the value is what is emitted, so a
  // caller can carry an empty string (Auto) as a real choice, which a plain
  // value binding cannot express. The caret is decoration over a native select,
  // so keyboard, Escape and the platform menu are the browser's own. The label
  // is optional: a picker inside a SettingRow already has the row's label, so
  // it passes null and name the select through ariaLabel instead.
  export interface PickerOption {
    value: string;
    label: string;
  }

  let {
    value,
    options,
    label = null,
    ariaLabel,
    disabled = false,
    onchange,
  }: {
    value: string;
    options: PickerOption[];
    label?: string | null;
    ariaLabel?: string;
    disabled?: boolean;
    onchange: (value: string) => void;
  } = $props();
</script>

<label class="flex flex-col gap-1 text-xs text-muted" class:self-center={!label}>
  {#if label}
    <span class="truncate">{label}</span>
  {/if}
  <span class="relative">
    <select
      class="w-full cursor-pointer appearance-none rounded-[6px] border border-line/80 bg-surface/75 py-1.5 pl-2.5 pr-7 text-xs text-fg transition-colors hover:border-muted/70 hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:cursor-default disabled:text-disabled disabled:hover:border-line/80 disabled:hover:bg-surface/75"
      {value}
      {disabled}
      aria-label={label ?? ariaLabel}
      onchange={(e) => onchange(e.currentTarget.value)}
    >
      {#each options as o (o.value)}
        <option value={o.value} selected={o.value === value} class="bg-surface text-fg">
          {o.label}
        </option>
      {/each}
    </select>
    <CaretDown
      size="12"
      class="pointer-events-none absolute right-2 top-1/2 -translate-y-1/2 text-muted"
      aria-hidden="true"
    />
  </span>
</label>
