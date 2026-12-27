// Catalogue rows omit Rename and Delete because neither is reversible without
// modifying or removing audio files on disk.

import DownloadSimpleIcon from "phosphor-svelte/lib/DownloadSimpleIcon";
import Heart from "phosphor-svelte/lib/Heart";
import LinkIcon from "phosphor-svelte/lib/LinkIcon";
import ListPlusIcon from "phosphor-svelte/lib/ListPlusIcon";
import MusicNotesPlusIcon from "phosphor-svelte/lib/MusicNotesPlusIcon";
import QueueIcon from "phosphor-svelte/lib/QueueIcon";
import RowsPlusBottomIcon from "phosphor-svelte/lib/RowsPlusBottomIcon";
import Trash from "phosphor-svelte/lib/Trash";
import { ytmVideoId } from "../format";
import { FLAG_LIKEABLE, FLAG_PLAYABLE, MAX_BATCH_LIKES, type Album, type Playlist, type Track } from "../types";
import type { LibraryAuthStatus } from "../auth";
import type { MenuItem, MenuTarget } from "./context-menu.svelte";
import RemoveDownloadIcon from "./RemoveDownloadIcon.svelte";

/** Injected app callbacks to keep this module free of store import cycles. */
export interface MenuDeps {
  playlists: Playlist[];
  next: (refs: string[]) => void;
  cache?: (refs: string[], remove: boolean, folder?: string) => void;
  cachedRefs?: (refs: string[], folder?: string) => Promise<string[]>;
  last: (refs: string[]) => void;
  like: (track: Track, liked: boolean) => void;
  likeMany?: (tracks: Track[], liked: boolean) => void;
  addToPlaylist: (playlistID: string, refs: string[]) => void;
  removeFromPlaylist?: (playlist: Playlist, refs: string[]) => void;
  createPlaylistWithTracks?: (refs: string[]) => void;
  albumRefs: (album: Album) => Promise<string[]>;
  playlistRefs: (list: Playlist) => Promise<string[]>;
  play: (refs: string[]) => void;
  openAlbum: (album: Album) => void;
  openPlaylist: (playlistID: string) => void;
  renamePlaylist: (playlist: Playlist) => void;
  deletePlaylist: (playlist: Playlist) => void;
  copyLink?: (url: string) => void;
  /** Library actions take libraryID directly so right-clicking a rail row does
   *  not switch the active library first. */
  openLibrary: (libraryID: string) => void;
  editLibrary: (libraryID: string) => void;
  rescanLibrary: (libraryID: string) => void;
  removeLibrary: (libraryID: string) => void;
  libraryKindFor?: (libraryID: string) => string;
  libraryStatusFor?: (libraryID: string) => LibraryAuthStatus | undefined;
  reSignInLibrary?: (libraryID: string) => void;
  signOutLibrary?: (libraryID: string) => void;
  togglePlaylistWatch?: (playlist: Playlist, watched: boolean) => void;
  isPinned?: (libraryId: string, kind: "album" | "playlist", id: string) => boolean;
  togglePin?: (libraryId: string, kind: "album" | "playlist", id: string) => void;
  isDefaultLibrary?: (libraryId: string) => boolean;
  setDefaultLibrary?: (libraryId: string) => void;
  likeQueueTrack?: (ref: string) => void;
  removeQueueTrack?: (index: number) => void;
  removeQueueIndices?: (indices: number[]) => void;
  insertNextUpNext?: (index: number) => void;
  appendUpNext?: (index: number) => void;
  removeUpNext?: (index: number) => void;
  clearQueue?: () => void;
}

function isBuiltInLiked(list: Playlist): boolean {
  return list.remoteId === "LM" || list.remoteId === "VLLM";
}

function isEditablePlaylist(list: Playlist): boolean {
  return list.owned !== false && !isBuiltInLiked(list);
}

