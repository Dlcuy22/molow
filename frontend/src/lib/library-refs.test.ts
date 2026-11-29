import { beforeEach, describe, expect, it, vi } from "vitest";

const libraryAlbumTracksCall = vi.fn();
const ytmPlaylistTracksCall = vi.fn();

vi.mock("../../bindings/github.com/dlcuy22/molow/backend", () => ({
  PlayerService: {
    LibraryAlbumTracks: (id: string, name: string, artist: string) =>
      libraryAlbumTracksCall(id, name, artist),
    YTMPlaylistTracks: (playlistID: string) => ytmPlaylistTracksCall(playlistID),
  },
}));

import { albumRefs, libraryId } from "./library";
import type { Album } from "./types";

function makeAlbum(over: Partial<Album> = {}): Album {
  return {
    id: "album:1",
    libraryId: "local_1",
    name: "Album",
    artist: "Artist",
    coverId: "",
    songCount: 2,
    durationMs: 2000,
    year: 2020,
    ...over,
  };
}

describe("albumRefs", () => {
  beforeEach(() => {
    libraryAlbumTracksCall.mockReset();
    ytmPlaylistTracksCall.mockReset();
    libraryId.set("active_lib");
  });

  it("loads YTMPlaylistTracks and filters empty refs for transient ytm artist albums", async () => {
    ytmPlaylistTracksCall.mockResolvedValue([
      { ref: "ytm:v1" },
      { ref: "" },
      { ref: "ytm:v2" },
    ]);

    const refs = await albumRefs(makeAlbum({ id: "MPREb_123", libraryId: "ytm" }));

    expect(ytmPlaylistTracksCall).toHaveBeenCalledWith("MPREb_123");
    expect(libraryAlbumTracksCall).not.toHaveBeenCalled();
    expect(refs).toEqual(["ytm:v1", "ytm:v2"]);
  });

  it("uses LibraryAlbumTracks with the album libraryId and falls back to the active library", async () => {
    libraryAlbumTracksCall.mockResolvedValue([{ ref: "local:a.flac" }, { ref: "" }]);

    const direct = await albumRefs(makeAlbum({ libraryId: "local_9", name: "Record", artist: "Band" }));
    expect(libraryAlbumTracksCall).toHaveBeenCalledWith("local_9", "Record", "Band");
    expect(direct).toEqual(["local:a.flac"]);

    libraryAlbumTracksCall.mockResolvedValue([{ ref: "local:b.flac" }]);
    const fallback = await albumRefs(makeAlbum({ libraryId: "", name: "Record", artist: "Band" }));
    expect(libraryAlbumTracksCall).toHaveBeenCalledWith("active_lib", "Record", "Band");
    expect(fallback).toEqual(["local:b.flac"]);
  });
});
