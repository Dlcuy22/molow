package sqlite

import (
	"testing"

	"github.com/dlcuy22/molow/internal/library"
)

func TestSearchPageMultiKindAndIsolation(t *testing.T) {
	s := newTestStore(t)
	seed(t, s)

	if _, err := s.AddLibrary(library.Library{
		ID: "local:other", Kind: library.KindLocal, Name: "Other", Root: "/other",
	}); err != nil {
		t.Fatalf("add other library: %v", err)
	}
	if _, err := s.UpsertTrack("local:other", File{
		Path: "/other/01.flac", Dev: 1, Ino: 999, Size: 10, Mtime: 1000,
	}, TrackRow{
		NativeID: "id:other:1", Title: "Alpha Secret", Artist: "Alpha Artist",
		Album: "Alpha Album", AlbumArtist: "Alpha Artist", DurationMs: 120000,
	}); err != nil {
		t.Fatalf("upsert other track: %v", err)
	}

	pl, err := s.CreatePlaylist("local:test", "Alpha Favorites")
	if err != nil {
		t.Fatalf("create playlist: %v", err)
	}
	if err := s.AddToPlaylist(pl.ID, []string{"/music/a/01.flac"}); err != nil {
		t.Fatalf("add to playlist: %v", err)
	}

	page, err := s.SearchPage("local:test", "alpha", 20)
	if err != nil {
		t.Fatalf("SearchPage: %v", err)
	}

	byKind := make(map[string]library.Shelf, len(page.Shelves))
	for _, sh := range page.Shelves {
		byKind[sh.Kind] = sh
	}

	if got := len(byKind["tracks"].Items); got != 2 {
		t.Fatalf("tracks count = %d, want 2", got)
	}
	if got := len(byKind["albums"].Albums); got != 1 || byKind["albums"].Albums[0].Name != "Alpha" {
		t.Fatalf("albums = %+v, want [Alpha]", byKind["albums"].Albums)
	}
	if got := len(byKind["playlists"].Playlists); got != 1 || byKind["playlists"].Playlists[0].Name != "Alpha Favorites" {
		t.Fatalf("playlists = %+v, want [Alpha Favorites]", byKind["playlists"].Playlists)
	}
	if _, hasArtists := byKind["artists"]; hasArtists {
		t.Fatalf("unexpected artists shelf for query 'alpha': %+v", byKind["artists"].Artists)
	}

	artistPage, err := s.SearchPage("local:test", "Artist", 20)
	if err != nil {
		t.Fatalf("SearchPage(Artist): %v", err)
	}
	foundArtist := false
	for _, sh := range artistPage.Shelves {
		if sh.Kind == "artists" && len(sh.Artists) == 1 && sh.Artists[0].Name == "Artist" {
			foundArtist = true
		}
	}
	if !foundArtist {
		t.Fatalf("expected Artist shelf in %+v", artistPage.Shelves)
	}
}
