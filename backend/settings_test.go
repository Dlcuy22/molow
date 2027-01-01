package backend

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/dlcuy22/molo"
	"github.com/dlcuy22/molow/internal/lyrics"
	"github.com/dlcuy22/molow/internal/trackcache"
)

// quietLog keeps the config log lines out of the test output.
var quietLog = slog.New(slog.DiscardHandler)

// TestAppSettingsRoundTrips proves the panel's edits survive a restart, for
// every field including the repeat mode and the visualizer switch.
func TestAppSettingsRoundTrips(t *testing.T) {
	isolateConfig(t)

	// A fresh install reads the defaults with no file present.
	if got := loadAppSettings(quietLog, "loaded"); got.Playback.Crossfade != defaultAppSettings().Playback.Crossfade {
		t.Fatalf("fresh load = %+v, want the defaults", got.Playback.Crossfade)
	}

	want := AppSettings{
		Playback: PlaybackSettings{
			Crossfade:              CrossfadeSettings{Enabled: true, DurationMs: 8000, SkipSameAlbum: false},
			Repeat:                 "one",
			PlayPauseStyle:         "default",
			DockStyle:              "slim",
			DockProgressAnimation:  "smooth",
			NoLyricsBehaviour:      "stay",
			ShowAudioQualityPill:   true,
			QueueCoverBars:         false,
			QueueCoverBarsAccuracy: "accurate",
			VolumeStepAcceleration: false,
			VolumeStep:             20,
			VolumeAccelRampMs:      2500,
		},
		General: GeneralSettings{
			VisualizerEnabled: false,
			LogLevel:          "debug",
			LogFileEnabled:    true,
			LogFile:           filepath.Join("somewhere", "molow.log"),
		},
	}
	if err := saveAppSettings(quietLog, want); err != nil {
		t.Fatalf("save: %v", err)
	}

	got := loadAppSettings(quietLog, "loaded")
	if got.Playback.Crossfade != want.Playback.Crossfade {
		t.Fatalf("loaded = %+v, want %+v", got.Playback.Crossfade, want.Playback.Crossfade)
	}
	if got.Playback.Repeat != want.Playback.Repeat {
		t.Fatalf("loaded repeat = %q, want %q", got.Playback.Repeat, want.Playback.Repeat)
	}
	if got.Playback.PlayPauseStyle != want.Playback.PlayPauseStyle {
		t.Fatalf("loaded playPauseStyle = %q, want %q", got.Playback.PlayPauseStyle, want.Playback.PlayPauseStyle)
	}
	if got.Playback.DockStyle != want.Playback.DockStyle {
		t.Fatalf("loaded dockStyle = %q, want %q", got.Playback.DockStyle, want.Playback.DockStyle)
	}
	if got.Playback.DockProgressAnimation != want.Playback.DockProgressAnimation {
		t.Fatalf("loaded dockProgressAnimation = %q, want %q", got.Playback.DockProgressAnimation, want.Playback.DockProgressAnimation)
	}
	if got.Playback.NoLyricsBehaviour != want.Playback.NoLyricsBehaviour {
		t.Fatalf("loaded noLyricsBehaviour = %q, want %q", got.Playback.NoLyricsBehaviour, want.Playback.NoLyricsBehaviour)
	}
	if got.Playback.ShowAudioQualityPill != want.Playback.ShowAudioQualityPill {
		t.Fatalf("loaded showAudioQualityPill = %v, want %v", got.Playback.ShowAudioQualityPill, want.Playback.ShowAudioQualityPill)
	}
	if got.Playback.QueueCoverBars != want.Playback.QueueCoverBars {
		t.Fatalf("loaded queueCoverBars = %v, want %v", got.Playback.QueueCoverBars, want.Playback.QueueCoverBars)
	}
	if got.Playback.QueueCoverBarsAccuracy != want.Playback.QueueCoverBarsAccuracy {
		t.Fatalf("loaded queueCoverBarsAccuracy = %q, want %q", got.Playback.QueueCoverBarsAccuracy, want.Playback.QueueCoverBarsAccuracy)
	}
	if got.Playback.VolumeStepAcceleration != want.Playback.VolumeStepAcceleration {
		t.Fatalf("loaded volumeStepAcceleration = %v, want %v", got.Playback.VolumeStepAcceleration, want.Playback.VolumeStepAcceleration)
	}
	if got.Playback.VolumeStep != want.Playback.VolumeStep {
		t.Fatalf("loaded volumeStep = %d, want %d", got.Playback.VolumeStep, want.Playback.VolumeStep)
	}
	if got.Playback.VolumeAccelRampMs != want.Playback.VolumeAccelRampMs {
		t.Fatalf("loaded volumeAccelRampMs = %d, want %d", got.Playback.VolumeAccelRampMs, want.Playback.VolumeAccelRampMs)
	}
	if got.General.VisualizerEnabled != want.General.VisualizerEnabled {
		t.Fatalf("loaded visualizer = %v, want %v", got.General.VisualizerEnabled, want.General.VisualizerEnabled)
	}
	if got.General.LogFileEnabled != want.General.LogFileEnabled || got.General.LogFile != want.General.LogFile {
		t.Fatalf("loaded log file = %v %q, want %v %q",
			got.General.LogFileEnabled, got.General.LogFile,
			want.General.LogFileEnabled, want.General.LogFile)
	}
	if got.General.LogLevel != want.General.LogLevel {
		t.Fatalf("loaded log level = %q, want %q", got.General.LogLevel, want.General.LogLevel)
	}
}

