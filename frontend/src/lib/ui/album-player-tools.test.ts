import { describe, expect, it } from "vitest";
import { render } from "svelte/server";
import ArrowsLeftRightIcon from "phosphor-svelte/lib/ArrowsLeftRightIcon";
import AlbumPlayerTools from "./AlbumPlayerTools.svelte";
import SwitchLyricsModal from "./SwitchLyricsModal.svelte";

describe("AlbumPlayerTools", () => {
  it("renders Lyrics and Queue as simple toggle buttons without a radiogroup", () => {
    const { body } = render(AlbumPlayerTools);

    expect(body).not.toContain('role="radiogroup"');
    expect(body).not.toContain('role="radio"');
    expect(body).toContain('aria-label="Lyrics" aria-pressed="false"');
    expect(body).toContain('aria-label="Queue" aria-pressed="false"');
  });

  it("reflects active state on Lyrics and Queue toggle buttons", () => {
    const { body } = render(AlbumPlayerTools, {
      props: { lyricsActive: true, queueActive: true },
    });

    expect(body).toContain('aria-label="Lyrics" aria-pressed="true"');
    expect(body).toContain('aria-label="Queue" aria-pressed="true"');
  });

  it("renders a dot under active toggle icons while keeping regular weight", () => {
    const off = render(AlbumPlayerTools, {
      props: { translateActive: false },
    });
    expect(off.body).toContain('aria-label="Translate lyrics" aria-pressed="false"');
    expect(off.body).toContain("M247.15,212.42");
    expect(off.body).not.toContain("size-1");

    const on = render(AlbumPlayerTools, {
      props: { translateActive: true },
    });
    expect(on.body).toContain('aria-label="Translate lyrics" aria-pressed="true"');
    expect(on.body).toContain("M247.15,212.42");
    expect(on.body).not.toContain("M160,129.89");
    expect(on.body).toContain("size-1");
  });

  it("renders enabled Audio effects and Settings buttons without hover scale class", () => {
    const { body } = render(AlbumPlayerTools);

    expect(body).toContain('aria-label="Audio effects"');
    expect(body).toContain('aria-label="Settings"');
    expect(body).not.toContain("dock-btn");
    expect(body).not.toContain('aria-disabled="true"');
    expect(body).not.toContain("Coming soon");
  });

  it("accepts optional contextMenus props per tool without altering toolbar rendering", () => {
    const { body } = render(AlbumPlayerTools, {
      props: {
        contextMenus: {
          lyrics: [{ kind: "item", label: "Switch lyrics", icon: ArrowsLeftRightIcon }],
          queue: [{ kind: "item", label: "Clear queue" }],
        },
      },
    });

    expect(body).toContain('aria-label="Lyrics"');
    expect(body).toContain('aria-label="Queue"');
    expect(body).not.toContain("Switch lyrics");
  });
});

describe("SwitchLyricsModal", () => {
  const sheet = {
    lines: [{ timeMs: 1000, text: "hello", translation: "", words: [{ text: "hello", startMs: 1000, endMs: 1500 }] }],
    synced: true,
    source: "/lyrics/test123.lrc",
    provider: "unison",
  };

  it("renders a borderless semi-transparent provider list matching AlbumPlayer display typography", () => {
    const { body } = render(SwitchLyricsModal, {
      props: {
        trackPath: "ytm:test123",
        activeProvider: "unison",
        currentDoc: sheet,
        onclose: () => {},
      },
    });

    expect(body).toContain('role="dialog"');
    expect(body).toContain('aria-label="Switch lyrics"');
    expect(body).toContain("bg-surface/65");
    expect(body).toContain("font-display");
    expect(body).toContain("backdrop-blur-md");
    expect(body).toContain("Unison");
    expect(body).toContain("BetterLyrics");
    expect(body).toContain("PetitLyrics");
    expect(body).toContain("Native");
    expect(body).toContain('aria-label="Hold to preview Unison"');
    expect(body).toContain('aria-label="Use Unison lyrics"');
    expect(body).toContain("Drag to reorder Unison, position 1 of 7");
    // The spinner ring is drawn with a border; the dialog itself must have none.
    const dialogTag = body.match(/<div class="switch-lyrics-dialog[^>]*>/)?.[0] ?? "";
    expect(dialogTag).not.toContain("border");
    expect(dialogTag).not.toContain("shadow");
    expect(body).not.toContain("shadow-menu");
  });

  it("marks the current provider by row color alone, with no badge", () => {
    const { body } = render(SwitchLyricsModal, {
      props: { trackPath: "ytm:test123", activeProvider: "unison", currentDoc: sheet, onclose: () => {} },
    });

    expect(body).not.toContain("Current");
    expect(body.match(/aria-current="true"/g)).toHaveLength(1);
    expect(body).toContain("bg-fg/[0.14]");
  });

  it("fills the current row from the loaded sheet instead of a loading state", () => {
    const { body } = render(SwitchLyricsModal, {
      props: { trackPath: "ytm:test123", activeProvider: "unison", currentDoc: sheet, onclose: () => {} },
    });

    // Every other provider is still being checked; only the current row is settled.
    expect(body.match(/aria-label="Checking"/g)).toHaveLength(6);
    expect(body).toContain('aria-label="Word synced"');
  });

  it("matches native row as current when source lyrics come from ytmusic or navidrome", () => {
    const ytm = render(SwitchLyricsModal, {
      props: {
        trackPath: "ytm:test123",
        activeProvider: "ytmusic",
        currentDoc: { ...sheet, provider: "ytmusic" },
        onclose: () => {},
      },
    });
    expect(ytm.body).toMatch(/disabled[^>]*aria-label="Use Native lyrics"/);
    expect(ytm.body.match(/aria-current="true"/g)).toHaveLength(1);
  });

  it("disables applying the provider that is already in use", () => {
    const { body } = render(SwitchLyricsModal, {
      props: { trackPath: "ytm:test123", activeProvider: "unison", currentDoc: sheet, onclose: () => {} },
    });

    expect(body).toMatch(/disabled[^>]*aria-label="Use Unison lyrics"/);
  });

  it("renders the preloaded provider order immediately on the first frame", () => {
    const { body } = render(SwitchLyricsModal, {
      props: {
        trackPath: "ytm:test123",
        activeProvider: "petitlyrics",
        currentDoc: { ...sheet, provider: "petitlyrics" },
        providerOrder: ["petitlyrics", "betterlyrics", "unison", "lyricsplus", "kugou", "lrclib", "native"],
        onclose: () => {},
      },
    });

    expect(body.indexOf("PetitLyrics")).toBeLessThan(body.indexOf("BetterLyrics"));
    expect(body.indexOf("BetterLyrics")).toBeLessThan(body.indexOf("Unison"));
  });

  it("shows UsersIcon inside the W badge when lyrics have multiple agents", () => {
    const multiDoc = {
      lines: [
        {
          timeMs: 1000,
          text: "first",
          translation: "",
          agent: "v1",
          words: [{ text: "first", startMs: 1000, endMs: 1400 }],
        },
        {
          timeMs: 1500,
          text: "second",
          translation: "",
          agent: "v2",
          words: [{ text: "second", startMs: 1500, endMs: 1900 }],
        },
      ],
      synced: true,
      source: "/lyrics/duet.lrc",
      provider: "unison",
    };

    const { body } = render(SwitchLyricsModal, {
      props: {
        trackPath: "ytm:duet1",
        activeProvider: "unison",
        currentDoc: multiDoc,
        onclose: () => {},
      },
    });

    expect(body).toContain('aria-label="Word synced, multi-singer"');
    expect(body).toContain("w-10");
  });
});
