//go:build windows

package overlay

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"syscall"
	"unsafe"
)

type roundedKey struct {
	w, h, radius int
}

// gpImage is one decoded cover converted to a premultiplied GDI+ bitmap.
// rounded holds antialiased corner masks cached by destination size.
type gpImage struct {
	bmp     uintptr
	w, h    int
	rounded map[roundedKey]*gpImage
}

func (*gpImage) overlayImage() {}

func (g *gpImage) close() {
	if g == nil {
		return
	}
	for _, child := range g.rounded {
		child.close()
	}
	g.rounded = nil
	if g.bmp != 0 {
		pGdipDisposeImage.Call(g.bmp)
		g.bmp = 0
	}
}

func centerSquare(b image.Rectangle) image.Rectangle {
	dx, dy := b.Dx(), b.Dy()
	if dx > dy {
		off := (dx - dy) / 2
		b.Min.X += off
		b.Max.X = b.Min.X + dy
	} else if dy > dx {
		off := (dy - dx) / 2
		b.Min.Y += off
		b.Max.Y = b.Min.Y + dx
	}
	return b
}

func newGPImage(src image.Image) *gpImage {
	if src == nil {
		return nil
	}
	bounds := centerSquare(src.Bounds())
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}

	var bmp uintptr
	status, _, _ := pGdipCreateBitmapFromScan0.Call(
		uintptr(w), uintptr(h), 0, pixelFormat32bppPARGB, 0, uintptr(unsafe.Pointer(&bmp)),
	)
	if status != 0 || bmp == 0 {
		return nil
	}

	rc := gpRect{0, 0, int32(w), int32(h)}
	var bd gpBitmapData
	status, _, _ = pGdipBitmapLockBits.Call(
		bmp,
		uintptr(unsafe.Pointer(&rc)),
		imageLockModeWrite,
		pixelFormat32bppPARGB,
		uintptr(unsafe.Pointer(&bd)),
	)
	if status != 0 || bd.Scan0 == 0 {
		pGdipDisposeImage.Call(bmp)
		return nil
	}

	row := make([]byte, w*4)
	for y := range h {
		for x := range w {
			r, g, b, a := src.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			off := x * 4
			row[off+0] = byte(b >> 8)
			row[off+1] = byte(g >> 8)
			row[off+2] = byte(r >> 8)
			row[off+3] = byte(a >> 8)
		}
		writeBits(bd.Scan0+uintptr(y*int(bd.Stride)), row)
	}
	pGdipBitmapUnlockBits.Call(bmp, uintptr(unsafe.Pointer(&bd)))

	return &gpImage{bmp: bmp, w: w, h: h}
}

func writeBits(dst uintptr, src []byte) {
	if len(src) == 0 {
		return
	}
	pRtlMoveMemory.Call(dst, uintptr(unsafe.Pointer(&src[0])), uintptr(len(src)))
}

type gdiRenderer struct {
	token uintptr

	target           uintptr
	gfx              uintptr
	targetW, targetH int

	screenDC uintptr
	memDC    uintptr
	dib      uintptr
	oldBmp   uintptr
	dibBits  uintptr
	dibW     int
	dibH     int

	brush  uintptr
	path   uintptr
	format uintptr

	fontTitle      uintptr
	fontBody       uintptr
	fontNextTitle  uintptr
	fontNextArtist uintptr
	fontScale      float64
}

