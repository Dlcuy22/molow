package backend

import (
	"testing"

	ytm "github.com/dlcuy22/ytm-go"
)

// Artist runs from home mixes and the watch endpoint carry YouTube's
// auto-generated Topic channel name; the backend trims it so every
// surface (dock, queue, tiles) can render the artist as-is.
func TestYTMArtistsTrimsTopicSuffixPerRun(t *testing.T) {
	got := ytmArtists([]ytm.Artist{{Name: "Sān-Z - Topic"}, {Name: " ChiliChill "}, {Name: ""}})
	if got != "Sān-Z, ChiliChill" {
		t.Fatalf("ytmArtists = %q, want %q", got, "Sān-Z, ChiliChill")
	}
}

func TestYTMIndexPutTrimsTopicSuffix(t *testing.T) {
	index := newYTMIndex()
	// A suffixed artist seeded from an older catalogue row or trackcache
	// pair is healed when it enters the index.
	index.put(ytmTrack{ID: "vid1", Title: "Song", Artist: "Sān-Z - Topic"})
	got, ok := index.lookup("ytm:vid1")
	if !ok || got.Artist != "Sān-Z" {
		t.Fatalf("index artist = %q (ok=%v), want %q", got.Artist, ok, "Sān-Z")
	}
}
