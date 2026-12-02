import { describe, expect, it, vi } from "vitest";
import {
  computeSyncAction,
  estimateAudioMs,
  releaseVideoElement,
  videoStreamUrl,
} from "./video-sync";

describe("estimateAudioMs", () => {
  it("freezes at snapshot position when paused", () => {
    expect(estimateAudioMs(12_000, 1000, 1250, false)).toBe(12_000);
  });

  it("advances by elapsed time when playing", () => {
    expect(estimateAudioMs(12_000, 1000, 1180, true)).toBe(12_180);
  });
});

describe("computeSyncAction", () => {
  it("stays at 1x inside the deadband", () => {
    expect(computeSyncAction(10_040, 10.0, true)).toEqual({ kind: "none", playbackRate: 1 });
    expect(computeSyncAction(9_950, 10.0, true)).toEqual({ kind: "none", playbackRate: 1 });
  });

  it("nudges playbackRate smoothly for moderate drift", () => {
    const behind = computeSyncAction(10_200, 10.0, true);
    expect(behind.kind).toBe("rate");
    expect(behind.playbackRate).toBeGreaterThan(1);
    expect(behind.playbackRate).toBeLessThanOrEqual(1.06);

    const ahead = computeSyncAction(9_800, 10.0, true);
    expect(ahead.kind).toBe("rate");
    expect(ahead.playbackRate).toBeLessThan(1);
    expect(ahead.playbackRate).toBeGreaterThanOrEqual(0.94);
  });

  it("hard seeks when drift exceeds 400ms", () => {
    expect(computeSyncAction(10_500, 10.0, true)).toEqual({
      kind: "seek",
      targetSec: 10.5,
      playbackRate: 1,
    });
  });

  it("seeks paused video when user scrubs >= 150ms", () => {
    expect(computeSyncAction(25_000, 10.0, false)).toEqual({
      kind: "seek",
      targetSec: 25,
      playbackRate: 1,
    });
  });
});

describe("videoStreamUrl", () => {
  it("returns null for non-ytm tracks or off", () => {
    expect(videoStreamUrl("C:\\music\\song.mp3", "480p")).toBeNull();
    expect(videoStreamUrl("nd:lib:123", "480p")).toBeNull();
    expect(videoStreamUrl("ytm:BFSmN6fQ_04", "off")).toBeNull();
  });

  it("builds /video/ URL with quality query", () => {
    expect(videoStreamUrl("ytm:BFSmN6fQ_04", "480p")).toBe("/video/ytm%3ABFSmN6fQ_04?q=480p");
  });
});

describe("releaseVideoElement", () => {
  it("pauses, drops src, and calls load in order", () => {
    const calls: string[] = [];
    releaseVideoElement({
      pause: () => calls.push("pause"),
      removeAttribute: (name) => calls.push(`remove:${name}`),
      load: () => calls.push("load"),
    });
    expect(calls).toEqual(["pause", "remove:src", "load"]);
  });

  it("ignores missing methods in non-DOM test stubs", () => {
    const pause = vi.fn();
    expect(() => releaseVideoElement({ pause })).not.toThrow();
    expect(pause).toHaveBeenCalledOnce();
  });
});
