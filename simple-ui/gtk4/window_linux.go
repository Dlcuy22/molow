//go:build linux

package gtk4

import (
	"context"
	"image"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dlcuy22/molow-simple/core"
	"github.com/dlcuy22/molow-simple/ui"
	"github.com/ebitengine/purego"
)

const (
	appID              = "com.dlcuy22.molow"
	surfaceScrollPx    = 48.0
	gtkScrollUnitWheel = 0
)

// Options specifies window geometry and title for the GTK4 runner.
type Options struct {
	Title     string
	Width     int
	Height    int
	MinWidth  int
	MinHeight int
}

// Runner executes the native GTK4 + Cairo Simple UI window event loop.
type Runner struct {
	opts   Options
	client *core.BackendClient
	ctrl   *core.Controller
	theme  ui.Theme

	libs          *gtkLibs
	app           uintptr
	window        uintptr
	area          uintptr
	layout        uintptr
	cursorDefault uintptr
	cursorPointer uintptr
	pointerActive bool
	fonts         fontSet
	fontCleanup   func()

	width  int
	height int

	coverID  string
	coverImg *coverImage

	lastPressedCode uint32

	mu              sync.Mutex
	pendingState    bool
	pendingCoverID  string
	pendingCoverImg image.Image
	pendingCoverSet bool
	pendingFocus    bool
	pendingClose    bool
	wakeupQueued    atomic.Bool

	cancel context.CancelFunc
}

var (
	activeRunner *Runner
	cbOnce       sync.Once
	cbActivate   uintptr
	cbDraw       uintptr
	cbMotion     uintptr
	cbLeave      uintptr
	cbPressed    uintptr
	cbReleased   uintptr
	cbCancel     uintptr
	cbScroll     uintptr
	cbKeyPress   uintptr
	cbKeyRelease uintptr
	cbCloseReq   uintptr
	cbWakeup     uintptr
)

func initCallbacks() {
	cbOnce.Do(func() {
		cbActivate = purego.NewCallback(onActivate)
		cbDraw = purego.NewCallback(onDraw)
		cbMotion = purego.NewCallback(onMotion)
		cbLeave = purego.NewCallback(onLeave)
		cbPressed = purego.NewCallback(onPressed)
		cbReleased = purego.NewCallback(onReleased)
		cbCancel = purego.NewCallback(onCancel)
		cbScroll = purego.NewCallback(onScroll)
		cbKeyPress = purego.NewCallback(onKeyPressed)
		cbKeyRelease = purego.NewCallback(onKeyReleased)
		cbCloseReq = purego.NewCallback(onCloseRequest)
		cbWakeup = purego.NewCallback(onWakeup)
	})
}

// New constructs a GTK4 Runner backed by client and configured by opts.
func New(opts Options, client *core.BackendClient) *Runner {
	r := &Runner{
		opts:   opts,
		client: client,
		theme:  ui.DefaultTheme(),
		width:  opts.Width,
		height: opts.Height,
	}
	r.ctrl = core.NewController(client, r, opts.Title)
	return r
}

// Run creates the GTK4 application window and runs the GLib main loop until exit.
func (r *Runner) Run() error {
	// GTK4 widgets and GLib state belong to the main loop thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Set before Dlopen/init so GTK4 skips loading Vulkan or GL driver state.
	if _, ok := os.LookupEnv("GSK_RENDERER"); !ok {
		_ = os.Setenv("GSK_RENDERER", "cairo")
	}

	libs, err := loadLibs()
	if err != nil {
		return err
	}
	r.libs = libs
	initCallbacks()

	activeRunner = r
	defer func() { activeRunner = nil }()

	libs.gSetPrgname(appID)
	app := libs.gtkApplicationNew(appID, gApplicationNonUnique)
	r.app = app
	defer func() {
		if r.app != 0 {
			libs.gObjectUnref(r.app)
			r.app = 0
		}
	}()

	libs.gSignalConnectData(app, "activate", cbActivate, 0, 0, 0)

	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	defer cancel()

	go r.client.RunEvents(ctx, r.onSnapshot, r.onFocus, r.Close)

	libs.gApplicationRun(app, 0, 0)
	r.cleanup()
	return nil
}

