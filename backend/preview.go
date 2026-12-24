package backend

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/dlcuy22/molo"
	"github.com/dlcuy22/molo/dsp"
)

// Preview defaults: 50s start offset, 30s window, instant track switches.
const (
	defaultPreviewStartMs  = 50000
	defaultPreviewLengthMs = 30000
	defaultPreviewFadeMs   = 0
	previewTick            = 20 * time.Millisecond
	// previewLoadTimeout bounds how long a Play may take to produce a live
	// track before the preview gives up. The engine builds a track on a worker,
	// so "not playing yet" is normal for a moment; a build that never lands is
	// not.
	previewLoadTimeout = 15 * time.Second
	// previewSeekTimeout bounds how long a window start may take to land. The
	// pure-Go decoder's seek cost is proportional to its target, and remote YTM
	// previews wait for the seekable upgrade download, so give slow targets
	// time to land rather than starting from zero prematurely.
	previewSeekTimeout = 15 * time.Second
)

// PreviewConfig is the preview window. StartMs and LengthMs are milliseconds
// from the start of the track; a LengthMs of 0 means "to the end". Loop
// repeats the window until the selection changes.
type PreviewConfig struct {
	StartMs  int64 `json:"startMs"`
	LengthMs int64 `json:"lengthMs"`
	Loop     bool  `json:"loop"`
}

func defaultPreviewConfig() PreviewConfig {
	return PreviewConfig{
		StartMs:  defaultPreviewStartMs,
		LengthMs: defaultPreviewLengthMs,
		Loop:     true,
	}
}

// PreviewState is the preview's contribution to the snapshot: which row is
// sounding, how far into the window, and whether it loops. Active is false
// when no preview is running, which is the signal to draw nothing.
type PreviewState struct {
	Active   bool   `json:"active"`
	Path     string `json:"path"`
	Position int64  `json:"position"`
	Duration int64  `json:"duration"`
	Loop     bool   `json:"loop"`
}

// normalizePreviewConfig clamps a config into the non-negative bounds the UI
// and player expect, so a malformed value cannot wedge the session.
func normalizePreviewConfig(c PreviewConfig) PreviewConfig {
	if c.StartMs < 0 {
		c.StartMs = 0
	}
	if c.LengthMs < 0 {
		c.LengthMs = 0
	}

	return c
}

// previewPhase is the previewer's state machine. It exists because the engine's
// commands are asynchronous: Play does not mean "playing", and Seek does not
// mean "at the target" until a worker lands it. Every phase is a thing we are
// waiting for, checked on the tick.
type previewPhase uint8

const (
	phaseIdle previewPhase = iota
	phaseStopping
	phaseLoading
	phasePositioning
	phaseSounding
	phaseFading
)

// previewAction is what to do once a fade-out completes: load a new window, or
// end the preview. Both empty means settle to idle.
type previewAction struct {
	play string
	stop bool
}

// previewer plays a short window of the highlighted palette row on a second
// player, so the main track can stay loaded and paused underneath and resume
// instantly. One goroutine owns the second player and drives the window, the
// loop and the fades on a tick.
//
// The fade is a real dsp effect in the second player's chain, not a volume
// ramp: the master gain applies once per ~100 ms buffer, which would click
// rather than fade. During positioning the same effect is installed with a
// zero-length fade-out, which holds the output at silence while the engine's
// asynchronous seek lands; that is what stops the head of a track from being
// heard before a non-zero start-at takes effect.
type previewer struct {
	svc    *PlayerService
	player molo.Player

	wake    chan struct{}
	closing chan struct{}
	done    chan struct{}

	// mu guards everything a caller thread can touch: the config, the
	// UI-facing state, and the newest unprocessed intent. halt wins over a
	// pending play, so a stop is never lost to a queued selection change.
	mu          sync.Mutex
	cfg         PreviewConfig
	fadeMs      int64
	active      bool
	path        string
	pos         int64
	dur         int64
	pendingPlay *string
	pendingHalt bool

	// The fields below are owned by the preview goroutine, so they need no
	// lock. sessionOn is true while a preview session holds the main track
	// paused; resumeMain records whether the main track was found playing and
	// paused by us, so one the user had already paused is left paused.
	sessionOn  bool
	resumeMain bool

	phase         atomic.Uint32
	pendingLoad   string
	stopDeadline  time.Time
	playIssuedAt  time.Time
	windowStartMs int64
	seekTarget    int64
	seekDeadline  time.Time
	fadeDeadline  time.Time
	pending       previewAction
}

func (p *previewer) phaseNow() previewPhase {
	return previewPhase(p.phase.Load())
}

