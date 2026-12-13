import { describe, expect, it } from "vitest";
import { render } from "svelte/server";
import type { Playlist, Track } from "../types";
import PlaylistView from "./PlaylistView.svelte";

function track(n: number): Track {
  return {
    ref: "ytm:lib:" + n,
    libraryId: "lib",
    nativeId: String(n),
    title: "Track " + n,
    artist: "Artist",
    album: "Album",
    durationMs: 180_000,
    coverId: "",
    liked: false,
    flags: 0,
    trackNo: n,
  };
}

const playlist: Playlist = {
  id: "playlist:1",
  libraryId: "lib",
  name: "Big Mix",
  description: "",
  trackCount: 120,
};

describe("PlaylistView virtualization", () => {
  it("renders only the initial window when many tracks are present", () => {
    const tracks = Array.from({ length: 120 }, (_, i) => track(i + 1));
    const { body } = render(PlaylistView, { props: { playlist, tracks } });

    expect(body).toContain("Track 1");
    expect(body).not.toContain("Track 120");
    expect(body).not.toContain("Track 90");
  });
});
