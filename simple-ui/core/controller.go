package core

import (
	"sync"
	"sync/atomic"
	"time"
)

// Key identifies a logical keyboard action forwarded from a native UI backend.
type Key int

const (
	KeyTogglePause Key = iota
	KeySeekBack
	KeySeekForward
	KeyVolumeUp
	KeyVolumeDown
	KeyNext
	KeyPrev
	KeyRepeat
	KeyShuffle
)

// MatchCharShortcut maps a typed shortcut rune to a playback Key.
func MatchCharShortcut(r rune) (Key, bool) {
	switch r {
	case ' ':
		return KeyTogglePause, true
	case '>', '.', 'n', 'N':
		return KeyNext, true
	case '<', ',':
		return KeyPrev, true
	case 'l', 'L':
		return KeyRepeat, true
	case 's', 'S':
		return KeyShuffle, true
	default:
		return 0, false
	}
}

// Host provides the window-system callbacks needed by Controller.
type Host interface {
	Invalidate()
	SetCapture()
	ReleaseCapture()
	SetPointerCursor(pointer bool)
	Close()
}

// ViewState is an immutable render snapshot produced by Controller.ViewState.
type ViewState struct {
	AppTitle   string
	Snapshot   Snapshot
	Layout     Layout
	Tab        Tab
	Hover      HitTarget
	DragKind   HitKind
	ScrollY    int
	SeekFrac   float64
	DisplayPos int64
	VolFrac    float64
}

// Controller manages shared UI interaction state, pointer drags, keyboard actions,
// and optimistic slider values independently of any window toolkit.
type Controller struct {
	client   *BackendClient
	host     Host
	appTitle string

	mu       sync.Mutex
	snap     Snapshot
	sliders  SliderOverrides
	tab      Tab
	scrollY  int
	lastVol  float64
	hover    HitTarget
	dragKind HitKind
	seekFrac float64
	volFrac  float64
	layout   Layout

	returning atomic.Bool
}

// NewController constructs a UI controller bound to client and host.
func NewController(client *BackendClient, host Host, appTitle string) *Controller {
	if appTitle == "" {
		appTitle = "MoLow"
	}
	return &Controller{
		client:   client,
		host:     host,
		appTitle: appTitle,
		lastVol:  1.0,
	}
}

// ApplySnapshot updates the server snapshot and reconciles active slider overrides.
func (c *Controller) ApplySnapshot(snap Snapshot, now time.Time) {
	c.mu.Lock()
	c.snap = snap
	c.sliders.Reconcile(snap, now)
	if snap.Volume > 0 {
		c.lastVol = snap.Volume
	}
	c.mu.Unlock()
}

// SetLayout updates the active geometry used by hit-testing and wheel clamping.
func (c *Controller) SetLayout(lay Layout) {
	c.mu.Lock()
	c.layout = lay
	if c.scrollY > lay.MaxScroll {
		c.scrollY = lay.MaxScroll
	}
	c.mu.Unlock()
}

// HandleMouseMove updates hover state or advances an active slider drag.
func (c *Controller) HandleMouseMove(x, y int, now time.Time) {
	c.mu.Lock()
	switch c.dragKind {
	case HitSeek:
		c.seekFrac = BarFraction(c.layout.SeekBarRect, x)
		c.mu.Unlock()
		c.host.Invalidate()
		return
	case HitVolume:
		v := BarFraction(c.layout.VolBarRect, x)
		c.volFrac = v
		if v > 0 {
			c.lastVol = v
		}
		c.sliders.SetVolume(v, now)
		c.mu.Unlock()
		if c.client != nil {
			c.client.SendVolume(v)
		}
		c.host.Invalidate()
		return
	}

	ht := HitTest(c.layout, c.tab, len(c.snap.Queue), c.scrollY, x, y)
	changed := ht != c.hover
	c.hover = ht
	pointer := c.isPointerLocked(ht)
	c.mu.Unlock()

	if changed {
		c.host.Invalidate()
	}
	c.host.SetPointerCursor(pointer)
}

// HandleMouseLeave clears hover highlights when the cursor leaves the window.
func (c *Controller) HandleMouseLeave() {
	c.mu.Lock()
	changed := c.hover.Kind != HitNone
	c.hover = HitTarget{}
	c.mu.Unlock()
	if changed {
		c.host.Invalidate()
	}
}

// HandleCaptureChanged aborts an active pointer drag if window capture is lost.
func (c *Controller) HandleCaptureChanged() {
	c.mu.Lock()
	dragging := c.dragKind != HitNone
	c.dragKind = HitNone
	c.mu.Unlock()
	if dragging {
		c.host.Invalidate()
	}
}

// DesiredPointerCursor reports whether the current hover or drag target is clickable.
func (c *Controller) DesiredPointerCursor() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dragKind != HitNone {
		return true
	}
	return c.isPointerLocked(c.hover)
}

