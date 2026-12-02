package backend

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/dlcuy22/molow/internal/spectrum"
)

// spectrumService builds a service with the engine stubbed, because
// ConfigureSpectrum publishes a snapshot and the real facade has no player here.
func spectrumService(t *testing.T) *PlayerService {
	t.Helper()

	svc := newPlayerService()
	svc.player = newFakePlayer()

	return svc
}

// countingTap is the narrowest spectrum.Tap: it records that the pump reached
// the transform without producing samples, so a test can tell a skipped frame
// from a computed one.
type countingTap struct{ reads int }

func (c *countingTap) Read([]float32) int {
	c.reads++

	return 0
}

// TestSpectrumConfigRoundTripsTheFFTSize covers the dropdown's whole path: what
// the UI reads back is what it sent. A resolver that dropped the field would
// make the dropdown snap to the default on the next tick.
func TestSpectrumConfigRoundTripsTheFFTSize(t *testing.T) {
	svc := spectrumService(t)

	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000, FFT: 4096}); err != nil {
		t.Fatalf("ConfigureSpectrum: %v", err)
	}
	if got := svc.SpectrumConfig().FFT; got != 4096 {
		t.Fatalf("SpectrumConfig().FFT = %d, want 4096", got)
	}

	for _, size := range []int{1024, 2048, 8192, 16384} {
		if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000, FFT: size}); err != nil {
			t.Fatalf("ConfigureSpectrum(%d): %v", size, err)
		}
		if got := svc.SpectrumConfig().FFT; got != size {
			t.Errorf("round trip of %d came back as %d", size, got)
		}
	}
}

// TestConfigureSpectrumZeroFFTKeepsTheDefault covers the older frontend that
// does not send the field: a zero must fall back, not resize the transform to
// nothing.
func TestConfigureSpectrumZeroFFTKeepsTheDefault(t *testing.T) {
	svc := spectrumService(t)

	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000}); err != nil {
		t.Fatalf("ConfigureSpectrum: %v", err)
	}
	if got := svc.SpectrumConfig().FFT; got != 8192 {
		t.Fatalf("FFT = %d, want the shipped default 8192", got)
	}
}

// TestSpectrumSchemaOffersTheFFTDropdown pins that the schema tells the UI a
// dropdown exists, with choices, rather than leaving it to infer one.
func TestSpectrumSchemaOffersTheFFTDropdown(t *testing.T) {
	svc := newPlayerService()

	var fft *struct {
		key      string
		kind     string
		choices  int
		fallback float64
	}
	for _, p := range svc.SpectrumSchema() {
		if p.Key == "fft" {
			fft = &struct {
				key      string
				kind     string
				choices  int
				fallback float64
			}{p.Key, p.Kind, len(p.Choices), p.Default}
		}
	}
	if fft == nil {
		t.Fatal("SpectrumSchema has no fft param")
	}
	if fft.kind != "choice" {
		t.Fatalf("fft kind = %q, want %q", fft.kind, "choice")
	}
	if fft.choices != 5 {
		t.Fatalf("fft offers %d choices, want 5", fft.choices)
	}
	if fft.fallback != 8192 {
		t.Fatalf("fft default = %v, want 8192", fft.fallback)
	}
}

// TestSpectrumEnableGateSkipsTheTransform pins that disabling the visualizer
// stops the pump from touching the tap at all, so the off state costs no CPU,
// and that re-enabling resumes it.
func TestSpectrumEnableGateSkipsTheTransform(t *testing.T) {
	svc := spectrumService(t)
	svc.tap = &countingTap{}
	if err := svc.rebuildRunner(); err != nil {
		t.Fatalf("rebuildRunner: %v", err)
	}

	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000, Enabled: false}); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if svc.SpectrumConfig().Enabled {
		t.Fatal("Enabled = true after disabling")
	}
	svc.publishSpectrum()
	if reads := svc.tap.(*countingTap).reads; reads != 0 {
		t.Fatalf("disabled pump read the tap %d times, want 0", reads)
	}

	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000, Enabled: true}); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if !svc.SpectrumConfig().Enabled {
		t.Fatal("Enabled = false after enabling")
	}
	svc.publishSpectrum()
	if reads := svc.tap.(*countingTap).reads; reads == 0 {
		t.Fatal("enabled pump never read the tap")
	}
}

