package backend

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dlcuy22/molow/internal/artwork"
	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/sqlite"
)

func albumCoverTestService(t *testing.T) (*PlayerService, *sqlite.Store) {
	t.Helper()
	svc, store := newTestLibraries(t, t.TempDir())
	art, err := artwork.Open(filepath.Join(t.TempDir(), "art"))
	if err != nil {
		t.Fatalf("artwork: %v", err)
	}
	svc.art = art
	svc.ytm = newYTMIndex()
	svc.ytmProv = newYTMProvider(svc.ytm, art, false, nil)

	return svc, store
}

func seedPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 200, G: 40, B: 40, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	return buf.Bytes()
}

func TestEnsureAlbumCoverDownloadsAndRecords(t *testing.T) {
	svc, store := albumCoverTestService(t)

	var hits int32
	img := seedPNG(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write(img)
	}))
	defer srv.Close()
	thumb := srv.URL + "/cover.jpg"

	for _, id := range []string{"vid1", "vid2"} {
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

	cid := svc.EnsureAlbumCover(defaultLibraryID, "The Album", "The Artist", "")
	if cid == "" {
		t.Fatal("EnsureAlbumCover returned no cover id")
	}
	if !svc.art.Has(cid) {
		t.Fatalf("cover %q not in art cache", cid)
	}

	albums, _, err := store.Albums(defaultLibraryID, 10, 0)
	if err != nil || len(albums) != 1 {
		t.Fatalf("albums = %+v, err=%v", albums, err)
	}
	if albums[0].CoverID != cid {
		t.Fatalf("album cover = %q, want recorded %q", albums[0].CoverID, cid)
	}

	again := svc.EnsureAlbumCover(defaultLibraryID, "The Album", "The Artist", thumb)
	if again != cid {
		t.Fatalf("second call = %q, want %q", again, cid)
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("thumbnail downloads = %d, want 1", got)
	}
}

// A miss is not cached, so the next call retries the download.
func TestEnsureAlbumCoverRetriesAfterMiss(t *testing.T) {
	prev := ytmThumbRetryBackoff
	ytmThumbRetryBackoff = []time.Duration{time.Millisecond}
	t.Cleanup(func() { ytmThumbRetryBackoff = prev })

	svc, _ := albumCoverTestService(t)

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

	thumb := srv.URL + "/cover.jpg"
	if cid := svc.EnsureAlbumCover(defaultLibraryID, "Nope", "Nobody", thumb); cid != "" {
		t.Fatalf("EnsureAlbumCover = %q, want miss", cid)
	}
	fail.Store(false)
	hitsAfterMiss := atomic.LoadInt32(&hits)
	cid := svc.EnsureAlbumCover(defaultLibraryID, "Nope", "Nobody", thumb)
	if cid == "" || !svc.art.Has(cid) {
		t.Fatalf("retry = %q, want a recorded cover", cid)
	}
	if again := svc.EnsureAlbumCover(defaultLibraryID, "Nope", "Nobody", thumb); again != cid {
		t.Fatalf("third call = %q, want cached %q", again, cid)
	}
	if got := atomic.LoadInt32(&hits); got != hitsAfterMiss+1 {
		t.Fatalf("thumbnail downloads = %d, want %d", got, hitsAfterMiss+1)
	}
}
