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

export const SETTINGS_NAV_ITEMS: SettingsNavItem[] = [
  { id: "general", label: "General" },
  { id: "appearance", label: "Appearance" },
  { id: "playback", label: "Playback" },
  { id: "lyrics", label: "Lyrics" },
  { id: "integrations", label: "Integrations" },
  { id: "stream", label: "Stream & Cache" },
  { id: "experimental", label: "Experimental" },
  { id: "about", label: "About" },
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
  targetId?: string;
}

export const SETTINGS_SEARCH_INDEX: SettingsSearchEntry[] = [
  {
    title: "When closing window",
    keywords: "tray minimize exit close quit app",
    tab: "general",
    sectionId: "sec-window",
    sectionLabel: "Window",
    targetId: "set-close-action",
  },
  {
    title: "When choosing a track from YouTube Music",
    keywords: "ytm click track action queue next play immediately clear",
    tab: "general",
    sectionId: "sec-ytm-behavior",
    sectionLabel: "YouTube Music",
    targetId: "set-ytm-click",
  },
  {
    title: "Enable log file",
    keywords: "logs diagnostics debug disk",
    tab: "general",
    sectionId: "sec-logging",
    sectionLabel: "Logging",
    targetId: "set-log-file-enabled",
  },
  {
    title: "Log level",
    keywords: "info debug verbose logging",
    tab: "general",
    sectionId: "sec-logging",
    sectionLabel: "Logging",
    targetId: "set-log-level",
  },
  {
    title: "Log file location",
    keywords: "folder path browse logs",
    tab: "general",
    sectionId: "sec-logging",
    sectionLabel: "Logging",
    targetId: "set-log-location",
  },
  {
    title: "Clear log file",
    keywords: "delete empty reset logs",
    tab: "general",
    sectionId: "sec-logging",
    sectionLabel: "Logging",
    targetId: "set-log-clear",
  },
  {
    title: "Fullscreen player background",
    keywords: "album player gradient image blurred backdrop shader",
    tab: "appearance",
    sectionId: "sec-fullscreen",
    sectionLabel: "Fullscreen player",
    targetId: "set-bg-generator",
  },
  {
    title: "Use shader",
    keywords: "album player warp animated cover webgl",
    tab: "appearance",
    sectionId: "sec-fullscreen",
    sectionLabel: "Fullscreen player",
    targetId: "set-bg-shader",
  },
  {
    title: "Album player visualizer",
    keywords: "spectrum bars full minimal off delay dynamic scale fft",
    tab: "appearance",
    sectionId: "sec-visualizer",
    sectionLabel: "Visualizer",
    targetId: "set-visualizer-style",
  },
  {
    title: "Visualizer delay",
    keywords: "sync timing lag offset ms",
    tab: "appearance",
    sectionId: "sec-visualizer",
    sectionLabel: "Visualizer",
    targetId: "set-visualizer-delay",
  },
  {
    title: "Play/Pause control style",
    keywords: "dock transport button default simple",
    tab: "appearance",
    sectionId: "sec-dock",
    sectionLabel: "Dock & Controls",
    targetId: "set-play-pause-style",
  },
  {
    title: "Dock style",
    keywords: "large slim compact bar bottom",
    tab: "appearance",
    sectionId: "sec-dock",
    sectionLabel: "Dock & Controls",
    targetId: "set-dock-style",
  },
  {
    title: "Dock's progressbar animation",
    keywords: "seek bar smooth step gpu",
    tab: "appearance",
    sectionId: "sec-dock",
    sectionLabel: "Dock & Controls",
    targetId: "set-dock-progress",
  },
  {
    title: "Fullscreen player layout & video",
    keywords: "no lyrics center tools hover video quality queue bars accuracy",
    tab: "appearance",
    sectionId: "sec-fullscreen",
    sectionLabel: "Fullscreen player",
    targetId: "set-no-lyrics",
  },
  {
    title: "Show audio format and quality",
    keywords: "codec bitrate sample rate khz kbps opus flac mp3 aac wav format pill fullscreen",
    tab: "appearance",
    sectionId: "sec-fullscreen",
    sectionLabel: "Fullscreen player",
    targetId: "set-audio-quality-pill",
  },
  {
    title: "Now Playing Overlay",
    keywords: "overlay corner popup opacity monitor ctrl+alt+o",
    tab: "appearance",
    sectionId: "sec-overlay",
    sectionLabel: "Overlay",
    targetId: "set-overlay-enabled",
  },
  {
    title: "Transition & Crossfade",
    keywords: "gapless crossfade blend duration seconds same album",
    tab: "playback",
    sectionId: "sec-crossfade",
    sectionLabel: "Transition",
    targetId: "set-crossfade",
  },
  {
    title: "Volume step & acceleration",
    keywords: "volume wheel step ramp acceleration ms",
    tab: "playback",
    sectionId: "sec-volume",
    sectionLabel: "Volume",
    targetId: "set-volume-step",
  },
  {
    title: "Pause listening history",
    keywords: "history privacy private stop recording",
    tab: "playback",
    sectionId: "sec-history-effects",
    sectionLabel: "History & Effects",
    targetId: "set-pause-history",
  },
  {
    title: "Disable level meter in Effects window",
    keywords: "effects meter cpu performance dsp",
    tab: "playback",
    sectionId: "sec-history-effects",
    sectionLabel: "History & Effects",
    targetId: "set-disable-meter",
  },
  {
    title: "Lyrics provider preset",
    keywords: "wide balanced quality custom switch lyrics promote",
    tab: "lyrics",
    sectionId: "sec-lyrics-providers",
    sectionLabel: "Providers",
    targetId: "set-lyrics-preset",
  },
  {
    title: "Lyrics providers",
    keywords: "unison betterlyrics lyricsplus petitlyrics kugou lrclib native order reorder",
    tab: "lyrics",
    sectionId: "sec-lyrics-providers",
    sectionLabel: "Providers",
  },
  {
    title: "Lyric timing",
    keywords: "delay offset sync timing ms late early",
    tab: "lyrics",
    sectionId: "sec-lyrics-providers",
    sectionLabel: "Providers",
    targetId: "set-lyric-delay",
  },
  {
    title: "Save fetched lyrics & folder",
    keywords: "lrc beside folder cache clear",
    tab: "lyrics",
    sectionId: "sec-lyrics-storage",
    sectionLabel: "Storage",
    targetId: "set-save-lyrics",
  },
  {
    title: "Romanization & translation",
    keywords: "romaji jp spacing word sweep translate language",
    tab: "lyrics",
    sectionId: "sec-lyrics-display",
    sectionLabel: "Display & Translation",
    targetId: "set-auto-romaji",
  },
  {
    title: "Discord Rich Presence",
    keywords: "discord rpc status activity preview",
    tab: "integrations",
    sectionId: "sec-discord",
    sectionLabel: "Discord",
    targetId: "set-discord",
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
    targetId: "set-cache-limit",
  },
  {
    title: "Download progress unit",
    keywords: "kb mb gb spinner",
    tab: "stream",
    sectionId: "sec-cache",
    sectionLabel: "Cache",
    targetId: "set-download-unit",
  },
  {
    title: "Search YouTube Music anonymously",
    keywords: "anonymous search privacy ytm",
    tab: "stream",
    sectionId: "sec-ytm-stream",
    sectionLabel: "YouTube Music",
    targetId: "set-ytm-anon",
  },
  {
    title: "Share plays with YouTube Music",
    keywords: "watch history report plays ytm",
    tab: "stream",
    sectionId: "sec-ytm-stream",
    sectionLabel: "YouTube Music",
    targetId: "set-ytm-share",
  },
  {
    title: "Search MV for a YouTube Music track",
    keywords: "music video mv search experimental",
    tab: "experimental",
    sectionId: "sec-experimental",
    sectionLabel: "Experimental",
    targetId: "set-ytm-mv",
  },
  {
    title: "Immersive theater MV & backdrop",
    keywords: "theater mv blur style glass resolution frame rate fps gpu",
    tab: "experimental",
    sectionId: "sec-experimental",
    sectionLabel: "Experimental",
    targetId: "set-immersive-mv",
  },
  {
    title: "Version & Nightly updates",
    keywords: "version build commit check update download restart startup",
    tab: "about",
    sectionId: "sec-about",
    sectionLabel: "MoLow",
    targetId: "set-version",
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
