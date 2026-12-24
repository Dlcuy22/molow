import { describe, expect, it } from "vitest";
import { normalizeSettingsTab, searchSettings } from "./settings-search";

describe("settings search", () => {
  it("normalizes legacy and unknown tab names", () => {
    expect(normalizeSettingsTab("integration")).toBe("integrations");
    expect(normalizeSettingsTab("integrations")).toBe("integrations");
    expect(normalizeSettingsTab("appearance")).toBe("appearance");
    expect(normalizeSettingsTab("unknown")).toBe("general");
    expect(normalizeSettingsTab(undefined)).toBe("general");
  });

  it("returns no hits for blank queries", () => {
    expect(searchSettings("")).toEqual([]);
    expect(searchSettings("   ")).toEqual([]);
  });

  it("matches entries across categories using title, section, and keywords", () => {
    const crossfade = searchSettings("crossfade");
    expect(crossfade.some((h) => h.tab === "playback" && h.sectionId === "sec-crossfade")).toBe(true);

    const dock = searchSettings("slim dock");
    expect(dock.some((h) => h.tab === "appearance" && h.sectionId === "sec-dock")).toBe(true);

    const discord = searchSettings("discord");
    expect(discord.some((h) => h.tab === "integrations" && h.sectionId === "sec-discord")).toBe(true);

    const romaji = searchSettings("romaji");
    expect(romaji.some((h) => h.tab === "lyrics" && h.sectionId === "sec-lyrics-display")).toBe(true);
  });
});