function addToPlaylistItem(refs: string[], deps: MenuDeps, disabled = false): MenuItem | null {
  const writablePlaylists = deps.playlists.filter(isEditablePlaylist);
  if (writablePlaylists.length === 0 && !deps.createPlaylistWithTracks) {
    return null;
  }
  return {
    kind: "item",
    label: "Add to playlist",
    icon: ListPlusIcon,
    weight: "bold",
    disabled,
    submenu: {
      searchPlaceholder: "Find a playlist",
      action: deps.createPlaylistWithTracks
        ? {
            kind: "item",
            label: "New playlist",
            weight: "fill",
            icon: MusicNotesPlusIcon,
            run: () => deps.createPlaylistWithTracks?.(refs),
          }
        : undefined,
      items: writablePlaylists.map((list) => ({
        kind: "item",
        label: list.name,
        hint: String(list.trackCount),
        run: () => deps.addToPlaylist(list.id, refs),
      })),
      emptyLabel: "No playlists found",
    },
  };
}

function offlineItems(deps: MenuDeps, refs: () => Promise<string[]>, folder = ""): MenuItem[] {
  const { cache, cachedRefs } = deps;
  if (!cache || !cachedRefs) return [];
  return [{
    kind: "item", label: "Checking downloads…", icon: DownloadSimpleIcon, weight: "bold", disabled: true,
    resolve: async () => {
      const unavailable: MenuItem = { kind: "item", label: "Download unavailable", icon: DownloadSimpleIcon, weight: "bold", disabled: true };
      try {
        const remote = (await refs()).filter(ref => /^(ytm|navidrome):/.test(ref));
        if (!remote.length) return unavailable;
        const saved = new Set(await cachedRefs(remote, folder));
        const missing = remote.filter(ref => !saved.has(ref));
        const remove = missing.length === 0;
        return {
          kind: "item",
          label: remove ? "Remove download" : "Download",
          icon: remove ? RemoveDownloadIcon : DownloadSimpleIcon,
          weight: "bold",
          run: () => cache(remove ? remote : missing, remove, folder),
        };
      } catch {
        return unavailable;
      }
    },
  }];
}

function trackItems(target: MenuTarget, deps: MenuDeps): MenuItem[] {
  const track = target.track;
  const refs = [target.id];
  const unplayable = track !== undefined && (track.flags & FLAG_PLAYABLE) === 0;
  const rows: MenuItem[] = [
    {
      kind: "item",
      label: "Add to next",
      icon: RowsPlusBottomIcon,
      weight: "bold",
      disabled: unplayable,
      run: () => deps.next(refs),
    },
    {
      kind: "item",
      label: "Add to queue",
      icon: QueueIcon,
      weight: "bold",
      disabled: unplayable,
      run: () => deps.last(refs),
    },
  ];

  if (!unplayable && /^(ytm|navidrome):/.test(target.id)) {
    rows.push(...offlineItems(deps, async () => refs));
  }

  const videoId = ytmVideoId(target.id);
  if (videoId !== "" && deps.copyLink) {
    rows.push({
      kind: "item",
      label: "Copy link",
      icon: LinkIcon,
      weight: "bold",
      run: () => deps.copyLink?.(`https://music.youtube.com/watch?v=${videoId}`),
    });
  }

  if (track === undefined) {
    return rows;
  }

  if ((track.flags & FLAG_LIKEABLE) !== 0 || track.liked) {
    rows.push({
      kind: "item",
      label: track.liked ? "Remove from Liked" : "Like",
      run: () => deps.like(track, !track.liked),
    });
  }

  const addPlaylist = addToPlaylistItem(refs, deps, unplayable);
  if (addPlaylist) {
    rows.push(addPlaylist);
  }

  if (target.playlist && isEditablePlaylist(target.playlist) && deps.removeFromPlaylist) {
    const list = target.playlist;
    rows.push(
      { kind: "separator" },
      {
        kind: "item",
        label: "Remove from playlist",
        icon: Trash,
        weight: "bold",
        danger: true,
        run: () => deps.removeFromPlaylist?.(list, refs),
      },
    );
  }

  return rows;
}

