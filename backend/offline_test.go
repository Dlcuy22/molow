package backend

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dlcuy22/molow/internal/trackcache"
	ytm "github.com/dlcuy22/ytm-go"
)

func TestOfflineDownloadAndReplay(t *testing.T) {
	data := fixtureBytes(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/audio" || strings.Contains(r.URL.Path, "/stream") {
			w.Header().Set("Content-Type", "audio/webm")
			_, _ = w.Write(data)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"subsonic-response":{"status":"ok","song":{"id":"song","title":"Test"}}}`))
	}))
	defer srv.Close()
	s, _, _ := newNavidromeTestService(t)
	s.ytmProv = &ytmProvider{index: newYTMIndex(), tracks: s.tracks, http: srv.Client(), resolve: func(context.Context, string) (*ytm.Streams, error) {
		return ytmStreams(srv.URL+"/audio", time.Now().Add(time.Hour)), nil
	}}
	s.ensureSourceRouter()
	lib, err := s.AddNavidromeLibrary("Test", "", srv.URL, "user", "test")
	if err != nil {
		t.Fatal(err)
	}
	refs := []string{"ytm:offline1", "navidrome:" + lib.ID + ":song"}
	_ = s.tracks.SetMaxBytes(0)
	if err := s.CacheTracks(refs); err != nil {
		t.Fatal(err)
	}
	srv.Close()
	for _, ref := range refs {
		src, err := s.sources.Open(s.ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		dec, err := src.Opener(s.ctx.Done())
		if err != nil {
			t.Fatal(err)
		}
		_ = dec.Close()
	}
}

func TestOfflinePromotion(t *testing.T) {
	store, dir := newCacheTestStore(t)
	s := &PlayerService{tracks: store}
	for key, ref := range map[string]string{"song": "ytm:lib:song", navidromeStableHash("navidrome:lib:song"): "navidrome:lib:song"} {
		commitCachedTrack(t, store, dir, key, trackcache.Meta{Ref: ref})
		if err := s.CacheTracks([]string{ref}); err != nil {
			t.Fatal(err)
		}
		if err := store.Clear(); err != nil || !store.Has(key) {
			t.Fatal("lost manual copy", err)
		}
		if err := s.RemoveCachedTracks([]string{ref}); err != nil || store.Has(key) {
			t.Fatal("manual removal", err)
		}
	}
}

func TestOfflineActiveTransfer(t *testing.T) {
	for _, interrupted := range []bool{false, true} {
		store, _ := newCacheTestStore(t)
		_ = store.SetMaxBytes(0)
		tracker := trackcache.NewStreamTracker(nil)
		b := trackcache.NewStreamBuffer("song", store, nil)
		b.SetMeta(trackcache.Meta{Ref: "ytm:song"})
		if err := b.InitFile(); err != nil {
			t.Fatal(err)
		}
		tracker.Track("ytm:song", b)
		if err := b.Append([]byte("bytes")); err != nil {
			t.Fatal(err)
		}
		b.MarkVerified()
		r, err := b.Reader()
		if err != nil {
			t.Fatal(err)
		}
		s := &PlayerService{tracks: store, streams: tracker, ctx: context.Background()}
		if err := s.CacheTracks([]string{"ytm:song"}); err != nil {
			t.Fatal(err)
		}
		if store.Has("song") {
			t.Fatal("partial download exposed")
		}
		if interrupted {
			b.Finish(errors.New("interrupted"))
		} else {
			b.Finish(nil)
		}
		_ = r.Close()
		if store.Has("song") == interrupted {
			t.Fatal("incorrect cache state")
		}
	}
}
