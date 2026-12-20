//go:build linux

package gtk4

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"runtime"

	"github.com/dlcuy22/molow-simple/core"
	"github.com/dlcuy22/molow-simple/ui"
)

type fontSet struct {
	libs     *gtkLibs
	tab      uintptr
	title    uintptr
	artist   uintptr
	small    uintptr
	rowTitle uintptr
}

func newFontSet(libs *gtkLibs, families fontFamilies) fontSet {
	makeDesc := func(family string, px float64, weight int32) uintptr {
		d := libs.pangoFontDescNew()
		libs.pangoFontDescSetFamily(d, family)
		libs.pangoFontDescSetWeight(d, weight)
		libs.pangoFontDescSetAbsoluteSize(d, px*pangoScale)
		return d
	}
	return fontSet{
		libs:     libs,
		tab:      makeDesc(families.tab, 13, pangoWeightSemi),
		title:    makeDesc(families.title, 16, pangoWeightBold),
		artist:   makeDesc(families.artist, 13, pangoWeightMedium),
		small:    makeDesc(families.small, 12, pangoWeightMedium),
		rowTitle: makeDesc(families.rowTitle, 13, pangoWeightSemi),
	}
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
	if f.libs == nil {
		return
	}
	for _, p := range []*uintptr{&f.tab, &f.title, &f.artist, &f.small, &f.rowTitle} {
		if *p != 0 {
			f.libs.pangoFontDescFree(*p)
			*p = 0
		}
	}
}

type coverImage struct {
	libs    *gtkLibs
	surface uintptr
	// pix backs the Cairo image surface and must stay alive until surface is destroyed.
	pix  []byte
	w, h int
}

func (c *coverImage) Dispose() {
	if c == nil {
		return
	}
	if c.surface != 0 && c.libs != nil {
		c.libs.cairoSurfaceDestroy(c.surface)
		c.surface = 0
	}
	c.pix = nil
}

// encodeARGB32 center-crops src to a square and encodes premultiplied native-endian ARGB32 pixels.
func encodeARGB32(src image.Image) (pix []byte, w, h int) {
	if src == nil {
		return nil, 0, 0
	}
	bounds := core.CenterSquareCrop(src.Bounds())
	w, h = bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return nil, 0, 0
	}
	stride := w * 4
	pix = make([]byte, stride*h)
	for y := range h {
		rowOff := y * stride
		for x := range w {
			r, g, b, a := src.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			argb := (a>>8)<<24 | (r>>8)<<16 | (g>>8)<<8 | (b >> 8)
			binary.NativeEndian.PutUint32(pix[rowOff+x*4:], argb)
		}
	}
	return pix, w, h
}

func newCoverImage(libs *gtkLibs, src image.Image) *coverImage {
	pix, w, h := encodeARGB32(src)
	if len(pix) == 0 {
		return nil
	}
	surf := libs.cairoImageSurfaceCreateForData(&pix[0], cairoFormatARGB32, int32(w), int32(h), int32(w*4))
	if surf == 0 {
		return nil
	}
	return &coverImage{libs: libs, surface: surf, pix: pix, w: w, h: h}
}

type cairoCanvas struct {
	libs      *gtkLibs
	cr        uintptr
	layout    uintptr
	fonts     *fontSet
	clipDepth int
}

func newCairoCanvas(libs *gtkLibs, cr, layout uintptr, fonts *fontSet) *cairoCanvas {
	return &cairoCanvas{
		libs:   libs,
		cr:     cr,
		layout: layout,
		fonts:  fonts,
	}
}

func (c *cairoCanvas) finish() {
	for c.clipDepth > 0 {
		c.libs.cairoRestore(c.cr)
		c.clipDepth--
	}
}

func (c *cairoCanvas) setColor(col color.NRGBA) {
	c.libs.cairoSetSourceRGBA(
		c.cr,
		float64(col.R)/255.0,
		float64(col.G)/255.0,
		float64(col.B)/255.0,
		float64(col.A)/255.0,
	)
}

func (c *cairoCanvas) roundRectPath(r core.Rect, radius int) {
	l := float64(r.L)
	t := float64(r.T)
	w := float64(r.W())
	h := float64(r.H())
	rad := float64(min(radius, min(r.W(), r.H())/2))

	c.libs.cairoNewPath(c.cr)
	if rad <= 0 {
		c.libs.cairoRectangle(c.cr, l, t, w, h)
		return
	}
	const halfPi = math.Pi / 2
	c.libs.cairoArc(c.cr, l+w-rad, t+rad, rad, -halfPi, 0)
	c.libs.cairoArc(c.cr, l+w-rad, t+h-rad, rad, 0, halfPi)
	c.libs.cairoArc(c.cr, l+rad, t+h-rad, rad, halfPi, math.Pi)
	c.libs.cairoArc(c.cr, l+rad, t+rad, rad, math.Pi, 3*halfPi)
	c.libs.cairoClosePath(c.cr)
}

func (c *cairoCanvas) FillRect(r core.Rect, col color.NRGBA) {
	if r.W() <= 0 || r.H() <= 0 {
		return
	}
	c.setColor(col)
	c.libs.cairoRectangle(c.cr, float64(r.L), float64(r.T), float64(r.W()), float64(r.H()))
	c.libs.cairoFill(c.cr)
}

func (c *cairoCanvas) FillRoundRect(r core.Rect, radius int, col color.NRGBA) {
	if r.W() <= 0 || r.H() <= 0 {
		return
	}
	c.roundRectPath(r, radius)
	c.setColor(col)
	c.libs.cairoFill(c.cr)
}

