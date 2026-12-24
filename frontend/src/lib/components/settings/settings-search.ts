export type SettingsTab =
  | "general"
  | "appearance"
  | "playback"
  | "lyrics"
  | "integrations"
  | "stream"
  | "experimental"
  | "about";

export interface SettingsNavItem {
  id: SettingsTab;
  label: string;
}

export interface SettingsNavGroup {
  label: string;
  items: SettingsNavItem[];
}

export const SETTINGS_NAV_GROUPS: SettingsNavGroup[] = [
  {
    label: "Core",
    items: [
      { id: "general", label: "General" },
      { id: "appearance", label: "Appearance" },
      { id: "playback", label: "Playback" },
      { id: "lyrics", label: "Lyrics" },
    ],
  },
  {
    label: "Connections & System",
    items: [
      { id: "integrations", label: "Integrations" },
      { id: "stream", label: "Stream & Cache" },
      { id: "experimental", label: "Experimental" },
      { id: "about", label: "About" },
    ],
  },
];

export const TAB_LABELS: Record<SettingsTab, string> = {
  general: "General",
  appearance: "Appearance",
  playback: "Playback",
  lyrics: "Lyrics",
  integrations: "Integrations",
  stream: "Stream & Cache",
  experimental: "Experimental",
  about: "About",
};

export function normalizeSettingsTab(raw?: string): SettingsTab {
  if (raw === "integration" || raw === "integrations") {
    return "integrations";
  }
  if (
    raw === "general" ||
    raw === "appearance" ||
    raw === "playback" ||
    raw === "lyrics" ||
    raw === "stream" ||
    raw === "experimental" ||
    raw === "about"
  ) {
    return raw;
  }
  return "general";
}

export interface SettingsSearchEntry {
  title: string;
  keywords: string;
  tab: SettingsTab;
  sectionId: string;
  sectionLabel: string;
}

