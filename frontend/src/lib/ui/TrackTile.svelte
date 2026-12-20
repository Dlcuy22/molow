<script lang="ts">
  import Cover from "./Cover.svelte";
  import type { Track } from "../types";
  import { openContextMenu } from "./context-menu.svelte";

  let {
    track,
    fluid = false,
    rank,
    onplay = (_t: Track) => {},
    onopenArtist,
  }: {
    track: Track;
    fluid?: boolean;
    rank?: number;
    onplay?: (t: Track) => void;
    onopenArtist?: (t: Track) => void;
  } = $props();

  function menu(e: MouseEvent) {
    openContextMenu(e, {
      kind: "track",
      id: track.ref,
      label: track.title || "this track",
      libraryId: track.libraryId,
      track,
    });
  }
</script>

<button
  class="flex h-[44px] cursor-pointer overflow-hidden {fluid ? 'w-full' : 'w-[170px] shrink-0'} items-center gap-2.5 rounded-lg pl-1.5 pr-2 text-left transition-[background-color,scale] duration-200 ease-out hover:bg-row-hover focus-visible:bg-row-hover active:scale-[0.98] motion-reduce:transition-none motion-reduce:active:scale-100"
  onclick={() => onplay(track)}
  oncontextmenu={menu}
>
  {#if rank !== undefined}
    <span
      class="w-4 shrink-0 text-right text-[11px] font-semibold tabular-nums {rank <= 3 ? 'text-fg' : 'text-muted'}"
    >
      {rank}
    </span>
  {/if}
  <Cover id={track.coverId} src={track.imageUrl ?? ""} size={40} radius={4} class="shrink-0" />
  <span class="flex min-w-0 flex-col gap-[3px]">
    <span class="truncate font-display text-[12px] font-bold leading-none">{track.title}</span>
    {#if onopenArtist && track.ref.startsWith("ytm:") && track.artist}
      <span
        role="link"
        tabindex="0"
        class="w-fit max-w-full cursor-pointer truncate text-[10px] leading-none text-muted transition-colors hover:text-fg hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
        onclick={(e) => {
          e.stopPropagation();
          onopenArtist(track);
        }}
        onkeydown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            e.stopPropagation();
            onopenArtist(track);
          }
        }}
      >
        {track.artist}
      </span>
    {:else}
      <span class="truncate text-[10px] leading-none text-muted">{track.artist}</span>
    {/if}
  </span>
</button>
