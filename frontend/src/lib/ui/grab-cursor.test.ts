import { describe, expect, it } from "vitest";
import { acquireGrabCursor, GRAB_CURSOR_CLASS, type GrabCursorTarget } from "./grab-cursor";
import { disableWailsEdgeResize } from "../wails-cursor";

function makeTarget(): GrabCursorTarget & { classes: Set<string>; style: { cursor: string } } {
  const classes = new Set<string>();
  return {
    classes,
    style: { cursor: "ns-resize" },
    classList: {
      add: (token: string) => classes.add(token),
      remove: (token: string) => classes.delete(token),
    },
  };
}

describe("acquireGrabCursor", () => {
  it("toggles cursor-grabbing via refcount without mutating inline style.cursor", () => {
    const target = makeTarget();

    const releaseFirst = acquireGrabCursor(target);
    expect(target.classes.has(GRAB_CURSOR_CLASS)).toBe(true);
    expect(target.style.cursor).toBe("ns-resize");

    const releaseSecond = acquireGrabCursor(target);
    expect(target.classes.has(GRAB_CURSOR_CLASS)).toBe(true);

    // Releasing twice on one handle must not drop another active grab.
    releaseFirst();
    releaseFirst();
    expect(target.classes.has(GRAB_CURSOR_CLASS)).toBe(true);

    releaseSecond();
    expect(target.classes.has(GRAB_CURSOR_CLASS)).toBe(false);
    expect(target.style.cursor).toBe("ns-resize");
  });

  it("returns a safe no-op when no target exists", () => {
    const release = acquireGrabCursor(null);
    release();
  });
});

describe("disableWailsEdgeResize", () => {
  it("forces Wails edge-resize off initially and across later setResizable(true) calls", () => {
    const calls: boolean[] = [];
    const bridge = {
      setResizable: (value: boolean) => {
        calls.push(value);
      },
    };

    disableWailsEdgeResize(bridge);
    bridge.setResizable(true);
    disableWailsEdgeResize(bridge);
    bridge.setResizable(true);

    expect(calls).toEqual([false, false, false, false]);
  });
});
