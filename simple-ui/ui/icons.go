package ui

import (
	"image/color"
	"math"

	"github.com/dlcuy22/molow-simple/core"
)

// FillThickSegment draws a round-capped line segment onto c using filled polygons and end ellipses.
func FillThickSegment(c Canvas, x1, y1, x2, y2, radius float64, col color.NRGBA) {
	dx, dy := x2-x1, y2-y1
	length := math.Hypot(dx, dy)
	if length < 0.5 {
		cx := int(math.Round(x1))
		cy := int(math.Round(y1))
		ir := max(1, int(math.Round(radius)))
		c.FillEllipse(core.Rect{L: cx - ir, T: cy - ir, R: cx + ir, B: cy + ir}, col)
		return
	}
	nx, ny := -dy/length*radius, dx/length*radius
	pts := []Point{
		{int32(math.Round(x1 + nx)), int32(math.Round(y1 + ny))},
		{int32(math.Round(x2 + nx)), int32(math.Round(y2 + ny))},
		{int32(math.Round(x2 - nx)), int32(math.Round(y2 - ny))},
		{int32(math.Round(x1 - nx)), int32(math.Round(y1 - ny))},
	}
	c.FillPolygon(pts, col)

	ir := int(math.Round(radius))
	if ir >= 1 {
		c1x, c1y := int(math.Round(x1)), int(math.Round(y1))
		c2x, c2y := int(math.Round(x2)), int(math.Round(y2))
		c.FillEllipse(core.Rect{L: c1x - ir, T: c1y - ir, R: c1x + ir, B: c1y + ir}, col)
		c.FillEllipse(core.Rect{L: c2x - ir, T: c2y - ir, R: c2x + ir, B: c2y + ir}, col)
	}
}

// PaintPlayIcon draws a centered play triangle inside bounds.
func PaintPlayIcon(c Canvas, bounds core.Rect, size int, col color.NRGBA) {
	ox := bounds.L + (bounds.W()-size)/2
	oy := bounds.T + (bounds.H()-size)/2
	s := float64(size)
	pts := []Point{
		{int32(ox) + int32(math.Round(s*0.28)), int32(oy) + int32(math.Round(s*0.18))},
		{int32(ox) + int32(math.Round(s*0.80)), int32(oy) + int32(math.Round(s*0.50))},
		{int32(ox) + int32(math.Round(s*0.28)), int32(oy) + int32(math.Round(s*0.82))},
	}
	c.FillPolygon(pts, col)
}

// PaintPauseIcon draws two centered pause bars inside bounds.
func PaintPauseIcon(c Canvas, bounds core.Rect, size int, col color.NRGBA) {
	ox := bounds.L + (bounds.W()-size)/2
	oy := bounds.T + (bounds.H()-size)/2
	s := float64(size)
	barW := max(2, int(math.Round(s*0.19)))
	barH := int(math.Round(s * 0.62))
	y0 := oy + int(math.Round(s*0.19))
	x1 := ox + int(math.Round(s*0.24))
	x2 := ox + int(math.Round(s*0.57))
	rad := max(1, barW/3)
	c.FillRoundRect(core.Rect{L: x1, T: y0, R: x1 + barW, B: y0 + barH}, rad, col)
	c.FillRoundRect(core.Rect{L: x2, T: y0, R: x2 + barW, B: y0 + barH}, rad, col)
}

// PaintNextIcon draws a skip-next glyph inside bounds.
func PaintNextIcon(c Canvas, bounds core.Rect, size int, col color.NRGBA) {
	ox := bounds.L + (bounds.W()-size)/2
	oy := bounds.T + (bounds.H()-size)/2
	s := float64(size)
	pts := []Point{
		{int32(ox) + int32(math.Round(s*0.20)), int32(oy) + int32(math.Round(s*0.22))},
		{int32(ox) + int32(math.Round(s*0.64)), int32(oy) + int32(math.Round(s*0.50))},
		{int32(ox) + int32(math.Round(s*0.20)), int32(oy) + int32(math.Round(s*0.78))},
	}
	c.FillPolygon(pts, col)

	bx := ox + int(math.Round(s*0.68))
	bw := max(2, int(math.Round(s*0.12)))
	by := oy + int(math.Round(s*0.22))
	bh := int(math.Round(s * 0.56))
	c.FillRoundRect(core.Rect{L: bx, T: by, R: bx + bw, B: by + bh}, max(1, bw/2), col)
}

