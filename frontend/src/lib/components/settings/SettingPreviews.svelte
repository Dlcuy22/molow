<script module lang="ts">
  export {
    transitionPreview,
    playPausePreview,
    dockStylePreview,
    backgroundPreview,
    visualizerPreview,
    noLyricsPreview,
  };

  // Waveform heights mirror Mochy-Desktop's transition diagram rhythm, adapted
  // to SVG so Gapless vs Crossfade overlap updates dynamically with duration.
  const WAVE_HEIGHTS = [
    0.28, 0.48, 0.76, 0.62, 0.92, 0.84, 0.54, 0.68, 0.88, 0.58, 0.74, 0.46, 0.66,
    0.66, 0.46, 0.74, 0.58, 0.88, 0.68, 0.54, 0.84, 0.92, 0.62, 0.76, 0.48, 0.28,
  ];
</script>

<script lang="ts">
  import Heart from "phosphor-svelte/lib/Heart";
  import Pause from "phosphor-svelte/lib/Pause";
  import Play from "phosphor-svelte/lib/Play";
  import Repeat from "phosphor-svelte/lib/Repeat";
  import Shuffle from "phosphor-svelte/lib/Shuffle";
  import SkipBack from "phosphor-svelte/lib/SkipBack";
  import SkipForward from "phosphor-svelte/lib/SkipForward";
  import Cover from "../../ui/Cover.svelte";
  import PlayerBackdrop from "../PlayerBackdrop.svelte";
</script>

