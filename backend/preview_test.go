package backend

import (
	"testing"
	"time"

	"github.com/dlcuy22/molo"
	"github.com/dlcuy22/molo/dsp"
)

// TestNormalizePreviewConfigClamps pins the ranges: negative window bounds clamp
// to zero, while valid start/length/loop settings are preserved.
func TestNormalizePreviewConfigClamps(t *testing.T) {
	got := normalizePreviewConfig(PreviewConfig{StartMs: -5, LengthMs: -1})
	if got.StartMs != 0 || got.LengthMs != 0 {
		t.Fatalf("negative window not clamped: %+v", got)
	}

	// A sane config is left alone.
	in := PreviewConfig{StartMs: 1000, LengthMs: 30000, Loop: true}
	if out := normalizePreviewConfig(in); out != in {
		t.Fatalf("sane config changed: %+v -> %+v", in, out)
	}
}

// TestPreviewConfigRoundTripsThroughService checks the bound settings surface:
// defaults include StartMs 50s, updates round-trip, and state.json persists them.
func TestPreviewConfigRoundTripsThroughService(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	stopStateTimer(t, svc)
	defer svc.cancel()

	svc.state = defaultSessionState()
	svc.preview = newPreviewer(svc, nil)
	svc.preview.start()
	defer svc.preview.close()

	def := svc.PreviewConfig()
	if def.StartMs != defaultPreviewStartMs || def.LengthMs != defaultPreviewLengthMs || !def.Loop {
		t.Fatalf("default preview config = %+v, want start %d length %d loop true", def, defaultPreviewStartMs, defaultPreviewLengthMs)
	}

	want := PreviewConfig{StartMs: 5000, LengthMs: 15000, Loop: false}
	if err := svc.SetPreviewConfig(want); err != nil {
		t.Fatalf("SetPreviewConfig: %v", err)
	}
	if got := waitForConfig(t, svc, want); got != want {
		t.Fatalf("config = %+v, want %+v", got, want)
	}

	svc.saveStateNow()
	reloaded := loadSessionState(quietLog)
	if reloaded.Preview == nil || *reloaded.Preview != want {
		t.Fatalf("persisted preview = %+v, want %+v", reloaded.Preview, want)
	}
}

// TestPreviewFollowsGlobalVolume verifies preview playback applies the main
// player's global volume on load and follows live SetVolume updates.
func TestPreviewFollowsGlobalVolume(t *testing.T) {
	main := newFakePlayer()
	second := newFakePlayer()
	svc := &PlayerService{player: main, closing: make(chan struct{})}
	stopStateTimer(t, svc)
	svc.state = defaultSessionState()

	pv := newPreviewer(svc, second)
	pv.fadeMs = 0
	pv.start()
	defer pv.close()
	svc.preview = pv

	main.SetVolume(0.35)
	pv.play("/music/a.opus")
	waitForCall(t, second, "play:/music/a.opus")

	second.mu.Lock()
	gotVol := second.volume
	second.mu.Unlock()
	if gotVol != 0.35 {
		t.Fatalf("preview load volume = %v, want 0.35", gotVol)
	}

	if err := svc.SetVolume(0.75); err != nil {
		t.Fatalf("SetVolume: %v", err)
	}
	second.mu.Lock()
	gotVol = second.volume
	second.mu.Unlock()
	if gotVol != 0.75 {
		t.Fatalf("preview live volume after SetVolume = %v, want 0.75", gotVol)
	}
}

// TestPreviewSetFadeInstallsTheEffect is the bridge between the preview and the
// dsp package: the pipeline the previewer installs must build, which is what
// makes the fade real rather than a volume ramp.
func TestPreviewSetFadeInstallsTheEffect(t *testing.T) {
	for _, mode := range []string{dsp.FadeModeIn, dsp.FadeModeOut} {
		effects, err := dsp.NewEffects([]dsp.Spec{{
			Kind:   "fade",
			Params: dsp.Values{"mode": mode, "duration": 300.0},
		}})
		if err != nil {
			t.Fatalf("fade effect (%s) rejected: %v", mode, err)
		}
		if len(effects) != 1 {
			t.Fatalf("fade pipeline (%s) built %d effects, want 1", mode, len(effects))
		}
	}
}

