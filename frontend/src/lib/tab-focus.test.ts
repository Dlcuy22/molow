import { describe, expect, it } from "vitest";
import { installTabFocusRing, TAB_FOCUS_ATTR } from "./tab-focus";

function makeTarget() {
  const listeners = new Map<string, Set<EventListener>>();
  return {
    listeners,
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

function makeRoot() {
  const attrs = new Map<string, string>();
  return {
    attrs,
    has: (name: string) => attrs.has(name),
    setAttribute(name: string, value: string) {
      attrs.set(name, value);
    },
    removeAttribute(name: string) {
      attrs.delete(name);
    },
  };
}

describe("installTabFocusRing", () => {
  it("enables focus rings only on unmodified Tab or Shift+Tab", () => {
    const root = makeRoot();
    const target = makeTarget();
    const doc = Object.assign(makeTarget(), { hidden: false });

    const cleanup = installTabFocusRing(root, target, doc);

    expect(root.has(TAB_FOCUS_ATTR)).toBe(false);

    for (const ev of [
      { key: " ", altKey: false, ctrlKey: false, metaKey: false },
      { key: "Alt", altKey: true, ctrlKey: false, metaKey: false },
      { key: "Meta", altKey: false, ctrlKey: false, metaKey: true },
      { key: "OS", altKey: false, ctrlKey: false, metaKey: false },
      { key: "Tab", altKey: true, ctrlKey: false, metaKey: false },
      { key: "Tab", altKey: false, ctrlKey: true, metaKey: false },
      { key: "Tab", altKey: false, ctrlKey: false, metaKey: true },
      { key: "ArrowDown", altKey: false, ctrlKey: false, metaKey: false },
      { key: "a", altKey: false, ctrlKey: false, metaKey: false },
    ]) {
      target.emit("keydown", ev);
      expect(root.has(TAB_FOCUS_ATTR)).toBe(false);
    }

    target.emit("keydown", { key: "Tab", shiftKey: false, altKey: false, ctrlKey: false, metaKey: false });
    expect(root.has(TAB_FOCUS_ATTR)).toBe(true);

    target.emit("pointerdown");
    expect(root.has(TAB_FOCUS_ATTR)).toBe(false);

    target.emit("keydown", { key: "Tab", shiftKey: true, altKey: false, ctrlKey: false, metaKey: false });
    expect(root.has(TAB_FOCUS_ATTR)).toBe(true);

    target.emit("keydown", { key: "Alt" });
    expect(root.has(TAB_FOCUS_ATTR)).toBe(false);

    target.emit("keydown", { key: "Tab" });
    target.emit("keydown", { key: "Meta" });
    expect(root.has(TAB_FOCUS_ATTR)).toBe(false);

    target.emit("keydown", { key: "Tab" });
    target.emit("keydown", { key: "Escape" });
    expect(root.has(TAB_FOCUS_ATTR)).toBe(false);

    target.emit("keydown", { key: "Tab" });
    target.emit("blur");
    expect(root.has(TAB_FOCUS_ATTR)).toBe(false);

    target.emit("keydown", { key: "Tab" });
    doc.hidden = true;
    doc.emit("visibilitychange");
    expect(root.has(TAB_FOCUS_ATTR)).toBe(false);

    target.emit("keydown", { key: "Tab" });
    expect(root.has(TAB_FOCUS_ATTR)).toBe(true);

    cleanup();
    expect(root.has(TAB_FOCUS_ATTR)).toBe(false);
    target.emit("keydown", { key: "Tab" });
    expect(root.has(TAB_FOCUS_ATTR)).toBe(false);
  });
});
