import { describe, expect, it } from "vitest";
import { FLAG_LIKEABLE, FLAG_PLAYABLE, type Album, type Playlist, type Track } from "../types";
import { menuItemsFor, type MenuDeps } from "./menu-items";
import type { MenuTarget } from "./context-menu.svelte";

function track(over: Partial<Track> = {}): Track {
  return {
    ref: "/music/a.flac",
    libraryId: "local:test",
    nativeId: "a.flac",
    title: "A",
    artist: "Artist",
    album: "Album",
    durationMs: 1000,
    coverId: "",
    liked: false,
    flags: FLAG_PLAYABLE | FLAG_LIKEABLE,
    trackNo: 1,
    ...over,
  };
}

function playlist(over: Partial<Playlist> = {}): Playlist {
  return {
    id: "playlist:1",
    libraryId: "local:test",
    name: "Mix",
    description: "",
    trackCount: 3,
    ...over,
  };
}

const album: Album = {
  id: "album:1",
  libraryId: "local:test",
  name: "Album",
  artist: "Artist",
  coverId: "",
  songCount: 2,
  durationMs: 2000,
  year: 2020,
};

function deps(over: Partial<MenuDeps> = {}): MenuDeps {
  return {
    playlists: [],
    next: () => {},
    last: () => {},
    like: () => {},
    addToPlaylist: () => {},
    albumRefs: async () => [],
    play: () => {},
    openAlbum: () => {},
    openPlaylist: () => {},
    renamePlaylist: () => {},
    deletePlaylist: () => {},
    openLibrary: (_id: string) => {},
    editLibrary: (_id: string) => {},
    rescanLibrary: (_id: string) => {},
    removeLibrary: (_id: string) => {},
    ...over,
  };
}

function labels(items: ReturnType<typeof menuItemsFor>): string[] {
  return items.filter((i) => i.kind === "item").map((i) => i.label ?? "");
}

describe("menuItemsFor track", () => {
  const target = (t: Track): MenuTarget => ({
    kind: "track",
    id: t.ref,
    label: t.title,
    libraryId: t.libraryId,
    track: t,
  });

  it("offers the two queue rows and a like row", () => {
    expect(labels(menuItemsFor(target(track()), deps()))).toEqual([
      "Add to next",
      "Add to queue",
      "Like",
    ]);
  });

  it("names the outcome of the like row from the row's state", () => {
    const items = menuItemsFor(target(track({ liked: true })), deps());

    expect(labels(items)).toContain("Remove from Liked");
    expect(labels(items)).not.toContain("Like");
  });

  it("drops the like row when the library cannot like", () => {
    const items = menuItemsFor(target(track({ flags: FLAG_PLAYABLE })), deps());

    expect(labels(items)).not.toContain("Like");
  });

  it("disables the queue rows for a track with no playable ref", () => {
    const items = menuItemsFor(target(track({ flags: 0 })), deps());
    const queue = items.filter((i) => i.kind === "item" && i.label !== "Like");

    expect(queue.every((i) => i.disabled)).toBe(true);
  });

  it("names the single playlist instead of opening a submenu", () => {
    const items = menuItemsFor(target(track()), deps({ playlists: [playlist()] }));

    expect(labels(items)).toContain("Add to Mix");
  });

  it("lists every playlist when there is more than one", () => {
    const items = menuItemsFor(
      target(track()),
      deps({ playlists: [playlist(), playlist({ id: "playlist:2", name: "Drive" })] }),
    );

    expect(labels(items)).toContain("Mix");
    expect(labels(items)).toContain("Drive");
  });

  it("hides the playlist rows when the library has none", () => {
    const items = menuItemsFor(target(track()), deps());
    const queue = new Set(["Add to next", "Add to queue"]);

    expect(labels(items).filter((l) => l.startsWith("Add to") && !queue.has(l))).toEqual([]);
  });

  it("omits foreign and Liked Music playlists from track add targets", () => {
    const items = menuItemsFor(
      target(track()),
      deps({
        playlists: [
          playlist({ id: "pl-lm", name: "Liked Music", remoteId: "LM", owned: false }),
          playlist({ id: "pl-for", name: "Foreign Mix", remoteId: "PLfor", owned: false }),
          playlist({ id: "pl-own", name: "My Mix", remoteId: "PLown", owned: true }),
        ],
      }),
    );

    expect(labels(items)).toContain("Add to My Mix");
    expect(labels(items)).not.toContain("Liked Music");
    expect(labels(items)).not.toContain("Foreign Mix");
  });
});