function catalogueItems(target: MenuTarget, deps: MenuDeps): MenuItem[] {
  const album = target.album;
  if (album === undefined) {
    return [];
  }

  const canPin = album.libraryId !== "" && album.libraryId !== "ytm";
  const pinnedAlbum = canPin && (deps.isPinned?.(album.libraryId, "album", album.id) ?? false);

  const items: MenuItem[] = [
    { kind: "item", label: "Open", run: () => deps.openAlbum(album) },
    { kind: "item", label: "Play", run: () => void deps.albumRefs(album).then(deps.play) },
    { kind: "separator" },
    {
      kind: "item",
      label: "Add to next",
      icon: RowsPlusBottomIcon,
      weight: "bold",
      run: () => void deps.albumRefs(album).then(deps.next),
    },
    {
      kind: "item",
      label: "Add to queue",
      icon: QueueIcon,
      weight: "bold",
      run: () => void deps.albumRefs(album).then(deps.last),
    },
  ];
  if (deps.libraryKindFor?.(album.libraryId) !== "local") {
    items.push(...offlineItems(deps, () => deps.albumRefs(album), album.name));
  }
  if (canPin) {
    items.push(
      { kind: "separator" },
      {
        kind: "item",
        label: pinnedAlbum ? "Unpin" : "Pin",
        run: () => deps.togglePin?.(album.libraryId, "album", album.id),
      },
    );
  }
  return items;
}

function playlistItems(target: MenuTarget, deps: MenuDeps): MenuItem[] {
  const list = target.playlist;
  if (list === undefined) {
    return [{ kind: "item", label: "Open", run: () => deps.openPlaylist(target.id) }];
  }

  const empty = list.trackCount === 0 && !list.remoteId;
  const queueRows: MenuItem[] = [
    { kind: "separator" },
    {
      kind: "item",
      label: "Add to next",
      icon: RowsPlusBottomIcon,
      weight: "bold",
      disabled: empty,
      run: () => void deps.playlistRefs(list).then(deps.next),
    },
    {
      kind: "item",
      label: "Add to queue",
      icon: QueueIcon,
      weight: "bold",
      disabled: empty,
      run: () => void deps.playlistRefs(list).then(deps.last),
    },
    { kind: "separator" },
  ];

  const isLocal = deps.libraryKindFor?.(list.libraryId) === "local";
  if (!empty && !list.sourcePath) {
    queueRows.splice(-1, 0, ...offlineItems(deps, () => deps.playlistRefs(list), list.virtual ? "" : list.name));
  }
  const hasWatchedSource = isLocal && (Boolean(list.sourcePath) || Boolean(list.remoteId));
  const watchRow: MenuItem[] = hasWatchedSource
    ? [
        {
          kind: "item",
          label: list.sourcePath ? "Watch folder" : "Watch remote playlist",
          checked: Boolean(list.watched),
          run: () => deps.togglePlaylistWatch?.(list, !list.watched),
        },
      ]
    : [];

  const pinned = deps.isPinned?.(list.libraryId, "playlist", list.id) ?? false;
  const pinRow: MenuItem = {
    kind: "item",
    label: pinned ? "Unpin" : "Pin",
    run: () => deps.togglePin?.(list.libraryId, "playlist", list.id),
  };

  const isYTM = deps.libraryKindFor?.(list.libraryId) === "ytm";
  const remotePlaylistId = list.remoteId?.replace(/^VL/, "") ?? "";
  const copyLinkRow: MenuItem[] =
    isYTM && remotePlaylistId !== "" && !isBuiltInLiked(list) && deps.copyLink
      ? [
          {
            kind: "item",
            label: "Copy link",
            icon: LinkIcon,
            weight: "bold",
            run: () => deps.copyLink?.(`https://music.youtube.com/playlist?list=${remotePlaylistId}`),
          },
        ]
      : [];

  if (isBuiltInLiked(list)) {
    return [
      { kind: "item", label: "Open", run: () => deps.openPlaylist(list.id) },
      ...queueRows,
      pinRow,
    ];
  }

  if (list.virtual) {
    return [
      { kind: "item", label: "Open", run: () => deps.openPlaylist(list.id) },
      ...queueRows,
      pinRow,
    ];
  }

  if (list.owned === false) {
    return [
      { kind: "item", label: "Open", run: () => deps.openPlaylist(list.id) },
      ...queueRows,
      ...watchRow,
      pinRow,
      ...copyLinkRow,
      { kind: "separator" },
      { kind: "item", label: "Remove from library", danger: true, run: () => deps.deletePlaylist(list) },
    ];
  }

  return [
    { kind: "item", label: "Open", run: () => deps.openPlaylist(list.id) },
    ...queueRows,
    ...watchRow,
    { kind: "item", label: "Rename", run: () => deps.renamePlaylist(list) },
    pinRow,
    ...copyLinkRow,
    { kind: "separator" },
    { kind: "item", label: "Delete", danger: true, run: () => deps.deletePlaylist(list) },
  ];
}

