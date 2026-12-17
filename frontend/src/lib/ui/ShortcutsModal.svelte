<script lang="ts">
  import { onMount } from "svelte";
  import X from "phosphor-svelte/lib/X";
  import { dialogOut, scrimOut } from "../motion";
  import ScrollBar from "./ScrollBar.svelte";

  let {
    isMac = false,
    onclose,
  }: {
    isMac?: boolean;
    onclose: () => void;
  } = $props();

  let closeBtn = $state<HTMLButtonElement | null>(null);
  let scrollEl = $state<HTMLDivElement | null>(null);
  onMount(() => closeBtn?.focus());

  const mod = $derived(isMac ? "⌘" : "Ctrl");

  type KeySegment = { kbd?: string; text?: string };

  const rows: { keys: KeySegment[]; action: KeySegment[] }[] = $derived([
    { keys: [{ kbd: "Space" }], action: [{ text: "Play / Pause" }] },
    {
      keys: [
        { kbd: "n" },
        { text: ", " },
        { kbd: "." },
        { text: ", " },
        { kbd: ">" },
        { text: " (" },
        { kbd: "Shift+." },
        { text: ")" },
      ],
      action: [{ text: "Next track" }],
    },
    {
      keys: [
        { kbd: "," },
        { text: ", " },
        { kbd: "<" },
        { text: " (" },
        { kbd: "Shift+," },
        { text: ")" },
      ],
      action: [{ text: "Previous track" }],
    },
    { keys: [{ kbd: "ArrowRight" }], action: [{ text: "Seek forward 5s" }] },
    { keys: [{ kbd: "ArrowLeft" }], action: [{ text: "Seek back 5s" }] },
    {
      keys: [{ kbd: "s" }, { text: " / " }, { kbd: "S" }],
      action: [{ text: "Toggle shuffle" }],
    },
    {
      keys: [{ kbd: "l" }, { text: " / " }, { kbd: "L" }],
      action: [
        { text: "Cycle repeat (" },
        { kbd: "off" },
        { text: " → " },
        { kbd: "all" },
        { text: " → " },
        { kbd: "one" },
        { text: " → " },
        { kbd: "off" },
        { text: ")" },
      ],
    },
    {
      keys: [
        { kbd: "ArrowUp" },
        { text: ", " },
        { kbd: "0" },
        { text: ", " },
        { kbd: "*" },
      ],
      action: [{ text: "Volume up" }],
    },
    {
      keys: [
        { kbd: "ArrowDown" },
        { text: ", " },
        { kbd: "9" },
        { text: ", " },
        { kbd: "/" },
      ],
      action: [{ text: "Volume down" }],
    },
    {
      keys: [{ kbd: "m" }, { text: " / " }, { kbd: "M" }],
      action: [{ text: "Mute / Unmute" }],
    },
    {
      keys: [{ kbd: "v" }, { text: " / " }, { kbd: "V" }],
      action: [{ text: "Toggle visualizer" }],
    },
    {
      keys: [{ kbd: "q" }, { text: " / " }, { kbd: "Q" }],
      action: [{ text: "Toggle queue" }],
    },
    {
      keys: [{ kbd: "c" }, { text: " / " }, { kbd: "C" }],
      action: [{ text: "Toggle lyrics in Album Player" }],
    },
    {
      keys: [{ kbd: "t" }, { text: " / " }, { kbd: "T" }],
      action: [{ text: "Toggle lyrics translation" }],
    },
    {
      keys: [{ kbd: "a/A" }],
      action: [{ text: "Open / close Album Player" }],
    },
    { keys: [{ kbd: "F11" }], action: [{ text: "Toggle fullscreen" }] },
    {
      keys: [{ kbd: "f" }, { text: " / " }, { kbd: "F" }],
      action: [{ text: "Toggle video fullscreen in Album Player" }],
    },
    {
      keys: [{ kbd: `${mod}+E` }],
      action: [{ text: "Open Equalizer / Effects" }],
    },
    {
      keys: [{ kbd: `${mod}+P` }],
      action: [{ text: "Open / close queue search palette" }],
    },
    {
      keys: [{ kbd: `${mod}+Alt+P` }],
      action: [{ text: "Open queue palette in preview mode" }],
    },
    {
      keys: [{ kbd: `${mod}+Alt+O` }],
      action: [{ text: "Toggle now playing overlay" }],
    },
    {
      keys: [{ kbd: `${mod}+F` }],
      action: [{ text: "Open YouTube Music search palette" }],
    },
    {
      keys: [{ kbd: `${mod}+I` }],
      action: [{ text: "Open / close Settings" }],
    },
    {
      keys: [{ kbd: `${mod}+/` }],
      action: [{ text: "Open / close Shortcuts" }],
    },
  ]);

  function onKeydown(e: KeyboardEvent) {
    e.stopPropagation();
    if (e.key === "Escape") {
      e.preventDefault();
      onclose();
    }
  }

  function onScrimClick(e: MouseEvent) {
    if (e.target === e.currentTarget) {
      onclose();
    }
  }
</script>

{#snippet segments(list: KeySegment[])}
  {#each list as seg, j (j)}
    {#if seg.kbd}
      <kbd
        class="inline-block rounded-[4px] border border-line bg-bg px-1.5 py-0.5 font-mono text-[11px] leading-tight text-fg"
      >
        {seg.kbd}
      </kbd>
    {:else}
      <span>{seg.text}</span>
    {/if}
  {/each}
{/snippet}

<!-- svelte-ignore a11y_click_events_have_key_events -->
<div
  out:scrimOut
  class="motion-scrim fixed inset-0 z-50 grid place-items-center bg-black/50"
  role="presentation"
  onclick={onScrimClick}
>
  <div
    out:dialogOut
    class="motion-dialog flex max-h-[min(80vh,680px)] w-[min(640px,calc(100vw-32px))] flex-col overflow-hidden rounded-lg border border-line bg-surface shadow-menu"
    role="dialog"
    aria-modal="true"
    aria-label="Shortcuts"
    tabindex="-1"
    onkeydown={onKeydown}
  >
    <div class="flex shrink-0 items-center justify-between border-b border-line px-4 py-3">
      <h2 class="text-sm font-medium text-fg">Shortcuts</h2>
      <button
        bind:this={closeBtn}
        type="button"
        class="grid size-7 place-items-center rounded-md text-muted transition-colors hover:bg-hover hover:text-fg"
        aria-label="Close"
        title="Close (Esc)"
        onclick={onclose}
      >
        <X size="15" />
      </button>
    </div>

    <div class="relative flex min-h-0 flex-1 flex-col">
    <div
      id="shortcuts-scroll"
      bind:this={scrollEl}
      class="scroll-none min-h-0 flex-1 overflow-y-auto px-4 py-2"
    >
      <table class="w-full border-collapse text-left text-[13px]">
        <thead>
          <tr class="border-b border-line text-xs font-medium text-muted">
            <th class="w-[42%] py-2.5 pr-4 font-medium">Shortcut</th>
            <th class="py-2.5 font-medium">Action</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-line">
          {#each rows as row, i (i)}
            <tr>
              <td class="py-2.5 pr-4 align-middle text-muted">
                {@render segments(row.keys)}
              </td>
              <td class="py-2.5 align-middle text-fg">
                {@render segments(row.action)}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    <ScrollBar
      target={scrollEl ?? undefined}
      controlsId="shortcuts-scroll"
      label="Shortcuts scroll"
      contentKey={rows.length}
    />
    </div>
  </div>
</div>