// PaintPrevIcon draws a skip-previous glyph inside bounds.
func PaintPrevIcon(c Canvas, bounds core.Rect, size int, col color.NRGBA) {
	ox := bounds.L + (bounds.W()-size)/2
	oy := bounds.T + (bounds.H()-size)/2
	s := float64(size)
	bx := ox + int(math.Round(s*0.20))
	bw := max(2, int(math.Round(s*0.12)))
	by := oy + int(math.Round(s*0.22))
	bh := int(math.Round(s * 0.56))
	c.FillRoundRect(core.Rect{L: bx, T: by, R: bx + bw, B: by + bh}, max(1, bw/2), col)

	pts := []Point{
		{int32(ox) + int32(math.Round(s*0.80)), int32(oy) + int32(math.Round(s*0.22))},
		{int32(ox) + int32(math.Round(s*0.36)), int32(oy) + int32(math.Round(s*0.50))},
		{int32(ox) + int32(math.Round(s*0.80)), int32(oy) + int32(math.Round(s*0.78))},
	}
	c.FillPolygon(pts, col)
}

// PaintShuffleIcon draws crossed shuffle arrows inside bounds.
func PaintShuffleIcon(c Canvas, bounds core.Rect, size int, col color.NRGBA) {
	ox := float64(bounds.L + (bounds.W()-size)/2)
	oy := float64(bounds.T + (bounds.H()-size)/2)
	s := float64(size)
	r := math.Max(1.0, s*0.048)

	FillThickSegment(c, ox+s*0.16, oy+s*0.30, ox+s*0.38, oy+s*0.30, r, col)
	FillThickSegment(c, ox+s*0.38, oy+s*0.30, ox+s*0.62, oy+s*0.70, r, col)
	FillThickSegment(c, ox+s*0.62, oy+s*0.70, ox+s*0.82, oy+s*0.70, r, col)

	FillThickSegment(c, ox+s*0.16, oy+s*0.70, ox+s*0.38, oy+s*0.70, r, col)
	FillThickSegment(c, ox+s*0.38, oy+s*0.70, ox+s*0.62, oy+s*0.30, r, col)
	FillThickSegment(c, ox+s*0.62, oy+s*0.30, ox+s*0.82, oy+s*0.30, r, col)

	ah := s * 0.14
	topArrow := []Point{
		{int32(math.Round(ox + s*0.88)), int32(math.Round(oy + s*0.30))},
		{int32(math.Round(ox + s*0.88 - ah)), int32(math.Round(oy + s*0.30 - ah*0.85))},
		{int32(math.Round(ox + s*0.88 - ah)), int32(math.Round(oy + s*0.30 + ah*0.85))},
	}
	botArrow := []Point{
		{int32(math.Round(ox + s*0.88)), int32(math.Round(oy + s*0.70))},
		{int32(math.Round(ox + s*0.88 - ah)), int32(math.Round(oy + s*0.70 - ah*0.85))},
		{int32(math.Round(ox + s*0.88 - ah)), int32(math.Round(oy + s*0.70 + ah*0.85))},
	}
	c.FillPolygon(topArrow, col)
	c.FillPolygon(botArrow, col)
}

// PaintRepeatIcon draws repeat arrows with an optional single-track marker inside bounds.
func PaintRepeatIcon(c Canvas, bounds core.Rect, size int, mode string, col color.NRGBA) {
	ox := float64(bounds.L + (bounds.W()-size)/2)
	oy := float64(bounds.T + (bounds.H()-size)/2)
	s := float64(size)
	r := math.Max(1.0, s*0.048)

	FillThickSegment(c, ox+s*0.18, oy+s*0.44, ox+s*0.18, oy+s*0.30, r, col)
	FillThickSegment(c, ox+s*0.18, oy+s*0.30, ox+s*0.78, oy+s*0.30, r, col)
	FillThickSegment(c, ox+s*0.82, oy+s*0.56, ox+s*0.82, oy+s*0.70, r, col)
	FillThickSegment(c, ox+s*0.82, oy+s*0.70, ox+s*0.22, oy+s*0.70, r, col)

	ah := s * 0.14
	topArrow := []Point{
		{int32(math.Round(ox + s*0.86)), int32(math.Round(oy + s*0.30))},
		{int32(math.Round(ox + s*0.86 - ah)), int32(math.Round(oy + s*0.30 - ah*0.85))},
		{int32(math.Round(ox + s*0.86 - ah)), int32(math.Round(oy + s*0.30 + ah*0.85))},
	}
	botArrow := []Point{
		{int32(math.Round(ox + s*0.14)), int32(math.Round(oy + s*0.70))},
		{int32(math.Round(ox + s*0.14 + ah)), int32(math.Round(oy + s*0.70 - ah*0.85))},
		{int32(math.Round(ox + s*0.14 + ah)), int32(math.Round(oy + s*0.70 + ah*0.85))},
	}
	c.FillPolygon(topArrow, col)
	c.FillPolygon(botArrow, col)

	if mode == "one" {
		cx := int(math.Round(ox + s*0.50))
		cy := int(math.Round(oy + s*0.50))
		bw := max(2, int(math.Round(s*0.11)))
		bh := max(4, int(math.Round(s*0.28)))
		c.FillRoundRect(core.Rect{L: cx - bw/2, T: cy - bh/2, R: cx + bw/2, B: cy + bh/2}, 1, col)
	}
}

