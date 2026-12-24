package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dlcuy22/molo"
	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/sqlite"
	nd "github.com/dlcuy22/molow/internal/navidrome"
	"github.com/dlcuy22/molow/internal/trackcache"
	ytm "github.com/dlcuy22/ytm-go"
)

type autoMixFakePlayer struct {
	*fakePlayer
	mu       sync.Mutex
	queueIdx int
}

func newAutoMixFakePlayer() *autoMixFakePlayer {
	return &autoMixFakePlayer{fakePlayer: newFakePlayer()}
}

func (f *autoMixFakePlayer) Snapshot() molo.Snapshot {
	snap := f.fakePlayer.Snapshot()
	f.mu.Lock()
	snap.QueueIndex = f.queueIdx
	f.mu.Unlock()
	snap.Repeat = f.fakePlayer.Repeat()
	return snap
}

func (f *autoMixFakePlayer) PlayQueue(paths []string) error {
	if err := f.fakePlayer.PlayQueue(paths); err != nil {
		return err
	}
	f.mu.Lock()
	f.fakePlayer.mu.Lock()
	if len(paths) > 0 {
		f.fakePlayer.path = paths[0]
		f.fakePlayer.state = molo.Playing
		f.queueIdx = 0
	} else {
		f.fakePlayer.path = ""
		f.fakePlayer.state = molo.Idle
		f.queueIdx = -1
	}
	f.fakePlayer.mu.Unlock()
	f.mu.Unlock()
	return nil
}

func (f *autoMixFakePlayer) InsertQueueAndPlay(index int, refs []string) error {
	if err := f.fakePlayer.InsertQueueAndPlay(index, refs); err != nil {
		return err
	}
	f.mu.Lock()
	f.fakePlayer.mu.Lock()
	if len(f.fakePlayer.queue) > 0 {
		idx := len(f.fakePlayer.queue) - len(refs)
		f.queueIdx = idx
		f.fakePlayer.path = f.fakePlayer.queue[idx]
		f.fakePlayer.state = molo.Playing
	}
	f.fakePlayer.mu.Unlock()
	f.mu.Unlock()
	return nil
}

func (f *autoMixFakePlayer) Next() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fakePlayer.mu.Lock()
	defer f.fakePlayer.mu.Unlock()
	if f.queueIdx+1 < len(f.fakePlayer.queue) {
		f.queueIdx++
		f.fakePlayer.path = f.fakePlayer.queue[f.queueIdx]
		f.fakePlayer.state = molo.Playing
	} else {
		f.fakePlayer.state = molo.Stopped
	}
	return nil
}

func (f *autoMixFakePlayer) PlayIndex(index int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fakePlayer.mu.Lock()
	defer f.fakePlayer.mu.Unlock()
	if index < 0 || index >= len(f.fakePlayer.queue) {
		return molo.ErrIndexOutOfRange
	}
	f.queueIdx = index
	f.fakePlayer.path = f.fakePlayer.queue[index]
	f.fakePlayer.state = molo.Playing
	return nil
}

func (f *autoMixFakePlayer) finishTrackAtEOF() {
	f.fakePlayer.mu.Lock()
	f.fakePlayer.state = molo.Stopped
	f.fakePlayer.mu.Unlock()
}

func (f *autoMixFakePlayer) RemoveQueue(index int) error {
	if err := f.fakePlayer.RemoveQueue(index); err != nil {
		return err
	}
	return f.syncIndexAfterRemove([]int{index})
}

func (f *autoMixFakePlayer) RemoveQueueIndices(indices []int) error {
	if err := f.fakePlayer.RemoveQueueIndices(indices); err != nil {
		return err
	}
	return f.syncIndexAfterRemove(indices)
}

func (f *autoMixFakePlayer) syncIndexAfterRemove(indices []int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fakePlayer.mu.Lock()
	defer f.fakePlayer.mu.Unlock()
	if len(f.fakePlayer.queue) == 0 {
		f.queueIdx = -1
		return nil
	}
	removedBefore := 0
	for _, idx := range indices {
		if idx < f.queueIdx {
			removedBefore++
		}
	}
	f.queueIdx -= removedBefore
	if f.queueIdx >= len(f.fakePlayer.queue) {
		f.queueIdx = len(f.fakePlayer.queue) - 1
	}
	f.fakePlayer.path = f.fakePlayer.queue[f.queueIdx]
	return nil
}

