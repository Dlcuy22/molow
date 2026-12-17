package overlay

import (
	"image/color"
	"math"
)

// Image is an opaque cover bitmap owned by the backend.
type Image interface {
	overlayImage()
}

// Canvas is the drawing surface the scene renders into.
type Canvas interface {
	FillRoundRect(r Rect, radius float64, c color.NRGBA)
	ClipRoundRect(r Rect, radius float64)
	ResetClip()
	DrawImage(img Image, dst Rect)
	DrawText(role FontRole, r Rect, text string, c color.NRGBA)
}

// Covers carries the decoded artwork for the two rows of the scene.
type Covers struct {
	Current Image
	Next    Image
}

// HasContent reports whether the model has a current track worth showing.
func (m Model) HasContent() bool {
	return m.Current.Title != "" || m.Current.Artist != ""
}

// Render draws the whole card into c.
func Render(c Canvas, m Model, l Layout, covers Covers) {
	c.FillRoundRect(l.Card, l.Radius, cardColor(m.Opacity))

	drawCover(c, covers.Current, l.CurrentCover, l.CoverRadius)
	if m.Current.Title != "" {
		c.DrawText(FontTitle, l.TitleRect, m.Current.Title, ColorTitle)
	}
	if m.Current.Artist != "" {
		c.DrawText(FontArtist, l.ArtistRect, m.Current.Artist, ColorArtist)
	}

	for i := range Bands {
		v := math.Max(0, math.Min(1, m.Bands[i]))
		h := l.BarMinH + int(math.Round(v*float64(l.BarMaxH-l.BarMinH)))
		if h < l.BarMinH {
			h = l.BarMinH
		}
		r := Rect{
			L: l.BarX[i],
			T: l.BarBaseline - h,
			R: l.BarX[i] + l.BarW,
			B: l.BarBaseline,
		}
		c.FillRoundRect(r, float64(l.BarW)/2, ColorBar)
	}

	if l.HasNext && m.HasNext {
		drawCover(c, covers.Next, l.NextCover, l.NextRadius)
		if m.Next.Title != "" {
			c.DrawText(FontNextTitle, l.NextTitleRect, m.Next.Title, ColorNext)
		}
		if m.Next.Artist != "" {
			c.DrawText(FontNextArtist, l.NextArtistRect, m.Next.Artist, ColorArtist)
		}
	}
}

func drawCover(c Canvas, img Image, dst Rect, radius float64) {
	if img == nil {
		c.FillRoundRect(dst, radius, ColorPlaceholder)
		return
	}
	c.ClipRoundRect(dst, radius)
	c.DrawImage(img, dst)
	c.ResetClip()
}
