import { describe, expect, it, vi } from "vitest";
import {
  computeSyncAction,
  estimateAudioMs,
  isAudioSeekJump,
  releaseVideoElement,
  shouldClearVideoWaiting,
  shouldExecuteVideoSeek,
  supportsPlaybackRateSync,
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

  it("avoids rate nudges and widens hard-seek threshold when rate sync is disabled", () => {
    expect(computeSyncAction(10_500, 10.0, true, false)).toEqual({
      kind: "none",
      playbackRate: 1,
    });
    expect(computeSyncAction(11_200, 10.0, true, false)).toEqual({
      kind: "seek",
      targetSec: 11.2,
      playbackRate: 1,
    });
  });
});

describe("supportsPlaybackRateSync", () => {
  it("disables rate nudging on Linux WebKitGTK and keeps it elsewhere", () => {
    expect(
      supportsPlaybackRateSync(
        "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/60.5 Safari/605.1.15",
      ),
    ).toBe(false);
    expect(
      supportsPlaybackRateSync(
        "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36 Edg/130.0.0.0",
      ),
    ).toBe(true);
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

  it("defers when baseUrl is null and prefixes loopback HTTP baseUrl", () => {
    expect(videoStreamUrl("ytm:BFSmN6fQ_04", "480p", null)).toBeNull();
    expect(videoStreamUrl("ytm:BFSmN6fQ_04", "480p", "http://127.0.0.1:41234/abc/")).toBe(
      "http://127.0.0.1:41234/abc/video/ytm%3ABFSmN6fQ_04?q=480p",
    );
  });

  it("returns null when track hasVideo is false (songs)", () => {
    expect(videoStreamUrl("ytm:fNiVZZSg3r4", "720p", "", false)).toBeNull();
    expect(videoStreamUrl("ytm:fNiVZZSg3r4", "720p", "http://127.0.0.1:41234/abc/", false)).toBeNull();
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

describe("isAudioSeekJump", () => {
  it("ignores normal continuous playback progress and pause/resume jitter", () => {
    expect(isAudioSeekJump(1_000, 10_000, true, 1_260, 10_250)).toBe(false);
    expect(isAudioSeekJump(5_000, 10_000, false, 5_000, 12_000)).toBe(false);
  });

  it("detects forward and backward seek jumps", () => {
    expect(isAudioSeekJump(1_000, 10_000, true, 20_000, 10_050)).toBe(true);
    expect(isAudioSeekJump(20_000, 10_000, false, 5_000, 10_100)).toBe(true);
  });
});

describe("shouldExecuteVideoSeek", () => {
  it("bypasses cooldown and active seeking on audio jumps", () => {
    expect(
      shouldExecuteVideoSeek({
        readyState: 4,
        seeking: true,
        targetSec: 20,
        lastSeekAtMs: 9_800,
        lastSeekTargetSec: 1,
        nowMs: 10_200,
        cooldownMs: 3000,
        pendingAudioJump: true,
      }),
    ).toBe(true);
  });

  it("retargets an in-flight seek when the target shifts >= 1.5s", () => {
    expect(
      shouldExecuteVideoSeek({
        readyState: 2,
        seeking: true,
        targetSec: 20,
        lastSeekAtMs: 9_500,
        lastSeekTargetSec: 1,
        nowMs: 10_000,
        cooldownMs: 3000,
        pendingAudioJump: false,
      }),
    ).toBe(true);
  });

  it("enforces cooldown for ordinary drift corrections", () => {
    expect(
      shouldExecuteVideoSeek({
        readyState: 4,
        seeking: false,
        targetSec: 11.2,
        lastSeekAtMs: 9_000,
        lastSeekTargetSec: 1.0,
        nowMs: 10_200,
        cooldownMs: 3000,
        pendingAudioJump: false,
      }),
    ).toBe(false);
    expect(
      shouldExecuteVideoSeek({
        readyState: 4,
        seeking: false,
        targetSec: 11.2,
        lastSeekAtMs: 6_000,
        lastSeekTargetSec: 1.0,
        nowMs: 10_200,
        cooldownMs: 3000,
        pendingAudioJump: false,
      }),
    ).toBe(true);
  });
});

describe("shouldClearVideoWaiting", () => {
  it("clears stuck buffering when playback advances even at readyState 2", () => {
    expect(
      shouldClearVideoWaiting({
        waiting: true,
        playing: true,
        paused: false,
        seeking: false,
        readyState: 2,
        currentTimeSec: 151.1,
        waitingAtSec: 151.0,
      }),
    ).toBe(true);
  });

  it("keeps buffering visible when genuinely stalled at readyState 2 or seeking", () => {
    expect(
      shouldClearVideoWaiting({
        waiting: true,
        playing: true,
        paused: false,
        seeking: false,
        readyState: 2,
        currentTimeSec: 151.01,
        waitingAtSec: 151.0,
      }),
    ).toBe(false);
    expect(
      shouldClearVideoWaiting({
        waiting: true,
        playing: true,
        paused: false,
        seeking: true,
        readyState: 4,
        currentTimeSec: 152.0,
        waitingAtSec: 151.0,
      }),
    ).toBe(false);
  });
});
