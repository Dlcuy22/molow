<script module lang="ts">
  const homeScrollPositions = new Map<string, number>();
</script>

<script lang="ts">
  import { tick } from "svelte";
  import ArrowsClockwise from "phosphor-svelte/lib/ArrowsClockwise";
  import CaretLeft from "phosphor-svelte/lib/CaretLeft";
  import CaretRight from "phosphor-svelte/lib/CaretRight";
  import X from "phosphor-svelte/lib/X";
  import type { Album, Artist, ArtistRef, Playlist, Shelf, Track, YtmVideo } from "../lib/types";
  import { artUrl, resizeRemoteArtUrl } from "../lib/artwork";
  import AlbumCard from "../lib/ui/AlbumCard.svelte";
  import ArtistLinks from "../lib/ui/ArtistLinks.svelte";
  import BigArtistCard from "../lib/ui/BigArtistCard.svelte";
  import CardPlayButton from "../lib/ui/CardPlayButton.svelte";
  import HorizontalShelf from "../lib/ui/HorizontalShelf.svelte";
  import LoadingSpinner from "../lib/ui/LoadingSpinner.svelte";
  import OnboardingBg from "../lib/ui/OnboardingBg.svelte";
  import RetryImg from "../lib/ui/RetryImg.svelte";
  import ScrollBar from "../lib/ui/ScrollBar.svelte";
  import { SmoothScroll } from "../lib/ui/smooth-scroll";
  import PlayButton from "../lib/ui/PlayButton.svelte";
  import SpeedTile from "../lib/ui/SpeedTile.svelte";
  import TrackTile from "../lib/ui/TrackTile.svelte";
  import { computeMostPlayedGrid } from "../lib/ui/most-played-grid";
  import VideoCard from "../lib/ui/VideoCard.svelte";
  import { openContextMenu } from "../lib/ui/context-menu.svelte";
  import { defaultShelfAction, playTracksAction, type ShelfQueueAction } from "../lib/library";
  import CaretDoubleRightIcon from "phosphor-svelte/lib/CaretDoubleRight"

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
    onopenYtmArtist,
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
    onopenYtmArtist?: (a: Album, artist?: ArtistRef) => void;
    onopenTrackArtist?: (t: Track, artist?: ArtistRef) => void;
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
  let loadEverStarted = $state(false);
  let mostPlayedWidth = $state(0);

  const heroShelf = $derived(shelves.find((s) => s.layout === "hero"));
  const heroTrack = $derived(heroShelf?.items[0]);
  const heroTiles = $derived(heroShelf?.items.slice(1) ?? []);
  const otherShelves = $derived(shelves.filter((s) => s.layout !== "hero"));
  const settledHome = $derived(loadEverStarted && !loading);
  const showHomeLoading = $derived(
    hasLibraries && (loading || (!settledHome && shelves.length === 0)),
  );

  $effect(() => {
    if (libraryId !== prevLibraryId) {
      prevLibraryId = libraryId;
      scrollRestored = false;
      bannerDismissed = false;
      loadEverStarted = false;
    }
    if (loading) {
      loadEverStarted = true;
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
        smoothScroll.restore(saved);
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

  const smoothScroll = new SmoothScroll();
  let smoothInnerEl: HTMLDivElement | null = null;

  $effect(() => {
    const el = scrollerEl;
    if (!el) return;
    smoothScroll.attach(el, smoothInnerEl);
    return () => smoothScroll.destroy();
  });

function refsOf(tracks: Track[]): string[] {
    return tracks.map((t) => t.ref).filter((r) => r !== "");
  }

  function runShelfAction(refs: string[], action: ShelfQueueAction) {
    void playTracksAction(refs, action);
  }

  function openAlbumYtmArtist(album: Album, artist?: ArtistRef) {
    onopenYtmArtist?.(album, artist);
  }

  function openAlbumArtist(album: Album) {
    onopenArtist?.({
      id: album.artist,
      libraryId: album.libraryId,
      name: album.artist,
      coverId: "",
      imageUrl: album.imageUrl,
      songCount: album.songCount,
      albumCount: 0,
    });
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

{#snippet freshEmpty()}
  <div class="flex flex-1 flex-col items-center justify-center px-6 py-16 text-center">
    <h2 class="font-display text-[28px] font-bold leading-tight text-fg">Welcome to MoLow</h2>
    <p class="mt-3 max-w-[420px] text-[12px] leading-relaxed ">
     Create a library to store your albums, playlists and tracks from Navidrome/Subsonic, Youtube Music or local folder.
    </p>
    <button
      type="button"
      class="mt-4 flex h-8 items-center gap-1.5 rounded-md bg-fg px-3 text-[12px] font-bold text-bg-dark focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
      onclick={oncreateLibrary}
    >
      Let's GO <CaretDoubleRightIcon size="15" weight="bold" />
    </button>
  </div>
{/snippet}

{#snippet centeredEmpty(text: string, cta: string, onclick: () => void)}
  <div class="flex flex-1 flex-col items-center justify-center px-6 py-16 text-center">
    <p class="max-w-[420px] text-[12px] leading-relaxed text-muted">{text}</p>
    <button
      type="button"
      class="mt-4 h-8 rounded-md bg-fg px-3 text-[12px] font-medium text-bg-dark focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
      onclick={onclick}
    >
      {cta}
    </button>
  </div>
{/snippet}

{#snippet shelfPlayAll(refs: string[])}
  <PlayButton
    label="Play all"
    disabled={refs.length === 0}
    onmain={() => runShelfAction(refs, defaultShelfAction(refs))}
    onnext={() => runShelfAction(refs, "next")}
    onqueue={() => runShelfAction(refs, "queue")}
    onclear={() => runShelfAction(refs, "clear")}
  />
{/snippet}

{#snippet heroCard(track: Track)}
  <div class="w-[400px] shrink-0 @max-[900px]:w-full">
    <button
      type="button"
      class="group frame-zoom frame-press relative block aspect-video w-full cursor-pointer overflow-hidden rounded-xl bg-surface text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus @max-[900px]:h-[160px]"
      aria-label="Play {track.title}"
      onclick={() => onplay(track)}
      oncontextmenu={(e) => openTrackMenu(e, track)}
    >
      <RetryImg
        src={track.imageUrl ? resizeRemoteArtUrl(track.imageUrl, 480) : artUrl(track.coverId, 480)}
        class="absolute inset-0 size-full object-cover"
      />
      <span class="pointer-events-none absolute inset-x-0 top-0 block bg-gradient-to-b from-black/70 to-transparent p-3 pr-14">
        <span class="block truncate font-display text-[18px] font-bold leading-tight text-fg">{track.title}</span>
        {#if onopenTrackArtist && track.ref.startsWith("ytm:") && track.artist}
          <ArtistLinks
            artists={track.artists}
            fallbackText={track.artist}
            class="pointer-events-auto block w-fit max-w-full truncate text-[13px] leading-tight text-fg/80"
            onselect={(artist) => onopenTrackArtist(track, artist)}
          />
        {:else}
          <span class="block truncate text-[13px] leading-tight text-fg/80">{track.artist}</span>
        {/if}
      </span>
      <CardPlayButton onplay={() => onplay(track)} />
    </button>
  </div>
{/snippet}

{#if showHomeLoading}
  <div class="flex h-full items-center justify-center">
    <LoadingSpinner label="Building your homepage ../\/\/\...." />
  </div>
{:else if !hasLibraries}
  <div class="relative flex h-full flex-col overflow-hidden bg-bg-dark">
    <OnboardingBg />
    <div class="relative z-10 flex flex-1 flex-col">
      {@render freshEmpty()}
    </div>
  </div>
{:else}
  <div class="relative h-full" onpointerdown={() => smoothScroll.stop()}>
  <div
    id="home-page-list"
    bind:this={scrollerEl}
    onscroll={saveScroll}
    onpointerdown={() => smoothScroll.stop()}
    ontouchstart={() => smoothScroll.stop()}
    class="scroll-none @container flex h-full flex-col overflow-y-auto px-6 pb-10 pt-6"
  >
  <div bind:this={smoothInnerEl} class="flex min-h-full w-full shrink-0 flex-col">
    {#if shelves.length === 0}
      {@render centeredEmpty(
        "Nothing in this library yet. Import a folder from your computer and its albums, tracks, and playlists will appear here.",
        "Import from computer",
        onadd,
      )}
    {:else}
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

      {#if failed && !bannerDismissed}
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

      {#if heroShelf && heroTrack}
        {#snippet lead()}{@render heroCard(heroTrack)}{/snippet}
        <div class="mt-4">
          <HorizontalShelf title={greeting} rows={5} hideHeader leading={lead} oncontrols={(c) => (heroControls = c)}>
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
              {#each shelf.speedItems as item, idx (item.track?.ref ?? item.album?.id ?? item.playlist?.id ?? `${idx}:${item.title}`)}
                <SpeedTile
                  {item}
                  onplayTrack={onplay}
                  onopenPlaylist={onopenSpeedPlaylist}
                  {onopenAlbum}
                  {onplayAlbum}
                />
              {/each}
            </HorizontalShelf>
          </div>
        {:else if shelf.kind === "tracks" && shelf.items.length > 0}
          {@const isMostPlayed = Boolean(shelf.ranked || shelf.id === "most_played" || shelf.id === "most-played")}
          {@const mostPlayedLayout = isMostPlayed ? computeMostPlayedGrid(shelf.items.length, mostPlayedWidth) : null}
          {@const visibleTracks = mostPlayedLayout ? shelf.items.slice(0, mostPlayedLayout.count) : shelf.items}
          {#snippet act()}{@render shelfPlayAll(refsOf(shelf.items))}{/snippet}
          <div class="home-shelf home-shelf-tracks mt-9">
            <HorizontalShelf
              title={shelf.title}
              rows={mostPlayedLayout ? mostPlayedLayout.rows : 2}
              exactRows={Boolean(mostPlayedLayout)}
              onviewportwidth={isMostPlayed ? (w) => (mostPlayedWidth = w) : undefined}
              headerAction={shelf.playAll ? act : undefined}
            >
              {#each visibleTracks as track, idx (track.ref)}
                <TrackTile
                  {track}
                  fluid
                  rank={shelf.ranked ? idx + 1 : undefined}
                  onplay={onplay}
                  onopenArtist={onopenTrackArtist}
                />
              {/each}
            </HorizontalShelf>
          </div>
        {:else if shelf.kind === "albums" && shelf.albums.length > 0}
          <div class="home-shelf mt-9">
            <HorizontalShelf title={shelf.title}>
              {#each shelf.albums as album (album.id)}
                <AlbumCard {album} variant="home" isYTM={album.id.startsWith("MPRE")} onopen={onopenAlbum} onplay={onplayAlbum} onopenArtist={onopenArtist ? openAlbumArtist : undefined} onopenYtmArtist={onopenYtmArtist ? openAlbumYtmArtist : undefined} />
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
          <div class="home-shelf home-shelf-video mt-9">
            <HorizontalShelf title={shelf.title}>
              {#each shelf.videos as video (video.id)}
                <VideoCard {video} onplay={onplayVideo} isYTM={video.track?.ref.startsWith("ytm:") ?? false} onopenYtmArtist={onopenTrackArtist} />
              {/each}
            </HorizontalShelf>
          </div>
        {/if}
      {/each}
    {/if}
  </div>
  </div>

  <ScrollBar
    target={scrollerEl ?? undefined}
    controlsId="home-page-list"
    label="Home scroll"
    contentKey={`${libraryId}:${loading}:${failed}:${hasLibraries}:${shelves
      .map((s) => s.items.length + s.albums.length + s.artists.length + s.videos.length + s.speedItems.length)
      .join(",")}`}
  />
  </div>
{/if}

