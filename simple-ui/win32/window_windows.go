//go:build windows

package win32

import (
	"context"
	"fmt"
	"image"
	"math"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/dlcuy22/molow-simple/core"
	"github.com/dlcuy22/molow-simple/ui"
)

const (
	wmAppState      = wmApp + 1
	wmAppCover      = wmApp + 2
	wmAppFocus      = wmApp + 3
	wmAppDisconnect = wmApp + 4
)

// Options specifies window geometry and title for the Win32 runner.
type Options struct {
	Title     string
	Width     int
	Height    int
	MinWidth  int
	MinHeight int
}

// Runner executes the native Win32 GDI+ Simple UI window loop.
type Runner struct {
	opts   Options
	client *core.BackendClient
	ctrl   *core.Controller
	theme  ui.Theme

	hwnd  uintptr
	dpi   uint32
	scale float64

	clientW     int
	clientH     int
	tracking    bool
	cursorArrow uintptr
	cursorHand  uintptr

	coverMu         sync.Mutex
	pendingCoverID  string
	pendingCoverImg image.Image
	stateQueued     atomic.Bool

	coverID  string
	coverBmp *Bitmap

	back        backBuffer
	fonts       fontSet
	fontCleanup func()
	cancel      context.CancelFunc
}

var activeRunner *Runner

// New constructs a Win32 Runner backed by client and configured by opts.
func New(opts Options, client *core.BackendClient) *Runner {
	r := &Runner{
		opts:   opts,
		client: client,
		theme:  ui.DefaultTheme(),
		dpi:    96,
		scale:  1.0,
	}
	r.ctrl = core.NewController(client, r, opts.Title)
	return r
}

// Run creates the Win32 window and runs its message loop until exit.
func (r *Runner) Run() error {
	// Win32 HWND queues belong to the creating thread, so pin this goroutine until exit.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	enableDPIAwareness()
	gpToken, err := startupGdiplus()
	if err != nil {
		return err
	}
	defer shutdownGdiplus(gpToken)

	families, fontCleanup := resolveFigtreeFonts()
	r.fonts.families = families
	r.fontCleanup = fontCleanup
	defer func() {
		if r.fontCleanup != nil {
			r.fontCleanup()
			r.fontCleanup = nil
		}
	}()

	activeRunner = r
	defer func() { activeRunner = nil }()

	hInst, _, _ := pGetModuleHandleW.Call(0)
	clsName, _ := syscall.UTF16PtrFromString("MoLowSimpleUIWindow")
	titlePtr, _ := syscall.UTF16PtrFromString(r.opts.Title)
	cursorArrow, _, _ := pLoadCursorW.Call(0, idcArrow)
	cursorHand, _, _ := pLoadCursorW.Call(0, idcHand)
	r.cursorArrow = cursorArrow
	r.cursorHand = cursorHand
	bigIcon, smallIcon := loadAppIcons(hInst)

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(winProc),
		hInstance:     hInst,
		hIcon:         bigIcon,
		hCursor:       cursorArrow,
		lpszClassName: clsName,
		hIconSm:       smallIcon,
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	winW, winH := adjustWindowSizeForDPI(r.opts.Width, r.opts.Height, 96)
	// Create hidden so enableDarkTitleBar takes effect before the first frame paints.
	hwnd, _, err := pCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(titlePtr)),
		wsOverlappedWindow,
		0x80000000, // CW_USEDEFAULT
		0x80000000,
		uintptr(winW),
		uintptr(winH),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW: %w", err)
	}
	r.hwnd = hwnd
	enableDarkTitleBar(hwnd)

	if pGetDpiForWindow.Find() == nil {
		if d, _, _ := pGetDpiForWindow.Call(hwnd); d > 0 {
			r.setDPI(uint32(d))
			if d != 96 {
				w2, h2 := adjustWindowSizeForDPI(
					core.ScalePx(float64(r.opts.Width), r.scale),
					core.ScalePx(float64(r.opts.Height), r.scale),
					r.dpi,
				)
				pSetWindowPos.Call(hwnd, 0, 0, 0, uintptr(w2), uintptr(h2), swpNoMove|swpNoZOrder|swpNoActivate)
			}
		}
	}

	pShowWindow.Call(hwnd, swShow)
	pUpdateWindow.Call(hwnd)

	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	defer cancel()

	go r.client.RunEvents(ctx, r.onSnapshot, r.onFocus, r.Close)

	var msg winMsg
	for {
		ret, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	return nil
}

