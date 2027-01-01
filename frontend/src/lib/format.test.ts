import { describe, expect, it } from "vitest";
import {
  baseName,
  displayTitle,
  fillFrac,
  formatAudioQualityPill,
  formatDownloadProgress,
  formatHistoryDate,
  formatTime,
  isRemoteRef,
  normalizeStreamSizeUnit,
} from "./format";

// The range fill style takes a 0..1 fraction and meets the thumb centre only
// when the fraction equals the value's position in [min, max]. These pin the
// mapping, including the slider cases in the visualizer panel.
describe("fillFrac", () => {
  it("maps the points slider value to its track position", () => {
    // Points 150 on [16, 256], the reported broken case.
    expect(fillFrac(150, 16, 256)).toBeCloseTo(134 / 240, 10);
  });

  it("maps the low cut slider value to its track position", () => {
    expect(fillFrac(20, 10, 500)).toBeCloseTo(10 / 490, 10);
  });

  it("pins the extremes so the fill meets the thumb at both ends", () => {
    expect(fillFrac(10, 10, 500)).toBe(0);
    expect(fillFrac(500, 10, 500)).toBe(1);
    expect(fillFrac(0, 0, 100)).toBe(0);
    expect(fillFrac(100, 0, 100)).toBe(1);
  });

  it("clamps wayward values instead of pushing past the thumb", () => {
    expect(fillFrac(-5, 0, 100)).toBe(0);
    expect(fillFrac(150, 0, 100)).toBe(1);
  });

  it("returns 0 for a zero span or non-finite input", () => {
    expect(fillFrac(50, 100, 100)).toBe(0);
    expect(fillFrac(50, 100, 50)).toBe(0);
    expect(fillFrac(NaN, 0, 100)).toBe(0);
    expect(fillFrac(50, 0, NaN)).toBe(0);
  });
});

// A provider reference is an identifier, not a path. If it leaked into the
// display helpers, the UI would show "ytm:abc123" as a track title.
describe("remote references", () => {
  it("are recognised by their scheme", () => {
    expect(isRemoteRef("ytm:abc123")).toBe(true);
    expect(isRemoteRef("/m/a.opus")).toBe(false);
    expect(isRemoteRef("")).toBe(false);
  });

  it("have no file name to fall back on", () => {
    expect(baseName("ytm:abc123")).toBe("");
    expect(displayTitle("", "ytm:abc123")).toBe("");
  });

  it("still show the tag when the track has one", () => {
    expect(displayTitle("A Song", "ytm:abc123")).toBe("A Song");
  });
});

// A YouTube Music search result carries its own duration. Zero is a real
// duration here, so the row only asks for a label when the catalogue gave one;
// the helper itself must not read 0 as unknown, because the transport shows
// "0:00" at the start of a track.
describe("formatTime", () => {
  it("renders an unknown duration as unknown, not as zero", () => {
    expect(formatTime(-1)).toBe("--:--");
    expect(formatTime(NaN)).toBe("--:--");
  });

  it("renders a real zero as zero", () => {
    expect(formatTime(0)).toBe("0:00");
  });

  it("renders m:ss, and h:mm:ss past an hour", () => {
    expect(formatTime(210000)).toBe("3:30");
    expect(formatTime(3_661_000)).toBe("1:01:01");
  });
});

describe("formatDownloadProgress", () => {
  it("normalizes unknown units to mb", () => {
    expect(normalizeStreamSizeUnit(undefined)).toBe("mb");
    expect(normalizeStreamSizeUnit("TB")).toBe("mb");
    expect(normalizeStreamSizeUnit("KB")).toBe("kb");
    expect(normalizeStreamSizeUnit("gb")).toBe("gb");
  });

  it("formats downloaded and total sizes in kb, mb, and gb", () => {
    const dl = 12 * 1024 * 1024;
    const total = 44 * 1024 * 1024;
    expect(formatDownloadProgress(dl, total, "kb")).toBe("12288 / 45056 KB");
    expect(formatDownloadProgress(dl, total, "mb")).toBe("12.0 / 44.0 MB");
    expect(formatDownloadProgress(dl, total, "gb")).toBe("0.01 / 0.04 GB");
  });

  it("omits unknown totals", () => {
    expect(formatDownloadProgress(5 * 1024 * 1024, 0, "mb")).toBe("5.0 MB");
  });
});

describe("formatHistoryDate", () => {
  const now = new Date(2026, 11, 17, 15, 30).getTime();
  const at = (y: number, mo: number, d: number, h: number, mi: number) =>
    Math.floor(new Date(y, mo, d, h, mi).getTime() / 1000);
  const timeOf = (sec: number) =>
    new Date(sec * 1000).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });

  it("renders the clock time for today", () => {
    const sec = at(2026, 11, 17, 9, 5);
    expect(formatHistoryDate(sec, now)).toBe(timeOf(sec));
  });

  it("prefixes yesterday", () => {
    const sec = at(2026, 11, 16, 9, 5);
    expect(formatHistoryDate(sec, now)).toBe(`Yesterday ${timeOf(sec)}`);
  });

  it("renders a short date for older plays, with the year across years", () => {
    const recent = formatHistoryDate(at(2026, 11, 1, 9, 5), now);
    expect(recent).toContain("1");
    expect(recent).not.toContain("Yesterday");
    expect(formatHistoryDate(at(2025, 11, 17, 9, 5), now)).toContain("2025");
  });

  it("renders nothing for an invalid time", () => {
    expect(formatHistoryDate(NaN, now)).toBe("");
  });
});

describe("formatAudioQualityPill", () => {
  it("formats codec, bitrate, and sample rate", () => {
    expect(formatAudioQualityPill("opus", 133, 48000)).toBe("OPUS 133 kbps 48 kHz");
    expect(formatAudioQualityPill("aac", 128.4, 48000)).toBe("AAC 128 kbps 48 kHz");
    expect(formatAudioQualityPill("flac", 708, 48000)).toBe("FLAC 708 kbps 48 kHz");
    expect(formatAudioQualityPill("mp3", 192, 48000)).toBe("MP3 192 kbps 48 kHz");
    expect(formatAudioQualityPill("wav", 3072, 48000)).toBe("WAV 3072 kbps 48 kHz");
  });

  it("omits bitrate while unknown and falls back to 48 kHz when rate is unset", () => {
    expect(formatAudioQualityPill("opus", 0, 48000)).toBe("OPUS 48 kHz");
    expect(formatAudioQualityPill("flac", 708, 0)).toBe("FLAC 708 kbps 48 kHz");
  });

  it("returns empty string when codec is unknown", () => {
    expect(formatAudioQualityPill("", 128, 48000)).toBe("");
    expect(formatAudioQualityPill("   ", 0, 48000)).toBe("");
  });
});
