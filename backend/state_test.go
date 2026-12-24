package backend

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestSessionStateDefaults pins a fresh install: full volume, the rail at the
// shipped width.
func TestSessionStateDefaults(t *testing.T) {
	isolateConfig(t)

	got := loadSessionState(quietLog)
	if got.Version != stateVersion {
		t.Fatalf("version = %d, want %d", got.Version, stateVersion)
	}
	if got.Volume != 1 {
		t.Fatalf("volume = %v, want 1", got.Volume)
	}
	if got.SidebarWidth != defaultSidebarWidth {
		t.Fatalf("sidebar width = %d, want %d", got.SidebarWidth, defaultSidebarWidth)
	}
	if got.Preview == nil || *got.Preview != defaultPreviewConfig() {
		t.Fatalf("preview = %+v, want %+v", got.Preview, defaultPreviewConfig())
	}
}

// TestSessionStateRoundTrips proves the hot values survive a restart, which is
// the whole point of the document.
func TestSessionStateRoundTrips(t *testing.T) {
	isolateConfig(t)

	wantPreview := PreviewConfig{StartMs: 0, LengthMs: 15000, Loop: false}
	want := SessionState{Volume: 0.42, SidebarWidth: 240, Preview: &wantPreview}
	if err := saveSessionState(want); err != nil {
		t.Fatalf("save: %v", err)
	}

	got := loadSessionState(quietLog)
	if got.Volume != want.Volume {
		t.Fatalf("loaded volume = %v, want %v", got.Volume, want.Volume)
	}
	if got.SidebarWidth != want.SidebarWidth {
		t.Fatalf("loaded sidebar width = %d, want %d", got.SidebarWidth, want.SidebarWidth)
	}
	if got.Preview == nil || *got.Preview != wantPreview {
		t.Fatalf("loaded preview = %+v, want %+v", got.Preview, wantPreview)
	}
}

