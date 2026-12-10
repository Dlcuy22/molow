import { describe, expect, it } from "vitest";
import {
  capturePointer,
  classifyPendingDrag,
  moveItem,
  queueRowKeys,
  refreshDragSlots,
  reindexQueueRows,
  releasePointer,
  reorderFlip,
  resolveDragCommit,
  sameQueuePaths,
  stepSlotDrag,
  type PendingSlotDrag,
  type SlotMetric,
  type VerticalDragSession,
} from "./vertical-reorder";

describe("vertical-reorder helpers", () => {
  it("distinguishes tap slop, vertical drag threshold, and horizontal cancel", () => {
    const pending: PendingSlotDrag = {
      key: "0:/a.flac",
      index: 0,
      startX: 40,
      startY: 100,
      clientY: 100,
    };

    expect(classifyPendingDrag(pending, 42, 103)).toBe("wait");
    expect(classifyPendingDrag(pending, 41, 105)).toBe("start");
    expect(classifyPendingDrag(pending, 52, 102)).toBe("cancel");
  });

  it("moves items without mutating the source array", () => {
    const src = ["a", "b", "c", "d"];
    expect(moveItem(src, 0, 2)).toEqual(["b", "c", "a", "d"]);
    expect(moveItem(src, 3, 1)).toEqual(["a", "d", "b", "c"]);
    expect(moveItem(src, 1, 1)).toEqual(["a", "b", "c", "d"]);
    expect(moveItem(src, -1, 2)).toEqual(["a", "b", "c", "d"]);
    expect(src).toEqual(["a", "b", "c", "d"]);
  });

  it("picks nearest slot center and clamps drag bounds cleanly", () => {
    const session: VerticalDragSession = {
      key: "a",
      startY: 120,
      grabOffsetY: 20,
      height: 50,
      movedPx: 0,
      startIndex: 0,
      slots: [
        { key: "a", top: 100, height: 50, center: 125 },
        { key: "b", top: 158, height: 50, center: 183 },
        { key: "c", top: 216, height: 50, center: 241 },
      ],
    };

    const down = stepSlotDrag(session, 0, 185);
    expect(down.targetIdx).toBe(1);
    expect(down.translateY).toBe(185 - 20 - 158);
    expect(session.movedPx).toBe(65);

    const clampedTop = stepSlotDrag(session, 1, 0);
    expect(clampedTop.targetIdx).toBe(0);
    expect(clampedTop.translateY).toBe(-6);

    const clampedBottom = stepSlotDrag(session, 0, 999);
    expect(clampedBottom.targetIdx).toBe(2);
    expect(clampedBottom.translateY).toBe(6);
  });

  it("applies boundary hysteresis to prevent midpoint ping-pong", () => {
    const session: VerticalDragSession = {
      key: "a",
      startY: 120,
      grabOffsetY: 20,
      height: 50,
      movedPx: 0,
      startIndex: 0,
      slots: [
        { key: "a", top: 100, height: 50, center: 125 },
        { key: "b", top: 158, height: 50, center: 183 },
      ],
    };

    // Midpoint between 125 and 183 is 154; clientY=150 -> desiredCenter=155 (1px past midpoint).
    expect(stepSlotDrag(session, 0, 150).targetIdx).toBe(0);
    // Crossing cleanly past the deadband triggers the swap.
    expect(stepSlotDrag(session, 0, 156).targetIdx).toBe(1);
    // Jittering back to 150 from slot 1 stays on slot 1.
    expect(stepSlotDrag(session, 1, 150).targetIdx).toBe(1);
  });

  it("emits pure translate3d FLIP frames and skips dragged or stationary rows", () => {
    const fakeNode = (dragging = false) =>
      ({
        getAttribute: (name: string) => (name === "data-dragging" && dragging ? "true" : null),
      }) as unknown as Element;

    const anim = {
      from: { top: 100 } as DOMRect,
      to: { top: 158 } as DOMRect,
    };

    const active = reorderFlip(fakeNode(false), anim, true, 250);
    expect(active.duration).toBe(250);
    expect(active.css?.(0, 1)).toBe("transform: translate3d(0, -58px, 0);");
    expect(active.css?.(1, 0)).toBe("transform: translate3d(0, 0px, 0);");

    expect(reorderFlip(fakeNode(true), anim, true, 250).duration).toBe(0);
    expect(
      reorderFlip(fakeNode(false), { from: { top: 100 } as DOMRect, to: { top: 100.2 } as DOMRect }).duration,
    ).toBe(0);
  });

  it("assigns occurrence keys per path so duplicate paths stay distinct", () => {
    expect(queueRowKeys([{ path: "a" }, { path: "b" }, { path: "a" }, { path: "a" }])).toEqual([
      "a#0",
      "b#0",
      "a#1",
      "a#2",
    ]);
  });

  it("reindexes optimistic rows to their displayed positions", () => {
    const moved = reindexQueueRows([
      { path: "b", index: 1 },
      { path: "a", index: 0 },
      { path: "c", index: 2 },
    ]);
    expect(moved.map((r) => r.index)).toEqual([0, 1, 2]);
  });

  it("compares queue shape by path order only", () => {
    expect(sameQueuePaths([{ path: "a" }, { path: "b" }], [{ path: "a" }, { path: "b" }])).toBe(true);
    expect(sameQueuePaths([{ path: "a" }, { path: "b" }], [{ path: "b" }, { path: "a" }])).toBe(false);
    expect(sameQueuePaths([{ path: "a" }], [{ path: "a" }, { path: "b" }])).toBe(false);
  });

  it("resolves a drop against a backend list shifted by an insert before the held track", () => {
    const backend = [{ path: "x" }, { path: "a" }, { path: "b" }, { path: "c" }];
    const display = [{ path: "b" }, { path: "c" }, { path: "a" }];
    // Held "a" was at backend index 1; dropping after "c" means the end.
    expect(resolveDragCommit(backend, display, "a#0", 2)).toEqual({ from: 1, to: 3 });
  });

  it("anchors a drop before its successor when the backend gained a track after the held range", () => {
    const backend = [{ path: "a" }, { path: "b" }, { path: "c" }, { path: "y" }];
    const display = [{ path: "b" }, { path: "a" }, { path: "c" }];
    // Held "a" dropped before "c": backend move is 0 -> 1 (before c at 2).
    expect(resolveDragCommit(backend, display, "a#0", 1)).toEqual({ from: 0, to: 1 });
  });

  it("returns null when the held track disappeared from the backend list", () => {
    const backend = [{ path: "b" }, { path: "c" }];
    const display = [{ path: "b" }, { path: "a" }, { path: "c" }];
    expect(resolveDragCommit(backend, display, "a#0", 1)).toBeNull();
  });

  it("keeps the optimistic target when the backend list matches the display order", () => {
    const rows = [{ path: "a" }, { path: "b" }, { path: "c" }];
    expect(resolveDragCommit(rows, rows, "a#0", 2)).toEqual({ from: 0, to: 2 });
  });

  it("refreshes slot geometry from the container after a scroll", () => {
    const slots: SlotMetric[] = [{ key: "a", top: 100, height: 50, center: 125 }];
    const session: VerticalDragSession = {
      key: "a",
      startY: 120,
      grabOffsetY: 20,
      height: 50,
      movedPx: 0,
      startIndex: 0,
      slots,
    };
    const container = {
      querySelectorAll: () => [
        {
          dataset: { dragKey: "a" },
          getBoundingClientRect: () => ({ top: 40, height: 50 }),
        },
      ],
    } as unknown as Element;

    expect(refreshDragSlots(session, container, ":scope > div")).toBe(true);
    expect(session.slots[0].top).toBe(40);
    expect(session.slots[0].center).toBe(65);
  });

  it("guards pointer capture helpers for headless elements", () => {
    expect(capturePointer(null, 1)).toBe(false);
    expect(capturePointer({}, 1)).toBe(false);
    expect(capturePointer({ setPointerCapture: () => { throw new Error("nope"); } }, 1)).toBe(false);
    const held: number[] = [];
    expect(capturePointer({ setPointerCapture: (id: number) => held.push(id) }, 7)).toBe(true);
    expect(held).toEqual([7]);
    expect(() => releasePointer(null, 1)).not.toThrow();
    expect(() => releasePointer({}, 1)).not.toThrow();
    expect(() =>
      releasePointer({ releasePointerCapture: () => { throw new Error("gone"); } }, 1),
    ).not.toThrow();
  });
});