func (f *autoMixFakePlayer) ClearQueue() error {
	if err := f.fakePlayer.ClearQueue(); err != nil {
		return err
	}
	f.mu.Lock()
	f.queueIdx = -1
	f.mu.Unlock()
	return nil
}

func newAutoMixTestService(t *testing.T, fn func(context.Context, string, *string, []ytm.RadioBuilderModifier) (*ytm.RadioData, error)) (*PlayerService, *autoMixFakePlayer) {
	t.Helper()
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	p := newAutoMixFakePlayer()
	idx := newYTMIndex()
	prov := newYTMProvider(idx, nil, false, nil)
	prov.songRadio = fn

	svc := &PlayerService{
		player:  p,
		closing: make(chan struct{}),
		ctx:     context.Background(),
		ytm:     idx,
		ytmProv: prov,
		state:   defaultSessionState(),
	}
	svc.index = newTagIndex()
	return svc, p
}

func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for condition")
}

func TestAutoMixStagesWithoutPollutingQueueAndPromotesHeadOnEOF(t *testing.T) {
	var radioCalls atomic.Int32
	svc, p := newAutoMixTestService(t, func(_ context.Context, songID string, cont *string, _ []ytm.RadioBuilderModifier) (*ytm.RadioData, error) {
		radioCalls.Add(1)
		if songID != "seedA" {
			t.Fatalf("seed = %q, want seedA", songID)
		}
		if cont == nil {
			return &ytm.RadioData{
				Items: []ytm.Song{
					{ID: "mix1", Name: "Mix 1", Artists: []ytm.Artist{{Name: "Artist 1"}}},
					{ID: "mix2", Name: "Mix 2", Artists: []ytm.Artist{{Name: "Artist 2"}}},
					{ID: "mix3", Name: "Mix 3", Artists: []ytm.Artist{{Name: "Artist 3"}}},
					{ID: "mix4", Name: "Mix 4", Artists: []ytm.Artist{{Name: "Artist 4"}}},
					{ID: "mix5", Name: "Mix 5", Artists: []ytm.Artist{{Name: "Artist 5"}}},
					{ID: "mix6", Name: "Mix 6", Artists: []ytm.Artist{{Name: "Artist 6"}}},
				},
				Continuation: "page2",
			}, nil
		}
		return &ytm.RadioData{
			Items: []ytm.Song{
				{ID: "mix7", Name: "Mix 7"},
			},
		}, nil
	})

	svc.ytm.put(ytmTrack{ID: "seedA", Title: "Seed A", Artist: "Seed Artist"})
	if err := svc.PlayRefs([]string{"ytm:seedA"}); err != nil {
		t.Fatalf("PlayRefs: %v", err)
	}

	waitUntil(t, func() bool {
		snap := svc.Snapshot()
		return !snap.AutoMixLoading && len(snap.UpNext) == 6
	})

	// Only the seed song is in the queue; mix tracks wait in Up Next.
	if got := p.Queue(); !slices.Equal(got, []string{"ytm:seedA"}) {
		t.Fatalf("Queue = %v, want [ytm:seedA]", got)
	}

	// Add Next / Add Queue insert ahead of Up Next without dragging Up Next in,
	// and deduplicate overlapping recommendations.
	if err := svc.InsertNextYTM("mix2"); err != nil {
		t.Fatalf("InsertNextYTM: %v", err)
	}
	if err := svc.AppendYTM("manualQ"); err != nil {
		t.Fatalf("AppendYTM: %v", err)
	}
	if got := p.Queue(); !slices.Equal(got, []string{"ytm:seedA", "ytm:mix2", "ytm:manualQ"}) {
		t.Fatalf("Queue after manual adds = %v", got)
	}
	snap := svc.Snapshot()
	if len(snap.UpNext) != 5 || snap.UpNext[0].Path != "ytm:mix1" {
		t.Fatalf("UpNext after dedup = %+v, want head mix1 and 5 items", snap.UpNext)
	}

	// TrackEnded before queue is exhausted must NOT promote Auto Mix.
	svc.noteAutoMixEvent(molo.TrackEnded{}, svc.Snapshot())
	if got := p.Queue(); len(got) != 3 {
		t.Fatalf("promoted prematurely while queue had tracks ahead: %v", got)
	}

	// Advance through manual tracks until queue reaches last track.
	_ = p.PlayIndex(2)
	p.finishTrackAtEOF()
	svc.noteAutoMixEvent(molo.TrackEnded{}, svc.Snapshot())
	svc.noteAutoMixEvent(molo.StateChanged{From: molo.Playing, To: molo.Stopped}, svc.Snapshot())

	// Only ONE song (HEAD: ytm:mix1) enters the queue and plays.
	if got := p.Queue(); !slices.Equal(got, []string{"ytm:seedA", "ytm:mix2", "ytm:manualQ", "ytm:mix1"}) {
		t.Fatalf("Queue after EOF = %v, want only mix1 appended", got)
	}
	if cur := svc.Snapshot(); cur.Path != "ytm:mix1" || cur.State != "playing" {
		t.Fatalf("active track = (%q, %q), want (ytm:mix1, playing)", cur.Path, cur.State)
	}

	// Dropping below watermark triggers continuation paging and fetches mix7.
	svc.syncAutoMix(svc.Snapshot())
	waitUntil(t, func() bool {
		return radioCalls.Load() == 2 && len(svc.Snapshot().UpNext) == 5
	})
	upNext := svc.Snapshot().UpNext
	if upNext[0].Path != "ytm:mix3" || upNext[len(upNext)-1].Path != "ytm:mix7" {
		t.Fatalf("UpNext after continuation = %+v", upNext)
	}
}

