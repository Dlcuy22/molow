import { describe, expect, it } from "vitest";
import { render } from "svelte/server";
import type { Snapshot } from "../../bindings/github.com/dlcuy22/molow/backend/models";
import { get } from "svelte/store";
import { appSettings, EMPTY } from "../lib/store";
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

function withQualityPill(enabled: boolean, fn: () => void): void {
  const prev = get(appSettings);
  appSettings.set({
    ...prev,
    playback: { ...prev.playback, showAudioQualityPill: enabled },
  });
  try {
    fn();
  } finally {
    appSettings.set(prev);
  }
}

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

  it("hides the audio quality pill by default when the setting is off", () => {
    const { body } = render(AlbumPlayer, {
      props: {
        snap: {
          ...baseSnap,
          codec: "opus",
          bitrateKbps: 133,
          sampleRate: 48000,
        },
      },
    });

    expect(body).not.toContain("OPUS 133 Kbps 48 kHz");
  });

  it("renders the audio quality pill in normal and fullscreen video HUD when enabled", () => {
    withQualityPill(true, () => {
      const { body } = render(AlbumPlayer, {
        props: {
          snap: {
            ...baseSnap,
            codec: "opus",
            bitrateKbps: 133,
            sampleRate: 48000,
          },
          videoFullscreen: true,
        },
      });

      expect(body).toContain("OPUS 133 Kbps 48 kHz");
      expect(body).toContain("rounded-md bg-fg/10");
      expect(body).toContain("text-muted");
    });
  });

  it("hides the audio quality pill while seek download progress is shown", () => {
    withQualityPill(true, () => {
      const { body } = render(AlbumPlayer, {
        props: {
          snap: {
            ...baseSnap,
            codec: "opus",
            bitrateKbps: 133,
            sampleRate: 48000,
            seekLoading: true,
            seekTargetMs: 120_000,
            streamDownloadedBytes: 5 * 1024 * 1024,
            streamTotalBytes: 20 * 1024 * 1024,
          },
        },
      });

      expect(body).toContain("5.0 / 20.0 MB");
      expect(body).not.toContain("OPUS 133 Kbps 48 kHz");
    });
  });

  it("hides the audio quality pill when codec is unknown", () => {
    withQualityPill(true, () => {
      const { body } = render(AlbumPlayer, {
        props: {
          snap: {
            ...baseSnap,
            codec: "",
            bitrateKbps: 133,
            sampleRate: 48000,
          },
        },
      });

      expect(body).not.toContain("133 Kbps");
    });
  });

  it("shows buffering spinner and progress while uncached audio stalls without a seek", () => {
    withQualityPill(true, () => {
      const stalled = render(AlbumPlayer, {
        props: {
          snap: {
            ...baseSnap,
            codec: "opus",
            bitrateKbps: 133,
            sampleRate: 48000,
            buffering: true,
            streamDownloadedBytes: 4 * 1024 * 1024,
            streamTotalBytes: 16 * 1024 * 1024,
          },
        },
      });
      expect(stalled.body).toContain('aria-label="Buffering audio"');
      expect(stalled.body).toContain("4.0 / 16.0 MB");
      expect(stalled.body).not.toContain("OPUS 133 Kbps 48 kHz");
      expect(stalled.body).not.toContain('aria-label="Pause"');

      const resolving = render(AlbumPlayer, {
        props: {
          snap: {
            ...baseSnap,
            codec: "opus",
            bitrateKbps: 133,
            sampleRate: 48000,
            buffering: true,
            streamDownloadedBytes: 0,
            streamTotalBytes: 0,
          },
        },
      });
      expect(resolving.body).toContain('aria-label="Buffering audio"');
      expect(resolving.body).not.toContain("0.0 MB");
      expect(resolving.body).toContain("OPUS 133 Kbps 48 kHz");
    });
  });
});
