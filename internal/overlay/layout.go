package overlay

import (
	"image/color"
	"math"
)

// Rect is a pixel rectangle in the window's coordinate space.
type Rect struct {
	L, T, R, B int
}

// W returns the rectangle width in pixels.
func (r Rect) W() int { return r.R - r.L }

// H returns the rectangle height in pixels.
func (r Rect) H() int { return r.B - r.T }

// Bands is the number of visualizer bars.
const Bands = 6

// Logical dimensions at 96 DPI, before the monitor DPI scale is applied.
const (
	cardWidth      = 300.0
	padX           = 8.0
	padY           = 5.0
	cardRadius     = 10.0
	coverSize      = 40.0
	coverRadius    = 5.0
	nextCoverSize  = 28.0
	nextCoverRad   = 4.0
	rowGap         = 6.0
	currentRowH    = 48.0
	nextRowH       = 36.0
	screenMargin   = 16.0
	barWidth       = 3.0
	barGap         = 3.0
	barMaxH        = 22.0
	barMinH        = 2.0
	barBaselinePad = 10.0
	titleFontSize  = 13.0
	bodyFontSize   = 11.0
	nextTitleFont  = 11.0
	nextArtistFont = 10.0
	currentTextH   = 33.0
	nextTextH      = 28.0
)

// percentAlpha converts a 0-100 opacity percentage to an 8-bit alpha value.
func percentAlpha(percent int) uint8 {
	percent = max(0, min(100, percent))
	return uint8(math.Round(float64(percent) * 255 / 100))
}

// cardColor returns the card background painted at the given opacity percentage.
func cardColor(opacity int) color.NRGBA {
	return color.NRGBA{R: 0x14, G: 0x16, B: 0x1A, A: percentAlpha(opacity)}
}

// Scene colors, straight alpha. The card is nearly opaque dark so the HUD
// stays readable over bright game footage.
var (
	ColorTitle       = color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xF2}
	ColorArtist      = color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xB8}
	ColorNext        = color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xD9}
	ColorBar         = color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xE6}
	ColorPlaceholder = color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0x26}
)

// FontRole selects one of the fonts the scene uses.
type FontRole int

const (
	// FontTitle is the bold current-track title.
	FontTitle FontRole = iota
	// FontArtist is the current-track artist line.
	FontArtist
	// FontNextTitle is the bold upcoming-track title.
	FontNextTitle
	// FontNextArtist is the upcoming-track artist line.
	FontNextArtist
)

// Layout is the scaled geometry of one rendered frame.
type Layout struct {
	Scale         float64
	Width, Height int

	Card   Rect
	Radius float64

	CurrentCover Rect
	CoverRadius  float64
	TitleRect    Rect
	ArtistRect   Rect

	BarX        [Bands]int
	BarW        int
	BarBaseline int
	BarMaxH     int
	BarMinH     int

	HasNext        bool
	NextCover      Rect
	NextRadius     float64
	NextTitleRect  Rect
	NextArtistRect Rect
}

// ScreenMargin returns the scaled distance from the monitor edge.
func ScreenMargin(scale float64) int {
	return px(screenMargin, scale)
}

func px(v, scale float64) int {
	return int(math.Round(v * scale))
}

func scaledRect(l, t, r, b, scale float64) Rect {
	return Rect{L: px(l, scale), T: px(t, scale), R: px(r, scale), B: px(b, scale)}
}

// ComputeLayout returns the card geometry for the given state and DPI scale.
func ComputeLayout(hasNext bool, scale float64) Layout {
	if scale <= 0 {
		scale = 1
	}
	heightLogic := 2*padY + currentRowH
	if hasNext {
		heightLogic += rowGap + nextRowH
	}

	l := Layout{
		Scale:       scale,
		Width:       px(cardWidth, scale),
		Height:      px(heightLogic, scale),
		Radius:      cardRadius * scale,
		CoverRadius: coverRadius * scale,
		HasNext:     hasNext,
	}

	l.Card = Rect{0, 0, l.Width, l.Height}

	coverTop := padY + (currentRowH-coverSize)/2
	l.CurrentCover = scaledRect(padX, coverTop, padX+coverSize, coverTop+coverSize, scale)

	textLeft := padX + coverSize + 8
	textRight := cardWidth - padX - (Bands*barWidth + (Bands-1)*barGap) - 6
	titleTop := padY + (currentRowH-currentTextH)/2
	l.TitleRect = scaledRect(textLeft, titleTop, textRight, titleTop+18, scale)
	l.ArtistRect = scaledRect(textLeft, titleTop+18, textRight, titleTop+18+15, scale)

	l.BarW = max(1, px(barWidth, scale))
	gapPx := max(1, px(barGap, scale))
	barsRight := px(cardWidth-padX, scale)
	x0 := barsRight - (Bands*l.BarW + (Bands-1)*gapPx)
	for i := range Bands {
		l.BarX[i] = x0 + i*(l.BarW+gapPx)
	}
	l.BarBaseline = px(padY+currentRowH-barBaselinePad, scale)
	l.BarMaxH = max(2, px(barMaxH, scale))
	l.BarMinH = max(1, px(barMinH, scale))

	if hasNext {
		nextTop := padY + currentRowH + rowGap
		nextCoverTop := nextTop + (nextRowH-nextCoverSize)/2
		l.NextCover = scaledRect(padX, nextCoverTop, padX+nextCoverSize, nextCoverTop+nextCoverSize, scale)
		l.NextRadius = nextCoverRad * scale
		nextTextLeft := padX + nextCoverSize + 8
		nextTitleTop := nextTop + (nextRowH-nextTextH)/2
		l.NextTitleRect = scaledRect(nextTextLeft, nextTitleTop, cardWidth-padX, nextTitleTop+15, scale)
		l.NextArtistRect = scaledRect(nextTextLeft, nextTitleTop+15, cardWidth-padX, nextTitleTop+15+13, scale)
	}

	return l
}
