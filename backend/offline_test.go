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
	if got := s.CachedTrackRefs(refs, false); len(got) != 0 {
		t.Fatalf("before download: %v", got)
	}
	_ = s.tracks.SetMaxBytes(0)
	if err := s.CacheTracks(refs); err != nil {
		t.Fatal(err)
	}
	srv.Close()
	if got := s.CachedTrackRefs(append(refs, "ytm:missing", "/song.mp3"), true); len(got) != 2 || got[0] != refs[0] || got[1] != refs[1] {
		t.Fatalf("cached refs: %v", got)
	}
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

func TestOfflineBatchProgress(t *testing.T) {
	store, dir := newCacheTestStore(t)
	commitCachedTrack(t, store, dir, "saved", trackcache.Meta{Ref: "ytm:lib:saved"})
	var events []ActivityEvent
	s := &PlayerService{tracks: store, emitHook: func(name string, data any) {
		if name == eventActivity {
			events = append(events, data.(ActivityEvent))
		}
	}}
	err := s.CacheTracks([]string{"ytm:lib:missing", "/local", "ytm:lib:saved", "ytm:lib:saved"})
	if err == nil || len(events) != 3 || events[0].State != "running" || events[1].Done != 1 {
		t.Fatal(err, events)
	}
	last := events[2]
	if last.LibraryID != "lib" || last.Total != 2 || last.Done != 2 || last.State != "error" || !strings.Contains(last.Detail, "missing") {
		t.Fatal(last)
	}
	if err := store.Clear(); err != nil || !store.Has("saved") {
		t.Fatal("successful download lost", err)
	}
}

func TestOfflinePromotion(t *testing.T) {
	store, dir := newCacheTestStore(t)
	s := &PlayerService{tracks: store}
	for key, ref := range map[string]string{"song": "ytm:lib:song", navidromeStableHash("navidrome:lib:song"): "navidrome:lib:song"} {
		commitCachedTrack(t, store, dir, key, trackcache.Meta{Ref: ref})
		if len(s.CachedTrackRefs([]string{ref}, false)) != 1 || len(s.CachedTrackRefs([]string{ref}, true)) != 0 {
			t.Fatal("automatic copy must be removable but not protected")
		}
		r, _, ok := store.Get(key)
		if !ok {
			t.Fatal("missing copy")
		}
		err := s.RemoveCachedTracks([]string{ref})
		r.Close()
		if err == nil || err.Error() != "Cannot remove while track is playing" {
			t.Fatalf("playing track removal: %v", err)
		}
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
