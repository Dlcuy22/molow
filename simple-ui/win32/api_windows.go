//go:build windows

// Package win32 implements the native Windows GDI+ Simple UI window backend.
package win32

import (
	"fmt"
	"image"
	"image/color"
	"syscall"
	"unsafe"

	"github.com/dlcuy22/molow-simple/core"
)

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modGdiplus  = syscall.NewLazyDLL("gdiplus.dll")
	modDwmapi   = syscall.NewLazyDLL("dwmapi.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")

	pGetModuleHandleW          = modKernel32.NewProc("GetModuleHandleW")
	pRtlMoveMemory             = modKernel32.NewProc("RtlMoveMemory")
	pSetProcessDpiAwarenessCtx = modUser32.NewProc("SetProcessDpiAwarenessContext")
	pSetProcessDPIAware        = modUser32.NewProc("SetProcessDPIAware")
	pRegisterClassExW          = modUser32.NewProc("RegisterClassExW")
	pCreateWindowExW           = modUser32.NewProc("CreateWindowExW")
	pDefWindowProcW            = modUser32.NewProc("DefWindowProcW")
	pShowWindow                = modUser32.NewProc("ShowWindow")
	pUpdateWindow              = modUser32.NewProc("UpdateWindow")
	pGetMessageW               = modUser32.NewProc("GetMessageW")
	pTranslateMessage          = modUser32.NewProc("TranslateMessage")
	pDispatchMessageW          = modUser32.NewProc("DispatchMessageW")
	pPostMessageW              = modUser32.NewProc("PostMessageW")
	pPostQuitMessage           = modUser32.NewProc("PostQuitMessage")
	pDestroyWindow             = modUser32.NewProc("DestroyWindow")
	pBeginPaint                = modUser32.NewProc("BeginPaint")
	pEndPaint                  = modUser32.NewProc("EndPaint")
	pInvalidateRect            = modUser32.NewProc("InvalidateRect")
	pGetClientRect             = modUser32.NewProc("GetClientRect")
	pSetWindowPos              = modUser32.NewProc("SetWindowPos")
	pGetDpiForWindow           = modUser32.NewProc("GetDpiForWindow")
	pAdjustWindowRectExForDpi  = modUser32.NewProc("AdjustWindowRectExForDpi")
	pAdjustWindowRectEx        = modUser32.NewProc("AdjustWindowRectEx")
	pGetSystemMetrics          = modUser32.NewProc("GetSystemMetrics")
	pLoadIconW                 = modUser32.NewProc("LoadIconW")
	pLoadImageW                = modUser32.NewProc("LoadImageW")
	pLoadCursorW               = modUser32.NewProc("LoadCursorW")
	pSetCursor                 = modUser32.NewProc("SetCursor")
	pTrackMouseEvent           = modUser32.NewProc("TrackMouseEvent")
	pSetCapture                = modUser32.NewProc("SetCapture")
	pReleaseCapture            = modUser32.NewProc("ReleaseCapture")
	pSetForegroundWindow       = modUser32.NewProc("SetForegroundWindow")
	pBringWindowToTop          = modUser32.NewProc("BringWindowToTop")
	pIsIconic                  = modUser32.NewProc("IsIconic")
	pDrawTextW                 = modUser32.NewProc("DrawTextW")

	pCreateCompatibleDC      = modGdi32.NewProc("CreateCompatibleDC")
	pDeleteDC                = modGdi32.NewProc("DeleteDC")
	pCreateDIBSection        = modGdi32.NewProc("CreateDIBSection")
	pSelectObject            = modGdi32.NewProc("SelectObject")
	pDeleteObject            = modGdi32.NewProc("DeleteObject")
	pBitBlt                  = modGdi32.NewProc("BitBlt")
	pSetBkMode               = modGdi32.NewProc("SetBkMode")
	pSetTextColor            = modGdi32.NewProc("SetTextColor")
	pCreateFontW             = modGdi32.NewProc("CreateFontW")
	pEnumFontFamiliesExW     = modGdi32.NewProc("EnumFontFamiliesExW")
	pAddFontMemResourceEx    = modGdi32.NewProc("AddFontMemResourceEx")
	pRemoveFontMemResourceEx = modGdi32.NewProc("RemoveFontMemResourceEx")

	pDwmSetWindowAttribute = modDwmapi.NewProc("DwmSetWindowAttribute")

	pGdiplusStartup            = modGdiplus.NewProc("GdiplusStartup")
	pGdiplusShutdown           = modGdiplus.NewProc("GdiplusShutdown")
	pGdipCreateFromHDC         = modGdiplus.NewProc("GdipCreateFromHDC")
	pGdipDeleteGraphics        = modGdiplus.NewProc("GdipDeleteGraphics")
	pGdipSetSmoothingMode      = modGdiplus.NewProc("GdipSetSmoothingMode")
	pGdipSetInterpolationMode  = modGdiplus.NewProc("GdipSetInterpolationMode")
	pGdipSetPixelOffsetMode    = modGdiplus.NewProc("GdipSetPixelOffsetMode")
	pGdipCreateSolidFill       = modGdiplus.NewProc("GdipCreateSolidFill")
	pGdipSetSolidFillColor     = modGdiplus.NewProc("GdipSetSolidFillColor")
	pGdipDeleteBrush           = modGdiplus.NewProc("GdipDeleteBrush")
	pGdipFillRectangleI        = modGdiplus.NewProc("GdipFillRectangleI")
	pGdipFillEllipseI          = modGdiplus.NewProc("GdipFillEllipseI")
	pGdipFillPolygonI          = modGdiplus.NewProc("GdipFillPolygonI")
	pGdipFillPath              = modGdiplus.NewProc("GdipFillPath")
	pGdipCreatePath            = modGdiplus.NewProc("GdipCreatePath")
	pGdipResetPath             = modGdiplus.NewProc("GdipResetPath")
	pGdipDeletePath            = modGdiplus.NewProc("GdipDeletePath")
	pGdipStartPathFigure       = modGdiplus.NewProc("GdipStartPathFigure")
	pGdipClosePathFigure       = modGdiplus.NewProc("GdipClosePathFigure")
	pGdipAddPathBeziersI       = modGdiplus.NewProc("GdipAddPathBeziersI")
	pGdipAddPathPolygonI       = modGdiplus.NewProc("GdipAddPathPolygonI")
	pGdipSetClipPath           = modGdiplus.NewProc("GdipSetClipPath")
	pGdipResetClip             = modGdiplus.NewProc("GdipResetClip")
	pGdipCreateBitmapFromScan0 = modGdiplus.NewProc("GdipCreateBitmapFromScan0")
	pGdipBitmapLockBits        = modGdiplus.NewProc("GdipBitmapLockBits")
	pGdipBitmapUnlockBits      = modGdiplus.NewProc("GdipBitmapUnlockBits")
	pGdipDisposeImage          = modGdiplus.NewProc("GdipDisposeImage")
	pGdipDrawImageRectI        = modGdiplus.NewProc("GdipDrawImageRectI")
)