func TestAutoMixNextAtQueueEndAndPlayUpNext(t *testing.T) {
	svc, p := newAutoMixTestService(t, func(_ context.Context, _ string, _ *string, _ []ytm.RadioBuilderModifier) (*ytm.RadioData, error) {
		return &ytm.RadioData{
			Items: []ytm.Song{
				{ID: "u1", Name: "Up 1"},
				{ID: "u2", Name: "Up 2"},
				{ID: "u3", Name: "Up 3"},
			},
		}, nil
	})
	if err := svc.PlayRefs([]string{"ytm:seed"}); err != nil {
		t.Fatalf("PlayRefs: %v", err)
	}
	waitUntil(t, func() bool { return len(svc.Snapshot().UpNext) == 3 })

	// Manual Next on last track pulls HEAD u1 into queue and plays it.
	if err := svc.Next(); err != nil {
		t.Fatalf("Next: %v", err)
	}
	if got := p.Queue(); !slices.Equal(got, []string{"ytm:seed", "ytm:u1"}) {
		t.Fatalf("Queue after Next = %v", got)
	}

	// Clicking row u3 in Up Next appends and plays u3, keeping u2 in Up Next.
	if err := svc.PlayUpNext(1); err != nil {
		t.Fatalf("PlayUpNext: %v", err)
	}
	if got := p.Queue(); !slices.Equal(got, []string{"ytm:seed", "ytm:u1", "ytm:u3"}) {
		t.Fatalf("Queue after PlayUpNext = %v", got)
	}
	upNext := svc.Snapshot().UpNext
	if len(upNext) != 1 || upNext[0].Path != "ytm:u2" {
		t.Fatalf("UpNext after PlayUpNext = %+v, want [u2]", upNext)
	}
}

