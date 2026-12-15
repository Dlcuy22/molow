<script module lang="ts">
  const homeScrollPositions = new Map<string, number>();
</script>

<script lang="ts">
  import { tick } from "svelte";
  import ArrowsClockwise from "phosphor-svelte/lib/ArrowsClockwise";
  import CaretLeft from "phosphor-svelte/lib/CaretLeft";
  import CaretRight from "phosphor-svelte/lib/CaretRight";
  import X from "phosphor-svelte/lib/X";
  import type { Album, Artist, Playlist, Shelf, Track, YtmVideo } from "../lib/types";
  import AlbumCard from "../lib/ui/AlbumCard.svelte";
  import BigArtistCard from "../lib/ui/BigArtistCard.svelte";
  import CardPlayButton from "../lib/ui/CardPlayButton.svelte";
  import Cover from "../lib/ui/Cover.svelte";
  import HorizontalShelf from "../lib/ui/HorizontalShelf.svelte";
  import LoadingSpinner from "../lib/ui/LoadingSpinner.svelte";
  import OverlayScrollbar from "../lib/ui/OverlayScrollbar.svelte";
  import PlayAllButton from "../lib/ui/PlayAllButton.svelte";
  import SpeedTile from "../lib/ui/SpeedTile.svelte";
  import TrackTile from "../lib/ui/TrackTile.svelte";
  import VideoCard from "../lib/ui/VideoCard.svelte";
  import { openContextMenu } from "../lib/ui/context-menu.svelte";
  import { defaultShelfAction, playTracksAction, type ShelfQueueAction } from "../lib/library";

  let {
    hasLibraries = true,
    shelves = [],
    greeting = "For you this morning",
    loading = false,
    failed = false,
    libraryId = "",
    onplay = (_t: Track) => {},
    onopenAlbum = (_a: Album) => {},
    onplayAlbum = (_a: Album) => {},
    onopenTrackArtist,
    onopenArtist = (_a: Artist) => {},
    onplayVideo = (_v: YtmVideo) => {},
    onopenSpeedPlaylist = (_p: Playlist) => {},
    onretry = () => {},
    onrefresh = () => {},
    onadd = () => {},
    oncreateLibrary = () => {},
  }: {
    hasLibraries?: boolean;
    shelves?: Shelf[];
    greeting?: string;
    loading?: boolean;
    failed?: boolean;
    libraryId?: string;
    onplay?: (t: Track) => void;
    onopenAlbum?: (a: Album) => void;
    onplayAlbum?: (a: Album) => void;
    onopenTrackArtist?: (t: Track) => void;
    onopenArtist?: (a: Artist) => void;
    onplayVideo?: (v: YtmVideo) => void;
    onopenSpeedPlaylist?: (p: Playlist) => void;
    onretry?: () => void;
    onrefresh?: () => void;
    onadd?: () => void;
    oncreateLibrary?: () => void;
  } = $props();

  let scrollerEl = $state<HTMLDivElement | null>(null);
  let bannerDismissed = $state(false);
  let heroControls = $state<{ prev: () => void; next: () => void; canPrev: boolean; canNext: boolean } | null>(null);
  let scrollRestored = $state(false);
  let prevFailed = $state(false);
  let prevLibraryId = $state("");

  const heroShelf = $derived(shelves.find((s) => s.layout === "hero"));
  const heroTrack = $derived(heroShelf?.items[0]);
  const heroTiles = $derived(heroShelf?.items.slice(1) ?? []);
  const otherShelves = $derived(shelves.filter((s) => s.layout !== "hero"));

  $effect(() => {
    if (libraryId !== prevLibraryId) {
      prevLibraryId = libraryId;
      scrollRestored = false;
      bannerDismissed = false;
    }
    if (failed && !prevFailed) {
      bannerDismissed = false;
    }
    prevFailed = failed;
  });

  $effect(() => {
    if (scrollRestored || loading || shelves.length === 0 || !scrollerEl) {
      return;
    }
    const el = scrollerEl;
    const saved = homeScrollPositions.get(libraryId) ?? 0;
    if (saved <= 0) {
      scrollRestored = true;
      return;
    }
    let rafId: number | undefined;
    let cancelled = false;
    let attempts = 0;
    const tryRestore = () => {
      if (cancelled || scrollRestored) {
        return;
      }
      attempts++;
      const maxScroll = Math.max(0, el.scrollHeight - el.clientHeight);
      if (maxScroll >= saved || attempts >= 60) {
        scrollRestored = true;
        stopHomeGlide();
        el.scrollTop = saved;
        return;
      }
      rafId = requestAnimationFrame(tryRestore);
    };
    void tick().then(() => {
      if (!cancelled && !scrollRestored) {
        rafId = requestAnimationFrame(tryRestore);
      }
    });
    return () => {
      cancelled = true;
      if (rafId !== undefined) {
        cancelAnimationFrame(rafId);
      }
    };
  });

  function saveScroll(e: Event) {
    const el = e.currentTarget as HTMLDivElement;
    if (libraryId !== "") {
      homeScrollPositions.set(libraryId, Math.max(0, el.scrollTop));
    }
  }

  // Notched wheels jump natively, so they glide toward an accumulated target instead. Trackpad pixel deltas keep the native direct path.
  let glideTarget = 0;
  let glideCurrent = 0;
  let glideRaf = 0;
  let glideLast = 0;

  function stopHomeGlide() {
    if (glideRaf !== 0) {
      cancelAnimationFrame(glideRaf);
      glideRaf = 0;
    }
    glideLast = 0;
  }

  function stepHomeGlide(now: number) {
    const el = scrollerEl;
    glideRaf = 0;
    if (!el) return;
    const dt = glideLast === 0 ? 1 / 60 : Math.min(0.05, Math.max(0.001, (now - glideLast) / 1000));
    glideLast = now;
    glideCurrent += (glideTarget - glideCurrent) * (1 - Math.exp(-18 * dt));
    if (Math.abs(glideTarget - glideCurrent) < 0.05) {
      glideCurrent = glideTarget;
      el.scrollTop = glideCurrent;
      glideLast = 0;
      return;
    }
    el.scrollTop = glideCurrent;
    glideRaf = requestAnimationFrame(stepHomeGlide);
  }

  function onHomeWheel(e: WheelEvent) {
    const el = scrollerEl;
    if (!el || e.deltaMode === 0) return;
    if (window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) return;
    e.preventDefault();
    if (glideRaf === 0) {
      glideCurrent = el.scrollTop;
      glideTarget = el.scrollTop;
    }
    const unit = e.deltaMode === 1 ? 48 : el.clientHeight;
    const max = Math.max(0, el.scrollHeight - el.clientHeight);
    glideTarget = Math.min(max, Math.max(0, glideTarget + e.deltaY * unit));
    if (glideRaf === 0) {
      glideLast = 0;
      glideRaf = requestAnimationFrame(stepHomeGlide);
    }
  }

  $effect(() => {
    const el = scrollerEl;
    if (!el) return;
    el.addEventListener("wheel", onHomeWheel, { passive: false });
    return () => {
      el.removeEventListener("wheel", onHomeWheel);
      stopHomeGlide();
    };
  });

  function refsOf(tracks: Track[]): string[] {
    return tracks.map((t) => t.ref).filter((r) => r !== "");
  }

  function runShelfAction(refs: string[], action: ShelfQueueAction) {
    void playTracksAction(refs, action);
  }

  function openTrackMenu(e: MouseEvent, track: Track) {
    openContextMenu(e, {
      kind: "track",
      id: track.ref,
      label: track.title || "this track",
      libraryId: track.libraryId,
      track,
    });
  }