const (
	wsOverlappedWindow = 0x00CF0000

	swShow    = 5
	swRestore = 9

	wmDestroy        = 0x0002
	wmSize           = 0x0005
	wmPaint          = 0x000F
	wmEraseBkgnd     = 0x0014
	wmSetCursor      = 0x0020
	wmGetMinMaxInfo  = 0x0024
	wmKeyDown        = 0x0100
	wmChar           = 0x0102
	wmMouseMove      = 0x0200
	wmLButtonDown    = 0x0201
	wmLButtonUp      = 0x0202
	wmMouseWheel     = 0x020A
	wmCaptureChanged = 0x0215
	wmMouseLeave     = 0x02A3
	wmDpiChanged     = 0x02E0
	wmApp            = 0x8000

	htClient = 1

	vkLeft  = 0x25
	vkUp    = 0x26
	vkRight = 0x27
	vkDown  = 0x28

	idcArrow       = 32512
	idcHand        = 32649
	idiApplication = 32512

	imageIcon  = 1
	lrShared   = 0x8000
	smCxIcon   = 11
	smCyIcon   = 12
	smCxSmIcon = 49
	smCySmIcon = 50

	tmeLeave = 0x00000002

	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020

	srcCopy          = 0x00CC0020
	transparentBk    = 1
	cleartypeQuality = 5
	fwNormal         = 400
	fwMedium         = 500
	fwSemiBold       = 600
	fwBold           = 700

	dtLeft        = 0x00000000
	dtCenter      = 0x00000001
	dtRight       = 0x00000002
	dtVCenter     = 0x00000004
	dtSingleLine  = 0x00000020
	dtCalcRect    = 0x00000400
	dtNoPrefix    = 0x00000800
	dtEndEllipsis = 0x00008000

	smoothingModeAntiAlias      = 4
	interpolationModeHighQualBC = 7
	pixelOffsetModeHalf         = 4
	fillModeWinding             = 1
	combineModeReplace          = 0
	pixelFormat32bppPARGB       = 0xE200B
	imageLockModeWrite          = 2
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type winPoint struct{ X, Y int32 }
type winRect struct{ L, T, R, B int32 }

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      winPoint
}

