import { describe, expect, it } from "vitest";
import { get } from "svelte/store";
import RepeatIcon from "./ui/RepeatIcon.svelte";
import { cycleRepeatMode, nextRepeatTarget, repeatLabel, showRepeatToast } from "./repeat";
import { clearToast, toasts } from "./toast";

describe("cycleRepeatMode", () => {
  it("cycles off -> all -> one -> off", () => {
    expect(cycleRepeatMode("off")).toBe("all");
    expect(cycleRepeatMode("all")).toBe("one");
    expect(cycleRepeatMode("one")).toBe("off");
  });
});

describe("nextRepeatTarget", () => {
  it("cycles from the server mode when no intent is pending", () => {
    expect(nextRepeatTarget(null, "off")).toBe("all");
    expect(nextRepeatTarget(null, "all")).toBe("one");
    expect(nextRepeatTarget(null, "one")).toBe("off");
  });

  it("cycles from the pending intent inside one snapshot window", () => {
    expect(nextRepeatTarget("all", "off")).toBe("one");
    expect(nextRepeatTarget("one", "off")).toBe("off");
  });
});

describe("showRepeatToast", () => {
  it("shows a tile card naming the requested mode, updated in place", () => {
    showRepeatToast("all");
    let cards = get(toasts);
    expect(cards).toHaveLength(1);
    expect(cards[0].kind).toBe("tile");
    expect(cards[0].label).toBe("Repeat queue");
    expect(cards[0].icon).toBe(RepeatIcon);
    expect(cards[0].iconProps).toEqual({ mode: "all" });

    showRepeatToast("one");
    cards = get(toasts);
    expect(cards).toHaveLength(1);
    expect(cards[0].label).toBe("Repeat one");
    expect(cards[0].icon).toBe(RepeatIcon);
    expect(cards[0].iconProps).toEqual({ mode: "one" });

    showRepeatToast("off");
    cards = get(toasts);
    expect(cards).toHaveLength(1);
    expect(cards[0].label).toBe("Repeat off");
    expect(cards[0].icon).toBe(RepeatIcon);
    expect(cards[0].iconProps).toEqual({ mode: "off" });

    clearToast(cards[0].id);
  });
});

describe("repeatLabel", () => {
  it("describes each repeat mode", () => {
    expect(repeatLabel("off")).toBe("Repeat off");
    expect(repeatLabel("all")).toBe("Repeat queue");
    expect(repeatLabel("one")).toBe("Repeat one");
  });
});
