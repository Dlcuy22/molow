// Package ui defines the shared Canvas abstraction, theme colors, vector icons,
// and platform-independent player/queue renderer for Simple UI backends.
package ui

import (
	"image/color"

	"github.com/dlcuy22/molow-simple/core"
)

// FontRole selects one of the pre-sized UI text styles.
type FontRole int

const (
	FontTab FontRole = iota
	FontTitle
	FontArtist
	FontSmall
	FontRowTitle
)

// TextAlign aligns single-line ellipsized text within a destination rectangle.
type TextAlign int

const (
	AlignLeft TextAlign = iota
	AlignCenter
	AlignRight
)

// Point specifies an integer 2D vertex coordinate for polygon drawing.
type Point struct {
	X, Y int32
}

// Image represents a backend-decoded bitmap resource (for example cover art).
type Image interface {
	Dispose()
}

// Canvas is the 2D drawing surface implemented by each native UI backend.
type Canvas interface {
	FillRect(r core.Rect, c color.NRGBA)
	FillRoundRect(r core.Rect, radius int, c color.NRGBA)
	FillEllipse(r core.Rect, c color.NRGBA)
	FillPolygon(pts []Point, c color.NRGBA)
	ClipRect(r core.Rect)
	ClipRoundRect(r core.Rect, radius int)
	ResetClip()
	DrawImage(img Image, r core.Rect)
	DrawText(role FontRole, r core.Rect, text string, c color.NRGBA, align TextAlign)
	MeasureText(role FontRole, text string) int
}

// Theme defines the dark MoLow color tokens used by Simple UI.
type Theme struct {
	Bg        color.NRGBA
	Surface   color.NRGBA
	RowActive color.NRGBA
	Hover     color.NRGBA
	Track     color.NRGBA
	Divider   color.NRGBA
	Fg        color.NRGBA
	FgHover   color.NRGBA
	Muted     color.NRGBA
	Dim       color.NRGBA
	CoverEdge color.NRGBA
}

// DefaultTheme returns the dark MoLow Simple UI color palette.
func DefaultTheme() Theme {
	return Theme{
		Bg:        color.NRGBA{R: 0x13, G: 0x13, B: 0x15, A: 0xff},
		Surface:   color.NRGBA{R: 0x1c, G: 0x1c, B: 0x20, A: 0xff},
		RowActive: color.NRGBA{R: 0x24, G: 0x24, B: 0x2a, A: 0xff},
		Hover:     color.NRGBA{R: 0x20, G: 0x20, B: 0x25, A: 0xff},
		Track:     color.NRGBA{R: 0x2b, G: 0x2b, B: 0x33, A: 0xff},
		Divider:   color.NRGBA{R: 0x23, G: 0x23, B: 0x29, A: 0xff},
		Fg:        color.NRGBA{R: 0xf4, G: 0xf4, B: 0xf6, A: 0xff},
		FgHover:   color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff},
		Muted:     color.NRGBA{R: 0x8e, G: 0x8e, B: 0x99, A: 0xff},
		Dim:       color.NRGBA{R: 0x56, G: 0x56, B: 0x60, A: 0xff},
		CoverEdge: color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0x1a},
	}
}
