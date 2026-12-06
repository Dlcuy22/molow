<script lang="ts">
  import { untrack } from "svelte";
  import type { QueueRow } from "../../../bindings/github.com/dlcuy22/molow/backend/models";
  import Cover from "./Cover.svelte";
  import CoverBars from "./CoverBars.svelte";
  import Marquee from "./Marquee.svelte";
  import OverlayScrollbar from "./OverlayScrollbar.svelte";
  import { computeVirtualRange, rowScrollTopForCenter, type VirtualRange } from "./album-player-queue";
  import { contextMenu, openContextMenu } from "./context-menu.svelte";
  import { isLiked } from "../library";

  let {
    open = false,
    rows = [],
    upNext = [],
    autoMixDisabled = false,
    autoMixLoading = false,
    playing = false,
    liked = false,
    showCoverBars = true,
    useSpectrumBars = false,
    accent = "",
    fadeBottom = false,
    translucentBg = false,
    onplay = (_index: number) => {},
    onplayUpNext = (_index: number) => {},
    ontoggleAutoMix = (_disabled: boolean) => {},
    onopenArtist,
  }: {
    open?: boolean;
    rows?: QueueRow[];
    upNext?: QueueRow[];
    autoMixDisabled?: boolean;
    autoMixLoading?: boolean;
    playing?: boolean;
    liked?: boolean;
    showCoverBars?: boolean;
    useSpectrumBars?: boolean;
    accent?: string;
    fadeBottom?: boolean;
    translucentBg?: boolean;
    onplay?: (index: number) => void;
    onplayUpNext?: (index: number) => void;
    ontoggleAutoMix?: (disabled: boolean) => void;
    onopenArtist?: (path: string, artist: string) => void;
  } = $props();

  const EXIT_FALLBACK_MS = 200;
  const listFade = [
    "-webkit-mask-image: linear-gradient(to bottom, #000 calc(100% - 96px), transparent 100%)",
    "mask-image: linear-gradient(to bottom, #000 calc(100% - 96px), transparent 100%)",
  ].join("; ");

  let rendered = $state(untrack(() => open));
  let animating = $state(false);
  let paneEl: HTMLElement | undefined = $state();
  let listEl: HTMLDivElement | undefined = $state();
  let lastOpen = untrack(() => open);
  let wasOpen = false;
  let range = $state<VirtualRange>(computeVirtualRange(untrack(() => rows.length), 0, 0));

  const activeIndex = $derived(rows.findIndex((r) => r.active));
  const visibleRows = $derived(rows.slice(range.start, range.end));

  function syncRange(total: number) {
    const next = computeVirtualRange(total, listEl?.scrollTop ?? 0, listEl?.clientHeight ?? 0);
    if (
      next.start !== range.start ||
      next.end !== range.end ||
      next.topPad !== range.topPad ||
      next.bottomPad !== range.bottomPad
    ) {
      range = next;
    }
  }

  $effect(() => {
    const list = listEl;
    const isRendered = rendered;
    const total = rows.length;
    if (!isRendered || !list) {
      syncRange(total);
      return;
    }

    let rafId: number | undefined;
    const update = () => syncRange(total);
    const scheduleUpdate = () => {
      if (rafId !== undefined) return;
      rafId = requestAnimationFrame(() => {
        rafId = undefined;
        update();
      });
    };

    update();
    list.addEventListener("scroll", scheduleUpdate, { passive: true });
    let ro: ResizeObserver | undefined;
    if (typeof ResizeObserver !== "undefined") {
      ro = new ResizeObserver(scheduleUpdate);
      ro.observe(list);
    }

    return () => {
      list.removeEventListener("scroll", scheduleUpdate);
      ro?.disconnect();
      if (rafId !== undefined) cancelAnimationFrame(rafId);
    };
  });

  function finishExit() {
    if (open) return;
    rendered = false;
    animating = false;
  }

  $effect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const reduced =
      typeof window !== "undefined" &&
      window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

    if (open !== lastOpen) {
      animating = !reduced;
      lastOpen = open;
    }

    if (open) {
      rendered = true;
    } else if (rendered) {
      if (
        reduced ||
        (paneEl && typeof getComputedStyle === "function" && getComputedStyle(paneEl).transitionDuration === "0s")
      ) {
        finishExit();
      } else {
        timer = setTimeout(finishExit, EXIT_FALLBACK_MS);
      }
    }

    return () => {
      if (timer !== undefined) clearTimeout(timer);
    };
  });

  $effect(() => {
    const total = rows.length;
    if (!open || !rendered || activeIndex < 0) {
      if (!open) {
        wasOpen = false;
      }
      return;
    }
    if (untrack(() => contextMenu.open)) {
      return;
    }
    const list = listEl;
    const idx = activeIndex;
    if (!list) {
      return;
    }
    const rafId = requestAnimationFrame(() => {
      if (!list.isConnected || contextMenu.open) {
        return;
      }
      const top = rowScrollTopForCenter(idx, total, list.clientHeight);
      const reduced =
        typeof window !== "undefined" &&
        window.matchMedia("(prefers-reduced-motion: reduce)").matches;
      if (!wasOpen || reduced || typeof list.scrollTo !== "function") {
        list.scrollTop = top;
        syncRange(total);
      } else {
        list.scrollTo({ top, behavior: "smooth" });
      }
      wasOpen = true;
    });

    return () => cancelAnimationFrame(rafId);
  });

  function openRowMenu(e: MouseEvent, row: QueueRow, kind: "queueTrack" | "upNextTrack") {
    const label = row.title || row.name || row.path;
    openContextMenu(e, {
      kind,
      id: row.path,
      label,
      libraryId: "",
      queueIndex: row.index,
      liked: kind === "queueTrack" && row.active ? liked : undefined,
    });
    if (kind === "queueTrack" && !row.active) {
      const target = contextMenu.target;
      void isLiked(row.path).then((on) => {
        if (contextMenu.open && contextMenu.target === target) {
          contextMenu.target = { ...target!, liked: on };
        }
      });
    }
  }

  function openBlankMenu(e: MouseEvent) {
    if (rows.length === 0 && upNext.length === 0) {
      return;
    }
    openContextMenu(e, {
      kind: "queueEmpty",
      id: "queue",
      label: "Queue",
      libraryId: "",
    });
  }
