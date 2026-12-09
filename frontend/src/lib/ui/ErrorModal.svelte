<script module lang="ts">
  export const IP_FLAG_ERROR_BODY =
    "Your IP address has been flagged by YouTube's bot check. Restart your modem or switch networks to get a fresh IP, then try again.";

  export function isBotCheckError(err: string): boolean {
    return err.includes("LOGIN_REQUIRED") || err.toLowerCase().includes("not a bot");
  }
</script>

<script lang="ts">
  import { onMount } from "svelte";
  import X from "phosphor-svelte/lib/X";
  import { dialogOut, scrimOut } from "../motion";

  let {
    title = "Error",
    body = IP_FLAG_ERROR_BODY,
    onclose,
  }: {
    title?: string;
    body?: string;
    onclose: () => void;
  } = $props();

  let closeBtn = $state<HTMLButtonElement | null>(null);
  onMount(() => closeBtn?.focus());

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
    class="motion-dialog w-[min(380px,calc(100vw-32px))] rounded-lg border border-line bg-surface p-4 shadow-menu"
    role="dialog"
    aria-modal="true"
    aria-label={title}
    tabindex="-1"
    onkeydown={onKey}
  >
    <div class="flex items-center justify-between gap-2">
      <h2 class="text-sm font-medium text-fg">{title}</h2>
      <button
        type="button"
        class="grid size-7 place-items-center rounded-md text-muted transition-colors hover:bg-hover hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
        aria-label="Close"
        onclick={onclose}
      >
        <X size="15" />
      </button>
    </div>
    <p class="mt-2 text-xs leading-relaxed text-danger">{body}</p>
    <div class="mt-4 flex justify-end">
      <button
        bind:this={closeBtn}
        type="button"
        class="h-7 rounded-md bg-accent px-3 text-[12px] font-medium text-fg transition-opacity hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
        onclick={onclose}
      >
        OK
      </button>
    </div>
  </div>
</div>
