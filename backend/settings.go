// Persisted application settings for the desktop app. The store is a plain JSON
// file under the platform config directory, written atomically and forgiving on
// read: a missing or corrupt file falls back to defaults.

package backend

import (
	"encoding/json"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dlcuy22/molo"
	"github.com/dlcuy22/molow/internal/lyrics"
)

// settingsVersion is the schema version of the persisted file.
const settingsVersion = 1

// AppSettings is the persisted settings document.
type AppSettings struct {
	Version  int              `json:"version"`
	Playback PlaybackSettings `json:"playback"`
	Stream   StreamSettings   `json:"stream"`
	General  GeneralSettings  `json:"general"`
	Discord  DiscordSettings  `json:"discord"`
}

// PlaybackSettings covers playback and lyric UI knobs.
type PlaybackSettings struct {
	Crossfade                CrossfadeSettings `json:"crossfade"`
	Repeat                   string            `json:"repeat"`
	PlayPauseStyle           string            `json:"playPauseStyle"`
	DockStyle                string            `json:"dockStyle"`
	DockProgressAnimation    string            `json:"dockProgressAnimation"`
	NoLyricsBehaviour        string            `json:"noLyricsBehaviour"`
	PlayerToolsVisibility    string            `json:"playerToolsVisibility"`
	ShowAudioQualityPill     bool              `json:"showAudioQualityPill"`
	QueueCoverBars           bool              `json:"queueCoverBars"`
	QueueCoverBarsAccuracy   string            `json:"queueCoverBarsAccuracy"`
	DisableEffectsLevelMeter bool              `json:"disableEffectsLevelMeter"`
	VideoQuality             string            `json:"videoQuality"`
	// ImmersiveTheaterMv enables the experimental full-column MV layout and
	// live backdrop in the player. Off by default.
	ImmersiveTheaterMv bool `json:"immersiveTheaterMv"`
	// ImmersiveBackdropBlurStyle is "normal" or "glass" for the immersive
	// theater MV backdrop. Glass layers a backdrop blur over the copy.
	ImmersiveBackdropBlurStyle string `json:"immersiveBackdropBlurStyle"`
	// ImmersiveBackdropResolution is the square sample edge in pixels, or
	// "source" to keep the smaller side of the video frame.
	ImmersiveBackdropResolution string `json:"immersiveBackdropResolution"`
	// ImmersiveBackdropFrameRate is how often the immersive theater MV
	// backdrop samples a frame, in frames per second, or "source".
	ImmersiveBackdropFrameRate string `json:"immersiveBackdropFrameRate"`
	// SearchMusicVideo lets the player look up a music video for a YouTube
	// Music song track and play it in place of the cover.
	SearchMusicVideo       bool           `json:"searchMusicVideo"`
	VolumeStepAcceleration bool           `json:"volumeStepAcceleration"`
	VolumeStep             int            `json:"volumeStep"`
	VolumeAccelRampMs      int            `json:"volumeAccelRampMs"`
	Lyrics                 LyricsSettings `json:"lyrics"`
	// PauseListenHistory stops local play recording, upstream history
	// import, and playback sharing to YouTube Music.
	PauseListenHistory bool `json:"pauseListenHistory"`
	// ShareHistoryToYTM reports plays to the signed-in YouTube Music
	// account so they appear in its history. Off keeps playback anonymous.
	ShareHistoryToYTM bool `json:"shareHistoryToYTM"`
}

// LyricsSettings carries the lyric-provider configuration.
// LyricDelayMs is the global lyric timing offset in milliseconds.
type LyricsSettings struct {
	ProviderPreset       string          `json:"providerPreset"`
	ProviderOrder        []string        `json:"providerOrder,omitempty"`
	SwitchSelectAction   string          `json:"switchSelectAction"`
	Providers            map[string]bool `json:"providers"`
	LyricDelayMs         int             `json:"lyricDelayMs"`
	PetitLyricsDelayMs   int             `json:"petitLyricsDelayMs,omitempty"`
	SaveLocation         string          `json:"saveLocation"`
	Folder               string          `json:"folder"`
	AutoRomanization     bool            `json:"autoRomanization"`
	RomanizationLanguage string          `json:"romanizationLanguage"`
	AutoSpacing          bool            `json:"autoSpacing"`
	WordSweep            string          `json:"wordSweep"`
	TranslationLanguage  string          `json:"translationLanguage"`
	TranslationProvider  string          `json:"translationProvider"`
}