func newGDIRenderer() (*gdiRenderer, error) {
	token, ok := startupGdiplus()
	if !ok {
		return nil, errors.New("gdiplus startup failed")
	}
	r := &gdiRenderer{token: token}

	memDC, _, _ := pCreateCompatibleDC.Call(0)
	if memDC == 0 {
		r.close()
		return nil, errors.New("CreateCompatibleDC failed")
	}
	r.memDC = memDC

	screenDC, _, _ := pGetDC.Call(0)
	if screenDC == 0 {
		r.close()
		return nil, errors.New("GetDC failed")
	}
	r.screenDC = screenDC

	if status, _, _ := pGdipCreateSolidFill.Call(0, uintptr(unsafe.Pointer(&r.brush))); status != 0 || r.brush == 0 {
		r.close()
		return nil, errors.New("GdipCreateSolidFill failed")
	}
	if status, _, _ := pGdipCreatePath.Call(fillModeWinding, uintptr(unsafe.Pointer(&r.path))); status != 0 || r.path == 0 {
		r.close()
		return nil, errors.New("GdipCreatePath failed")
	}
	if status, _, _ := pGdipCreateStringFormat.Call(0, 0, uintptr(unsafe.Pointer(&r.format))); status != 0 || r.format == 0 {
		r.close()
		return nil, errors.New("GdipCreateStringFormat failed")
	}
	pGdipSetStringFormatFlags.Call(r.format, stringFormatFlagsNoWrap)
	pGdipSetStringFormatTrimming.Call(r.format, stringTrimmingEllipsisChar)
	pGdipSetStringFormatAlign.Call(r.format, stringAlignmentNear)
	pGdipSetStringFormatLineAlign.Call(r.format, stringAlignmentCenter)

	return r, nil
}

func (r *gdiRenderer) close() {
	if r == nil {
		return
	}
	r.deleteFonts()
	if r.format != 0 {
		pGdipDeleteStringFormat.Call(r.format)
		r.format = 0
	}
	if r.path != 0 {
		pGdipDeletePath.Call(r.path)
		r.path = 0
	}
	if r.brush != 0 {
		pGdipDeleteBrush.Call(r.brush)
		r.brush = 0
	}
	if r.gfx != 0 {
		pGdipDeleteGraphics.Call(r.gfx)
		r.gfx = 0
	}
	if r.target != 0 {
		pGdipDisposeImage.Call(r.target)
		r.target = 0
	}
	if r.dib != 0 {
		if r.oldBmp != 0 {
			pSelectObject.Call(r.memDC, r.oldBmp)
		}
		pDeleteObject.Call(r.dib)
		r.dib = 0
		r.oldBmp = 0
		r.dibBits = 0
	}
	if r.memDC != 0 {
		pDeleteDC.Call(r.memDC)
		r.memDC = 0
	}
	if r.screenDC != 0 {
		pReleaseDC.Call(0, r.screenDC)
		r.screenDC = 0
	}
	if r.token != 0 {
		pGdiplusShutdown.Call(r.token)
		r.token = 0
	}
}

func (r *gdiRenderer) deleteFonts() {
	for _, f := range []*uintptr{&r.fontTitle, &r.fontBody, &r.fontNextTitle, &r.fontNextArtist} {
		if *f != 0 {
			pGdipDeleteFont.Call(*f)
			*f = 0
		}
	}
	r.fontScale = 0
}

func (r *gdiRenderer) ensureFonts(scale float64) {
	if scale <= 0 {
		scale = 1
	}
	if r.fontTitle != 0 && math.Abs(r.fontScale-scale) < 0.01 {
		return
	}
	r.deleteFonts()
	r.fontTitle = newGPFont(r.screenDC, int(math.Round(titleFontSize*scale)), 700)
	r.fontBody = newGPFont(r.screenDC, int(math.Round(bodyFontSize*scale)), 400)
	r.fontNextTitle = newGPFont(r.screenDC, int(math.Round(nextTitleFont*scale)), 700)
	r.fontNextArtist = newGPFont(r.screenDC, int(math.Round(nextArtistFont*scale)), 400)
	if r.fontTitle == 0 {
		r.fontTitle = r.fontBody
	}
	if r.fontNextTitle == 0 {
		r.fontNextTitle = r.fontBody
	}
	if r.fontNextArtist == 0 {
		r.fontNextArtist = r.fontBody
	}
	r.fontScale = scale
}

func newGPFont(hdc uintptr, heightPx int, weight int32) uintptr {
	if heightPx < 1 {
		heightPx = 1
	}
	lf := logFontW{
		height:  -int32(heightPx),
		weight:  weight,
		charSet: 1,
		quality: 4,
	}
	face, _ := syscall.UTF16FromString("Segoe UI")
	copy(lf.faceName[:], face)

	var font uintptr
	status, _, _ := pGdipCreateFontFromLogfontW.Call(hdc, uintptr(unsafe.Pointer(&lf)), uintptr(unsafe.Pointer(&font)))
	if status != 0 || font == 0 {
		return 0
	}
	return font
}

