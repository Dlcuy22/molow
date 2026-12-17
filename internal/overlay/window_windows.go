//go:build windows

package overlay

import (
	"fmt"
	"image"
	"log/slog"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	overlayTimerPoll   = 16 // ms; timer resolution is raised to 1 ms while visible
	overlayFrameWindow = 30 * time.Millisecond
)

const overlayClassName = "MoLowOverlayWindow"

// Supported reports whether the overlay window can run on this platform.
func Supported() bool { return true }

// Controller owns the overlay window thread and forwards backend state to it.
type Controller struct {
	onHotkey func()

	mu             sync.Mutex
	ctrlHwnd       uintptr
	done           chan struct{}
	ready          chan error
	started        bool
	modelCmd       bool
	pendingModel   Model
	enabledCmd     bool
	pendingEnabled bool
	coverCmd       bool
	pendingCovers  map[string]image.Image
	latestBands    [Bands]float64
	bandsSet       bool

	// The fields below are touched only by the controller thread.
	overlayHwnd uintptr
	lastPaint   time.Time
	renderer    *gdiRenderer
	model       Model
	enabled     bool
	shown       bool
	dirty       bool
	layout      Layout
	windowX     int
	windowY     int
	windowW     int
	windowH     int
	bands       [Bands]float64
	covers      map[string]*gpImage
	hinst       uintptr
	hotkey      bool
	resolution1 bool
}

var activeController *Controller

// NewController creates a controller that calls onHotkey when the global
// toggle hotkey is pressed. Call Start to create the native window thread.
func NewController(onHotkey func()) *Controller {
	return &Controller{
		onHotkey:      onHotkey,
		pendingCovers: make(map[string]image.Image),
		bands:         idleBands(),
	}
}

// Start creates the controller window and its message loop on a dedicated
// thread. The overlay stays hidden until SetEnabled(true).
func (c *Controller) Start() error {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return nil
	}
	c.started = true
	c.ready = make(chan error, 1)
	c.done = make(chan struct{})
	ready := c.ready
	c.mu.Unlock()

	go c.thread()
	return <-ready
}

// Close destroys the overlay and stops the controller thread.
func (c *Controller) Close() {
	c.mu.Lock()
	hwnd := c.ctrlHwnd
	done := c.done
	c.mu.Unlock()
	if hwnd != 0 {
		pPostMessageW.Call(hwnd, wmClose, 0, 0)
	}
	if done != nil {
		<-done
	}
}

// SetEnabled shows or hides the overlay.
func (c *Controller) SetEnabled(enabled bool) {
	c.mu.Lock()
	c.pendingEnabled = enabled
	c.enabledCmd = true
	hwnd := c.ctrlHwnd
	c.mu.Unlock()
	if hwnd != 0 {
		pPostMessageW.Call(hwnd, wmAppEnabled, 0, 0)
	}
}

// SetModel replaces the track and play-state model shown by the overlay.
func (c *Controller) SetModel(m Model) {
	c.mu.Lock()
	c.pendingModel = m
	c.modelCmd = true
	hwnd := c.ctrlHwnd
	c.mu.Unlock()
	if hwnd != 0 {
		pPostMessageW.Call(hwnd, wmAppModel, 0, 0)
	}
}

// SetBands updates the six visualizer levels without draining a message per frame.
func (c *Controller) SetBands(bands [Bands]float64) {
	c.mu.Lock()
	c.latestBands = bands
	c.bandsSet = true
	c.mu.Unlock()
}

// SetCover supplies decoded artwork for a cover id. A nil image marks the id
// as unavailable so the renderer draws the placeholder.
func (c *Controller) SetCover(id string, img image.Image) {
	if id == "" {
		return
	}
	c.mu.Lock()
	c.pendingCovers[id] = img
	c.coverCmd = true
	hwnd := c.ctrlHwnd
	c.mu.Unlock()
	if hwnd != 0 {
		pPostMessageW.Call(hwnd, wmAppCover, 0, 0)
	}
}