// StreamSettings is the Stream tab.
type StreamSettings struct {
	TrackCacheMaxMB  int    `json:"trackCacheMaxMb"`
	DownloadSizeUnit string `json:"downloadSizeUnit"`
	// SearchYTMAnonymously keeps Ctrl+F YouTube Music searches off the
	// signed-in account. Off searches with the active YTM session instead.
	SearchYTMAnonymously bool `json:"searchYTMAnonymously"`
}

// GeneralSettings is the General tab.
type GeneralSettings struct {
	BgGenerator       string `json:"bgGenerator"`
	BgShader          bool   `json:"bgShader"`
	VisualizerEnabled bool   `json:"visualizerEnabled"`
	VisualizerStyle   string `json:"visualizerStyle"`
	VisualizerDelayMs int    `json:"visualizerDelayMs"`
	LogLevel          string `json:"logLevel"`
	LogFileEnabled    bool   `json:"logFileEnabled"`
	LogFile           string `json:"logFile"`
	YTMTrackAction    string `json:"ytmTrackAction"`
	// CloseAction is what closing the main window does: "tray" keeps the app
	// running in the system tray, "exit" quits it.
	CloseAction string `json:"closeAction"`
	// CheckForUpdates gates the startup check against the nightly channel.
	CheckForUpdates bool `json:"checkForUpdates"`
	// OverlayEnabled shows the now-playing HUD in the top-right corner of the
	// active monitor. Windows only; ignored on other platforms and server builds.
	OverlayEnabled bool `json:"overlayEnabled"`
	// OverlayOpacity is the overlay card background opacity percentage (0-100).
	OverlayOpacity int `json:"overlayOpacity"`
}

// DiscordSettings carries the Discord Rich Presence toggle.
type DiscordSettings struct {
	Enabled bool `json:"enabled"`
}

// CrossfadeSettings mirrors the engine's crossfade settings.
type CrossfadeSettings struct {
	Enabled       bool `json:"enabled"`
	DurationMs    int  `json:"durationMs"`
	SkipSameAlbum bool `json:"skipSameAlbum"`
}

// defaultAppSettings is the state a fresh install starts from.
func defaultAppSettings() AppSettings {
	return AppSettings{
		Version: settingsVersion,
		Playback: PlaybackSettings{
			Crossfade: CrossfadeSettings{
				Enabled:       false,
				DurationMs:    molo.DefaultCrossfadeMs,
				SkipSameAlbum: true,
			},
			Repeat:                      "off",
			PlayPauseStyle:              "simple",
			DockStyle:                   "large",
			DockProgressAnimation:       "step",
			NoLyricsBehaviour:           "center",
			PlayerToolsVisibility:       "stay",
			ShowAudioQualityPill:        false,
			QueueCoverBars:              true,
			QueueCoverBarsAccuracy:      "partial",
			DisableEffectsLevelMeter:    true,
			VideoQuality:                "480p",
			ImmersiveBackdropBlurStyle:  "normal",
			ImmersiveBackdropResolution: "256",
			ImmersiveBackdropFrameRate:  "30",
			VolumeStepAcceleration:      true,
			VolumeStep:                  defaultVolumeStep,
			VolumeAccelRampMs:           defaultVolumeAccelRampMs,
			Lyrics:                      defaultLyricsSettings(),
		},
		Stream: StreamSettings{
			TrackCacheMaxMB:      defaultTrackCacheMaxMB,
			DownloadSizeUnit:     defaultDownloadSizeUnit,
			SearchYTMAnonymously: true,
		},
		General: GeneralSettings{
			BgGenerator:       "image",
			BgShader:          false,
			VisualizerEnabled: true,
			VisualizerStyle:   "minimal",
			LogLevel:          "info",
			YTMTrackAction:    "play",
			CloseAction:       closeActionTray,
			CheckForUpdates:   true,
			OverlayOpacity:    defaultOverlayOpacity,
			// A small compensation by default: even a plain wired setup plays
			// a few tens of milliseconds after the tap, so 25 ms lands the bars
			// with the sound out of the box and the user only raises it for a
			// wireless device.
			VisualizerDelayMs: defaultVisualizerDelayMs,
		},
	}
}

