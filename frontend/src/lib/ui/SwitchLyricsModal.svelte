<script lang="ts">
  import { onDestroy, onMount, untrack } from "svelte";
  import Check from "phosphor-svelte/lib/Check";
  import CheckIcon from "phosphor-svelte/lib/CheckIcon";
  import DotsSixVerticalIcon from "phosphor-svelte/lib/DotsSixVerticalIcon";
  import EyeIcon from "phosphor-svelte/lib/EyeIcon";
  import UsersIcon from "phosphor-svelte/lib/UsersIcon";
  import WarningCircle from "phosphor-svelte/lib/WarningCircle";
  import X from "phosphor-svelte/lib/X";
  import {
    DEFAULT_LYRIC_PROVIDERS,
    lyricsProviderOrder,
    peekLyricsProbe,
    probeLyricsProvider,
    selectLyricsProvider,
    setLyricsProviderOrder,
  } from "../library";
  import { lyricHasMultiAgent, lyricProviderInfo, lyricSyncLabel } from "../lyric-clock";
  import { dialogOut, scrimOut } from "../motion";
  import {
    beginSlotDrag,
    moveItem,
    reorderFlip,
    stepSlotDrag,
    type VerticalDragSession,
  } from "./vertical-reorder";
  import type { Lyrics } from "../types";

  type RowState = "loading" | "ready" | "failed";

  interface ProviderRow {
    provider: string;
    state: RowState;
    available: boolean;
    syncType: "word" | "line" | "";
    raw: string;
    doc: Lyrics | null;
  }

  let {
    trackPath = "",
    activeProvider = "",
    currentDoc = null,
    providerOrder = [...DEFAULT_LYRIC_PROVIDERS],
    promoteOnSelect = false,
    onclose,
    onpreview = (_doc: Lyrics | null) => {},
    onselected = (_doc: Lyrics, _path: string) => {},
  }: {
    trackPath?: string;
    activeProvider?: string;
    /** The sheet already on screen. It fills the current provider's row without a probe. */
    currentDoc?: Lyrics | null;
    /** Preloaded priority order from settings so the first frame needs no jump. */
    providerOrder?: string[];
    /** Whether choosing a provider also promotes it to index 0 of the chain. */
    promoteOnSelect?: boolean;
    onclose: () => void;
    onpreview?: (doc: Lyrics | null) => void;
    onselected?: (doc: Lyrics, path: string) => void;
  } = $props();

  const loadingRow = (provider: string): ProviderRow => ({
    provider,
    state: "loading",
    available: false,
    syncType: "",
    raw: "",
    doc: null,
  });

  // The current provider's sheet is already loaded, so its row is ready from the
  // first frame instead of flashing a check it does not need.
  function currentRow(provider: string, doc: Lyrics): ProviderRow {
    const label = lyricSyncLabel(doc.lines, doc.synced);

    return {
      provider,
      state: "ready",
      available: label !== null,
      syncType: label === "word synced" ? "word" : label === "line synced" ? "line" : "",
      raw: "",
      doc,
    };
  }

  const isCurrentProvider = (provider: string) => {
    if (activeProvider === "") {
      return false;
    }
    const active = activeProvider.toLowerCase();
    const candidate = provider.toLowerCase();
    if (candidate === "native") {
      return active === "native" || active === "ytmusic" || active === "navidrome";
    }

    return candidate === active;
  };

  // A remembered hit is ready from the first frame, like the current row, so
  // reopening the modal does not flash a spinner for lyrics already found.
  function buildRows(order: readonly string[], path: string): ProviderRow[] {
    return order.map((provider) => {
      if (isCurrentProvider(provider) && currentDoc) {
        return currentRow(provider, currentDoc);
      }
      const hit = path ? peekLyricsProbe(path, provider) : undefined;
      if (hit) {
        return {
          provider,
          state: "ready",
          available: hit.available,
          syncType: hit.syncType,
          raw: hit.raw,
          doc: hit.doc,
        };
      }

      return loadingRow(provider);
    });
  }

  const initialOrder = untrack(() =>
    providerOrder.length > 0 ? providerOrder : [...DEFAULT_LYRIC_PROVIDERS],
  );
  let rows = $state<ProviderRow[]>(untrack(() => buildRows(initialOrder, trackPath)));
  let listEl = $state<HTMLUListElement | null>(null);
  let previewingProvider = $state<string | null>(null);
  let draggingProvider = $state<string | null>(null);
  let dragTranslateY = $state(0);
  let applyingProvider = $state<string | null>(null);
  let applyError = $state<string | null>(null);
  let closeBtn = $state<HTMLButtonElement | null>(null);
  let probeSeq = 0;
  // Bumped on every close path so an in-flight apply resolves as cancelled
  // instead of committing after the modal is gone.
  let closedSeq = 0;

  let dragSession: (VerticalDragSession & { initialOrder: string[] }) | null = null;

  const previewing = $derived(previewingProvider !== null);
  const dragging = $derived(draggingProvider !== null);
  const hasAnyMultiAgent = $derived(
    rows.some((row) => row.state === "ready" && row.available && lyricHasMultiAgent(row.doc?.lines ?? [])),
  );

  onMount(() => closeBtn?.focus());

  function rowFlip(node: Element, animation: { from: DOMRect; to: DOMRect }) {
    return reorderFlip(node, animation, true);
  }

  function setRow(provider: string, next: Partial<ProviderRow>) {
    rows = rows.map((row) => (row.provider === provider ? { ...row, ...next } : row));
  }

  function probeRow(path: string, provider: string, seq: number) {
    setRow(provider, { state: "loading" });
    void probeLyricsProvider(path, provider).then((probe) => {
      if (seq !== probeSeq) {
        return;
      }
      setRow(provider, {
        state: probe.failed ? "failed" : "ready",
        available: probe.available,
        syncType: probe.syncType,
        raw: probe.raw,
        doc: probe.doc,
      });
    });
  }

  function startProbes(path: string) {
    const seq = ++probeSeq;
    stopPreview();
    stopDrag(false);
    applyingProvider = null;
    applyError = null;
    const preloaded = providerOrder.length > 0 ? providerOrder : [...DEFAULT_LYRIC_PROVIDERS];
    rows = buildRows(preloaded, path);
    if (!path) {
      rows = rows.map((row) => (row.state === "loading" ? { ...row, state: "ready" } : row));
      return;
    }

    const probed = new Set<string>();
    for (const row of rows) {
      if (row.state === "loading") {
        probed.add(row.provider);
        probeRow(path, row.provider, seq);
      }
    }

    void lyricsProviderOrder().then((backendOrder) => {
      if (seq !== probeSeq) {
        return;
      }
      const sameOrder =
        backendOrder.length === rows.length &&
        backendOrder.every((provider, i) => rows[i]?.provider === provider);
      if (sameOrder) {
        return;
      }
      const byProvider = new Map(rows.map((row) => [row.provider, row]));
      rows = backendOrder.map((provider) => byProvider.get(provider) ?? loadingRow(provider));
      for (const row of rows) {
        if (row.state === "loading" && !probed.has(row.provider)) {
          probed.add(row.provider);
          probeRow(path, row.provider, seq);
        }
      }
    });
  }

  // trackPath arrives as `snap.path`, and the snapshot object is replaced on
  // every player tick. An effect reading the prop directly would re-run on each
  // tick even though the string is unchanged, restarting every probe before it
  // can finish. The derived compares by value, so only a real track change
  // reaches the effect, and probedPath keeps a stray re-run from restarting.
  const path = $derived(trackPath);
  let probedPath: string | null = null;

  $effect(() => {
    const next = path;
    untrack(() => {
      if (next === probedPath) {
        return;
      }
      probedPath = next;
      startProbes(next);
    });
  });

  onDestroy(() => {
    probeSeq++;
    closedSeq++;
    applyingProvider = null;
    stopPreview();
    stopDrag(false);
  });

  $effect(() => {
    if (typeof document === "undefined") {
      return;
    }
    const prev = document.body.style.cursor;
    if (previewing || dragging) {
      document.body.style.cursor = "grabbing";
    }
    return () => {
      document.body.style.cursor = prev;
    };
  });

  function startPreview(row: ProviderRow) {
    if (dragging || row.state !== "ready" || !row.available || !row.doc) {
      return;
    }
    previewingProvider = row.provider;
    onpreview(row.doc);
  }

  function stopPreview() {
    if (previewingProvider === null) {
      return;
    }
    previewingProvider = null;
    onpreview(null);
  }

  function moveRow(fromIdx: number, toIdx: number) {
    rows = moveItem(rows, fromIdx, toIdx);
  }

  function startDrag(e: PointerEvent, provider: string) {
    if (e.button !== 0 || previewing || applyingProvider !== null || !listEl) {
      return;
    }
    e.preventDefault();
    e.stopPropagation();

    const startIndex = rows.findIndex((row) => row.provider === provider);
    const session = beginSlotDrag(
      listEl,
      ":scope > li[data-provider]",
      provider,
      e.clientY,
      startIndex,
      "provider",
    );
    if (!session) {
      return;
    }

    dragSession = {
      ...session,
      initialOrder: rows.map((row) => row.provider),
    };
    draggingProvider = provider;
    dragTranslateY = 0;
  }

  function onPointerMove(e: PointerEvent) {
    if (!dragSession || draggingProvider === null) {
      return;
    }
    const currentIdx = rows.findIndex((row) => row.provider === draggingProvider);
    if (currentIdx < 0) {
      return;
    }
    const { targetIdx, translateY } = stepSlotDrag(dragSession, currentIdx, e.clientY);
    if (targetIdx !== currentIdx) {
      moveRow(currentIdx, targetIdx);
    }
    dragTranslateY = translateY;
  }

  function stopDrag(persist = true) {
    if (!dragSession) {
      return;
    }
    const nextOrder = rows.map((row) => row.provider);
    const changed = nextOrder.some((provider, i) => provider !== dragSession!.initialOrder[i]);
    dragSession = null;
    draggingProvider = null;
    dragTranslateY = 0;

    if (persist && changed) {
      void setLyricsProviderOrder(nextOrder);
    }
  }

  function onDragHandleKey(e: KeyboardEvent, index: number) {
    let targetIdx = -1;
    if (e.key === "ArrowUp" && index > 0) {
      targetIdx = index - 1;
    } else if (e.key === "ArrowDown" && index < rows.length - 1) {
      targetIdx = index + 1;
    }
    if (targetIdx < 0) {
      return;
    }
    e.preventDefault();
    moveRow(index, targetIdx);
    void setLyricsProviderOrder(rows.map((row) => row.provider));
  }

  // True only while this apply still targets the track on screen: any track
  // switch, probe restart, or close invalidates it before it can commit.
  function applyIsCurrent(targetPath: string, seq: number, closed: number): boolean {
    return trackPath === targetPath && seq === probeSeq && closed === closedSeq;
  }

  async function applyProvider(row: ProviderRow) {
    if (row.state !== "ready" || !row.available || !row.raw || !trackPath || applyingProvider !== null) {
      return;
    }
    const targetPath = trackPath;
    const seq = probeSeq;
    const closed = closedSeq;
    const prevCurrent = rows.find((item) => isCurrentProvider(item.provider));
    stopPreview();
    stopDrag(false);
    applyingProvider = row.provider;
    applyError = null;
    if (prevCurrent && prevCurrent.provider !== row.provider && prevCurrent.raw === "") {
      // Read the outgoing sidecar before SelectLyricsProvider overwrites it on disk
      // so the previous provider remains immediately re-selectable while open.
      try {
        const prevProbe = await probeLyricsProvider(targetPath, prevCurrent.provider);
        if (
          applyIsCurrent(targetPath, seq, closed) &&
          prevProbe.available &&
          prevProbe.raw
        ) {
          setRow(prevCurrent.provider, {
            raw: prevProbe.raw,
            doc: prevProbe.doc,
            syncType: prevProbe.syncType,
          });
        }
      } catch {
        // Non-fatal: the outgoing sheet was already optional once replaced.
      }
    }
    if (!applyIsCurrent(targetPath, seq, closed)) {
      return;
    }
    try {
      const nextDoc = await selectLyricsProvider(targetPath, row.provider, row.raw);
      if (!applyIsCurrent(targetPath, seq, closed)) {
        return;
      }
      if (nextDoc) {
        if (promoteOnSelect) {
          const idx = rows.findIndex((item) => item.provider === row.provider);
          if (idx > 0) {
            moveRow(idx, 0);
          }
        }
        onselected(nextDoc, targetPath);
      }
    } catch {
      if (applyIsCurrent(targetPath, seq, closed)) {
        applyError = "Could not switch lyrics";
      }
    } finally {
      // Only the apply that still owns the fence may clear the spinner; a
      // track switch may already have started a fresh apply.
      if (closed === closedSeq && seq === probeSeq) {
        applyingProvider = null;
      }
    }
  }

  // Every close path bumps both sequences, so a late apply/probe resolution
  // finds a moved fence and drops its result instead of committing.
  function closeModal() {
    probeSeq++;
    closedSeq++;
    applyingProvider = null;
    stopPreview();
    stopDrag(false);
    onclose();
  }

  function handleWindowKey(e: KeyboardEvent) {
    if (e.key !== "Escape" || e.defaultPrevented) {
      return;
    }
    e.preventDefault();
    e.stopPropagation();
    closeModal();
  }

  function onWindowPointerUp() {
    stopPreview();
    stopDrag(true);
  }

  function onWindowCancel() {
    stopPreview();
    stopDrag(true);
  }
