<script lang="ts">
  import { onMount } from "svelte";
  import CaretDown from "phosphor-svelte/lib/CaretDown";
  import { dialogOut, scrimOut } from "../motion";

  // A one-field dialog for Rename (with optional playlist visibility picker).
  // It is a real dialog rather than window.prompt because the webview's prompt
  // is unstyled and blocks the UI thread.
  let {
    title,
    label,
    value = "",
    confirmLabel = "Save",
    privacyOptions = [],
    initialPrivacy = "private",
    onsubmit,
    oncancel,
  }: {
    title: string;
    label: string;
    value?: string;
    confirmLabel?: string;
    privacyOptions?: ReadonlyArray<{ value: string; label: string }>;
    initialPrivacy?: string;
    onsubmit: (value: string, privacy: string) => void;
    oncancel: () => void;
  } = $props();

  let text = $state("");
  let privacy = $state("private");
  let field = $state<HTMLInputElement | null>(null);

  onMount(() => {
    privacy = initialPrivacy;
    if (!field) {
      return;
    }
    text = field.value;
    field.focus();
    field.select();
  });

  const trimmed = $derived(text.trim());
  const canSubmit = $derived(trimmed !== "" && trimmed !== value);

  function submit() {
    if (canSubmit) {
      onsubmit(trimmed, privacy);
    }
  }

  function key(e: KeyboardEvent) {
    // Escape belongs to the dialog, not to the sheet behind it.
    e.stopPropagation();
    if (e.key === "Escape") {
      e.preventDefault();
      oncancel();
    } else if (e.key === "Enter") {
      e.preventDefault();
      submit();
    }
  }
</script>

<div out:scrimOut class="motion-scrim fixed inset-0 z-50 grid place-items-center bg-black/40" role="presentation">
  <div
    out:dialogOut
    class="motion-dialog w-[min(360px,calc(100vw-32px))] rounded-lg border border-line bg-bg p-4 shadow-menu"
    role="dialog"
    aria-modal="true"
    aria-label={title}
    tabindex="-1"
    onkeydown={key}
  >
    <h2 class="text-sm font-medium text-fg">{title}</h2>
    <label class="mt-3 flex flex-col gap-1 text-xs text-muted">
      {label}
      <input
        bind:this={field}
        value={value}
        oninput={(e) => (text = e.currentTarget.value)}
        class="rounded-[4px] border border-line bg-bg-dark px-2.5 py-1.5 text-xs text-fg transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
        type="text"
        autocomplete="off"
        spellcheck="false"
        maxlength="120"
      />
    </label>
    {#if privacyOptions.length > 0}
      <label class="mt-3 flex flex-col gap-1 text-xs text-muted">
        Visibility
        <span class="relative">
          <select
            bind:value={privacy}
            class="h-8 w-full appearance-none rounded-[4px] border border-line bg-surface pl-2.5 pr-8 text-xs text-fg transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
          >
            {#each privacyOptions as option (option.value)}
              <option value={option.value} class="bg-surface text-fg">
                {option.label}
              </option>
            {/each}
          </select>
          <CaretDown
            size="12"
            class="pointer-events-none absolute right-2.5 top-1/2 -translate-y-1/2 text-muted"
            aria-hidden="true"
          />
        </span>
      </label>
    {/if}
    <div class="mt-4 flex justify-end gap-2">
      <button
        class="h-7 rounded-md px-3 text-[12px] text-muted transition-colors hover:bg-hover hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
        onclick={oncancel}
      >
        Cancel
      </button>
      <button
        class="h-7 rounded-md bg-fg px-3 text-[12px] font-medium text-bg-dark transition-opacity focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:opacity-40"
        disabled={!canSubmit}
        onclick={submit}
      >
        {confirmLabel}
      </button>
    </div>
  </div>
</div>