func (c *Controller) thread() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	activeController = c
	c.mu.Lock()
	ready := c.ready
	c.mu.Unlock()

	if err := c.initNative(); err != nil {
		c.cleanupNative()
		activeController = nil
		c.mu.Lock()
		done := c.done
		c.ctrlHwnd = 0
		c.mu.Unlock()
		ready <- err
		close(done)
		return
	}

	hwnd := c.ctrlHwnd
	if r, _, callErr := pRegisterHotKey.Call(hwnd, hotkeyID, modControl|modAlt|modNoRepeat, vkO); r == 0 {
		slog.Warn("overlay: hotkey Ctrl+Alt+O unavailable", "error", callErr)
	} else {
		c.hotkey = true
	}
	ready <- nil

	// Commands that arrived before the window existed still need handling.
	c.mu.Lock()
	hasModel := c.modelCmd
	hasEnabled := c.enabledCmd
	c.mu.Unlock()
	if hasModel {
		pPostMessageW.Call(hwnd, wmAppModel, 0, 0)
	}
	if hasEnabled {
		pPostMessageW.Call(hwnd, wmAppEnabled, 0, 0)
	}

	var msg winMsg
	for {
		ret, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}

	c.cleanupNative()
	activeController = nil
	c.mu.Lock()
	done := c.done
	c.ctrlHwnd = 0
	c.mu.Unlock()
	close(done)
}

func (c *Controller) initNative() error {
	hinst, _, _ := pGetModuleHandleW.Call(0)
	c.hinst = hinst
	c.covers = make(map[string]*gpImage)

	clsName, _ := syscall.UTF16PtrFromString(overlayClassName)
	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(overlayWinProc),
		hInstance:     hinst,
		lpszClassName: clsName,
	}
	atom, _, callErr := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		// A second controller in the same process reuses the registered class.
		const errClassAlreadyExists = syscall.Errno(1410)
		if errno, ok := callErr.(syscall.Errno); !ok || errno != errClassAlreadyExists {
			return fmt.Errorf("RegisterClassExW: %w", callErr)
		}
	}

	title, _ := syscall.UTF16PtrFromString("MoLow Overlay Controller")
	ctrlHwnd, _, err := pCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(title)),
		uintptr(wsPopup),
		0, 0, 0, 0,
		0, 0, hinst, 0,
	)
	if ctrlHwnd == 0 {
		return fmt.Errorf("CreateWindowExW controller: %w", err)
	}
	c.mu.Lock()
	c.ctrlHwnd = ctrlHwnd
	c.mu.Unlock()

	r, rerr := newGDIRenderer()
	if rerr != nil {
		return rerr
	}
	c.renderer = r
	return nil
}

func (c *Controller) beginTimerResolution() {
	if c.resolution1 {
		return
	}
	if r, _, _ := pTimeBeginPeriod.Call(1); r == 0 {
		c.resolution1 = true
	}
}

func (c *Controller) endTimerResolution() {
	if !c.resolution1 {
		return
	}
	pTimeEndPeriod.Call(1)
	c.resolution1 = false
}

func (c *Controller) cleanupNative() {
	c.endTimerResolution()
	hwnd := c.ctrlHwnd
	if hwnd != 0 {
		pKillTimer.Call(hwnd, timerAnim)
		pKillTimer.Call(hwnd, timerPlace)
	}
	c.destroyOverlayWindow()
	for id, img := range c.covers {
		img.close()
		delete(c.covers, id)
	}
	if c.renderer != nil {
		c.renderer.close()
		c.renderer = nil
	}
	if hwnd != 0 {
		if c.hotkey {
			pUnregisterHotKey.Call(hwnd, hotkeyID)
			c.hotkey = false
		}
		pDestroyWindow.Call(hwnd)
	}
}

func (c *Controller) createOverlayWindow() error {
	clsName, _ := syscall.UTF16PtrFromString(overlayClassName)
	title, _ := syscall.UTF16PtrFromString("MoLow Overlay")
	ex := uintptr(wsExLayered | wsExTransparent | wsExTopmost | wsExToolWindow | wsExNoActivate)
	hwnd, _, err := pCreateWindowExW.Call(
		ex,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(title)),
		uintptr(wsPopup),
		0, 0, 1, 1,
		0, 0, c.hinst, 0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW overlay: %w", err)
	}
	c.overlayHwnd = hwnd
	c.shown = false
	c.windowX, c.windowY, c.windowW, c.windowH = 0, 0, 0, 0
	c.layout = Layout{}
	c.dirty = true
	return nil
}

func (c *Controller) destroyOverlayWindow() {
	if c.overlayHwnd != 0 {
		pDestroyWindow.Call(c.overlayHwnd)
		c.overlayHwnd = 0
	}
	c.shown = false
	c.layout = Layout{}
	c.windowW, c.windowH = 0, 0
}