func (r *gdiRenderer) fontFor(role FontRole) uintptr {
	switch role {
	case FontTitle:
		return r.fontTitle
	case FontNextTitle:
		return r.fontNextTitle
	case FontNextArtist:
		return r.fontNextArtist
	default:
		return r.fontBody
	}
}

func (r *gdiRenderer) ensureTarget(w, h int) error {
	if w <= 0 || h <= 0 {
		return errors.New("empty target")
	}
	if r.target != 0 && r.targetW == w && r.targetH == h {
		return nil
	}
	if r.gfx != 0 {
		pGdipDeleteGraphics.Call(r.gfx)
		r.gfx = 0
	}
	if r.target != 0 {
		pGdipDisposeImage.Call(r.target)
		r.target = 0
	}
	var bmp uintptr
	status, _, _ := pGdipCreateBitmapFromScan0.Call(
		uintptr(w), uintptr(h), 0, pixelFormat32bppARGB, 0, uintptr(unsafe.Pointer(&bmp)),
	)
	if status != 0 || bmp == 0 {
		return fmt.Errorf("GdipCreateBitmapFromScan0 status %d", status)
	}
	var gfx uintptr
	status, _, _ = pGdipGetImageGraphicsCtx.Call(bmp, uintptr(unsafe.Pointer(&gfx)))
	if status != 0 || gfx == 0 {
		pGdipDisposeImage.Call(bmp)
		return fmt.Errorf("GdipGetImageGraphicsContext status %d", status)
	}
	r.target = bmp
	r.gfx = gfx
	r.targetW, r.targetH = w, h
	pGdipSetSmoothingMode.Call(gfx, smoothingModeAntiAlias)
	pGdipSetInterpolationMode.Call(gfx, interpolationModeHighQualBC)
	pGdipSetPixelOffsetMode.Call(gfx, pixelOffsetModeHalf)
	pGdipSetTextRenderingHint.Call(gfx, textRenderingHintAntiAlias)
	pGdipSetCompositingMode.Call(gfx, 0)

	if r.dib != 0 {
		if r.oldBmp != 0 {
			pSelectObject.Call(r.memDC, r.oldBmp)
		}
		pDeleteObject.Call(r.dib)
		r.dib = 0
		r.oldBmp = 0
		r.dibBits = 0
	}

	bi := bitmapInfo{
		bmiHeader: bitmapInfoHeader{
			biSize:     uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			biWidth:    int32(w),
			biHeight:   -int32(h),
			biPlanes:   1,
			biBitCount: 32,
		},
	}
	var bits unsafe.Pointer
	dib, _, _ := pCreateDIBSection.Call(
		r.memDC,
		uintptr(unsafe.Pointer(&bi)),
		0,
		uintptr(unsafe.Pointer(&bits)),
		0, 0,
	)
	if dib == 0 || bits == nil {
		return errors.New("CreateDIBSection failed")
	}
	old, _, _ := pSelectObject.Call(r.memDC, dib)
	r.dib = dib
	r.oldBmp = old
	r.dibBits = uintptr(bits)
	r.dibW, r.dibH = w, h

	return nil
}

// draw renders one frame and copies the premultiplied result into the layered
// window DIB. present must be called afterward to publish it.
func (r *gdiRenderer) draw(m Model, l Layout, covers Covers) error {
	r.ensureFonts(l.Scale)
	if err := r.ensureTarget(l.Width, l.Height); err != nil {
		return err
	}
	// Clear to fully transparent before painting the card.
	pGdipGraphicsClear.Call(r.gfx, 0)

	c := &gdiCanvas{r: r}
	Render(c, m, l, covers)

	rc := gpRect{0, 0, int32(l.Width), int32(l.Height)}
	var bd gpBitmapData
	status, _, _ := pGdipBitmapLockBits.Call(
		r.target,
		uintptr(unsafe.Pointer(&rc)),
		imageLockModeRead,
		pixelFormat32bppARGB,
		uintptr(unsafe.Pointer(&bd)),
	)
	if status != 0 || bd.Scan0 == 0 {
		return fmt.Errorf("GdipBitmapLockBits status %d", status)
	}
	rowBytes := l.Width * 4
	raw := make([]byte, int(bd.Stride)*l.Height)
	pRtlMoveMemory.Call(uintptr(unsafe.Pointer(&raw[0])), bd.Scan0, uintptr(len(raw)))
	row := make([]byte, rowBytes)
	for y := range l.Height {
		so := y * int(bd.Stride)
		for x := 0; x < rowBytes; x += 4 {
			a := uint32(raw[so+x+3])
			row[x+0] = byte(uint32(raw[so+x+0]) * a / 255)
			row[x+1] = byte(uint32(raw[so+x+1]) * a / 255)
			row[x+2] = byte(uint32(raw[so+x+2]) * a / 255)
			row[x+3] = byte(a)
		}
		writeBits(r.dibBits+uintptr(y*rowBytes), row)
	}
	pGdipBitmapUnlockBits.Call(r.target, uintptr(unsafe.Pointer(&bd)))

	return nil
}

