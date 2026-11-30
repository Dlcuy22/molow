<script lang="ts">
  import { untrack } from "svelte";
  import type { QueueRow } from "../../../bindings/github.com/dlcuy22/molow/backend/models";
  import Cover from "./Cover.svelte";
  import CoverBars from "./CoverBars.svelte";
  import Marquee from "./Marquee.svelte";
  import OverlayScrollbar from "./OverlayScrollbar.svelte";

  let {
    open = false,
    rows = [],
    playing = false,
    showCoverBars = true,
    useSpectrumBars = false,
    accent = "",
    fadeBottom = false,
    onplay = (_index: number) => {},
    onopenArtist,
  }: {
    open?: boolean;
    rows?: QueueRow[];
    playing?: boolean;
    showCoverBars?: boolean;
    useSpectrumBars?: boolean;
    accent?: string;
    fadeBottom?: boolean;
    onplay?: (index: number) => void;
    onopenArtist?: (path: string, artist: string) => void;
  } = $props();

  const EXIT_MS = 260;
  const listFade = [
    "-webkit-mask-image: linear-gradient(to bottom, #000 calc(100% - 96px), transparent 100%)",
    "mask-image: linear-gradient(to bottom, #000 calc(100% - 96px), transparent 100%)",
  ].join("; ");

  let rendered = $state(untrack(() => open));
  let shown = $state(untrack(() => open));
  let animating = $state(false);
  let listEl: HTMLDivElement | undefined = $state();
  let activeEl: HTMLButtonElement | undefined = $state();
  let lastOpen = untrack(() => open);
  let wasOpen = false;

  const activeIndex = $derived(rows.findIndex((r) => r.active));

  $effect(() => {
    let rafId: number | undefined;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let settleTimer: ReturnType<typeof setTimeout> | undefined;

    if (open !== lastOpen) {
      animating = true;
      lastOpen = open;
    }

    if (open) {
      rendered = true;
      rafId = requestAnimationFrame(() => {
        shown = true;
      });
      settleTimer = setTimeout(() => {
        animating = false;
      }, EXIT_MS + 40);
    } else {
      shown = false;
      timer = setTimeout(() => {
        rendered = false;
        animating = false;
      }, EXIT_MS);
    }

    return () => {
      if (rafId !== undefined) cancelAnimationFrame(rafId);
      if (timer !== undefined) clearTimeout(timer);
      if (settleTimer !== undefined) clearTimeout(settleTimer);
    };
  });

  $effect(() => {
    if (!open || !rendered || activeIndex < 0) {
      if (!open) {
        wasOpen = false;
      }
      return;
    }
    const list = listEl;
    const el = activeEl;
    if (!list || !el) {
      return;
    }
    const rafId = requestAnimationFrame(() => {
      if (!list.isConnected || !el.isConnected) {
        return;
      }
      const listRect = list.getBoundingClientRect();
      const rowRect = el.getBoundingClientRect();
      const top = Math.max(
        0,
        Math.min(
          list.scrollHeight - list.clientHeight,
          list.scrollTop + (rowRect.top - listRect.top) - list.clientHeight / 2 + rowRect.height / 2,
        ),
      );
      const reduced =
        typeof window !== "undefined" &&
        window.matchMedia("(prefers-reduced-motion: reduce)").matches;
      if (!wasOpen || reduced || typeof list.scrollTo !== "function") {
        list.scrollTop = top;
      } else {
        list.scrollTo({ top, behavior: "smooth" });
      }
      wasOpen = true;
    });

    return () => cancelAnimationFrame(rafId);
  });
</script>

