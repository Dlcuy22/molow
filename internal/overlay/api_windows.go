//go:build windows

package overlay

import (
	"syscall"
	"unsafe"
)

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modGdiplus  = syscall.NewLazyDLL("gdiplus.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modShcore   = syscall.NewLazyDLL("shcore.dll")
	modWinmm    = syscall.NewLazyDLL("winmm.dll")

	pRegisterClassExW    = modUser32.NewProc("RegisterClassExW")
	pGetDC               = modUser32.NewProc("GetDC")
	pReleaseDC           = modUser32.NewProc("ReleaseDC")
	pCreateWindowExW     = modUser32.NewProc("CreateWindowExW")
	pDefWindowProcW      = modUser32.NewProc("DefWindowProcW")
	pShowWindow          = modUser32.NewProc("ShowWindow")
	pGetMessageW         = modUser32.NewProc("GetMessageW")
	pTranslateMessage    = modUser32.NewProc("TranslateMessage")
	pDispatchMessageW    = modUser32.NewProc("DispatchMessageW")
	pPostMessageW        = modUser32.NewProc("PostMessageW")
	pPostQuitMessage     = modUser32.NewProc("PostQuitMessage")
	pDestroyWindow       = modUser32.NewProc("DestroyWindow")
	pBeginPaint          = modUser32.NewProc("BeginPaint")
	pEndPaint            = modUser32.NewProc("EndPaint")
	pRegisterHotKey      = modUser32.NewProc("RegisterHotKey")
	pUnregisterHotKey    = modUser32.NewProc("UnregisterHotKey")
	pSetTimer            = modUser32.NewProc("SetTimer")
	pKillTimer           = modUser32.NewProc("KillTimer")
	pGetForegroundWindow = modUser32.NewProc("GetForegroundWindow")
	pMonitorFromWindow   = modUser32.NewProc("MonitorFromWindow")
	pMonitorFromPoint    = modUser32.NewProc("MonitorFromPoint")
	pGetMonitorInfoW     = modUser32.NewProc("GetMonitorInfoW")
	pSetWindowPos        = modUser32.NewProc("SetWindowPos")
	pGetDpiForWindow     = modUser32.NewProc("GetDpiForWindow")
	pGetSystemMetrics    = modUser32.NewProc("GetSystemMetrics")
	pUpdateLayeredWindow = modUser32.NewProc("UpdateLayeredWindow")

	pCreateCompatibleDC = modGdi32.NewProc("CreateCompatibleDC")
	pDeleteDC           = modGdi32.NewProc("DeleteDC")
	pCreateDIBSection   = modGdi32.NewProc("CreateDIBSection")
	pSelectObject       = modGdi32.NewProc("SelectObject")
	pDeleteObject       = modGdi32.NewProc("DeleteObject")

	pGetModuleHandleW = modKernel32.NewProc("GetModuleHandleW")
	pRtlMoveMemory    = modKernel32.NewProc("RtlMoveMemory")

	pGetDpiForMonitor = modShcore.NewProc("GetDpiForMonitor")

	pTimeBeginPeriod = modWinmm.NewProc("timeBeginPeriod")
	pTimeEndPeriod   = modWinmm.NewProc("timeEndPeriod")

	pGdiplusStartup               = modGdiplus.NewProc("GdiplusStartup")
	pGdiplusShutdown              = modGdiplus.NewProc("GdiplusShutdown")
	pGdipCreateBitmapFromScan0    = modGdiplus.NewProc("GdipCreateBitmapFromScan0")
	pGdipDisposeImage             = modGdiplus.NewProc("GdipDisposeImage")
	pGdipGetImageGraphicsCtx      = modGdiplus.NewProc("GdipGetImageGraphicsContext")
	pGdipDeleteGraphics           = modGdiplus.NewProc("GdipDeleteGraphics")
	pGdipGraphicsClear            = modGdiplus.NewProc("GdipGraphicsClear")
	pGdipSetSmoothingMode         = modGdiplus.NewProc("GdipSetSmoothingMode")
	pGdipSetInterpolationMode     = modGdiplus.NewProc("GdipSetInterpolationMode")
	pGdipSetPixelOffsetMode       = modGdiplus.NewProc("GdipSetPixelOffsetMode")
	pGdipSetTextRenderingHint     = modGdiplus.NewProc("GdipSetTextRenderingHint")
	pGdipSetCompositingMode       = modGdiplus.NewProc("GdipSetCompositingMode")
	pGdipCreateSolidFill          = modGdiplus.NewProc("GdipCreateSolidFill")
	pGdipSetSolidFillColor        = modGdiplus.NewProc("GdipSetSolidFillColor")
	pGdipDeleteBrush              = modGdiplus.NewProc("GdipDeleteBrush")
	pGdipFillRectangleI           = modGdiplus.NewProc("GdipFillRectangleI")
	pGdipCreatePath               = modGdiplus.NewProc("GdipCreatePath")
	pGdipDeletePath               = modGdiplus.NewProc("GdipDeletePath")
	pGdipResetPath                = modGdiplus.NewProc("GdipResetPath")
	pGdipStartPathFigure          = modGdiplus.NewProc("GdipStartPathFigure")
	pGdipClosePathFigure          = modGdiplus.NewProc("GdipClosePathFigure")
	pGdipAddPathBeziersI          = modGdiplus.NewProc("GdipAddPathBeziersI")
	pGdipAddPathPolygonI          = modGdiplus.NewProc("GdipAddPathPolygonI")
	pGdipFillPath                 = modGdiplus.NewProc("GdipFillPath")
	pGdipSetClipPath              = modGdiplus.NewProc("GdipSetClipPath")
	pGdipResetClip                = modGdiplus.NewProc("GdipResetClip")
	pGdipBitmapLockBits           = modGdiplus.NewProc("GdipBitmapLockBits")
	pGdipBitmapUnlockBits         = modGdiplus.NewProc("GdipBitmapUnlockBits")
	pGdipDrawImageRectRectI       = modGdiplus.NewProc("GdipDrawImageRectRectI")
	pGdipCreateFontFromLogfontW   = modGdiplus.NewProc("GdipCreateFontFromLogfontW")
	pGdipDeleteFont               = modGdiplus.NewProc("GdipDeleteFont")
	pGdipCreateStringFormat       = modGdiplus.NewProc("GdipCreateStringFormat")
	pGdipDeleteStringFormat       = modGdiplus.NewProc("GdipDeleteStringFormat")
	pGdipSetStringFormatFlags     = modGdiplus.NewProc("GdipSetStringFormatFlags")
	pGdipSetStringFormatTrimming  = modGdiplus.NewProc("GdipSetStringFormatTrimming")
	pGdipSetStringFormatAlign     = modGdiplus.NewProc("GdipSetStringFormatAlign")
	pGdipSetStringFormatLineAlign = modGdiplus.NewProc("GdipSetStringFormatLineAlign")
	pGdipGetFontHeight            = modGdiplus.NewProc("GdipGetFontHeight")
	pGdipDrawString               = modGdiplus.NewProc("GdipDrawString")
)