</script>

{#if rendered}
  <aside
    bind:this={paneEl}
    class="queue-pane absolute inset-y-0 right-0 z-10 flex flex-col pt-[54px] pb-[72px] pl-3 pr-3"
    class:open
    class:queue-pane-animating={animating}
    class:queue-pane-backdrop={translucentBg}
    class:pointer-events-none={!open}
    aria-label="Queue"
    aria-hidden={!open}
    inert={!open}
    oncontextmenu={openBlankMenu}
    onanimationend={(e) => {
      if (e.target === e.currentTarget && e.animationName === "queue-in" && open) {
        animating = false;
      }
    }}
    ontransitionend={(e) => {
      if (e.target === e.currentTarget && e.propertyName === "transform" && !open) {
        finishExit();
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
          {#snippet trackRow(row: QueueRow, allowActive: boolean, handleClick: () => void, menuKind: "queueTrack" | "upNextTrack")}
            {@const label = row.title || row.name}
            {@const isActive = allowActive && row.active}
            <button
              type="button"
              class="flex h-[52px] w-full shrink-0 cursor-pointer items-center gap-2.5 rounded-lg px-2 text-left transition-colors hover:bg-fg/[0.08] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {isActive
                ? 'bg-fg/[0.08]'
                : ''}"
              aria-current={isActive ? "true" : undefined}
              onclick={handleClick}
              oncontextmenu={(e) => openRowMenu(e, row, menuKind)}
            >
              <span class="relative shrink-0">
                <Cover id={row.coverId} path={row.path} size={40} radius={6} />
                {#if isActive && showCoverBars}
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
                  class="block {isActive ? 'text-fg' : 'text-fg/92'}"
                  style={isActive && accent ? `color: ${accent}` : undefined}
                >
                  {#if isActive}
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
          {/snippet}

          <div
            class="flex flex-col gap-0.5"
            style="padding-top: {range.topPad}px; padding-bottom: {range.bottomPad}px;"
          >
            {#each visibleRows as row (row.index + ":" + row.path)}
              {@render trackRow(row, true, () => onplay(row.index), "queueTrack")}
            {/each}
          </div>

          <section class="mt-4 flex flex-col gap-1.5" aria-label="Up Next">
            <h3 class="px-2 font-display text-[17px] font-bold tracking-tight text-fg">
              Up Next
            </h3>
            <label
              class="flex cursor-pointer items-center justify-between gap-3 rounded-lg px-2 py-1.5 transition-colors hover:bg-fg/[0.06]"
              oncontextmenu={(e) => {
                e.preventDefault();
                e.stopPropagation();
              }}
            >
              <span class="text-[12px] font-medium text-fg/75">Enable auto mix</span>
              <span class="relative inline-flex shrink-0 items-center">
                <input
                  type="checkbox"
                  class="peer h-4 w-7 cursor-pointer appearance-none rounded-full bg-fg/20 transition-colors checked:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                  checked={!autoMixDisabled}
                  onchange={(e) => ontoggleAutoMix(!e.currentTarget.checked)}
                />
                <span
                  class="pointer-events-none absolute left-0.5 size-3 rounded-full bg-fg transition-transform peer-checked:translate-x-3"
                  aria-hidden="true"
                ></span>
              </span>
            </label>
            {#if !autoMixDisabled}
              {#if upNext.length > 0}
                <div class="flex flex-col gap-0.5 pt-0.5">
                  {#each upNext as row (row.index + ":" + row.path)}
                    {@render trackRow(row, false, () => onplayUpNext(row.index), "upNextTrack")}
                  {/each}
                </div>
              {:else if autoMixLoading}
                <p class="px-2 py-1.5 text-[12px] text-fg/50">Loading suggestions...</p>
              {/if}
            {/if}
          </section>
        {/if}
      </div>

      <OverlayScrollbar
        target={listEl}
        controlsId="album-player-queue-list"
        label="Queue scroll"
        contentKey={`${rows.length}:${upNext.length}:${autoMixDisabled}`}
      />
    </div>
  </aside>
{/if}

<style>
  .queue-pane {
    width: var(--queue-pane-w, clamp(256px, 21vw, 310px));
    transform: translate3d(100%, 0, 0);
    transition:
      transform var(--queue-duration, 120ms) var(--queue-exit-ease, cubic-bezier(0.42, 0, 1, 1)),
      background-color 120ms ease-out;
  }

  .queue-pane.open {
    transform: translate3d(0, 0, 0);
    animation: queue-in var(--queue-duration, 120ms) var(--queue-enter-ease, cubic-bezier(0, 0, 0.58, 1));
  }

  @keyframes queue-in {
    from {
      transform: translate3d(100%, 0, 0);
    }
    to {
      transform: translate3d(0, 0, 0);
    }
  }

  .queue-pane-backdrop {
    background: rgba(0, 0, 0, 0.42);
    backdrop-filter: blur(12px);
    -webkit-backdrop-filter: blur(12px);
    border-left: 1px solid rgba(255, 255, 255, 0.08);
  }

  .queue-pane-animating {
    will-change: transform;
    backface-visibility: hidden;
  }

  @media (prefers-reduced-motion: reduce) {
    .queue-pane {
      transition: none;
    }
    .queue-pane.open {
      animation: none;
    }
  }
</style>