function libraryItems(target: MenuTarget, deps: MenuDeps): MenuItem[] {
  const id = target.libraryId;
  const kind = deps.libraryKindFor?.(id) ?? "local";
  const isRemote = kind !== "" && kind !== "local";
  const refreshLabel = isRemote ? "Refresh library" : "Rescan files";
  // Auth (Sign in / Sign out) is only relevant for YTM libraries; Navidrome
  // uses CredentialStore and has no OAuth session flow.
  const isYTM = kind === "ytm";
  const auth = isYTM ? deps.libraryStatusFor?.(id) : undefined;

  const items: MenuItem[] = [
    { kind: "item", label: "Open", run: () => deps.openLibrary(id) },
    { kind: "item", label: "Edit", run: () => deps.editLibrary(id) },
    { kind: "item", label: refreshLabel, run: () => deps.rescanLibrary(id) },
    {
      kind: "item",
      label: deps.isDefaultLibrary?.(id) ? "Default library" : "Make default",
      checked: deps.isDefaultLibrary?.(id) ?? false,
      run: () => deps.setDefaultLibrary?.(id),
    },
  ];

  if (isYTM && auth) {
    if ((auth.guest || auth.expired || !auth.signedIn) && deps.reSignInLibrary) {
      items.push({
        kind: "item",
        label: auth.expired ? "Re-sign in" : "Sign in",
        run: () => deps.reSignInLibrary?.(id),
      });
    }
    if (!auth.guest && (auth.signedIn || auth.expired) && deps.signOutLibrary) {
      items.push({
        kind: "item",
        label: "Sign out",
        run: () => deps.signOutLibrary?.(id),
      });
    }
  }

  items.push(
    { kind: "separator" },
    { kind: "item", label: "Remove from Molow", danger: true, run: () => deps.removeLibrary(id) },
  );
  return items;
}

function queueTrackItems(target: MenuTarget, deps: MenuDeps): MenuItem[] {
  const liked = target.liked === true;
  const items: MenuItem[] = [
    {
      kind: "item",
      label: "Like",
      icon: Heart,
      weight: liked ? "fill" : "regular",
      checked: target.liked,
      run: () => deps.likeQueueTrack?.(target.id),
    },
  ];
  const videoId = ytmVideoId(target.id);
  if (videoId !== "" && deps.copyLink) {
    items.push({
      kind: "item",
      label: "Copy link",
      icon: LinkIcon,
      weight: "bold",
      run: () => deps.copyLink?.(`https://music.youtube.com/watch?v=${videoId}`),
    });
  }
  const addPlaylist = addToPlaylistItem([target.id], deps, target.id === "");
  if (addPlaylist) {
    items.push(addPlaylist, { kind: "separator" });
  }
  items.push(
    {
      kind: "item",
      label: "Remove",
      icon: Trash,
      weight: "bold",
      danger: true,
      run: () => {
        if (target.queueIndex !== undefined) {
          deps.removeQueueTrack?.(target.queueIndex);
        }
      },
    },
    {
      kind: "item",
      label: "Clear queue",
      icon: Trash,
      weight: "bold",
      danger: true,
      run: () => deps.clearQueue?.(),
    },
  );
  return items;
}