{#if rendered}
  <aside
    class="queue-pane absolute inset-y-0 right-0 z-10 flex flex-col pt-[54px] pb-[72px] pl-3 pr-3"
    class:queue-pane-animating={animating}
    class:pointer-events-none={!shown}
    style="transform: translate3d({shown ? '0' : '100%'}, 0, 0); opacity: {shown ? 1 : 0};"
    aria-label="Queue"
    aria-hidden={!open}
    inert={!open}
    ontransitionend={(e) => {
      if (e.target === e.currentTarget && e.propertyName === "transform") {
        animating = false;
      }
    }}
  >
    <h2 class="shrink-0 px-2 pb-3 font-display text-[17px] font-bold tracking-tight text-fg">
      Queue
    </h2>

    <div class="relative min-h-0 flex-1">
      <div
        id="album-player-queue-list"
        bind:this={listEl}
        class="scroll-none h-full overflow-y-auto overscroll-contain pr-5"
        style={fadeBottom ? listFade : ""}
      >
        {#if rows.length === 0}
          <p class="px-2 pt-2 text-[12px] text-fg/50">Nothing in the queue.</p>
        {:else}
          <div class="flex flex-col gap-0.5">
            {#each rows as row (row.index + ":" + row.path)}
              {@const label = row.title || row.name}
              <button
                bind:this={
                  () => (row.active ? activeEl : undefined),
                  (el) => {
                    if (row.active) activeEl = el;
                  }
                }
                type="button"
                class="flex w-full cursor-pointer items-center gap-2.5 rounded-lg px-2 py-1.5 text-left transition-colors hover:bg-fg/[0.08] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {row.active
                  ? 'bg-fg/[0.08]'
                  : ''}"
                aria-current={row.active ? "true" : undefined}
                onclick={() => onplay(row.index)}
              >
                <span class="relative shrink-0">
                  <Cover id={row.coverId} size={40} radius={6} />
                  {#if row.active && showCoverBars}
                    <span
                      class="absolute inset-0 grid place-items-center rounded-[6px] text-white"
                      aria-hidden="true"
                    >
                      {#if playing}
                        <CoverBars {playing} useSpectrum={useSpectrumBars} />
                      {/if}
                    </span>
                  {/if}
                </span>

                <span class="min-w-0 flex-1">
                  <span
                    class="block {row.active ? 'text-fg' : 'text-fg/92'}"
                    style={row.active && accent ? `color: ${accent}` : undefined}
                  >
                    {#if row.active}
                      <Marquee
                        text={label}
                        class="font-display text-[13px] font-semibold leading-tight"
                      />
                    {:else}
                      <span
                        class="block truncate font-display text-[13px] font-semibold leading-tight"
                        title={label}
                      >
                        {label}
                      </span>
                    {/if}
                  </span>
                  {#if onopenArtist && row.path.startsWith("ytm:") && row.artist}
                    <span
                      role="link"
                      tabindex="0"
                      class="mt-0.5 block w-fit max-w-full cursor-pointer truncate text-[11px] leading-tight text-fg/55 transition-colors hover:text-fg hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                      onclick={(e) => {
                        e.stopPropagation();
                        onopenArtist(row.path, row.artist);
                      }}
                      onkeydown={(e) => {
                        if (e.key === "Enter" || e.key === " ") {
                          e.preventDefault();
                          e.stopPropagation();
                          onopenArtist(row.path, row.artist);
                        }
                      }}
                    >
                      {row.artist}
                    </span>
                  {:else}
                    <span class="mt-0.5 block truncate text-[11px] leading-tight text-fg/55">
                      {row.artist}
                    </span>
                  {/if}
                </span>
              </button>
            {/each}
          </div>
        {/if}
      </div>

      <OverlayScrollbar
        target={listEl}
        controlsId="album-player-queue-list"
        label="Queue scroll"
        contentKey={rows.length}
      />
    </div>
  </aside>
{/if}

<style>
  .queue-pane {
    width: var(--queue-pane-w, clamp(256px, 21vw, 310px));
    transition:
      transform 250ms cubic-bezier(0.2, 0.9, 0.2, 1),
      opacity 250ms cubic-bezier(0.2, 0.9, 0.2, 1);
  }

  .queue-pane-animating {
    will-change: transform, opacity;
    backface-visibility: hidden;
  }

  @media (prefers-reduced-motion: reduce) {
    .queue-pane {
      transition: none;
    }
  }
</style>