// PaintVolumeIcon draws a speaker glyph with muted or active wave bars inside bounds.
func PaintVolumeIcon(c Canvas, bounds core.Rect, size int, muted bool, col color.NRGBA) {
	ox := bounds.L + (bounds.W()-size)/2
	oy := bounds.T + (bounds.H()-size)/2
	s := float64(size)

	speaker := []Point{
		{int32(ox) + int32(math.Round(s*0.14)), int32(oy) + int32(math.Round(s*0.38))},
		{int32(ox) + int32(math.Round(s*0.32)), int32(oy) + int32(math.Round(s*0.38))},
		{int32(ox) + int32(math.Round(s*0.54)), int32(oy) + int32(math.Round(s*0.20))},
		{int32(ox) + int32(math.Round(s*0.54)), int32(oy) + int32(math.Round(s*0.80))},
		{int32(ox) + int32(math.Round(s*0.32)), int32(oy) + int32(math.Round(s*0.62))},
		{int32(ox) + int32(math.Round(s*0.14)), int32(oy) + int32(math.Round(s*0.62))},
	}
	c.FillPolygon(speaker, col)

	r := math.Max(1.0, s*0.048)
	if muted {
		FillThickSegment(c, float64(ox)+s*0.66, float64(oy)+s*0.36, float64(ox)+s*0.86, float64(oy)+s*0.64, r, col)
		FillThickSegment(c, float64(ox)+s*0.86, float64(oy)+s*0.36, float64(ox)+s*0.66, float64(oy)+s*0.64, r, col)
		return
	}
	FillThickSegment(c, float64(ox)+s*0.67, float64(oy)+s*0.38, float64(ox)+s*0.67, float64(oy)+s*0.62, r, col)
	FillThickSegment(c, float64(ox)+s*0.82, float64(oy)+s*0.28, float64(ox)+s*0.82, float64(oy)+s*0.72, r, col)
}

// PaintMusicNoteIcon draws the cover art fallback note inside bounds.
func PaintMusicNoteIcon(c Canvas, bounds core.Rect, size int, col color.NRGBA) {
	ox := bounds.L + (bounds.W()-size)/2
	oy := bounds.T + (bounds.H()-size)/2
	s := float64(size)

	hx := int(math.Round(float64(ox) + s*0.24))
	hy := int(math.Round(float64(oy) + s*0.64))
	hw := int(math.Round(s * 0.24))
	hh := int(math.Round(s * 0.20))
	c.FillEllipse(core.Rect{L: hx, T: hy, R: hx + hw, B: hy + hh}, col)

	r := math.Max(2.0, s*0.045)
	sx := float64(hx+hw) - r
	FillThickSegment(c, sx, float64(hy+hh/2), sx, float64(oy)+s*0.18, r, col)
	FillThickSegment(c, sx, float64(oy)+s*0.18, float64(ox)+s*0.72, float64(oy)+s*0.28, r, col)
}

// PaintArrowSquareOutIcon draws an outward-window arrow matching Phosphor ArrowSquareOut.
func PaintArrowSquareOutIcon(c Canvas, bounds core.Rect, size int, col color.NRGBA) {
	ox := float64(bounds.L + (bounds.W()-size)/2)
	oy := float64(bounds.T + (bounds.H()-size)/2)
	s := float64(size)
	r := math.Max(0.75, s*0.042)

	// Match Phosphor ArrowSquareOut proportions (square open top-right + arrow).
	FillThickSegment(c, ox+s*0.47, oy+s*0.28, ox+s*0.16, oy+s*0.28, r, col)
	FillThickSegment(c, ox+s*0.16, oy+s*0.28, ox+s*0.16, oy+s*0.84, r, col)
	FillThickSegment(c, ox+s*0.16, oy+s*0.84, ox+s*0.72, oy+s*0.84, r, col)
	FillThickSegment(c, ox+s*0.72, oy+s*0.84, ox+s*0.72, oy+s*0.53, r, col)

	FillThickSegment(c, ox+s*0.53, oy+s*0.47, ox+s*0.84, oy+s*0.16, r, col)
	FillThickSegment(c, ox+s*0.59, oy+s*0.16, ox+s*0.84, oy+s*0.16, r, col)
	FillThickSegment(c, ox+s*0.84, oy+s*0.16, ox+s*0.84, oy+s*0.41, r, col)
}
