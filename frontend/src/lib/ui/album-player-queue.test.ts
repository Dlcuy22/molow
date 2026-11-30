import { describe, expect, it } from "vitest";
import { render } from "svelte/server";
import type { QueueRow } from "../../../bindings/github.com/dlcuy22/molow/backend/models";
import AlbumPlayerQueue from "./AlbumPlayerQueue.svelte";
import { bucketSpectrum, readableAccent } from "./album-player-queue";

function row(over: Partial<QueueRow>): QueueRow {
  return {
    index: 0,
    path: "/music/a.flac",
    name: "a.flac",
    title: "Song A",
    artist: "Artist",
    album: "Album",
    coverId: "",
    active: false,
    ...over,
  };
}

describe("readableAccent", () => {
  it("preserves bright accents and lifts dark accents for dark backdrops", () => {
    expect(readableAccent("#ecd393")).toBe("#ecd393");

    const lifted = readableAccent("#1e2440");
    expect(lifted).toMatch(/^#[0-9a-f]{6}$/);
    expect(lifted).not.toBe("#1e2440");
    const r = parseInt(lifted.slice(1, 3), 16);
    const g = parseInt(lifted.slice(3, 5), 16);
    const b = parseInt(lifted.slice(5, 7), 16);
    const luma = (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255;
    expect(luma).toBeGreaterThanOrEqual(0.61);
  });

  it("returns empty string on missing or invalid hex", () => {
    expect(readableAccent("")).toBe("");
    expect(readableAccent("red")).toBe("");
  });
});

describe("bucketSpectrum", () => {
  it("returns minimum floor levels when bands array is empty", () => {
    expect(bucketSpectrum([])).toEqual([0.18, 0.18, 0.18, 0.18, 0.18, 0.18]);
  });

  it("buckets the active portion into 6 clamped levels", () => {
    // 16 bands -> 75% is 12 bands (2 per bucket), blended 0.6*avg + 0.4*peak, clamped [0.18, 1]
    const bands = [0, 0, 0.5, 0.5, 1.5, 1.5, 0.2, 0.8, 0.4, 0.4, 0.9, 0.9, 1, 1, 1, 1];
    const out = bucketSpectrum(bands);
    expect(out).toHaveLength(6);
    expect(out[0]).toBe(0.18);
    expect(out[1]).toBeCloseTo(0.5);
    expect(out[2]).toBe(1);
    expect(out[3]).toBeCloseTo(0.62);
    expect(out[4]).toBeCloseTo(0.4);
    expect(out[5]).toBeCloseTo(0.9);
  });

  it("writes into a caller-provided output buffer in place", () => {
    const buf = [0, 0, 0, 0, 0, 0];
    const ret = bucketSpectrum([0.5, 0.5, 0.8, 0.8, 0.3, 0.3, 0.6, 0.6], 6, 0.18, buf);
    expect(ret).toBe(buf);
    expect(buf[0]).toBeCloseTo(0.5);
  });
});

describe("AlbumPlayerQueue", () => {
  it("renders seamless Queue pane with accent highlight, Marquee title, and past dimming", () => {
    const { body } = render(AlbumPlayerQueue, {
      props: {
        open: true,
        playing: true,
        accent: "#ecd393",
        rows: [
          row({ index: 0, path: "/m/1.flac", title: "Earlier Track", active: false }),
          row({ index: 1, path: "/m/2.flac", title: "Now Playing", active: true }),
          row({ index: 2, path: "/m/3.flac", title: "Next Track", active: false }),
        ],
      },
    });

    expect(body).toContain('aria-label="Queue"');
    expect(body).toContain(">Queue</h2>");
    expect(body).toContain("Earlier Track");
    expect(body).toContain("Now Playing");
    expect(body).toContain("Next Track");
    expect(body).toContain('aria-current="true"');
    expect(body).toContain("color: #ecd393");
    expect(body).not.toContain("opacity-55");
    expect(body.match(/whitespace-nowrap/g)).toHaveLength(1);
    expect(body.match(/block truncate font-display/g)).toHaveLength(2);
    expect(body).toContain('data-cover-bars="random"');
    expect(body.match(/bg-white/g)).toHaveLength(6);
    expect(body).toContain("scroll-none");
    expect(body).not.toContain("scroll-thin");
    expect(body).not.toContain("drop-shadow-");
    expect(body).not.toContain("border-l");
    expect(body).not.toMatch(/<aside[^>]*bg-surface/);
  });

  it("uses spectrum bars when useSpectrumBars is true while playing", () => {
    const { body } = render(AlbumPlayerQueue, {
      props: {
        open: true,
        playing: true,
        useSpectrumBars: true,
        rows: [row({ index: 0, path: "/m/1.flac", title: "Now Playing", active: true })],
      },
    });

    expect(body).toContain('data-cover-bars="spectrum"');
    expect(body.match(/bg-white/g)).toHaveLength(6);
  });

  it("draws nothing on top of active cover when showCoverBars is false", () => {
    for (const playing of [true, false]) {
      const { body } = render(AlbumPlayerQueue, {
        props: {
          open: true,
          playing,
          showCoverBars: false,
          useSpectrumBars: true,
          rows: [row({ index: 0, path: "/m/1.flac", title: "Now Playing", coverId: "art-1", active: true })],
        },
      });

      expect(body).not.toContain("data-cover-bars");
      expect(body).not.toContain("place-items-center rounded-[6px]");
      expect(body).not.toContain("<svg");
    }
  });

  it("renders empty state when queue has no rows", () => {
    const { body } = render(AlbumPlayerQueue, {
      props: { open: true, rows: [] },
    });

    expect(body).toContain("Nothing in the queue.");
  });

  it("does not mount aside when closed", () => {
    const { body } = render(AlbumPlayerQueue, {
      props: { open: false, rows: [row({})] },
    });

    expect(body).not.toContain("<aside");
  });
});
