import { describe, expect, it, vi } from "vitest";
import { dialogOut, hasActiveModal, scrimOut } from "./motion";

describe("modal exit transitions", () => {
  it("returns 160ms opacity and reverse-lift styles for scrimOut and dialogOut", () => {
    const scrimNode = {} as Element;
    const scrim = scrimOut(scrimNode);
    expect(scrim.duration).toBe(160);
    expect(scrim.css?.(0.5, 0.5)).toBe("opacity: 0.5;");

    const dialogNode = {} as Element;
    const dialog = dialogOut(dialogNode);
    expect(dialog.duration).toBe(160);
    expect(dialog.css?.(0.5, 0.5)).toBe(
      "opacity: 0.5; transform: translate3d(0, -2px, 0) scale(0.985);",
    );
  });

  it("drops exit duration to 0ms when prefers-reduced-motion matches", () => {
    vi.stubGlobal("window", {
      matchMedia: () => ({ matches: true }),
    });
    try {
      expect(scrimOut({} as Element).duration).toBe(0);
      expect(dialogOut({} as Element).duration).toBe(0);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("queries active non-closing modal dialogs cleanly when document is present", () => {
    expect(hasActiveModal()).toBe(false);
    const querySelector = vi.fn(() => ({}) as Element);
    vi.stubGlobal("document", { querySelector });
    try {
      expect(hasActiveModal()).toBe(true);
      expect(querySelector).toHaveBeenCalledWith(
        '[role="dialog"][aria-modal="true"]:not([data-closing="true"])',
      );
    } finally {
      vi.unstubAllGlobals();
    }
  });
});