// Invalidate schedules a redraw of the drawing area.
func (r *Runner) Invalidate() {
	if r.area != 0 && r.libs != nil {
		r.libs.gtkWidgetQueueDraw(r.area)
	}
}

// SetCapture is a no-op because GtkGestureClick holds an implicit grab during drags.
func (r *Runner) SetCapture() {}

// ReleaseCapture is a no-op because GtkGestureClick releases its grab on pointer up or cancel.
func (r *Runner) ReleaseCapture() {}

// SetPointerCursor switches between the pointing hand and default arrow cursor.
func (r *Runner) SetPointerCursor(pointer bool) {
	if r.area == 0 || r.libs == nil || pointer == r.pointerActive {
		return
	}
	r.pointerActive = pointer
	if pointer && r.cursorPointer != 0 {
		r.libs.gtkWidgetSetCursor(r.area, r.cursorPointer)
		return
	}
	if r.cursorDefault != 0 {
		r.libs.gtkWidgetSetCursor(r.area, r.cursorDefault)
	}
}

// Close requests window shutdown from any goroutine.
func (r *Runner) Close() {
	r.mu.Lock()
	r.pendingClose = true
	r.mu.Unlock()
	r.scheduleWakeup()
}

func (r *Runner) onSnapshot(snap core.Snapshot) {
	r.ctrl.ApplySnapshot(snap, time.Now())
	if snap.CoverID != "" {
		r.client.RequestCover(snap.CoverID, snap.Path, r.onCoverDecoded)
	}
	r.mu.Lock()
	r.pendingState = true
	r.mu.Unlock()
	r.scheduleWakeup()
}

func (r *Runner) onCoverDecoded(id string, img image.Image) {
	r.mu.Lock()
	r.pendingCoverID = id
	r.pendingCoverImg = img
	r.pendingCoverSet = true
	r.mu.Unlock()
	r.scheduleWakeup()
}

func (r *Runner) onFocus() {
	r.mu.Lock()
	r.pendingFocus = true
	r.mu.Unlock()
	r.scheduleWakeup()
}

func (r *Runner) scheduleWakeup() {
	if r.libs == nil {
		return
	}
	if r.wakeupQueued.CompareAndSwap(false, true) {
		r.libs.gMainContextInvoke(0, cbWakeup, 0)
	}
}

func (r *Runner) drainPending() {
	r.mu.Lock()
	needState := r.pendingState
	r.pendingState = false
	hasCover := r.pendingCoverSet
	coverID := r.pendingCoverID
	coverImg := r.pendingCoverImg
	r.pendingCoverSet = false
	r.pendingCoverID = ""
	r.pendingCoverImg = nil
	needFocus := r.pendingFocus
	r.pendingFocus = false
	needClose := r.pendingClose
	r.pendingClose = false
	r.mu.Unlock()

	if needClose {
		if r.window != 0 {
			r.libs.gtkWindowClose(r.window)
		} else if r.app != 0 {
			r.libs.gApplicationQuit(r.app)
		}
		return
	}

	dirty := false
	if needState {
		vs := r.ctrl.ViewState(r.width, r.height, 1.0, time.Now())
		if vs.Snapshot.CoverID == "" && r.coverImg != nil {
			r.coverImg.Dispose()
			r.coverImg = nil
			r.coverID = ""
		}
		dirty = true
	}
	if hasCover && coverImg != nil {
		if next := newCoverImage(r.libs, coverImg); next != nil {
			r.coverImg.Dispose()
			r.coverImg = next
			r.coverID = coverID
			dirty = true
		}
	}
	if dirty {
		r.Invalidate()
	}
	if needFocus && r.window != 0 {
		r.libs.gtkWindowPresent(r.window)
	}
}

func (r *Runner) cleanup() {
	if r.cancel != nil {
		r.cancel()
	}
	r.coverImg.Dispose()
	r.coverImg = nil
	r.coverID = ""
	if r.layout != 0 && r.libs != nil {
		r.libs.gObjectUnref(r.layout)
		r.layout = 0
	}
	r.fonts.release()
	if r.fontCleanup != nil {
		r.fontCleanup()
		r.fontCleanup = nil
	}
	if r.cursorPointer != 0 && r.libs != nil {
		r.libs.gObjectUnref(r.cursorPointer)
		r.cursorPointer = 0
	}
	if r.cursorDefault != 0 && r.libs != nil {
		r.libs.gObjectUnref(r.cursorDefault)
		r.cursorDefault = 0
	}
	r.window = 0
	r.area = 0
}

