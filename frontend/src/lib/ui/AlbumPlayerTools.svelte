<script module lang="ts">
  export type AlbumPlayerToolId = "lyrics" | "queue" | "translate" | "effects" | "settings";
</script>

<script lang="ts">
  import GearIcon from "phosphor-svelte/lib/GearIcon";
  import Queue from "phosphor-svelte/lib/Queue";
  import TextAlignLeft from "phosphor-svelte/lib/TextAlignLeft";
  import Translate from "phosphor-svelte/lib/Translate";
  import SlidersIcon from "phosphor-svelte/lib/SlidersIcon";
  import { contextMenu, openContextMenu, type MenuItem } from "./context-menu.svelte";
  let {
    lyricsActive = $bindable(false),
    queueActive = $bindable(false),
    translateActive = $bindable(false),
    translateLoading = false,
    visibility = "stay",
    contextMenus,
    onlyricschange = (_active: boolean) => {},
    onqueuechange = (_active: boolean) => {},
    ontranslatechange = (_active: boolean) => {},
    oneffects = () => {},
    onsettings = () => {},
  }: {
    lyricsActive?: boolean;
    queueActive?: boolean;
    translateActive?: boolean;
    translateLoading?: boolean;
    visibility?: "stay" | "hover";
    contextMenus?: Partial<Record<AlbumPlayerToolId, MenuItem[]>>;
    onlyricschange?: (active: boolean) => void;
    onqueuechange?: (active: boolean) => void;
    ontranslatechange?: (active: boolean) => void;
    oneffects?: () => void;
    onsettings?: () => void;
  } = $props();

  const HOVER_HOLD_MS = 2000;
  let toolbarEl = $state<HTMLDivElement | null>(null);
  let revealed = $state(false);
  let hideTimer: ReturnType<typeof setTimeout> | undefined;

  function showTools() {
    if (visibility !== "hover") return;
    clearTimeout(hideTimer);
    hideTimer = undefined;
    revealed = true;
  }

  const menuOpen = $derived(contextMenu.open && contextMenu.target?.kind === "playerTool");

  function scheduleHideTools() {
    if (visibility !== "hover" || menuOpen) return;
    clearTimeout(hideTimer);
    hideTimer = setTimeout(() => {
      hideTimer = undefined;
      revealed = false;
    }, HOVER_HOLD_MS);
  }

  $effect(() => {
    if (visibility !== "hover") {
      clearTimeout(hideTimer);
      hideTimer = undefined;
      revealed = false;
    } else if (menuOpen) {
      clearTimeout(hideTimer);
      hideTimer = undefined;
      revealed = true;
    }
    return () => {
      clearTimeout(hideTimer);
      hideTimer = undefined;
    };
  });

  type ToolEntry = {
    id: AlbumPlayerToolId;
    label: string;
    icon: typeof TextAlignLeft;
    active: boolean | undefined;
    onclick: () => void;
  };

  const tools = $derived<ToolEntry[]>([
    {
      id: "lyrics",
      label: "Lyrics",
      icon: TextAlignLeft,
      active: lyricsActive,
      onclick: () => {
        lyricsActive = !lyricsActive;
        onlyricschange(lyricsActive);
      },
    },
    {
      id: "queue",
      label: "Queue",
      icon: Queue,
      active: queueActive,
      onclick: () => {
        queueActive = !queueActive;
        onqueuechange(queueActive);
      },
    },
    {
      id: "translate",
      label: "Translate lyrics",
      icon: Translate,
      active: translateActive,
      onclick: () => {
        translateActive = !translateActive;
        ontranslatechange(translateActive);
      },
    },
    {
      id: "effects",
      label: "Audio effects",
      icon: SlidersIcon,
      active: undefined,
      onclick: () => oneffects(),
    },
    {
      id: "settings",
      label: "Settings",
      icon: GearIcon,
      active: undefined,
      onclick: () => onsettings(),
    },
  ]);

  function openToolMenu(e: MouseEvent, tool: ToolEntry) {
    const items = contextMenus?.[tool.id];
    if (!items || items.length === 0) {
      return;
    }
    openContextMenu(e, {
      kind: "playerTool",
      id: tool.id,
      label: tool.label,
      libraryId: "",
      items,
      variant: "translucent",
      placement: "above",
      anchorTop: toolbarEl?.getBoundingClientRect().top,
    });
  }
</script>

<div
  class="tools-zone absolute right-0 bottom-0 z-20 pt-[14px] pl-[14px] pr-[13px] pb-[13px] {visibility === 'hover'
    ? 'tools-hover'
    : 'pointer-events-none'}"
  class:tools-revealed={visibility === "hover" && (revealed || menuOpen)}
  role="presentation"
  onpointerenter={showTools}
  onpointermove={() => {
    if (!revealed || hideTimer !== undefined) showTools();
  }}
  onpointerleave={scheduleHideTools}
>
  <div
    bind:this={toolbarEl}
    class="tools-bar grid h-[45px] w-[180px] grid-cols-5 items-center rounded-full bg-surface/30 px-1.5 {visibility === 'hover'
      ? ''
      : 'pointer-events-auto'}"
    role="toolbar"
    aria-label="Player tools"
  >
    {#each tools as tool (tool.id)}
      {@const Icon = tool.icon}
      <button
        type="button"
        class="relative grid h-9 w-full place-items-center rounded-full transition-colors hover:bg-row-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {tool.active
          ? 'text-fg'
          : 'text-fg/80 hover:text-fg'}"
        aria-label={tool.label}
        aria-pressed={tool.active}
        title={tool.label}
        onclick={tool.onclick}
        oncontextmenu={(e) => openToolMenu(e, tool)}
      >
        <Icon
          size={21}
          weight="regular"
          class={tool.id === "translate" && translateLoading ? "animate-pulse" : undefined}
        />
        {#if tool.active}
          <span
            class="pointer-events-none absolute bottom-[3px] left-1/2 size-1 -translate-x-1/2 rounded-full bg-fg"
            aria-hidden="true"
          ></span>
        {/if}
      </button>
    {/each}
  </div>
</div>

<style>
  .tools-bar {
    transition:
      opacity 250ms linear,
      transform 250ms linear;
  }

  .tools-hover .tools-bar {
    opacity: 0;
    transform: translate3d(0, 16px, 0);
    pointer-events: none;
  }

  .tools-hover.tools-revealed .tools-bar,
  :global(html[data-tab-focus]) .tools-hover:focus-within .tools-bar {
    opacity: 1;
    transform: translate3d(0, 0, 0);
    pointer-events: auto;
  }

  @media (prefers-reduced-motion: reduce) {
    .tools-bar {
      transition: none;
    }

    .tools-hover .tools-bar {
      transform: none;
    }
  }
</style>