// TestSpectrumConfigShipsEnabled pins the startup default: a fresh service
// visualizes without the UI having to ask for it.
func TestSpectrumConfigShipsEnabled(t *testing.T) {
	svc := spectrumService(t)

	if !svc.SpectrumConfig().Enabled {
		t.Fatal("a fresh service should ship with the visualizer enabled")
	}
}

// TestSpectrumRebuildKeepsTheEnableGate checks that a shape change carries the
// gate through: what the caller sends is what the service reports back.
func TestSpectrumRebuildKeepsTheEnableGate(t *testing.T) {
	svc := spectrumService(t)
	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000, Enabled: false}); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 128, MinHz: 20, MaxHz: 20000, Enabled: false}); err != nil {
		t.Fatalf("reshape: %v", err)
	}
	if svc.SpectrumConfig().Enabled {
		t.Fatal("reshape re-enabled a disabled visualizer")
	}
	if got := svc.spectrumCfg.Bars; got != 128 {
		t.Fatalf("Bars = %d, want 128", got)
	}
}

// TestSpectrumEnableToggleKeepsTheRunner pins that flipping only the enable flag
// does not rebuild the transform, so switching back on resumes from the live
// window instead of cold-starting.
func TestSpectrumEnableToggleKeepsTheRunner(t *testing.T) {
	svc := spectrumService(t)
	svc.tap = &countingTap{}
	if err := svc.rebuildRunner(); err != nil {
		t.Fatalf("rebuildRunner: %v", err)
	}
	before := svc.runner

	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000, FFT: 8192, Enabled: false}); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if svc.runner != before {
		t.Fatal("disabling rebuilt the runner")
	}
	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000, FFT: 8192, Enabled: true}); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if svc.runner != before {
		t.Fatal("re-enabling rebuilt the runner")
	}
}

// TestSpectrumConfigRoundTripsTheScale covers the dynamic switch: the panel
// reads back the mode it sent, and an empty field keeps the dynamic default so
// a caller that predates the field is unchanged.
func TestSpectrumConfigRoundTripsTheScale(t *testing.T) {
	svc := spectrumService(t)

	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000, Scale: "fixed"}); err != nil {
		t.Fatalf("ConfigureSpectrum: %v", err)
	}
	if got := svc.SpectrumConfig().Scale; got != "fixed" {
		t.Fatalf("Scale = %q, want fixed", got)
	}

	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000}); err != nil {
		t.Fatalf("ConfigureSpectrum: %v", err)
	}
	if got := svc.SpectrumConfig().Scale; got != "dynamic" {
		t.Fatalf("Scale = %q, want dynamic", got)
	}
}

// TestSpectrumWindowGateSkipsTheTransform pins the minimise gate: a minimised
// main window stops the pump from touching the tap, because a webview keeps
// compositing frames it is sent and the whole chain would be work nobody sees.
// Restoring the window resumes the pump.
func TestSpectrumWindowGateSkipsTheTransform(t *testing.T) {
	svc := spectrumService(t)
	svc.tap = &countingTap{}
	if err := svc.rebuildRunner(); err != nil {
		t.Fatalf("rebuildRunner: %v", err)
	}

	svc.setMainWindowMinimised(true)
	if !svc.WindowMinimized() {
		t.Fatal("WindowMinimized() = false after minimise, want true")
	}
	svc.publishSpectrum()
	if reads := svc.tap.(*countingTap).reads; reads != 0 {
		t.Fatalf("minimised pump read the tap %d times, want 0", reads)
	}

	svc.setMainWindowMinimised(false)
	if svc.WindowMinimized() {
		t.Fatal("WindowMinimized() = true after restore, want false")
	}
	svc.publishSpectrum()
	if reads := svc.tap.(*countingTap).reads; reads == 0 {
		t.Fatal("restored pump never read the tap")
	}
}