func (r *Runner) enableDarkTheme() {
	settings := r.libs.gtkSettingsGetDefault()
	if settings == 0 {
		return
	}
	var val gValue
	if r.libs.gtkGetMinorVersion() >= 20 && r.libs.gtkInterfaceColorSchemeType != nil {
		r.libs.gValueInit(&val, r.libs.gtkInterfaceColorSchemeType())
		r.libs.gValueSetEnum(&val, gtkInterfaceColorSchemeDark)
		r.libs.gObjectSetProperty(settings, "gtk-interface-color-scheme", &val)
		r.libs.gValueUnset(&val)
		return
	}
	r.libs.gValueInit(&val, gTypeBoolean)
	r.libs.gValueSetBoolean(&val, 1)
	r.libs.gObjectSetProperty(settings, "gtk-application-prefer-dark-theme", &val)
	r.libs.gValueUnset(&val)
}

func onActivate(app, _ uintptr) {
	r := activeRunner
	if r == nil {
		return
	}
	r.mu.Lock()
	closedEarly := r.pendingClose
	r.mu.Unlock()
	if closedEarly {
		r.libs.gApplicationQuit(app)
		return
	}

	r.enableDarkTheme()
	r.libs.gtkWindowSetDefaultIconName(appID)
	families, cleanup := resolveFigtreeFonts()
	r.fontCleanup = cleanup
	r.fonts = newFontSet(r.libs, families)
	r.cursorDefault = r.libs.gdkCursorNewFromName("default", 0)
	r.cursorPointer = r.libs.gdkCursorNewFromName("pointer", 0)

	win := r.libs.gtkApplicationWindowNew(app)
	r.window = win
	r.libs.gtkWindowSetTitle(win, r.opts.Title)
	r.libs.gtkWindowSetDefaultSize(win, int32(r.opts.Width), int32(r.opts.Height))

	area := r.libs.gtkDrawingAreaNew()
	r.area = area
	r.libs.gtkWidgetSetSizeRequest(area, int32(r.opts.MinWidth), int32(r.opts.MinHeight))
	r.libs.gtkDrawingAreaSetDrawFunc(area, cbDraw, 0, 0)
	if r.cursorDefault != 0 {
		r.libs.gtkWidgetSetCursor(area, r.cursorDefault)
	}

	motion := r.libs.gtkEventControllerMotionNew()
	r.libs.gSignalConnectData(motion, "motion", cbMotion, 0, 0, 0)
	r.libs.gSignalConnectData(motion, "leave", cbLeave, 0, 0, 0)
	r.libs.gtkWidgetAddController(area, motion)

	click := r.libs.gtkGestureClickNew()
	r.libs.gtkGestureSingleSetButton(click, 1)
	r.libs.gSignalConnectData(click, "pressed", cbPressed, 0, 0, 0)
	r.libs.gSignalConnectData(click, "released", cbReleased, 0, 0, 0)
	r.libs.gSignalConnectData(click, "cancel", cbCancel, 0, 0, 0)
	r.libs.gtkWidgetAddController(area, click)

	scroll := r.libs.gtkEventControllerScrollNew(gtkEventControllerScrollVertical)
	r.libs.gSignalConnectData(scroll, "scroll", cbScroll, 0, 0, 0)
	r.libs.gtkWidgetAddController(area, scroll)

	keys := r.libs.gtkEventControllerKeyNew()
	r.libs.gSignalConnectData(keys, "key-pressed", cbKeyPress, 0, 0, 0)
	r.libs.gSignalConnectData(keys, "key-released", cbKeyRelease, 0, 0, 0)
	r.libs.gtkWidgetAddController(win, keys)

	r.libs.gSignalConnectData(win, "close-request", cbCloseReq, 0, 0, 0)

	r.libs.gtkWindowSetChild(win, area)
	r.libs.gtkWindowPresent(win)
	r.drainPending()
}

