import { describe, expect, it } from "vitest";
import { render } from "svelte/server";
import type { Snapshot } from "../../bindings/github.com/dlcuy22/molow/backend/models";
import { EMPTY } from "../lib/store";
import AlbumPlayer from "./AlbumPlayer.svelte";

const baseSnap: Snapshot = {
  ...EMPTY,
  state: "playing",
  path: "navidrome:lib1:song1",
  title: "Track",
  artist: "Artist",
  duration: 240_000,
  position: 10_000,
  queue: [
    {
      index: 0,
      path: "navidrome:lib1:song1",
      name: "song1.flac",
      title: "Track",
      artist: "Artist",
      album: "Album",
      coverId: "",
      active: true,
    },
  ],
  queueIdx: 0,
};

describe("AlbumPlayer", () => {
  it("replaces play/pause with spinner and download progress while seek buffering", () => {
    const { body } = render(AlbumPlayer, {
      props: {
        snap: {
          ...baseSnap,
          seekLoading: true,
          seekTargetMs: 180_000,
          streamDownloadedBytes: 12 * 1024 * 1024,
          streamTotalBytes: 44 * 1024 * 1024,
        },
        lyrics: {
          source: "remote",
          synced: true,
          provider: "lrclib",
          lines: [
            { timeMs: 5_000, text: "First line", translation: "" },
            { timeMs: 175_000, text: "Target line", translation: "" },
          ],
        },
      },
    });

    expect(body).toContain('aria-label="Buffering seek target"');
    expect(body).toContain("12.0 / 44.0 MB");
    expect(body).toContain('aria-valuetext="3:00 of 4:00"');
    expect(body).not.toContain('aria-label="Pause"');
    expect(body).not.toContain('aria-label="Play"');
  });
});
