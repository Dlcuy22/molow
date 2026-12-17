package overlay

import (
	"image/color"
	"testing"
)

type fakeImage struct{ name string }

func (*fakeImage) overlayImage() {}

type fillCall struct {
	rect   Rect
	radius float64
	col    color.NRGBA
}

type imageCall struct {
	img Image
	dst Rect
}

type textCall struct {
	role FontRole
	rect Rect
	text string
	col  color.NRGBA
}

type spyCanvas struct {
	fills  []fillCall
	clips  int
	resets int
	images []imageCall
	texts  []textCall
}

func (s *spyCanvas) FillRoundRect(r Rect, radius float64, c color.NRGBA) {
	s.fills = append(s.fills, fillCall{r, radius, c})
}
func (s *spyCanvas) ClipRoundRect(Rect, float64) {}
func (s *spyCanvas) ResetClip()                  { s.resets++ }
func (s *spyCanvas) DrawImage(img Image, dst Rect) {
	s.images = append(s.images, imageCall{img, dst})
}
func (s *spyCanvas) DrawText(role FontRole, r Rect, text string, c color.NRGBA) {
	s.texts = append(s.texts, textCall{role, r, text, c})
}

func TestRenderFullCard(t *testing.T) {
	l := ComputeLayout(true, 1)
	c := &spyCanvas{}
	cur := &fakeImage{name: "current"}
	nxt := &fakeImage{name: "next"}
	m := Model{
		Current: Track{Title: "Song", Artist: "Artist", CoverID: "a"},
		Next:    Track{Title: "Next Song", Artist: "Next Artist", CoverID: "b"},
		HasNext: true,
		Playing: true,
		Opacity: 40,
		Bands:   [Bands]float64{0, 0.25, 0.5, 0.75, 1, 1},
	}
	Render(c, m, l, Covers{Current: cur, Next: nxt})

	if len(c.fills) == 0 || c.fills[0].col != cardColor(m.Opacity) || c.fills[0].rect != l.Card {
		t.Fatalf("first fill = %+v, want card background", c.fills[0])
	}
	if len(c.images) != 2 {
		t.Fatalf("images = %d, want 2", len(c.images))
	}
	if c.images[0].img != cur || c.images[0].dst != l.CurrentCover {
		t.Fatalf("current image draw = %+v", c.images[0])
	}
	if c.images[1].img != nxt || c.images[1].dst != l.NextCover {
		t.Fatalf("next image draw = %+v", c.images[1])
	}
	if c.resets != 2 {
		t.Fatalf("clip resets = %d, want 2", c.resets)
	}
	if len(c.texts) != 4 {
		t.Fatalf("texts = %d, want 4: %+v", len(c.texts), c.texts)
	}
	if c.texts[0].role != FontTitle || c.texts[0].text != "Song" || c.texts[0].col != ColorTitle || c.texts[0].rect != l.TitleRect {
		t.Fatalf("title draw = %+v", c.texts[0])
	}
	if c.texts[1].role != FontArtist || c.texts[1].text != "Artist" || c.texts[1].col != ColorArtist || c.texts[1].rect != l.ArtistRect {
		t.Fatalf("artist draw = %+v", c.texts[1])
	}
	if c.texts[2].role != FontNextTitle || c.texts[2].text != "Next Song" || c.texts[2].col != ColorNext || c.texts[2].rect != l.NextTitleRect {
		t.Fatalf("next title draw = %+v", c.texts[2])
	}
	if c.texts[3].role != FontNextArtist || c.texts[3].text != "Next Artist" || c.texts[3].col != ColorArtist || c.texts[3].rect != l.NextArtistRect {
		t.Fatalf("next artist draw = %+v", c.texts[3])
	}

	// Card background plus six bars.
	if len(c.fills) != 1+Bands {
		t.Fatalf("fills = %d, want %d", len(c.fills), 1+Bands)
	}
	for i := range Bands {
		bar := c.fills[1+i]
		if bar.col != ColorBar {
			t.Fatalf("bar %d color = %v", i, bar.col)
		}
		if bar.rect.L != l.BarX[i] || bar.rect.R != l.BarX[i]+l.BarW || bar.rect.B != l.BarBaseline {
			t.Fatalf("bar %d rect = %+v, want x=%d baseline=%d", i, bar.rect, l.BarX[i], l.BarBaseline)
		}
		wantH := l.BarMinH + int(float64(l.BarMaxH-l.BarMinH)*m.Bands[i]+0.5)
		if i == 0 {
			wantH = l.BarMinH
		}
		if got := bar.rect.H(); got != wantH {
			t.Fatalf("bar %d height = %d, want %d", i, got, wantH)
		}
	}
}

func TestRenderPlaceholdersAndNoNext(t *testing.T) {
	l := ComputeLayout(true, 1)
	c := &spyCanvas{}
	Render(c, Model{Current: Track{Title: "Only"}, Next: Track{Title: "Next"}, HasNext: true}, l, Covers{})

	if len(c.images) != 0 {
		t.Fatalf("images = %d, want 0 for placeholders", len(c.images))
	}
	// Card, two cover placeholders, and six bars.
	if len(c.fills) != 1+2+Bands {
		t.Fatalf("fills = %d, want %d", len(c.fills), 1+2+Bands)
	}
	if c.fills[1].col != ColorPlaceholder || c.fills[1].rect != l.CurrentCover {
		t.Fatalf("current placeholder = %+v", c.fills[1])
	}
	if last := c.fills[len(c.fills)-1]; last.col != ColorPlaceholder || last.rect != l.NextCover {
		t.Fatalf("next placeholder = %+v", last)
	}
	if len(c.texts) != 2 || c.texts[0].role != FontTitle || c.texts[1].role != FontNextTitle {
		t.Fatalf("texts = %+v, want title and next title", c.texts)
	}
	if c.resets != 0 {
		t.Fatalf("resets = %d, want 0", c.resets)
	}
}

func TestRenderClampsBands(t *testing.T) {
	l := ComputeLayout(false, 1)
	c := &spyCanvas{}
	Render(c, Model{Current: Track{Title: "T"}, Bands: [Bands]float64{-1, 2, 0, 0, 0, 0}}, l, Covers{Current: &fakeImage{name: "cur"}})
	if got := c.fills[1].rect.H(); got != l.BarMinH {
		t.Fatalf("negative band height = %d, want %d", got, l.BarMinH)
	}
	if got := c.fills[2].rect.H(); got != l.BarMaxH {
		t.Fatalf("oversized band height = %d, want %d", got, l.BarMaxH)
	}
}