</script>

{#snippet shelfPlayAll(refs: string[])}
  <PlayAllButton
    label="Play all"
    disabled={refs.length === 0}
    onmain={() => runShelfAction(refs, defaultShelfAction(refs))}
    onnext={() => runShelfAction(refs, "next")}
    onqueue={() => runShelfAction(refs, "queue")}
    onclear={() => runShelfAction(refs, "clear")}
  />
{/snippet}

{#snippet heroCard(track: Track)}
  <div class="w-[176px] shrink-0 @max-[900px]:w-full">
    <button
      type="button"
      class="group relative block w-full cursor-pointer overflow-hidden rounded-lg bg-surface focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus @max-[900px]:h-[160px]"
      aria-label="Play {track.title}"
      onclick={() => onplay(track)}
      oncontextmenu={(e) => openTrackMenu(e, track)}
    >
      <Cover
        id={track.coverId}
        src={track.imageUrl ?? ""}
        alt=""
        size={224}
        fill
        radius={8}
        class="aspect-square w-full @max-[900px]:absolute @max-[900px]:inset-0 @max-[900px]:size-full @max-[900px]:object-cover"
      />
      <CardPlayButton onplay={() => onplay(track)} />
      <span class="pointer-events-none absolute inset-x-0 bottom-0 block bg-gradient-to-t from-black/70 to-transparent p-3 pr-14">
        <span class="block truncate font-display text-[16px] font-bold leading-tight text-white">{track.title}</span>
        <span class="block truncate text-[12px] leading-tight text-white/80">{track.artist}</span>
      </span>
    </button>
  </div>
{/snippet}

{#if loading && hasLibraries}
  <div class="flex h-full items-center justify-center">
    <LoadingSpinner label="Building your homepage ../\/\/\...." />
  </div>
{:else}
  <div class="relative h-full" onpointerdown={stopHomeGlide}>
  <div
    id="home-page-list"
    bind:this={scrollerEl}
    onscroll={saveScroll}
    onpointerdown={stopHomeGlide}
    ontouchstart={stopHomeGlide}
    class="scroll-none @container flex h-full flex-col overflow-y-auto px-6 pb-10 pt-6"
  >
    <div class="flex items-center justify-between gap-4">
      <h1 class="min-w-0 truncate font-display text-[40px] font-bold leading-none tracking-tight text-fg">{greeting}</h1>
      <div class="flex shrink-0 items-center gap-2">
        <button
          type="button"
          class="grid size-8 shrink-0 cursor-pointer place-items-center rounded-md border border-line/60 bg-surface text-muted transition-colors hover:bg-hover hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
          aria-label="Refresh home"
          title="Refresh home"
          onclick={onrefresh}
        >
          <ArrowsClockwise size="15" weight="bold" />
        </button>
        {#if heroShelf && heroTrack}
          {@render shelfPlayAll(refsOf(heroShelf.items))}
          <button
            type="button"
            class="grid size-8 place-items-center rounded-full border border-line bg-bg text-fg transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:cursor-default disabled:opacity-35 disabled:hover:bg-bg"
            aria-label="Scroll mix left"
            disabled={!heroControls?.canPrev}
            onclick={() => heroControls?.prev()}
          >
            <CaretLeft size="15" weight="bold" />
          </button>
          <button
            type="button"
            class="grid size-8 place-items-center rounded-full border border-line bg-bg text-fg transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:cursor-default disabled:opacity-35 disabled:hover:bg-bg"
            aria-label="Scroll mix right"
            disabled={!heroControls?.canNext}
            onclick={() => heroControls?.next()}
          >
            <CaretRight size="15" weight="bold" />
          </button>
        {/if}
      </div>
    </div>

    {#if failed && !bannerDismissed && shelves.length > 0}
      <div class="mt-4 flex items-center gap-3 rounded-md border border-line bg-surface px-3.5 py-2.5" role="alert">
        <p class="min-w-0 flex-1 text-[12px] text-muted">
          Could not build your YouTube Music homepage. Showing your library instead.
        </p>
        <button
          type="button"
          class="h-7 shrink-0 cursor-pointer rounded-md bg-fg px-3 text-[12px] font-medium text-bg-dark focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
          onclick={onretry}
        >
          Retry
        </button>
        <button
          type="button"
          class="grid size-7 shrink-0 cursor-pointer place-items-center rounded-md text-muted transition-colors hover:bg-hover hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
          aria-label="Dismiss"
          onclick={() => (bannerDismissed = true)}
        >
          <X size="14" weight="bold" />
        </button>
      </div>
    {/if}

    {#if !hasLibraries}
      <div class="mt-10 max-w-[420px]">
        <p class="text-[12px] leading-relaxed text-muted">
          No libraries yet. Create a library to store your albums, folders with songs, or YouTube Music playlists.
        </p>
        <button
          type="button"
          class="mt-4 h-8 rounded-md bg-fg px-3 text-[12px] font-medium text-bg-dark focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
          onclick={oncreateLibrary}
        >
          Create a library
        </button>
      </div>
    {:else if shelves.length === 0}
      <div class="mt-10 max-w-[420px]">
        <p class="text-[12px] leading-relaxed text-muted">
          Nothing in this library yet. Import a folder from your computer and its albums, tracks, and playlists will appear here.
        </p>
        <button
          type="button"
          class="mt-4 h-8 rounded-md bg-fg px-3 text-[12px] font-medium text-bg-dark focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
          onclick={onadd}
        >
          Import from computer
        </button>
      </div>
    {:else}
      {#if heroShelf && heroTrack}
        {#snippet lead()}{@render heroCard(heroTrack)}{/snippet}
        <div class="home-shelf mt-4">
          <HorizontalShelf title={greeting} rows={4} hideHeader leading={lead} oncontrols={(c) => (heroControls = c)}>
            {#each heroTiles as track (track.ref)}
              <TrackTile {track} fluid onplay={onplay} onopenArtist={onopenTrackArtist} />
            {/each}
          </HorizontalShelf>
        </div>
      {/if}

      {#each otherShelves as shelf (shelf.id)}
        {#if shelf.layout === "speeddial" && shelf.speedItems.length > 0}
          {#snippet act()}{@render shelfPlayAll(refsOf(shelf.items))}{/snippet}
          <div class="home-shelf home-shelf-speed mt-9">
            <HorizontalShelf title={shelf.title} rows={2} squareTiles headerAction={shelf.playAll ? act : undefined}>
              {#each shelf.speedItems as item (item.track?.ref ?? item.playlist?.id ?? item.title)}
                <SpeedTile {item} onplayTrack={onplay} onopenPlaylist={onopenSpeedPlaylist} />
              {/each}
            </HorizontalShelf>
          </div>
        {:else if shelf.kind === "tracks" && shelf.items.length > 0}
          {#snippet act()}{@render shelfPlayAll(refsOf(shelf.items))}{/snippet}
          <div class="home-shelf home-shelf-tracks mt-9">
            <HorizontalShelf title={shelf.title} rows={2} headerAction={shelf.playAll ? act : undefined}>
              {#each shelf.items as track (track.ref)}
                <TrackTile {track} fluid onplay={onplay} onopenArtist={onopenTrackArtist} />
              {/each}
            </HorizontalShelf>
          </div>
        {:else if shelf.kind === "albums" && shelf.albums.length > 0}
          <div class="home-shelf mt-9">
            <HorizontalShelf title={shelf.title}>
              {#each shelf.albums as album (album.id)}
                <AlbumCard {album} variant="home" onopen={onopenAlbum} onplay={onplayAlbum} />
              {/each}
            </HorizontalShelf>
          </div>
        {:else if shelf.kind === "artists" && shelf.artists.length > 0}
          <div class="home-shelf mt-9">
            <HorizontalShelf title={shelf.title}>
              {#each shelf.artists as artist (artist.id)}
                <BigArtistCard {artist} onopen={onopenArtist} />
              {/each}
            </HorizontalShelf>
          </div>
        {:else if shelf.kind === "videos" && shelf.videos.length > 0}
          <div class="home-shelf mt-9">
            <HorizontalShelf title={shelf.title}>
              {#each shelf.videos as video (video.id)}
                <VideoCard {video} onplay={onplayVideo} />
              {/each}
            </HorizontalShelf>
          </div>
        {/if}
      {/each}
    {/if}
  </div>

  <OverlayScrollbar
    target={scrollerEl ?? undefined}
    controlsId="home-page-list"
    label="Home scroll"
    contentKey={`${libraryId}:${loading}:${failed}:${hasLibraries}:${shelves
      .map((s) => s.items.length + s.albums.length + s.artists.length + s.videos.length + s.speedItems.length)
      .join(",")}`}
  />
  </div>
{/if}