func (c *Controller) isPointerLocked(ht HitTarget) bool {
	hasQueue := len(c.snap.Queue) > 0
	return ht.Kind == HitTabPlayer || ht.Kind == HitTabQueue || ht.Kind == HitMainUI ||
		ht.Kind == HitMute || ht.Kind == HitVolume || ht.Kind == HitQueueRow ||
		(hasQueue && (ht.Kind == HitPlay || ht.Kind == HitNext || ht.Kind == HitPrev || ht.Kind == HitShuffle || ht.Kind == HitRepeat)) ||
		(hasQueue && c.snap.Duration > 0 && ht.Kind == HitSeek)
}

// HandleMouseDown triggers tabs, buttons, queue rows, or starts a slider drag.
func (c *Controller) HandleMouseDown(w, h int, scale float64, x, y int, now time.Time) {
	c.mu.Lock()
	snap := c.snap
	_, dispVol := c.sliders.Resolve(snap, now)
	lay := ComputeLayout(w, h, scale, c.tab, len(snap.Queue), c.scrollY)
	c.layout = lay
	ht := HitTest(lay, c.tab, len(snap.Queue), c.scrollY, x, y)
	hasQueue := len(snap.Queue) > 0

	var (
		ctrlReq        *ControlRequest
		volSend        *float64
		needCapture    bool
		needInvalidate bool
		returnToMain   bool
	)

	switch ht.Kind {
	case HitTabPlayer:
		if c.tab != TabPlayer {
			c.tab = TabPlayer
			needInvalidate = true
		}
	case HitTabQueue:
		if c.tab != TabQueue {
			c.tab = TabQueue
			needInvalidate = true
		}
	case HitMainUI:
		returnToMain = c.returning.CompareAndSwap(false, true)
	case HitSeek:
		if hasQueue && snap.Duration > 0 {
			c.dragKind = HitSeek
			c.seekFrac = BarFraction(lay.SeekBarRect, x)
			needCapture = true
			needInvalidate = true
		}
	case HitVolume:
		v := BarFraction(lay.VolBarRect, x)
		c.dragKind = HitVolume
		c.volFrac = v
		if v > 0 {
			c.lastVol = v
		}
		c.sliders.SetVolume(v, now)
		volSend = &v
		needCapture = true
		needInvalidate = true
	case HitPlay:
		if hasQueue {
			ctrlReq = &ControlRequest{Action: "toggle-pause"}
		}
	case HitNext:
		if hasQueue {
			ctrlReq = &ControlRequest{Action: "next"}
		}
	case HitPrev:
		if hasQueue {
			ctrlReq = &ControlRequest{Action: "prev"}
		}
	case HitShuffle:
		if hasQueue {
			ctrlReq = &ControlRequest{Action: "set-shuffle", Shuffled: !snap.Shuffled}
		}
	case HitRepeat:
		if hasQueue {
			ctrlReq = &ControlRequest{Action: "set-repeat", Repeat: NextRepeatMode(snap.Repeat)}
		}
	case HitMute:
		if dispVol > 0 {
			c.lastVol = dispVol
			c.sliders.SetVolume(0, now)
			ctrlReq = &ControlRequest{Action: "set-volume", Volume: 0}
		} else {
			restore := c.lastVol
			if restore <= 0 {
				restore = 1
			}
			c.sliders.SetVolume(restore, now)
			ctrlReq = &ControlRequest{Action: "set-volume", Volume: restore}
		}
		needInvalidate = true
	case HitQueueRow:
		if ht.QueueIdx >= 0 && ht.QueueIdx < len(snap.Queue) {
			ctrlReq = &ControlRequest{Action: "play-index", Index: snap.Queue[ht.QueueIdx].Index}
		}
	}
	c.mu.Unlock()

	if needCapture {
		c.host.SetCapture()
	}
	if returnToMain && c.client != nil {
		c.client.SendControlThen(ControlRequest{Action: "open-main"}, c.host.Close)
	}
	if ctrlReq != nil && c.client != nil {
		c.client.SendControl(*ctrlReq)
	}
	if volSend != nil && c.client != nil {
		c.client.SendVolume(*volSend)
	}
	if needInvalidate {
		c.host.Invalidate()
	}
}

// HandleMouseUp commits the active slider drag and clears pointer capture.
func (c *Controller) HandleMouseUp(x, y int, now time.Time) {
	c.mu.Lock()
	kind := c.dragKind
	if kind == HitNone {
		c.mu.Unlock()
		return
	}
	snap := c.snap
	lay := c.layout
	var (
		seekTarget *int64
		volSend    *float64
	)
	if kind == HitSeek && snap.Duration > 0 {
		frac := BarFraction(lay.SeekBarRect, x)
		target := int64(frac * float64(snap.Duration))
		c.sliders.SetSeek(snap.Path, snap.Position, target, now)
		seekTarget = &target
	} else if kind == HitVolume {
		v := BarFraction(lay.VolBarRect, x)
		c.volFrac = v
		if v > 0 {
			c.lastVol = v
		}
		c.sliders.SetVolume(v, now)
		volSend = &v
	}
	c.dragKind = HitNone
	c.mu.Unlock()

	if seekTarget != nil && c.client != nil {
		c.client.SendControl(ControlRequest{Action: "seek", PositionMs: *seekTarget})
	}
	if volSend != nil && c.client != nil {
		c.client.SendVolume(*volSend)
	}
	c.host.ReleaseCapture()
	c.host.Invalidate()
}

