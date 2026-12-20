//go:build windows

package win32

import (
	"image/color"
	"math"
	"syscall"
	"unsafe"

	"github.com/dlcuy22/molow-simple/core"
	"github.com/dlcuy22/molow-simple/ui"
)

type fontSet struct {
	scale    float64
	families fontFamilies
	tab      uintptr
	title    uintptr
	artist   uintptr
	small    uintptr
	rowTitle uintptr
}

func (f *fontSet) ensure(scale float64) {
	if f.tab != 0 && math.Abs(f.scale-scale) < 0.01 {
		return
	}
	f.release()
	f.scale = scale
	// ClearType font heights scale logical sp units by 1.25 to match Windows UI sizing.
	px := func(sp float64) int32 { return int32(core.ScalePx(sp*1.25, scale)) }
	f.tab = createUIFont(px(13), f.families.tab.weight, f.families.tab.family)
	f.title = createUIFont(px(16), f.families.title.weight, f.families.title.family)
	f.artist = createUIFont(px(12), f.families.artist.weight, f.families.artist.family)
	f.small = createUIFont(px(11), f.families.small.weight, f.families.small.family)
	f.rowTitle = createUIFont(px(13), f.families.rowTitle.weight, f.families.rowTitle.family)
}

func (f *fontSet) forRole(role ui.FontRole) uintptr {
	switch role {
	case ui.FontTab:
		return f.tab
	case ui.FontTitle:
		return f.title
	case ui.FontArtist:
		return f.artist
	case ui.FontRowTitle:
		return f.rowTitle
	default:
		return f.small
	}
}

func (f *fontSet) release() {
	for _, h := range []*uintptr{&f.tab, &f.title, &f.artist, &f.small, &f.rowTitle} {
		if *h != 0 {
			pDeleteObject.Call(*h)
			*h = 0
		}
	}
	f.scale = 0
}

type backBuffer struct {
	hdc    uintptr
	bmp    uintptr
	oldBmp uintptr
	w, h   int
}

func (b *backBuffer) ensure(refDC uintptr, w, h int) bool {
	if w <= 0 || h <= 0 {
		return false
	}
	if b.hdc != 0 && b.w == w && b.h == h {
		return true
	}
	b.release()

	memDC, _, _ := pCreateCompatibleDC.Call(refDC)
	if memDC == 0 {
		return false
	}
	var bi bitmapInfo
	bi.bmiHeader = bitmapInfoHeader{
		biSize:     uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		biWidth:    int32(w),
		biHeight:   -int32(h),
		biPlanes:   1,
		biBitCount: 32,
	}
	var bits unsafe.Pointer
	bmp, _, _ := pCreateDIBSection.Call(
		memDC,
		uintptr(unsafe.Pointer(&bi)),
		0,
		uintptr(unsafe.Pointer(&bits)),
		0, 0,
	)
	if bmp == 0 {
		pDeleteDC.Call(memDC)
		return false
	}
	old, _, _ := pSelectObject.Call(memDC, bmp)
	b.hdc = memDC
	b.bmp = bmp
	b.oldBmp = old
	b.w = w
	b.h = h
	return true
}

func (b *backBuffer) release() {
	if b.hdc != 0 {
		if b.oldBmp != 0 {
			pSelectObject.Call(b.hdc, b.oldBmp)
		}
		if b.bmp != 0 {
			pDeleteObject.Call(b.bmp)
		}
		pDeleteDC.Call(b.hdc)
	}
	*b = backBuffer{}
}

type gdiCanvas struct {
	hdc   uintptr
	fonts *fontSet
	gfx   uintptr
	brush uintptr
	path  uintptr
}