func (p *previewer) setPhase(ph previewPhase) {
	p.phase.Store(uint32(ph))
}

func newPreviewer(svc *PlayerService, p molo.Player) *previewer {
	return &previewer{
		svc:     svc,
		player:  p,
		wake:    make(chan struct{}, 1),
		closing: make(chan struct{}),
		done:    make(chan struct{}),
		cfg:     defaultPreviewConfig(),
		fadeMs:  defaultPreviewFadeMs,
	}
}

func (p *previewer) start() {
	go p.run()
}

// close stops the goroutine and releases the second molo. It is idempotent
// from the caller's side because ServiceShutdown runs once.
func (p *previewer) close() {
	close(p.closing)
	<-p.done
	if p.player != nil {
		_ = p.player.Close()
	}
}

// play starts, or replaces, the preview of path. It is non-blocking.
func (p *previewer) play(path string) {
	p.mu.Lock()
	p.pendingPlay = &path
	p.pendingHalt = false
	p.mu.Unlock()
	p.signal()
}

// halt ends the preview and resumes the main track if this session paused it.
func (p *previewer) halt() {
	p.mu.Lock()
	p.pendingPlay = nil
	p.pendingHalt = true
	p.mu.Unlock()
	p.signal()
}

// setVolume tracks the main player's global volume on the preview player.
func (p *previewer) setVolume(v float64) {
	if p.player != nil {
		p.player.SetVolume(clamp01(v))
	}
}

func (p *previewer) targetVolume() float64 {
	if p.svc != nil && p.svc.player != nil {
		return clamp01(p.svc.player.Snapshot().Volume)
	}

	return 1
}

// configure replaces the preview settings. A Start-at change re-arms the
// current selection, because the window it names has moved.
func (p *previewer) configure(cfg PreviewConfig) {
	cfg = normalizePreviewConfig(cfg)

	p.mu.Lock()
	startChanged := cfg.StartMs != p.cfg.StartMs
	p.cfg = cfg
	path := p.path
	active := p.active
	p.mu.Unlock()

	if startChanged && active && path != "" {
		p.play(path)
	}
}

// config reports the preview settings in force.
func (p *previewer) config() PreviewConfig {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.cfg
}

// state reports the preview's UI-facing state.
func (p *previewer) state() PreviewState {
	p.mu.Lock()
	defer p.mu.Unlock()

	return PreviewState{
		Active:   p.active,
		Path:     p.path,
		Position: p.pos,
		Duration: p.dur,
		Loop:     p.cfg.Loop,
	}
}

// signal wakes the goroutine without blocking. A pending wake is as good as a
// new one because the goroutine drains the whole intent on wake.
func (p *previewer) signal() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *previewer) run() {
	defer close(p.done)

	ticker := time.NewTicker(previewTick)
	defer ticker.Stop()

	for {
		select {
		case <-p.closing:
			p.shutdown()

			return
		case <-p.wake:
			p.drain()
		case <-ticker.C:
			p.tick()
		}
	}
}

// drain applies the newest unprocessed intent. A halt always wins, so a stop
// can never be lost to a burst of selection changes.
func (p *previewer) drain() {
	p.mu.Lock()
	halt := p.pendingHalt
	var play *string
	if !halt {
		play = p.pendingPlay
	}
	p.pendingHalt = false
	p.pendingPlay = nil
	p.mu.Unlock()

	switch {
	case halt:
		p.requestStop()
	case play != nil:
		p.requestPlay(*play)
	}
}

func (p *previewer) tick() {
	// A fade-out in progress completes on its own deadline, then the queued
	// action runs. The ticker, not a sleep, drives it, so the goroutine stays
	// responsive while a long fade plays out.
	if p.phaseNow() == phaseFading {
		if time.Now().Before(p.fadeDeadline) {
			return
		}
		p.finishFade()

		return
	}

	// While a session holds the main track, keep it from sounding. This is a
	// re-check, not a one-shot: the main player may have been mid-build when
	// the session began and only reached Playing afterwards.
	p.ensureMainPaused()

	if p.phaseNow() == phaseIdle || p.player == nil {
		return
	}

	snap := p.player.Snapshot()

	switch p.phaseNow() {
	case phaseStopping:
		if snap.State == molo.Idle || snap.State == molo.Stopped || !time.Now().Before(p.stopDeadline) {
			p.startPlay(p.pendingLoad)
		}
	case phaseLoading:
		switch snap.State {
		case molo.Playing, molo.Paused:
			p.toPositioning(snap.Duration)
		case molo.Stopped, molo.Idle:
			if time.Since(p.playIssuedAt) > previewLoadTimeout {
				p.abort()
			}
		}
	case phasePositioning:
		if snap.State != molo.Playing && snap.State != molo.Paused {
			if time.Since(p.playIssuedAt) > previewLoadTimeout {
				p.abort()
			}

			return
		}
		if p.seekTarget > 0 {
			target := time.Duration(p.seekTarget) * time.Millisecond
			tol := 250 * time.Millisecond
			if target < tol {
				tol = target
			}
			landed := snap.Position >= target-tol
			if !landed {
				if time.Now().Before(p.seekDeadline) {
					return
				}
				// If a seek never landed before the timeout, measure progress
				// from the actual position instead of freezing the bar at 0.
				p.windowStartMs = snap.Position.Milliseconds()
			}
			p.seekTarget = 0
		}
		p.toSounding()
	case phaseSounding:
		if snap.State == molo.Stopped || snap.State == molo.Idle {
			p.windowExhausted()

			return
		}
		p.publishPosition(snap.Position)
		cfg := p.config()
		if cfg.LengthMs > 0 && snap.Position >= time.Duration(p.windowStartMs+cfg.LengthMs)*time.Millisecond {
			p.windowExhausted()
		}
	}
}

