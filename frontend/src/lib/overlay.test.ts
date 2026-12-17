import { describe, expect, it } from "vitest";
import { get } from "svelte/store";
import { showOverlayToast } from "./overlay";
import OverlayIcon from "./ui/OverlayIcon.svelte";
import { clearToast, toasts } from "./toast";

describe("showOverlayToast", () => {
  it("shows a tile card naming the requested state, updated in place", () => {
    showOverlayToast(true);
    let cards = get(toasts);
    expect(cards).toHaveLength(1);
    expect(cards[0].kind).toBe("tile");
    expect(cards[0].label).toBe("Overlay ON");
    expect(cards[0].icon).toBe(OverlayIcon);
    expect(cards[0].iconProps).toEqual({ active: true });

    showOverlayToast(false);
    cards = get(toasts);
    expect(cards).toHaveLength(1);
    expect(cards[0].label).toBe("Overlay OFF");
    expect(cards[0].iconProps).toEqual({ active: false });

    clearToast(cards[0].id);
  });
});