// defaultLyricsSettings is the lyric-provider starting state.
func defaultLyricsSettings() LyricsSettings {
	providers := make(map[string]bool, len(lyrics.ChainProviders))
	for _, name := range lyrics.ChainProviders {
		providers[name] = true
	}

	return LyricsSettings{
		ProviderPreset:       lyrics.PresetBalanced,
		SwitchSelectAction:   lyricSwitchSelectOnly,
		Providers:            providers,
		LyricDelayMs:         0,
		SaveLocation:         "lyrics",
		Folder:               "",
		AutoRomanization:     false,
		RomanizationLanguage: lyricRomanizationJP,
		AutoSpacing:          false,
		WordSweep:            lyricWordSweepBoth,
		TranslationLanguage:  "en",
		TranslationProvider:  "auto",
	}
}

// settingsPath is where the settings document lives. It follows the platform
// config convention, landing beside the effects folder.
func settingsPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(base, "molow", "settings.json"), nil
}

// loadAppSettings reads the persisted settings, falling back to defaults for a
// missing or malformed file. It never errors.
func loadAppSettings(log *slog.Logger, verb string) AppSettings {
	def := defaultAppSettings()

	p, err := settingsPath()
	if err != nil {
		return def
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		log.Info("config: no settings file, using defaults", "path", p)

		return def
	}

	var s AppSettings
	if err := json.Unmarshal(raw, &s); err != nil {
		log.Warn("config: unreadable, using defaults", "path", p, "error", err)

		return def
	}
	log.Info("config: "+verb, "path", p)

	return normalizeAppSettings(s, rawFieldPresence(raw))
}

type settingsFieldPresence struct {
	playback map[string]bool
	general  map[string]bool
	stream   map[string]bool
}