// requestPlay begins the session and loads the window. When fade is configured,
// a sounding or already-fading preview fades out first; with zero fade, the new
// track loads immediately.
func (p *previewer) requestPlay(path string) {
	p.beginSession()
	if p.fadeMs > 0 {
		switch p.phaseNow() {
		case phaseSounding, phaseFading:
			p.startFade(previewAction{play: path})
			return
		}
	}
	p.load(path)
}

func (p *previewer) stopAndSettle() {
	if p.player != nil {
		_ = p.player.Stop()
	}
	p.settle()
	p.endSession()
}

// requestStop ends the preview, fading a sounding window out first when enabled.
func (p *previewer) requestStop() {
	switch p.phaseNow() {
	case phaseIdle:
		p.endSession()
	case phaseSounding:
		if p.fadeMs > 0 {
			p.startFade(previewAction{stop: true})
			return
		}
		p.pending = previewAction{}
		p.stopAndSettle()
	default:
		// Loading, positioning or already fading: stop the second player now.
		p.pending = previewAction{}
		p.stopAndSettle()
	}
}

// beginSession pauses the main track and arms the per-tick re-check that keeps
// it paused, because the main player's state can change asynchronously.
func (p *previewer) beginSession() {
	if p.sessionOn {
		return
	}
	p.sessionOn = true
	p.ensureMainPaused()
}

// ensureMainPaused pauses the main player whenever it is found playing during a
// session, and remembers that the session paused it so it can be resumed. A
// main track the user had already paused is never resumed.
func (p *previewer) ensureMainPaused() {
	if !p.sessionOn || p.svc == nil || p.svc.player == nil {
		return
	}
	if p.svc.player.Snapshot().State == molo.Playing {
		_ = p.svc.player.Pause()
		p.resumeMain = true
	}
}

// endSession resumes the main track if the session paused it.
func (p *previewer) endSession() {
	if !p.sessionOn {
		return
	}
	if p.resumeMain && p.svc != nil && p.svc.player != nil {
		_ = p.svc.player.Resume()
	}
	p.sessionOn = false
	p.resumeMain = false
}

// load stops any currently active stream cleanly before starting path so the
// asynchronous Play is never mistaken for the previous track still Playing.
func (p *previewer) load(path string) {
	if p.player == nil {
		return
	}
	cfg := p.config()

	p.seekTarget = 0
	p.pending = previewAction{}

	// The gate is the fade effect, not the master gain: a zero-length fade-out
	// holds the output at silence and is swapped for a fade-in once the window
	// is positioned. Using the gain would click when it is raised.
	p.setFade(dsp.FadeModeOut, 0)

	p.mu.Lock()
	p.active = true
	p.path = path
	p.pos = 0
	p.dur = cfg.LengthMs
	p.mu.Unlock()
	if p.svc != nil {
		p.svc.emitPreviewSnapshot()
	}

	snap := p.player.Snapshot()
	if snap.State == molo.Playing || snap.State == molo.Paused {
		p.pendingLoad = path
		p.stopDeadline = time.Now().Add(time.Second)
		p.setPhase(phaseStopping)
		_ = p.player.Stop()

		return
	}

	p.startPlay(path)
}

func (p *previewer) startPlay(path string) {
	if p.player == nil || path == "" {
		return
	}
	p.pendingLoad = ""
	p.setPhase(phaseLoading)
	p.playIssuedAt = time.Now()
	p.player.SetVolume(p.targetVolume())
	_ = p.player.Play(path)
}