type paintStruct struct {
	hdc         uintptr
	fErase      int32
	rcPaint     winRect
	fRestore    int32
	fIncUpdate  int32
	rgbReserved [32]byte
}

type minMaxInfo struct {
	ptReserved     winPoint
	ptMaxSize      winPoint
	ptMaxPosition  winPoint
	ptMinTrackSize winPoint
	ptMaxTrackSize winPoint
}

type trackMouseEvent struct {
	cbSize      uint32
	dwFlags     uint32
	hwndTrack   uintptr
	dwHoverTime uint32
}

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type bitmapInfo struct {
	bmiHeader bitmapInfoHeader
	bmiColors [1]uint32
}

type gdiplusStartupInput struct {
	gdiplusVersion           uint32
	debugEventCallback       uintptr
	suppressBackgroundThread int32
	suppressExternalCodecs   int32
}

type gpPoint struct{ X, Y int32 }
type gpRect struct{ X, Y, W, H int32 }

type gpBitmapData struct {
	Width       uint32
	Height      uint32
	Stride      int32
	PixelFormat int32
	Scan0       uintptr
	Reserved    uintptr
}

func enableDPIAwareness() {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (DPI_AWARENESS_CONTEXT)-4
	if pSetProcessDpiAwarenessCtx.Find() == nil {
		ctx := ^uintptr(3)
		if r, _, _ := pSetProcessDpiAwarenessCtx.Call(ctx); r != 0 {
			return
		}
	}
	if pSetProcessDPIAware.Find() == nil {
		pSetProcessDPIAware.Call()
	}
}

func enableDarkTitleBar(hwnd uintptr) {
	if pDwmSetWindowAttribute.Find() != nil {
		return
	}
	v := int32(1)
	// Try Windows 11 / 20H1 attribute 20, then older Windows 10 attribute 19.
	if r, _, _ := pDwmSetWindowAttribute.Call(hwnd, 20, uintptr(unsafe.Pointer(&v)), 4); r != 0 {
		pDwmSetWindowAttribute.Call(hwnd, 19, uintptr(unsafe.Pointer(&v)), 4)
	}
	// Apply the non-client attribute before the first ShowWindow so Windows 10
	// paints the full dark caption bar immediately instead of waiting for Alt+Tab.
	pSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged)
}

func startupGdiplus() (uintptr, error) {
	var token uintptr
	input := gdiplusStartupInput{gdiplusVersion: 1}
	if r, _, _ := pGdiplusStartup.Call(uintptr(unsafe.Pointer(&token)), uintptr(unsafe.Pointer(&input)), 0); r != 0 {
		return 0, fmt.Errorf("GdiplusStartup status %d", r)
	}
	return token, nil
}

func shutdownGdiplus(token uintptr) {
	if token != 0 {
		pGdiplusShutdown.Call(token)
	}
}