// TestSpectrumAlbumPlayerGateSkipsTheTransform pins the sheet gate: the
// visualizer lives only inside the album player, so a closed sheet stops the
// pump from touching the tap at all, and opening it resumes.
func TestSpectrumAlbumPlayerGateSkipsTheTransform(t *testing.T) {
	svc := spectrumService(t)
	svc.tap = &countingTap{}
	if err := svc.rebuildRunner(); err != nil {
		t.Fatalf("rebuildRunner: %v", err)
	}

	svc.SetAlbumPlayerOpen(false)
	svc.publishSpectrum()
	if reads := svc.tap.(*countingTap).reads; reads != 0 {
		t.Fatalf("closed sheet pump read the tap %d times, want 0", reads)
	}

	svc.SetAlbumPlayerOpen(true)
	svc.publishSpectrum()
	if reads := svc.tap.(*countingTap).reads; reads == 0 {
		t.Fatal("open sheet pump never read the tap")
	}
}

// TestSpectrumConfigRoundTripsTheRate covers the frame-rate slider's path: what
// the UI reads back is what it sent, and a zero keeps the shipped default so a
// caller that predates the field is unchanged.
func TestSpectrumConfigRoundTripsTheRate(t *testing.T) {
	svc := spectrumService(t)

	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000, Rate: 180}); err != nil {
		t.Fatalf("ConfigureSpectrum: %v", err)
	}
	if got := svc.SpectrumConfig().Rate; got != 180 {
		t.Fatalf("SpectrumConfig().Rate = %d, want 180", got)
	}

	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000}); err != nil {
		t.Fatalf("ConfigureSpectrum: %v", err)
	}
	if got := svc.SpectrumConfig().Rate; got != spectrum.DefaultConfig().Rate {
		t.Fatalf("Rate = %d, want the shipped default %d", got, spectrum.DefaultConfig().Rate)
	}
}

// TestSpectrumRateChangeKeepsTheRunner pins that the rate is not part of the
// shape: changing it reschedules the tick instead of rebuilding the runner,
// which would discard the live window and lag the display.
func TestSpectrumRateChangeKeepsTheRunner(t *testing.T) {
	svc := spectrumService(t)
	svc.tap = &countingTap{}
	if err := svc.rebuildRunner(); err != nil {
		t.Fatalf("rebuildRunner: %v", err)
	}
	before := svc.runner

	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000, Rate: 120}); err != nil {
		t.Fatalf("ConfigureSpectrum: %v", err)
	}
	if svc.runner != before {
		t.Fatal("a rate change rebuilt the runner")
	}
	if got := svc.spectrumPeriod(); got != time.Second/120 {
		t.Fatalf("spectrumPeriod = %v, want %v", got, time.Second/120)
	}
}

// TestUIAndVisualizerDebugLogs pins the debug transitions for minimizing the
// window, closing or opening the album player, and toggling the visualizer.
func TestUIAndVisualizerDebugLogs(t *testing.T) {
	var buf bytes.Buffer
	svc := spectrumService(t)
	svc.log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	svc.SetAlbumPlayerOpen(false)
	svc.SetAlbumPlayerOpen(false)
	svc.SetAlbumPlayerOpen(true)

	svc.setMainWindowMinimised(true)
	svc.setMainWindowMinimised(true)
	svc.setMainWindowMinimised(false)

	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000, Enabled: false}); err != nil {
		t.Fatalf("disable visualizer: %v", err)
	}
	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000, Enabled: false}); err != nil {
		t.Fatalf("repeat disable visualizer: %v", err)
	}
	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000, Enabled: true}); err != nil {
		t.Fatalf("enable visualizer: %v", err)
	}

	got := buf.String()
	for _, want := range []string{
		`level=DEBUG msg="album player: closed"`,
		`level=DEBUG msg="album player: opened"`,
		`level=DEBUG msg="window: minimized"`,
		`level=DEBUG msg="window: restored"`,
		`level=DEBUG msg="visualizer: disabled"`,
		`level=DEBUG msg="visualizer: enabled"`,
	} {
		if count := strings.Count(got, want); count != 1 {
			t.Errorf("log count for %s = %d, want 1\nfull log:\n%s", want, count, got)
		}
	}
}

