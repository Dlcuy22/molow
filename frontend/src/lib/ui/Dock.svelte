<script lang="ts">
  import ArrowsOutSimpleIcon from "phosphor-svelte/lib/ArrowsOutSimpleIcon";
  import CaretUp from "phosphor-svelte/lib/CaretUp";
  import Heart from "phosphor-svelte/lib/Heart";
  import Queue from "phosphor-svelte/lib/Queue";
  import SkipBack from "phosphor-svelte/lib/SkipBack";
  import SkipForward from "phosphor-svelte/lib/SkipForward";
  import Pause from "phosphor-svelte/lib/Pause";
  import PictureInPicture from "phosphor-svelte/lib/PictureInPicture";
  import Play from "phosphor-svelte/lib/Play";
  import SpeakerHigh from "phosphor-svelte/lib/SpeakerHigh";
  import SpeakerSlash from "phosphor-svelte/lib/SpeakerSlash";
  import TextAlignLeft from "phosphor-svelte/lib/TextAlignLeft";
  import type { Snapshot } from "../../../bindings/github.com/dlcuy22/molow/backend/models";
  import { appSettings, commands, simpleUISupported as simpleUISupportedStore } from "../store";
  import { muted, toggleMute, volumeBy } from "../volume";
  import { formatDownloadProgress, formatTime, isActive } from "../format";
  import { cycleRepeatMode, repeatLabel, showRepeatToast } from "../repeat";
import { showShuffleToast } from "../shuffle";
  import Cover from "./Cover.svelte";
  import LoadingSpinner from "./LoadingSpinner.svelte";
  import Marquee from "./Marquee.svelte";
  import RepeatIcon from "./RepeatIcon.svelte";
  import SeekBar from "./SeekBar.svelte";
  import ShuffleIcon from "./ShuffleIcon.svelte";

  let {
    snap,
    mode = "docked",
    queueOpen = false,
    liked = false,
    playStyle = "default",
    simpleUISupported,
    onexpand = () => {},
    onqueue = () => {},
    onlyrics = () => {},
    onlike = () => {},
    onopenArtist,
  }: {
    snap: Snapshot;
    mode?: "docked" | "top" | "floating";
    queueOpen?: boolean;
    liked?: boolean;
    playStyle?: "default" | "simple";
    simpleUISupported?: boolean;
    onexpand?: () => void;
    onqueue?: () => void;
    onlyrics?: () => void;
    onlike?: () => void;
    onopenArtist?: (path: string, artist: string, artistId: string) => void;
  } = $props();

  const floating = $derived(mode === "floating");
  const simplePlay = $derived(playStyle === "simple");
  const showSimpleUI = $derived(simpleUISupported ?? $simpleUISupportedStore);
  const queue = $derived(snap.queue ?? []);
  const live = $derived(isActive(snap.state));
  const duration = $derived(snap.duration > 0 ? snap.duration : 0);

  function onVolume(e: Event) {
    volumeBy(Number((e.currentTarget as HTMLInputElement).value) / 100 - snap.volume);
  }

  const volume = $derived(Math.round(snap.volume * 100));
  const seekLoading = $derived(Boolean(snap.seekLoading));
  const retrying = $derived(Boolean(snap.retrying));
  const activePosition = $derived(
    seekLoading && snap.seekTargetMs >= 0 ? snap.seekTargetMs : snap.position,
  );
  const remaining = $derived(duration > 0 ? Math.max(0, duration - activePosition) : 0);
  const downloadProgress = $derived(
    seekLoading
      ? formatDownloadProgress(
          snap.streamDownloadedBytes ?? 0,
          snap.streamTotalBytes ?? 0,
          $appSettings.stream?.downloadSizeUnit,
        )
      : "",
  );

  let heldCoverId = $state("");
  $effect.pre(() => {
    if (snap.coverId !== "") {
      heldCoverId = snap.coverId;
      return;
    }
    if (snap.path === "" || snap.title !== "") {
      heldCoverId = "";
    }
  });