const (
	wsPopup         = 0x80000000
	wsExLayered     = 0x00080000
	wsExTransparent = 0x00000020
	wsExTopmost     = 0x00000008
	wsExToolWindow  = 0x00000080
	wsExNoActivate  = 0x08000000

	hwndTopmost = ^uintptr(0)

	swHide           = 0
	swShowNoActivate = 4

	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010

	wmDestroy       = 0x0002
	wmPaint         = 0x000F
	wmClose         = 0x0010
	wmEraseBkgnd    = 0x0014
	wmSettingChange = 0x001A
	wmMouseActivate = 0x0021
	wmDisplayChange = 0x007E
	wmNCHitTest     = 0x0084
	wmTimer         = 0x0113
	wmHotkey        = 0x0312
	wmApp           = 0x8000

	wmAppModel   = wmApp + 1
	wmAppCover   = wmApp + 2
	wmAppEnabled = wmApp + 3

	timerAnim  = 1
	timerPlace = 2

	htTransparent = ^uintptr(0)
	maNoActivate  = 3

	hotkeyID                = 1
	modAlt                  = 0x0001
	modControl              = 0x0002
	modNoRepeat             = 0x4000
	vkO                     = 0x4F
	monitorDefaultToNearest = 2
	monitorDefaultToPrimary = 1
	mdtEffectiveDPI         = 0

	ulwAlpha   = 2
	acSrcOver  = 0
	acSrcAlpha = 1

	smCxScreen = 0
	smCyScreen = 1

	pixelFormat32bppARGB  = 0x0026200A
	pixelFormat32bppPARGB = 0x000E200B
	imageLockModeRead     = 1
	imageLockModeWrite    = 2

	smoothingModeAntiAlias      = 4
	interpolationModeHighQualBC = 7
	pixelOffsetModeHalf         = 4
	textRenderingHintAntiAlias  = 4
	combineModeReplace          = 0
	fillModeWinding             = 1
	unitPixel                   = 2
	fontStyleRegular            = 0
	fontStyleBold               = 1
	stringFormatFlagsNoWrap     = 0x00001000
	stringTrimmingEllipsisChar  = 3
	stringAlignmentNear         = 0
	stringAlignmentCenter       = 1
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

type winSize struct{ CX, CY int32 }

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

type monitorInfo struct {
	cbSize    uint32
	rcMonitor winRect
	rcWork    winRect
	dwFlags   uint32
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

type blendFunction struct {
	blendOp             byte
	blendFlags          byte
	sourceConstantAlpha byte
	alphaFormat         byte
}

type gpPoint struct{ X, Y int32 }
type gpRect struct{ X, Y, W, H int32 }

type gpRectF struct {
	X, Y, W, H float32
}

type gpBitmapData struct {
	Width       uint32
	Height      uint32
	Stride      int32
	PixelFormat int32
	Scan0       uintptr
	Reserved    uintptr
}

type logFontW struct {
	height         int32
	width          int32
	escapement     int32
	orientation    int32
	weight         int32
	italic         byte
	underline      byte
	strikeOut      byte
	charSet        byte
	outPrecision   byte
	clipPrecision  byte
	quality        byte
	pitchAndFamily byte
	faceName       [32]uint16
}

func startupGdiplus() (uintptr, bool) {
	var token uintptr
	in := gdiplusStartupInput{gdiplusVersion: 1}
	r, _, _ := pGdiplusStartup.Call(uintptr(unsafe.Pointer(&token)), uintptr(unsafe.Pointer(&in)), 0)
	if r != 0 || token == 0 {
		return 0, false
	}
	return token, true
}
