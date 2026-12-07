package ui

import (
	"image/color"
	"slices"
	"testing"
	"time"

	"github.com/dlcuy22/molow-simple/core"
)

type spyCanvas struct {
	texts []string
	clips int
	reset int
}

func (s *spyCanvas) FillRect(core.Rect, color.NRGBA)           {}
func (s *spyCanvas) FillRoundRect(core.Rect, int, color.NRGBA) {}
func (s *spyCanvas) FillEllipse(core.Rect, color.NRGBA)        {}
func (s *spyCanvas) FillPolygon([]Point, color.NRGBA)          {}
func (s *spyCanvas) ClipRect(core.Rect)                        { s.clips++ }
func (s *spyCanvas) ClipRoundRect(core.Rect, int)              { s.clips++ }
func (s *spyCanvas) ResetClip()                                { s.reset++ }
func (s *spyCanvas) DrawImage(Image, core.Rect)                {}
func (s *spyCanvas) DrawText(_ FontRole, _ core.Rect, text string, _ color.NRGBA, _ TextAlign) {
	s.texts = append(s.texts, text)
}
func (s *spyCanvas) MeasureText(_ FontRole, text string) int { return len(text) * 8 }

func TestRenderPlayerAndQueue(t *testing.T) {
	ctrl := core.NewController(nil, nopHost{}, "MoLow")
	ctrl.ApplySnapshot(core.Snapshot{
		State:    "playing",
		Path:     "/a.flac",
		Title:    "Song Title",
		Artist:   "Artist",
		Duration: 180000,
		Position: 65000,
		Volume:   0.8,
		Queue:    []core.QueueRow{{Index: 0, Path: "/a.flac", Title: "Song Title", Artist: "Artist", Active: true}},
	}, time.Unix(100, 0))

	var canvas spyCanvas
	vs := ctrl.ViewState(360, 580, 1.0, time.Unix(100, 0))
	Render(&canvas, 360, 580, 1.0, vs, nil, DefaultTheme())

	if canvas.clips != canvas.reset {
		t.Fatalf("unbalanced clip calls: clips=%d reset=%d", canvas.clips, canvas.reset)
	}
	for _, want := range []string{"Player", "Queue (1)", "Main UI", "Song Title", "Artist", "1:05", "3:00", "80%"} {
		if !slices.Contains(canvas.texts, want) {
			t.Fatalf("expected rendered text %q in %v", want, canvas.texts)
		}
	}
}

type nopHost struct{}

func (nopHost) Invalidate()           {}
func (nopHost) SetCapture()           {}
func (nopHost) ReleaseCapture()       {}
func (nopHost) SetPointerCursor(bool) {}
func (nopHost) Close()                {}
