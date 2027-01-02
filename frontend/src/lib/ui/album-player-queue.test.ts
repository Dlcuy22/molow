import { tick } from "svelte";
import { get } from "svelte/store";
import { describe, expect, it } from "vitest";
import { render } from "svelte/server";
import type { QueueRow } from "../../../bindings/github.com/dlcuy22/molow/backend/models";
import { applySnapshot, EMPTY, player, sameQueueRows } from "../store";
import { activeSelection, TrackSelection, TrackSelectionHandle, selectedTracks } from "../track-selection";
import AlbumPlayerQueue from "./AlbumPlayerQueue.svelte";
import QueueWindow from "./QueueWindow.svelte";
import { QueueDragController } from "./queue-drag.svelte";
import SelectionBar from "./SelectionBar.svelte";
import {
  bucketSpectrum,
  computeVirtualRange,
  QUEUE_ROW_HEIGHT,
  QUEUE_ROW_STEP,
  readableAccent,
  rowScrollTopForCenter,
} from "./album-player-queue";
import {
  queueRowKeys,
  reindexQueueRows,
  resolveDragCommit,
  sameQueuePaths,
} from "./vertical-reorder";

function row(over: Partial<QueueRow>): QueueRow {
  return {
    index: 0,
    path: "/music/a.flac",
    name: "a.flac",
    title: "Song A",
    artist: "Artist",
    album: "Album",
    coverId: "",
    active: false,
    ...over,
  };
}

