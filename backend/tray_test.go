package backend

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func TestTrayMenuState(t *testing.T) {
	idle := trayMenuState(Snapshot{})
	if idle.playing || idle.hasQueue {
		t.Fatalf("expected idle state, got %+v", idle)
	}
	if idle.playPauseLabel != "Play" {
		t.Fatalf("expected Play label, got %q", idle.playPauseLabel)
	}
	if idle.tooltip != appName {
		t.Fatalf("expected %q tooltip, got %q", appName, idle.tooltip)
	}

	playing := trayMenuState(Snapshot{
		State:  "playing",
		Title:  "Track Name",
		Artist: "Artist Name",
		Queue:  []QueueRow{{Index: 0, Path: "/a.flac", Title: "Track Name"}},
	})
	if !playing.playing || !playing.hasQueue {
		t.Fatalf("expected playing state with queue, got %+v", playing)
	}
	if playing.playPauseLabel != "Pause" {
		t.Fatalf("expected Pause label, got %q", playing.playPauseLabel)
	}
	if playing.tooltip != "MoLow Playing Track Name - Artist Name" {
		t.Fatalf("unexpected tooltip %q", playing.tooltip)
	}
}

func TestTruncateUTF16TooltipRespectsWindowsLimitAndSurrogates(t *testing.T) {
	// Include surrogate pairs (emoji = 2 UTF-16 code units) across the boundary.
	long := strings.Repeat("🎵", 80)
	got := truncateUTF16(long, windowsTooltipMaxUTF16)
	units := utf16.Encode([]rune(got))
	if len(units) > windowsTooltipMaxUTF16 {
		t.Fatalf("encoded length %d exceeded limit %d", len(units), windowsTooltipMaxUTF16)
	}
	if !strings.HasSuffix(got, "...") {
		t.Fatalf("expected ellipsis suffix, got %q", got)
	}
}
