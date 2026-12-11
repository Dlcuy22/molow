import { describe, expect, it } from "vitest";
import { get } from "svelte/store";
import { nextShuffleTarget, showShuffleToast } from "./shuffle";
import ShuffleIcon from "./ui/ShuffleIcon.svelte";
import { clearToast, toasts } from "./toast";

describe("showShuffleToast", () => {
  it("shows a tile card naming the requested state, updated in place", () => {
    showShuffleToast(true);
    let cards = get(toasts);
    expect(cards).toHaveLength(1);
    expect(cards[0].kind).toBe("tile");
    expect(cards[0].label).toBe("Shuffle on");
    expect(cards[0].icon).toBe(ShuffleIcon);
    expect(cards[0].iconProps).toEqual({ active: true });

    showShuffleToast(false);
    cards = get(toasts);
    expect(cards).toHaveLength(1);
    expect(cards[0].label).toBe("Shuffle off");
    expect(cards[0].iconProps).toEqual({ active: false });

    clearToast(cards[0].id);
  });
});

describe("nextShuffleTarget", () => {
  it("turns shuffle on from a server value of false", () => {
    expect(nextShuffleTarget(null, false)).toBe(true);
  });

  it("turns shuffle off from a server value of true", () => {
    expect(nextShuffleTarget(null, true)).toBe(false);
  });

  it("flips the pending intent, so a fast double press lands on then off", () => {
    // The server has not moved yet: both presses see shrunk state where the
    // snapshot still says false. The intent is what lets the second one flip.
    const server = false;
    const first = nextShuffleTarget(null, server);
    expect(first).toBe(true);

    const second = nextShuffleTarget(first, server);
    expect(second).toBe(false);
  });

  it("keeps flipping while the intent is ahead of the server", () => {
    let intent: boolean | null = null;
    const server = true;
    const seq: boolean[] = [];
    for (let i = 0; i < 3; i++) {
      intent = nextShuffleTarget(intent, server);
      seq.push(intent);
    }
    expect(seq).toEqual([false, true, false]);
  });
});
