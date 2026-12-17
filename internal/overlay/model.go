// Package overlay renders a small now-playing HUD above other windows.
//
// The HUD is a layered, click-through, non-activating window. All platforms
// share the model, layout and scene renderer; the Windows files own the native
// window and GDI+ backend, and other platforms compile a no-op controller.
package overlay

// Track is one row of the overlay: the current or the upcoming song.
type Track struct {
	Title   string
	Artist  string
	CoverID string
}

// Label joins title and artist for single-line rows.
func (t Track) Label() string {
	switch {
	case t.Title == "" && t.Artist == "":
		return ""
	case t.Artist == "":
		return t.Title
	case t.Title == "":
		return t.Artist
	default:
		return t.Title + " - " + t.Artist
	}
}

// idleBandLevel matches the queue CoverBars floor, so paused or frame-less
// playback still shows the same short bars instead of empty slots.
const idleBandLevel = 0.18

func idleBands() [Bands]float64 {
	var out [Bands]float64
	for i := range out {
		out[i] = idleBandLevel
	}
	return out
}

// Model is the state the backend pushes to the overlay.
type Model struct {
	Current Track
	Next    Track
	HasNext bool
	Playing bool
	// Opacity is the card background opacity percentage (0-100).
	Opacity int
	// Bands holds six visualizer levels in [0, 1], low to high frequency.
	Bands [Bands]float64
}
