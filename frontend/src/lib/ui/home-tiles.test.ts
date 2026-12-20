import { describe, expect, it } from "vitest";
import { render } from "svelte/server";
import type { Album, Playlist, Shelf, SpeedItem, Track } from "../types";
import HomePage from "../../pages/HomePage.svelte";
import SpeedTile from "./SpeedTile.svelte";
import TrackTile from "./TrackTile.svelte";

function makeTrack(index: number): Track {
  return {
    ref: `local:lib-1:${index}`,
    libraryId: "lib-1",
    nativeId: `track-${index}`,
    title: `Song ${index}`,
    artist: `Artist ${index}`,
    album: `Album ${index}`,
    durationMs: 185000,
    coverId: "",
    imageUrl: `https://example.com/song-${index}.jpg`,
    liked: index === 1,
    flags: 0,
    trackNo: index,
  };
}

function makeAlbum(id: string, name: string): Album {
  return {
    id,
    libraryId: "lib-1",
    name,
    artist: "Inabakumori",
    coverId: "",
    imageUrl: `https://example.com/${id}.jpg`,
    songCount: 10,
    durationMs: 2400000,
    year: 2024,
  };
}

function makePlaylist(id: string, name: string): Playlist {
  return {
    id,
    libraryId: "lib-1",
    name,
    description: "",
    trackCount: 12,
    coverId: "",
  };
}

describe("TrackTile rank badge", () => {
  it("renders tabular-nums rank badges with emphasized top 3 styling when rank is provided", () => {
    const track = makeTrack(1);
    const first = render(TrackTile, { props: { track, rank: 1 } });
    expect(first.body).toContain("tabular-nums");
    expect(first.body).toContain(">1<");
    expect(first.body).toContain("text-fg");

    const fourth = render(TrackTile, { props: { track, rank: 4 } });
    expect(fourth.body).toContain(">4<");
    expect(fourth.body).toContain("text-muted");

    const unranked = render(TrackTile, { props: { track } });
    expect(unranked.body).not.toContain("tabular-nums");
  });
});

describe("SpeedTile", () => {
  it("renders album and playlist speed items with accessible button labels and image sources", () => {
    const albumItem: SpeedItem = {
      title: "Anticyclone",
      imageUrl: "https://example.com/anticyclone.jpg",
      album: makeAlbum("alb-1", "Anticyclone"),
    };
    const renderedAlbum = render(SpeedTile, { props: { item: albumItem } });
    expect(renderedAlbum.body).toContain('aria-label="Anticyclone"');
    expect(renderedAlbum.body).toContain("https://example.com/anticyclone.jpg");
    expect(renderedAlbum.body).toContain("Anticyclone");

    const playlistItem: SpeedItem = {
      title: "Late Night Mix",
      imageUrl: "https://example.com/mix.jpg",
      playlist: makePlaylist("playlist:mix-1", "Late Night Mix"),
    };
    const renderedPlaylist = render(SpeedTile, { props: { item: playlistItem } });
    expect(renderedPlaylist.body).toContain('aria-label="Late Night Mix"');
    expect(renderedPlaylist.body).toContain("Late Night Mix");
  });
});

describe("HomePage personalized shelves", () => {
  it("renders hero, speed dial with mixed items, and ranked most-played shelves", () => {
    const shelves: Shelf[] = [
      {
        id: "hero",
        title: "Your mix",
        subtitle: "",
        layout: "hero",
        kind: "tracks",
        items: [makeTrack(1), makeTrack(2)],
        albums: [],
        artists: [],
        playlists: [],
        videos: [],
        speedItems: [],
      },
      {
        id: "speed-dial",
        title: "Speed dial",
        subtitle: "",
        layout: "speeddial",
        kind: "speeddial",
        items: [],
        albums: [],
        artists: [],
        playlists: [],
        videos: [],
        speedItems: [
          { title: "Pin Track", track: makeTrack(3) },
          { title: "Pin Album", album: makeAlbum("alb-2", "Pin Album") },
        ],
      },
      {
        id: "most-played",
        title: "Most played",
        subtitle: "April",
        layout: "grid2",
        kind: "tracks",
        ranked: true,
        items: [makeTrack(4), makeTrack(5)],
        albums: [],
        artists: [],
        playlists: [],
        videos: [],
        speedItems: [],
      },
    ];

    const { body } = render(HomePage, {
      props: {
        hasLibraries: true,
        libraryId: "lib-1",
        greeting: "For you tonight",
        shelves,
      },
    });

    expect(body).toContain("For you tonight");
    expect(body).toContain("Song 1");
    expect(body).toContain("Song 2");
    expect(body).toContain("Speed dial");
    expect(body).toContain("Pin Track");
    expect(body).toContain("Pin Album");
    expect(body).toContain("Most played");
    expect(body).toContain("tabular-nums");
    expect(body).toContain(">1<");
    expect(body).toContain(">2<");
  });
});
