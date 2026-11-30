import { describe, expect, it } from "vitest";
import { render } from "svelte/server";
import AlbumPlayerTools from "./AlbumPlayerTools.svelte";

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
});