describe("menuItemsFor playlist", () => {
  it("offers open, rename, pin and delete", () => {
    const list = playlist();
    const items = menuItemsFor(
      { kind: "playlist", id: list.id, label: list.name, libraryId: list.libraryId, playlist: list },
      deps(),
    );

    expect(labels(items)).toEqual(["Open", "Rename", "Pin", "Delete"]);
    expect(items.find((i) => i.label === "Delete")?.danger).toBe(true);
  });

  it("makes foreign playlists read-only with pin row", () => {
    const list = playlist({ remoteId: "PLforeign", owned: false });
    const items = menuItemsFor(
      { kind: "playlist", id: list.id, label: list.name, libraryId: list.libraryId, playlist: list },
      deps(),
    );

    expect(labels(items)).toEqual(["Open", "Pin", "Remove from library"]);
    expect(items.find((i) => i.label === "Remove from library")?.danger).toBe(true);
  });

  it("only offers Open and Pin on Liked Music", () => {
    const list = playlist({ remoteId: "LM", owned: false });
    const items = menuItemsFor(
      { kind: "playlist", id: list.id, label: list.name, libraryId: list.libraryId, playlist: list },
      deps(),
    );

    expect(labels(items)).toEqual(["Open", "Pin"]);
  });

  it("offers pin row on playlists", () => {
    const list = playlist();
    const items = menuItemsFor(
      { kind: "playlist", id: list.id, label: list.name, libraryId: list.libraryId, playlist: list },
      deps(),
    );
    expect(labels(items)).toContain("Pin");
  });

  it("flips pin label when already pinned", () => {
    const list = playlist();
    const items = menuItemsFor(
      { kind: "playlist", id: list.id, label: list.name, libraryId: list.libraryId, playlist: list },
      deps({ isPinned: () => true }),
    );
    expect(labels(items)).toContain("Unpin");
    expect(items.find((i) => i.label === "Unpin")?.checked).toBeUndefined();
  });

  it("offers Watch folder toggle on folder-backed playlists in local libraries", () => {
    const toggled: boolean[] = [];
    const list = playlist({ sourcePath: "/music/rock", watched: true });
    const items = menuItemsFor(
      { kind: "playlist", id: list.id, label: list.name, libraryId: list.libraryId, playlist: list },
      deps({
        libraryKindFor: () => "local",
        togglePlaylistWatch: (_pl, next) => toggled.push(next),
      }),
    );

    const watch = items.find((i) => i.label === "Watch folder");
    expect(watch?.checked).toBe(true);
    watch?.run?.();
    expect(toggled).toEqual([false]);
  });

  it("offers Watch remote playlist toggle on YTM playlists imported into local libraries", () => {
    const list = playlist({ remoteId: "PLytm", watched: false });
    const items = menuItemsFor(
      { kind: "playlist", id: list.id, label: list.name, libraryId: list.libraryId, playlist: list },
      deps({ libraryKindFor: () => "local" }),
    );

    const watch = items.find((i) => i.label === "Watch remote playlist");
    expect(watch?.checked).toBe(false);
  });

  it("omits watch toggles on plain local playlists and KindYTM libraries", () => {
    const plain = playlist();
    const plainItems = menuItemsFor(
      { kind: "playlist", id: plain.id, label: plain.name, libraryId: plain.libraryId, playlist: plain },
      deps({ libraryKindFor: () => "local" }),
    );
    expect(labels(plainItems)).toEqual(["Open", "Rename", "Pin", "Delete"]);

    const ytmList = playlist({ libraryId: "ytm:UC1", remoteId: "PLytm", watched: false });
    const ytmItems = menuItemsFor(
      { kind: "playlist", id: ytmList.id, label: ytmList.name, libraryId: ytmList.libraryId, playlist: ytmList },
      deps({ libraryKindFor: () => "ytm" }),
    );
    expect(labels(ytmItems)).toEqual(["Open", "Rename", "Pin", "Delete"]);
  });
});