</script>

<svelte:window
  onkeydown={handleWindowKey}
  onpointermove={onPointerMove}
  onpointerup={onWindowPointerUp}
  onpointercancel={onWindowCancel}
  onblur={onWindowCancel}
/>

<div
  out:scrimOut
  class="switch-lyrics-scrim motion-scrim fixed inset-0 z-50 grid place-items-center p-4 {previewing ? 'bg-black/0' : 'bg-black/45'}"
  role="presentation"
  onclick={(e) => {
    if (!previewing && !dragging && e.target === e.currentTarget) {
      closeModal();
    }
  }}
>
  <div
    out:dialogOut
    class="switch-lyrics-dialog motion-dialog w-[min(430px,calc(100vw-32px))] rounded-xl p-5 font-display text-fg {previewing ? 'previewing bg-transparent backdrop-blur-none' : 'bg-surface/65 backdrop-blur-md'}"
    role="dialog"
    aria-modal="true"
    aria-label="Switch lyrics"
    tabindex="-1"
    onkeydown={handleWindowKey}
  >
    <div class="preview-fade flex items-center justify-between gap-3">
      <h2 class="text-[16px] font-semibold tracking-tight text-fg">Switch lyrics</h2>
      <button
        bind:this={closeBtn}
        type="button"
        class="grid size-7 place-items-center rounded-full text-fg/70 transition-colors hover:bg-fg/10 hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
        aria-label="Close switch lyrics"
        onclick={closeModal}
      >
        <X size={16} weight="bold" aria-hidden="true" />
      </button>
    </div>

    {#if applyError}
      <p class="preview-fade mt-2 text-xs text-danger">{applyError}</p>
    {/if}

    <ul bind:this={listEl} class="mt-3 flex flex-col gap-1" aria-label="Lyrics providers">
      {#each rows as row, index (row.provider)}
        {@const displayName = lyricProviderInfo(row.provider)?.name ?? row.provider}
        {@const isCurrent = isCurrentProvider(row.provider)}
        {@const isPreviewing = previewingProvider === row.provider}
        {@const isDragging = draggingProvider === row.provider}
        {@const ready = row.state === "ready"}
        {@const canPreview = ready && row.available && Boolean(row.doc)}
        {@const canApply = ready && row.available && row.raw !== "" && !isCurrent}
        {@const multiAgent = ready && row.available && lyricHasMultiAgent(row.doc?.lines ?? [])}
        <li
          animate:rowFlip
          data-provider={row.provider}
          data-dragging={isDragging ? "true" : undefined}
          data-preview-keep={isPreviewing ? "" : undefined}
          aria-current={isCurrent ? "true" : undefined}
          class="switch-lyrics-row flex items-center gap-2 rounded-lg px-2 py-2 {isDragging ? 'z-10 bg-fg/[0.18]' : isCurrent ? 'bg-fg/[0.14]' : 'hover:bg-fg/[0.06]'}"
          style={isDragging ? `transform: translate3d(0, ${dragTranslateY}px, 0)` : undefined}
        >
          <button
            type="button"
            class="grid size-6 shrink-0 touch-none place-items-center rounded text-fg/45 transition-colors hover:text-fg/85 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {isDragging ? 'cursor-grabbing text-fg' : 'cursor-grab'}"
            aria-label="Drag to reorder {displayName}, position {index + 1} of {rows.length}. Use ArrowUp and ArrowDown to move."
            title="Drag to reorder"
            onpointerdown={(e) => startDrag(e, row.provider)}
            onkeydown={(e) => onDragHandleKey(e, index)}
          >
            <DotsSixVerticalIcon size={16} weight="bold" aria-hidden="true" />
          </button>

          <span class="flex w-5 shrink-0 items-center justify-center">
            {#if row.state === "loading"}
              <span
                class="provider-spin size-3.5 rounded-full border-2 border-fg/20 border-t-fg/75"
                role="img"
                aria-label="Checking"
              ></span>
            {:else if row.state === "failed"}
              <button
                type="button"
                class="grid size-5 place-items-center rounded-full text-fg/60 transition-colors hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
                aria-label="Could not check {displayName}, retry"
                title="Could not check, click to retry"
                onclick={() => probeRow(trackPath, row.provider, probeSeq)}
              >
                <WarningCircle size={15} weight="bold" aria-hidden="true" />
              </button>
            {:else if row.available}
              <Check size={15} weight="bold" class="text-meter-green" aria-label="Available" />
            {:else}
              <X size={15} weight="bold" class="text-fg/45" aria-label="Unavailable" />
            {/if}
          </span>

          <span class="flex shrink-0 items-center justify-center {hasAnyMultiAgent ? 'w-10' : 'w-6'}">
            {#if ready && row.available && row.syncType === "word"}
              <span
                class="inline-flex h-5 items-center justify-center gap-1 rounded bg-fg/12 text-[11px] font-semibold text-fg {multiAgent ? 'px-1.5' : 'min-w-[22px] px-1'}"
                title={multiAgent ? "Word / syllable synced, multi-singer" : "Word / syllable synced"}
                aria-label={multiAgent ? "Word synced, multi-singer" : "Word synced"}
              >
                W
                {#if multiAgent}
                  <UsersIcon size={12} weight="bold" aria-hidden="true" />
                {/if}
              </span>
            {:else if ready && row.available && row.syncType === "line"}
              <span
                class="inline-flex h-5 items-center justify-center gap-1 rounded bg-fg/10 text-[11px] font-semibold text-fg/80 {multiAgent ? 'px-1.5' : 'min-w-[22px] px-1'}"
                title={multiAgent ? "Line synced, multi-singer" : "Line synced"}
                aria-label={multiAgent ? "Line synced, multi-singer" : "Line synced"}
              >
                L
                {#if multiAgent}
                  <UsersIcon size={12} weight="bold" aria-hidden="true" />
                {/if}
              </span>
            {:else}
              <span class="text-[11px] text-fg/35" aria-hidden="true">—</span>
            {/if}
          </span>

          <span class="min-w-0 flex-1">
            <span
              class="block truncate text-[13px] font-medium {ready && !row.available ? 'text-fg/50' : 'text-fg'}"
            >{displayName}</span>
          </span>

          <button
            type="button"
            class="grid size-7 shrink-0 place-items-center rounded-full text-fg/75 transition-colors hover:bg-fg/10 hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:pointer-events-none disabled:opacity-30 {canPreview ? (isPreviewing ? 'cursor-grabbing bg-fg/14 text-fg' : 'cursor-grab') : ''}"
            disabled={!canPreview}
            aria-label="Hold to preview {displayName}"
            aria-pressed={isPreviewing}
            title={canPreview ? "Hold to preview" : "Unavailable"}
            onpointerdown={(e) => {
              if (e.button === 0 && canPreview) {
                e.preventDefault();
                startPreview(row);
              }
            }}
            onkeydown={(e) => {
              if ((e.key === " " || e.key === "Enter") && !e.repeat && canPreview) {
                e.preventDefault();
                startPreview(row);
              }
            }}
            onkeyup={(e) => {
              if (e.key === " " || e.key === "Enter") {
                stopPreview();
              }
            }}
            onblur={stopPreview}
          >
            <EyeIcon size={16} weight={isPreviewing ? "fill" : "regular"} aria-hidden="true" />
          </button>

          <button
            type="button"
            class="grid size-7 shrink-0 place-items-center rounded-full text-fg/80 transition-colors hover:bg-fg/12 hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:pointer-events-none disabled:opacity-30"
            disabled={!canApply || applyingProvider !== null}
            aria-label="Use {displayName} lyrics"
            title={canApply ? "Use lyrics" : isCurrent ? "In use" : "Unavailable"}
            onclick={() => void applyProvider(row)}
          >
            <CheckIcon size={16} weight="bold" aria-hidden="true" />
          </button>
        </li>
      {/each}
    </ul>
  </div>
</div>

<style>
  .switch-lyrics-scrim,
  .switch-lyrics-dialog {
    transition:
      background-color 180ms var(--ease-panel),
      backdrop-filter 180ms var(--ease-panel);
  }

  .switch-lyrics-dialog .preview-fade {
    transition: opacity 180ms var(--ease-panel);
  }

  .switch-lyrics-dialog .switch-lyrics-row:not([data-dragging="true"]) {
    transition:
      opacity 180ms var(--ease-panel),
      background-color var(--dur-fast) ease;
  }

  .switch-lyrics-dialog.previewing .preview-fade,
  .switch-lyrics-dialog.previewing .switch-lyrics-row:not([data-preview-keep]) {
    opacity: 0;
    pointer-events: none;
  }

  /* Keep the held row readable over the live album player while the modal fades out. */
  .switch-lyrics-dialog .switch-lyrics-row[data-preview-keep] {
    position: relative;
    isolation: isolate;
  }

  .switch-lyrics-dialog .switch-lyrics-row[data-preview-keep]::before {
    content: "";
    position: absolute;
    inset: -2px -6px;
    z-index: -1;
    border-radius: var(--radius-lg);
    background-color: color-mix(in srgb, var(--color-surface) 75%, transparent);
    -webkit-backdrop-filter: blur(12px);
    backdrop-filter: blur(12px);
    pointer-events: none;
  }

  .provider-spin {
    animation: provider-spin 0.75s linear infinite;
  }

  @keyframes provider-spin {
    to {
      transform: rotate(360deg);
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .switch-lyrics-scrim,
    .switch-lyrics-dialog,
    .switch-lyrics-dialog .preview-fade,
    .switch-lyrics-dialog .switch-lyrics-row:not([data-dragging="true"]) {
      transition: none;
    }

    .provider-spin {
      animation: none;
    }
  }
</style>
