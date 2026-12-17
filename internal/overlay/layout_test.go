package overlay

import "testing"

func TestComputeLayoutSingleRow(t *testing.T) {
	l := ComputeLayout(false, 1)
	if l.Width != 300 || l.Height != 58 {
		t.Fatalf("size = %dx%d, want 300x58", l.Width, l.Height)
	}
	if l.Card != (Rect{0, 0, 300, 58}) {
		t.Fatalf("card = %+v", l.Card)
	}
	if l.CurrentCover.L != padX || l.CurrentCover.T != padY+(currentRowH-coverSize)/2 {
		t.Fatalf("current cover = %+v, want padX/padY centered", l.CurrentCover)
	}
	if l.HasNext {
		t.Fatal("HasNext = true, want false")
	}
	if l.CurrentCover.W() != l.CurrentCover.H() || l.CurrentCover.W() != 40 {
		t.Fatalf("current cover = %+v, want 40x40", l.CurrentCover)
	}
	if l.TitleRect.R > l.BarX[0]-4 {
		t.Fatalf("title %+v overlaps bars starting at %d", l.TitleRect, l.BarX[0])
	}
	lastBarRight := l.BarX[Bands-1] + l.BarW
	if lastBarRight != l.Width-8 {
		t.Fatalf("bars right edge = %d, want %d", lastBarRight, l.Width-8)
	}
	for i := range Bands {
		if l.BarX[i] < l.Card.L || l.BarX[i]+l.BarW > l.Card.R {
			t.Fatalf("bar %d outside card: x=%d", i, l.BarX[i])
		}
	}
	if l.BarBaseline-l.BarMaxH < l.Card.T {
		t.Fatalf("bar max height leaves card: baseline=%d max=%d", l.BarBaseline, l.BarMaxH)
	}
}

func TestComputeLayoutNextRow(t *testing.T) {
	l := ComputeLayout(true, 1)
	if l.Height != 100 {
		t.Fatalf("height = %d, want 100", l.Height)
	}
	if !l.HasNext {
		t.Fatal("HasNext = false, want true")
	}
	if l.NextCover.W() != l.NextCover.H() || l.NextCover.W() != 28 {
		t.Fatalf("next cover = %+v, want 28x28", l.NextCover)
	}
	if l.NextCover.T <= l.CurrentCover.B {
		t.Fatalf("next row overlaps current row: current=%+v next=%+v", l.CurrentCover, l.NextCover)
	}
	if l.NextTitleRect.L <= l.NextCover.R {
		t.Fatalf("next title overlaps cover: text=%+v cover=%+v", l.NextTitleRect, l.NextCover)
	}
	if l.NextTitleRect.R != l.Width-8 || l.NextArtistRect.R != l.Width-8 {
		t.Fatalf("next text right = %d/%d, want %d", l.NextTitleRect.R, l.NextArtistRect.R, l.Width-8)
	}
	if l.NextArtistRect.T != l.NextTitleRect.B {
		t.Fatalf("next title/artist not stacked: title=%+v artist=%+v", l.NextTitleRect, l.NextArtistRect)
	}
	if l.NextTitleRect.T != l.NextCover.T {
		t.Fatalf("next title top = %d, want cover top %d", l.NextTitleRect.T, l.NextCover.T)
	}
	if l.NextTitleRect.H() >= l.TitleRect.H() || l.NextArtistRect.H() >= l.ArtistRect.H() {
		t.Fatalf("next text not smaller: title=%+v/%+v artist=%+v/%+v", l.NextTitleRect, l.TitleRect, l.NextArtistRect, l.ArtistRect)
	}
	if l.NextArtistRect.B > l.Height {
		t.Fatalf("next artist below card: %+v card h=%d", l.NextArtistRect, l.Height)
	}
}

func TestComputeLayoutScalesWithDPI(t *testing.T) {
	l := ComputeLayout(true, 1.5)
	if l.Width != 450 || l.Height != 150 {
		t.Fatalf("size = %dx%d, want 450x150", l.Width, l.Height)
	}
	if ScreenMargin(1.5) != 24 {
		t.Fatalf("margin = %d, want 24", ScreenMargin(1.5))
	}
	if l.CurrentCover.W() != 60 {
		t.Fatalf("current cover = %d, want 60", l.CurrentCover.W())
	}
	if l.BarX[Bands-1]+l.BarW != l.Width-12 {
		t.Fatalf("bars right = %d, want %d", l.BarX[Bands-1]+l.BarW, l.Width-12)
	}
	if l.BarW < 4 || l.BarW > 5 {
		t.Fatalf("scaled bar width = %d", l.BarW)
	}
}

func TestPercentAlpha(t *testing.T) {
	cases := []struct {
		percent int
		want    uint8
	}{
		{0, 0},
		{-10, 0},
		{50, 128},
		{90, 230},
		{100, 255},
		{120, 255},
	}
	for _, tc := range cases {
		if got := percentAlpha(tc.percent); got != tc.want {
			t.Errorf("percentAlpha(%d) = %d, want %d", tc.percent, got, tc.want)
		}
	}
	if got := cardColor(20); got.A != percentAlpha(20) || got.R != 0x14 || got.G != 0x16 || got.B != 0x1A {
		t.Fatalf("cardColor(20) = %+v", got)
	}
	if got := cardColor(200).A; got != 255 {
		t.Fatalf("cardColor(200).A = %d, want clamp to 255", got)
	}
}

func TestTrackLabel(t *testing.T) {
	cases := []struct {
		track Track
		want  string
	}{
		{Track{Title: "Song", Artist: "Band"}, "Song - Band"},
		{Track{Title: "Song"}, "Song"},
		{Track{Artist: "Band"}, "Band"},
		{Track{}, ""},
	}
	for _, tc := range cases {
		if got := tc.track.Label(); got != tc.want {
			t.Errorf("Label(%+v) = %q, want %q", tc.track, got, tc.want)
		}
	}
}

func TestModelHasContent(t *testing.T) {
	if (Model{}).HasContent() {
		t.Fatal("empty model has content")
	}
	if !(Model{Current: Track{Title: "Song"}}).HasContent() {
		t.Fatal("titled model has no content")
	}
	if !(Model{Current: Track{Artist: "Band"}}).HasContent() {
		t.Fatal("artist-only model has no content")
	}
}