// HandleWheel scrolls the queue list when TabQueue is active.
func (c *Controller) HandleWheel(w, h int, scale float64, deltaNotches float64) {
	c.mu.Lock()
	if c.tab != TabQueue {
		c.mu.Unlock()
		return
	}
	step := ScalePx(96, scale)
	c.scrollY -= int(deltaNotches * float64(step))
	lay := ComputeLayout(w, h, scale, c.tab, len(c.snap.Queue), c.scrollY)
	c.scrollY = min(max(0, c.scrollY), lay.MaxScroll)
	c.layout = lay
	c.mu.Unlock()

	c.host.Invalidate()
}

// HandleKey executes playback, seek, and volume keyboard shortcuts.
func (c *Controller) HandleKey(k Key, now time.Time) {
	c.mu.Lock()
	snap := c.snap
	posMs, vol := c.sliders.Resolve(snap, now)
	hasQueue := len(snap.Queue) > 0

	var (
		ctrlReq        *ControlRequest
		volSend        *float64
		needInvalidate bool
	)
	switch k {
	case KeyTogglePause:
		if hasQueue {
			ctrlReq = &ControlRequest{Action: "toggle-pause"}
		}
	case KeyNext:
		if hasQueue {
			ctrlReq = &ControlRequest{Action: "next"}
		}
	case KeyPrev:
		if hasQueue {
			ctrlReq = &ControlRequest{Action: "prev"}
		}
	case KeyRepeat:
		if hasQueue {
			ctrlReq = &ControlRequest{Action: "set-repeat", Repeat: NextRepeatMode(snap.Repeat)}
		}
	case KeyShuffle:
		if hasQueue {
			ctrlReq = &ControlRequest{Action: "set-shuffle", Shuffled: !snap.Shuffled}
		}
	case KeySeekBack:
		if hasQueue && snap.Duration > 0 {
			target := max(int64(0), posMs-5000)
			c.sliders.SetSeek(snap.Path, snap.Position, target, now)
			ctrlReq = &ControlRequest{Action: "seek", PositionMs: target}
			needInvalidate = true
		}
	case KeySeekForward:
		if hasQueue && snap.Duration > 0 {
			target := min(snap.Duration, posMs+5000)
			c.sliders.SetSeek(snap.Path, snap.Position, target, now)
			ctrlReq = &ControlRequest{Action: "seek", PositionMs: target}
			needInvalidate = true
		}
	case KeyVolumeUp:
		next := Clamp01(vol + 0.05)
		c.lastVol = next
		c.sliders.SetVolume(next, now)
		volSend = &next
		needInvalidate = true
	case KeyVolumeDown:
		next := Clamp01(vol - 0.05)
		if next > 0 {
			c.lastVol = next
		}
		c.sliders.SetVolume(next, now)
		volSend = &next
		needInvalidate = true
	}
	c.mu.Unlock()

	if ctrlReq != nil && c.client != nil {
		c.client.SendControl(*ctrlReq)
	}
	if volSend != nil && c.client != nil {
		c.client.SendVolume(*volSend)
	}
	if needInvalidate {
		c.host.Invalidate()
	}
}

// ViewState computes a consistent layout and render snapshot for a (w, h) surface.
func (c *Controller) ViewState(w, h int, scale float64, now time.Time) ViewState {
	c.mu.Lock()
	defer c.mu.Unlock()

	snap := c.snap
	displayPos, displayVol := c.sliders.Resolve(snap, now)
	lay := ComputeLayout(w, h, scale, c.tab, len(snap.Queue), c.scrollY)
	c.layout = lay
	if c.scrollY > lay.MaxScroll {
		c.scrollY = lay.MaxScroll
	}

	seekVal := 0.0
	if c.dragKind == HitSeek {
		seekVal = c.seekFrac
		if snap.Duration > 0 {
			displayPos = int64(c.seekFrac * float64(snap.Duration))
		}
	} else if snap.Duration > 0 {
		seekVal = Clamp01(float64(displayPos) / float64(snap.Duration))
	}

	volVal := Clamp01(displayVol)
	if c.dragKind == HitVolume {
		volVal = c.volFrac
	}

	return ViewState{
		AppTitle:   c.appTitle,
		Snapshot:   snap,
		Layout:     lay,
		Tab:        c.tab,
		Hover:      c.hover,
		DragKind:   c.dragKind,
		ScrollY:    c.scrollY,
		SeekFrac:   seekVal,
		DisplayPos: displayPos,
		VolFrac:    volVal,
	}
}