func (c *Controller) handleEnabledMsg() {
	c.mu.Lock()
	if !c.enabledCmd {
		c.mu.Unlock()
		return
	}
	enabled := c.pendingEnabled
	c.enabledCmd = false
	c.mu.Unlock()

	if enabled == c.enabled && (c.overlayHwnd != 0) == enabled {
		return
	}
	c.enabled = enabled
	if enabled {
		if c.overlayHwnd == 0 {
			if err := c.createOverlayWindow(); err != nil {
				slog.Warn("overlay: window creation failed", "error", err)
				c.enabled = false
				return
			}
		}
		// SetTimer quantizes to the system tick (15.6 ms) unless the timer
		// resolution is raised, which turned a 33 ms frame timer into an
		// irregular 20-30 fps tick. Request 1 ms resolution while visible, poll
		// fast enough to catch each source frame, and cap paints at 30 fps.
		c.beginTimerResolution()
		pSetTimer.Call(c.ctrlHwnd, timerAnim, overlayTimerPoll, 0)
		pSetTimer.Call(c.ctrlHwnd, timerPlace, 500, 0)
		c.dirty = true
	} else {
		pKillTimer.Call(c.ctrlHwnd, timerAnim)
		pKillTimer.Call(c.ctrlHwnd, timerPlace)
		c.endTimerResolution()
		c.destroyOverlayWindow()
	}
}

func (c *Controller) handleModelMsg() {
	c.mu.Lock()
	if !c.modelCmd {
		c.mu.Unlock()
		return
	}
	m := c.pendingModel
	c.modelCmd = false
	c.mu.Unlock()

	c.model = m
	c.pruneCovers()
	c.dirty = true
}

func (c *Controller) handleCoverMsg() {
	c.mu.Lock()
	if !c.coverCmd {
		c.mu.Unlock()
		return
	}
	updates := make(map[string]image.Image, len(c.pendingCovers))
	for id, img := range c.pendingCovers {
		updates[id] = img
		delete(c.pendingCovers, id)
	}
	c.coverCmd = false
	c.mu.Unlock()

	changed := false
	for id, img := range updates {
		if old, ok := c.covers[id]; ok {
			old.close()
			delete(c.covers, id)
		}
		if img == nil {
			continue
		}
		if gi := newGPImage(img); gi != nil {
			c.covers[id] = gi
			changed = true
		}
	}
	if changed {
		c.dirty = true
	}
}

func (c *Controller) pruneCovers() {
	keep := make(map[string]struct{}, 2)
	if c.model.Current.CoverID != "" {
		keep[c.model.Current.CoverID] = struct{}{}
	}
	if c.model.HasNext && c.model.Next.CoverID != "" {
		keep[c.model.Next.CoverID] = struct{}{}
	}
	for id, img := range c.covers {
		if _, ok := keep[id]; ok {
			continue
		}
		img.close()
		delete(c.covers, id)
	}
}

func (c *Controller) coverFor(id string) Image {
	if id == "" {
		return nil
	}
	img, ok := c.covers[id]
	if !ok || img == nil || img.bmp == 0 {
		return nil
	}
	return img
}

func (c *Controller) monitorGeometry() (winRect, float64) {
	fg, _, _ := pGetForegroundWindow.Call()
	var hmon uintptr
	if fg != 0 {
		hmon, _, _ = pMonitorFromWindow.Call(fg, monitorDefaultToNearest)
	} else {
		hmon, _, _ = pMonitorFromPoint.Call(0, monitorDefaultToPrimary)
	}

	rc := winRect{}
	var mi monitorInfo
	mi.cbSize = uint32(unsafe.Sizeof(monitorInfo{}))
	if hmon != 0 {
		if ok, _, _ := pGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
			rc = mi.rcMonitor
		}
	}
	if rc.R <= rc.L || rc.B <= rc.T {
		sw, _, _ := pGetSystemMetrics.Call(smCxScreen)
		sh, _, _ := pGetSystemMetrics.Call(smCyScreen)
		rc = winRect{L: 0, T: 0, R: int32(sw), B: int32(sh)}
	}

	dpi := uintptr(96)
	if hmon != 0 {
		var dx, dy uint32
		if hr, _, _ := pGetDpiForMonitor.Call(hmon, mdtEffectiveDPI, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); hr == 0 && dx > 0 {
			dpi = uintptr(dx)
		} else if fg != 0 {
			if d, _, _ := pGetDpiForWindow.Call(fg); d > 0 {
				dpi = d
			}
		}
	}
	return rc, float64(dpi) / 96.0
}