func TestAutoMixDisableToggleAndRepeatGuard(t *testing.T) {
	var calls atomic.Int32
	svc, p := newAutoMixTestService(t, func(_ context.Context, _ string, _ *string, _ []ytm.RadioBuilderModifier) (*ytm.RadioData, error) {
		calls.Add(1)
		return &ytm.RadioData{Items: []ytm.Song{{ID: "m1", Name: "Mix 1"}}}, nil
	})
	if err := svc.PlayRefs([]string{"ytm:seed"}); err != nil {
		t.Fatalf("PlayRefs: %v", err)
	}
	waitUntil(t, func() bool { return len(svc.Snapshot().UpNext) == 1 })

	// Repeat All/One suppresses EOF promotion.
	if err := svc.SetRepeat("one"); err != nil {
		t.Fatalf("SetRepeat: %v", err)
	}
	p.finishTrackAtEOF()
	svc.noteAutoMixEvent(molo.TrackEnded{}, svc.Snapshot())
	if got := p.Queue(); len(got) != 1 {
		t.Fatalf("promoted while Repeat=one: %v", got)
	}
	_ = svc.SetRepeat("off")

	// Toggling Disable Auto Mix clears staged Up Next and suppresses promotion.
	if err := svc.SetAutoMixDisabled(true); err != nil {
		t.Fatalf("SetAutoMixDisabled(true): %v", err)
	}
	snap := svc.Snapshot()
	if !snap.AutoMixDisabled || len(snap.UpNext) != 0 {
		t.Fatalf("expected disabled empty UpNext, got disabled=%v len=%d", snap.AutoMixDisabled, len(snap.UpNext))
	}
	p.finishTrackAtEOF()
	svc.noteAutoMixEvent(molo.TrackEnded{}, svc.Snapshot())
	if got := p.Queue(); len(got) != 1 {
		t.Fatalf("promoted while Auto Mix disabled: %v", got)
	}

	// Re-enabling Auto Mix fetches suggestions again and persists state.
	_ = p.PlayIndex(0)
	if err := svc.SetAutoMixDisabled(false); err != nil {
		t.Fatalf("SetAutoMixDisabled(false): %v", err)
	}
	waitUntil(t, func() bool { return calls.Load() >= 2 && len(svc.Snapshot().UpNext) == 1 })
}

func TestAutoMixContextActionsAndClearQueue(t *testing.T) {
	svc, p := newAutoMixTestService(t, func(_ context.Context, songID string, _ *string, _ []ytm.RadioBuilderModifier) (*ytm.RadioData, error) {
		return &ytm.RadioData{
			Items: []ytm.Song{
				{ID: songID + "_1", Name: "Mix 1"},
				{ID: songID + "_2", Name: "Mix 2"},
				{ID: songID + "_3", Name: "Mix 3"},
			},
		}, nil
	})
	if err := svc.PlayRefs([]string{"ytm:s0", "ytm:s1"}); err != nil {
		t.Fatalf("PlayRefs: %v", err)
	}
	waitUntil(t, func() bool { return len(svc.Snapshot().UpNext) == 3 })

	// Add to next from Up Next inserts after active track (index 1) without skipping s0.
	if err := svc.InsertNextUpNext(1); err != nil {
		t.Fatalf("InsertNextUpNext: %v", err)
	}
	if got := p.Queue(); !slices.Equal(got, []string{"ytm:s0", "ytm:s0_2", "ytm:s1"}) {
		t.Fatalf("Queue after InsertNextUpNext = %v", got)
	}

	// Add to queue from Up Next appends to end.
	if err := svc.AppendUpNext(1); err != nil {
		t.Fatalf("AppendUpNext: %v", err)
	}
	if got := p.Queue(); !slices.Equal(got, []string{"ytm:s0", "ytm:s0_2", "ytm:s1", "ytm:s0_3"}) {
		t.Fatalf("Queue after AppendUpNext = %v", got)
	}

	// Remove from Up Next drops remaining row cleanly.
	if err := svc.RemoveUpNext(0); err != nil {
		t.Fatalf("RemoveUpNext: %v", err)
	}
	if upNext := svc.Snapshot().UpNext; len(upNext) != 0 {
		t.Fatalf("UpNext after RemoveUpNext = %+v, want empty", upNext)
	}

	// Remove from Queue drops queued item cleanly.
	if err := svc.RemoveQueue(2); err != nil {
		t.Fatalf("RemoveQueue: %v", err)
	}
	if got := p.Queue(); !slices.Equal(got, []string{"ytm:s0", "ytm:s0_2", "ytm:s0_3"}) {
		t.Fatalf("Queue after RemoveQueue = %v", got)
	}

	// ClearQueue empties both Queue and UpNext.
	if err := svc.PlayYTMNow("fresh"); err != nil {
		t.Fatalf("PlayYTMNow: %v", err)
	}
	waitUntil(t, func() bool { return len(svc.Snapshot().UpNext) == 3 })
	if err := svc.ClearQueue(); err != nil {
		t.Fatalf("ClearQueue: %v", err)
	}
	snap := svc.Snapshot()
	if len(snap.Queue) != 0 || len(snap.UpNext) != 0 || snap.State != "idle" {
		t.Fatalf("Snapshot after ClearQueue = queue:%d upNext:%d state:%s", len(snap.Queue), len(snap.UpNext), snap.State)
	}
}

