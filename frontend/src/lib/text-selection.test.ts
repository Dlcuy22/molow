import { describe, expect, it, vi } from "vitest";
import { render } from "svelte/server";
import { installSelectionClear, type SelectionLike } from "./text-selection";
import Marquee from "./ui/Marquee.svelte";

function makeTarget() {
  const listeners = new Map<string, Set<EventListener>>();
  return {
    addEventListener(type: string, listener: EventListener) {
      let set = listeners.get(type);
      if (!set) {
        set = new Set();
        listeners.set(type, set);
      }
      set.add(listener);
    },
    removeEventListener(type: string, listener: EventListener) {
      listeners.get(type)?.delete(listener);
    },
    emit(type: string, event: Record<string, unknown> = {}) {
      for (const fn of listeners.get(type) ?? []) {
        fn(event as unknown as Event);
      }
    },
  };
}

describe("installSelectionClear", () => {
  it("clears non-collapsed selection when clicking outside selectable text", () => {
    const target = makeTarget();
    const removeAllRanges = vi.fn();
    let sel: SelectionLike | null = { isCollapsed: false, removeAllRanges };

    const cleanup = installSelectionClear(target, () => sel);

    target.emit("pointerdown", {
      target: { closest: () => null },
    });
    expect(removeAllRanges).toHaveBeenCalledTimes(1);

    // Collapsed selection triggers no removal.
    sel = { isCollapsed: true, removeAllRanges };
    target.emit("pointerdown", {
      target: { closest: () => null },
    });
    expect(removeAllRanges).toHaveBeenCalledTimes(1);

    // Null target (e.g. window chrome) still clears active selection.
    sel = { isCollapsed: false, removeAllRanges };
    target.emit("pointerdown", { target: null });
    expect(removeAllRanges).toHaveBeenCalledTimes(2);

    cleanup();
    target.emit("pointerdown", { target: null });
    expect(removeAllRanges).toHaveBeenCalledTimes(2);
  });

  it("preserves selection when pointerdown targets inside selectable text", () => {
    const target = makeTarget();
    const removeAllRanges = vi.fn();
    const sel: SelectionLike = { isCollapsed: false, removeAllRanges };

    installSelectionClear(target, () => sel);

    const selectableNode = {
      closest: (selector: string) => (selector.includes(".select-text") ? selectableNode : null),
    };
    target.emit("pointerdown", { target: selectableNode });
    expect(removeAllRanges).not.toHaveBeenCalled();

    // Child text node whose parentElement is selectable should also preserve selection.
    target.emit("pointerdown", { target: { parentElement: selectableNode } });
    expect(removeAllRanges).not.toHaveBeenCalled();
  });
});

describe("Marquee selectable mode", () => {
  it("marks only the selectable text span and omits hover title tooltip when selectable is enabled", () => {
    const copyable = render(Marquee, { props: { text: "Track Title", selectable: true } });
    expect(copyable.body).toContain("select-text cursor-text");
    expect(copyable.body).not.toContain('title="Track Title"');

    const defaultMode = render(Marquee, { props: { text: "Queue Title" } });
    expect(defaultMode.body).not.toContain("select-text");
    expect(defaultMode.body).toContain('title="Queue Title"');
  });
});