func newGDICanvas(hdc uintptr, fonts *fontSet) *gdiCanvas {
	var gfx, brush, path uintptr
	pGdipCreateFromHDC.Call(hdc, uintptr(unsafe.Pointer(&gfx)))
	if gfx == 0 {
		return nil
	}
	pGdipSetSmoothingMode.Call(gfx, smoothingModeAntiAlias)
	pGdipSetInterpolationMode.Call(gfx, interpolationModeHighQualBC)
	pGdipSetPixelOffsetMode.Call(gfx, pixelOffsetModeHalf)
	pGdipCreateSolidFill.Call(0xff000000, uintptr(unsafe.Pointer(&brush)))
	pGdipCreatePath.Call(fillModeWinding, uintptr(unsafe.Pointer(&path)))
	return &gdiCanvas{hdc: hdc, fonts: fonts, gfx: gfx, brush: brush, path: path}
}

func (c *gdiCanvas) close() {
	if c == nil {
		return
	}
	if c.path != 0 {
		pGdipDeletePath.Call(c.path)
	}
	if c.brush != 0 {
		pGdipDeleteBrush.Call(c.brush)
	}
	if c.gfx != 0 {
		pGdipDeleteGraphics.Call(c.gfx)
	}
}

func (c *gdiCanvas) setColor(col color.NRGBA) {
	pGdipSetSolidFillColor.Call(c.brush, uintptr(argb(col)))
}

func (c *gdiCanvas) FillRect(r core.Rect, col color.NRGBA) {
	if r.W() <= 0 || r.H() <= 0 {
		return
	}
	c.setColor(col)
	pGdipFillRectangleI.Call(c.gfx, c.brush, uintptr(r.L), uintptr(r.T), uintptr(r.W()), uintptr(r.H()))
}

func (c *gdiCanvas) FillEllipse(r core.Rect, col color.NRGBA) {
	if r.W() <= 0 || r.H() <= 0 {
		return
	}
	c.setColor(col)
	pGdipFillEllipseI.Call(c.gfx, c.brush, uintptr(r.L), uintptr(r.T), uintptr(r.W()), uintptr(r.H()))
}

func (c *gdiCanvas) FillPolygon(pts []ui.Point, col color.NRGBA) {
	if len(pts) < 3 {
		return
	}
	c.setColor(col)
	var stackBuf [8]gpPoint
	dst := stackBuf[:0]
	if len(pts) > len(stackBuf) {
		dst = make([]gpPoint, 0, len(pts))
	}
	for _, pt := range pts {
		dst = append(dst, gpPoint{X: pt.X, Y: pt.Y})
	}
	pGdipFillPolygonI.Call(c.gfx, c.brush, uintptr(unsafe.Pointer(&dst[0])), uintptr(len(dst)), fillModeWinding)
}