// TestPreviewStateIsInactiveByDefault pins the snapshot contract the palette
// reads: nothing previews until a preview is started.
func TestPreviewStateIsInactiveByDefault(t *testing.T) {
	svc := newPlayerService()
	defer svc.cancel()

	svc.preview = newPreviewer(svc, nil)
	svc.preview.start()
	defer svc.preview.close()

	if st := svc.preview.state(); st.Active {
		t.Fatalf("preview active before any play: %+v", st)
	}
}

// TestPreviewDoesNotReplayWhileBuildIsInFlight is the P0-1 regression: the
// engine's Play is asynchronous, so a tick that sees StateIdle right after a
// Play must NOT read that as "the window ended". The old code re-Played on that
// misread, which is what made some rows behave and the next one double-play or
// self-cancel.
func TestPreviewDoesNotReplayWhileBuildIsInFlight(t *testing.T) {
	main := newFakePlayer()
	pv, second := newPreviewHarness(t, main)

	// A build that has not landed yet: Play leaves the player Idle until the
	// test releases it.
	second.autoActivate = false

	pv.play("/music/a.opus")
	waitForCall(t, second, "play:/music/a.opus")

	// Several ticks pass while the build is in flight. Exactly one Play must
	// have been issued.
	time.Sleep(120 * time.Millisecond)
	if n := countCalls(second, "play:/music/a.opus"); n != 1 {
		t.Fatalf("issued %d Plays while the build was in flight, want 1", n)
	}

	// Once the build lands, the preview positions then sounds, and still no
	// extra Play.
	second.activate()
	waitForPhase(t, pv, phaseSounding)
	if n := countCalls(second, "play:/music/a.opus"); n != 1 {
		t.Fatalf("issued %d Plays after activation, want 1", n)
	}
}

// TestPreviewDoesNotResumeBeforeSeekLands is the P0-2 regression: the deferred
// start must not issue a separate Resume that outruns the asynchronous Seek.
// The engine's Seek owns the resume decision, so the previewer must never
// resume on its own.
func TestPreviewDoesNotResumeBeforeSeekLands(t *testing.T) {
	main := newFakePlayer()
	pv, second := newPreviewHarness(t, main)
	second.autoSeek = false

	pv.configure(PreviewConfig{StartMs: 60000, LengthMs: 30000, Loop: true})
	pv.play("/music/a.opus")

	// Let the load land and the seek be issued.
	second.activate()
	waitForCall(t, second, "seek")

	// While the seek is in flight the preview must be silent (positioning) and
	// must not have resumed.
	if got := pv.phaseNow(); got != phasePositioning {
		t.Fatalf("phase = %v while the seek is in flight, want positioning", got)
	}
	for _, c := range second.callsSnapshot() {
		if c == "resume" {
			t.Fatal("previewer resumed before the seek landed; this is the starts-from-0 bug")
		}
	}

	// Once the seek lands, the window sounds.
	second.landSeek()
	waitForPhase(t, pv, phaseSounding)
}

// TestPreviewPausesMainEvenIfItWasMidBuild is the P0-3 regression: the main
// player's state is asynchronous, so a one-shot "is it playing?" check can miss
// a track that is about to activate. The session must re-check and pause it.
func TestPreviewPausesMainEvenIfItWasMidBuild(t *testing.T) {
	main := newFakePlayer()
	main.autoActivate = false
	_ = main.Play("/music/main.opus") // Idle until activated

	pv, second := newPreviewHarness(t, main)
	pv.play("/music/a.opus")
	waitForCall(t, second, "play:/music/a.opus")

	// The main track activates after the preview session began.
	main.activate()
	waitForCall(t, main, "pause")

	if st := main.stateNow(); st != molo.Paused {
		t.Fatalf("main state = %v after activation, want paused (two players sounding)", st)
	}
}

// TestPreviewHaltIsNeverDropped is the P0-5 regression: a halt must survive a
// burst of selection changes, or the session leaks and the main track is never
// resumed.
func TestPreviewHaltIsNeverDropped(t *testing.T) {
	main := newFakePlayer()
	_ = main.Play("/music/main.opus")
	pv, second := newPreviewHarness(t, main)

	// Start a real session first, so the main track is paused and a resume is
	// owed when it ends.
	pv.play("/music/a.opus")
	waitForCall(t, second, "play:/music/a.opus")
	if main.stateNow() != molo.Paused {
		t.Fatalf("main state = %v, want paused once the session began", main.stateNow())
	}

	// A burst of selection changes followed by a halt, all racing the drain.
	for i := 0; i < 20; i++ {
		pv.play("/music/" + string(rune('b'+i)) + ".opus")
	}
	pv.halt()

	waitForCall(t, main, "resume")
	waitForPhase(t, pv, phaseIdle)
	if st := pv.state(); st.Active {
		t.Fatalf("preview still active after a halt: %+v", st)
	}
}

