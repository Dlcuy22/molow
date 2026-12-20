package home

import (
	"fmt"
	"math/rand"
	"testing"
	"time"

	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/sqlite"
)

func TestBuildCatalogueHomeColdStartAndWithTaste(t *testing.T) {
	store, err := sqlite.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	lib, err := store.AddLibrary(library.Library{ID: "local:h", Kind: library.KindLocal, Name: "Home"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	// Empty library produces empty page (onboarding state).
	page, _, err := BuildCatalogueHome(store, lib.ID, now, rand.New(rand.NewSource(1)))
	if err != nil || len(page.Shelves) != 0 {
		t.Fatalf("empty BuildCatalogueHome = (%+v, %v), want 0 shelves", page, err)
	}

	// Insert 25 tracks across multiple artists and genres so 20+1 Hero, Speed dial,
	// Albums, and genre/artist recommendations all have candidates.
	var trackIDs []int64
	var refs []string
	for i := 0; i < 25; i++ {
		artist := fmt.Sprintf("Artist%d", i%6)
		album := fmt.Sprintf("Album%d", i%5)
		genre := "Synthwave"
		if i%2 == 1 {
			genre = "Indie Rock"
		}
		path := fmt.Sprintf("/music/%02d.flac", i)
		id, err := store.UpsertTrack(lib.ID, sqlite.File{Path: path, Size: 100, Mtime: int64(i + 1)}, sqlite.TrackRow{
			NativeID:   fmt.Sprintf("n%02d", i),
			Title:      fmt.Sprintf("Track %02d", i),
			Artist:     artist,
			Album:      album,
			Genre:      genre,
			Year:       2025 + (i % 2),
			DurationMs: 200_000,
		})
		if err != nil {
			t.Fatal(err)
		}
		trackIDs = append(trackIDs, id)
		refs = append(refs, path)
	}

	// Cold start (no plays yet): Hero (21), Speed dial, Albums, Artists; no Most played / Forgotten.
	page, _, err = BuildCatalogueHome(store, lib.ID, now, rand.New(rand.NewSource(1)))
	if err != nil {
		t.Fatal(err)
	}
	hasShelf := func(id string) bool {
		for _, s := range page.Shelves {
			if s.ID == id {
				return true
			}
		}
		return false
	}
	if !hasShelf("mix") || !hasShelf("speed_dial") || !hasShelf("albums") || !hasShelf("artists") {
		t.Fatalf("cold start missing expected shelves: %+v", page.Shelves)
	}
	if len(page.Shelves[0].Items) != 21 {
		t.Fatalf("cold start hero len = %d, want 21", len(page.Shelves[0].Items))
	}
	if hasShelf("most_played") || hasShelf("recently_played") || hasShelf("forgotten") {
		t.Fatalf("cold start should not emit history-only shelves: %+v", page.Shelves)
	}

	// Add recent plays, an old forgotten classic, and a playlist.
	pl, err := store.CreatePlaylist(lib.ID, "Night Mix")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddToPlaylist(pl.ID, refs[:3]); err != nil {
		t.Fatal(err)
	}
	for k := 0; k < 2; k++ {
		if _, err := store.RecordPlay(sqlite.PlayEvent{
			TrackID: trackIDs[0], LibraryID: lib.ID, Ref: refs[0],
			Title: "Track 00", Artist: "Artist0", Album: "Album0",
			StartedAt: now.Add(-time.Duration(k+1) * time.Minute).Unix(), PlayedMs: 120_000, Completed: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	for k := 0; k < 3; k++ {
		if _, err := store.RecordPlay(sqlite.PlayEvent{
			TrackID: trackIDs[2], LibraryID: lib.ID, Ref: refs[2],
			Title: "Track 02", Artist: "Artist2", Album: "Album2",
			StartedAt: now.Add(-30*24*time.Hour - time.Duration(k)*time.Hour).Unix(), PlayedMs: 120_000, Completed: true,
		}); err != nil {
			t.Fatal(err)
		}
	}

	page, _, err = BuildCatalogueHome(store, lib.ID, now, rand.New(rand.NewSource(2)))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"mix", "speed_dial", "recently_played", "most_played", "albums", "forgotten", "new_from_artists"} {
		if !hasShelf(want) {
			t.Fatalf("personalized home missing shelf %q", want)
		}
	}
	if page.Shelves[0].Items[0].Ref != refs[0] {
		t.Fatalf("hero lead = %q, want most recent track %q", page.Shelves[0].Items[0].Ref, refs[0])
	}
}