func newNavidromeAutoMixTestService(t *testing.T, libID string, srv *httptest.Server) (*PlayerService, *autoMixFakePlayer, *sqlite.Store) {
	t.Helper()
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	store, err := sqlite.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	if _, err := store.AddLibrary(library.Library{
		ID:   libID,
		Kind: library.KindNavidrome,
		Name: "Hadeka",
	}); err != nil {
		t.Fatal(err)
	}

	tracks, err := trackcache.Open(t.TempDir(), 32<<20)
	if err != nil {
		t.Fatal(err)
	}

	p := newAutoMixFakePlayer()
	svc := &PlayerService{
		player:   p,
		closing:  make(chan struct{}),
		ctx:      context.Background(),
		ytm:      newYTMIndex(),
		tracks:   tracks,
		libStore: store,
		state:    defaultSessionState(),
	}
	svc.index = newTagIndex()

	if srv != nil {
		client, err := nd.NewClient(nd.Config{
			ServerURL: srv.URL,
			Username:  "kelvin",
			Password:  "secret",
		}, srv.Client())
		if err != nil {
			t.Fatal(err)
		}
		svc.navidromeManager().setClient(libID, navidromeLibraryConfig{ServerURL: srv.URL, Username: "kelvin"}, client)
	}

	return svc, p, store
}