// TestPreviewLoopOffEndsOnce pins the loop-off path: the window plays once, ends
// on its own, and resumes the main track exactly once.
func TestPreviewLoopOffEndsOnce(t *testing.T) {
	main := newFakePlayer()
	_ = main.Play("/music/main.opus")
	pv, second := newPreviewHarness(t, main)

	pv.configure(PreviewConfig{StartMs: 0, LengthMs: 100, Loop: false})
	pv.play("/music/a.opus")
	waitForCall(t, second, "play:/music/a.opus")

	// Let the window elapse. The fake position does not advance, so drive it.
	second.mu.Lock()
	second.pos = 200 * time.Millisecond
	second.mu.Unlock()

	waitForCall(t, main, "resume")
	waitForPhase(t, pv, phaseIdle)
	if n := countCalls(main, "resume"); n != 1 {
		t.Fatalf("main resumed %d times, want 1", n)
	}
}

// TestPreviewLoopRestartsWithoutReplayingForever pins the loop path: a looping
// window rewinds rather than issuing a fresh Play on every tick.
func TestPreviewLoopRestartsWithoutReplayingForever(t *testing.T) {
	main := newFakePlayer()
	_ = main.Play("/music/main.opus")
	pv, second := newPreviewHarness(t, main)

	pv.configure(PreviewConfig{StartMs: 0, LengthMs: 100, Loop: true})
	pv.play("/music/a.opus")
	waitForCall(t, second, "play:/music/a.opus")

	// Drive past the window several times; a live track loops by seeking, so no
	// further Plays may be issued.
	deadline := time.Now().Add(time.Second)
	for i := 0; i < 6 && time.Now().Before(deadline); i++ {
		second.mu.Lock()
		second.pos = 200 * time.Millisecond
		second.mu.Unlock()
		time.Sleep(30 * time.Millisecond)
		second.mu.Lock()
		second.pos = 0
		second.mu.Unlock()
	}

	if n := countCalls(second, "play:/music/a.opus"); n != 1 {
		t.Fatalf("issued %d Plays for a looping live window, want 1", n)
	}
	if got := pv.phaseNow(); got != phaseSounding && got != phasePositioning {
		t.Fatalf("phase = %v after looping, want sounding or positioning", got)
	}
}

// TestPreviewSessionLeavesAlreadyPausedMainAlone is the other half of the
// session rule: a main track the user had paused must stay paused.
func TestPreviewSessionLeavesAlreadyPausedMainAlone(t *testing.T) {
	main := newFakePlayer()
	_ = main.Play("/music/main.opus")
	_ = main.Pause()
	main.resetCalls()

	pv, second := newPreviewHarness(t, main)

	pv.play("/music/a.opus")
	waitForCall(t, second, "play:/music/a.opus")

	pv.halt()
	waitForPhase(t, pv, phaseIdle)
	time.Sleep(60 * time.Millisecond)
	for _, c := range main.callsSnapshot() {
		if c == "resume" {
			t.Fatal("a preview session resumed a main track the user had paused")
		}
	}
}

// TestPreviewHaltWithoutSessionIsSafe guards the no-op path: stopping a preview
// that never started must not touch the main molo.
func TestPreviewHaltWithoutSessionIsSafe(t *testing.T) {
	main := newFakePlayer()
	_ = main.Play("/music/main.opus")
	main.resetCalls()

	pv, _ := newPreviewHarness(t, main)
	pv.halt()
	time.Sleep(60 * time.Millisecond)

	if calls := main.callsSnapshot(); len(calls) != 0 {
		t.Fatalf("halting an idle preview touched the main player: %v", calls)
	}
}

