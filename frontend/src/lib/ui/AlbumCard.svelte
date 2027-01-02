<script lang="ts">
  import PushPin from "phosphor-svelte/lib/PushPin";
  import ArtistLinks from "./ArtistLinks.svelte";
  import CardPlayButton from "./CardPlayButton.svelte";
  import Cover from "./Cover.svelte";
  import type { Album, ArtistRef } from "../types";
  import { openContextMenu } from "./context-menu.svelte";
  import { sessionState } from "../store";
  import { ensureAlbumCover } from "../library";
  import { whenVisible } from "./visible-once";
  import { isPinned } from "../pins";
  import type { Pin } from "../pins";

  let {
    album,
    variant = "home",
    fluid = false,
    onopen = (_a: Album) => {},
    onplay = (_a: Album) => {},
    onopenArtist,
    onopenYtmArtist,
    isYTM = false,
  }: {
    album: Album;
    variant?: "home" | "library" | "artist";
    fluid?: boolean;
    onopen?: (a: Album) => void;
    onplay?: (a: Album) => void;
    onopenArtist?: (a: Album) => void;
    onopenYtmArtist?: (a: Album, artist?: ArtistRef) => void;
    isYTM?: boolean;
  } = $props();

  const artistHandler = $derived(isYTM ? onopenYtmArtist : onopenArtist);

  const home = $derived(variant === "home");
  const meta = $derived.by(() => {
    if (home) {
      return album.artist;
    }
    if (variant === "artist") {
      return album.year > 0 ? String(album.year) : "";
    }
    if (album.songCount > 0) {
      return `Album · ${album.songCount} ${album.songCount === 1 ? "song" : "songs"}`;
    }
    if (album.year > 0) {
      return String(album.year);
    }

    return album.artist || "Album";
  });

  const pinned = $derived(
    variant === "library" && isPinned(($sessionState.pins ?? []) as Pin[], album.libraryId, "album", album.id),
  );

  // A missing cover is downloaded and recorded server-side once the card
  // scrolls into view.
  let ensuredCoverId = $state("");
  let ensureStartedFor = "";
  let rootEl: HTMLDivElement | undefined = $state();
  $effect(() => {
    const a = album;
    if (ensureStartedFor === a.id || a.coverId) {
      return;
    }
    const el = rootEl;
    if (!el) {
      return;
    }
    ensureStartedFor = a.id;
    ensuredCoverId = "";
    return whenVisible(el, () => {
      if (ensureStartedFor !== a.id) {
        return;
      }
      void ensureAlbumCover(a).then((cid) => {
        if (cid && ensureStartedFor === a.id) {
          ensuredCoverId = cid;
        }
      });
    });
  });

  function menu(e: MouseEvent) {
    openContextMenu(e, {
      kind: "catalogue",
      id: album.id,
      label: album.name || "this album",
      libraryId: album.libraryId,
      album,
    });
  }
</script>

<div bind:this={rootEl} class="group card-tile rounded-xl p-1.5 {fluid ? 'w-full' : 'w-[178px] shrink-0'}">
  <button
    class="frame-zoom relative block {fluid ? 'w-full aspect-square' : 'w-[166px]'} cursor-pointer overflow-hidden rounded-lg"
    style={fluid ? undefined : `height:${home ? 175 : 166}px`}
    aria-label="{album.name} by {album.artist}"
    onclick={() => onopen(album)}
    oncontextmenu={menu}
  >
    <Cover
      id={album.coverId || ensuredCoverId}
      alt=""
      size={fluid ? 240 : 166}
      fill={fluid}
      radius={fluid ? 0 : 8}
    />
    <CardPlayButton onplay={() => onplay(album)} />
  </button>
  <div class="pt-1.5">
    <button
      class="block max-w-full cursor-pointer truncate text-left font-display font-bold leading-tight"
      class:text-[20px]={home}
      class:text-[15px]={!home}
      onclick={() => onopen(album)}
      oncontextmenu={menu}
    >
      {album.name}
    </button>
    {#if meta}
      <p class="flex items-center gap-1 truncate text-muted" class:text-[12px]={home} class:text-[11px]={!home}>
        {#if pinned}
          <PushPin size={12} weight="fill" class="shrink-0 -rotate-[23deg]" aria-hidden="true" />
        {/if}
        {#if isYTM && onopenYtmArtist && meta === album.artist && album.artist}
          <ArtistLinks
            artists={album.artists}
            fallbackText={meta}
            class="min-w-0 truncate"
            onselect={(artist) => onopenYtmArtist(album, artist)}
          />
        {:else if artistHandler && meta === album.artist && album.artist}
          <span
            role="link"
            tabindex="0"
            class="min-w-0 cursor-pointer truncate transition-colors hover:text-fg hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
            onclick={(e) => {
              e.stopPropagation();
              artistHandler(album);
            }}
            onkeydown={(e) => {
              if (e.key === "Enter" || e.key === " ") {
                e.preventDefault();
                e.stopPropagation();
                artistHandler(album);
              }
            }}
          >{meta}</span>
        {:else}
          <span class="min-w-0 truncate">{meta}</span>
        {/if}
      </p>
    {/if}
  </div>
</div>
