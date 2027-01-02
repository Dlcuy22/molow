import { get } from "svelte/store";
import { describe, expect, it } from "vitest";
import { applyPlaybackSnapshot, applyQueueSnapshot, player } from "./store";

describe("playback snapshot artist credits", () => {
  it("clears previous artists when a new playback snapshot omits artists", () => {
    applyPlaybackSnapshot({
      state: "playing",
      path: "ytm:prev",
      title: "Cagayake!GIRLS",
      artist: "Ikuyo Kita",
      album: "",
      artistId: "UCikuyo",
      artists: [{ name: "Ikuyo Kita", id: "UCikuyo" }],
      coverId: "",
      coverMime: "",
      codec: "opus",
      container: "webm",
      position: 1000,
      duration: 180000,
      volume: 1,
      queueIdx: 0,
      shuffled: false,
      repeat: "off",
      decoder: "",
      decoderPref: "",
      backend: "",
      sampleRate: 48000,
      channels: 2,
      bitrateKbps: 128,
      error: "",
      preview: { active: false, path: "", position: 0, start: 0, end: 0, duration: 0 },
      autoMixDisabled: false,
      autoMixLoading: false,
      retrying: false,
      buffering: false,
      hasVideo: false,
      musicVideoId: "",
      seekLoading: false,
      seekTargetMs: 0,
      streamDownloadedBytes: 0,
      streamTotalBytes: 0,
    });
    expect(get(player).artists).toEqual([{ name: "Ikuyo Kita", id: "UCikuyo" }]);

    // Simulate a backend payload where artists is omitted (undefined) or null.
    applyPlaybackSnapshot({
      ...get(player),
      path: "ytm:next",
      title: "Sigh for Sigh",
      artist: "HOYO-MiX",
      artistId: "",
      artists: undefined,
    });
    expect(get(player).artist).toBe("HOYO-MiX");
    expect(get(player).artists).toBeUndefined();
  });

  it("refreshes queue rows when structured artists change", () => {
    const baseRow = {
      index: 0,
      path: "ytm:a",
      name: "Song",
      title: "Song",
      artist: "A, B",
      album: "",
      coverId: "",
      active: false,
    };
    applyQueueSnapshot({
      queue: [baseRow],
      queueIdx: 0,
      upNext: [],
      autoMixDisabled: false,
      autoMixLoading: false,
    });
    expect(get(player).queue[0].artists).toBeUndefined();

    applyQueueSnapshot({
      queue: [{ ...baseRow, artists: [{ name: "A", id: "UCa" }, { name: "B", id: "UCb" }] }],
      queueIdx: 0,
      upNext: [],
      autoMixDisabled: false,
      autoMixLoading: false,
    });
    expect(get(player).queue[0].artists).toEqual([
      { name: "A", id: "UCa" },
      { name: "B", id: "UCb" },
    ]);
  });
});