function upNextTrackItems(target: MenuTarget, deps: MenuDeps): MenuItem[] {
  const items: MenuItem[] = [
    {
      kind: "item",
      label: "Add to next",
      icon: RowsPlusBottomIcon,
      weight: "bold",
      run: () => {
        if (target.queueIndex !== undefined) {
          deps.insertNextUpNext?.(target.queueIndex);
        }
      },
    },
    {
      kind: "item",
      label: "Add to Queue",
      icon: QueueIcon,
      weight: "bold",
      run: () => {
        if (target.queueIndex !== undefined) {
          deps.appendUpNext?.(target.queueIndex);
        }
      },
    },
  ];
  const videoId = ytmVideoId(target.id);
  if (videoId !== "" && deps.copyLink) {
    items.push({
      kind: "item",
      label: "Copy link",
      icon: LinkIcon,
      weight: "bold",
      run: () => deps.copyLink?.(`https://music.youtube.com/watch?v=${videoId}`),
    });
  }
  const addPlaylist = addToPlaylistItem([target.id], deps, target.id === "");
  if (addPlaylist) {
    items.push(addPlaylist);
  }
  items.push(
    { kind: "separator" },
    {
      kind: "item",
      label: "Remove",
      icon: Trash,
      weight: "bold",
      danger: true,
      run: () => {
        if (target.queueIndex !== undefined) {
          deps.removeUpNext?.(target.queueIndex);
        }
      },
    },
  );
  return items;
}

function queueEmptyItems(deps: MenuDeps): MenuItem[] {
  return [
    {
      kind: "item",
      label: "Clear queue",
      icon: Trash,
      weight: "bold",
      danger: true,
      run: () => deps.clearQueue?.(),
    },
  ];
}

export function menuItemsFor(target: MenuTarget, deps: MenuDeps): MenuItem[] {
  if (target.selection) {
    const tracks = target.selection.filter(t => t.ref && (t.flags & FLAG_PLAYABLE));
    const refs = target.selectedRefs ?? tracks.map(t => t.ref);
    if (target.queueIndices && target.queueIndices.length > 0) {
      const queueIndices = target.queueIndices;
      const items: MenuItem[] = [];
      if (refs.length) {
        const add = addToPlaylistItem(refs, deps);
        if (add) items.push(add);
        items.push(...offlineItems(deps, async () => refs));
      }
      if ((!target.moreOnly || items.length === 0) && deps.removeQueueIndices) {
        if (items.length) items.push({ kind: "separator" });
        items.push({
          kind: "item",
          label: "Remove from queue",
          icon: Trash,
          weight: "bold",
          danger: true,
          run: () => deps.removeQueueIndices?.(queueIndices),
        });
      }
      return items;
    }
    const items: MenuItem[] = [];
    if (refs.length) {
      if (!target.moreOnly) items.push({ kind:"item", label:"Play selected", run:() => deps.play(refs) });
      items.push({ kind:"item", label:"Play next", run:() => deps.next(refs) });
      if (!target.moreOnly) items.push({ kind:"item", label:"Add to queue", run:() => deps.last(refs) });
      const add = addToPlaylistItem(refs, deps);
      if (add) items.push(add);
    }
    const { likeMany } = deps;
    if (likeMany) {
      const eligible = tracks.filter(t => t.libraryId && (t.flags & FLAG_LIKEABLE));
      const unique = [...new Map(eligible.map(t => [t.ref, t])).values()];
      for (const liked of [true, false]) {
        const changes = unique.filter(t => t.liked !== liked);
        if (!changes.length) continue;
        const label = liked ? "Like" : "Unlike";
        const disabled = changes.length > MAX_BATCH_LIKES;
        items.push({
          kind: "item",
          label: disabled ? `${label} (max ${MAX_BATCH_LIKES})` : label,
          disabled,
          run: disabled ? undefined : () => likeMany(changes, liked),
        });
      }
    }
    if (refs.length) {
      items.push(...offlineItems(deps, async () => refs));
    }
    return items;
  }
  switch (target.kind) {
    case "track":
      return trackItems(target, deps);
    case "catalogue":
      return catalogueItems(target, deps);
    case "playlist":
      return playlistItems(target, deps);
    case "library":
      return libraryItems(target, deps);
    case "queueTrack":
      return queueTrackItems(target, deps);
    case "upNextTrack":
      return upNextTrackItems(target, deps);
    case "queueEmpty":
      return queueEmptyItems(deps);
    case "playerTool":
      return target.items ?? [];
  }
}