// toPositioning seeks to the window start while the gate holds silence. A
// zero start (or one past the track's duration) goes straight to sounding.
func (p *previewer) toPositioning(dur time.Duration) {
	cfg := p.config()
	targetMs := cfg.StartMs
	if dur > 0 && targetMs >= dur.Milliseconds() {
		targetMs = 0
	}
	p.setPhase(phasePositioning)
	p.windowStartMs = targetMs
	p.seekTarget = targetMs
	p.seekDeadline = time.Now().Add(previewSeekTimeout)
	if targetMs > 0 {
		_ = p.player.Seek(time.Duration(targetMs) * time.Millisecond)
	}
}

// toSounding opens the gate with a fade-in, so the window breathes in at its
// start rather than beginning mid-air.
func (p *previewer) toSounding() {
	p.setPhase(phaseSounding)
	p.setFade(dsp.FadeModeIn, p.fadeMs)
}

// windowExhausted loops the window back to its start, or ends the preview and
// resumes the main track when looping is off.
func (p *previewer) windowExhausted() {
	cfg := p.config()
	if !cfg.Loop {
		p.requestStop()

		return
	}
	if p.player == nil {
		return
	}

	// Gate closed, then rewind and fade in again. The rewind is a seek when the
	// track is still live; a track that ended is replayed from the top, still
	// gated.
	p.setFade(dsp.FadeModeOut, 0)
	p.playIssuedAt = time.Now()
	p.seekTarget = p.windowStartMs
	p.seekDeadline = time.Now().Add(previewSeekTimeout)

	if snap := p.player.Snapshot(); snap.State == molo.Playing || snap.State == molo.Paused {
		p.setPhase(phasePositioning)
		_ = p.player.Seek(time.Duration(p.windowStartMs) * time.Millisecond)
	} else {
		p.mu.Lock()
		path := p.path
		p.mu.Unlock()
		if path == "" {
			p.settle()

			return
		}
		p.setPhase(phaseLoading)
		_ = p.player.Play(path)
	}

	p.mu.Lock()
	p.pos = 0
	p.mu.Unlock()
}

// startFade begins an audible fade-out toward the queued action. A fade already
// in flight keeps its ramp and only swaps the action, so a rapid burst does not
// re-arm the ramp from unity and click.
func (p *previewer) startFade(action previewAction) {
	p.pending = action
	if p.phaseNow() == phaseFading {
		return
	}
	if p.player == nil {
		p.finishFade()

		return
	}
	if p.fadeMs <= 0 {
		p.finishFade()

		return
	}
	p.setFade(dsp.FadeModeOut, p.fadeMs)
	p.fadeDeadline = time.Now().Add(time.Duration(p.fadeMs) * time.Millisecond)
	p.setPhase(phaseFading)
}

// finishFade stops the second player and runs the queued action.
func (p *previewer) finishFade() {
	if p.player != nil {
		_ = p.player.Stop()
	}
	action := p.pending
	p.pending = previewAction{}

	switch {
	case action.stop:
		p.settle()
		p.endSession()
	case action.play != "":
		p.load(action.play)
	default:
		p.settle()
	}
}

// abort gives up on a load that never produced a live track.
func (p *previewer) abort() {
	p.stopAndSettle()
}

// settle returns the state machine to idle without touching the main track.
func (p *previewer) settle() {
	p.setPhase(phaseIdle)
	p.pendingLoad = ""
	p.windowStartMs = 0
	p.seekTarget = 0

	p.mu.Lock()
	p.active = false
	p.path = ""
	p.pos = 0
	p.mu.Unlock()
	if p.svc != nil {
		p.svc.emitPreviewSnapshot()
	}
}

// shutdown stops everything for process teardown and resumes the main track if paused.
func (p *previewer) shutdown() {
	p.stopAndSettle()
}

// setFade installs a single fade stage in the second player's chain with an
// explicit duration. The effect is built fresh, so a fade-in always starts from
// silence and a zero-length fade-out holds the output silent.
func (p *previewer) setFade(mode string, durationMs int64) {
	if p.player == nil {
		return
	}
	_ = p.player.ApplyPipeline(dsp.Pipeline{Post: []dsp.Spec{{
		Kind:   "fade",
		Params: dsp.Values{"mode": mode, "duration": float64(durationMs)},
	}}})
}

// publishPosition mirrors the sounding position into the UI state, relative to
// the window start so the palette can draw a 0..Length progress bar.
func (p *previewer) publishPosition(abs time.Duration) {
	cfg := p.config()
	pos := abs.Milliseconds() - p.windowStartMs
	if pos < 0 {
		pos = 0
	}

	p.mu.Lock()
	p.pos = pos
	p.dur = cfg.LengthMs
	p.mu.Unlock()
}