describe("menuItemsFor catalogue", () => {
  it("offers open, play, queue rows and pin for an album", () => {
    const items = menuItemsFor(
      { kind: "catalogue", id: album.id, label: album.name, libraryId: album.libraryId, album },
      deps(),
    );

    expect(labels(items)).toEqual(["Open", "Play", "Add to next", "Add to queue", "Pin"]);
  });

  it("flips pin label when album is already pinned", () => {
    const items = menuItemsFor(
      { kind: "catalogue", id: album.id, label: album.name, libraryId: album.libraryId, album },
      deps({ isPinned: () => true }),
    );
    expect(labels(items)).toContain("Unpin");
    expect(items.find((i) => i.label === "Unpin")?.checked).toBeUndefined();
  });

  it("omits pin for transient ytm artist albums", () => {
    const ytmAlbum = { ...album, libraryId: "ytm" };
    const items = menuItemsFor(
      { kind: "catalogue", id: ytmAlbum.id, label: ytmAlbum.name, libraryId: ytmAlbum.libraryId, album: ytmAlbum },
      deps(),
    );
    expect(labels(items)).not.toContain("Pin");
    expect(labels(items)).not.toContain("Unpin");
  });
});

describe("menuItemsFor library", () => {
  it("offers open, edit, rescan, make default and remove", () => {
    const items = menuItemsFor(
      { kind: "library", id: "local:test", label: "Test", libraryId: "local:test" },
      deps(),
    );

    expect(labels(items)).toEqual(["Open", "Edit", "Rescan files", "Make default", "Remove from Molow"]);
  });

  it("uses Refresh library for ytm libraries", () => {
    const items = menuItemsFor(
      { kind: "library", id: "ytm_1", label: "YTM", libraryId: "ytm_1" },
      deps({ libraryKindFor: () => "ytm" }),
    );

    expect(labels(items)).toEqual(["Open", "Edit", "Refresh library", "Make default", "Remove from Molow"]);
  });

  it("marks default library with checked row", () => {
    const items = menuItemsFor(
      { kind: "library", id: "local:test", label: "Test", libraryId: "local:test" },
      deps({ isDefaultLibrary: (id) => id === "local:test" }),
    );
    expect(labels(items)).toContain("Default library");
    expect(items.find((i) => i.label === "Default library")?.checked).toBe(true);
  });

  it("offers Sign out on signed-in remote libraries without Re-sign in", () => {
    const signedOut: string[] = [];
    const items = menuItemsFor(
      { kind: "library", id: "ytm_1", label: "YTM", libraryId: "ytm_1" },
      deps({
        libraryKindFor: () => "ytm",
        libraryStatusFor: () => ({
          libraryId: "ytm_1",
          libraryName: "YTM",
          kind: "ytm",
          signedIn: true,
          expired: false,
        }),
        reSignInLibrary: () => {},
        signOutLibrary: (id) => signedOut.push(id),
      }),
    );

    expect(labels(items)).toEqual(["Open", "Edit", "Refresh library", "Make default", "Sign out", "Remove from Molow"]);
    items.find((i) => i.label === "Sign out")?.run?.();
    expect(signedOut).toEqual(["ytm_1"]);
  });

  it("offers Re-sign in and Sign out on expired remote libraries", () => {
    const reauth: string[] = [];
    const items = menuItemsFor(
      { kind: "library", id: "ytm_1", label: "YTM", libraryId: "ytm_1" },
      deps({
        libraryKindFor: () => "ytm",
        libraryStatusFor: () => ({
          libraryId: "ytm_1",
          libraryName: "YTM",
          kind: "ytm",
          signedIn: false,
          expired: true,
        }),
        reSignInLibrary: (id) => reauth.push(id),
        signOutLibrary: () => {},
      }),
    );

    expect(labels(items)).toEqual([
      "Open",
      "Edit",
      "Refresh library",
      "Make default",
      "Re-sign in",
      "Sign out",
      "Remove from Molow",
    ]);
    items.find((i) => i.label === "Re-sign in")?.run?.();
    expect(reauth).toEqual(["ytm_1"]);
  });

  it("offers Sign in on signed-out remote libraries without Sign out", () => {
    const items = menuItemsFor(
      { kind: "library", id: "ytm_1", label: "YTM", libraryId: "ytm_1" },
      deps({
        libraryKindFor: () => "ytm",
        libraryStatusFor: () => ({
          libraryId: "ytm_1",
          libraryName: "YTM",
          kind: "ytm",
          signedIn: false,
          expired: false,
        }),
        reSignInLibrary: () => {},
        signOutLibrary: () => {},
      }),
    );

    expect(labels(items)).toEqual(["Open", "Edit", "Refresh library", "Make default", "Sign in", "Remove from Molow"]);
  });
});
