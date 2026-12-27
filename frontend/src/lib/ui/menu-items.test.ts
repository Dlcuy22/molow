import { describe, expect, it } from "vitest";
import DownloadSimpleIcon from "phosphor-svelte/lib/DownloadSimpleIcon";
import LinkIcon from "phosphor-svelte/lib/LinkIcon";
import ListPlusIcon from "phosphor-svelte/lib/ListPlusIcon";
import MusicNotesPlusIcon from "phosphor-svelte/lib/MusicNotesPlusIcon";
import QueueIcon from "phosphor-svelte/lib/QueueIcon";
import RowsPlusBottomIcon from "phosphor-svelte/lib/RowsPlusBottomIcon";
import { FLAG_LIKEABLE, FLAG_PLAYABLE, type Album, type Playlist, type Track } from "../types";
import { menuItemsFor, type MenuDeps } from "./menu-items";
import { activateMenuItem, type MenuTarget } from "./context-menu.svelte";
import RemoveDownloadIcon from "./RemoveDownloadIcon.svelte";

it("keeps selection until a More action is chosen, including playlist submenus", () => {
  let cleared = false;
  const items = menuItemsFor({
    kind:"track", label:"Group", id:"a", libraryId:"lib", selection:[track(), track()],
    moreOnly:true,
  }, deps({playlists:[playlist()]}));
  expect(items.map(item => item.label)).not.toContain("Play selected");
  expect(items.map(item => item.label)).not.toContain("Add to queue");
  const add = items.find(item => item.label === "Add to playlist")!;
  const clear = () => { cleared = true; };
  activateMenuItem(add, clear);
  expect(cleared).toBe(false);
  activateMenuItem(add.submenu!.items[0], clear);
  expect(cleared).toBe(true);
});

it("offers only applicable bulk likes and limits each action to 50 distinct changes", () => {
  const calls: string[][] = [];
  const actions = (selection: Track[]) => menuItemsFor(
    {kind:"track", label:"Group", id:"a", libraryId:"lib", selection},
    deps({likeMany: rows => calls.push(rows.map(row => row.ref))}),
  ).filter(row => /^(Like|Unlike)/.test(row.label ?? ""));
  const a = track({ref:"a"});
  const b = track({ref:"b", liked:true});
  expect(actions([a]).map(row => row.label)).toEqual(["Like"]);
  expect(actions([b]).map(row => row.label)).toEqual(["Unlike"]);
  actions([a, a, b, track({flags:FLAG_PLAYABLE})]).forEach(row => row.run?.());
  expect(calls).toEqual([["a"], ["b"]]);
  const rows = Array.from({length:51}, (_, i) => track({ref:String(i)}));
  expect(actions(rows)[0].disabled).toBe(true);
  expect(actions(rows.slice(1))[0].disabled).toBeFalsy();
});

it("plays selected occurrences in order, omitting unavailable tracks", () => {
  let played: string[] = [];
  const items = menuItemsFor({
    kind: "track", label: "Group", id: "a", libraryId: "lib",
    selection: [track({ref:"a"}), track({flags:0}), track({ref:"b"}), track({ref:"a"})],
  }, deps({play: refs => played = refs}));
  for (const item of items) if (item.kind === "item" && item.label === "Play selected") item.run?.();
  expect(played).toEqual(["a","b","a"]);
});

it("offers one cache action based on current availability each time the menu opens", async () => {
  const saved = new Set<string>();
  const options = deps({
    cachedRefs: async refs => refs.filter(ref => saved.has(ref)),
    cache: (refs, remove) => refs.forEach(ref => remove ? saved.delete(ref) : saved.add(ref)),
  });
  async function actions(ref: string) {
    const rows = menuItemsFor({kind:"track", label:"A", libraryId:"lib", id:ref, track:track({ref})}, options);
    const items = await Promise.all(rows.map(row => row.resolve?.() ?? row));
    return items.filter(item => item.label === "Download" || item.label === "Remove download");
  }
  const ref = "ytm:lib:v";
  const add = await actions(ref);
  expect(add.map(item => item.label)).toEqual(["Download"]);
  expect(add[0].icon).toBe(DownloadSimpleIcon);
  expect(add[0].weight).toBe("bold");
  add[0].run?.();
  const remove = await actions(ref);
  expect(remove.map(item => item.label)).toEqual(["Remove download"]);
  expect(remove[0].icon).toBe(RemoveDownloadIcon);
  expect(remove[0].weight).toBe("bold");
  remove[0].run?.();
  expect(saved.size).toBe(0);
  expect(await actions("/song.mp3")).toEqual([]);
});