export const SETTINGS_SEARCH_INDEX: SettingsSearchEntry[] = [
  {
    title: "When closing window",
    keywords: "tray minimize exit close quit app",
    tab: "general",
    sectionId: "sec-window",
    sectionLabel: "Window",
  },
  {
    title: "When choosing a track from YouTube Music",
    keywords: "ytm click track action queue next play immediately clear",
    tab: "general",
    sectionId: "sec-ytm-behavior",
    sectionLabel: "YouTube Music",
  },
  {
    title: "Enable log file",
    keywords: "logs diagnostics debug disk",
    tab: "general",
    sectionId: "sec-logging",
    sectionLabel: "Logging",
  },
  {
    title: "Log level",
    keywords: "info debug verbose logging",
    tab: "general",
    sectionId: "sec-logging",
    sectionLabel: "Logging",
  },
  {
    title: "Log file location",
    keywords: "folder path browse logs",
    tab: "general",
    sectionId: "sec-logging",
    sectionLabel: "Logging",
  },
  {
    title: "Clear log file",
    keywords: "delete empty reset logs",
    tab: "general",
    sectionId: "sec-logging",
    sectionLabel: "Logging",
  },
  {
    title: "Album player background",
    keywords: "gradient image blurred backdrop shader",
    tab: "appearance",
    sectionId: "sec-album-player",
    sectionLabel: "Album player",
  },
  {
    title: "Use shader",
    keywords: "warp animated cover webgl",
    tab: "appearance",
    sectionId: "sec-album-player",
    sectionLabel: "Album player",
  },
  {
    title: "Album player visualizer",
    keywords: "spectrum bars full minimal off delay dynamic scale fft",
    tab: "appearance",
    sectionId: "sec-visualizer",
    sectionLabel: "Visualizer",
  },
  {
    title: "Visualizer delay",
    keywords: "sync timing lag offset ms",
    tab: "appearance",
    sectionId: "sec-visualizer",
    sectionLabel: "Visualizer",
  },
  {
    title: "Play/Pause control style",
    keywords: "dock transport button default simple",
    tab: "appearance",
    sectionId: "sec-dock",
    sectionLabel: "Dock & Controls",
  },
  {
    title: "Dock style",
    keywords: "large slim compact bar bottom",
    tab: "appearance",
    sectionId: "sec-dock",
    sectionLabel: "Dock & Controls",
  },
  {
    title: "Dock's progressbar animation",
    keywords: "seek bar smooth step gpu",
    tab: "appearance",
    sectionId: "sec-dock",
    sectionLabel: "Dock & Controls",
  },
  {
    title: "Fullscreen player layout & video",
    keywords: "no lyrics center tools hover video quality queue bars accuracy",
    tab: "appearance",
    sectionId: "sec-fullscreen",
    sectionLabel: "Fullscreen player",
  },
  {
    title: "Now Playing Overlay",
    keywords: "overlay corner popup opacity monitor ctrl+alt+o",
    tab: "appearance",
    sectionId: "sec-overlay",
    sectionLabel: "Overlay",
  },
  {
    title: "Transition & Crossfade",
    keywords: "gapless crossfade blend duration seconds same album",
    tab: "playback",
    sectionId: "sec-crossfade",
    sectionLabel: "Transition",
  },
  {
    title: "Volume step & acceleration",
    keywords: "volume wheel step ramp acceleration ms",
    tab: "playback",
    sectionId: "sec-volume",
    sectionLabel: "Volume",
  },
  {
    title: "Pause listening history",
    keywords: "history privacy private stop recording",
    tab: "playback",
    sectionId: "sec-history-effects",
    sectionLabel: "History & Effects",
  },
  {
    title: "Disable level meter in Effects window",
    keywords: "effects meter cpu performance dsp",
    tab: "playback",
    sectionId: "sec-history-effects",
    sectionLabel: "History & Effects",
  },
  {
    title: "Lyrics provider preset",
    keywords: "wide balanced quality custom switch lyrics promote",
    tab: "lyrics",
    sectionId: "sec-lyrics-presets",
    sectionLabel: "Presets & Selection",
  },
  {
    title: "Lyrics providers",
    keywords: "unison betterlyrics lyricsplus petitlyrics delay kugou lrclib native",
    tab: "lyrics",
    sectionId: "sec-lyrics-providers",
    sectionLabel: "Providers",
  },
  {
    title: "Save fetched lyrics & folder",
    keywords: "lrc beside folder cache clear",
    tab: "lyrics",
    sectionId: "sec-lyrics-storage",
    sectionLabel: "Storage",
  },
  {
    title: "Romanization, karaoke & translation",
    keywords: "romaji jp spacing word sweep karaoke quality performance translate language",
    tab: "lyrics",
    sectionId: "sec-lyrics-display",
    sectionLabel: "Display & Translation",
  },
  {
    title: "Discord Rich Presence",
    keywords: "discord rpc status activity preview",
    tab: "integrations",
    sectionId: "sec-discord",
    sectionLabel: "Discord",
  },
  {
    title: "Connected Libraries",
    keywords: "youtube music ytm guest sign in sign out account",
    tab: "integrations",
    sectionId: "sec-connected-libraries",
    sectionLabel: "Connected Libraries",
  },
  {
    title: "Track cache limit",
    keywords: "cache size mb gb unlimited clear automatic",
    tab: "stream",
    sectionId: "sec-cache",
    sectionLabel: "Cache",
  },
  {
    title: "Download progress unit",
    keywords: "kb mb gb spinner",
    tab: "stream",
    sectionId: "sec-cache",
    sectionLabel: "Cache",
  },
  {
    title: "Search YouTube Music anonymously",
    keywords: "anonymous search privacy ytm",
    tab: "stream",
    sectionId: "sec-ytm-stream",
    sectionLabel: "YouTube Music",
  },
  {
    title: "Share plays with YouTube Music",
    keywords: "watch history report plays ytm",
    tab: "stream",
    sectionId: "sec-ytm-stream",
    sectionLabel: "YouTube Music",
  },
  {
    title: "Search MV for a YouTube Music track",
    keywords: "music video mv search experimental",
    tab: "experimental",
    sectionId: "sec-experimental",
    sectionLabel: "Experimental",
  },
  {
    title: "Immersive theater MV & backdrop",
    keywords: "theater mv blur style glass resolution frame rate fps gpu",
    tab: "experimental",
    sectionId: "sec-experimental",
    sectionLabel: "Experimental",
  },
  {
    title: "Version & Nightly updates",
    keywords: "version build commit check update download restart startup",
    tab: "about",
    sectionId: "sec-about",
    sectionLabel: "MoLow",
  },
];

export function searchSettings(query: string): SettingsSearchEntry[] {
  const q = query.trim().toLowerCase();
  if (q === "") {
    return [];
  }
  const terms = q.split(/\s+/).filter(Boolean);
  return SETTINGS_SEARCH_INDEX.filter((entry) => {
    const haystack = `${entry.title} ${entry.sectionLabel} ${TAB_LABELS[entry.tab]} ${entry.keywords}`.toLowerCase();
    return terms.every((term) => haystack.includes(term));
  });
}