</script>

{#snippet transport()}
  <div class="flex w-[223px] items-center justify-between">
    <button
      class="dock-btn dock-chip -m-[4.5px] grid size-7 place-items-center rounded-md text-fg transition-[color,opacity,background-color] hover:opacity-100 disabled:text-disabled disabled:opacity-100"
      class:opacity-50={!snap.shuffled}
      disabled={queue.length === 0}
      aria-label={snap.shuffled ? "Shuffle on" : "Shuffle off"}
      aria-pressed={snap.shuffled}
      title={snap.shuffled ? "Shuffle on" : "Shuffle off"}
      onclick={() => {
        const next = !snap.shuffled;
        commands.shuffle(next);
        showShuffleToast(next);
      }}
    >
      <ShuffleIcon active={snap.shuffled} size="19" />
    </button>
    <button
      class="dock-btn -m-[5px] grid size-8 place-items-center text-fg transition-colors hover:text-muted disabled:text-disabled"
      disabled={queue.length === 0}
      aria-label="Previous track"
      onclick={() => commands.prev()}
    >
      <SkipBack size="22" weight="fill" />
    </button>
    <div
      class={simplePlay
        ? "relative -m-[4px] grid size-10 place-items-center"
        : "relative grid size-[38px] place-items-center"}
    >
      {#if seekLoading}
        <div
          class="grid size-full place-items-center text-fg"
          role="status"
          aria-live="polite"
          aria-label="Buffering seek target"
        >
          <LoadingSpinner inline size={simplePlay ? 22 : 20} />
        </div>
        {#if !floating && downloadProgress}
          <span
            class="pointer-events-none absolute left-1/2 top-full mt-1 -translate-x-1/2 whitespace-nowrap text-[10px] leading-none tabular-nums text-muted"
          >
            {downloadProgress}
          </span>
        {/if}
      {:else if retrying}
        <div
          class="grid size-full place-items-center text-fg"
          role="status"
          aria-live="polite"
          aria-label="Retrying connection"
        >
          <LoadingSpinner inline size={simplePlay ? 22 : 20} />
        </div>
      {:else}
        <button
          class={simplePlay
            ? "dock-btn dock-chip grid size-10 place-items-center rounded-md text-fg transition-colors disabled:text-disabled"
            : "dock-play grid size-[38px] place-items-center rounded-full bg-fg text-bg-dark disabled:bg-disabled"}
          disabled={queue.length === 0}
          aria-label={snap.state === "playing" ? "Pause" : "Play"}
          onclick={() => commands.togglePause()}
        >
          {#if snap.state === "playing"}
            <Pause size={simplePlay ? 32 : 17} weight="fill" />
          {:else}
            <Play
              size={simplePlay ? 32 : 17}
              weight="fill"
              class={simplePlay ? "-translate-x-[1.5px]" : "-translate-x-[0.5px]"}
            />
          {/if}
        </button>
      {/if}
    </div>
    <button
      class="dock-btn -m-[5px] grid size-8 place-items-center text-fg transition-colors hover:text-muted disabled:text-disabled"
      disabled={queue.length === 0}
      aria-label="Next track"
      onclick={() => commands.next()}
    >
      <SkipForward size="22" weight="fill" />
    </button>
    <button
      class="dock-btn dock-chip -m-[4.5px] grid size-7 place-items-center rounded-md text-fg transition-[color,opacity,background-color] hover:opacity-100"
      class:opacity-50={snap.repeat === "off"}
      aria-label={repeatLabel(snap.repeat)}
      aria-pressed={snap.repeat !== "off"}
      title={repeatLabel(snap.repeat)}
      onclick={() => {
        const next = cycleRepeatMode(snap.repeat);
        commands.setRepeat(next);
        showRepeatToast(next);
      }}
    >
      <RepeatIcon mode={snap.repeat} size="19" />
    </button>
  </div>
{/snippet}

<!--
  Dock: the persistent bar. Docked, the progress is the top edge (or the bottom
  edge when the dock sits above the content); floating, there is room for the
  bar under the transport with both times. Every control is a foreground glyph
  except the default play-pause, which is the inverted disc; the Simple style
  swaps it for the album player's bare 32 px glyph.
-->
<div
  class="group relative h-[95px] w-full bg-bg text-fg"
  class:rounded-[16px]={floating}
  class:shadow-float={floating}
  class:border={floating}
  class:border-line={floating}
>
  {#if mode !== "floating"}
    <SeekBar
      variant="edge"
      side={mode === "top" ? "bottom" : "top"}
      position={snap.position}
      {duration}
      {seekLoading}
      seekTarget={seekLoading ? snap.seekTargetMs : null}
      onseek={(ms) => commands.seek(ms)}
    />
  {/if}

  <!-- Left: art, identity, like. It is bounded on the right by the transport's
       own edge, so a long title marquees instead of running under the controls. -->
  <div
    class="absolute left-0 top-1/2 flex min-w-0 -translate-y-1/2 items-center gap-3 pl-2"
    style="right: calc(50% + 120px)"
  >
    <button
      type="button"
      class="group/cover relative size-[68px] shrink-0 overflow-hidden rounded-[8px] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
      aria-label="Open the full player"
      title="Open the full player"
      onclick={onexpand}
    >
      <Cover id={heldCoverId} alt="" size={68} radius={8} class="shrink-0" />
      <span
        class="pointer-events-none absolute inset-0 grid place-items-center bg-black/55 opacity-0 transition-opacity duration-200 ease-out group-hover/cover:opacity-100 group-focus-visible/cover:opacity-100 motion-reduce:transition-none"
        aria-hidden="true"
      >
        <ArrowsOutSimpleIcon size="22" class="text-white" />
      </span>
    </button>
    <div class="flex min-w-0 flex-1 flex-col gap-[2px]">
      <Marquee
        text={snap.title || "Nothing playing"}
        selectable={snap.title !== ""}
        class="font-display text-[15px] font-bold leading-none"
      />
      {#if onopenArtist && snap.path.startsWith("ytm:") && snap.artist}
        <button
          type="button"
          class="w-fit max-w-full cursor-pointer truncate rounded-sm text-left text-[11px] text-muted transition-colors hover:text-fg hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
          onclick={() => onopenArtist(snap.path, snap.artist, snap.artistId)}
        >
          {snap.artist}
        </button>
      {:else}
        <span class="truncate text-[11px] text-muted">{snap.artist}</span>
      {/if}
    </div>
    <button
      type="button"
      class="dock-btn grid size-8 shrink-0 place-items-center rounded-md text-fg transition-colors hover:bg-hover disabled:text-disabled"
      disabled={snap.path === ""}
      aria-label={liked ? "Unlike" : "Like"}
      title={liked ? "Unlike" : "Like"}
      aria-pressed={liked}
      onclick={onlike}
    >
      <Heart size="19" weight={liked ? "fill" : "regular"} />
    </button>
  </div>

  <!-- Centre: the transport itself sits on the window's centre line. The
       duration is a separate element 24 px past its right edge, so including
       it does not pull the controls off centre. -->
  <div class="absolute left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2">
    {#if floating}
      <div class="flex flex-col items-center gap-2">
        {@render transport()}
        {#if seekLoading && downloadProgress}
          <span class="text-[10px] leading-none tabular-nums text-muted">
            {downloadProgress}
          </span>
        {/if}
        <div class="w-[400px]">
          <SeekBar
            position={snap.position}
            {duration}
            {seekLoading}
            seekTarget={seekLoading ? snap.seekTargetMs : null}
            onseek={(ms) => commands.seek(ms)}
          />
        </div>
        <div class="flex w-[400px] justify-between text-[10px] tabular-nums text-muted">
          <span>{formatTime(activePosition)}</span>
          <span>{formatTime(remaining)}</span>
        </div>
      </div>
    {:else}
      {@render transport()}
    {/if}
  </div>

  {#if !floating}
    <span
      class="dock-duration absolute top-1/2 -translate-y-1/2 text-[11px] tabular-nums text-muted"
      style="left: calc(50% + 136px)"
    >
      {formatTime(activePosition)} / {formatTime(duration)}
    </span>
  {/if}

  <!-- Right: lyrics, queue, simple UI, volume. The queue toggle keeps its pill while the
       panel is open, so the dock always says which panel is up. -->
  <div
    class="absolute right-0 top-1/2 flex -translate-y-1/2 items-center justify-end gap-[clamp(10px,1.5vw,21px)] pr-[55px] {floating
      ? 'opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100'
      : ''}"
  >
    <button
      class="dock-btn dock-chip -m-[5px] grid size-7 place-items-center rounded-md text-muted transition-colors hover:text-fg"
      aria-label="Lyrics"
      title="Lyrics"
      onclick={onlyrics}
    >
      <TextAlignLeft size="18" />
    </button>

    <div class="relative grid size-7 place-items-center" data-queue>
      {#if queueOpen}
        <span class="pointer-events-none absolute inset-0 rounded-lg bg-[#d9d9d9] opacity-30" aria-hidden="true"></span>
      {/if}
      <button
        class="dock-btn dock-chip relative grid size-7 place-items-center rounded-md text-muted transition-colors hover:text-fg"
        class:text-fg={queueOpen}
        class:text-muted={!queueOpen}
        aria-label="Queue"
        aria-pressed={queueOpen}
        title="Queue"
        onclick={onqueue}
      >
        <Queue size="18" />
      </button>
    </div>

    {#if showSimpleUI}
      <button
        class="dock-btn dock-chip -m-[5px] grid size-7 place-items-center rounded-md text-muted transition-colors hover:text-fg"
        aria-label="Open Simple UI"
        title="Open Simple UI"
        onclick={() => void commands.openSimpleUI()}
      >
        <PictureInPicture size="18" />
      </button>
    {/if}

    <div class="flex items-center gap-1.5">
      <button
        class="dock-btn -m-[5px] grid size-7 place-items-center text-muted transition-colors hover:text-fg"
        aria-label={$muted ? "Unmute" : "Mute"}
        onclick={toggleMute}
      >
        {#if volume === 0 || $muted}
          <SpeakerSlash size="18" />
        {:else}
          <SpeakerHigh size="18" />
        {/if}
      </button>
      <div class="volume relative flex h-[18px] w-[60px] items-center">
        <div class="absolute inset-x-0 top-1/2 h-1 -translate-y-1/2 rounded-full bg-track"></div>
        <div
          class="absolute left-0 top-1/2 h-1 -translate-y-1/2 rounded-full bg-accent"
          style="width: {volume}%"
        ></div>
        <div class="pointer-events-none absolute inset-x-[4px] top-1/2 h-0">
          <span
            class="volume-thumb absolute top-0 size-2 -translate-x-1/2 -translate-y-1/2 rounded-full bg-accent"
            style="left: {volume}%"
          ></span>
        </div>
        <input
          class="absolute inset-0 h-full w-full cursor-pointer appearance-none bg-transparent opacity-0"
          type="range"
          min="0"
          max="100"
          step="1"
          value={volume}
          aria-label="Volume"
          oninput={onVolume}
        />
      </div>
    </div>
  </div>

  <button
    class="dock-btn dock-chip absolute right-[13px] top-1/2 grid size-7 -translate-y-1/2 place-items-center rounded-md text-muted transition-colors hover:text-fg"
    aria-label="Open the full player"
    title="Open the full player"
    onclick={onexpand}
  >
    <CaretUp size="18" />
  </button>
</div>
