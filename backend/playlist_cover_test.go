package backend

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/sqlite"
)

func seedPlaylistTrack(t *testing.T, store *sqlite.Store, id, thumb string) {
	t.Helper()
	if _, err := store.UpsertRemoteTrack(defaultLibraryID, library.KindYTM, sqlite.TrackRow{
		NativeID:     id,
		Title:        "Song " + id,
		Artist:       "The Artist",
		Album:        "The Album",
		DurationMs:   180_000,
		ThumbnailURL: thumb,
	}); err != nil {
		t.Fatalf("seed track: %v", err)
	}
}

func TestEnsurePlaylistCoverDownloadsAndRecords(t *testing.T) {
	svc, store := albumCoverTestService(t)

	var hits int32
	img := seedPNG(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write(img)
	}))
	defer srv.Close()
	thumb := srv.URL + "/cover.jpg"

	seedPlaylistTrack(t, store, "vid1", thumb)
	seedPlaylistTrack(t, store, "vid2", thumb)
	pl, err := store.CreatePlaylist(defaultLibraryID, "My List")
	if err != nil {
		t.Fatalf("create playlist: %v", err)
	}
	refs := []string{
		library.RemoteRef(library.KindYTM, "vid1"),
		library.RemoteRef(library.KindYTM, "vid2"),
	}
	if err := store.ReplacePlaylistEntries(pl.ID, refs); err != nil {
		t.Fatalf("seed entries: %v", err)
	}

	cid := svc.EnsurePlaylistCover(defaultLibraryID, pl.ID)
	if cid == "" {
		t.Fatal("EnsurePlaylistCover returned no cover id")
	}
	if !svc.art.Has(cid) {
		t.Fatalf("cover %q not in art cache", cid)
	}

	got, ok, err := store.PlaylistByID(defaultLibraryID, pl.ID)
	if err != nil || !ok {
		t.Fatalf("playlist lookup: ok=%v err=%v", ok, err)
	}
	if got.CoverID != cid {
		t.Fatalf("playlist cover = %q, want recorded %q", got.CoverID, cid)
	}

	again := svc.EnsurePlaylistCover(defaultLibraryID, pl.ID)
	if again != cid {
		t.Fatalf("second call = %q, want %q", again, cid)
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("thumbnail downloads = %d, want 1", got)
	}
}

// A miss is not cached, so the next call retries the download.
func TestEnsurePlaylistCoverRetriesAfterMiss(t *testing.T) {
	prev := ytmThumbRetryBackoff
	ytmThumbRetryBackoff = []time.Duration{time.Millisecond}
	t.Cleanup(func() { ytmThumbRetryBackoff = prev })

	svc, store := albumCoverTestService(t)

	var fail atomic.Bool
	fail.Store(true)
	var hits int32
	img := seedPNG(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&hits, 1)
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(img)
	}))
	defer srv.Close()

	seedPlaylistTrack(t, store, "vid1", srv.URL+"/cover.jpg")
	pl, err := store.CreatePlaylist(defaultLibraryID, "Broken List")
	if err != nil {
		t.Fatalf("create playlist: %v", err)
	}
	ref := library.RemoteRef(library.KindYTM, "vid1")
	if err := store.ReplacePlaylistEntries(pl.ID, []string{ref}); err != nil {
		t.Fatalf("seed entries: %v", err)
	}

	if cid := svc.EnsurePlaylistCover(defaultLibraryID, pl.ID); cid != "" {
		t.Fatalf("EnsurePlaylistCover = %q, want miss", cid)
	}
	fail.Store(false)
	hitsAfterMiss := atomic.LoadInt32(&hits)
	cid := svc.EnsurePlaylistCover(defaultLibraryID, pl.ID)
	if cid == "" || !svc.art.Has(cid) {
		t.Fatalf("retry = %q, want a recorded cover", cid)
	}
	if again := svc.EnsurePlaylistCover(defaultLibraryID, pl.ID); again != cid {
		t.Fatalf("third call = %q, want cached %q", again, cid)
	}
	if got := atomic.LoadInt32(&hits); got != hitsAfterMiss+1 {
		t.Fatalf("thumbnail downloads = %d, want %d", got, hitsAfterMiss+1)
	}
}