// TestLoadAppSettingsNormalizesAnOldSchemaFile proves a file written before
// repeat and the visualizer existed comes back with repeat off and the
// visualizer on, which is the current behaviour rather than a wedged panel.
func TestLoadAppSettingsNormalizesAnOldSchemaFile(t *testing.T) {
	isolateConfig(t)

	p, err := settingsPath()
	if err != nil {
		t.Fatalf("settingsPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	// A file from the schema that predates both fields.
	body := `{"version":1,"playback":{"crossfade":{"enabled":true,"durationMs":6000}}}`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	got := loadAppSettings(quietLog, "loaded")
	if got.Playback.Repeat != "off" {
		t.Fatalf("repeat = %q, want off for an old-schema file", got.Playback.Repeat)
	}
	if got.Playback.PlayPauseStyle != "simple" {
		t.Fatalf("playPauseStyle = %q, want simple for an old-schema file", got.Playback.PlayPauseStyle)
	}
	if got.Playback.DockStyle != "large" {
		t.Fatalf("dockStyle = %q, want large for an old-schema file", got.Playback.DockStyle)
	}
	if got.Playback.DockProgressAnimation != "step" {
		t.Fatalf("dockProgressAnimation = %q, want step for an old-schema file", got.Playback.DockProgressAnimation)
	}
	if got.Playback.NoLyricsBehaviour != "center" {
		t.Fatalf("noLyricsBehaviour = %q, want center for an old-schema file", got.Playback.NoLyricsBehaviour)
	}
	if got.Playback.ShowAudioQualityPill {
		t.Fatal("showAudioQualityPill = true, want off for an old-schema file")
	}
	if !got.Playback.QueueCoverBars {
		t.Fatal("queueCoverBars = false, want on for an old-schema file")
	}
	if !got.Playback.VolumeStepAcceleration {
		t.Fatal("volumeStepAcceleration = false, want on for an old-schema file")
	}
	if got.Playback.VolumeStep != 5 {
		t.Fatalf("volumeStep = %d, want 5 for an old-schema file", got.Playback.VolumeStep)
	}
	if got.Playback.VolumeAccelRampMs != 1500 {
		t.Fatalf("volumeAccelRampMs = %d, want 1500 for an old-schema file", got.Playback.VolumeAccelRampMs)
	}
	if got.Playback.QueueCoverBarsAccuracy != "partial" {
		t.Fatalf("queueCoverBarsAccuracy = %q, want partial for an old-schema file", got.Playback.QueueCoverBarsAccuracy)
	}
	if !got.General.VisualizerEnabled {
		t.Fatal("visualizer = false, want on for a file that predates the field")
	}
}

// TestLoadAppSettingsNormalizesTheVisualizerStyle pins the style field: a
// known layout survives, while an unknown one or a missing one falls back to
// minimal. Off is not a style; it lives in the enabled flag.
func TestLoadAppSettingsNormalizesTheVisualizerStyle(t *testing.T) {
	isolateConfig(t)

	p, err := settingsPath()
	if err != nil {
		t.Fatalf("settingsPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		body string
		want string
	}{
		{"known", `{"version":1,"general":{"visualizerEnabled":true,"visualizerStyle":"full"}}`, "full"},
		{"unknown", `{"version":1,"general":{"visualizerEnabled":true,"visualizerStyle":"sideways"}}`, "minimal"},
		{"missing", `{"version":1,"general":{"visualizerEnabled":true}}`, "minimal"},
	}
	for _, c := range cases {
		if err := os.WriteFile(p, []byte(c.body), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := loadAppSettings(quietLog, "loaded").General.VisualizerStyle; got != c.want {
			t.Fatalf("%s: style = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestLoadAppSettingsNormalizesBgGeneratorAndShader(t *testing.T) {
	isolateConfig(t)

	p, err := settingsPath()
	if err != nil {
		t.Fatalf("settingsPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		body       string
		wantGen    string
		wantShader bool
	}{
		{"known image shader on", `{"version":1,"general":{"bgGenerator":"image","bgShader":true}}`, "image", true},
		{"known image shader omitted", `{"version":1,"general":{"bgGenerator":"image"}}`, "image", false},
		{"known gradient", `{"version":1,"general":{"bgGenerator":"gradient","bgShader":false}}`, "gradient", false},
		{"unknown generator", `{"version":1,"general":{"bgGenerator":"mesh","bgShader":true}}`, "image", true},
		{"missing fields", `{"version":1,"general":{}}`, "image", false},
	}
	for _, c := range cases {
		if err := os.WriteFile(p, []byte(c.body), 0o644); err != nil {
			t.Fatal(err)
		}
		got := loadAppSettings(quietLog, "loaded").General
		if got.BgGenerator != c.wantGen || got.BgShader != c.wantShader {
			t.Fatalf("%s: got (%q, %v), want (%q, %v)", c.name, got.BgGenerator, got.BgShader, c.wantGen, c.wantShader)
		}
	}

	// Save path preserves explicit gradient and shader-on values.
	svc := newPlayerService()
	s := svc.AppSettings()
	s.General.BgGenerator = "gradient"
	s.General.BgShader = true
	if _, err := svc.SetAppSettings(s); err != nil {
		t.Fatalf("SetAppSettings: %v", err)
	}
	reloaded := loadAppSettings(quietLog, "loaded").General
	if reloaded.BgGenerator != "gradient" || !reloaded.BgShader {
		t.Fatalf("reloaded = (%q, %v), want (\"gradient\", true)", reloaded.BgGenerator, reloaded.BgShader)
	}
}

// TestLoadAppSettingsNormalizesAnUnknownRepeat proves a hand-edited repeat
// string is corrected on read, so the panel and the engine never see a value
// the engine would reject.
func TestLoadAppSettingsNormalizesAnUnknownRepeat(t *testing.T) {
	isolateConfig(t)

	p, err := settingsPath()
	if err != nil {
		t.Fatalf("settingsPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"version":1,"playback":{"crossfade":{"durationMs":6000},"repeat":"bogus"}}`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := loadAppSettings(quietLog, "loaded").Playback.Repeat; got != "off" {
		t.Fatalf("repeat = %q, want off for an unknown value", got)
	}
}

func TestSetRepeatPersistsToSettings(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	if err := svc.SetRepeat("one"); err != nil {
		t.Fatalf("SetRepeat(one): %v", err)
	}
	if got := loadAppSettings(quietLog, "loaded").Playback.Repeat; got != "one" {
		t.Fatalf("persisted repeat after one = %q, want one", got)
	}

	if err := svc.SetRepeat("off"); err != nil {
		t.Fatalf("SetRepeat(off): %v", err)
	}
	if got := svc.AppSettings().Playback.Repeat; got != "off" {
		t.Fatalf("in-memory repeat after off = %q, want off", got)
	}
	if got := loadAppSettings(quietLog, "loaded").Playback.Repeat; got != "off" {
		t.Fatalf("persisted repeat after off = %q, want off", got)
	}

	if err := svc.SetRepeat("all"); err != nil {
		t.Fatalf("SetRepeat(all): %v", err)
	}
	if got := loadAppSettings(quietLog, "loaded").Playback.Repeat; got != "all" {
		t.Fatalf("persisted repeat after all = %q, want all", got)
	}
}

// TestLoadAppSettingsNormalizesAnUnknownPlayPauseStyle proves the style falls
// back to simple, so the panel always has a valid option selected.
func TestLoadAppSettingsNormalizesAnUnknownPlayPauseStyle(t *testing.T) {
	isolateConfig(t)

	p, err := settingsPath()
	if err != nil {
		t.Fatalf("settingsPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"version":1,"playback":{"crossfade":{"durationMs":6000},"playPauseStyle":"fancy"}}`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := loadAppSettings(quietLog, "loaded").Playback.PlayPauseStyle; got != "simple" {
		t.Fatalf("playPauseStyle = %q, want simple for an unknown value", got)
	}
}

// TestLoadAppSettingsNormalizesAnUnknownDockStyle proves an unknown dock style
// falls back to large, so the panel always has a valid option selected.
func TestLoadAppSettingsNormalizesAnUnknownDockStyle(t *testing.T) {
	isolateConfig(t)

	p, err := settingsPath()
	if err != nil {
		t.Fatalf("settingsPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"version":1,"playback":{"crossfade":{"durationMs":6000},"dockStyle":"compact"}}`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := loadAppSettings(quietLog, "loaded").Playback.DockStyle; got != "large" {
		t.Fatalf("dockStyle = %q, want large for an unknown value", got)
	}
}

// TestLoadAppSettingsNormalizesAnUnknownDockProgressAnimation proves an unknown
// progress animation mode falls back to step.
func TestLoadAppSettingsNormalizesAnUnknownDockProgressAnimation(t *testing.T) {
	isolateConfig(t)

	p, err := settingsPath()
	if err != nil {
		t.Fatalf("settingsPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"version":1,"playback":{"crossfade":{"durationMs":6000},"dockProgressAnimation":"elastic"}}`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := loadAppSettings(quietLog, "loaded").Playback.DockProgressAnimation; got != "step" {
		t.Fatalf("dockProgressAnimation = %q, want step for an unknown value", got)
	}
}

// TestLoadAppSettingsNormalizesAnUnknownNoLyricsBehaviour proves an unknown
// no-lyrics behaviour falls back to center, so the panel always has a valid option.
func TestLoadAppSettingsNormalizesAnUnknownNoLyricsBehaviour(t *testing.T) {
	isolateConfig(t)

	p, err := settingsPath()
	if err != nil {
		t.Fatalf("settingsPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"version":1,"playback":{"crossfade":{"durationMs":6000},"noLyricsBehaviour":"float"}}`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := loadAppSettings(quietLog, "loaded").Playback.NoLyricsBehaviour; got != "center" {
		t.Fatalf("noLyricsBehaviour = %q, want center for an unknown value", got)
	}
}

// TestLoadAppSettingsNormalizesVolumeSettings pins the volume knobs: the
// acceleration toggle survives a round trip, defaults on when absent, and
// the step and ramp clamp to their slider ranges at both ends.
func TestLoadAppSettingsNormalizesVolumeSettings(t *testing.T) {
	isolateConfig(t)

	p, err := settingsPath()
	if err != nil {
		t.Fatalf("settingsPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(body string) {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write(`{"version":1,"playback":{"volumeStepAcceleration":false,"volumeStep":250,"volumeAccelRampMs":9999}}`)
	got := loadAppSettings(quietLog, "loaded").Playback
	if got.VolumeStepAcceleration {
		t.Fatal("volumeStepAcceleration = true, want false as written")
	}
	if got.VolumeStep != 100 {
		t.Fatalf("volumeStep = %d, want 100 clamped", got.VolumeStep)
	}
	if got.VolumeAccelRampMs != 5000 {
		t.Fatalf("volumeAccelRampMs = %d, want 5000 clamped", got.VolumeAccelRampMs)
	}

	write(`{"version":1,"playback":{"volumeStep":0,"volumeAccelRampMs":100}}`)
	got = loadAppSettings(quietLog, "loaded").Playback
	if !got.VolumeStepAcceleration {
		t.Fatal("volumeStepAcceleration = false, want on when absent")
	}
	if got.VolumeStep != 1 {
		t.Fatalf("volumeStep = %d, want 1 clamped", got.VolumeStep)
	}
	if got.VolumeAccelRampMs != 500 {
		t.Fatalf("volumeAccelRampMs = %d, want 500 clamped", got.VolumeAccelRampMs)
	}
}

func TestLoadAppSettingsNormalizesQueueCoverBars(t *testing.T) {
	isolateConfig(t)

	p, err := settingsPath()
	if err != nil {
		t.Fatalf("settingsPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		body     string
		wantBars bool
		wantAcc  string
	}{
		{"missing fields", `{"version":1,"playback":{}}`, true, "partial"},
		{"explicit off and accurate", `{"version":1,"playback":{"queueCoverBars":false,"queueCoverBarsAccuracy":"accurate"}}`, false, "accurate"},
		{"unknown accuracy", `{"version":1,"playback":{"queueCoverBars":true,"queueCoverBarsAccuracy":"precise"}}`, true, "partial"},
	}
	for _, c := range cases {
		if err := os.WriteFile(p, []byte(c.body), 0o644); err != nil {
			t.Fatal(err)
		}
		got := loadAppSettings(quietLog, "loaded").Playback
		if got.QueueCoverBars != c.wantBars || got.QueueCoverBarsAccuracy != c.wantAcc {
			t.Fatalf("%s: got (%v, %q), want (%v, %q)", c.name, got.QueueCoverBars, got.QueueCoverBarsAccuracy, c.wantBars, c.wantAcc)
		}
	}
}

// TestLoadAppSettingsToleratesCorruptFile keeps a hand-broken file from stopping
// the app: the defaults are used instead of an error.
func TestLoadAppSettingsToleratesCorruptFile(t *testing.T) {
	isolateConfig(t)

	p, err := settingsPath()
	if err != nil {
		t.Fatalf("settingsPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := loadAppSettings(quietLog, "loaded"); got.Playback.Crossfade != defaultAppSettings().Playback.Crossfade {
		t.Fatalf("corrupt file did not fall back to defaults: %+v", got.Playback.Crossfade)
	}
}

// TestLoadAppSettingsClampsDuration proves a hand-edited out-of-range duration
// is corrected on read, so the panel and the engine never see a bad value.
func TestLoadAppSettingsClampsDuration(t *testing.T) {
	isolateConfig(t)

	p, err := settingsPath()
	if err != nil {
		t.Fatalf("settingsPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"version":1,"playback":{"crossfade":{"enabled":true,"durationMs":99999}}}`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := loadAppSettings(quietLog, "loaded").Playback.Crossfade.DurationMs; got != molo.MaxCrossfadeMs {
		t.Fatalf("duration = %d, want the clamp %d", got, molo.MaxCrossfadeMs)
	}
}

// TestLoadAppSettingsClampsVisualizerDelay pins the delay bounds and the
// absent-field rule: a hand-edited file past the slider's top falls to it, a
// negative one falls to no compensation, and a file that predates the field
// gets the shipped default rather than zero (absent is not "explicitly none").
func TestLoadAppSettingsClampsVisualizerDelay(t *testing.T) {
	isolateConfig(t)

	p, err := settingsPath()
	if err != nil {
		t.Fatalf("settingsPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		body string
		want int
	}{
		{"above the top", `{"version":1,"general":{"visualizerDelayMs":9000}}`, maxVisualizerDelayMs},
		{"below zero", `{"version":1,"general":{"visualizerDelayMs":-5}}`, 0},
		{"absent field", `{"version":1,"general":{}}`, defaultVisualizerDelayMs},
	} {
		if err := os.WriteFile(p, []byte(tc.body), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := loadAppSettings(quietLog, "loaded").General.VisualizerDelayMs; got != tc.want {
			t.Fatalf("%s: delay = %d, want %d", tc.name, got, tc.want)
		}
	}
}

// TestSaveAppSettingsIsAtomic proves the temp-file dance leaves no partial file
// behind: after a save the directory holds the settings file and no stray temp.
func TestSaveAppSettingsIsAtomic(t *testing.T) {
	isolateConfig(t)

	if err := saveAppSettings(quietLog, defaultAppSettings()); err != nil {
		t.Fatalf("save: %v", err)
	}

	p, err := settingsPath()
	if err != nil {
		t.Fatalf("settingsPath: %v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(p))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Fatalf("a temp file was left behind: %s", e.Name())
		}
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("settings file missing after save: %v", err)
	}
}

// TestSetAppSettingsReachesTheEngine proves the panel's save path applies the
// playback settings to the engine, not just to the file: the crossfade and the
// repeat mode are pushed through, and the document is persisted.
func TestSetAppSettingsReachesTheEngine(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	fp := newFakePlayer()
	svc.player = fp

	next := defaultAppSettings()
	next.Playback.Crossfade = CrossfadeSettings{Enabled: true, DurationMs: 9000, SkipSameAlbum: false}
	next.Playback.Repeat = "all"
	stored, err := svc.SetAppSettings(next)
	if err != nil {
		t.Fatalf("SetAppSettings: %v", err)
	}
	if !samePlayback(stored.Playback, next.Playback) {
		t.Fatalf("SetAppSettings stored = %+v, want %+v", stored.Playback, next.Playback)
	}

	if !fp.called("crossfade") {
		t.Fatal("SetAppSettings did not push the crossfade to the engine")
	}
	if fp.Repeat() != molo.RepeatAll {
		t.Fatalf("repeat mode = %v, want RepeatAll", fp.Repeat())
	}

	// The document is persisted and reads back with the same values.
	got := loadAppSettings(quietLog, "loaded")
	if !samePlayback(got.Playback, next.Playback) {
		t.Fatalf("persisted playback = %+v, want %+v", got.Playback, next.Playback)
	}
}

// samePlayback compares the settings document field by field, since the
// lyric-provider map is not comparable with ==.
func samePlayback(a, b PlaybackSettings) bool {
	if a.Crossfade != b.Crossfade || a.Repeat != b.Repeat || a.PlayPauseStyle != b.PlayPauseStyle || a.DockStyle != b.DockStyle || a.DockProgressAnimation != b.DockProgressAnimation || a.NoLyricsBehaviour != b.NoLyricsBehaviour || a.ShowAudioQualityPill != b.ShowAudioQualityPill || a.QueueCoverBars != b.QueueCoverBars || a.QueueCoverBarsAccuracy != b.QueueCoverBarsAccuracy || a.VolumeStepAcceleration != b.VolumeStepAcceleration || a.VolumeStep != b.VolumeStep || a.VolumeAccelRampMs != b.VolumeAccelRampMs {
		return false
	}
	if a.Lyrics.SaveLocation != b.Lyrics.SaveLocation || a.Lyrics.Folder != b.Lyrics.Folder {
		return false
	}
	if len(a.Lyrics.Providers) != len(b.Lyrics.Providers) {
		return false
	}
	for name, on := range a.Lyrics.Providers {
		if b.Lyrics.Providers[name] != on {
			return false
		}
	}

	return true
}

// TestSetAppSettingsKeepsVisualizerShape proves a save toggles only the
// visualizer's Enabled: a non-default shape set beforehand must survive, since
// ConfigureSpectrum otherwise rebuilds from the shipped defaults.
func TestSetAppSettingsKeepsVisualizerShape(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	want := SpectrumConfig{Bars: 64, MinHz: 120, MaxHz: 6000, FFT: 4096, Enabled: true}
	if err := svc.ConfigureSpectrum(want); err != nil {
		t.Fatalf("ConfigureSpectrum: %v", err)
	}

	next := defaultAppSettings()
	next.General.VisualizerEnabled = false
	if _, err := svc.SetAppSettings(next); err != nil {
		t.Fatalf("SetAppSettings: %v", err)
	}

	got := svc.SpectrumConfig()
	if got.Enabled {
		t.Fatal("Enabled = true after saving the visualizer off")
	}
	if got.Bars != want.Bars || got.MinHz != want.MinHz || got.MaxHz != want.MaxHz || got.FFT != want.FFT {
		t.Fatalf("shape = %+v, want the set shape %+v", got, want)
	}
}

// TestSetAppSettingsKeepsVisualizerOff proves the save path does not re-default
// the visualizer: a panel sending false must come back false and persist false,
// where the load path's "absent means on" rule must not apply.
func TestSetAppSettingsKeepsVisualizerOff(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	next := defaultAppSettings()
	next.General.VisualizerEnabled = false
	stored, err := svc.SetAppSettings(next)
	if err != nil {
		t.Fatalf("SetAppSettings: %v", err)
	}
	if stored.General.VisualizerEnabled {
		t.Fatal("SetAppSettings returned visualizer on, want the false the panel sent")
	}

	persisted := loadAppSettings(quietLog, "loaded")
	if persisted.General.VisualizerEnabled {
		t.Fatal("SetAppSettings persisted visualizer on, want false")
	}
}

// TestSetAppSettingsReturnsTheNormalizedDocument proves a clamped value is
// echoed back rather than silently stored, so a caller can mirror the truth.
func TestSetAppSettingsReturnsTheNormalizedDocument(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	next := defaultAppSettings()
	next.Playback.Crossfade = CrossfadeSettings{Enabled: true, DurationMs: 999999}
	stored, err := svc.SetAppSettings(next)
	if err != nil {
		t.Fatalf("SetAppSettings: %v", err)
	}
	if stored.Playback.Crossfade.DurationMs != molo.MaxCrossfadeMs {
		t.Fatalf("stored duration = %d, want the clamp %d", stored.Playback.Crossfade.DurationMs, molo.MaxCrossfadeMs)
	}
}

// TestLoadAppSettingsNormalizesTheLyricsGroup proves a file from before the
// lyric group gets the all-on defaults, unknown provider names are dropped and
// only the two save locations are kept.
func TestLoadAppSettingsNormalizesTheLyricsGroup(t *testing.T) {
	isolateConfig(t)

	p, err := settingsPath()
	if err != nil {
		t.Fatalf("settingsPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	// A pre-lyrics file gets the all-on defaults...
	if err := os.WriteFile(p, []byte(`{"version":1,"playback":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	lyrics := loadAppSettings(quietLog, "loaded").Playback.Lyrics
	if len(lyrics.Providers) != 7 {
		t.Fatalf("providers = %v, want the seven chain names", lyrics.Providers)
	}
	for _, name := range []string{"unison", "petitlyrics", "betterlyrics", "lyricsplus", "kugou", "lrclib", "native"} {
		if !lyrics.Providers[name] {
			t.Fatalf("provider %q = off, want the all-on default", name)
		}
	}
	if lyrics.SaveLocation != "lyrics" {
		t.Fatalf("saveLocation = %q, want lyrics for an unknown value", lyrics.SaveLocation)
	}

	// ...a file with junk keeps the real toggles and drops nothing sane.
	if err := os.WriteFile(p, []byte(`{"version":1,"playback":{"lyrics":{"providers":{"betterlyrics":false,"mystery":true},"saveLocation":"desktop"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	lyrics = loadAppSettings(quietLog, "loaded").Playback.Lyrics
	if lyrics.Providers["betterlyrics"] {
		t.Fatal("betterlyrics = on, want the saved off state")
	}
	if _, stray := lyrics.Providers["mystery"]; stray {
		t.Fatal("an unknown provider name survived normalization")
	}
	for _, name := range []string{"lyricsplus", "kugou", "lrclib"} {
		if !lyrics.Providers[name] {
			t.Fatalf("provider %q = off, want the default on", name)
		}
	}
	if lyrics.SaveLocation != "lyrics" {
		t.Fatalf("saveLocation = %q, want lyrics for an unknown value", lyrics.SaveLocation)
	}
	if lyrics.Folder != "" {
		t.Fatalf("folder = %q, want empty for the default", lyrics.Folder)
	}
}

// TestLyricsTogglePersists proves a written providers map reads back: one
// provider off survives the save.
func TestLyricsTogglePersists(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	next := defaultAppSettings()
	next.Playback.Lyrics.Providers["kugou"] = false
	next.Playback.Lyrics.SaveLocation = "beside"
	if _, err := svc.SetAppSettings(next); err != nil {
		t.Fatalf("SetAppSettings: %v", err)
	}

	lyrics := loadAppSettings(quietLog, "loaded").Playback.Lyrics
	if lyrics.Providers["kugou"] {
		t.Fatal("kugou = on, want the saved off state")
	}
	if lyrics.Providers["lrclib"] != true {
		t.Fatal("lrclib = off, want the untouched on state")
	}
	if lyrics.SaveLocation != "beside" {
		t.Fatalf("saveLocation = %q, want beside", lyrics.SaveLocation)
	}
}

func TestLyricsProviderPresetDefaultsAndNormalization(t *testing.T) {
	isolateConfig(t)

	if got := defaultAppSettings().Playback.Lyrics.ProviderPreset; got != lyrics.PresetBalanced {
		t.Fatalf("default providerPreset = %q, want %q", got, lyrics.PresetBalanced)
	}
	if got := defaultAppSettings().Playback.Lyrics.SwitchSelectAction; got != lyricSwitchSelectOnly {
		t.Fatalf("default switchSelectAction = %q, want %q", got, lyricSwitchSelectOnly)
	}

	svc := newPlayerService()
	svc.player = newFakePlayer()

	// Switching to wide enables petitlyrics and resets session lyrics state.
	svc.lyrics.mu.Lock()
	svc.lyrics.missingMark("ytm:abc")
	svc.lyrics.mu.Unlock()

	wide := svc.AppSettings()
	wide.Playback.Lyrics.ProviderPreset = lyrics.PresetWide
	saved, err := svc.SetAppSettings(wide)
	if err != nil {
		t.Fatalf("SetAppSettings wide: %v", err)
	}
	if saved.Playback.Lyrics.ProviderPreset != lyrics.PresetWide || !saved.Playback.Lyrics.Providers["petitlyrics"] {
		t.Fatalf("wide saved = %+v", saved.Playback.Lyrics)
	}
	svc.lyrics.mu.Lock()
	_, stillMissing := svc.lyrics.missing["ytm:abc"]
	svc.lyrics.mu.Unlock()
	if stillMissing {
		t.Fatal("expected providerPreset change to reset session missing cache")
	}

	// Turning petitlyrics off coerces preset to quality cleanly.
	noPetit := svc.AppSettings()
	noPetit.Playback.Lyrics.Providers["petitlyrics"] = false
	saved, err = svc.SetAppSettings(noPetit)
	if err != nil {
		t.Fatalf("SetAppSettings noPetit: %v", err)
	}
	if saved.Playback.Lyrics.ProviderPreset != lyrics.PresetQuality {
		t.Fatalf("providerPreset with petitlyrics=false = %q, want %q", saved.Playback.Lyrics.ProviderPreset, lyrics.PresetQuality)
	}

	// Custom provider order sets preset to custom and survives toggling petitlyrics.
	custom := svc.AppSettings()
	custom.Playback.Lyrics.ProviderOrder = []string{"kugou", "unison"}
	saved, err = svc.SetAppSettings(custom)
	if err != nil {
		t.Fatalf("SetAppSettings custom: %v", err)
	}
	if saved.Playback.Lyrics.ProviderPreset != lyrics.PresetCustom {
		t.Fatalf("providerPreset with custom order = %q, want %q", saved.Playback.Lyrics.ProviderPreset, lyrics.PresetCustom)
	}

	// Setting order equal to a built-in preset snaps back to that preset instead of custom.
	snapBack := svc.AppSettings()
	snapBack.Playback.Lyrics.Providers["petitlyrics"] = true
	snapBack.Playback.Lyrics.ProviderOrder = lyrics.ChainOrderForPreset(lyrics.PresetWide)
	saved, err = svc.SetAppSettings(snapBack)
	if err != nil {
		t.Fatalf("SetAppSettings snapBack: %v", err)
	}
	if saved.Playback.Lyrics.ProviderPreset != lyrics.PresetWide || len(saved.Playback.Lyrics.ProviderOrder) != 0 {
		t.Fatalf("snapBack = (preset=%q, order=%v), want wide with empty custom order", saved.Playback.Lyrics.ProviderPreset, saved.Playback.Lyrics.ProviderOrder)
	}
}

func TestLyricDelayClampsAndPersists(t *testing.T) {
	isolateConfig(t)

	if got := defaultAppSettings().Playback.Lyrics.LyricDelayMs; got != 0 {
		t.Fatalf("default lyricDelayMs = %d, want 0", got)
	}

	svc := newPlayerService()
	svc.player = newFakePlayer()

	cases := []struct {
		in   int
		want int
	}{
		{-15000, -10000},
		{-650, -650},
		{0, 0},
		{450, 450},
		{15000, 10000},
	}
	for _, tc := range cases {
		next := defaultAppSettings()
		next.Playback.Lyrics.LyricDelayMs = tc.in
		saved, err := svc.SetAppSettings(next)
		if err != nil {
			t.Fatalf("SetAppSettings(%d): %v", tc.in, err)
		}
		if saved.Playback.Lyrics.LyricDelayMs != tc.want {
			t.Fatalf("saved(%d) = %d, want %d", tc.in, saved.Playback.Lyrics.LyricDelayMs, tc.want)
		}
		loaded := loadAppSettings(quietLog, "loaded").Playback.Lyrics.LyricDelayMs
		if loaded != tc.want {
			t.Fatalf("loaded(%d) = %d, want %d", tc.in, loaded, tc.want)
		}
	}

	legacy := defaultAppSettings()
	legacy.Playback.Lyrics.PetitLyricsDelayMs = -700
	saved, err := svc.SetAppSettings(legacy)
	if err != nil {
		t.Fatalf("SetAppSettings legacy: %v", err)
	}
	if saved.Playback.Lyrics.LyricDelayMs != -700 || saved.Playback.Lyrics.PetitLyricsDelayMs != 0 {
		t.Fatalf("legacy migration = %+v, want lyricDelayMs=-700 and petitLyricsDelayMs=0", saved.Playback.Lyrics)
	}
}

func TestTrackCacheSettingsAndClear(t *testing.T) {
	if defaultAppSettings().Stream.TrackCacheMaxMB != defaultTrackCacheMaxMB || clampTrackCacheMaxMB(512) != 512 || clampTrackCacheMaxMB(0) != 0 || clampTrackCacheMaxMB(-1) != -1 {
		t.Fatal("default track cache budget must be 1 GB without overriding existing limits")
	}
	isolateConfig(t)

	if got := defaultAppSettings().Stream.TrackCacheMaxMB; got != defaultTrackCacheMaxMB {
		t.Fatalf("default trackCacheMaxMb = %d, want %d", got, defaultTrackCacheMaxMB)
	}

	// Old file without stream.trackCacheMaxMb keeps the shipped default.
	p, err := settingsPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"version":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := loadAppSettings(quietLog, "loaded").Stream.TrackCacheMaxMB; got != defaultTrackCacheMaxMB {
		t.Fatalf("old schema trackCacheMaxMb = %d, want %d", got, defaultTrackCacheMaxMB)
	}

	svc := newPlayerService()
	svc.player = newFakePlayer()
	tc, err := trackcache.Open(t.TempDir(), 10<<20)
	if err != nil {
		t.Fatal(err)
	}
	svc.tracks = tc
	if err := tc.Put("a", []byte("123456")); err != nil {
		t.Fatal(err)
	}

	// Explicit 0 disables caching and evicts unused files.
	next := defaultAppSettings()
	next.Stream.TrackCacheMaxMB = 0
	saved, err := svc.SetAppSettings(next)
	if err != nil {
		t.Fatalf("SetAppSettings(0): %v", err)
	}
	if saved.Stream.TrackCacheMaxMB != 0 {
		t.Fatalf("saved = %d, want 0", saved.Stream.TrackCacheMaxMB)
	}
	if loadAppSettings(quietLog, "loaded").Stream.TrackCacheMaxMB != 0 {
		t.Fatal("reloaded explicit 0 was overwritten with default")
	}
	if tc.Has("a") {
		t.Fatal("setting budget to 0 should evict unused cached tracks")
	}

	// Re-enable and verify ClearTrackCache reports freed files and bytes.
	next.Stream.TrackCacheMaxMB = 256
	if _, err := svc.SetAppSettings(next); err != nil {
		t.Fatal(err)
	}
	if err := tc.Put("b", []byte("abcdef")); err != nil {
		t.Fatal(err)
	}
	cleared, err := svc.ClearTrackCache()
	if err != nil {
		t.Fatalf("ClearTrackCache: %v", err)
	}
	if cleared.Files != 1 || cleared.Bytes != 6 {
		t.Fatalf("ClearTrackCache = %+v, want {Files:1 Bytes:6}", cleared)
	}
}

func TestYTMTrackActionSettingNormalizesAndPersists(t *testing.T) {
	isolateConfig(t)

	if got := defaultAppSettings().General.YTMTrackAction; got != "play" {
		t.Fatalf("default ytmTrackAction = %q, want play", got)
	}

	p, err := settingsPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"version":1,"general":{"ytmTrackAction":"bogus"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := loadAppSettings(quietLog, "loaded").General.YTMTrackAction; got != "play" {
		t.Fatalf("bogus ytmTrackAction = %q, want play", got)
	}

	svc := newPlayerService()
	svc.player = newFakePlayer()
	for _, want := range []string{"next", "clear"} {
		next := defaultAppSettings()
		next.General.YTMTrackAction = want
		saved, err := svc.SetAppSettings(next)
		if err != nil {
			t.Fatalf("SetAppSettings(%q): %v", want, err)
		}
		if saved.General.YTMTrackAction != want {
			t.Fatalf("saved ytmTrackAction = %q, want %s", saved.General.YTMTrackAction, want)
		}
		if got := loadAppSettings(quietLog, "loaded").General.YTMTrackAction; got != want {
			t.Fatalf("reloaded ytmTrackAction = %q, want %s", got, want)
		}
	}
}

func TestCloseActionSettingNormalizesAndPersists(t *testing.T) {
	isolateConfig(t)

	if got := defaultAppSettings().General.CloseAction; got != "tray" {
		t.Fatalf("default closeAction = %q, want tray", got)
	}

	p, err := settingsPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"version":1,"general":{"closeAction":"bogus"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := loadAppSettings(quietLog, "loaded").General.CloseAction; got != "tray" {
		t.Fatalf("bogus closeAction = %q, want tray", got)
	}

	svc := newPlayerService()
	svc.player = newFakePlayer()
	if svc.closeActionIsExit() {
		t.Fatal("fresh service should close to tray")
	}
	next := defaultAppSettings()
	next.General.CloseAction = "exit"
	saved, err := svc.SetAppSettings(next)
	if err != nil {
		t.Fatalf("SetAppSettings: %v", err)
	}
	if saved.General.CloseAction != "exit" {
		t.Fatalf("saved closeAction = %q, want exit", saved.General.CloseAction)
	}
	if !svc.closeActionIsExit() {
		t.Fatal("service did not pick up the exit action")
	}
	if got := loadAppSettings(quietLog, "loaded").General.CloseAction; got != "exit" {
		t.Fatalf("reloaded closeAction = %q, want exit", got)
	}
}

func TestDownloadSizeUnitSettingNormalizesAndPersists(t *testing.T) {
	isolateConfig(t)

	if got := defaultAppSettings().Stream.DownloadSizeUnit; got != defaultDownloadSizeUnit {
		t.Fatalf("default downloadSizeUnit = %q, want %q", got, defaultDownloadSizeUnit)
	}

	p, err := settingsPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"version":1,"stream":{"downloadSizeUnit":"tb"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := loadAppSettings(quietLog, "loaded").Stream.DownloadSizeUnit; got != "mb" {
		t.Fatalf("bogus downloadSizeUnit = %q, want mb", got)
	}

	svc := newPlayerService()
	svc.player = newFakePlayer()
	for _, want := range []string{"kb", "gb", "mb"} {
		next := defaultAppSettings()
		next.Stream.DownloadSizeUnit = want
		saved, err := svc.SetAppSettings(next)
		if err != nil {
			t.Fatalf("SetAppSettings(%q): %v", want, err)
		}
		if saved.Stream.DownloadSizeUnit != want {
			t.Fatalf("saved downloadSizeUnit = %q, want %s", saved.Stream.DownloadSizeUnit, want)
		}
		if got := loadAppSettings(quietLog, "loaded").Stream.DownloadSizeUnit; got != want {
			t.Fatalf("reloaded downloadSizeUnit = %q, want %s", got, want)
		}
	}
}

func TestSearchYTMAnonymouslyDefaultsAndPersists(t *testing.T) {
	isolateConfig(t)

	if got := defaultAppSettings().Stream.SearchYTMAnonymously; !got {
		t.Fatal("default searchYTMAnonymously = false, want true")
	}

	p, err := settingsPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"version":1,"stream":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Absent key keeps the shipped default true, not the zero value false.
	if got := loadAppSettings(quietLog, "loaded").Stream.SearchYTMAnonymously; !got {
		t.Fatal("old schema searchYTMAnonymously = false, want true")
	}

	svc := newPlayerService()
	svc.player = newFakePlayer()
	for _, want := range []bool{false, true} {
		next := defaultAppSettings()
		next.Stream.SearchYTMAnonymously = want
		saved, err := svc.SetAppSettings(next)
		if err != nil {
			t.Fatalf("SetAppSettings(%v): %v", want, err)
		}
		if saved.Stream.SearchYTMAnonymously != want {
			t.Fatalf("saved searchYTMAnonymously = %v, want %v", saved.Stream.SearchYTMAnonymously, want)
		}
		if got := loadAppSettings(quietLog, "loaded").Stream.SearchYTMAnonymously; got != want {
			t.Fatalf("reloaded searchYTMAnonymously = %v, want %v", got, want)
		}
	}
}