func (r *gdiRenderer) present(hwnd uintptr) {
	if hwnd == 0 || r.memDC == 0 || r.dib == 0 {
		return
	}
	size := winSize{CX: int32(r.dibW), CY: int32(r.dibH)}
	blend := blendFunction{
		blendOp:             acSrcOver,
		sourceConstantAlpha: 255,
		alphaFormat:         acSrcAlpha,
	}
	ptSrc := winPoint{}
	pUpdateLayeredWindow.Call(
		hwnd,
		0, // screen DC
		0, // keep current window position
		uintptr(unsafe.Pointer(&size)),
		r.memDC,
		uintptr(unsafe.Pointer(&ptSrc)),
		0,
		uintptr(unsafe.Pointer(&blend)),
		ulwAlpha,
	)
}

type gdiCanvas struct {
	r          *gdiRenderer
	hasClip    bool
	clipRadius float64
}

func argb(c color.NRGBA) uint32 {
	return uint32(c.A)<<24 | uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B)
}

func (c *gdiCanvas) setColor(col color.NRGBA) {
	pGdipSetSolidFillColor.Call(c.r.brush, uintptr(argb(col)))
}

func (r *gdiRenderer) buildRoundRectPath(rect Rect, radius float64) {
	pGdipResetPath.Call(r.path)
	w, h := rect.W(), rect.H()
	if w <= 0 || h <= 0 {
		return
	}
	rad := int(math.Round(radius))
	if rad > min(w, h)/2 {
		rad = min(w, h) / 2
	}
	l, t, ri, b := float64(rect.L), float64(rect.T), float64(rect.R), float64(rect.B)
	if rad <= 0 {
		pts := [4]gpPoint{
			{int32(rect.L), int32(rect.T)},
			{int32(rect.R), int32(rect.T)},
			{int32(rect.R), int32(rect.B)},
			{int32(rect.L), int32(rect.B)},
		}
		pGdipAddPathPolygonI.Call(r.path, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
		return
	}

	k := math.Round(float64(rad) * 0.55228475)
	pt := func(x, y float64) gpPoint { return gpPoint{X: int32(math.Round(x)), Y: int32(math.Round(y))} }

	pGdipStartPathFigure.Call(r.path)
	seg1 := [4]gpPoint{pt(l, t+float64(rad)), pt(l, t+float64(rad)-k), pt(l+float64(rad)-k, t), pt(l+float64(rad), t)}
	pGdipAddPathBeziersI.Call(r.path, uintptr(unsafe.Pointer(&seg1[0])), 4)
	seg2 := [4]gpPoint{pt(ri-float64(rad), t), pt(ri-float64(rad)+k, t), pt(ri, t+float64(rad)-k), pt(ri, t+float64(rad))}
	pGdipAddPathBeziersI.Call(r.path, uintptr(unsafe.Pointer(&seg2[0])), 4)
	seg3 := [4]gpPoint{pt(ri, b-float64(rad)), pt(ri, b-float64(rad)+k), pt(ri-float64(rad)+k, b), pt(ri-float64(rad), b)}
	pGdipAddPathBeziersI.Call(r.path, uintptr(unsafe.Pointer(&seg3[0])), 4)
	seg4 := [4]gpPoint{pt(l+float64(rad), b), pt(l+float64(rad)-k, b), pt(l, b-float64(rad)+k), pt(l, b-float64(rad))}
	pGdipAddPathBeziersI.Call(r.path, uintptr(unsafe.Pointer(&seg4[0])), 4)
	pGdipClosePathFigure.Call(r.path)
}

func (c *gdiCanvas) FillRoundRect(rect Rect, radius float64, col color.NRGBA) {
	if rect.W() <= 0 || rect.H() <= 0 {
		return
	}
	c.setColor(col)
	if int(math.Round(radius)) <= 0 {
		pGdipFillRectangleI.Call(c.r.gfx, c.r.brush, uintptr(rect.L), uintptr(rect.T), uintptr(rect.W()), uintptr(rect.H()))
		return
	}
	c.r.buildRoundRectPath(rect, radius)
	pGdipFillPath.Call(c.r.gfx, c.r.brush, c.r.path)
}

func (c *gdiCanvas) ClipRoundRect(_ Rect, radius float64) {
	c.hasClip = true
	c.clipRadius = radius
}

func (c *gdiCanvas) ResetClip() {
	c.hasClip = false
}

func (c *gdiCanvas) DrawImage(img Image, dst Rect) {
	gi, ok := img.(*gpImage)
	if !ok || gi == nil || gi.bmp == 0 {
		return
	}
	if c.hasClip {
		if rounded := c.r.roundedImage(gi, dst, c.clipRadius); rounded != nil {
			gi = rounded
		}
	}
	pGdipDrawImageRectRectI.Call(
		c.r.gfx,
		gi.bmp,
		uintptr(dst.L), uintptr(dst.T), uintptr(dst.W()), uintptr(dst.H()),
		0, 0, uintptr(gi.w), uintptr(gi.h),
		unitPixel, 0, 0, 0,
	)
}

// roundedImage returns a destination-sized copy of src with an antialiased
// rounded-rectangle alpha mask. GDI+ clip paths are pixel-aliased, so masking
// the image itself is what keeps the cover corners smooth.
func (r *gdiRenderer) roundedImage(src *gpImage, dst Rect, radius float64) *gpImage {
	w, h := dst.W(), dst.H()
	if w <= 0 || h <= 0 {
		return nil
	}
	rad := int(math.Round(radius))
	key := roundedKey{w: w, h: h, radius: rad}
	if cached, ok := src.rounded[key]; ok && cached != nil && cached.bmp != 0 {
		return cached
	}

	var cover uintptr
	status, _, _ := pGdipCreateBitmapFromScan0.Call(
		uintptr(w), uintptr(h), 0, pixelFormat32bppARGB, 0, uintptr(unsafe.Pointer(&cover)),
	)
	if status != 0 || cover == 0 {
		return nil
	}
	var gfx uintptr
	status, _, _ = pGdipGetImageGraphicsCtx.Call(cover, uintptr(unsafe.Pointer(&gfx)))
	if status != 0 || gfx == 0 {
		pGdipDisposeImage.Call(cover)
		return nil
	}
	pGdipGraphicsClear.Call(gfx, 0)
	pGdipSetSmoothingMode.Call(gfx, smoothingModeAntiAlias)
	pGdipSetInterpolationMode.Call(gfx, interpolationModeHighQualBC)
	pGdipSetPixelOffsetMode.Call(gfx, pixelOffsetModeHalf)
	pGdipDrawImageRectRectI.Call(
		gfx,
		src.bmp,
		0, 0, uintptr(w), uintptr(h),
		0, 0, uintptr(src.w), uintptr(src.h),
		unitPixel, 0, 0, 0,
	)
	pGdipDeleteGraphics.Call(gfx)

	var mask uintptr
	status, _, _ = pGdipCreateBitmapFromScan0.Call(
		uintptr(w), uintptr(h), 0, pixelFormat32bppARGB, 0, uintptr(unsafe.Pointer(&mask)),
	)
	if status != 0 || mask == 0 {
		pGdipDisposeImage.Call(cover)
		return nil
	}
	var mgfx uintptr
	status, _, _ = pGdipGetImageGraphicsCtx.Call(mask, uintptr(unsafe.Pointer(&mgfx)))
	if status != 0 || mgfx == 0 {
		pGdipDisposeImage.Call(mask)
		pGdipDisposeImage.Call(cover)
		return nil
	}
	pGdipGraphicsClear.Call(mgfx, 0)
	pGdipSetSmoothingMode.Call(mgfx, smoothingModeAntiAlias)
	pGdipSetPixelOffsetMode.Call(mgfx, pixelOffsetModeHalf)
	pGdipSetSolidFillColor.Call(r.brush, 0xFFFFFFFF)
	r.buildRoundRectPath(Rect{0, 0, w, h}, float64(rad))
	pGdipFillPath.Call(mgfx, r.brush, r.path)
	pGdipDeleteGraphics.Call(mgfx)

	rc := gpRect{0, 0, int32(w), int32(h)}
	var cbd, mbd gpBitmapData
	st1, _, _ := pGdipBitmapLockBits.Call(cover, uintptr(unsafe.Pointer(&rc)), imageLockModeRead|imageLockModeWrite, pixelFormat32bppARGB, uintptr(unsafe.Pointer(&cbd)))
	st2, _, _ := pGdipBitmapLockBits.Call(mask, uintptr(unsafe.Pointer(&rc)), imageLockModeRead, pixelFormat32bppARGB, uintptr(unsafe.Pointer(&mbd)))
	if st1 != 0 || st2 != 0 || cbd.Scan0 == 0 || mbd.Scan0 == 0 {
		if st1 == 0 {
			pGdipBitmapUnlockBits.Call(cover, uintptr(unsafe.Pointer(&cbd)))
		}
		if st2 == 0 {
			pGdipBitmapUnlockBits.Call(mask, uintptr(unsafe.Pointer(&mbd)))
		}
		pGdipDisposeImage.Call(mask)
		pGdipDisposeImage.Call(cover)
		return nil
	}
	rowBytes := w * 4
	coverRow := make([]byte, rowBytes)
	maskRow := make([]byte, rowBytes)
	for y := range h {
		pRtlMoveMemory.Call(uintptr(unsafe.Pointer(&coverRow[0])), cbd.Scan0+uintptr(y*int(cbd.Stride)), uintptr(rowBytes))
		pRtlMoveMemory.Call(uintptr(unsafe.Pointer(&maskRow[0])), mbd.Scan0+uintptr(y*int(mbd.Stride)), uintptr(rowBytes))
		for x := 0; x < rowBytes; x += 4 {
			ma := maskRow[x+3]
			if ma == 255 {
				continue
			}
			coverRow[x+3] = byte(uint32(coverRow[x+3]) * uint32(ma) / 255)
		}
		writeBits(cbd.Scan0+uintptr(y*int(cbd.Stride)), coverRow)
	}
	pGdipBitmapUnlockBits.Call(cover, uintptr(unsafe.Pointer(&cbd)))
	pGdipBitmapUnlockBits.Call(mask, uintptr(unsafe.Pointer(&mbd)))
	pGdipDisposeImage.Call(mask)

	rounded := &gpImage{bmp: cover, w: w, h: h}
	if src.rounded == nil {
		src.rounded = make(map[roundedKey]*gpImage)
	}
	src.rounded[key] = rounded
	return rounded
}

func (c *gdiCanvas) DrawText(role FontRole, rect Rect, text string, col color.NRGBA) {
	if text == "" || rect.W() <= 0 || rect.H() <= 0 {
		return
	}
	font := c.r.fontFor(role)
	if font == 0 {
		return
	}
	utf16, err := syscall.UTF16FromString(text)
	if err != nil || len(utf16) <= 1 {
		return
	}
	var lineH float32
	if status, _, _ := pGdipGetFontHeight.Call(font, c.r.gfx, uintptr(unsafe.Pointer(&lineH))); status != 0 || lineH <= 0 {
		lineH = float32(rect.H())
	}
	cy := float32(rect.T) + float32(rect.H())/2
	layout := gpRectF{
		X: float32(rect.L),
		Y: cy - lineH/2,
		W: float32(rect.W()),
		H: lineH + 2,
	}
	c.setColor(col)
	pGdipDrawString.Call(
		c.r.gfx,
		uintptr(unsafe.Pointer(&utf16[0])),
		uintptr(len(utf16)-1),
		font,
		uintptr(unsafe.Pointer(&layout)),
		c.r.format,
		c.r.brush,
	)
}