// TestSessionStateNormalizes pins the bounds: a volume outside [0, 1] or not a
// number lands at zero, and the width clamps to the resize handle's range.
func TestSessionStateNormalizes(t *testing.T) {
	isolateConfig(t)

	p, err := statePath()
	if err != nil {
		t.Fatalf("statePath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		body       string
		wantVolume float64
		wantWidth  int
	}{
		{"in range", `{"volume":0.3,"sidebarWidth":160}`, 0.3, 160},
		{"over", `{"volume":1.5,"sidebarWidth":500}`, 1, maxSidebarWidth},
		{"under", `{"volume":-1,"sidebarWidth":10}`, 0, minSidebarWidth},
		{"malformed", `{"volume":"loud","sidebarWidth":160}`, 1, defaultSidebarWidth},
	}
	for _, c := range cases {
		if err := os.WriteFile(p, []byte(c.body), 0o644); err != nil {
			t.Fatal(err)
		}
		got := loadSessionState(quietLog)
		if got.Volume != c.wantVolume {
			t.Fatalf("%s: volume = %v, want %v", c.name, got.Volume, c.wantVolume)
		}
		if got.SidebarWidth != c.wantWidth {
			t.Fatalf("%s: sidebar width = %d, want %d", c.name, got.SidebarWidth, c.wantWidth)
		}
	}
}

// TestSessionStateRejectsNaN is its own case because a NaN never compares
// equal, so the range check alone would let one through.
func TestSessionStateRejectsNaN(t *testing.T) {
	isolateConfig(t)

	p, err := statePath()
	if err != nil {
		t.Fatalf("statePath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	// JSON cannot carry NaN, but a hand-edit or a buggy writer can name it
	// through a string the decoder refuses; the decoder path is what the
	// range test covers. This pins the normalize guard directly.
	got := normalizeSessionState(SessionState{Volume: math.NaN()})
	if got.Volume != 0 {
		t.Fatalf("NaN volume = %v, want 0", got.Volume)
	}
	got = normalizeSessionState(SessionState{Volume: math.Inf(1)})
	if got.Volume != 0 {
		t.Fatalf("Inf volume = %v, want 0", got.Volume)
	}
}

func stopStateTimer(t *testing.T, svc *PlayerService) {
	t.Helper()
	t.Cleanup(func() {
		svc.stateMu.Lock()
		if svc.stateTimer != nil {
			svc.stateTimer.Stop()
			svc.stateTimer = nil
		}
		svc.stateMu.Unlock()
	})
}

// TestSessionStateDebouncedSave pins the write path: a volume change
// schedules the document, and the write lands once, half a second after the
// last change, not per step.
func TestSessionStateDebouncedSave(t *testing.T) {
	isolateConfig(t)

	svc := &PlayerService{closing: make(chan struct{})}
	stopStateTimer(t, svc)
	svc.recordVolume(0.42)
	svc.recordVolume(0.43)

	p, err := statePath()
	if err != nil {
		t.Fatalf("statePath: %v", err)
	}

	// Two changes, one write: the file does not exist before the debounce
	// window ends and holds the last value after it.
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("the document was written before the debounce ended")
	}
	time.Sleep(700 * time.Millisecond)

	got := loadSessionState(quietLog)
	if got.Volume != 0.43 {
		t.Fatalf("debounced volume = %v, want 0.43", got.Volume)
	}

	// The timer fired; a shutdown flush must not reschedule it.
	svc.stateMu.Lock()
	fired := svc.stateTimer == nil
	svc.stateMu.Unlock()
	if !fired {
		t.Fatal("the debounce timer survived its own write")
	}
}

// TestSessionStateIgnoresSilence pins the mute rule: a zero is mute or a drag
// to silence, so the stored level stays the last audible one.
func TestSessionStateIgnoresSilence(t *testing.T) {
	isolateConfig(t)

	svc := &PlayerService{closing: make(chan struct{})}
	stopStateTimer(t, svc)
	svc.state = defaultSessionState()
	svc.recordVolume(0.6)
	svc.recordVolume(0)
	svc.recordVolume(0)

	svc.stateMu.Lock()
	got := svc.state.Volume
	svc.stateMu.Unlock()
	if got != 0.6 {
		t.Fatalf("stored volume = %v, want the last audible 0.6", got)
	}
}

// TestSessionStateSavesDiscreteFieldsImmediately proves discrete user actions
// write pins, defaultLibraryId, and translateLyrics immediately without waiting
// for the debounce window and preserve all fields across reloads.
func TestSessionStateSavesDiscreteFieldsImmediately(t *testing.T) {
	isolateConfig(t)

	svc := &PlayerService{closing: make(chan struct{})}
	stopStateTimer(t, svc)
	svc.state = defaultSessionState()

	wantPins := []Pin{
		{LibraryID: "local-1", Kind: "album", ID: "alb-1"},
		{LibraryID: "ytm-1", Kind: "playlist", ID: "pl-1"},
	}
	if err := svc.SetPins(wantPins); err != nil {
		t.Fatalf("SetPins: %v", err)
	}
	if err := svc.SetDefaultLibraryId("ytm-1"); err != nil {
		t.Fatalf("SetDefaultLibraryId: %v", err)
	}
	if err := svc.SetTranslateLyrics(true); err != nil {
		t.Fatalf("SetTranslateLyrics: %v", err)
	}

	got := loadSessionState(quietLog)
	if len(got.Pins) != len(wantPins) || got.Pins[0] != wantPins[0] || got.Pins[1] != wantPins[1] {
		t.Fatalf("pins = %+v, want %+v", got.Pins, wantPins)
	}
	if got.DefaultLibrary != "ytm-1" {
		t.Fatalf("defaultLibraryId = %q, want %q", got.DefaultLibrary, "ytm-1")
	}
	if !got.TranslateLyrics {
		t.Fatal("translateLyrics = false, want true")
	}
}

// TestServiceShutdownSkipsCleanStateSave proves ServiceShutdown leaves an
// existing state.json untouched when no debounced save is pending.
func TestServiceShutdownSkipsCleanStateSave(t *testing.T) {
	isolateConfig(t)

	want := SessionState{
		Version:         stateVersion,
		Volume:          0.75,
		SidebarWidth:    240,
		Pins:            []Pin{{LibraryID: "local-1", Kind: "album", ID: "alb-1"}},
		DefaultLibrary:  "local-1",
		TranslateLyrics: true,
	}
	if err := saveSessionState(want); err != nil {
		t.Fatalf("saveSessionState: %v", err)
	}

	svc := &PlayerService{
		closing:   make(chan struct{}),
		romanizer: newRomanizer(nil),
	}
	if err := svc.ServiceShutdown(); err != nil {
		t.Fatalf("ServiceShutdown: %v", err)
	}

	got := loadSessionState(quietLog)
	if len(got.Pins) != 1 || got.Pins[0] != want.Pins[0] {
		t.Fatalf("pins = %+v, want %+v", got.Pins, want.Pins)
	}
	if got.DefaultLibrary != want.DefaultLibrary {
		t.Fatalf("defaultLibraryId = %q, want %q", got.DefaultLibrary, want.DefaultLibrary)
	}
	if !got.TranslateLyrics {
		t.Fatal("translateLyrics = false, want true")
	}
}