// Invalidate schedules a repaint of the Win32 client area.
func (r *Runner) Invalidate() {
	if r.hwnd != 0 {
		pInvalidateRect.Call(r.hwnd, 0, 0)
	}
}

// SetCapture routes pointer capture to the Win32 window.
func (r *Runner) SetCapture() {
	if r.hwnd != 0 {
		pSetCapture.Call(r.hwnd)
	}
}

// ReleaseCapture releases pointer capture from the Win32 window.
func (r *Runner) ReleaseCapture() {
	pReleaseCapture.Call()
}

// SetPointerCursor switches between the pointing hand and default arrow cursor.
func (r *Runner) SetPointerCursor(pointer bool) {
	if pointer && r.cursorHand != 0 {
		pSetCursor.Call(r.cursorHand)
		return
	}
	if r.cursorArrow != 0 {
		pSetCursor.Call(r.cursorArrow)
	}
}

// Close requests window destruction from any goroutine.
func (r *Runner) Close() {
	if r.hwnd != 0 {
		pPostMessageW.Call(r.hwnd, wmAppDisconnect, 0, 0)
	}
}

func (r *Runner) setDPI(dpi uint32) {
	if dpi == 0 {
		dpi = 96
	}
	r.dpi = dpi
	r.scale = float64(dpi) / 96.0
}

func (r *Runner) onSnapshot(snap core.Snapshot) {
	r.ctrl.ApplySnapshot(snap, time.Now())
	if snap.CoverID != "" {
		r.client.RequestCover(snap.CoverID, snap.Path, r.onCoverDecoded)
	}
	if r.hwnd != 0 && r.stateQueued.CompareAndSwap(false, true) {
		pPostMessageW.Call(r.hwnd, wmAppState, 0, 0)
	}
}

func (r *Runner) onCoverDecoded(id string, img image.Image) {
	r.coverMu.Lock()
	r.pendingCoverID = id
	r.pendingCoverImg = img
	r.coverMu.Unlock()

	if r.hwnd != 0 {
		pPostMessageW.Call(r.hwnd, wmAppCover, 0, 0)
	}
}

func (r *Runner) onFocus() {
	if r.hwnd != 0 {
		pPostMessageW.Call(r.hwnd, wmAppFocus, 0, 0)
	}
}

func (r *Runner) consumePendingCover() {
	r.coverMu.Lock()
	id := r.pendingCoverID
	img := r.pendingCoverImg
	r.pendingCoverID = ""
	r.pendingCoverImg = nil
	r.coverMu.Unlock()

	if img == nil {
		return
	}
	bmp := bitmapFromImage(img)
	if bmp == nil {
		return
	}
	r.coverBmp.Dispose()
	r.coverBmp = bmp
	r.coverID = id
}

func winProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	r := activeRunner
	if r == nil {
		ret, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret
	}

	switch msg {
	case wmEraseBkgnd:
		return 1

	case wmSetCursor:
		if lowWord(lParam) == htClient {
			r.SetPointerCursor(r.ctrl.DesiredPointerCursor())
			return 1
		}

	case wmCaptureChanged:
		r.ctrl.HandleCaptureChanged()
		return 0

	case wmGetMinMaxInfo:
		var mmi minMaxInfo
		pRtlMoveMemory.Call(uintptr(unsafe.Pointer(&mmi)), lParam, unsafe.Sizeof(mmi))
		mw, mh := adjustWindowSizeForDPI(
			core.ScalePx(float64(r.opts.MinWidth), r.scale),
			core.ScalePx(float64(r.opts.MinHeight), r.scale),
			r.dpi,
		)
		mmi.ptMinTrackSize = winPoint{int32(mw), int32(mh)}
		pRtlMoveMemory.Call(lParam, uintptr(unsafe.Pointer(&mmi)), unsafe.Sizeof(mmi))
		return 0

	case wmDpiChanged:
		r.setDPI(uint32(lowWord(wParam)))
		var rc winRect
		pRtlMoveMemory.Call(uintptr(unsafe.Pointer(&rc)), lParam, unsafe.Sizeof(rc))
		pSetWindowPos.Call(
			hwnd, 0,
			uintptr(rc.L), uintptr(rc.T),
			uintptr(rc.R-rc.L), uintptr(rc.B-rc.T),
			swpNoZOrder|swpNoActivate,
		)
		r.Invalidate()
		return 0

	case wmSize:
		w := lowWord(lParam)
		h := highWord(lParam)
		if w > 0 && h > 0 && (w != r.clientW || h != r.clientH) {
			dpW := int(math.Round(float64(w) / r.scale))
			dpH := int(math.Round(float64(h) / r.scale))
			fmt.Fprintf(os.Stderr, "simple-ui: size width=%d height=%d dp (%dx%d px @ %.2fx)\n", dpW, dpH, w, h, r.scale)
		}
		r.clientW = w
		r.clientH = h
		r.Invalidate()
		return 0

	case wmAppState:
		r.stateQueued.Store(false)
		vs := r.ctrl.ViewState(r.clientW, r.clientH, r.scale, time.Now())
		if vs.Snapshot.CoverID == "" && r.coverBmp != nil {
			r.coverBmp.Dispose()
			r.coverBmp = nil
			r.coverID = ""
		}
		r.Invalidate()
		return 0

	case wmAppCover:
		r.consumePendingCover()
		r.Invalidate()
		return 0

	case wmAppFocus:
		if ret, _, _ := pIsIconic.Call(hwnd); ret != 0 {
			pShowWindow.Call(hwnd, swRestore)
		}
		pSetForegroundWindow.Call(hwnd)
		pBringWindowToTop.Call(hwnd)
		return 0

	case wmAppDisconnect:
		pDestroyWindow.Call(hwnd)
		return 0

	case wmMouseMove:
		if !r.tracking {
			var tme trackMouseEvent
			tme.cbSize = uint32(unsafe.Sizeof(tme))
			tme.dwFlags = tmeLeave
			tme.hwndTrack = hwnd
			pTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
			r.tracking = true
		}
		r.ctrl.HandleMouseMove(lowWord(lParam), highWord(lParam), time.Now())
		return 0

	case wmMouseLeave:
		r.tracking = false
		r.ctrl.HandleMouseLeave()
		return 0

	case wmLButtonDown:
		r.ctrl.HandleMouseDown(r.clientW, r.clientH, r.scale, lowWord(lParam), highWord(lParam), time.Now())
		return 0

	case wmLButtonUp:
		r.ctrl.HandleMouseUp(lowWord(lParam), highWord(lParam), time.Now())
		return 0

	case wmMouseWheel:
		delta := float64(highWord(wParam)) / 120.0
		r.ctrl.HandleWheel(r.clientW, r.clientH, r.scale, delta)
		return 0

	case wmKeyDown:
		if key, ok := mapVirtualKey(wParam); ok {
			r.ctrl.HandleKey(key, time.Now())
		}
		return 0

	case wmChar:
		// Ignore OS key-repeat (lParam bit 30) so toggles and track skips fire once per press.
		if (lParam & 0x40000000) == 0 {
			if key, ok := core.MatchCharShortcut(rune(wParam)); ok {
				r.ctrl.HandleKey(key, time.Now())
			}
		}
		return 0

	case wmPaint:
		r.paintWindow()
		return 0

	case wmDestroy:
		if r.cancel != nil {
			r.cancel()
		}
		r.coverBmp.Dispose()
		r.coverBmp = nil
		r.fonts.release()
		r.back.release()
		pPostQuitMessage.Call(0)
		return 0
	}

	ret, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func mapVirtualKey(vk uintptr) (core.Key, bool) {
	switch vk {
	case vkLeft:
		return core.KeySeekBack, true
	case vkRight:
		return core.KeySeekForward, true
	case vkUp:
		return core.KeyVolumeUp, true
	case vkDown:
		return core.KeyVolumeDown, true
	default:
		return 0, false
	}
}

func (r *Runner) paintWindow() {
	var ps paintStruct
	hdc, _, _ := pBeginPaint.Call(r.hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer pEndPaint.Call(r.hwnd, uintptr(unsafe.Pointer(&ps)))

	var rc winRect
	pGetClientRect.Call(r.hwnd, uintptr(unsafe.Pointer(&rc)))
	w, h := int(rc.R-rc.L), int(rc.B-rc.T)
	if w <= 0 || h <= 0 {
		return
	}
	r.clientW, r.clientH = w, h

	if !r.back.ensure(hdc, w, h) {
		return
	}
	r.fonts.ensure(r.scale)

	canvas := newGDICanvas(r.back.hdc, &r.fonts)
	if canvas == nil {
		return
	}
	vs := r.ctrl.ViewState(w, h, r.scale, time.Now())
	var cover ui.Image
	if r.coverBmp != nil && vs.Snapshot.CoverID != "" && r.coverID == vs.Snapshot.CoverID {
		cover = r.coverBmp
	}
	ui.Render(canvas, w, h, r.scale, vs, cover, r.theme)
	canvas.close()

	pBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), r.back.hdc, 0, 0, srcCopy)
}