it("offers grouped cache action for selected remote tracks", async () => {
  const rows = menuItemsFor(
    {
      kind: "track",
      label: "Group",
      id: "group",
      libraryId: "lib",
      selection: [track({ref: "ytm:a"}), track({ref: "ytm:b"})],
    },
    deps({
      cachedRefs: async refs => refs.slice(0, 1),
      cache: () => {},
    }),
  );
  const resolved = await Promise.all(rows.map(row => row.resolve?.() ?? row));
  expect(resolved.map(row => row.label)).toContain("Download");
});

it("caches only missing remote tracks in a partially cached playlist and forwards folder name", async () => {
  const calls: [string[], boolean, string | undefined][] = [];
  const rows = menuItemsFor(
    {kind:"playlist", id:"p", label:"Mix", libraryId:"lib", playlist:playlist({trackCount:3})},
    deps({
      playlistRefs: async () => ["ytm:a", "ytm:b", "/song.mp3"],
      cachedRefs: async () => ["ytm:a"],
      cache: (refs, remove, folder) => calls.push([refs, remove, folder]),
    }),
  );
  const items = await Promise.all(rows.map(row => row.resolve?.() ?? row));
  items.find(item => item.label === "Download")?.run?.();
  expect(calls).toEqual([[["ytm:b"], false, "Mix"]]);
});

it("forwards album name as folder when downloading an album", async () => {
  const calls: [string[], boolean, string | undefined][] = [];
  const rows = menuItemsFor(
    {
      kind: "catalogue",
      id: "alb:1",
      label: "Album One",
      libraryId: "ytm:1",
      album: { id: "alb:1", libraryId: "ytm:1", name: "Album One", artist: "Artist", coverId: "", songCount: 2, durationMs: 1000, year: 2026 },
    },
    deps({
      libraryKindFor: () => "ytm",
      albumRefs: async () => ["ytm:1:a", "ytm:1:b"],
      cachedRefs: async () => [],
      cache: (refs, remove, folder) => calls.push([refs, remove, folder]),
    }),
  );
  const items = await Promise.all(rows.map(row => row.resolve?.() ?? row));
  items.find(item => item.label === "Download")?.run?.();
  expect(calls).toEqual([[["ytm:1:a", "ytm:1:b"], false, "Album One"]]);
});

