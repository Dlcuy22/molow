//go:build windows

package backend

import "testing"

func TestSweepPointsCoverToolbar(t *testing.T) {
	const w, h = 50, 30
	pts := sweepPoints(w, h)
	if len(pts) == 0 {
		t.Fatal("no sweep points")
	}
	for _, p := range pts {
		if p[0] < 0 || p[0] >= w || p[1] < 0 || p[1] >= h {
			t.Fatalf("point %v outside %dx%d", p, w, h)
		}
	}

	// Every 16x16 icon cell must contain a point.
	for cy := 0; cy+16 <= h; cy++ {
		for cx := 0; cx+16 <= w; cx++ {
			hit := false
			for _, p := range pts {
				if p[0] >= cx && p[0] < cx+16 && p[1] >= cy && p[1] < cy+16 {
					hit = true
					break
				}
			}
			if !hit {
				t.Fatalf("icon cell at (%d,%d) is never hovered", cx, cy)
			}
		}
	}
}

func TestSweepStaleTrayIconsWithoutShell(t *testing.T) {
	// A session with no shell windows must not panic or block.
	sweepStaleTrayIcons()
}
