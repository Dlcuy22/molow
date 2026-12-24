import { describe, expect, it } from "vitest";
import { render } from "svelte/server";
import SettingsPanel from "./SettingsPanel.svelte";
import VisualOptionCards from "./VisualOptionCards.svelte";
import OverlayPreviewCard from "./OverlayPreviewCard.svelte";
import SettingGroup from "./SettingGroup.svelte";

describe("SettingsPanel", () => {
  it("renders nothing when closed", () => {
    const { body } = render(SettingsPanel, {
      props: { open: false, onclose: () => {} },
    });

    expect(body).not.toContain('role="dialog"');
  });

  it("renders the two-column sidebar with search, all 8 categories, and grouped cards", () => {
    const { body } = render(SettingsPanel, {
      props: { open: true, onclose: () => {} },
    });

    expect(body).toContain('aria-label="Search settings"');
    for (const label of [
      "General",
      "Appearance",
      "Playback",
      "Lyrics",
      "Integrations",
      "Stream &amp; Cache",
      "Experimental",
      "About",
    ]) {
      expect(body).toContain(label);
    }
    expect(body).toContain('id="sec-window"');
    expect(body).toContain('id="sec-ytm-behavior"');
    expect(body).toContain('id="sec-logging"');
    expect(body).toContain("rounded-xl border border-line/50 bg-bg");
  });
});

describe("Settings visual components", () => {
  it("renders radio visual option cards with selected check state", () => {
    const { body } = render(VisualOptionCards, {
      props: {
        ariaLabel: "Track transition",
        value: "crossfade",
        options: [
          { value: "gapless", label: "Gapless", description: "Clean switch" },
          { value: "crossfade", label: "Crossfade", description: "Smooth blend" },
        ],
        preview: (() => {}) as never,
        onchange: () => {},
      },
    });

    expect(body).toContain('role="radiogroup"');
    expect(body).toContain('aria-checked="true"');
    expect(body).toContain('aria-checked="false"');
    expect(body).toContain("Gapless");
    expect(body).toContain("Crossfade");
  });

  it("reflects overlay enabled and opacity in OverlayPreviewCard", () => {
    const enabled = render(OverlayPreviewCard, {
      props: { enabled: true, opacity: 65 },
    });
    expect(enabled.body).toContain("Now Playing");
    expect(enabled.body).toContain("65%");
    expect(enabled.body).not.toContain("opacity-45");

    const disabled = render(OverlayPreviewCard, {
      props: { enabled: false, opacity: 20 },
    });
    expect(disabled.body).toContain("opacity-45");
  });

  it("renders SettingGroup inside a raised card container", () => {
    const { body } = render(SettingGroup, {
      props: {
        id: "sec-test",
        label: "Sample group",
        children: (() => {}) as never,
      },
    });

    expect(body).toContain("Sample group");
    expect(body).toContain('id="sec-test"');
    expect(body).toContain("bg-bg");
  });
});