func (c *cairoCanvas) FillEllipse(r core.Rect, col color.NRGBA) {
	w, h := r.W(), r.H()
	if w <= 0 || h <= 0 {
		return
	}
	cx := float64(r.L) + float64(w)/2.0
	cy := float64(r.T) + float64(h)/2.0
	c.libs.cairoSave(c.cr)
	c.libs.cairoTranslate(c.cr, cx, cy)
	c.libs.cairoScale(c.cr, float64(w)/2.0, float64(h)/2.0)
	c.libs.cairoNewPath(c.cr)
	c.libs.cairoArc(c.cr, 0, 0, 1, 0, 2*math.Pi)
	c.libs.cairoRestore(c.cr)
	c.setColor(col)
	c.libs.cairoFill(c.cr)
}

func (c *cairoCanvas) FillPolygon(pts []ui.Point, col color.NRGBA) {
	if len(pts) < 3 {
		return
	}
	c.libs.cairoNewPath(c.cr)
	c.libs.cairoMoveTo(c.cr, float64(pts[0].X), float64(pts[0].Y))
	for _, pt := range pts[1:] {
		c.libs.cairoLineTo(c.cr, float64(pt.X), float64(pt.Y))
	}
	c.libs.cairoClosePath(c.cr)
	c.setColor(col)
	c.libs.cairoFill(c.cr)
}

// ClipRect pushes a clip region via cairo_save because cairo_reset_clip would
// also clear the damage clip installed by GTK before the draw callback.
func (c *cairoCanvas) ClipRect(r core.Rect) {
	c.libs.cairoSave(c.cr)
	c.clipDepth++
	c.libs.cairoNewPath(c.cr)
	c.libs.cairoRectangle(c.cr, float64(r.L), float64(r.T), float64(r.W()), float64(r.H()))
	c.libs.cairoClip(c.cr)
}

func (c *cairoCanvas) ClipRoundRect(r core.Rect, radius int) {
	c.libs.cairoSave(c.cr)
	c.clipDepth++
	c.roundRectPath(r, radius)
	c.libs.cairoClip(c.cr)
}

func (c *cairoCanvas) ResetClip() {
	if c.clipDepth > 0 {
		c.libs.cairoRestore(c.cr)
		c.clipDepth--
	}
}

func (c *cairoCanvas) DrawImage(img ui.Image, r core.Rect) {
	ci, ok := img.(*coverImage)
	if !ok || ci == nil || ci.surface == 0 || r.W() <= 0 || r.H() <= 0 {
		return
	}
	c.libs.cairoSave(c.cr)
	c.libs.cairoTranslate(c.cr, float64(r.L), float64(r.T))
	c.libs.cairoScale(c.cr, float64(r.W())/float64(ci.w), float64(r.H())/float64(ci.h))
	c.libs.cairoSetSourceSurface(c.cr, ci.surface, 0, 0)
	if pat := c.libs.cairoGetSource(c.cr); pat != 0 {
		c.libs.cairoPatternSetFilter(pat, cairoFilterGood)
	}
	c.libs.cairoRectangle(c.cr, 0, 0, float64(ci.w), float64(ci.h))
	c.libs.cairoFill(c.cr)
	c.libs.cairoRestore(c.cr)
	runtime.KeepAlive(ci.pix)
}

func (c *cairoCanvas) DrawText(role ui.FontRole, r core.Rect, text string, col color.NRGBA, align ui.TextAlign) {
	if text == "" || r.W() <= 0 || r.H() <= 0 || c.layout == 0 {
		return
	}
	pa := int32(pangoAlignLeft)
	switch align {
	case ui.AlignCenter:
		pa = pangoAlignCenter
	case ui.AlignRight:
		pa = pangoAlignRight
	}
	c.libs.pangoLayoutSetFontDesc(c.layout, c.fonts.forRole(role))
	c.libs.pangoLayoutSetSingleParagraphMode(c.layout, 1)
	c.libs.pangoLayoutSetWidth(c.layout, int32(r.W()*pangoScale))
	c.libs.pangoLayoutSetEllipsize(c.layout, pangoEllipsizeEnd)
	c.libs.pangoLayoutSetAlignment(c.layout, pa)
	c.libs.pangoLayoutSetText(c.layout, text, int32(len(text)))
	c.libs.pangoCairoUpdateLayout(c.cr, c.layout)

	var tw, th int32
	c.libs.pangoLayoutGetPixelSize(c.layout, &tw, &th)
	// Snap y to a whole pixel so thin horizontal strokes do not split across rows.
	y := math.Round(float64(r.T) + float64(r.H()-int(th))/2.0)

	c.libs.cairoMoveTo(c.cr, float64(r.L), y)
	c.setColor(col)
	c.libs.pangoCairoShowLayout(c.cr, c.layout)
}

func (c *cairoCanvas) MeasureText(role ui.FontRole, text string) int {
	if text == "" || c.layout == 0 {
		return 0
	}
	c.libs.pangoLayoutSetFontDesc(c.layout, c.fonts.forRole(role))
	c.libs.pangoLayoutSetSingleParagraphMode(c.layout, 1)
	c.libs.pangoLayoutSetWidth(c.layout, -1)
	c.libs.pangoLayoutSetEllipsize(c.layout, pangoEllipsizeNone)
	c.libs.pangoLayoutSetAlignment(c.layout, pangoAlignLeft)
	c.libs.pangoLayoutSetText(c.layout, text, int32(len(text)))
	c.libs.pangoCairoUpdateLayout(c.cr, c.layout)

	var tw, th int32
	c.libs.pangoLayoutGetPixelSize(c.layout, &tw, &th)
	return int(tw)
}