func loadAppIcons(hInst uintptr) (uintptr, uintptr) {
	cxBig, _, _ := pGetSystemMetrics.Call(smCxIcon)
	cyBig, _, _ := pGetSystemMetrics.Call(smCyIcon)
	cxSm, _, _ := pGetSystemMetrics.Call(smCxSmIcon)
	cySm, _, _ := pGetSystemMetrics.Call(smCySmIcon)

	var bigIcon, smallIcon uintptr
	// wails3 generate syso embeds the app icon group at resource ID 3.
	for _, resID := range []uintptr{3, 1} {
		if bigIcon == 0 {
			bigIcon, _, _ = pLoadImageW.Call(hInst, resID, imageIcon, cxBig, cyBig, lrShared)
		}
		if smallIcon == 0 {
			smallIcon, _, _ = pLoadImageW.Call(hInst, resID, imageIcon, cxSm, cySm, lrShared)
		}
		if bigIcon != 0 && smallIcon != 0 {
			break
		}
	}
	if bigIcon == 0 {
		bigIcon, _, _ = pLoadIconW.Call(0, idiApplication)
	}
	if smallIcon == 0 {
		smallIcon = bigIcon
	}
	return bigIcon, smallIcon
}

// Bitmap wraps a native GDI+ bitmap handle implementing ui.Image.
type Bitmap struct {
	handle uintptr
}

// Dispose releases the underlying GDI+ bitmap.
func (b *Bitmap) Dispose() {
	if b != nil && b.handle != 0 {
		pGdipDisposeImage.Call(b.handle)
		b.handle = 0
	}
}

func bitmapFromImage(src image.Image) *Bitmap {
	if src == nil {
		return nil
	}
	bounds := core.CenterSquareCrop(src.Bounds())
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}

	var handle uintptr
	r, _, _ := pGdipCreateBitmapFromScan0.Call(
		uintptr(w), uintptr(h), 0, pixelFormat32bppPARGB, 0, uintptr(unsafe.Pointer(&handle)),
	)
	if r != 0 || handle == 0 {
		return nil
	}

	rc := gpRect{0, 0, int32(w), int32(h)}
	var bd gpBitmapData
	r, _, _ = pGdipBitmapLockBits.Call(
		handle,
		uintptr(unsafe.Pointer(&rc)),
		imageLockModeWrite,
		pixelFormat32bppPARGB,
		uintptr(unsafe.Pointer(&bd)),
	)
	if r != 0 || bd.Scan0 == 0 {
		pGdipDisposeImage.Call(handle)
		return nil
	}

	stride := int(bd.Stride)
	rowBytes := w * 4
	row := make([]byte, rowBytes)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			cr, cg, cb, ca := src.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			off := x * 4
			row[off+0] = byte(cb >> 8)
			row[off+1] = byte(cg >> 8)
			row[off+2] = byte(cr >> 8)
			row[off+3] = byte(ca >> 8)
		}
		pRtlMoveMemory.Call(bd.Scan0+uintptr(y*stride), uintptr(unsafe.Pointer(&row[0])), uintptr(rowBytes))
	}

	pGdipBitmapUnlockBits.Call(handle, uintptr(unsafe.Pointer(&bd)))
	return &Bitmap{handle: handle}
}

func argb(c color.NRGBA) uint32 {
	return uint32(c.A)<<24 | uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B)
}

func colorref(c color.NRGBA) uint32 {
	return uint32(c.B)<<16 | uint32(c.G)<<8 | uint32(c.R)
}

func createUIFont(heightPx, weight int32, family string) uintptr {
	if family == "" {
		family = "Segoe UI"
	}
	face, _ := syscall.UTF16PtrFromString(family)
	h, _, _ := pCreateFontW.Call(
		uintptr(uint32(int32(-heightPx))),
		0, 0, 0,
		uintptr(weight),
		0, 0, 0,
		1, 0, 0,
		cleartypeQuality,
		0,
		uintptr(unsafe.Pointer(face)),
	)
	return h
}

func adjustWindowSizeForDPI(clientW, clientH int, dpi uint32) (int, int) {
	rc := winRect{0, 0, int32(clientW), int32(clientH)}
	if pAdjustWindowRectExForDpi.Find() == nil {
		pAdjustWindowRectExForDpi.Call(uintptr(unsafe.Pointer(&rc)), wsOverlappedWindow, 0, 0, uintptr(dpi))
	} else {
		pAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&rc)), wsOverlappedWindow, 0, 0)
	}
	return int(rc.R - rc.L), int(rc.B - rc.T)
}

func lowWord(v uintptr) int {
	return int(int16(v & 0xffff))
}

func highWord(v uintptr) int {
	return int(int16((v >> 16) & 0xffff))
}
