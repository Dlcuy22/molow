import { describe, expect, it } from "vitest";
import { cycleRepeatMode, nextRepeatTarget, repeatLabel } from "./repeat";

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

describe("repeatLabel", () => {
  it("describes each repeat mode", () => {
    expect(repeatLabel("off")).toBe("Repeat off");
    expect(repeatLabel("all")).toBe("Repeat queue");
    expect(repeatLabel("one")).toBe("Repeat one");
  });
});
