import { beforeEach, describe, expect, it, vi } from "vitest";

const lyricsCall = vi.fn();
const orderCall = vi.fn();
const probeCall = vi.fn();
const selectCall = vi.fn();
const setOrderCall = vi.fn();

vi.mock("../../bindings/github.com/dlcuy22/molow/backend", () => ({
  PlayerService: {
    Lyrics: (path: string) => lyricsCall(path),
    LyricsProviderOrder: () => orderCall(),
    ProbeLyricsProvider: (path: string, provider: string) => probeCall(path, provider),
    SelectLyricsProvider: (path: string, provider: string, raw: string) =>
      selectCall(path, provider, raw),
    SetLyricsProviderOrder: (order: string[]) => setOrderCall(order),
  },
}));

import {
  DEFAULT_LYRIC_PROVIDERS,
  clearLyricsProbeCache,
  loadLyrics,
  lyricsProviderOrder,
  peekLyricsProbe,
  probeLyricsProvider,
  resolveLyricsProviderOrder,
  resolveLyricsProviderPreset,
  selectLyricsProvider,
  setLyricsProviderOrder,
} from "./library";

// sheet builds the document shape the binding returns, with the fields the
// loader reads.
function sheet(synced: boolean) {
  return {
    lines: [{ timeMs: synced ? 1200 : 0, text: "a line", translation: "" }],
    synced,
    source: "ytmusic",
  };
}

describe("loadLyrics", () => {
  beforeEach(() => {
    lyricsCall.mockReset();
  });

  it("keeps a timed sheet", async () => {
    lyricsCall.mockResolvedValue(sheet(true));

    await expect(loadLyrics("ytm:abc123")).resolves.toEqual(sheet(true));
  });

  it("rejects an untimed sheet as no lyrics", async () => {
    // A catalogue video has lyrics but no cue ranges, and the player follows a
    // line by its timestamp, so showing them would leave the column stuck.
    lyricsCall.mockResolvedValue(sheet(false));

    await expect(loadLyrics("ytm:abc123")).resolves.toBeNull();
  });

  it("rejects a local sheet that carries no timestamps", async () => {
    lyricsCall.mockResolvedValue(sheet(false));

    await expect(loadLyrics("/music/01. Song.flac")).resolves.toBeNull();
  });

  it("treats a missing document and a failed request as no lyrics", async () => {
    lyricsCall.mockResolvedValueOnce(null);
    await expect(loadLyrics("ytm:abc123")).resolves.toBeNull();

    lyricsCall.mockRejectedValueOnce(new Error("network down"));
    await expect(loadLyrics("ytm:abc123")).resolves.toBeNull();
  });

  it("does not call the backend without a track", async () => {
    await expect(loadLyrics("")).resolves.toBeNull();
    expect(lyricsCall).not.toHaveBeenCalled();
  });
});

