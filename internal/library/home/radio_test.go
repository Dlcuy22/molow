package home

import (
	"fmt"
	"math/rand"
	"testing"
	"time"

	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/sqlite"
)

func ndTrack(id, title, artist, genre string) library.Track {
	return library.Track{
		Ref:       "navidrome:lib1:" + id,
		LibraryID: "lib1",
		Kind:      library.KindNavidrome,
		NativeID:  id,
		Title:     title,
		Artist:    artist,
		Genre:     genre,
	}
}

func TestBuildRadioPoolBlendsRemoteAndTasteWithGuards(t *testing.T) {
	seed := ndTrack("seed", "Seed Track", "Seed Artist", "Electronic")
	liked := ndTrack("like1", "Liked Track", "Fav Artist", "City Pop")
	recent := ndTrack("rec1", "Recent Track", "Recent Artist", "Rock")
	ranked := ndTrack("top1", "Top Scored", "Top Artist", "Jazz")
	skipped := ndTrack("skip1", "Skipped Song", "Skipped Artist", "Electronic")
	queued := ndTrack("queued1", "Already Queued", "Queued Artist", "Electronic")

	// Include 4 remote songs by one artist so the per-artist cap (2) is exercised.
	remote := []library.Track{
		ndTrack("r1", "Remote 1", "Peer Artist", "Electronic"),
		ndTrack("r2", "Remote 2", "Peer Artist", "Electronic"),
		ndTrack("r3", "Remote 3", "Peer Artist", "Electronic"),
		queued,
		skipped,
		seed,
	}
	seedGenre := []library.Track{
		ndTrack("sg1", "Genre 1", "Synth Artist", "Electronic"),
		ndTrack("sg2", "Genre 2", "Bass Artist", "Electronic"),
	}
	likedGenre := []library.Track{
		ndTrack("lg1", "Because Like 1", "Pop Artist", "City Pop"),
	}

	got := BuildRadioPool(RadioPoolInput{
		Seed:       seed,
		Remote:     remote,
		SeedGenre:  seedGenre,
		LikedGenre: likedGenre,
		Taste: sqlite.HomeTaste{
			LikedTracks:  []library.Track{liked},
			RankedTracks: []library.Track{ranked, liked},
			RecentTracks: []library.Track{recent},
			TrackScores: map[string]float64{
				ranked.Ref: 8.0,
				liked.Ref:  4.0,
				recent.Ref: 2.0,
			},
			AvoidRefs: map[string]bool{skipped.Ref: true},
		},
		ExcludeRefs: map[string]bool{queued.Ref: true},
		RecentRefs:  map[string]bool{},
		Limit:       10,
		PerArtist:   2,
	}, rand.New(rand.NewSource(7)))

	artistCounts := make(map[string]int)
	seen := make(map[string]bool)
	for _, tr := range got {
		if tr.Ref == seed.Ref || tr.Ref == queued.Ref || tr.Ref == skipped.Ref {
			t.Fatalf("unexpected excluded track in pool: %+v", tr)
		}
		if seen[tr.Ref] {
			t.Fatalf("duplicate track in pool: %s", tr.Ref)
		}
		seen[tr.Ref] = true
		artistCounts[tr.Artist]++
		if artistCounts[tr.Artist] > 2 {
			t.Fatalf("artist %q exceeded cap 2: %d", tr.Artist, artistCounts[tr.Artist])
		}
	}
	for _, wantRef := range []string{liked.Ref, ranked.Ref, recent.Ref, "navidrome:lib1:r1", "navidrome:lib1:sg1", "navidrome:lib1:lg1"} {
		if !seen[wantRef] {
			t.Fatalf("missing expected blended ref %q in %+v", wantRef, got)
		}
	}
}

func TestBuildRadioPoolFallsBackToRecentWhenLibraryExhausted(t *testing.T) {
	seed := ndTrack("seed", "Seed", "Artist S", "Pop")
	r1 := ndTrack("a", "Track A", "Artist A", "Pop")
	r2 := ndTrack("b", "Track B", "Artist B", "Pop")

	got := BuildRadioPool(RadioPoolInput{
		Seed:       seed,
		Remote:     []library.Track{r1, r2},
		RecentRefs: map[string]bool{r1.Ref: true, r2.Ref: true},
		Limit:      5,
	}, rand.New(rand.NewSource(1)))

	if len(got) != 2 {
		t.Fatalf("len = %d, want 2 fallback tracks", len(got))
	}
}

func TestBuildNavidromeMixFromSQLiteWithoutRemote(t *testing.T) {
	store, err := sqlite.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	lib, err := store.AddLibrary(library.Library{ID: "nd1", Kind: library.KindNavidrome, Name: "Hadeka"})
	if err != nil {
		t.Fatal(err)
	}

	items := make([]sqlite.RemoteTrackSync, 0, 12)
	for i := 0; i < 12; i++ {
		genre := "Synthwave"
		if i >= 6 {
			genre = "City Pop"
		}
		items = append(items, sqlite.RemoteTrackSync{
			Row: sqlite.TrackRow{
				NativeID:   fmt.Sprintf("s%02d", i),
				Title:      fmt.Sprintf("Song %02d", i),
				Artist:     fmt.Sprintf("Artist %d", i%6),
				Album:      "Album",
				Genre:      genre,
				DurationMs: 180_000,
				ArtistID:   fmt.Sprintf("ar%d", i%6),
			},
			Liked: i == 7,
		})
	}
	if err := store.SyncRemoteTracks(lib.ID, library.KindNavidrome, items, true, nil); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	seedRef := "navidrome:nd1:s00"
	seed, ok, err := store.TrackByRef(seedRef)
	if err != nil || !ok {
		t.Fatalf("TrackByRef = (%+v, %v, %v)", seed, ok, err)
	}
	if _, err := store.RecordPlay(sqlite.PlayEvent{
		LibraryID: lib.ID,
		Ref:       "navidrome:nd1:s08",
		Title:     "Song 08",
		Artist:    "Artist 2",
		StartedAt: now.Add(-time.Hour).Unix(),
		PlayedMs:  120_000,
		Completed: true,
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate Last.fm/ListenBrainz disabled: empty remote results.
	got, _, err := BuildNavidromeMix(store, lib.ID, seed, nil, nil, nil, nil, now, rand.New(rand.NewSource(3)))
	if err != nil {
		t.Fatalf("BuildNavidromeMix: %v", err)
	}
	if len(got) < 8 {
		t.Fatalf("BuildNavidromeMix len = %d, want rich local+taste pool even when remote empty", len(got))
	}
	foundCityPop := false
	for _, tr := range got {
		if tr.Ref == seedRef {
			t.Fatalf("seed returned inside mix: %+v", tr)
		}
		if tr.Genre == "City Pop" {
			foundCityPop = true
		}
	}
	if !foundCityPop {
		t.Fatalf("expected personal City Pop taste/liked tracks alongside seed Synthwave genre, got %+v", got)
	}
}