{#snippet transitionPreview(mode: string, selected: boolean, durationSec: number)}
  {@const isCrossfade = mode === "crossfade"}
  {@const clampedSec = Math.max(1, Math.min(12, durationSec || 1))}
  {@const half = isCrossfade ? Math.round(30 + ((clampedSec - 1) / 11) * 40) : 0}
  {@const x0 = 100 - half}
  {@const x1 = 100 + half}
  {@const c1x = (100 - half / 3).toFixed(1)}
  {@const c2x = (100 + half / 3).toFixed(1)}
  {@const ink = selected ? "var(--color-fg)" : "var(--color-muted)"}
  <svg
    viewBox="0 0 200 52"
    class="h-[52px] w-full"
    aria-hidden="true"
  >
    {#each WAVE_HEIGHTS as h, i (i)}
      {@const bx = 12 + i * 7}
      {@const cx = bx + 1.25}
      {@const edgeFade = i < 3 ? (i + 1) * 0.28 : i > 22 ? (26 - i) * 0.28 : 1}
      {@const u = isCrossfade && cx > x0 && cx < x1 ? (cx - x0) / (x1 - x0) : -1}
      {@const env = u < 0 ? 1 : Math.abs(1 - 2 * (3 * u * u - 2 * u * u * u))}
      {@const barH = env < 0.08 ? 0 : Math.max(2, h * 26 * env)}
      {#if barH > 0}
        <rect
          x={bx}
          y={26 - barH / 2}
          width="2.5"
          height={barH}
          rx="1.25"
          fill={ink}
          fill-opacity={(selected ? 0.85 : 0.45) * edgeFade}
        />
      {/if}
    {/each}
    {#if !isCrossfade}
      <path
        d="M 10 9 H 96 Q 99 9 99 13 V 39 Q 99 43 96 43 H 10"
        fill="none"
        stroke={ink}
        stroke-width="1.25"
        stroke-opacity={selected ? 0.75 : 0.45}
      />
      <line
        x1="100"
        y1="11"
        x2="100"
        y2="41"
        stroke={ink}
        stroke-width="1"
        stroke-opacity={selected ? 0.45 : 0.25}
        stroke-dasharray="2 2"
      />
      <path
        d="M 190 9 H 104 Q 101 9 101 13 V 39 Q 101 43 104 43 H 190"
        fill="none"
        stroke={ink}
        stroke-width="1.25"
        stroke-opacity={selected ? 0.75 : 0.45}
      />
    {:else}
      <path
        d="M 10 9 H {x0} C {c1x} 9, {c2x} 43, {x1} 43 H 190"
        fill="none"
        stroke={ink}
        stroke-width="1.25"
        stroke-opacity={selected ? 0.8 : 0.45}
      />
      <path
        d="M 10 43 H {x0} C {c1x} 43, {c2x} 9, {x1} 9 H 190"
        fill="none"
        stroke={ink}
        stroke-width="1.25"
        stroke-opacity={selected ? 0.8 : 0.45}
      />
    {/if}
  </svg>
{/snippet}

{#snippet playPausePreview(style: string, selected: boolean)}
  <div class="flex h-[68px] items-center justify-center gap-6">
    <SkipBack size="24" weight="fill" class="text-muted/70" aria-hidden="true" />
    {#if style === "default"}
      <span
        class="grid size-12 place-items-center rounded-full transition-colors {selected
          ? 'bg-fg text-bg-dark'
          : 'bg-muted/80 text-bg-dark'}"
        aria-hidden="true"
      >
        <Play size="22" weight="fill" class="-translate-x-[0.75px]" />
      </span>
    {:else}
      <span
        class="grid size-12 place-items-center {selected ? 'text-fg' : 'text-muted'}"
        aria-hidden="true"
      >
        <Play size="30" weight="fill" class="-translate-x-[1.5px]" />
      </span>
    {/if}
    <SkipForward size="24" weight="fill" class="text-muted/70" aria-hidden="true" />
  </div>
{/snippet}

{#snippet dockStylePreview(
  style: string,
  selected: boolean,
  coverId = "stock",
  title = "",
  artist = "",
  progress = 0.58,
  playPauseStyle = "default",
  playing = false,
)}
  {@const isLarge = style === "large"}
  {@const artId = coverId !== "" && coverId !== "stock" ? coverId : ""}
  {@const progressPct = Math.round(Math.min(1, Math.max(0.08, progress)) * 100)}
  {@const simplePlay = playPauseStyle === "simple"}
  <div class="flex h-[74px] w-full items-end justify-center">
    <div
      class="relative flex w-full items-center justify-between gap-2 overflow-hidden bg-bg px-2.5 {isLarge
        ? 'h-[68px]'
        : 'h-[44px]'}"
    >
      <span
        class="pointer-events-none absolute inset-x-0 top-0 bg-line/35 {isLarge ? 'h-[2.5px]' : 'h-[2px]'}"
        aria-hidden="true"
      >
        <span
          class="block h-full {selected ? 'bg-accent' : 'bg-muted/60'}"
          style="width: {progressPct}%"
        ></span>
      </span>
      <div class="flex min-w-0 flex-1 items-center {isLarge ? 'gap-2.5' : 'gap-2'}">
        <Cover
          id={artId}
          size={isLarge ? 42 : 28}
          radius={isLarge ? 6 : 4}
          class="shrink-0 border border-fg/10"
        />
        <div class="min-w-0 flex-1">
          {#if title}
            <p
              class="truncate font-semibold leading-tight {isLarge ? 'text-[11px]' : 'text-[10.5px]'} {selected
                ? 'text-fg'
                : 'text-fg/85'}"
            >
              {title}
            </p>
            {#if artist}
              <p
                class="truncate leading-tight text-muted {isLarge ? 'mt-0.5 text-[9.5px]' : 'text-[8.5px]'}"
              >
                {artist}
              </p>
            {/if}
          {:else}
            <div class="flex flex-col {isLarge ? 'gap-1.5' : 'gap-1'}">
              <span
                class="rounded-full {isLarge ? 'h-2 w-16' : 'h-1.5 w-14'} {selected
                  ? 'bg-fg/80'
                  : 'bg-muted/60'}"
              ></span>
              <span class="rounded-full bg-muted/40 {isLarge ? 'h-1.5 w-10' : 'h-1 w-9'}"></span>
            </div>
          {/if}
        </div>
      </div>
      <div class="flex shrink-0 items-center gap-1">
        <SkipBack size={isLarge ? 10 : 9} weight="fill" class="text-fg/75" aria-hidden="true" />
        {#if simplePlay}
          <span
            class="grid place-items-center {isLarge ? 'size-6' : 'size-5'} {selected
              ? 'text-fg'
              : 'text-muted/90'}"
            aria-hidden="true"
          >
            {#if playing}
              <Pause size={isLarge ? 14 : 12} weight="fill" />
            {:else}
              <Play size={isLarge ? 14 : 12} weight="fill" class="-translate-x-[0.5px]" />
            {/if}
          </span>
        {:else}
          <span
            class="grid place-items-center rounded-full {isLarge ? 'size-6' : 'size-5'} {selected
              ? 'bg-fg text-bg-dark'
              : 'bg-muted/80 text-bg-dark'}"
            aria-hidden="true"
          >
            {#if playing}
              <Pause size={isLarge ? 11 : 9} weight="fill" />
            {:else}
              <Play size={isLarge ? 11 : 9} weight="fill" class="-translate-x-[0.5px]" />
            {/if}
          </span>
        {/if}
        <SkipForward size={isLarge ? 10 : 9} weight="fill" class="text-fg/75" aria-hidden="true" />
      </div>
      <span class="h-1 w-4 shrink-0 rounded-full bg-muted/40" aria-hidden="true"></span>
    </div>
  </div>
{/snippet}

{#snippet backgroundPreview(
  mode: string,
  selected: boolean,
  shaderOn: boolean,
  coverId = "stock",
  stops: string[] = [],
  animateShader = false,
)}
  {@const gradBg =
    stops.length >= 2
      ? `linear-gradient(180deg, ${stops[0]} 11.66%, ${stops[1]} 75.95%)`
      : "linear-gradient(180deg, var(--color-selected) 11.66%, var(--color-bg) 75.95%)"}
  <div
    class="relative flex h-[64px] w-full items-center gap-2.5 overflow-hidden rounded-[6px] px-3"
    style="background: {gradBg};"
  >
    {#if mode === "image" && coverId !== ""}
      <PlayerBackdrop
        src={`/art/bg/${encodeURIComponent(coverId)}`}
        active={animateShader && shaderOn}
        useShader={shaderOn}
        dim={0.85}
      />
      <div
        class="pointer-events-none absolute inset-0"
        style="background: linear-gradient(180deg, rgba(0, 0, 0, 0.18) 0%, rgba(0, 0, 0, 0.62) 100%);"
        aria-hidden="true"
      ></div>
    {/if}
    {#if coverId !== "" && coverId !== "stock"}
      <Cover id={coverId} size={32} radius={4} class="relative z-10 shrink-0 border border-fg/15" />
    {:else}
      <span class="relative z-10 size-8 shrink-0 rounded-[4px] border border-fg/10 bg-surface/80"></span>
    {/if}
    <div class="relative z-10 flex flex-1 flex-col gap-1.5">
      <span class="h-1.5 w-16 rounded-full {selected ? 'bg-fg/90' : 'bg-fg/60'}"></span>
      <span class="h-1 w-10 rounded-full bg-fg/40"></span>
    </div>
  </div>
{/snippet}

{#snippet visualizerPreview(style: string, selected: boolean)}
  {@const barHeights =
    style === "full"
      ? [28, 44, 64, 52, 84, 72, 92, 60, 48, 76, 88, 56, 40, 68, 36]
      : style === "minimal"
        ? [32, 58, 86, 68, 46, 74, 40]
        : []}
  <div class="relative flex h-[52px] w-full flex-col justify-between overflow-hidden rounded-[6px] border border-line/60 bg-bg px-3 py-2">
    <div class="flex items-center gap-2">
      <span class="size-3.5 rounded-[3px] bg-surface"></span>
      <span class="h-1.5 w-12 rounded-full bg-muted/50"></span>
    </div>
    {#if barHeights.length > 0}
      <div class="flex h-5 items-end gap-1 {style === 'minimal' ? 'justify-start' : 'justify-center'}">
        {#each barHeights as h, i (i)}
          <span
            class="w-1.5 rounded-t-[2px] {selected ? 'bg-fg' : 'bg-muted/55'}"
            style="height: {Math.max(20, h)}%"
          ></span>
        {/each}
      </div>
    {:else}
      <div class="flex h-5 items-center justify-center">
        <span class="h-px w-full bg-line/40"></span>
      </div>
    {/if}
  </div>
{/snippet}

{#snippet noLyricsPreview(
  mode: string,
  selected: boolean,
  bgMode: string,
  coverId = "stock",
  stops: string[] = [],
  showQualityPill = false,
  pillLabel = "OPUS 133 Kbps 48 kHz",
)}
  {@const isCenter = mode === "center"}
  {@const artId = coverId !== "" && coverId !== "stock" ? coverId : ""}
  {@const gradBg =
    stops.length >= 2
      ? `linear-gradient(180deg, ${stops[0]} 11.66%, ${stops[1]} 75.95%)`
      : "linear-gradient(180deg, var(--color-selected) 11.66%, var(--color-bg) 75.95%)"}
  <div
    class="relative h-[96px] w-full overflow-hidden rounded-[6px]"
    style="background: {gradBg};"
  >
    {#if bgMode === "image" && coverId !== ""}
      <PlayerBackdrop
        src={`/art/bg/${encodeURIComponent(coverId)}`}
        active={false}
        useShader={false}
        dim={0.85}
      />
      <div
        class="pointer-events-none absolute inset-0"
        style="background: linear-gradient(180deg, rgba(0, 0, 0, 0.18) 0%, rgba(0, 0, 0, 0.62) 100%);"
        aria-hidden="true"
      ></div>
    {/if}
    <div
      class="absolute top-1/2 z-10 flex w-[48px] -translate-x-1/2 -translate-y-1/2 flex-col {isCenter
        ? 'left-1/2'
        : 'left-[25%]'}"
    >
      <Cover
        id={artId}
        size={48}
        radius={4}
        class="shrink-0 border border-fg/12"
      />
      <div class="mt-1 flex items-center justify-between gap-1">
        <div class="flex min-w-0 flex-1 flex-col gap-[2px]">
          <span class="h-[3px] w-7 rounded-full {selected ? 'bg-fg/95' : 'bg-fg/65'}"></span>
          <span class="h-[2px] w-4 rounded-full {selected ? 'bg-fg/60' : 'bg-fg/40'}"></span>
        </div>
        <Heart
          size="6"
          weight="fill"
          class="shrink-0 {selected ? 'text-fg/90' : 'text-fg/55'}"
          aria-hidden="true"
        />
      </div>
      <div class="mt-1 h-[1.5px] w-full overflow-hidden rounded-full bg-fg/20">
        <span class="block h-full w-[22%] rounded-full {selected ? 'bg-fg/95' : 'bg-fg/65'}"></span>
      </div>
      <div
        class="mt-1 flex items-center justify-between px-0.5 {selected
          ? 'text-fg'
          : 'text-fg/65'}"
        aria-hidden="true"
      >
        <Shuffle size="6" weight="bold" class="opacity-45" />
        <SkipBack size="6" weight="fill" />
        <Pause size="7" weight="fill" />
        <SkipForward size="6" weight="fill" />
        <Repeat size="6" weight="bold" class="opacity-45" />
      </div>
      {#if showQualityPill}
        <div class="mt-1 flex h-[5px] items-center justify-center">
          <span
            class="origin-center scale-[0.25] whitespace-nowrap rounded-md bg-fg/10 px-2.5 py-1 text-[11px] font-medium leading-none tabular-nums {selected
              ? 'text-muted'
              : 'text-muted/75'}"
          >
            {pillLabel}
          </span>
        </div>
      {/if}
    </div>
    <div
      class="pointer-events-none absolute bottom-1.5 right-2 z-10 flex items-center gap-1 {selected
        ? 'opacity-60'
        : 'opacity-35'}"
      aria-hidden="true"
    >
      <span class="size-[2.5px] rounded-full bg-fg"></span>
      <span class="size-[2.5px] rounded-full bg-fg"></span>
      <span class="size-[2.5px] rounded-full bg-fg"></span>
      <span class="size-[2.5px] rounded-full bg-fg"></span>
      <span class="size-[2.5px] rounded-full bg-fg"></span>
    </div>
  </div>
{/snippet}