it("checks folder-specific downloads and forwards folder on playlist removal", async () => {
  const seenChecks: [string[], string | undefined][] = [];
  const calls: [string[], boolean, string | undefined][] = [];
  const folderSaved = new Set<string>(["ytm:a", "ytm:b"]);
  const target = {kind:"playlist" as const, id:"p", label:"Mix", libraryId:"lib", playlist:playlist({trackCount:2})};

  const rows = menuItemsFor(
    target,
    deps({
      playlistRefs: async () => ["ytm:a", "ytm:b"],
      cachedRefs: async (refs, folder) => {
        seenChecks.push([refs, folder]);
        return folder === "Mix" ? refs.filter(r => folderSaved.has(r)) : [];
      },
      cache: (refs, remove, folder) => calls.push([refs, remove, folder]),
    }),
  );
  const items = await Promise.all(rows.map(row => row.resolve?.() ?? row));
  items.find(item => item.label === "Remove download")?.run?.();
  expect(seenChecks).toEqual([[["ytm:a", "ytm:b"], "Mix"]]);
  expect(calls).toEqual([[["ytm:a", "ytm:b"], true, "Mix"]]);
});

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
    playlistRefs: async () => [],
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
    const items = menuItemsFor(target(track()), deps());
    const nextRow = items.find((i) => i.label === "Add to next");
    const queueRow = items.find((i) => i.label === "Add to queue");

    expect(labels(items)).toEqual([
      "Add to next",
      "Add to queue",
      "Like",
    ]);
    expect(nextRow?.icon).toBe(RowsPlusBottomIcon);
    expect(nextRow?.weight).toBe("bold");
    expect(queueRow?.icon).toBe(QueueIcon);
    expect(queueRow?.weight).toBe("bold");
  });

  it("offers Copy link for a YouTube Music track only", () => {
    const copied: string[] = [];
    const ytm = track({ ref: "ytm:sV2H712ldOI", libraryId: "ytm:1" });
    const copyDeps = deps({ copyLink: (url) => copied.push(url) });
    const copy = menuItemsFor(target(ytm), copyDeps).find((i) => i.label === "Copy link");

    expect(copy?.icon).toBe(LinkIcon);
    copy?.run?.();
    expect(copied).toEqual(["https://music.youtube.com/watch?v=sV2H712ldOI"]);
    expect(labels(menuItemsFor(target(track()), copyDeps))).not.toContain("Copy link");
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

  it("puts even a single playlist inside the Add to playlist submenu", () => {
    const items = menuItemsFor(target(track()), deps({ playlists: [playlist()] }));
    const add = items.find((i) => i.label === "Add to playlist");

    expect(labels(items)).toEqual(["Add to next", "Add to queue", "Like", "Add to playlist"]);
    expect(add?.icon).toBe(ListPlusIcon);
    expect(add?.submenu?.searchPlaceholder).toBe("Find a playlist");
    expect(add?.submenu?.items.map((i) => i.label)).toEqual(["Mix"]);
  });

  it("lists every writable playlist inside the Add to playlist submenu", () => {
    const added: Array<[string, string[]]> = [];
    const items = menuItemsFor(
      target(track()),
      deps({
        playlists: [playlist(), playlist({ id: "playlist:2", name: "Drive" })],
        addToPlaylist: (pid, refs) => added.push([pid, refs]),
      }),
    );
    const subItems = items.find((i) => i.label === "Add to playlist")?.submenu?.items ?? [];

    expect(subItems.map((i) => i.label)).toEqual(["Mix", "Drive"]);
    subItems[1]?.run?.();
    expect(added).toEqual([["playlist:2", ["/music/a.flac"]]]);
  });

  it("hides Add to playlist when there are no writable playlists or creator", () => {
    const items = menuItemsFor(target(track()), deps());

    expect(labels(items)).not.toContain("Add to playlist");
  });

  it("exposes New playlist action with MusicNotesPlusIcon when createPlaylistWithTracks is provided", () => {
    const created: string[][] = [];
    const items = menuItemsFor(
      target(track()),
      deps({ createPlaylistWithTracks: (refs) => created.push(refs) }),
    );
    const add = items.find((i) => i.label === "Add to playlist");

    expect(add?.submenu?.action?.label).toBe("New playlist");
    expect(add?.submenu?.action?.icon).toBe(MusicNotesPlusIcon);
    add?.submenu?.action?.run?.();
    expect(created).toEqual([["/music/a.flac"]]);
  });

  it("omits foreign and Liked Music playlists from the Add to playlist submenu", () => {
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
    const subLabels =
      items.find((i) => i.label === "Add to playlist")?.submenu?.items.map((i) => i.label) ?? [];

    expect(subLabels).toEqual(["My Mix"]);
  });
});