describe("switch lyrics helpers", () => {
  beforeEach(() => {
    orderCall.mockReset();
    probeCall.mockReset();
    selectCall.mockReset();
    setOrderCall.mockReset();
  });

  it("falls back to default provider order on error", async () => {
    orderCall.mockRejectedValueOnce(new Error("unavailable"));
    await expect(lyricsProviderOrder()).resolves.toEqual([...DEFAULT_LYRIC_PROVIDERS]);
  });

  it("maps available probe results with word or line syncType", async () => {
    probeCall.mockResolvedValueOnce({
      provider: "unison",
      available: true,
      syncType: "word",
      raw: "[00:01.00]hello",
      doc: {
        lines: [{ timeMs: 1000, text: "hello", translation: "" }],
        synced: true,
        source: "",
        provider: "unison",
      },
    });
    const res = await probeLyricsProvider("ytm:vid1", "unison");
    expect(res.available).toBe(true);
    expect(res.syncType).toBe("word");
    expect(res.doc?.provider).toBe("unison");

    probeCall.mockResolvedValueOnce({
      provider: "lrclib",
      available: false,
      syncType: "",
      raw: "",
      doc: null,
    });
    const miss = await probeLyricsProvider("ytm:vid1", "lrclib");
    expect(miss.available).toBe(false);
    expect(miss.doc).toBeNull();
  });

  it("reports a stalled probe as failed once the timeout passes, and cancels the call", async () => {
    vi.useFakeTimers();
    try {
      const cancel = vi.fn();
      const stalled = Object.assign(new Promise(() => {}), { cancel });
      probeCall.mockReturnValueOnce(stalled);

      const pending = probeLyricsProvider("ytm:stall", "kugou", 5000);
      await vi.advanceTimersByTimeAsync(5000);
      const res = await pending;

      expect(res).toMatchObject({ available: false, failed: true, doc: null });
      expect(cancel).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("reports a rejected probe as failed rather than as an empty result", async () => {
    probeCall.mockRejectedValueOnce(new Error("backend down"));
    const res = await probeLyricsProvider("ytm:err", "lrclib");

    expect(res).toMatchObject({ available: false, failed: true });
  });

  it("reuses a hit for the same track but retries a miss", async () => {
    const hit = {
      provider: "lyricsplus",
      available: true,
      syncType: "line",
      raw: "[00:01.00]hi",
      doc: { lines: [{ timeMs: 1000, text: "hi", translation: "" }], synced: true, source: "" },
    };
    probeCall.mockResolvedValue(hit);
    await probeLyricsProvider("ytm:cache", "lyricsplus");
    await probeLyricsProvider("ytm:cache", "lyricsplus");
    expect(probeCall).toHaveBeenCalledTimes(1);
    expect(peekLyricsProbe("ytm:cache", "lyricsplus")?.available).toBe(true);
    expect(peekLyricsProbe("ytm:other", "lyricsplus")).toBeUndefined();

    probeCall.mockReset();
    probeCall.mockResolvedValue({ provider: "kugou", available: false, syncType: "", raw: "", doc: null });
    await probeLyricsProvider("ytm:cache", "kugou");
    await probeLyricsProvider("ytm:cache", "kugou");
    expect(probeCall).toHaveBeenCalledTimes(2);
    expect(peekLyricsProbe("ytm:cache", "kugou")).toBeUndefined();
  });

  it("drops cached hits when the probe cache is cleared after a settings change", async () => {
    const hit = {
      provider: "lyricsplus",
      available: true,
      syncType: "line",
      raw: "[00:01.00]hi",
      doc: { lines: [{ timeMs: 1000, text: "hi", translation: "" }], synced: true, source: "" },
    };
    probeCall.mockResolvedValue(hit);
    await probeLyricsProvider("ytm:romcache", "lyricsplus");
    expect(peekLyricsProbe("ytm:romcache", "lyricsplus")?.available).toBe(true);

    clearLyricsProbeCache();
    expect(peekLyricsProbe("ytm:romcache", "lyricsplus")).toBeUndefined();

    probeCall.mockReset();
    probeCall.mockResolvedValue(hit);
    await probeLyricsProvider("ytm:romcache", "lyricsplus");
    expect(probeCall).toHaveBeenCalledTimes(1);
  });

  it("returns mapped synced document when selecting a provider", async () => {
    selectCall.mockResolvedValueOnce({
      lines: [{ timeMs: 2000, text: "line", translation: "" }],
      synced: true,
      source: "/tmp/vid1.lrc",
      provider: "lrclib",
    });
    const doc = await selectLyricsProvider("ytm:vid1", "lrclib", "[00:02.00]line");
    expect(doc?.provider).toBe("lrclib");
    expect(doc?.source).toBe("/tmp/vid1.lrc");
  });

  it("persists custom provider priority order and falls back on error", async () => {
    setOrderCall.mockResolvedValueOnce(["petitlyrics", "unison"]);
    await expect(setLyricsProviderOrder(["petitlyrics", "unison"])).resolves.toEqual([
      "petitlyrics",
      "unison",
    ]);

    setOrderCall.mockRejectedValueOnce(new Error("save failed"));
    await expect(setLyricsProviderOrder(["kugou", "lrclib"])).resolves.toEqual([
      "kugou",
      "lrclib",
    ]);
  });

  it("resolves preloaded provider order from custom order or preset synchronously", () => {
    expect(resolveLyricsProviderOrder({ providerPreset: "wide", providerOrder: [] })).toEqual([
      "unison",
      "petitlyrics",
      "betterlyrics",
      "lyricsplus",
      "kugou",
      "lrclib",
      "native",
    ]);

    expect(
      resolveLyricsProviderOrder({
        providerPreset: "balanced",
        providerOrder: ["petitlyrics", "kugou", "unknown"],
      }),
    ).toEqual(["petitlyrics", "kugou", "unison", "betterlyrics", "lyricsplus", "lrclib", "native"]);

    expect(resolveLyricsProviderPreset({ providerPreset: "custom", providers: { petitlyrics: true } })).toBe(
      "custom",
    );
    expect(resolveLyricsProviderPreset({ providerPreset: "custom", providers: { petitlyrics: false } })).toBe(
      "custom",
    );
    expect(resolveLyricsProviderPreset({ providerPreset: "wide", providers: { petitlyrics: false } })).toBe(
      "quality",
    );
    expect(resolveLyricsProviderPreset({ providerPreset: "wide", providers: { petitlyrics: true } })).toBe(
      "wide",
    );
    expect(resolveLyricsProviderPreset({ providerPreset: "balanced", providers: { petitlyrics: true } })).toBe(
      "balanced",
    );
  });
});
