<script lang="ts">
  import CaretRight from "phosphor-svelte/lib/CaretRight";
  import CardPlayButton from "./CardPlayButton.svelte";
  import Cover from "./Cover.svelte";
  import { openContextMenu } from "./context-menu.svelte";
  import type { Playlist, SpeedItem, Track } from "../types";

  let {
    item,
    onplayTrack = (_t: Track) => {},
    onopenPlaylist = (_p: Playlist) => {},
  }: {
    item: SpeedItem;
    onplayTrack?: (t: Track) => void;
    onopenPlaylist?: (p: Playlist) => void;
  } = $props();

  const track = $derived(item.track);
  const playlist = $derived(item.playlist);
  const coverId = $derived(track?.coverId || playlist?.coverId || "");
  const src = $derived(item.imageUrl || track?.imageUrl || "");

  function play() {
    if (track) {
      onplayTrack(track);
    } else if (playlist) {
      onopenPlaylist(playlist);
    }
  }

  function openMenu(e: MouseEvent) {
    if (!track) return;
    openContextMenu(e, {
      kind: "track",
      id: track.ref,
      label: track.title || item.title || "this track",
      libraryId: track.libraryId,
      track,
    });
  }
</script>

<div class="group relative aspect-square w-[168px] shrink-0 overflow-hidden rounded-lg bg-surface">
  <button
    type="button"
    class="relative block size-full cursor-pointer text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
    aria-label={item.title}
    title={item.title}
    onclick={play}
    oncontextmenu={openMenu}
  >
    <Cover
      id={coverId}
      src={src}
      alt=""
      size={224}
      fill
      radius={8}
      class="size-full object-cover transition-opacity group-hover:opacity-90"
    />
    <span
      class="pointer-events-none absolute inset-x-0 bottom-0 block bg-gradient-to-t from-black/70 via-black/25 to-transparent px-2.5 pb-2 pt-8"
    >
      <span class="flex items-center gap-0.5 text-[12px] font-semibold leading-tight text-white">
        <span class="min-w-0 truncate">{item.title}</span>
        {#if playlist}
          <CaretRight size="12" weight="bold" class="shrink-0" />
        {/if}
      </span>
    </span>
    <CardPlayButton onplay={play} />
  </button>
</div>
