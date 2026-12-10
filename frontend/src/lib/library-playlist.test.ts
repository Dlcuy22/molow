import { get } from "svelte/store";
import { beforeEach, describe, expect, it, vi } from "vitest";

const createPlaylist = vi.fn();
const addToPlaylistMock = vi.fn();
const removeFromPlaylistMock = vi.fn();
const libraryFeed = vi.fn(async () => ({ shelves: [], cursor: "" }));
const playlistsFn = vi.fn(async () => []);
const showToast = vi.fn();

vi.mock("@wailsio/runtime", () => ({
  Events: { On: vi.fn(() => () => {}) },
}));

vi.mock("../../bindings/github.com/dlcuy22/molow/backend", () => ({
  PlayerService: {
    CreatePlaylist: (...a: unknown[]) => createPlaylist(...a),
    AddToPlaylist: (...a: unknown[]) => addToPlaylistMock(...a),
    RemoveFromPlaylist: (...a: unknown[]) => removeFromPlaylistMock(...a),
    LibraryFeed: () => libraryFeed(),
    Playlists: () => playlistsFn(),
  },
}));

vi.mock("./toast", () => ({
  showToast: (...a: unknown[]) => showToast(...a),
}));

import {
  activePlaylist,
  activePlaylistTracks,
  addToPlaylist,
  createPlaylistAndAdd,
  libraryId,
  libraryPlaylists,
  removeFromPlaylist,
} from "./library";

describe("createPlaylistAndAdd", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    libraryId.set("local:main");
    libraryPlaylists.set([]);
  });

  it("creates an empty playlist, trims the name, and refreshes the playlist store", async () => {
    const createdRaw = {
      id: "playlist:1",
      libraryId: "local:main",
      name: "Night Drive",
      description: "",
      trackCount: 0,
      coverId: "",
      coverIds: [],
      owned: true,
    };
    createPlaylist.mockResolvedValueOnce(createdRaw);
    playlistsFn.mockResolvedValueOnce([createdRaw] as never);

    const created = await createPlaylistAndAdd("  Night Drive  ", [], "unlisted");

    expect(createPlaylist).toHaveBeenCalledWith("local:main", "Night Drive", "unlisted");
    expect(addToPlaylistMock).not.toHaveBeenCalled();
    expect(created?.id).toBe("playlist:1");
    expect(get(libraryPlaylists).map((p) => p.name)).toEqual(["Night Drive"]);
    expect(showToast).not.toHaveBeenCalled();
  });

  it("ignores blank names without calling the backend", async () => {
    const created = await createPlaylistAndAdd("   ", []);
    expect(created).toBeNull();
    expect(createPlaylist).not.toHaveBeenCalled();
  });

  it("surfaces a toast and returns null when CreatePlaylist fails", async () => {
    createPlaylist.mockRejectedValueOnce("ytm: sign in to create playlists");

    const created = await createPlaylistAndAdd("Roadtrip", []);

    expect(created).toBeNull();
    expect(showToast).toHaveBeenCalledWith(
      expect.objectContaining({
        key: "playlist-create",
        label: "Sign in to create playlists",
      }),
    );
  });

  it("shows confirmation and duplicate toasts from addToPlaylist", async () => {
    const list = {
      id: "pl1",
      libraryId: "local:main",
      name: "Mix",
      description: "",
      trackCount: 1,
    };
    libraryPlaylists.set([list]);
    addToPlaylistMock.mockResolvedValueOnce(undefined);

    await addToPlaylist("pl1", ["track:1"]);
    expect(showToast).toHaveBeenLastCalledWith(
      expect.objectContaining({ key: "playlist-add", label: "Added to Mix" }),
    );

    addToPlaylistMock.mockRejectedValueOnce('ytm: already in "Mix"');
    await addToPlaylist("pl1", ["track:1"]);
    expect(showToast).toHaveBeenLastCalledWith(
      expect.objectContaining({ key: "playlist-add", label: 'Already in "Mix"' }),
    );
  });

  it("optimistically removes tracks from activePlaylistTracks and rolls back on error", async () => {
    const list = {
      id: "pl1",
      libraryId: "local:main",
      name: "Mix",
      description: "",
      trackCount: 2,
    };
    const tracks = [
      {
        ref: "t1",
        libraryId: "local:main",
        nativeId: "",
        title: "A",
        artist: "",
        album: "",
        trackNo: 0,
        durationMs: 0,
        coverId: "",
        liked: false,
        flags: 1,
      },
      {
        ref: "t2",
        libraryId: "local:main",
        nativeId: "",
        title: "B",
        artist: "",
        album: "",
        trackNo: 0,
        durationMs: 0,
        coverId: "",
        liked: false,
        flags: 1,
      },
    ];
    activePlaylist.set(list);
    activePlaylistTracks.set(tracks);
    libraryPlaylists.set([list]);

    removeFromPlaylistMock.mockResolvedValueOnce(undefined);
    await removeFromPlaylist(list, ["t1"]);
    expect(removeFromPlaylistMock).toHaveBeenCalledWith("local:main", "pl1", ["t1"]);
    expect(get(activePlaylistTracks).map((t) => t.ref)).toEqual(["t2"]);
    expect(get(libraryPlaylists)[0].trackCount).toBe(1);

    removeFromPlaylistMock.mockRejectedValueOnce("ytm: failed");
    await removeFromPlaylist({ ...list, trackCount: 1 }, ["t2"]);
    expect(get(activePlaylistTracks).map((t) => t.ref)).toEqual(["t2"]);
    expect(showToast).toHaveBeenLastCalledWith(
      expect.objectContaining({ key: "playlist-remove", label: "Failed" }),
    );
  });
});