describe("readableAccent", () => {
  it("preserves bright accents and lifts dark accents for dark backdrops", () => {
    expect(readableAccent("#ecd393")).toBe("#ecd393");

    const lifted = readableAccent("#1e2440");
    expect(lifted).toMatch(/^#[0-9a-f]{6}$/);
    expect(lifted).not.toBe("#1e2440");
    const r = parseInt(lifted.slice(1, 3), 16);
    const g = parseInt(lifted.slice(3, 5), 16);
    const b = parseInt(lifted.slice(5, 7), 16);
    const luma = (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255;
    expect(luma).toBeGreaterThanOrEqual(0.61);
  });

  it("returns empty string on missing or invalid hex", () => {
    expect(readableAccent("")).toBe("");
    expect(readableAccent("red")).toBe("");
  });
});

describe("bucketSpectrum", () => {
  it("returns minimum floor levels when bands array is empty", () => {
    expect(bucketSpectrum([])).toEqual([0.18, 0.18, 0.18, 0.18, 0.18, 0.18]);
  });

  it("buckets the active portion into 6 clamped levels", () => {
    // 16 bands -> 75% is 12 bands (2 per bucket), blended 0.6*avg + 0.4*peak, clamped [0.18, 1]
    const bands = [0, 0, 0.5, 0.5, 1.5, 1.5, 0.2, 0.8, 0.4, 0.4, 0.9, 0.9, 1, 1, 1, 1];
    const out = bucketSpectrum(bands);
    expect(out).toHaveLength(6);
    expect(out[0]).toBe(0.18);
    expect(out[1]).toBeCloseTo(0.5);
    expect(out[2]).toBe(1);
    expect(out[3]).toBeCloseTo(0.62);
    expect(out[4]).toBeCloseTo(0.4);
    expect(out[5]).toBeCloseTo(0.9);
  });

  it("writes into a caller-provided output buffer in place", () => {
    const buf = [0, 0, 0, 0, 0, 0];
    const ret = bucketSpectrum([0.5, 0.5, 0.8, 0.8, 0.3, 0.3, 0.6, 0.6], 6, 0.18, buf);
    expect(ret).toBe(buf);
    expect(buf[0]).toBeCloseTo(0.5);
  });
});

describe("AlbumPlayerQueue", () => {
  it("renders seamless Queue pane with accent highlight, Marquee title, and past dimming", () => {
    const { body } = render(AlbumPlayerQueue, {
      props: {
        open: true,
        playing: true,
        accent: "#ecd393",
        rows: [
          row({ index: 0, path: "/m/1.flac", title: "Earlier Track", active: false }),
          row({ index: 1, path: "/m/2.flac", title: "Now Playing", active: true }),
          row({ index: 2, path: "/m/3.flac", title: "Next Track", active: false }),
        ],
      },
    });

    expect(body).toContain('aria-label="Queue"');
    expect(body).toContain(">Queue</h2>");
    expect(body).toContain("Earlier Track");
    expect(body).toContain("Now Playing");
    expect(body).toContain("Next Track");
    expect(body).toContain('aria-current="true"');
    expect(body).toContain("color: #ecd393");
    expect(body).not.toContain("opacity-55");
    expect(body.match(/whitespace-nowrap/g)).toHaveLength(1);
    expect(body.match(/block truncate font-display/g)).toHaveLength(2);
    expect(body).toContain('data-cover-bars="random"');
    expect(body.match(/w-\[3\.5px\][^"]*bg-fg\b/g)).toHaveLength(6);
    expect(body).toContain("scroll-none");
    expect(body).not.toContain("scroll-thin");
    expect(body).not.toContain("drop-shadow-");
    expect(body).not.toContain("border-l");
    expect(body).not.toMatch(/<aside[^>]*bg-surface/);
    expect(body).toMatch(/<aside[^>]*class="[^"]*\bopen\b/);
    expect(body).not.toMatch(/<aside[^>]*opacity:/);
  });

  it("uses spectrum bars when useSpectrumBars is true while playing", () => {
    const { body } = render(AlbumPlayerQueue, {
      props: {
        open: true,
        playing: true,
        useSpectrumBars: true,
        rows: [row({ index: 0, path: "/m/1.flac", title: "Now Playing", active: true })],
      },
    });

    expect(body).toContain('data-cover-bars="spectrum"');
    expect(body.match(/w-\[3\.5px\][^"]*bg-fg\b/g)).toHaveLength(6);
  });

  it("draws nothing on top of active cover when showCoverBars is false", () => {
    for (const playing of [true, false]) {
      const { body } = render(AlbumPlayerQueue, {
        props: {
          open: true,
          playing,
          showCoverBars: false,
          useSpectrumBars: true,
          rows: [row({ index: 0, path: "/m/1.flac", title: "Now Playing", coverId: "art-1", active: true })],
        },
      });

      expect(body).not.toContain("data-cover-bars");
      expect(body).not.toContain("place-items-center rounded-[6px]");
      expect(body).not.toContain("<svg");
    }
  });

  it("renders empty state when queue has no rows", () => {
    const { body } = render(AlbumPlayerQueue, {
      props: { open: true, rows: [] },
    });

    expect(body).toContain("Nothing in the queue.");
  });

  it("does not mount aside when closed", () => {
    const { body } = render(AlbumPlayerQueue, {
      props: { open: false, rows: [row({})] },
    });

    expect(body).not.toContain("<aside");
  });

  it("renders Up Next section with Enable auto mix toggle checked by default under the last track", () => {
    const { body } = render(AlbumPlayerQueue, {
      props: {
        open: true,
        rows: [row({ index: 0, path: "ytm:seed", title: "Seed Track", active: true })],
        upNext: [
          row({ index: 0, path: "ytm:mix1", title: "Mix Track One", artist: "Mix Artist" }),
        ],
        autoMixDisabled: false,
      },
    });

    expect(body).toContain(">Up Next</h3>");
    expect(body).toContain("Enable auto mix");
    expect(body).toMatch(/<input\b[^>]*\schecked(?=[=\s/>])/);
    expect(body).toContain("Mix Track One");
    expect(body.indexOf("Seed Track")).toBeLessThan(body.indexOf("Up Next"));
    expect(body.indexOf("Up Next")).toBeLessThan(body.indexOf("Enable auto mix"));
    expect(body.indexOf("Enable auto mix")).toBeLessThan(body.indexOf("Mix Track One"));
  });

  it("hides Up Next tracks while keeping the unchecked toggle when Auto Mix is disabled", () => {
    const { body } = render(AlbumPlayerQueue, {
      props: {
        open: true,
        rows: [row({ index: 0, path: "ytm:seed", title: "Seed Track", active: true })],
        upNext: [row({ index: 0, path: "ytm:mix1", title: "Hidden Mix Track" })],
        autoMixDisabled: true,
      },
    });

    expect(body).toContain(">Up Next</h3>");
    expect(body).toContain("Enable auto mix");
    expect(body).not.toMatch(/<input\b[^>]*\schecked(?=[=\s/>])/);
    expect(body).not.toContain("Hidden Mix Track");
  });

  it("renders centered inline LoadingSpinner while Up Next suggestions are loading", () => {
    const { body } = render(AlbumPlayerQueue, {
      props: {
        open: true,
        rows: [row({ index: 0, path: "ytm:seed", title: "Seed Track", active: true })],
        upNext: [],
        autoMixDisabled: false,
        autoMixLoading: true,
      },
    });

    expect(body).toContain('role="status"');
    expect(body).toContain("justify-center");
    expect(body).toContain("inline-flex");
    expect(body).toContain("Loading suggestions ../\\..");
  });

  it("uses ephemeral ytm-search artwork URLs for Up Next YTM rows and canonical URLs for queued/local rows", () => {
    const { body } = render(AlbumPlayerQueue, {
      props: {
        open: true,
        rows: [
          row({ index: 0, path: "ytm:acct1:queuedVid", coverId: "cov-queued", active: true }),
        ],
        upNext: [
          row({ index: 0, path: "ytm:acct1:autoVid1", coverId: "cov-auto1" }),
          row({ index: 1, path: "/local/song.flac", coverId: "cov-local1" }),
        ],
      },
    });

    expect(body).toContain('src="/art/cov-queued?s=64"');
    expect(body).toContain('src="/art/ytm-search/autoVid1?s=64"');
    expect(body).not.toContain('src="/art/cov-auto1?s=64"');
    expect(body).toContain('src="/art/cov-local1?s=64"');
  });

  it("renders album covers as drag-reorder handles on queue rows without six-dots icons", () => {
    const rows = [
      row({ index: 0, path: "/m/1.flac", title: "Track One", active: true }),
      row({ index: 1, path: "/m/2.flac", title: "Track Two", active: false }),
    ];

    const albumQueue = render(AlbumPlayerQueue, {
      props: { open: true, rows },
    });
    expect(albumQueue.body).toContain(
      'aria-label="Click to play or drag to reorder Track One, position 1 of 2',
    );
    expect(albumQueue.body).toContain('data-drag-key="/m/1.flac#0"');

    const dockQueue = render(QueueWindow, {
      props: { rows },
    });
    expect(dockQueue.body).toContain(
      'aria-label="Click to play or drag to reorder Track Two, position 2 of 2',
    );
    expect(dockQueue.body).toContain('data-drag-key="/m/2.flac#0"');
    expect(dockQueue.body).not.toContain("DotsSixVertical");
    expect(albumQueue.body).toContain('role="listitem"');
    expect(albumQueue.body.match(/data-pick/g)?.length).toBeGreaterThanOrEqual(4);
    expect(dockQueue.body.match(/data-pick/g)?.length).toBeGreaterThanOrEqual(4);
  });

  it("renders Remove from queue instead of Play selected and Add to queue for queue selections", () => {
    const state = new TrackSelection();
    state.pick(0);
    state.pick(1, true);
    activeSelection.set(
      selectedTracks(
        state,
        {
          scope: "queue",
          rows: [row({ index: 0, path: "/m/1.flac" }), row({ index: 1, path: "/m/2.flac" })],
          play: () => {},
          removeFromQueue: () => {},
        },
        () => state.clear(),
      ),
    );
    try {
      const queueBar = render(SelectionBar, { props: { expanded: false, append: () => {} } });
      expect(queueBar.body).toContain("Remove from queue");
      expect(queueBar.body).toContain('aria-label="More"');
      expect(queueBar.body).not.toContain("Play selected");
      expect(queueBar.body).not.toContain("Add to queue");

      activeSelection.set(
        selectedTracks(
          state,
          {
            scope: "upNext",
            rows: [row({ index: 0, path: "ytm:u1" }), row({ index: 1, path: "ytm:u2" })],
            play: () => {},
          },
          () => state.clear(),
        ),
      );
      const upNextBar = render(SelectionBar, { props: { expanded: true, append: () => {} } });
      expect(upNextBar.body).toContain("Play selected");
      expect(upNextBar.body).toContain("Add to queue");
      expect(upNextBar.body).not.toContain("Remove from queue");
    } finally {
      activeSelection.set(null);
    }
  });

  it("ignores Shift-drag for reorder and collapses/expands selected group on bare LMB drag", async () => {
    let queue = [
      row({ index: 0, path: "/m/a.flac", title: "A" }),
      row({ index: 1, path: "/m/b.flac", title: "B" }),
      row({ index: 2, path: "/m/c.flac", title: "C" }),
      row({ index: 3, path: "/m/d.flac", title: "D" }),
    ];

    let selected = [0, 2];
    let draggingGroup = false;
    let draggedGroupKey: string | null = null;
    let committedPaths: readonly string[] = [];
    const handle = new TrackSelectionHandle();
    handle.attach({
      selectedIndices: () => [...selected],
      clear: () => {
        selected = [];
      },
      setDraggingGroup: (active, key = null) => {
        draggingGroup = active;
        draggedGroupKey = active ? key : null;
      },
      commitGroupReorder: (paths, nextIndices) => {
        draggingGroup = false;
        draggedGroupKey = null;
        committedPaths = paths;
        selected = [...nextIndices];
      },
    });

    const singleMoves: Array<[number, number]> = [];
    const groupMoves: Array<{ indices: number[]; to: number }> = [];
    let controller!: QueueDragController;

    const rowsEl = {
      querySelectorAll: () =>
        controller.keyList.map((key, idx) => ({
          dataset: { dragKey: key },
          getBoundingClientRect: () => ({ top: idx * 54, height: 52 }),
        })),
    } as unknown as HTMLElement;

    controller = new QueueDragController({
      initialRows: queue,
      selection: handle,
      getRows: () => queue,
      getRowsContainer: () => rowsEl,
      onMove: (from, to) => singleMoves.push([from, to]),
      onMoveGroup: (indices, to) => groupMoves.push({ indices, to }),
    });

    // Holding Shift prevents reorder drag from starting so trackList handles range selection.
    controller.startDrag(
      {
        button: 0,
        shiftKey: true,
        ctrlKey: false,
        metaKey: false,
        pointerId: 1,
        clientX: 20,
        clientY: 20,
        target: null,
        stopPropagation: () => {},
      } as unknown as PointerEvent,
      "/m/a.flac#0",
      0,
    );
    expect(controller.pressedKey).toBeNull();
    expect(controller.isGestureActive).toBe(false);

    // Releasing Shift and dragging selected row #0 moves [0, 2] as a collapsed group.
    controller.startDrag(
      {
        button: 0,
        shiftKey: false,
        ctrlKey: false,
        metaKey: false,
        pointerId: 2,
        clientX: 20,
        clientY: 26,
        target: null,
        stopPropagation: () => {},
      } as unknown as PointerEvent,
      "/m/a.flac#0",
      0,
    );
    expect(controller.pressedKey).toBe("/m/a.flac#0");

    // Cross drag threshold vertically -> enters group collapse + awaits tick.
    controller.onPointerMove({ clientX: 20, clientY: 34, buttons: 1 } as unknown as PointerEvent);
    await tick();
    expect(draggingGroup).toBe(true);
    expect(draggedGroupKey).toBe("/m/a.flac#0");
    expect(controller.activeGroupCount).toBe(2);
    expect(controller.displayRows.map((r) => r.path)).toEqual(["/m/a.flac", "/m/b.flac", "/m/d.flac"]);

    // Drag down past /m/d.flac to the end (slot 2 among remaining [/m/b, /m/d]).
    controller.onPointerMove({ clientX: 20, clientY: 140, buttons: 1 } as unknown as PointerEvent);
    controller.stopDrag(true);

    expect(draggingGroup).toBe(false);
    expect(draggedGroupKey).toBeNull();
    expect(singleMoves).toEqual([]);
    expect(groupMoves).toEqual([{ indices: [0, 2], to: 2 }]);
    expect(selected).toEqual([2, 3]);
    expect(committedPaths).toEqual(["/m/b.flac", "/m/d.flac", "/m/a.flac", "/m/c.flac"]);

    // Stale pre-move snapshot arriving before molo processes MoveQueueIndices must not revert displayRows.
    queue = queue.map((r) => ({ ...r }));
    controller.syncRows(queue);
    expect(controller.displayRows.map((r) => r.path)).toEqual([
      "/m/b.flac",
      "/m/d.flac",
      "/m/a.flac",
      "/m/c.flac",
    ]);

    // Matching moved snapshot is accepted cleanly once backend settles.
    const movedSnapshot = [
      row({ index: 0, path: "/m/b.flac", title: "B" }),
      row({ index: 1, path: "/m/d.flac", title: "D" }),
      row({ index: 2, path: "/m/a.flac", title: "A", active: true }),
      row({ index: 3, path: "/m/c.flac", title: "C" }),
    ];
    queue = movedSnapshot;
    controller.syncRows(movedSnapshot);
    expect(controller.displayRows[2].active).toBe(true);
    expect(selected).toEqual([2, 3]);
    controller.cleanup();
  });

  it("reorders within Up Next and hands off single or grouped Up Next drags into Queue via QueueDragController", async () => {
    let queue = [
      row({ index: 0, path: "/m/q0.flac", title: "Q0", active: true }),
      row({ index: 1, path: "/m/q1.flac", title: "Q1" }),
    ];
    let upNext = [
      row({ index: 0, path: "ytm:u0", title: "U0" }),
      row({ index: 1, path: "ytm:u1", title: "U1" }),
      row({ index: 2, path: "ytm:u2", title: "U2" }),
    ];

    let upNextSelected: number[] = [];
    let upNextCommitted: { paths: readonly string[]; indices: readonly number[] } | null = null;
    const upNextHandle = new TrackSelectionHandle();
    upNextHandle.attach({
      selectedIndices: () => [...upNextSelected],
      clear: () => {
        upNextSelected = [];
      },
      setDraggingGroup: () => {},
      commitGroupReorder: (paths, indices) => {
        upNextCommitted = { paths, indices };
        upNextSelected = [...indices];
      },
    });
    const queueHandle = new TrackSelectionHandle();

    const upNextMoves: Array<[number, number]> = [];
    const promoted: Array<{ indices: number[]; to: number }> = [];

    let queueCtrl!: QueueDragController;
    let upNextCtrl!: QueueDragController;

    const queueEl = {
      querySelectorAll: () =>
        queueCtrl.keyList.map((key, idx) => ({
          dataset: { dragKey: key },
          getBoundingClientRect: () => ({ top: idx * 54, height: 52 }),
        })),
    } as unknown as HTMLElement;

    const upNextEl = {
      querySelectorAll: () =>
        upNextCtrl.keyList.map((key, idx) => ({
          dataset: { dragKey: key },
          getBoundingClientRect: () => ({ top: 180 + idx * 54, height: 52 }),
        })),
    } as unknown as HTMLElement;

    const upNextDividerTop = 140;

    queueCtrl = new QueueDragController({
      initialRows: queue,
      selection: queueHandle,
      getRows: () => queue,
      getRowsContainer: () => queueEl,
      shouldCrossBottom: (cardCenterY) => cardCenterY >= upNextDividerTop + 14,
      onCrossBottom: (transfer) => upNextCtrl.adoptExternalDrag(transfer, false),
      onPromoteExternal: (indices, to) => {
        upNextHandle.clear();
        upNextCtrl.confirmExternalRemoval();
        promoted.push({ indices, to });
      },
      onCancelExternal: (preRows, sel) => {
        upNextCtrl.restoreFromCancelledExternal(preRows, sel);
      },
      onMove: () => {},
      onMoveGroup: () => {},
    });

    upNextCtrl = new QueueDragController({
      initialRows: upNext,
      selection: upNextHandle,
      getRows: () => upNext,
      getRowsContainer: () => upNextEl,
      allowSingleRow: true,
      shouldCrossTop: (cardCenterY) => cardCenterY < upNextDividerTop,
      onCrossTop: (transfer) => queueCtrl.adoptExternalDrag(transfer, true),
      onMove: (from, to) => upNextMoves.push([from, to]),
      onMoveGroup: () => {},
    });

    // 1. Reorder within Up Next without crossing into Queue.
    upNextCtrl.startDrag(
      {
        button: 0,
        shiftKey: false,
        ctrlKey: false,
        metaKey: false,
        pointerId: 1,
        clientX: 40,
        clientY: 314,
        stopPropagation: () => {},
      } as unknown as PointerEvent,
      "ytm:u2#0",
      2,
    );
    upNextCtrl.onPointerMove({ clientX: 40, clientY: 206, buttons: 1 } as PointerEvent);
    expect(upNextCtrl.dragging).toBe(true);
    upNextCtrl.stopDrag(true);
    expect(upNextMoves).toEqual([[2, 0]]);
    expect(promoted).toEqual([]);
    expect(upNextCtrl.displayRows.map((r) => r.path)).toEqual(["ytm:u2", "ytm:u0", "ytm:u1"]);

    // Sync settled Up Next order.
    upNext = [upNext[2], upNext[0], upNext[1]].map((r, i) => ({ ...r, index: i }));
    upNextCtrl.syncRows(upNext);

    // 2. Shift+select group [0, 2] and drag upward across divider into Queue slot 1.
    upNextSelected = [0, 2];
    upNextCtrl.startDrag(
      {
        button: 0,
        shiftKey: false,
        ctrlKey: false,
        metaKey: false,
        pointerId: 2,
        clientX: 40,
        clientY: 314,
        stopPropagation: () => {},
      } as unknown as PointerEvent,
      "ytm:u1#0",
      2,
    );
    upNextCtrl.onPointerMove({ clientX: 40, clientY: 260, buttons: 1 } as PointerEvent);
    await tick();
    expect(upNextCtrl.dragging).toBe(true);
    expect(upNextCtrl.activeGroupCount).toBe(2);

    // Move upward across Queue threshold -> hands off directly to QueueDragController.
    upNextCtrl.onPointerMove({ clientX: 40, clientY: 130, buttons: 1 } as PointerEvent);
    await tick();
    await Promise.resolve();
    expect(upNextCtrl.dragging).toBe(false);
    expect(queueCtrl.dragging).toBe(true);
    expect(queueCtrl.activeGroupCount).toBe(2);

    // Slide to slot 1 inside Queue (Q1 center = 80) and drop.
    queueCtrl.onPointerMove({ clientX: 40, clientY: 80, buttons: 1 } as PointerEvent);
    queueCtrl.stopDrag(true);

    expect(promoted).toEqual([{ indices: [0, 2], to: 1 }]);
    expect(upNextSelected).toEqual([]);
    expect(upNextCtrl.displayRows.map((r) => r.path)).toEqual(["ytm:u0"]);
    expect(queueCtrl.displayRows.map((r) => r.path)).toEqual([
      "/m/q0.flac",
      "ytm:u2",
      "ytm:u1",
      "/m/q1.flac",
    ]);

    // Stale snapshots before backend completes keep optimistic Queue order and clear after matching.
    queueCtrl.syncRows(queue.map((r) => ({ ...r })));
    expect(queueCtrl.displayRows.map((r) => r.path)).toEqual([
      "/m/q0.flac",
      "ytm:u2",
      "ytm:u1",
      "/m/q1.flac",
    ]);

    // 3. Returning back down from Queue restores Up Next and cancelling recovers pre-drag state.
    upNext = [{ ...upNext[1], index: 0 }];
    upNextCtrl.syncRows(upNext);
    queue = queueCtrl.displayRows;
    queueCtrl.syncRows(queue);

    upNextSelected = [0];
    upNextCtrl.startDrag(
      {
        button: 0,
        shiftKey: false,
        ctrlKey: false,
        metaKey: false,
        pointerId: 3,
        clientX: 40,
        clientY: 206,
        stopPropagation: () => {},
      } as unknown as PointerEvent,
      "ytm:u0#0",
      0,
    );
    upNextCtrl.onPointerMove({ clientX: 40, clientY: 120, buttons: 1 } as PointerEvent);
    await tick();
    await Promise.resolve();
    expect(queueCtrl.dragging).toBe(true);
    queueCtrl.stopDrag(false);
    expect(upNextCtrl.displayRows.map((r) => r.path)).toEqual(["ytm:u0"]);
    expect(upNextCommitted?.indices).toEqual([0]);

    queueCtrl.cleanup();
    upNextCtrl.cleanup();
  });

  it("matches AlbumPlayerQueue slide-out panel, spacing, cover bars, marquee, and slim scrollbar in QueueWindow", () => {
    const rows = [
      row({ index: 0, path: "/m/1.flac", title: "Earlier Track", active: false }),
      row({ index: 1, path: "/m/2.flac", title: "Now Playing Long Track", active: true }),
      row({ index: 2, path: "/m/3.flac", title: "Next Track", active: false }),
    ];

    const { body } = render(QueueWindow, {
      props: { open: true, rows, playing: true },
    });

    expect(body).toContain("inset-y-0 right-0");
    expect(body).toMatch(/<aside[^>]*class="[^"]*\bopen\b/);
    expect(body).not.toContain(">Queue</h2>");
    expect(body).not.toContain("Pin queue");
    expect(body).not.toContain("bg-line");
    expect(body).toContain("flex flex-col gap-0.5");
    expect(body).toContain("h-[52px]");
    expect(body).toContain("scroll-none");
    expect(body).toContain("[overflow-anchor:none]");
    expect(body).not.toContain("scroll-thin");
    expect(body).toContain('aria-current="true"');
    expect(body.match(/whitespace-nowrap/g)).toHaveLength(1);
    expect(body.match(/block truncate font-display/g)).toHaveLength(2);
    expect(body).toContain('data-cover-bars="random"');
    expect(body.match(/w-\[3\.5px\][^"]*bg-fg\b/g)).toHaveLength(6);

    const closed = render(QueueWindow, {
      props: { open: false, rows },
    });
    expect(closed.body).not.toContain("data-queue");

    const suppressed = render(QueueWindow, {
      props: {
        rows: [row({ index: 0, path: "/m/1.flac", title: "Now Playing", active: true })],
        playing: true,
        showCoverBars: false,
      },
    });
    expect(suppressed.body).not.toContain("data-cover-bars");
    expect(suppressed.body).not.toContain("place-items-center rounded-[6px]");
  });
});

describe("computeVirtualRange", () => {
  it("handles empty queues and SSR zero-height fallback", () => {
    expect(computeVirtualRange(0, 0, 500)).toEqual({
      start: 0,
      end: 0,
      topPad: 0,
      bottomPad: 0,
      totalHeight: 0,
    });

    const ssr = computeVirtualRange(50, 0, 0);
    expect(ssr.start).toBe(0);
    expect(ssr.end).toBe(24);
    expect(ssr.topPad).toBe(0);
    expect(ssr.bottomPad).toBe((50 - 24) * QUEUE_ROW_STEP);
    expect(ssr.totalHeight).toBe(50 * QUEUE_ROW_STEP - 2);
  });

  it("maintains exact total height across top, middle, and bottom windows", () => {
    const total = 100;
    const viewport = 400;
    for (const scrollTop of [0, 540, 2700, 5000]) {
      const r = computeVirtualRange(total, scrollTop, viewport);
      const renderedSpan = (r.end - r.start) * QUEUE_ROW_STEP - 2;
      expect(r.topPad + renderedSpan + r.bottomPad).toBe(r.totalHeight);
    }

    const mid = computeVirtualRange(100, 20 * QUEUE_ROW_STEP, 5 * QUEUE_ROW_STEP);
    expect(mid.start).toBe(15);
    expect(mid.end).toBe(30);
    expect(mid.topPad).toBe(15 * QUEUE_ROW_STEP);
    expect(mid.bottomPad).toBe(70 * QUEUE_ROW_STEP);

    const pastEnd = computeVirtualRange(10, 5000, 400);
    expect(pastEnd.start).toBe(10);
    expect(pastEnd.end).toBe(10);
    expect(pastEnd.topPad).toBe(10 * QUEUE_ROW_STEP);
    expect(pastEnd.bottomPad).toBe(0);
  });
});

describe("rowScrollTopForCenter", () => {
  it("clamps ends and centers middle rows", () => {
    expect(rowScrollTopForCenter(-1, 50, 400)).toBe(0);
    expect(rowScrollTopForCenter(0, 50, 400)).toBe(0);
    expect(rowScrollTopForCenter(20, 50, 400)).toBe(20 * QUEUE_ROW_STEP - 200 + QUEUE_ROW_HEIGHT / 2);
    const totalHeight = 50 * QUEUE_ROW_STEP - 2;
    expect(rowScrollTopForCenter(49, 50, 400)).toBe(totalHeight - 400);
  });
});

describe("queue display helpers", () => {
  it("gives duplicate paths distinct occurrence keys so rows never remount on reorder", () => {
    const rows = [
      row({ index: 0, path: "/m/a.flac" }),
      row({ index: 1, path: "/m/b.flac" }),
      row({ index: 2, path: "/m/a.flac" }),
    ];
    expect(queueRowKeys(rows)).toEqual(["/m/a.flac#0", "/m/b.flac#0", "/m/a.flac#1"]);

    const reordered = [rows[2], rows[0], rows[1]];
    expect(queueRowKeys(reordered)).toEqual(["/m/a.flac#0", "/m/a.flac#1", "/m/b.flac#0"]);
  });

  it("reindexes optimistic rows so play and menu calls address the displayed position", () => {
    const rows = [
      row({ index: 0, path: "/m/a.flac" }),
      row({ index: 1, path: "/m/b.flac" }),
      row({ index: 2, path: "/m/c.flac" }),
    ];
    const display = reindexQueueRows([rows[1], rows[2], rows[0]]);
    expect(display.map((r) => [r.path, r.index])).toEqual([
      ["/m/b.flac", 0],
      ["/m/c.flac", 1],
      ["/m/a.flac", 2],
    ]);
    expect(sameQueuePaths(rows, display)).toBe(false);
  });

  it("resolves the backend move for a held row when the queue shifted mid-drag", () => {
    const backend = [
      row({ index: 0, path: "/m/x.flac" }),
      row({ index: 1, path: "/m/a.flac" }),
      row({ index: 2, path: "/m/b.flac" }),
    ];
    const display = [backend[1], backend[2], backend[0]];
    // Held row already precedes its display successor in the backend list,
    // so dropping at the top needs no backend move.
    expect(resolveDragCommit(backend, display, "/m/a.flac#0", 0)).toEqual({ from: 1, to: 1 });
    expect(resolveDragCommit(backend, display, "/m/a.flac#0", 2)).toEqual({ from: 1, to: 2 });
  });
});

describe("sameQueueRows and applySnapshot queue sharing", () => {
  it("detects identical vs changed queue slices and reuses queue reference in applySnapshot", () => {
    const q1 = [row({ index: 0, path: "/m/1.flac", active: true })];
    const q2 = [row({ index: 0, path: "/m/1.flac", active: true })];
    const q3 = [row({ index: 0, path: "/m/1.flac", active: false })];
    const q4 = [row({ index: 0, path: "/m/1.flac", title: "Renamed", active: true })];

    expect(sameQueueRows(q1, q1)).toBe(true);
    expect(sameQueueRows(q1, q2)).toBe(true);
    expect(sameQueueRows(q1, q3)).toBe(false);
    expect(sameQueueRows(q1, q4)).toBe(false);
    expect(sameQueueRows(q1, [])).toBe(false);

    applySnapshot({ ...EMPTY, position: 1000, queue: q1 });
    const first = get(player).queue;
    applySnapshot({ ...EMPTY, position: 1250, queue: q2 });
    const second = get(player).queue;
    expect(second).toBe(first);

    applySnapshot({ ...EMPTY, position: 1500, queue: q3 });
    expect(get(player).queue).toBe(q3);
  });
});
