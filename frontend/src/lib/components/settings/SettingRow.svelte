<script lang="ts">
  import type { Snippet } from "svelte";

  // SettingRow is the shared shape of one setting: a label and its description
  // on the left, the control on the right. Every setting in the panel uses it,
  // so the label column lines up and a new setting is one row, not a new
  // layout. The control arrives as a snippet, so a row can hold a switch, a
  // slider or a picker without this file knowing which. Description is
  // optional: a label that explains itself leaves it out and the row keeps its
  // single line.
  let {
    id,
    label,
    description = null,
    descriptionTone = "muted",
    control,
  }: {
    id?: string;
    label: string;
    description?: string | null;
    descriptionTone?: "muted" | "danger";
    control: Snippet;
  } = $props();

  let rowEl: HTMLDivElement | undefined = $state();
  let controlEl: HTMLDivElement | undefined = $state();
  let rowToggleable = $state(false);

  function findRowCheckbox(): HTMLInputElement | null {
    if (!controlEl) return null;
    const boxes = controlEl.querySelectorAll<HTMLInputElement>('input[type="checkbox"]');
    if (boxes.length !== 1) return null;
    if (controlEl.querySelector('button, select, textarea, a, input:not([type="checkbox"])')) {
      return null;
    }
    const box = boxes[0];
    return box.disabled ? null : box;
  }

  function refreshToggleable() {
    rowToggleable = findRowCheckbox() !== null;
  }

  $effect(() => {
    void control;
    refreshToggleable();
  });

  $effect(() => {
    if (!rowEl) return;
    const onClick = (e: MouseEvent) => {
      const target = e.target as Element | null;
      if (!target || (controlEl && controlEl.contains(target))) return;
      if (target.closest("a, button, input, label, select, textarea")) return;
      if (window.getSelection()?.toString()) return;
      findRowCheckbox()?.click();
    };
    rowEl.addEventListener("click", onClick);
    rowEl.addEventListener("pointerenter", refreshToggleable);
    return () => {
      rowEl?.removeEventListener("click", onClick);
      rowEl?.removeEventListener("pointerenter", refreshToggleable);
    };
  });
</script>

<div
  {id}
  bind:this={rowEl}
  class="flex items-center justify-between gap-4 px-4 py-2 transition-colors hover:bg-row-hover"
  class:cursor-pointer={rowToggleable}
>
  <div class="min-w-0">
    <p class="text-[13px] font-medium text-fg">{label}</p>
    {#if description}
      <p
        class="mt-0.5 text-[11px] leading-relaxed"
        class:text-muted={descriptionTone !== "danger"}
        class:text-danger={descriptionTone === "danger"}
      >
        {description}
      </p>
    {/if}
  </div>
  <!-- Both columns center, so a row without a note is one line of label and
       control on a shared middle line instead of a label pinned to the top
       above the space the note would have filled. -->
  <div bind:this={controlEl} class="flex shrink-0 items-center">
    {@render control()}
  </div>
</div>
