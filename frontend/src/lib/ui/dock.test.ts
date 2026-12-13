import { describe, expect, it } from "vitest";
import { render } from "svelte/server";
import type { Snapshot } from "../../../bindings/github.com/dlcuy22/molow/backend/models";
import Dock from "./Dock.svelte";

const emptySnap: Snapshot = {
  state: "stopped",
  path: "",
  title: "",
  artist: "",
  album: "",
  artistId: "",
  coverId: "",
  coverMime: "",
  codec: "",
  container: "",
  position: 0,
  duration: 0,
  volume: 1,
  queue: [],
  queueIdx: -1,
  shuffled: false,
  repeat: "off",
  decoder: "",
  decoderPref: "",
  backend: "",
  sampleRate: 0,
  channels: 0,
  error: "",
  preview: { active: false, path: "", position: 0, duration: 0, loop: false },
  upNext: [],
  autoMixDisabled: false,
  autoMixLoading: false,
  retrying: false,
  hasVideo: false,
  seekLoading: false,
  seekTargetMs: 0,
  streamDownloadedBytes: 0,
  streamTotalBytes: 0,
};

describe("Dock", () => {
  it("renders the Open Simple UI trigger when supported on Windows", () => {
    const { body } = render(Dock, {
      props: { snap: emptySnap, simpleUISupported: true },
    });

    expect(body).toContain('aria-label="Open Simple UI"');
    expect(body).toContain('title="Open Simple UI"');
  });

  it("hides the Open Simple UI trigger on unsupported platforms", () => {
    const { body } = render(Dock, {
      props: { snap: emptySnap, simpleUISupported: false },
    });

    expect(body).not.toContain('aria-label="Open Simple UI"');
  });

  it("replaces play/pause with spinner and download progress while seek buffering", () => {
    const { body } = render(Dock, {
      props: {
        snap: {
          ...emptySnap,
          state: "playing",
          path: "navidrome:lib1:song1",
          duration: 240_000,
          position: 10_000,
          seekLoading: true,
          seekTargetMs: 180_000,
          streamDownloadedBytes: 12 * 1024 * 1024,
          streamTotalBytes: 44 * 1024 * 1024,
        },
        simpleUISupported: false,
      },
    });

    expect(body).toContain('aria-label="Buffering seek target"');
    expect(body).toContain("12.0 / 44.0 MB");
    expect(body).not.toContain('aria-label="Pause"');
    expect(body).not.toContain('aria-label="Play"');
  });

  it("replaces play/pause with a spinner while connection retries run", () => {
    const { body } = render(Dock, {
      props: {
        snap: {
          ...emptySnap,
          state: "playing",
          path: "ytm:lib1:song1",
          duration: 240_000,
          retrying: true,
        },
        simpleUISupported: false,
      },
    });

    expect(body).toContain('aria-label="Retrying connection"');
    expect(body).not.toContain('aria-label="Pause"');
    expect(body).not.toContain('aria-label="Play"');
  });
});
