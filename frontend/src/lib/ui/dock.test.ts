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
  hasVideo: false,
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
});