func (c *gdiCanvas) buildRoundRectPath(r core.Rect, radius int) {
	pGdipResetPath.Call(c.path)
	w, h := r.W(), r.H()
	if w <= 0 || h <= 0 {
		return
	}
	rad := min(radius, min(w, h)/2)
	if rad <= 0 {
		pts := [4]gpPoint{
			{int32(r.L), int32(r.T)},
			{int32(r.R), int32(r.T)},
			{int32(r.R), int32(r.B)},
			{int32(r.L), int32(r.B)},
		}
		pGdipAddPathPolygonI.Call(c.path, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
		return
	}

	k := int(math.Round(float64(rad) * 0.55228475))
	l, t, ri, b := r.L, r.T, r.R, r.B

	pGdipStartPathFigure.Call(c.path)
	seg1 := [4]gpPoint{{int32(l), int32(t + rad)}, {int32(l), int32(t + rad - k)}, {int32(l + rad - k), int32(t)}, {int32(l + rad), int32(t)}}
	pGdipAddPathBeziersI.Call(c.path, uintptr(unsafe.Pointer(&seg1[0])), 4)

	seg2 := [4]gpPoint{{int32(ri - rad), int32(t)}, {int32(ri - rad + k), int32(t)}, {int32(ri), int32(t + rad - k)}, {int32(ri), int32(t + rad)}}
	pGdipAddPathBeziersI.Call(c.path, uintptr(unsafe.Pointer(&seg2[0])), 4)

	seg3 := [4]gpPoint{{int32(ri), int32(b - rad)}, {int32(ri), int32(b - rad + k)}, {int32(ri - rad + k), int32(b)}, {int32(ri - rad), int32(b)}}
	pGdipAddPathBeziersI.Call(c.path, uintptr(unsafe.Pointer(&seg3[0])), 4)

	seg4 := [4]gpPoint{{int32(l + rad), int32(b)}, {int32(l + rad - k), int32(b)}, {int32(l), int32(b - rad + k)}, {int32(l), int32(b - rad)}}
	pGdipAddPathBeziersI.Call(c.path, uintptr(unsafe.Pointer(&seg4[0])), 4)
	pGdipClosePathFigure.Call(c.path)
}

func (c *gdiCanvas) FillRoundRect(r core.Rect, radius int, col color.NRGBA) {
	if r.W() <= 0 || r.H() <= 0 {
		return
	}
	c.buildRoundRectPath(r, radius)
	c.setColor(col)
	pGdipFillPath.Call(c.gfx, c.brush, c.path)
}

func (c *gdiCanvas) ClipRect(r core.Rect) {
	c.ClipRoundRect(r, 0)
}

func (c *gdiCanvas) ClipRoundRect(r core.Rect, radius int) {
	c.buildRoundRectPath(r, radius)
	pGdipSetClipPath.Call(c.gfx, c.path, combineModeReplace)
}

func (c *gdiCanvas) ResetClip() {
	pGdipResetClip.Call(c.gfx)
}

func (c *gdiCanvas) DrawImage(img ui.Image, r core.Rect) {
	bmp, ok := img.(*Bitmap)
	if !ok || bmp == nil || bmp.handle == 0 || r.W() <= 0 || r.H() <= 0 {
		return
	}
	pGdipDrawImageRectI.Call(c.gfx, bmp.handle, uintptr(r.L), uintptr(r.T), uintptr(r.W()), uintptr(r.H()))
}

func (c *gdiCanvas) DrawText(role ui.FontRole, r core.Rect, txt string, col color.NRGBA, align ui.TextAlign) {
	if txt == "" || r.W() <= 0 || r.H() <= 0 {
		return
	}
	u16, err := syscall.UTF16FromString(txt)
	if err != nil || len(u16) <= 1 {
		return
	}
	flags := uint32(dtLeft)
	switch align {
	case ui.AlignCenter:
		flags = dtCenter
	case ui.AlignRight:
		flags = dtRight
	}
	oldFont, _, _ := pSelectObject.Call(c.hdc, c.fonts.forRole(role))
	pSetBkMode.Call(c.hdc, transparentBk)
	pSetTextColor.Call(c.hdc, uintptr(colorref(col)))
	wrc := winRect{int32(r.L), int32(r.T), int32(r.R), int32(r.B)}
	pDrawTextW.Call(
		c.hdc,
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(len(u16)-1),
		uintptr(unsafe.Pointer(&wrc)),
		uintptr(flags|dtVCenter|dtSingleLine|dtEndEllipsis|dtNoPrefix),
	)
	if oldFont != 0 {
		pSelectObject.Call(c.hdc, oldFont)
	}
}

func (c *gdiCanvas) MeasureText(role ui.FontRole, txt string) int {
	if txt == "" {
		return 0
	}
	u16, err := syscall.UTF16FromString(txt)
	if err != nil || len(u16) <= 1 {
		return 0
	}
	oldFont, _, _ := pSelectObject.Call(c.hdc, c.fonts.forRole(role))
	wrc := winRect{}
	pDrawTextW.Call(
		c.hdc,
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(len(u16)-1),
		uintptr(unsafe.Pointer(&wrc)),
		uintptr(dtCalcRect|dtSingleLine|dtNoPrefix),
	)
	if oldFont != 0 {
		pSelectObject.Call(c.hdc, oldFont)
	}
	return int(wrc.R - wrc.L)
}