func TestNavidromeAutoMixBlendsRemoteSimilarAndTasteAndRefills(t *testing.T) {
	var simSongsCalls atomic.Int32
	var simArtistCalls atomic.Int32
	var seenSeeds sync.Map

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query()
		switch {
		case strings.HasSuffix(r.URL.Path, "getSimilarSongs.view"):
			simSongsCalls.Add(1)
			seed := q.Get("id")
			seenSeeds.Store(seed, true)
			var songs []map[string]any
			if seed == "s1" {
				songs = []map[string]any{
					{"id": "r1", "title": "Remote One", "artist": "Peer A", "album": "Single", "genre": "Synthwave", "duration": 180},
					{"id": "r2", "title": "Remote Two", "artist": "Peer B", "album": "Single", "genre": "Synthwave", "duration": 200},
				}
			} else {
				songs = []map[string]any{
					{"id": "refill1", "title": "Refill One", "artist": "Refill Artist", "album": "Single", "genre": "Ambient", "coverArt": "cov-refill", "duration": 190},
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"subsonic-response": map[string]any{
					"status":       "ok",
					"similarSongs": map[string]any{"song": songs},
				},
			})
		case strings.HasSuffix(r.URL.Path, "getSimilarSongs2.view"):
			simArtistCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"subsonic-response": map[string]any{
					"status": "ok",
					"similarSongs2": map[string]any{
						"song": []map[string]any{
							{"id": "a1", "title": "Artist Peer", "artist": "Peer C", "album": "EP", "genre": "Synthwave", "duration": 210},
						},
					},
				},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"subsonic-response": map[string]any{"status": "ok"}})
		}
	}))
	defer srv.Close()

	const libID = "nd_test"
	svc, p, store := newNavidromeAutoMixTestService(t, libID, srv)

	// Populate SQLite catalog with seed artist/genre + a user liked track in a different genre.
	syncRows := []sqlite.RemoteTrackSync{
		{Row: sqlite.TrackRow{NativeID: "s1", Title: "Seed Song", Artist: "Seed Artist", ArtistID: "ar-seed", Album: "Start LP", Genre: "Synthwave", DurationMs: 180_000}},
		{Row: sqlite.TrackRow{NativeID: "liked1", Title: "Liked Pop", Artist: "Fav Artist", ArtistID: "ar-fav", Album: "Pop LP", Genre: "City Pop", DurationMs: 195_000}, Liked: true},
		{Row: sqlite.TrackRow{NativeID: "rec1", Title: "Recent Jazz", Artist: "Jazz Artist", ArtistID: "ar-jazz", Album: "Night LP", Genre: "Jazz", DurationMs: 220_000}},
		{Row: sqlite.TrackRow{NativeID: "r1", Title: "Remote One", Artist: "Peer A", Album: "Single", Genre: "Synthwave", DurationMs: 180_000}},
		{Row: sqlite.TrackRow{NativeID: "r2", Title: "Remote Two", Artist: "Peer B", Album: "Single", Genre: "Synthwave", DurationMs: 200_000}},
		{Row: sqlite.TrackRow{NativeID: "a1", Title: "Artist Peer", Artist: "Peer C", Album: "EP", Genre: "Synthwave", DurationMs: 210_000}},
	}
	if err := store.SyncRemoteTracks(libID, library.KindNavidrome, syncRows, true, nil); err != nil {
		t.Fatal(err)
	}
	recentRef := library.ScopedRemoteRef(library.KindNavidrome, libID, "rec1")
	if _, err := store.RecordPlay(sqlite.PlayEvent{
		LibraryID: libID,
		Ref:       recentRef,
		Title:     "Recent Jazz",
		Artist:    "Jazz Artist",
		StartedAt: time.Now().Add(-2 * time.Hour).Unix(),
		PlayedMs:  150_000,
		Completed: true,
	}); err != nil {
		t.Fatal(err)
	}

	seedRef := library.ScopedRemoteRef(library.KindNavidrome, libID, "s1")
	if err := svc.PlayRefs([]string{seedRef}); err != nil {
		t.Fatalf("PlayRefs: %v", err)
	}

	waitUntil(t, func() bool {
		snap := svc.Snapshot()
		return !snap.AutoMixLoading && len(snap.UpNext) == 5
	})

	snap := svc.Snapshot()
	if got := p.Queue(); !slices.Equal(got, []string{seedRef}) {
		t.Fatalf("Queue = %v, want only seed %q", got, seedRef)
	}
	if simSongsCalls.Load() != 1 || simArtistCalls.Load() != 1 {
		t.Fatalf("similar calls = (%d, %d), want (1, 1)", simSongsCalls.Load(), simArtistCalls.Load())
	}
	upNextPaths := make(map[string]bool, len(snap.UpNext))
	for _, r := range snap.UpNext {
		upNextPaths[r.Path] = true
	}
	likedRef := library.ScopedRemoteRef(library.KindNavidrome, libID, "liked1")
	if !upNextPaths[likedRef] || !upNextPaths[recentRef] {
		t.Fatalf("expected taste tracks (liked + recent) blended into UpNext, got %+v", snap.UpNext)
	}

	// Advancing to the first Up Next track drops remaining count below 5 and triggers re-seed from new active track.
	if err := svc.Next(); err != nil {
		t.Fatalf("Next: %v", err)
	}
	waitUntil(t, func() bool {
		return simSongsCalls.Load() >= 2 && !svc.Snapshot().AutoMixLoading
	})
	refillRef := library.ScopedRemoteRef(library.KindNavidrome, libID, "refill1")
	var refillRow QueueRow
	foundRefill := false
	for _, r := range svc.Snapshot().UpNext {
		if r.Path == refillRef {
			refillRow = r
			foundRefill = true
			break
		}
	}
	if !foundRefill {
		t.Fatalf("expected re-seeded refill track %q in UpNext %+v", refillRef, svc.Snapshot().UpNext)
	}
	if !strings.HasPrefix(refillRow.CoverID, "ndc_") {
		t.Fatalf("expected deterministic cover hint id for unsynced song, got %q", refillRow.CoverID)
	}
	if hint := svc.lookupCoverHint(refillRow.CoverID); hint != refillRef {
		t.Fatalf("lookupCoverHint(%q) = %q, want %q", refillRow.CoverID, hint, refillRef)
	}
	if head, _ := seenSeeds.Load("s1"); head != true {
		t.Fatalf("expected initial seed s1 to be queried")
	}
}

