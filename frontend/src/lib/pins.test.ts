import { describe, expect, it } from "vitest";
import { isPinned, orderPinned, togglePin, type Pin } from "./pins";

describe("isPinned", () => {
  it("reports membership", () => {
    const pins: Pin[] = [{ libraryId: "lib-1", kind: "album", id: "a" }];
    expect(isPinned(pins, "lib-1", "album", "a")).toBe(true);
    expect(isPinned(pins, "lib-1", "playlist", "a")).toBe(false);
    expect(isPinned(pins, "lib-1", "album", "b")).toBe(false);
  });
});

describe("togglePin", () => {
  it("adds and removes", () => {
    const at0: Pin[] = [];
    const after = togglePin(at0, { libraryId: "lib-1", kind: "album", id: "a" });
    expect(after.length).toBe(1);
    expect(togglePin(after, { libraryId: "lib-1", kind: "album", id: "a" })).toEqual([]);
  });

  it("appends, preserving order", () => {
    const pins: Pin[] = [{ libraryId: "lib-1", kind: "album", id: "a" }];
    const after = togglePin(pins, { libraryId: "lib-1", kind: "playlist", id: "b" });
    expect(after.map((p) => p.id)).toEqual(["a", "b"]);
  });
});

describe("orderPinned", () => {
  it("keeps pinned rows in front in pin order", () => {
    const items = [{ id: "a" }, { id: "b" }, { id: "c" }, { id: "d" }];
    const pins: Pin[] = [
      { libraryId: "lib-1", kind: "album", id: "c" },
      { libraryId: "lib-1", kind: "album", id: "a" },
    ];
    const ordered = orderPinned(
      items,
      pins,
      "lib-1",
      (row) => ({ kind: "album", id: row.id }),
    );
    expect(ordered.map((r) => r.id)).toEqual(["c", "a", "b", "d"]);
  });

  it("ignores other libraries", () => {
    const items = [{ id: "a" }, { id: "b" }];
    const pins: Pin[] = [{ libraryId: "lib-2", kind: "album", id: "a" }];
    const ordered = orderPinned(
      items,
      pins,
      "lib-1",
      (row) => ({ kind: "album", id: row.id }),
    );
    expect(ordered.map((r) => r.id)).toEqual(["a", "b"]);
  });
});
