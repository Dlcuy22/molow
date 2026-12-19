package backend

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dlcuy22/molo"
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