describe("menuItemsFor playlist", () => {
  it("offers open, queue rows, rename, pin and delete", () => {
    const list = playlist();
    const items = menuItemsFor(
      { kind: "playlist", id: list.id, label: list.name, libraryId: list.libraryId, playlist: list },
      deps(),
    );

    expect(labels(items)).toEqual(["Open", "Add to next", "Add to queue", "Rename", "Pin", "Delete"]);
    expect(items.find((i) => i.label === "Add to next")?.icon).toBe(RowsPlusBottomIcon);
    expect(items.find((i) => i.label === "Add to next")?.weight).toBe("bold");
    expect(items.find((i) => i.label === "Add to queue")?.icon).toBe(QueueIcon);
    expect(items.find((i) => i.label === "Add to queue")?.weight).toBe("bold");
    expect(items.find((i) => i.label === "Delete")?.danger).toBe(true);
  });

  it("queues playlist tracks via Add to next and Add to queue", async () => {
    const list = playlist();
    const nextCalls: string[][] = [];
    const lastCalls: string[][] = [];
    const requested: Playlist[] = [];
    const items = menuItemsFor(
      { kind: "playlist", id: list.id, label: list.name, libraryId: list.libraryId, playlist: list },
      deps({
        playlistRefs: async (p) => {
          requested.push(p);
          return ["ref:1", "ref:2"];
        },
        next: (refs) => nextCalls.push(refs),
        last: (refs) => lastCalls.push(refs),
      }),
    );

    items.find((i) => i.label === "Add to next")?.run?.();
    items.find((i) => i.label === "Add to queue")?.run?.();
    await Promise.resolve();

    expect(requested).toEqual([list, list]);
    expect(nextCalls).toEqual([["ref:1", "ref:2"]]);
    expect(lastCalls).toEqual([["ref:1", "ref:2"]]);
  });

  it("disables queue rows for empty local playlists but keeps them enabled for remote playlists", () => {
    const emptyLocal = playlist({ trackCount: 0 });
    const localItems = menuItemsFor(
      {
        kind: "playlist",
        id: emptyLocal.id,
        label: emptyLocal.name,
        libraryId: emptyLocal.libraryId,
        playlist: emptyLocal,
      },
      deps(),
    );
    expect(localItems.find((i) => i.label === "Add to next")?.disabled).toBe(true);
    expect(localItems.find((i) => i.label === "Add to queue")?.disabled).toBe(true);

    const uncountedRemote = playlist({ trackCount: 0, remoteId: "PLytm" });
    const remoteItems = menuItemsFor(
      {
        kind: "playlist",
        id: uncountedRemote.id,
        label: uncountedRemote.name,
        libraryId: uncountedRemote.libraryId,
        playlist: uncountedRemote,
      },
      deps(),
    );
    expect(remoteItems.find((i) => i.label === "Add to next")?.disabled).toBe(false);
    expect(remoteItems.find((i) => i.label === "Add to queue")?.disabled).toBe(false);
  });

  it("makes foreign playlists read-only with pin row", () => {
    const list = playlist({ remoteId: "PLforeign", owned: false });
    const items = menuItemsFor(
      { kind: "playlist", id: list.id, label: list.name, libraryId: list.libraryId, playlist: list },
      deps(),
    );

    expect(labels(items)).toEqual(["Open", "Add to next", "Add to queue", "Pin", "Remove from library"]);
    expect(items.find((i) => i.label === "Remove from library")?.danger).toBe(true);
  });

  it("only offers Open, queue rows, and Pin on Liked Music", () => {
    const list = playlist({ remoteId: "LM", owned: false });
    const items = menuItemsFor(
      { kind: "playlist", id: list.id, label: list.name, libraryId: list.libraryId, playlist: list },
      deps(),
    );

    expect(labels(items)).toEqual(["Open", "Add to next", "Add to queue", "Pin"]);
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
    expect(labels(plainItems)).toEqual(["Open", "Add to next", "Add to queue", "Rename", "Pin", "Delete"]);

    const ytmList = playlist({ libraryId: "ytm:UC1", remoteId: "PLytm", watched: false });
    const ytmItems = menuItemsFor(
      { kind: "playlist", id: ytmList.id, label: ytmList.name, libraryId: ytmList.libraryId, playlist: ytmList },
      deps({ libraryKindFor: () => "ytm" }),
    );
    expect(labels(ytmItems)).toEqual(["Open", "Add to next", "Add to queue", "Rename", "Pin", "Delete"]);
  });
});

