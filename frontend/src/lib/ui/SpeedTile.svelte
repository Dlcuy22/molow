<script lang="ts">
  import CaretRight from "phosphor-svelte/lib/CaretRight";
  import CardPlayButton from "./CardPlayButton.svelte";
  import Cover from "./Cover.svelte";
  import { openContextMenu } from "./context-menu.svelte";
  import type { Album, Playlist, SpeedItem, Track } from "../types";

  let {
    item,
    onplayTrack = (_t: Track) => {},
    onopenPlaylist = (_p: Playlist) => {},
    onopenAlbum = (_a: Album) => {},
    onplayAlbum = (_a: Album) => {},
  }: {
    item: SpeedItem;
    onplayTrack?: (t: Track) => void;
    onopenPlaylist?: (p: Playlist) => void;
    onopenAlbum?: (a: Album) => void;
    onplayAlbum?: (a: Album) => void;
  } = $props();

  const track = $derived(item.track);
  const playlist = $derived(item.playlist);
  const album = $derived(item.album);
  const coverId = $derived(track?.coverId || playlist?.coverId || album?.coverId || "");
  const src = $derived(item.imageUrl || track?.imageUrl || album?.imageUrl || "");
  const isCollection = $derived(Boolean(playlist || album));

  function openOrPlay() {
    if (track) {
      onplayTrack(track);
    } else if (album) {
      onopenAlbum(album);
    } else if (playlist) {
      onopenPlaylist(playlist);
    }
  }

  function playAction() {
    if (track) {
      onplayTrack(track);
    } else if (album) {
      onplayAlbum(album);
    } else if (playlist) {
      onopenPlaylist(playlist);
    }
  }

  function openMenu(e: MouseEvent) {
    if (track) {
      openContextMenu(e, {
        kind: "track",
        id: track.ref,
        label: track.title || item.title || "this track",
        libraryId: track.libraryId,
        track,
      });
      return;
    }
    if (album) {
      openContextMenu(e, {
        kind: "catalogue",
        id: album.id,
        label: album.name || item.title || "this album",
        libraryId: album.libraryId,
        album,
      });
    }
  }
</script>

<div class="group frame-zoom frame-press relative aspect-square w-[168px] shrink-0 overflow-hidden rounded-lg bg-surface">
  <button
    type="button"
    class="relative block size-full cursor-pointer text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
    aria-label={item.title}
    title={item.title}
    onclick={openOrPlay}
    oncontextmenu={openMenu}
  >
    <Cover
      id={coverId}
      src={src}
      alt=""
      size={224}
      fill
      radius={8}
      class="size-full object-cover"
    />
    <span
      class="pointer-events-none absolute inset-x-0 bottom-0 block bg-gradient-to-t from-black/70 via-black/25 to-transparent px-2.5 pb-2 pt-8"
    >
      <span class="flex items-center gap-0.5 text-[12px] font-semibold leading-tight text-white">
        <span class="min-w-0 truncate">{item.title}</span>
        {#if isCollection}
          <CaretRight size="12" weight="bold" class="shrink-0" />
        {/if}
      </span>
    </span>
    <CardPlayButton onplay={playAction} />
  </button>
</div>
