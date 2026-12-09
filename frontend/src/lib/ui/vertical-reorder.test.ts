import { describe, expect, it } from "vitest";
import {
  classifyPendingDrag,
  moveItem,
  reorderFlip,
  stepSlotDrag,
  type PendingSlotDrag,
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
});