func (c *Controller) updatePlacement() {
	rc, scale := c.monitorGeometry()
	nextHasNext := c.model.HasNext
	l := ComputeLayout(nextHasNext, scale)

	layoutChanged := l.Width != c.layout.Width || l.Height != c.layout.Height || l.Scale != c.layout.Scale
	if layoutChanged {
		c.layout = l
		c.dirty = true
	}

	margin := ScreenMargin(scale)
	x := int(rc.R) - margin - l.Width
	y := int(rc.T) + margin
	if x != c.windowX || y != c.windowY || l.Width != c.windowW || l.Height != c.windowH {
		c.windowX, c.windowY = x, y
		c.windowW, c.windowH = l.Width, l.Height
		pSetWindowPos.Call(
			c.overlayHwnd,
			hwndTopmost,
			uintptr(x), uintptr(y), uintptr(l.Width), uintptr(l.Height),
			swpNoActivate,
		)
	}
}

func (c *Controller) onAnimTimer() {
	if c.overlayHwnd == 0 {
		return
	}
	if !c.model.HasContent() {
		if c.shown {
			pShowWindow.Call(c.overlayHwnd, swHide)
			c.shown = false
		}
		return
	}

	c.updatePlacement()

	c.mu.Lock()
	hasBands := c.bandsSet
	latest := c.latestBands
	c.mu.Unlock()

	// The spectrum runner already applies the visualizer's attack and release.
	// The overlay shows each frame directly, with the same idle floor as the
	// queue CoverBars; extra smoothing here stacked a second lag on top.
	next := idleBands()
	if c.model.Playing && hasBands {
		next = latest
	}
	bandsMoved := next != c.bands
	c.bands = next
	if bandsMoved {
		c.dirty = true
	}
	if !c.dirty && c.shown {
		return
	}
	if c.shown && !c.lastPaint.IsZero() && time.Since(c.lastPaint) < overlayFrameWindow {
		return
	}

	m := c.model
	m.Bands = c.bands
	covers := Covers{
		Current: c.coverFor(c.model.Current.CoverID),
		Next:    c.coverFor(c.model.Next.CoverID),
	}
	if err := c.renderer.draw(m, c.layout, covers); err != nil {
		slog.Warn("overlay: draw failed", "error", err)
		c.dirty = false
		return
	}
	c.renderer.present(c.overlayHwnd)
	if !c.shown {
		pShowWindow.Call(c.overlayHwnd, swShowNoActivate)
		c.shown = true
	}
	c.lastPaint = time.Now()
	c.dirty = false
}

func (c *Controller) onPlaceTimer() {
	if c.overlayHwnd == 0 || !c.enabled || !c.model.HasContent() {
		return
	}
	pSetWindowPos.Call(
		c.overlayHwnd,
		hwndTopmost,
		uintptr(c.windowX), uintptr(c.windowY), uintptr(c.windowW), uintptr(c.windowH),
		swpNoActivate,
	)
}

func overlayWinProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	c := activeController
	if c == nil {
		ret, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret
	}

	if hwnd != c.ctrlHwnd {
		switch msg {
		case wmNCHitTest:
			return htTransparent
		case wmMouseActivate:
			return maNoActivate
		case wmEraseBkgnd:
			return 1
		case wmPaint:
			var ps paintStruct
			pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			return 0
		case wmDestroy:
			if c.overlayHwnd == hwnd {
				c.overlayHwnd = 0
			}
			return 0
		}
		ret, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret
	}

	switch msg {
	case wmAppModel:
		c.handleModelMsg()
		return 0
	case wmAppCover:
		c.handleCoverMsg()
		return 0
	case wmAppEnabled:
		c.handleEnabledMsg()
		return 0
	case wmTimer:
		switch wParam {
		case timerAnim:
			c.onAnimTimer()
		case timerPlace:
			c.onPlaceTimer()
		}
		return 0
	case wmHotkey:
		if wParam == hotkeyID && c.onHotkey != nil {
			go c.onHotkey()
		}
		return 0
	case wmDisplayChange, wmSettingChange:
		c.dirty = true
		return 0
	case wmClose:
		pPostQuitMessage.Call(0)
		return 0
	}

	ret, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}