// rawFieldPresence reports which Playback/General/Stream fields the raw doc carried.
func rawFieldPresence(raw []byte) *settingsFieldPresence {
	var probe struct {
		Playback map[string]json.RawMessage `json:"playback"`
		General  map[string]json.RawMessage `json:"general"`
		Stream   map[string]json.RawMessage `json:"stream"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil
	}
	playback := make(map[string]bool, len(probe.Playback))
	for k := range probe.Playback {
		playback[k] = true
	}
	general := make(map[string]bool, len(probe.General))
	for k := range probe.General {
		general[k] = true
	}
	stream := make(map[string]bool, len(probe.Stream))
	for k := range probe.Stream {
		stream[k] = true
	}

	return &settingsFieldPresence{playback: playback, general: general, stream: stream}
}

// normalizeAppSettings fills missing fields, clamps ranges, and migrates old values.
func normalizeAppSettings(s AppSettings, present *settingsFieldPresence) AppSettings {
	def := defaultAppSettings()

	s.Version = settingsVersion

	if s.Playback.Crossfade.DurationMs == 0 {
		s.Playback.Crossfade.DurationMs = def.Playback.Crossfade.DurationMs
	}
	s.Playback.Crossfade.DurationMs = clampCrossfadeMs(s.Playback.Crossfade.DurationMs)

	if s.Playback.Repeat == "" {
		s.Playback.Repeat = def.Playback.Repeat
	} else if _, err := repeatFromName(s.Playback.Repeat); err != nil {
		s.Playback.Repeat = def.Playback.Repeat
	}

	s.Playback.PlayPauseStyle = oneOf(s.Playback.PlayPauseStyle, def.Playback.PlayPauseStyle, "default", "simple")
	s.Playback.DockStyle = oneOf(s.Playback.DockStyle, def.Playback.DockStyle, "large", "slim")
	s.Playback.DockProgressAnimation = oneOf(s.Playback.DockProgressAnimation, def.Playback.DockProgressAnimation, "step", "smooth")

	s.Playback.NoLyricsBehaviour = oneOf(s.Playback.NoLyricsBehaviour, def.Playback.NoLyricsBehaviour, "stay", "center")

	s.Playback.PlayerToolsVisibility = oneOf(s.Playback.PlayerToolsVisibility, def.Playback.PlayerToolsVisibility, "stay", "hover")

	if present != nil && !present.playback["showAudioQualityPill"] {
		s.Playback.ShowAudioQualityPill = def.Playback.ShowAudioQualityPill
	}

	if present != nil && !present.playback["queueCoverBars"] {
		s.Playback.QueueCoverBars = def.Playback.QueueCoverBars
	}
	s.Playback.QueueCoverBarsAccuracy = oneOf(s.Playback.QueueCoverBarsAccuracy, def.Playback.QueueCoverBarsAccuracy, "partial", "accurate")

	s.Playback.VideoQuality = oneOf(s.Playback.VideoQuality, def.Playback.VideoQuality, "off", "360p", "480p", "720p", "1080p")
	s.Playback.ImmersiveBackdropBlurStyle = oneOf(s.Playback.ImmersiveBackdropBlurStyle, def.Playback.ImmersiveBackdropBlurStyle, "normal", "glass")
	s.Playback.ImmersiveBackdropResolution = oneOf(s.Playback.ImmersiveBackdropResolution, def.Playback.ImmersiveBackdropResolution, "16", "32", "64", "128", "256", "source")
	s.Playback.ImmersiveBackdropFrameRate = oneOf(s.Playback.ImmersiveBackdropFrameRate, def.Playback.ImmersiveBackdropFrameRate, "4", "8", "16", "30", "source")

	if present != nil && !present.playback["volumeStepAcceleration"] {
		s.Playback.VolumeStepAcceleration = def.Playback.VolumeStepAcceleration
	}
	if present != nil && !present.playback["volumeStep"] {
		s.Playback.VolumeStep = def.Playback.VolumeStep
	}
	s.Playback.VolumeStep = clampVolumeStep(s.Playback.VolumeStep)
	if present != nil && !present.playback["volumeAccelRampMs"] {
		s.Playback.VolumeAccelRampMs = def.Playback.VolumeAccelRampMs
	}
	s.Playback.VolumeAccelRampMs = clampVolumeAccelRampMs(s.Playback.VolumeAccelRampMs)

	s.Playback.Lyrics = normalizeLyricsSettings(s.Playback.Lyrics, def.Playback.Lyrics)

	if present != nil && !present.stream["trackCacheMaxMb"] {
		s.Stream.TrackCacheMaxMB = def.Stream.TrackCacheMaxMB
	}
	s.Stream.TrackCacheMaxMB = clampTrackCacheMaxMB(s.Stream.TrackCacheMaxMB)
	s.Stream.DownloadSizeUnit = oneOf(strings.ToLower(strings.TrimSpace(s.Stream.DownloadSizeUnit)), def.Stream.DownloadSizeUnit, "kb", "mb", "gb")
	if present != nil && !present.stream["searchYTMAnonymously"] {
		s.Stream.SearchYTMAnonymously = def.Stream.SearchYTMAnonymously
	}

	s.General.BgGenerator = oneOf(s.General.BgGenerator, def.General.BgGenerator, "gradient", "image")
	if present != nil && !present.general["bgShader"] {
		s.General.BgShader = def.General.BgShader
	}

	if present != nil && !present.general["visualizerEnabled"] {
		s.General.VisualizerEnabled = def.General.VisualizerEnabled
	}
	s.General.VisualizerStyle = oneOf(s.General.VisualizerStyle, def.General.VisualizerStyle, "full", "minimal")
	if present != nil && !present.general["visualizerDelayMs"] {
		s.General.VisualizerDelayMs = def.General.VisualizerDelayMs
	}
	if present != nil && !present.general["checkForUpdates"] {
		s.General.CheckForUpdates = def.General.CheckForUpdates
	}
	s.General.VisualizerDelayMs = clampVisualizerDelayMs(s.General.VisualizerDelayMs)
	s.General.LogLevel = oneOf(s.General.LogLevel, "info", "info", "debug")
	s.General.LogFile = strings.TrimSpace(s.General.LogFile)
	s.General.YTMTrackAction = oneOf(s.General.YTMTrackAction, def.General.YTMTrackAction, "next", "play", "clear")
	s.General.CloseAction = oneOf(s.General.CloseAction, def.General.CloseAction, closeActionTray, closeActionExit)
	if present != nil && !present.general["overlayEnabled"] {
		s.General.OverlayEnabled = def.General.OverlayEnabled
	}
	if present != nil && !present.general["overlayOpacity"] {
		s.General.OverlayOpacity = def.General.OverlayOpacity
	}
	s.General.OverlayOpacity = clamp(s.General.OverlayOpacity, 0, 100)

	return s
}

const (
	closeActionTray = "tray"
	closeActionExit = "exit"
)

// defaultOverlayOpacity is the overlay card background opacity percentage.
const defaultOverlayOpacity = 20

const (
	defaultTrackCacheMaxMB  = 1024
	maxTrackCacheMaxMB      = 4096
	defaultDownloadSizeUnit = "mb"
)

func clamp[T ~int | ~float64](v, lo, hi T) T {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func oneOf(val, def string, allowed ...string) string {
	for _, a := range allowed {
		if val == a {
			return val
		}
	}
	return def
}

func clampTrackCacheMaxMB(mb int) int {
	return clamp(mb, -1, maxTrackCacheMaxMB)
}

// maxVisualizerDelayMs bounds the compensation. It sits well under the tap
// ring's ~680 ms, so the history a large setting asks the display to hold is
// always there, and it covers the slowest consumer codecs (Bluetooth sits
// around 200-300 ms) plus the desktop's own output latency with room to spare.
const maxVisualizerDelayMs = 500

// defaultVisualizerDelayMs is the shipped compensation. It is not zero: the
// desktop's own output chain (server quantum, driver, hardware) sits a few tens
// of milliseconds below the tap, so 25 ms already lands the bars with the sound
// on a wired setup; a wireless device raises it from there.
const defaultVisualizerDelayMs = 25

// defaultVolumeStep is the shipped volume key step, in percent.
const defaultVolumeStep = 5

const (
	minVolumeStep = 1
	maxVolumeStep = 100
)

// clampVolumeStep bounds the volume key step to the panel slider's range.
func clampVolumeStep(pct int) int {
	return clamp(pct, minVolumeStep, maxVolumeStep)
}

// defaultVolumeAccelRampMs is the shipped acceleration ramp, in milliseconds.
const defaultVolumeAccelRampMs = 1500

const (
	minVolumeAccelRampMs = 500
	maxVolumeAccelRampMs = 5000
)

// clampVolumeAccelRampMs bounds the acceleration ramp to the panel slider's range.
func clampVolumeAccelRampMs(ms int) int {
	return clamp(ms, minVolumeAccelRampMs, maxVolumeAccelRampMs)
}

// clampVisualizerDelayMs bounds the visualizer's compensating delay to the
// slider's range.
func clampVisualizerDelayMs(ms int) int {
	return clamp(ms, 0, maxVisualizerDelayMs)
}

const (
	minLyricDelayMs = -10000
	maxLyricDelayMs = 10000
)

func clampLyricDelayMs(ms int) int {
	return clamp(ms, minLyricDelayMs, maxLyricDelayMs)
}

// normalizeLyricsSettings drops unknown providers, defaults omitted ones to on,
// and falls back invalid save, language, or sweep values to def.
func normalizeLyricsSettings(s LyricsSettings, def LyricsSettings) LyricsSettings {
	delayMs := s.LyricDelayMs
	if delayMs == 0 && s.PetitLyricsDelayMs != 0 {
		delayMs = s.PetitLyricsDelayMs
	}
	out := LyricsSettings{
		Providers:        make(map[string]bool, len(lyrics.ChainProviders)),
		LyricDelayMs:     clampLyricDelayMs(delayMs),
		AutoRomanization: s.AutoRomanization,
		AutoSpacing:      s.AutoSpacing,
	}
	for _, name := range lyrics.ChainProviders {
		on, present := s.Providers[name]
		if !present {
			on = def.Providers[name]
		}
		out.Providers[name] = on
	}
	out.ProviderPreset = oneOf(s.ProviderPreset, def.ProviderPreset, lyrics.PresetWide, lyrics.PresetBalanced, lyrics.PresetQuality, lyrics.PresetCustom)
	out.SwitchSelectAction = oneOf(s.SwitchSelectAction, def.SwitchSelectAction, lyricSwitchSelectOnly, lyricSwitchPromoteTop)
	if len(s.ProviderOrder) > 0 {
		order := lyrics.NormalizeOrder(s.ProviderOrder, lyrics.ChainOrderForPreset(out.ProviderPreset))
		matched := lyrics.PresetForOrder(order, out.Providers["petitlyrics"])
		out.ProviderPreset = matched
		if matched == lyrics.PresetCustom {
			out.ProviderOrder = order
		}
	} else {
		if out.ProviderPreset == lyrics.PresetCustom {
			out.ProviderPreset = def.ProviderPreset
		}
		if !out.Providers["petitlyrics"] {
			out.ProviderPreset = lyrics.PresetQuality
		} else if out.ProviderPreset == lyrics.PresetQuality {
			out.ProviderPreset = lyrics.PresetBalanced
		}
	}
	out.SaveLocation = oneOf(s.SaveLocation, def.SaveLocation, "lyrics", "beside")
	out.RomanizationLanguage = oneOf(s.RomanizationLanguage, def.RomanizationLanguage, "jp")
	out.WordSweep = oneOf(s.WordSweep, def.WordSweep, lyricWordSweepBoth, lyricWordSweepOriginal)
	if lang := strings.TrimSpace(s.TranslationLanguage); lang != "" {
		out.TranslationLanguage = lang
	} else {
		out.TranslationLanguage = def.TranslationLanguage
	}
	switch s.TranslationProvider {
	case "auto", "unison", "google":
		out.TranslationProvider = s.TranslationProvider
	default:
		out.TranslationProvider = def.TranslationProvider
	}
	out.Folder = s.Folder

	return out
}

// clampCrossfadeMs bounds a duration to the engine's range.
func clampCrossfadeMs(ms int) int {
	return clamp(ms, molo.MinCrossfadeMs, molo.MaxCrossfadeMs)
}

// saveAppSettings writes the settings document atomically via temp file + rename.
func saveAppSettings(log *slog.Logger, s AppSettings) error {
	s.Version = settingsVersion

	p, err := settingsPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".settings-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(name)

		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)

		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)

		return err
	}
	if err := os.Chmod(name, 0o644); err != nil {
		os.Remove(name)

		return err
	}
	if err := os.Rename(name, p); err != nil {
		os.Remove(name)

		return err
	}
	log.Info("config: wrote", "path", p)

	return nil
}

// crossfadeFromSettings maps the persisted crossfade to the engine's type.
func crossfadeFromSettings(c CrossfadeSettings) molo.CrossfadeSettings {
	return molo.CrossfadeSettings{Enabled: c.Enabled, DurationMs: c.DurationMs, SkipSameAlbum: c.SkipSameAlbum}
}

// crossfadeToSettings maps the engine's crossfade back to the persisted shape.
func crossfadeToSettings(c molo.CrossfadeSettings) CrossfadeSettings {
	return CrossfadeSettings{Enabled: c.Enabled, DurationMs: c.DurationMs, SkipSameAlbum: c.SkipSameAlbum}
}

// AppSettings returns the persisted settings the panel renders.
func (s *PlayerService) AppSettings() AppSettings {
	s.appSettingsMu.Lock()
	defer s.appSettingsMu.Unlock()

	out := s.appSettings
	out.Playback.Lyrics.ProviderOrder = slices.Clone(s.appSettings.Playback.Lyrics.ProviderOrder)
	out.Playback.Lyrics.Providers = maps.Clone(s.appSettings.Playback.Lyrics.Providers)

	return out
}

// SetAppSettings replaces the persisted settings and applies playback to the engine.
func (s *PlayerService) SetAppSettings(next AppSettings) (AppSettings, error) {
	next = normalizeAppSettings(next, nil)

	s.appSettingsMu.Lock()
	prevPreset := s.appSettings.Playback.Lyrics.ProviderPreset
	prevOrder := s.appSettings.Playback.Lyrics.ProviderOrder
	prevProviders := s.appSettings.Playback.Lyrics.Providers
	s.appSettings = next
	s.appSettingsMu.Unlock()

	s.applyAppSettingsLocked()
	s.applyOverlayEnabled(next.General.OverlayEnabled)
	s.applyOverlayOpacity(next.General.OverlayOpacity)
	s.syncRomanizer()
	s.applyLogSettings()
	s.applyTrackCacheSettings()
	if prevPreset != next.Playback.Lyrics.ProviderPreset || !slices.Equal(prevOrder, next.Playback.Lyrics.ProviderOrder) || !maps.Equal(prevProviders, next.Playback.Lyrics.Providers) {
		s.resetLyricsProviders()
	}
	s.emit(eventSettings, next)

	if err := saveAppSettings(s.log, next); err != nil {
		s.log.Warn("settings: could not persist", "error", err)

		return next, err
	}

	return next, nil
}

// persistRepeatMode updates the persisted repeat setting.
func (s *PlayerService) persistRepeatMode(mode string) {
	s.appSettingsMu.Lock()
	if s.appSettings.Playback.Repeat == mode {
		s.appSettingsMu.Unlock()

		return
	}
	s.appSettings.Playback.Repeat = mode
	next := s.appSettings
	s.appSettingsMu.Unlock()

	s.emit(eventSettings, next)
	log := s.logger()
	if err := saveAppSettings(log, next); err != nil {
		log.Warn("settings: could not persist repeat", "error", err)
	}
}

// applyAppSettingsLocked pushes the persisted playback settings onto the engine.
func (s *PlayerService) applyAppSettingsLocked() {
	if s.player == nil {
		s.syncQueueBarsTap()
		return
	}

	s.appSettingsMu.Lock()
	cfg := s.appSettings.Playback
	visualizer := s.appSettings.General.VisualizerEnabled
	s.appSettingsMu.Unlock()

	_ = s.player.SetCrossfade(crossfadeFromSettings(cfg.Crossfade))
	if mode, err := repeatFromName(cfg.Repeat); err == nil {
		_ = s.player.SetRepeat(mode)
	}
	s.spectrumMu.Lock()
	shape := s.spectrumCfg
	s.spectrumMu.Unlock()
	_ = s.ConfigureSpectrum(SpectrumConfig{
		Bars:    shape.Bars,
		MinHz:   int(shape.MinHz),
		MaxHz:   int(shape.MaxHz),
		FFT:     shape.FFT,
		Enabled: visualizer,
	})
}

func (s *PlayerService) applyTrackCacheSettings() {
	if s.tracks == nil {
		return
	}
	s.appSettingsMu.Lock()
	mb := s.appSettings.Stream.TrackCacheMaxMB
	s.appSettingsMu.Unlock()

	before := s.tracks.Stats()
	nextBytes := int64(mb) << 20
	_ = s.tracks.SetMaxBytes(nextBytes)
	if before.MaxBytes != nextBytes {
		after := s.tracks.Stats()
		s.logger().Info("trackcache: limit updated", "maxMb", mb, "files", after.Count, "bytes", after.TotalBytes)
	}
}

// TrackCacheClear reports what ClearTrackCache removed: the cached track count
// and the bytes freed.
type TrackCacheClear struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// TrackCacheUsage reports storage consumed by automatic playback cache and
// manual downloaded tracks.
func (s *PlayerService) TrackCacheUsage() map[string]int64 {
	var autoBytes, dlBytes int64
	if s.tracks != nil {
		autoBytes = s.tracks.Stats().TotalBytes
	}
	if s.downloads != nil {
		dlBytes = s.downloads.Stats().TotalBytes
	}
	return map[string]int64{"automatic": autoBytes, "downloaded": dlBytes}
}

// ClearTrackCache removes every automatic copy that is not currently
// open for playback.
func (s *PlayerService) ClearTrackCache() (TrackCacheClear, error) {
	if s.tracks == nil {
		return TrackCacheClear{}, nil
	}
	before := s.tracks.Stats()
	err := s.tracks.Clear()
	after := s.tracks.Stats()
	files := before.Count - after.Count
	if files < 0 {
		files = 0
	}
	freed := before.TotalBytes - after.TotalBytes
	if freed < 0 {
		freed = 0
	}
	s.logger().Info("trackcache: cleared", "files", files, "bytes", freed, "remaining", after.Count)

	return TrackCacheClear{Files: files, Bytes: freed}, err
}
