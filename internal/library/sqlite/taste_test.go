package sqlite

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/dlcuy22/molow/internal/library"
	sqlite3 "github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

func TestHomeTasteScoringSkipsAndShelves(t *testing.T) {
	s, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	lib, err := s.AddLibrary(library.Library{ID: "local:taste", Kind: library.KindLocal, Name: "Music"})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	insertTrack := func(nativeID, title, artist, album, genre string, year int) int64 {
		id, err := s.UpsertTrack(lib.ID, File{Path: "/music/" + nativeID + ".flac", Size: 100, Mtime: 10}, TrackRow{
			NativeID:   nativeID,
			Title:      title,
			Artist:     artist,
			Album:      album,
			Genre:      genre,
			Year:       year,
			DurationMs: 200_000,
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}

	idRecent := insertTrack("t1", "Fresh Hit", "Alpha", "New LP", "Synthpop", 2026)
	idOldFav := insertTrack("t2", "Old Classic", "Beta", "Old LP", "Rock", 2020)
	idLiked := insertTrack("t3", "Liked Gem", "Alpha", "New LP", "Synthpop", 2026)
	idSkip := insertTrack("t4", "Bad Song", "Skipper", "Skip LP", "Pop", 2024)
	idAvoidArtist := insertTrack("t5", "Other Song", "Skipper", "Skip LP", "Pop", 2024)

	if err := s.SetLiked("/music/t3.flac", true); err != nil {
		t.Fatal(err)
	}

	record := func(tid int64, nativeID, title, artist, album string, at time.Time) {
		if _, err := s.RecordPlay(PlayEvent{
			TrackID:   tid,
			LibraryID: lib.ID,
			Ref:       "/music/" + nativeID + ".flac",
			Title:     title,
			Artist:    artist,
			Album:     album,
			StartedAt: at.Unix(),
			PlayedMs:  180_000,
			Completed: true,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Recent plays in the current month (t1 played twice today, t5 once).
	record(idRecent, "t1", "Fresh Hit", "Alpha", "New LP", now.Add(-1*time.Hour))
	record(idRecent, "t1", "Fresh Hit", "Alpha", "New LP", now.Add(-2*time.Hour))
	record(idAvoidArtist, "t5", "Other Song", "Skipper", "Skip LP", now.Add(-3*time.Hour))

	// Old classic played 3 times more than 21 days ago -> ForgottenFavorites.
	oldAt := now.Add(-30 * 24 * time.Hour)
	record(idOldFav, "t2", "Old Classic", "Beta", "Old LP", oldAt)
	record(idOldFav, "t2", "Old Classic", "Beta", "Old LP", oldAt.Add(-time.Hour))
	record(idOldFav, "t2", "Old Classic", "Beta", "Old LP", oldAt.Add(-2*time.Hour))

	// 3 skips for Skipper exclude both t4 and Skipper's other track t5.
	for i := 0; i < 3; i++ {
		if err := s.RecordSkip(SkipEvent{
			LibraryID: lib.ID,
			Ref:       "/music/t4.flac",
			Artist:    "Skipper",
			SkippedAt: now.Add(-time.Duration(i+1) * time.Minute).Unix(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	_ = idLiked
	_ = idSkip

	taste, err := s.HomeTaste(lib.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if !taste.AvoidRefs["/music/t4.flac"] || !taste.AvoidArtists["skipper"] {
		t.Fatalf("avoid maps = (%v, %v), want t4 and skipper excluded", taste.AvoidRefs, taste.AvoidArtists)
	}
	if len(taste.MonthMostPlayed) != 2 || taste.MonthMostPlayed[0].Title != "Fresh Hit" || taste.MonthMostPlayed[1].Title != "Other Song" {
		t.Fatalf("MonthMostPlayed = %+v, want [Fresh Hit, Other Song] (unfiltered by skip ban)", taste.MonthMostPlayed)
	}
	for _, tr := range taste.RankedTracks {
		if tr.Artist == "Skipper" {
			t.Fatalf("RankedTracks should still exclude avoided artist Skipper, got %+v", tr)
		}
	}
	if len(taste.ForgottenFavorites) != 1 || taste.ForgottenFavorites[0].Title != "Old Classic" {
		t.Fatalf("ForgottenFavorites = %+v, want [Old Classic]", taste.ForgottenFavorites)
	}
	if len(taste.TopArtists) == 0 || taste.TopArtists[0].Name != "Alpha" {
		t.Fatalf("TopArtists = %+v, want Alpha first", taste.TopArtists)
	}
	if len(taste.TopGenres) == 0 || taste.TopGenres[0].Name != "Synthpop" {
		t.Fatalf("TopGenres = %+v, want Synthpop first", taste.TopGenres)
	}
	if len(taste.RecentAlbums) == 0 || taste.RecentAlbums[0].Name != "New LP" {
		t.Fatalf("RecentAlbums = %+v, want New LP first", taste.RecentAlbums)
	}

	albums, err := s.CatalogueAlbumsRanked(lib.ID, taste.TopArtists, taste.TopGenres, taste.RecentAlbums, 5)
	if err != nil || len(albums) < 2 || albums[0].Name != "New LP" {
		t.Fatalf("CatalogueAlbumsRanked = (%+v, %v), want New LP first", albums, err)
	}
}

func TestOpenMigratesFromUserVersion14WithoutSkipEvent(t *testing.T) {
	p := filepath.Join(t.TempDir(), "library.db")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	dsn := "file:" + filepath.ToSlash(p) + "?_pragma=foreign_keys(1)"
	raw, err := driver.Open(dsn, func(c *sqlite3.Conn) error {
		return fts5.Register(c)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DROP TABLE skip_event; PRAGMA user_version = 14;`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(p)
	if err != nil {
		t.Fatalf("reopen v14 db: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	if _, err := reopened.AddLibrary(library.Library{ID: "nd:1", Kind: library.KindNavidrome, Name: "Hadeka"}); err != nil {
		t.Fatal(err)
	}
	tid, err := reopened.UpsertRemoteTrack("nd:1", library.KindNavidrome, TrackRow{
		NativeID:     "song1",
		Title:        "Cover Track",
		Artist:       "Artist",
		Album:        "Album",
		CoverID:      "abc123",
		ThumbnailURL: "mf-opaque-token",
		DurationMs:   200_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.RecordPlay(PlayEvent{
		TrackID:   tid,
		LibraryID: "nd:1",
		Ref:       "navidrome:nd:1:song1",
		Title:     "Cover Track",
		Artist:    "Artist",
		Album:     "Album",
		CoverID:   "abc123",
		StartedAt: time.Now().Unix(),
		PlayedMs:  190_000,
		Completed: true,
	}); err != nil {
		t.Fatal(err)
	}
	v14Taste, err := reopened.HomeTaste("nd:1", time.Now())
	if err != nil {
		t.Fatalf("HomeTaste after v14->v15 migration: %v", err)
	}
	if len(v14Taste.RecentTracks) != 1 || v14Taste.RecentTracks[0].CoverID != "abc123" || v14Taste.RecentTracks[0].ImageURL != "" {
		t.Fatalf("RecentTracks artwork fields = %+v, want CoverID=abc123 and empty ImageURL", v14Taste.RecentTracks)
	}
}

func TestHomeTasteMonthMostPlayedCap(t *testing.T) {
	s, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	lib, err := s.AddLibrary(library.Library{ID: "local:cap", Kind: library.KindLocal, Name: "Music"})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 35; i++ {
		path := fmt.Sprintf("/music/m%02d.flac", i)
		tid, err := s.UpsertTrack(lib.ID, File{Path: path, Size: 100, Mtime: 10}, TrackRow{
			NativeID:   fmt.Sprintf("m%02d", i),
			Title:      fmt.Sprintf("Song %02d", i),
			Artist:     "Artist",
			DurationMs: 180_000,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.RecordPlay(PlayEvent{
			TrackID:   tid,
			LibraryID: lib.ID,
			Ref:       path,
			Title:     fmt.Sprintf("Song %02d", i),
			Artist:    "Artist",
			StartedAt: now.Add(-time.Duration(i+1) * time.Minute).Unix(),
			PlayedMs:  150_000,
			Completed: true,
		}); err != nil {
			t.Fatal(err)
		}
	}

	taste, err := s.HomeTaste(lib.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(taste.MonthMostPlayed) != tasteMostPlayedMax {
		t.Fatalf("len(MonthMostPlayed) = %d, want %d", len(taste.MonthMostPlayed), tasteMostPlayedMax)
	}
}

func TestHomeTasteMostPlayedRollingWindowAndDedup(t *testing.T) {
	s, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	lib, err := s.AddLibrary(library.Library{ID: "ytm_test", Kind: library.KindYTM, Name: "YTM"})
	if err != nil {
		t.Fatal(err)
	}

	loc := time.FixedZone("WIB", 7*3600)
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, loc)
	addTrack := func(nativeID, title, artist string) (int64, string) {
		ref := "ytm:" + lib.ID + ":" + nativeID
		id, err := s.UpsertRemoteTrack(lib.ID, library.KindYTM, TrackRow{
			NativeID:   nativeID,
			Title:      title,
			Artist:     artist,
			DurationMs: 180_000,
		})
		if err != nil {
			t.Fatal(err)
		}
		return id, ref
	}
	rec := func(tid int64, ref, title, artist, origin string, at time.Time) {
		if _, err := s.RecordPlay(PlayEvent{
			TrackID:   tid,
			LibraryID: lib.ID,
			Ref:       ref,
			Title:     title,
			Artist:    artist,
			StartedAt: at.Unix(),
			PlayedMs:  150_000,
			Completed: origin == "local",
			Origin:    origin,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Track A: played 1x locally on Dec 31 and mirrored 1x from YTM on Dec 31 -> 1 play.
	// Track B: played 2x locally on Dec 30 -> 2 plays (must outrank A despite double-sync!).
	// Track C: played 1x locally + 3x YTM on Jan 2 -> 3 plays (extra remote listens kept).
	// Track D: played 31 days ago -> excluded from rolling 30-day window.
	idA, refA := addTrack("a", "Mirrored Song", "ArtistA")
	idB, refB := addTrack("b", "Local Twice", "ArtistB")
	idC, refC := addTrack("c", "Phone Heavy", "ArtistC")
	idD, refD := addTrack("d", "Expired Song", "ArtistD")

	dec31 := time.Date(2026, 12, 31, 20, 0, 0, 0, loc)
	dec31Mid := time.Date(2026, 12, 31, 0, 0, 0, 0, loc)
	rec(idA, refA, "Mirrored Song", "ArtistA", "local", dec31)
	rec(idA, refA, "Mirrored Song", "ArtistA", "ytm", dec31Mid)

	dec30 := time.Date(2026, 12, 30, 15, 0, 0, 0, loc)
	rec(idB, refB, "Local Twice", "ArtistB", "local", dec30)
	rec(idB, refB, "Local Twice", "ArtistB", "local", dec30.Add(10*time.Minute))

	jan2 := time.Date(2027, 1, 2, 10, 0, 0, 0, loc)
	jan2Mid := time.Date(2027, 1, 2, 0, 0, 0, 0, loc)
	rec(idC, refC, "Phone Heavy", "ArtistC", "local", jan2)
	rec(idC, refC, "Phone Heavy", "ArtistC", "ytm", jan2Mid)
	rec(idC, refC, "Phone Heavy", "ArtistC", "ytm", jan2Mid.Add(time.Second))
	rec(idC, refC, "Phone Heavy", "ArtistC", "ytm", jan2Mid.Add(2*time.Second))

	rec(idD, refD, "Expired Song", "ArtistD", "local", now.Add(-31*24*time.Hour))

	taste, err := s.HomeTaste(lib.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Phone Heavy", "Local Twice", "Mirrored Song"}
	if len(taste.MonthMostPlayed) != len(want) {
		t.Fatalf("len(MonthMostPlayed) = %d (%+v), want %v", len(taste.MonthMostPlayed), taste.MonthMostPlayed, want)
	}
	for i, w := range want {
		if taste.MonthMostPlayed[i].Title != w {
			t.Fatalf("MonthMostPlayed[%d] = %q, want %q", i, taste.MonthMostPlayed[i].Title, w)
		}
	}
}