func onDraw(_, cr uintptr, width, height int32, _ uintptr) {
	r := activeRunner
	if r == nil || cr == 0 || width <= 0 || height <= 0 {
		return
	}
	w, h := int(width), int(height)
	r.width, r.height = w, h
	if r.layout == 0 {
		r.layout = r.libs.pangoCairoCreateLayout(cr)
	}

	// GTK4 exposes logical widget units and scales the Cairo context for HiDPI.
	vs := r.ctrl.ViewState(w, h, 1.0, time.Now())
	var cover ui.Image
	if r.coverImg != nil && vs.Snapshot.CoverID != "" && r.coverID == vs.Snapshot.CoverID {
		cover = r.coverImg
	}

	canvas := newCairoCanvas(r.libs, cr, r.layout, &r.fonts)
	ui.Render(canvas, w, h, 1.0, vs, cover, r.theme)
	canvas.finish()
}

func onMotion(_ uintptr, x, y float64, _ uintptr) {
	if r := activeRunner; r != nil {
		r.ctrl.HandleMouseMove(int(x), int(y), time.Now())
	}
}

func onLeave(_, _ uintptr) {
	if r := activeRunner; r != nil {
		r.ctrl.HandleMouseLeave()
	}
}

func onPressed(_ uintptr, _ int32, x, y float64, _ uintptr) {
	if r := activeRunner; r != nil {
		r.ctrl.HandleMouseDown(r.width, r.height, 1.0, int(x), int(y), time.Now())
	}
}

func onReleased(_ uintptr, _ int32, x, y float64, _ uintptr) {
	if r := activeRunner; r != nil {
		r.ctrl.HandleMouseUp(int(x), int(y), time.Now())
	}
}

func onCancel(_, _, _ uintptr) {
	if r := activeRunner; r != nil {
		r.ctrl.HandleCaptureChanged()
	}
}

func scrollDeltaNotches(dy float64, unit int32) float64 {
	if unit == gdkScrollUnitSurface {
		return -dy / surfaceScrollPx
	}
	return -dy
}

func onScroll(ctrl uintptr, _, dy float64, _ uintptr) int32 {
	r := activeRunner
	if r == nil {
		return 0
	}
	unit := int32(gtkScrollUnitWheel)
	if r.libs.gtkEventControllerScrollGet != nil {
		unit = r.libs.gtkEventControllerScrollGet(ctrl)
	}
	r.ctrl.HandleWheel(r.width, r.height, 1.0, scrollDeltaNotches(dy, unit))
	return 1
}

func mapKeyval(keyval uint32) (core.Key, bool) {
	switch keyval {
	case gdkKeyLeft:
		return core.KeySeekBack, true
	case gdkKeyRight:
		return core.KeySeekForward, true
	case gdkKeyUp:
		return core.KeyVolumeUp, true
	case gdkKeyDown:
		return core.KeyVolumeDown, true
	default:
		return 0, false
	}
}

func hasCommandModifier(state uint32) bool {
	return state&(gdkModifierControl|gdkModifierAlt|gdkModifierSuper|gdkModifierMeta) != 0
}

func onKeyPressed(_ uintptr, keyval, keycode uint32, state uint32, _ uintptr) int32 {
	r := activeRunner
	if r == nil || hasCommandModifier(state) {
		return 0
	}
	if key, ok := mapKeyval(keyval); ok {
		r.ctrl.HandleKey(key, time.Now())
		return 1
	}
	cp := r.libs.gdkKeyvalToUnicode(keyval)
	if cp == 0 {
		return 0
	}
	if key, ok := core.MatchCharShortcut(rune(cp)); ok {
		// Suppress auto-repeat for toggles and track skips, matching Win32 WM_CHAR.
		if keycode != 0 && r.lastPressedCode == keycode {
			return 1
		}
		r.lastPressedCode = keycode
		r.ctrl.HandleKey(key, time.Now())
		return 1
	}
	return 0
}

func onKeyReleased(_ uintptr, _, keycode uint32, _ uint32, _ uintptr) {
	if r := activeRunner; r != nil && r.lastPressedCode == keycode {
		r.lastPressedCode = 0
	}
}

func onCloseRequest(_, _ uintptr) int32 {
	if r := activeRunner; r != nil && r.cancel != nil {
		r.cancel()
	}
	return 0
}

func onWakeup(_ uintptr) int32 {
	r := activeRunner
	if r == nil {
		return gSourceRemove
	}
	r.wakeupQueued.Store(false)
	r.drainPending()
	return gSourceRemove
}