func TestSpectrumQueueBarsAccurateOpensTapWithoutVisualizer(t *testing.T) {
	isolateConfig(t)

	svc := spectrumService(t)
	tap := &countingTap{}
	svc.tap = tap
	if err := svc.rebuildRunner(); err != nil {
		t.Fatalf("rebuildRunner: %v", err)
	}

	next := defaultAppSettings()
	next.General.VisualizerEnabled = false
	next.Playback.QueueCoverBars = true
	next.Playback.QueueCoverBarsAccuracy = "partial"
	if _, err := svc.SetAppSettings(next); err != nil {
		t.Fatalf("SetAppSettings partial: %v", err)
	}
	svc.SetAlbumPlayerOpen(true)
	svc.SetAlbumPlayerQueueOpen(true)
	svc.publishSpectrum()
	if tap.reads != 0 {
		t.Fatalf("partial with visualizer off read the tap %d times, want 0", tap.reads)
	}

	next.Playback.QueueCoverBarsAccuracy = "accurate"
	if _, err := svc.SetAppSettings(next); err != nil {
		t.Fatalf("SetAppSettings accurate: %v", err)
	}
	svc.SetAlbumPlayerQueueOpen(false)
	svc.publishSpectrum()
	if tap.reads != 0 {
		t.Fatalf("accurate with queue closed read the tap %d times, want 0", tap.reads)
	}

	svc.SetAlbumPlayerQueueOpen(true)
	svc.publishSpectrum()
	if tap.reads == 0 {
		t.Fatal("accurate with queue open never read the tap")
	}
	if svc.SpectrumConfig().Enabled {
		t.Fatal("SpectrumConfig().Enabled = true, want false while visualizer is off")
	}

	prevReads := tap.reads
	next.Playback.QueueCoverBars = false
	if _, err := svc.SetAppSettings(next); err != nil {
		t.Fatalf("SetAppSettings bars off: %v", err)
	}
	svc.publishSpectrum()
	if tap.reads != prevReads {
		t.Fatalf("bars off read the tap %d more times, want 0", tap.reads-prevReads)
	}

	next.Playback.QueueCoverBars = true
	if _, err := svc.SetAppSettings(next); err != nil {
		t.Fatalf("SetAppSettings bars on: %v", err)
	}
	svc.setMainWindowMinimised(true)
	svc.publishSpectrum()
	if tap.reads != prevReads {
		t.Fatalf("minimised window read the tap %d more times, want 0", tap.reads-prevReads)
	}

	svc.setMainWindowMinimised(false)
	svc.SetAlbumPlayerOpen(false)
	svc.publishSpectrum()
	if tap.reads != prevReads {
		t.Fatalf("closed album player read the tap %d more times, want 0", tap.reads-prevReads)
	}
}