func TestNavidromeAutoMixFallbackWhenServerHasNoSimilarAgent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"subsonic-response": map[string]any{
				"status":        "ok",
				"similarSongs":  map[string]any{"song": []any{}},
				"similarSongs2": map[string]any{"song": []any{}},
			},
		})
	}))
	defer srv.Close()

	const libID = "nd_nolastfm"
	svc, p, store := newNavidromeAutoMixTestService(t, libID, srv)
	rows := make([]sqlite.RemoteTrackSync, 0, 8)
	for i := 0; i < 8; i++ {
		rows = append(rows, sqlite.RemoteTrackSync{
			Row: sqlite.TrackRow{
				NativeID:   fmt.Sprintf("n%d", i),
				Title:      fmt.Sprintf("Catalog %d", i),
				Artist:     fmt.Sprintf("Artist %d", i%4),
				Genre:      "Electronic",
				DurationMs: 180_000,
			},
			Liked: i == 5,
		})
	}
	if err := store.SyncRemoteTracks(libID, library.KindNavidrome, rows, true, nil); err != nil {
		t.Fatal(err)
	}

	seedRef := library.ScopedRemoteRef(library.KindNavidrome, libID, "n0")
	if err := svc.PlayRefs([]string{seedRef}); err != nil {
		t.Fatalf("PlayRefs: %v", err)
	}
	waitUntil(t, func() bool {
		snap := svc.Snapshot()
		return !snap.AutoMixLoading && len(snap.UpNext) > 0
	})

	snap := svc.Snapshot()
	if len(snap.UpNext) < 4 {
		t.Fatalf("expected SQLite/taste fallback to populate UpNext, got %+v", snap.UpNext)
	}
	if err := svc.PlayUpNext(0); err != nil {
		t.Fatalf("PlayUpNext: %v", err)
	}
	if got := p.Queue(); len(got) != 2 {
		t.Fatalf("Queue after PlayUpNext = %v, want 2 items", got)
	}
}

func TestNavidromeAutoMixOfflineOnlyStagesCachedTracks(t *testing.T) {
	const libID = "nd_offline"
	// Nil server simulates disconnected/offline state.
	svc, _, store := newNavidromeAutoMixTestService(t, libID, nil)

	rows := []sqlite.RemoteTrackSync{
		{Row: sqlite.TrackRow{NativeID: "seed", Title: "Seed", Artist: "A1", Genre: "Rock", DurationMs: 180_000}},
		{Row: sqlite.TrackRow{NativeID: "cached1", Title: "Cached One", Artist: "A2", Genre: "Rock", DurationMs: 180_000}, Liked: true},
		{Row: sqlite.TrackRow{NativeID: "uncached1", Title: "Uncached One", Artist: "A3", Genre: "Rock", DurationMs: 180_000}, Liked: true},
	}
	if err := store.SyncRemoteTracks(libID, library.KindNavidrome, rows, true, nil); err != nil {
		t.Fatal(err)
	}

	cachedRef := library.ScopedRemoteRef(library.KindNavidrome, libID, "cached1")
	uncachedRef := library.ScopedRemoteRef(library.KindNavidrome, libID, "uncached1")
	if err := svc.tracks.Put(navidromeStableHash(cachedRef), []byte("audio")); err != nil {
		t.Fatal(err)
	}

	seedRef := library.ScopedRemoteRef(library.KindNavidrome, libID, "seed")
	if err := svc.PlayRefs([]string{seedRef}); err != nil {
		t.Fatalf("PlayRefs: %v", err)
	}
	waitUntil(t, func() bool {
		snap := svc.Snapshot()
		return !snap.AutoMixLoading && len(snap.UpNext) == 1
	})

	snap := svc.Snapshot()
	if snap.UpNext[0].Path != cachedRef {
		t.Fatalf("offline UpNext = %+v, want only %q", snap.UpNext, cachedRef)
	}
	if snap.UpNext[0].Path == uncachedRef {
		t.Fatalf("offline UpNext staged uncached ref %q", uncachedRef)
	}
}