describe("menuItemsFor catalogue", () => {
  it("offers open, play, queue rows and pin for an album", () => {
    const items = menuItemsFor(
      { kind: "catalogue", id: album.id, label: album.name, libraryId: album.libraryId, album },
      deps(),
    );

    expect(labels(items)).toEqual(["Open", "Play", "Add to next", "Add to queue", "Pin"]);
    expect(items.find((i) => i.label === "Add to next")?.icon).toBe(RowsPlusBottomIcon);
    expect(items.find((i) => i.label === "Add to next")?.weight).toBe("bold");
    expect(items.find((i) => i.label === "Add to queue")?.icon).toBe(QueueIcon);
    expect(items.find((i) => i.label === "Add to queue")?.weight).toBe("bold");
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

  it("offers Sign in on guest YTM libraries without Sign out", () => {
    const signIn: string[] = [];
    const items = menuItemsFor(
      { kind: "library", id: "ytm_guest", label: "Guest YTM", libraryId: "ytm_guest" },
      deps({
        libraryKindFor: () => "ytm",
        libraryStatusFor: () => ({
          libraryId: "ytm_guest",
          libraryName: "Guest YTM",
          kind: "ytm" as NonNullable<ReturnType<NonNullable<MenuDeps["libraryStatusFor"]>>>["kind"],
          signedIn: false,
          expired: false,
          guest: true,
        }),
        reSignInLibrary: (id) => signIn.push(id),
        signOutLibrary: () => {},
      }),
    );

    expect(labels(items)).toEqual(["Open", "Edit", "Refresh library", "Make default", "Sign in", "Remove from Molow"]);
    items.find((i) => i.label === "Sign in")?.run?.();
    expect(signIn).toEqual(["ytm_guest"]);
  });
});

describe("queue and up next context menus", () => {
  it("builds Like, Remove, and Clear queue for a queued track", () => {
    const likedCalls: string[] = [];
    const removedIndices: number[] = [];
    let cleared = false;
    const items = menuItemsFor(
      { kind: "queueTrack", id: "ytm:abc", label: "Song A", libraryId: "", queueIndex: 2, liked: true },
      deps({
        likeQueueTrack: (ref) => likedCalls.push(ref),
        removeQueueTrack: (i) => removedIndices.push(i),
        clearQueue: () => { cleared = true; },
      }),
    );

    expect(labels(items)).toEqual(["Like", "Remove", "Clear queue"]);
    expect(items[0].checked).toBe(true);
    expect(items[1].danger).toBe(true);
    expect(items[2].danger).toBe(true);
    items[0].run?.();
    items[1].run?.();
    items[2].run?.();
    expect(likedCalls).toEqual(["ytm:abc"]);
    expect(removedIndices).toEqual([2]);
    expect(cleared).toBe(true);
  });

  it("builds Add to next, Add to Queue, and Remove for an Up Next track", () => {
    const calls: string[] = [];
    const items = menuItemsFor(
      { kind: "upNextTrack", id: "ytm:mix1", label: "Mix 1", libraryId: "", queueIndex: 1 },
      deps({
        insertNextUpNext: (i) => calls.push(`next:${i}`),
        appendUpNext: (i) => calls.push(`queue:${i}`),
        removeUpNext: (i) => calls.push(`remove:${i}`),
      }),
    );

    expect(labels(items)).toEqual(["Add to next", "Add to Queue", "Remove"]);
    items[0].run?.();
    items[1].run?.();
    items[3].run?.();
    expect(calls).toEqual(["next:1", "queue:1", "remove:1"]);
  });

  it("builds Clear queue for blank area of queue panel", () => {
    let cleared = false;
    const items = menuItemsFor(
      { kind: "queueEmpty", id: "queue", label: "Queue", libraryId: "" },
      deps({ clearQueue: () => { cleared = true; } }),
    );

    expect(labels(items)).toEqual(["Clear queue"]);
    expect(items[0].danger).toBe(true);
    items[0].run?.();
    expect(cleared).toBe(true);
  });

  it("includes Add to playlist on queueTrack and upNextTrack when playlists or creator exist", () => {
    const added: Array<[string, string[]]> = [];
    const created: string[][] = [];
    const sharedDeps = deps({
      playlists: [playlist({ id: "p1", name: "Focus" })],
      addToPlaylist: (pid, refs) => added.push([pid, refs]),
      createPlaylistWithTracks: (refs) => created.push(refs),
    });

    const qItems = menuItemsFor(
      { kind: "queueTrack", id: "ytm:q1", label: "Queued", libraryId: "", queueIndex: 0 },
      sharedDeps,
    );
    expect(labels(qItems)).toEqual(["Like", "Add to playlist", "Remove", "Clear queue"]);
    const qAdd = qItems.find((i) => i.label === "Add to playlist");
    qAdd?.submenu?.items[0]?.run?.();
    qAdd?.submenu?.action?.run?.();

    const uItems = menuItemsFor(
      { kind: "upNextTrack", id: "ytm:u1", label: "Up Next", libraryId: "", queueIndex: 0 },
      sharedDeps,
    );
    expect(labels(uItems)).toEqual(["Add to next", "Add to Queue", "Add to playlist", "Remove"]);
    const uAdd = uItems.find((i) => i.label === "Add to playlist");
    uAdd?.submenu?.items[0]?.run?.();
    uAdd?.submenu?.action?.run?.();

    expect(added).toEqual([
      ["p1", ["ytm:q1"]],
      ["p1", ["ytm:u1"]],
    ]);
    expect(created).toEqual([["ytm:q1"], ["ytm:u1"]]);
  });

  it("includes Remove from playlist only for tracks inside an editable playlist", () => {
    const removed: Array<[string, string[]]> = [];
    const t = track();
    const baseTarget = { kind: "track" as const, id: t.ref, label: t.title, libraryId: t.libraryId, track: t };
    const own = playlist({ id: "plOwn", owned: true });
    const ownItems = menuItemsFor(
      { ...baseTarget, playlist: own },
      deps({ removeFromPlaylist: (list, refs) => removed.push([list.id, refs]) }),
    );
    expect(labels(ownItems)).toContain("Remove from playlist");
    ownItems.find((i) => i.label === "Remove from playlist")?.run?.();
    expect(removed).toEqual([["plOwn", [t.ref]]]);

    const foreignItems = menuItemsFor(
      { ...baseTarget, playlist: playlist({ id: "plForeign", owned: false }) },
      deps({ removeFromPlaylist: () => {} }),
    );
    expect(labels(foreignItems)).not.toContain("Remove from playlist");

    const likedItems = menuItemsFor(
      { ...baseTarget, playlist: playlist({ id: "plLM", remoteId: "LM", owned: false }) },
      deps({ removeFromPlaylist: () => {} }),
    );
    expect(labels(likedItems)).not.toContain("Remove from playlist");
  });

  it("replaces playback actions with Remove from queue on queue multi-selection menus", async () => {
    const removedGroups: number[][] = [];
    const options = deps({
      playlists: [playlist({ id: "p1", name: "Focus" })],
      cachedRefs: async () => [],
      cache: () => {},
      removeQueueIndices: (indices) => removedGroups.push(indices),
    });

    const contextItems = menuItemsFor(
      {
        kind: "track",
        id: "ytm:q1",
        label: "2 tracks",
        libraryId: "",
        selection: [],
        selectedRefs: ["ytm:q1", "ytm:q2"],
        queueIndices: [1, 3],
      },
      options,
    );
    expect(labels(contextItems)).toEqual(["Add to playlist", "Checking downloads…", "Remove from queue"]);
    expect(contextItems.find((i) => i.label === "Remove from queue")?.danger).toBe(true);
    contextItems.find((i) => i.label === "Remove from queue")?.run?.();
    expect(removedGroups).toEqual([[1, 3]]);

    const moreItems = menuItemsFor(
      {
        kind: "track",
        id: "ytm:q1",
        label: "2 tracks",
        libraryId: "",
        selection: [],
        selectedRefs: ["ytm:q1", "ytm:q2"],
        queueIndices: [1, 3],
        moreOnly: true,
      },
      options,
    );
    expect(labels(moreItems)).toEqual(["Add to playlist", "Checking downloads…"]);

    // When a queue selection has no playlist or download actions, More falls back to Remove from queue.
    const fallbackMore = menuItemsFor(
      {
        kind: "track",
        id: "/local/a.flac",
        label: "2 tracks",
        libraryId: "",
        selection: [],
        selectedRefs: ["/local/a.flac", "/local/b.flac"],
        queueIndices: [0, 1],
        moreOnly: true,
      },
      deps({ playlists: [], createPlaylistWithTracks: undefined, removeQueueIndices: (idx) => removedGroups.push(idx) }),
    );
    expect(labels(fallbackMore)).toEqual(["Remove from queue"]);
  });
});