// TestAlbumPlayerQueueAndBarsDebugLogs verifies debug log emissions for album
// player queue open/close transitions and queue cover bars status updates.
func TestAlbumPlayerQueueAndBarsDebugLogs(t *testing.T) {
	isolateConfig(t)

	var buf bytes.Buffer
	svc := spectrumService(t)
	svc.log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	next := defaultAppSettings()
	next.General.VisualizerEnabled = false
	next.Playback.QueueCoverBars = true
	next.Playback.QueueCoverBarsAccuracy = "partial"
	if _, err := svc.SetAppSettings(next); err != nil {
		t.Fatalf("SetAppSettings initial: %v", err)
	}
	buf.Reset()

	svc.SetAlbumPlayerQueueOpen(true)
	svc.SetAlbumPlayerQueueOpen(true)
	got := buf.String()
	wantOpened := `level=DEBUG msg="album player queue: opened" bars=true accuracy=partial mode=random visualizer=false tap=false`
	if count := strings.Count(got, wantOpened); count != 1 {
		t.Fatalf("log count for %s = %d, want 1\nfull log:\n%s", wantOpened, count, got)
	}
	buf.Reset()

	next.Playback.QueueCoverBarsAccuracy = "accurate"
	if _, err := svc.SetAppSettings(next); err != nil {
		t.Fatalf("SetAppSettings accurate: %v", err)
	}
	got = buf.String()
	wantAccurate := `level=DEBUG msg="album player queue: bars" enabled=true accuracy=accurate mode=spectrum queueOpen=true visualizer=false tap=true`
	if count := strings.Count(got, wantAccurate); count != 1 {
		t.Fatalf("log count for %s = %d, want 1\nfull log:\n%s", wantAccurate, count, got)
	}
	buf.Reset()

	next.Playback.QueueCoverBars = false
	if _, err := svc.SetAppSettings(next); err != nil {
		t.Fatalf("SetAppSettings bars off: %v", err)
	}
	got = buf.String()
	wantBarsOff := `level=DEBUG msg="album player queue: bars" enabled=false accuracy=accurate mode=off queueOpen=true visualizer=false tap=false`
	if count := strings.Count(got, wantBarsOff); count != 1 {
		t.Fatalf("log count for %s = %d, want 1\nfull log:\n%s", wantBarsOff, count, got)
	}
	buf.Reset()

	next.Playback.QueueCoverBars = true
	if _, err := svc.SetAppSettings(next); err != nil {
		t.Fatalf("SetAppSettings bars on: %v", err)
	}
	buf.Reset()

	next.Playback.Crossfade.DurationMs = 2500
	if _, err := svc.SetAppSettings(next); err != nil {
		t.Fatalf("SetAppSettings unrelated: %v", err)
	}
	if strings.Contains(buf.String(), `msg="album player queue: bars"`) {
		t.Fatalf("unrelated setting unexpectedly logged queue bars:\n%s", buf.String())
	}
	buf.Reset()

	svc.SetAlbumPlayerQueueOpen(false)
	svc.SetAlbumPlayerQueueOpen(false)
	got = buf.String()
	wantClosed := `level=DEBUG msg="album player queue: closed" bars=true accuracy=accurate mode=spectrum visualizer=false tap=false`
	if count := strings.Count(got, wantClosed); count != 1 {
		t.Fatalf("log count for %s = %d, want 1\nfull log:\n%s", wantClosed, count, got)
	}
	buf.Reset()

	next.Playback.QueueCoverBarsAccuracy = "partial"
	if _, err := svc.SetAppSettings(next); err != nil {
		t.Fatalf("SetAppSettings partial: %v", err)
	}
	svc.SetAlbumPlayerQueueOpen(true)
	buf.Reset()

	if err := svc.ConfigureSpectrum(SpectrumConfig{Bars: 150, MinHz: 20, MaxHz: 20000, Enabled: true}); err != nil {
		t.Fatalf("ConfigureSpectrum enable: %v", err)
	}
	got = buf.String()
	wantVisOn := `level=DEBUG msg="album player queue: bars" enabled=true accuracy=partial mode=spectrum queueOpen=true visualizer=true tap=true`
	if count := strings.Count(got, wantVisOn); count != 1 {
		t.Fatalf("log count for %s = %d, want 1\nfull log:\n%s", wantVisOn, count, got)
	}
}

func TestRoundSpectrumFrame(t *testing.T) {
	in := []float64{0, 0.123456789, 0.9999, 1, 0.5004}
	orig := append([]float64(nil), in...)

	got := roundSpectrumFrame(in)
	want := []float64{0, 0.123, 1, 1, 0.5}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d] = %v, want %v", i, got[i], want[i])
		}
	}
	for i := range orig {
		if in[i] != orig[i] {
			t.Fatalf("input mutated at %d: got %v, want %v", i, in[i], orig[i])
		}
	}
}