func TestAutoMixPromoteUpNextIndices(t *testing.T) {
	svc, p := newAutoMixTestService(t, func(_ context.Context, songID string, _ *string, _ []ytm.RadioBuilderModifier) (*ytm.RadioData, error) {
		return &ytm.RadioData{
			Items: []ytm.Song{
				{ID: songID + "_1", Name: "Mix 1"},
				{ID: songID + "_2", Name: "Mix 2"},
				{ID: songID + "_3", Name: "Mix 3"},
				{ID: songID + "_4", Name: "Mix 4"},
			},
		}, nil
	})
	if err := svc.PlayRefs([]string{"ytm:s0", "ytm:s1"}); err != nil {
		t.Fatalf("PlayRefs: %v", err)
	}
	waitUntil(t, func() bool { return len(svc.Snapshot().UpNext) == 4 })

	// Promoting non-contiguous indices out of order preserves ascending Up Next order at target queue slot.
	if err := svc.PromoteUpNextIndices([]int{3, 1, 1}, 1); err != nil {
		t.Fatalf("PromoteUpNextIndices: %v", err)
	}
	if got := p.Queue(); !slices.Equal(got, []string{"ytm:s0", "ytm:s0_2", "ytm:s0_4", "ytm:s1"}) {
		t.Fatalf("Queue = %v, want [s0 s0_2 s0_4 s1]", got)
	}
	if upNext := svc.Snapshot().UpNext; len(upNext) != 2 || upNext[0].Path != "ytm:s0_1" || upNext[1].Path != "ytm:s0_3" {
		t.Fatalf("remaining UpNext = %+v, want [s0_1 s0_3]", upNext)
	}

	if err := svc.PromoteUpNextIndices([]int{5}, 0); err == nil {
		t.Fatal("expected out-of-range error for invalid Up Next index")
	}
}

func TestAutoMixMoveUpNextAndMoveUpNextIndices(t *testing.T) {
	svc, _ := newAutoMixTestService(t, func(_ context.Context, _ string, _ *string, _ []ytm.RadioBuilderModifier) (*ytm.RadioData, error) {
		return &ytm.RadioData{
			Items: []ytm.Song{
				{ID: "u0", Name: "Up 0"},
				{ID: "u1", Name: "Up 1"},
				{ID: "u2", Name: "Up 2"},
				{ID: "u3", Name: "Up 3"},
			},
		}, nil
	})
	if err := svc.PlayRefs([]string{"ytm:seed"}); err != nil {
		t.Fatalf("PlayRefs: %v", err)
	}
	waitUntil(t, func() bool { return len(svc.Snapshot().UpNext) == 4 })

	if err := svc.MoveUpNext(3, 1); err != nil {
		t.Fatalf("MoveUpNext: %v", err)
	}
	var paths []string
	for _, r := range svc.Snapshot().UpNext {
		paths = append(paths, r.Path)
	}
	if !slices.Equal(paths, []string{"ytm:u0", "ytm:u3", "ytm:u1", "ytm:u2"}) {
		t.Fatalf("UpNext after MoveUpNext = %v", paths)
	}

	if err := svc.MoveUpNextIndices([]int{0, 2}, 2); err != nil {
		t.Fatalf("MoveUpNextIndices: %v", err)
	}
	paths = paths[:0]
	for _, r := range svc.Snapshot().UpNext {
		paths = append(paths, r.Path)
	}
	if !slices.Equal(paths, []string{"ytm:u3", "ytm:u2", "ytm:u0", "ytm:u1"}) {
		t.Fatalf("UpNext after MoveUpNextIndices = %v", paths)
	}

	if err := svc.MoveUpNextIndices([]int{0, 2}, 3); err == nil {
		t.Fatal("expected out-of-range error for destination past end")
	}
}

func TestAutoMixSnapshotTrimsTopicArtist(t *testing.T) {
	svc, _ := newAutoMixTestService(t, func(_ context.Context, _ string, _ *string, _ []ytm.RadioBuilderModifier) (*ytm.RadioData, error) {
		return &ytm.RadioData{
			Items: []ytm.Song{
				{ID: "u0", Name: "Lover Girl", Artists: []ytm.Artist{{Name: "Laufey - Topic"}}},
				{ID: "u1", Name: "we fell in love in october", Artists: []ytm.Artist{{Name: "girl in red - Topic"}}},
			},
		}, nil
	})
	if err := svc.PlayRefs([]string{"ytm:seed"}); err != nil {
		t.Fatalf("PlayRefs: %v", err)
	}
	waitUntil(t, func() bool { return len(svc.Snapshot().UpNext) == 2 })

	upNext := svc.Snapshot().UpNext
	if upNext[0].Artist != "Laufey" {
		t.Fatalf("UpNext[0].Artist = %q, want %q", upNext[0].Artist, "Laufey")
	}
	if upNext[1].Artist != "girl in red" {
		t.Fatalf("UpNext[1].Artist = %q, want %q", upNext[1].Artist, "girl in red")
	}
}
