<script lang="ts">
  import type { ArtistRef } from "../types";

  let {
    artists = [],
    fallbackText = "",
    class: className = "",
    linkClass = "cursor-pointer transition-colors hover:text-fg hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus",
    stopPointerDown = false,
    onselect,
  }: {
    artists?: ArtistRef[];
    fallbackText?: string;
    class?: string;
    linkClass?: string;
    stopPointerDown?: boolean;
    onselect: (artist: ArtistRef) => void;
  } = $props();

  const items = $derived.by((): ArtistRef[] => {
    const clean = (artists ?? []).filter((a) => a && a.name.trim() !== "");
    if (clean.length > 0) {
      return clean;
    }
    const fallback = fallbackText.trim();
    return fallback !== "" ? [{ name: fallback, id: "" }] : [];
  });

  function activate(e: Event, artist: ArtistRef) {
    e.stopPropagation();
    onselect(artist);
  }
</script>

{#if items.length > 0}
  <span class={className}>
    {#each items as item, idx (`${item.id}:${item.name}:${idx}`)}{#if idx > 0}<span class="pointer-events-none select-none">{", "}</span>{/if}<span
        role="link"
        tabindex="0"
        class={linkClass}
        onpointerdown={stopPointerDown ? (e) => e.stopPropagation() : undefined}
        onclick={(e) => activate(e, item)}
        onkeydown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            activate(e, item);
          }
        }}
      >{item.name}</span>{/each}
  </span>
{/if}
