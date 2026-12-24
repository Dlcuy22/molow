<script lang="ts">
  import Cover from "../../ui/Cover.svelte";

  // Compact monitor-corner preview matching internal/overlay's HUD layout and
  // card colour (#14161A at the configured opacity).
  const EQ_HEIGHTS = [52, 78, 96, 70, 56, 84];

  let {
    enabled,
    opacity,
    coverId = "",
    path = "",
    title = "",
    artist = "",
    nextCoverId = "",
    nextPath = "",
    nextTitle = "",
    nextArtist = "",
  }: {
    enabled: boolean;
    opacity: number;
    coverId?: string;
    path?: string;
    title?: string;
    artist?: string;
    nextCoverId?: string;
    nextPath?: string;
    nextTitle?: string;
    nextArtist?: string;
  } = $props();

  const clampedOpacity = $derived(Math.max(0, Math.min(100, opacity)) / 100);
  const artId = $derived(coverId !== "" && coverId !== "stock" ? coverId : "");
  const nextArtId = $derived(nextCoverId !== "" && nextCoverId !== "stock" ? nextCoverId : "");
  const mainTitle = $derived(title || "Now Playing");
  const mainArtist = $derived(artist || (title ? "" : "Current track"));
  const upNextTitle = $derived(nextTitle || "Next track preview");
  const upNextArtist = $derived(nextArtist || (nextTitle ? "" : "Up next"));
  const showNextRow = $derived(title === "" || nextTitle !== "" || nextArtist !== "");
</script>

<div
  class="px-4 pb-3.5 pt-1 transition-opacity"
  class:opacity-45={!enabled}
>
  <div class="relative h-[116px] w-full overflow-hidden rounded-lg border border-line/60 bg-[#b8bec8]">
    <div
      class="absolute right-3 top-3 flex w-[256px] flex-col gap-1.5 rounded-[10px] px-2.5 py-2"
      style="background-color: color-mix(in srgb, #14161a {Math.round(clampedOpacity * 100)}%, transparent);"
    >
      <div class="flex items-center gap-2.5">
        <Cover id={artId} {path} size={36} radius={5} class="shrink-0" />
        <div class="min-w-0 flex-1">
          <p class="truncate text-[12px] font-semibold leading-tight text-white/95">{mainTitle}</p>
          {#if mainArtist}
            <p class="mt-0.5 truncate text-[10px] leading-tight text-white/72">{mainArtist}</p>
          {/if}
        </div>
        <div class="flex h-5 shrink-0 items-end gap-[2.5px]" aria-hidden="true">
          {#each EQ_HEIGHTS as h, i (i)}
            <span
              class="w-[2.5px] rounded-full bg-white/90"
              style="height: {h}%"
            ></span>
          {/each}
        </div>
      </div>

      {#if showNextRow}
        <div class="flex items-center gap-2.5">
          <Cover id={nextArtId} path={nextPath} size={26} radius={4} class="shrink-0" />
          <div class="min-w-0 flex-1">
            <p class="truncate text-[10.5px] font-medium leading-tight text-white/85">{upNextTitle}</p>
            {#if upNextArtist}
              <p class="truncate text-[9.5px] leading-tight text-white/72">{upNextArtist}</p>
            {/if}
          </div>
        </div>
      {/if}
    </div>
  </div>
</div>
