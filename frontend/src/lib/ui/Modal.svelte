<script lang="ts">
  import { onMount, type Snippet } from "svelte";
  import { dialogOut, scrimOut } from "../motion";

  // Modal: "message" shows OK only, "warning" adds the caller's action.
  // Focus lands on OK so Enter dismisses instead of firing that action.
  let {
    role = "message",
    title,
    body = "",
    actionLabel = "Try Again",
    onclose,
    onaction,
    children,
  }: {
    role?: "message" | "warning";
    title: string;
    body?: string;
    actionLabel?: string;
    onclose: () => void;
    onaction?: () => void;
    children?: Snippet;
  } = $props();

  let okBtn = $state<HTMLButtonElement | null>(null);
  onMount(() => okBtn?.focus());

  function onKey(e: KeyboardEvent) {
    e.stopPropagation();
    if (e.key === "Escape") {
      e.preventDefault();
      onclose();
    }
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events -->
<div
  out:scrimOut
  class="motion-scrim fixed inset-0 z-50 grid place-items-center bg-black/40"
  role="presentation"
  onclick={(e) => {
    if (e.target === e.currentTarget) onclose();
  }}
>
  <div
    out:dialogOut
    class="motion-dialog w-[min(380px,calc(100vw-32px))] rounded-lg border border-line bg-surface p-5 shadow-menu"
    role="dialog"
    aria-modal="true"
    aria-label={title}
    tabindex="-1"
    onkeydown={onKey}
  >
    <h2 class="text-center text-sm font-medium text-fg">{title}</h2>

    <div class="mt-2.5 text-center text-xs leading-relaxed text-muted">
      {#if children}
        {@render children()}
      {:else}
        <p>{body}</p>
      {/if}
    </div>

    <div class="mt-5 flex items-center justify-center gap-2">
      <button
        bind:this={okBtn}
        type="button"
        class={role === "warning"
          ? "h-7 rounded-md px-3.5 text-[12px] text-fg transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
          : "h-7 rounded-md bg-accent px-3.5 text-[12px] font-medium text-fg transition-opacity hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"}
        onclick={onclose}
      >
        OK
      </button>
      {#if role === "warning"}
        <button
          type="button"
          class="h-7 rounded-md bg-accent px-3.5 text-[12px] font-medium text-fg transition-opacity hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
          onclick={() => (onaction ? onaction() : onclose())}
        >
          {actionLabel}
        </button>
      {/if}
    </div>
  </div>
</div>