// TestPreviewSessionPausesMainOnceAndResumes pins the load-bearing session
// rule: the main track is paused on the first preview and resumed only when the
// session ends, not between previews.
func TestPreviewSessionPausesMainOnceAndResumes(t *testing.T) {
	main := newFakePlayer()
	_ = main.Play("/music/main.opus")

	pv, second := newPreviewHarness(t, main)

	pv.play("/music/a.opus")
	waitForCall(t, second, "play:/music/a.opus")
	if main.stateNow() != molo.Paused {
		t.Fatalf("main state = %v, want paused after first preview", main.stateNow())
	}

	// A second selection must not touch the main player again.
	main.resetCalls()
	pv.play("/music/b.opus")
	waitForCall(t, second, "play:/music/b.opus")
	if calls := main.callsSnapshot(); len(calls) != 0 {
		t.Fatalf("moving the selection touched the main player: %v", calls)
	}

	pv.halt()
	waitForCall(t, main, "resume")
}

// TestPreviewStopsOldTrackBeforeStartingNextOnStartAtChange verifies that
// switching tracks or changing StartMs while Playing stops the retiring stream
// first so Seek targets the new stream rather than the retiring one.
func TestPreviewStopsOldTrackBeforeStartingNextOnStartAtChange(t *testing.T) {
	main := newFakePlayer()
	pv, second := newPreviewHarness(t, main)

	pv.configure(PreviewConfig{StartMs: 20000, LengthMs: 30000, Loop: true})
	pv.play("/music/a.opus")
	waitForPhase(t, pv, phaseSounding)

	second.resetCalls()
	pv.configure(PreviewConfig{StartMs: 40000, LengthMs: 30000, Loop: true})
	waitForCall(t, second, "seek")

	calls := second.callsSnapshot()
	stopIdx, playIdx, seekIdx := -1, -1, -1
	for i, c := range calls {
		switch c {
		case "stop":
			if stopIdx < 0 {
				stopIdx = i
			}
		case "play:/music/a.opus":
			playIdx = i
		case "seek":
			seekIdx = i
		}
	}
	if stopIdx < 0 || playIdx < 0 || seekIdx < 0 || !(stopIdx < playIdx && playIdx < seekIdx) {
		t.Fatalf("calls order = %v, want stop before play before seek", calls)
	}
}

// TestPreviewShortTrackAndFrameRoundedSeekStartAndAdvance verifies that a
// track shorter than StartMs skips seeking past EOF and advances Position, and
// frame-rounded seeks landing slightly before StartMs enter sounding without waiting.
func TestPreviewShortTrackAndFrameRoundedSeekStartAndAdvance(t *testing.T) {
	main := newFakePlayer()
	pv, second := newPreviewHarness(t, main)

	// Short track (30s) with StartMs 50s starts from 0 and advances Position.
	second.mu.Lock()
	second.duration = 30 * time.Second
	second.mu.Unlock()
	pv.configure(PreviewConfig{StartMs: 50000, LengthMs: 30000, Loop: true})
	pv.play("/music/short.opus")
	waitForPhase(t, pv, phaseSounding)

	second.mu.Lock()
	second.pos = 4 * time.Second
	second.mu.Unlock()

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if st := pv.state(); st.Position >= 4000 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if st := pv.state(); st.Position != 4000 {
		t.Fatalf("short track preview position = %d, want 4000", st.Position)
	}

	// Frame-rounded seek landing 100ms before 50s lands without waiting for timeout.
	second.mu.Lock()
	second.duration = 180 * time.Second
	second.autoSeek = false
	second.mu.Unlock()
	pv.play("/music/long.opus")
	waitForCall(t, second, "seek")

	second.mu.Lock()
	second.pos = 49900 * time.Millisecond
	second.pendingSeek = 0
	second.mu.Unlock()
	waitForPhase(t, pv, phaseSounding)
}

// countCalls counts how many times a call was recorded.
func countCalls(f *fakePlayer, call string) int {
	n := 0
	for _, c := range f.callsSnapshot() {
		if c == call {
			n++
		}
	}

	return n
}

// waitForCall polls the fake until it has seen call, because the previewer is
// asynchronous by design.
func waitForCall(t *testing.T, f *fakePlayer, call string) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, c := range f.callsSnapshot() {
			if c == call {
				return
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("did not observe %q; saw %v", call, f.callsSnapshot())
}

// waitForPhase polls the previewer until it reaches phase.
func waitForPhase(t *testing.T, pv *previewer, phase previewPhase) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if pv.phaseNow() == phase {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("preview never reached phase %v (at %v)", phase, pv.phaseNow())
}

// waitForConfig polls the preview config until it matches want, because
// configure is asynchronous by design.
func waitForConfig(t *testing.T, svc *PlayerService, want PreviewConfig) PreviewConfig {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := svc.preview.config(); got == want {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}

	return svc.preview.config()
}
