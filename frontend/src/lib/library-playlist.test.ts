import { get } from "svelte/store";
import { beforeEach, describe, expect, it, vi } from "vitest";

const createPlaylist = vi.fn();
const addToPlaylist = vi.fn();
const libraryFeed = vi.fn(async () => ({ shelves: [], cursor: "" }));
const playlistsFn = vi.fn(async () => []);
const showToast = vi.fn();

vi.mock("@wailsio/runtime", () => ({
  Events: { On: vi.fn(() => () => {}) },
}));

vi.mock("../../bindings/github.com/dlcuy22/molow/backend", () => ({
  PlayerService: {
    CreatePlaylist: (...a: unknown[]) => createPlaylist(...a),
    AddToPlaylist: (...a: unknown[]) => addToPlaylist(...a),
    LibraryFeed: () => libraryFeed(),
    Playlists: () => playlistsFn(),
  },
}));

vi.mock("./toast", () => ({
  showToast: (...a: unknown[]) => showToast(...a),
}));

import { createPlaylistAndAdd, libraryId, libraryPlaylists } from "./library";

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

    const created = await createPlaylistAndAdd("  Night Drive  ", []);

    expect(createPlaylist).toHaveBeenCalledWith("local:main", "Night Drive");
    expect(addToPlaylist).not.toHaveBeenCalled();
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
});
