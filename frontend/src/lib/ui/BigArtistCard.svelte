<script lang="ts">
  import User from "phosphor-svelte/lib/User";
  import { artUrl, resizeRemoteArtUrl } from "../artwork";
  import { commands } from "../store";
  import type { Artist } from "../types";

  let {
    artist,
    subtitle = "",
    fluid = false,
    onopen,
    lazyAvatar = false,
  }: {
    artist: Artist;
    subtitle?: string;
    fluid?: boolean;
    onopen?: (artist: Artist) => void;
    /** Resolve the real YTM profile picture when this card scrolls into view. */
    lazyAvatar?: boolean;
  } = $props();

  let avatarCoverId = $state("");
  let rootEl: HTMLElement | undefined = $state();
  let resolvedFor = "";

  const src = $derived(
    avatarCoverId
      ? artUrl(avatarCoverId, fluid ? 240 : 166)
      : artist.imageUrl
        ? resizeRemoteArtUrl(artist.imageUrl, fluid ? 240 : 166)
        : artUrl(artist.coverId, fluid ? 240 : 166),
  );
  const sub = $derived(subtitle || artist.subtitle || "");

  let failed = $state(false);
  $effect(() => {
    void src;
    failed = false;
  });

  $effect(() => {
    const browseId = artist.browseId ?? "";
    avatarCoverId = "";
    if (!lazyAvatar || browseId === "" || resolvedFor === browseId) {
      return;
    }
    const el = rootEl;
    if (!el || typeof IntersectionObserver === "undefined") {
      return;
    }
    const io = new IntersectionObserver(
      (entries) => {
        if (!entries.some((e) => e.isIntersecting)) {
          return;
        }
        io.disconnect();
        if (resolvedFor === browseId) {
          return;
        }
        resolvedFor = browseId;
        void commands.ytmArtistAvatarCover(browseId).then(
          (id) => {
            if (id) avatarCoverId = id;
          },
          () => {},
        );
      },
      { rootMargin: "240px" },
    );
    io.observe(el);

    return () => io.disconnect();
  });
</script>

{#snippet avatar(hoverable: boolean)}
  <span class="relative block {fluid ? 'w-full aspect-square' : 'size-[166px] shrink-0'} overflow-hidden rounded-full bg-surface">
    {#if src && !failed}
      <img
        {src}
        alt=""
        loading="lazy"
        decoding="async"
        draggable="false"
        class={hoverable
          ? "size-full object-cover transition-[filter] duration-150 group-hover:brightness-110"
          : "size-full object-cover"}
        onerror={() => {
          failed = true;
        }}
      />
    {:else}
      <span class="grid size-full place-items-center text-muted" aria-hidden="true">
        <User size="52" weight="regular" />
      </span>
    {/if}
  </span>
{/snippet}

{#if onopen}
  <button
    bind:this={rootEl}
    type="button"
    class="group flex {fluid ? 'w-full' : 'w-[166px] shrink-0'} cursor-pointer flex-col items-center rounded-lg text-center focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
    aria-label={artist.name}
    onclick={() => onopen(artist)}
  >
    {@render avatar(true)}
    <span class="mt-2.5 w-full truncate font-display text-[15px] font-bold leading-snug text-fg">
      {artist.name}
    </span>
    {#if sub !== ""}
      <span class="mt-0.5 w-full truncate text-[12px] leading-snug text-muted">
        {sub}
      </span>
    {/if}
  </button>
{:else}
  <div bind:this={rootEl} class="flex {fluid ? 'w-full' : 'w-[166px] shrink-0'} flex-col items-center text-center">
    {@render avatar(false)}
    <p class="mt-2.5 w-full truncate font-display text-[15px] font-bold leading-snug text-fg">
      {artist.name}
    </p>
    {#if sub !== ""}
      <p class="mt-0.5 w-full truncate text-[12px] leading-snug text-muted">
        {sub}
      </p>
    {/if}
  </div>
{/if}
