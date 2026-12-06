import { get } from "svelte/store";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const setPausedCall = vi.fn();
const togglePauseCall = vi.fn();

vi.mock("../../bindings/github.com/dlcuy22/molow/backend", () => ({
  PlayerService: {
    SetPaused: (paused: boolean) => setPausedCall(paused),
    TogglePause: () => togglePauseCall(),
  },
}));

import type {
  PlaybackSnapshot,
  QueueSnapshot,
  Snapshot,
} from "../../bindings/github.com/dlcuy22/molow/backend/models";
import {
  EMPTY,
  applyPlaybackSnapshot,
  applyQueueSnapshot,
  applySnapshot,
  commands,
  player,
} from "./store";

function makeSnap(state: string): Snapshot {
  return {
    ...EMPTY,
    state,
    path: "/music/track.flac",
    queue: [
      {
        path: "/music/track.flac",
        title: "Track",
        artist: "Artist",
        album: "Album",
        durationMs: 180000,
        coverId: "",
      },
    ],
    queueIdx: 0,
  };
}

describe("optimistic togglePause", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    setPausedCall.mockReset();
    togglePauseCall.mockReset();
    applySnapshot(makeSnap("playing"));
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("updates player state immediately before the engine responds", async () => {
    let resolveToggle!: () => void;
    setPausedCall.mockReturnValue(
      new Promise<void>((r) => {
        resolveToggle = r;
      }),
    );

    const p = commands.togglePause();
    expect(get(player).state).toBe("paused");
    expect(setPausedCall).toHaveBeenCalledWith(true);

    applySnapshot(makeSnap("paused"));
    resolveToggle();
    await p;

    expect(get(player).state).toBe("paused");
  });

  it("prevents flashing when toggling rapidly while an intermediate snapshot arrives", async () => {
    let resolveFirst!: () => void;
    let resolveSecond!: () => void;
    setPausedCall
      .mockReturnValueOnce(
        new Promise<void>((r) => {
          resolveFirst = r;
        }),
      )
      .mockReturnValueOnce(
        new Promise<void>((r) => {
          resolveSecond = r;
        }),
      );

    const observed: string[] = [];
    const unsub = player.subscribe((s) => observed.push(s.state));

    const p1 = commands.togglePause();
    expect(get(player).state).toBe("paused");

    const p2 = commands.togglePause();
    expect(get(player).state).toBe("playing");
    expect(setPausedCall).toHaveBeenNthCalledWith(1, true);
    expect(setPausedCall).toHaveBeenNthCalledWith(2, false);

    // Stale snapshot from the first toggle must not flash "paused".
    applySnapshot(makeSnap("paused"));
    expect(get(player).state).toBe("playing");

    resolveFirst();
    await p1;
    expect(get(player).state).toBe("playing");

    applySnapshot(makeSnap("playing"));
    resolveSecond();
    await p2;
    unsub();

    expect(observed).toEqual(["playing", "paused", "playing", "playing", "playing"]);
  });

  it("corrects the optimistic state when SetPaused fails", async () => {
    setPausedCall.mockRejectedValueOnce(new Error("engine unavailable"));

    await commands.togglePause();

    expect(get(player).state).toBe("playing");
    expect(get(player).error).toBe("engine unavailable");
  });

  it("holds optimistic state past 250ms and corrects after the settle window if the engine never transitions", async () => {
    setPausedCall.mockResolvedValueOnce(undefined);

    await commands.togglePause();
    expect(get(player).state).toBe("paused");

    // Stale pre-command snapshot at 300ms must not cause a premature flash.
    applySnapshot(makeSnap("playing"));
    vi.advanceTimersByTime(300);
    expect(get(player).state).toBe("paused");

    vi.advanceTimersByTime(1800);
    expect(get(player).state).toBe("playing");
  });
});

describe("split playback and queue snapshots", () => {
  beforeEach(() => {
    applySnapshot(makeSnap("playing"));
  });

  it("applyPlaybackSnapshot updates playback fields while preserving queue and upNext", () => {
    const initial = get(player);
    const prevQueue = initial.queue;
    const { queue: _q, upNext: _u, ...basePb } = EMPTY;
    const pb: PlaybackSnapshot = {
      ...basePb,
      state: "playing",
      path: "/music/track.flac",
      position: 4250,
      duration: 180000,
      queueIdx: 0,
    };

    applyPlaybackSnapshot(pb);

    const next = get(player);
    expect(next.position).toBe(4250);
    expect(next.queue).toBe(prevQueue);
    expect(next.queueIdx).toBe(0);
  });

  it("applyQueueSnapshot updates queue fields while preserving playback state", () => {
    const qs: QueueSnapshot = {
      queue: [
        ...makeSnap("playing").queue,
        {
          index: 1,
          path: "/music/track2.flac",
          name: "track2.flac",
          title: "Track 2",
          artist: "Artist",
          album: "Album",
          coverId: "",
          active: false,
        },
      ],
      queueIdx: 1,
      upNext: [],
      autoMixDisabled: true,
      autoMixLoading: false,
    };

    applyQueueSnapshot(qs);

    const next = get(player);
    expect(next.state).toBe("playing");
    expect(next.path).toBe("/music/track.flac");
    expect(next.queue).toHaveLength(2);
    expect(next.queueIdx).toBe(1);
    expect(next.autoMixDisabled).toBe(true);
  });
});
