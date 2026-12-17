<script lang="ts">
  import FilmStrip from "phosphor-svelte/lib/FilmStrip";
  import CardPlayButton from "./CardPlayButton.svelte";
  import { openContextMenu } from "./context-menu.svelte";
  import { artUrl, resizeRemoteArtUrl } from "../artwork";
  import { formatTime } from "../format";
  import type { Track, YtmVideo } from "../types";

  let {
    video,
    onplay = (_v: YtmVideo) => {},
    onopenArtist,
    onopenYtmArtist,
    isYTM = false,
  }: {
    video: YtmVideo;
    onplay?: (v: YtmVideo) => void;
    onopenArtist?: (t: Track) => void;
    onopenYtmArtist?: (t: Track) => void;
    isYTM?: boolean;
  } = $props();

  const artistHandler = $derived(isYTM ? (onopenYtmArtist ?? onopenArtist) : onopenArtist);

  const src = $derived(
    video.thumbnailUrl
      ? resizeRemoteArtUrl(video.thumbnailUrl, 240)
      : artUrl(video.coverId ?? "", 240),
  );
  const meta = $derived.by(() => {
    const parts: string[] = [];
    if (video.subtitle) {
      parts.push(video.subtitle);
    }
    if (video.durationMs && video.durationMs > 0) {
      parts.push(formatTime(video.durationMs));
    }

    return parts.join(" · ");
  });

  const artistName = $derived(video.track?.artist || video.subtitle || "");
  const artistClickable = $derived(
    Boolean(artistHandler && video.track?.ref.startsWith("ytm:") && artistName),
  );

  let failed = $state(false);
  $effect(() => {
    void src;
    failed = false;
  });

  function openMenu(e: MouseEvent) {
    const track = video.track;
    if (!track) return;
    openContextMenu(e, {
      kind: "track",
      id: track.ref,
      label: track.title || video.title || "this track",
      libraryId: track.libraryId,
      track,
    });
  }
</script>

<div class="group card-tile w-[252px] shrink-0 rounded-xl p-1.5">
  <button
    type="button"
    class="frame-zoom relative block aspect-video w-[240px] cursor-pointer overflow-hidden rounded-lg bg-surface focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
    aria-label="Play {video.title}"
    onclick={() => onplay(video)}
    oncontextmenu={openMenu}
  >
    {#if src && !failed}
      <img
        {src}
        alt=""
        loading="lazy"
        decoding="async"
        draggable="false"
        class="size-full object-cover"
        onerror={() => {
          failed = true;
        }}
      />
    {:else}
      <span class="grid size-full place-items-center text-muted" aria-hidden="true">
        <FilmStrip size="36" />
      </span>
    {/if}
    <CardPlayButton onplay={() => onplay(video)} label="Play {video.title}" />
  </button>

  <div class="pt-1.5">
    <button
      type="button"
      class="block max-w-full cursor-pointer truncate text-left font-display text-[15px] font-bold leading-tight text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
      onclick={() => onplay(video)}
      oncontextmenu={openMenu}
    >
      {video.title}
    </button>
    {#if artistClickable && video.track}
      <p class="mt-0.5 flex items-center gap-1 truncate text-[11px] tabular-nums text-muted">
        <span
          role="link"
          tabindex="0"
          class="min-w-0 cursor-pointer truncate transition-colors hover:text-fg hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
          onclick={(e) => {
            e.stopPropagation();
            artistHandler?.(video.track!);
          }}
          onkeydown={(e) => {
            if (e.key === "Enter" || e.key === " ") {
              e.preventDefault();
              e.stopPropagation();
              artistHandler?.(video.track!);
            }
          }}
        >{artistName}</span>
        {#if video.durationMs && video.durationMs > 0}
          <span class="shrink-0">· {formatTime(video.durationMs)}</span>
        {/if}
      </p>
    {:else if meta !== ""}
      <p class="mt-0.5 truncate text-[11px] tabular-nums text-muted">
        {meta}
      </p>
    {/if}
  </div>
</div>
