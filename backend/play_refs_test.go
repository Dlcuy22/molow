package backend

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/dlcuy22/molo"
	"github.com/dlcuy22/molo/provider"
)

type delayedAudio struct {
	provider.LocalAudio
	ready <-chan struct{}
}

func (a delayedAudio) Open(ctx context.Context, ref string) (provider.Source, error) {
	select {
	case <-ctx.Done():
		return provider.Source{}, ctx.Err()
	case <-a.ready:
		return a.LocalAudio.Open(ctx, ref)
	}
}

func TestPlayRefsAtDelayedOpen(t *testing.T) {
	ready := make(chan struct{})
	p, err := molo.New(molo.WithBackend("fake"), molo.WithProviders(delayedAudio{ready: ready}))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s := &PlayerService{player: p, index: newTagIndex(), ytm: newYTMIndex(), ctx: t.Context()}
	first := engineFixture(t, "decode/testdata/mono_1s.opus")
	chosen := engineFixture(t, "decode/testdata/stereo_2s.opus")
	refs := []string{first, chosen, chosen, first}
	err = s.PlayRefsAt(refs, 2)
	close(ready)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.After(3 * time.Second)
	for {
		select {
		case event := <-p.Events():
			if _, ok := event.(molo.TrackChanged); !ok {
				continue
			}
			snap := s.Snapshot()
			if snap.Path != chosen || snap.QueueIdx != 2 || !snap.Queue[2].Active || snap.Queue[0].Active {
				t.Fatalf("playing %q but queue index is %d, want 2", snap.Path, snap.QueueIdx)
			}
			return
		case <-deadline:
			t.Fatal("track did not start")
		}
	}
}

type contextPlayer struct {
	*fakePlayer
	started  []string
	position int
	shuffle  bool
}

func (p *contextPlayer) PlayQueue(refs []string) error {
	p.started = append(p.started, refs[0])
	p.shuffle = false
	return p.fakePlayer.PlayQueue(refs)
}
func (p *contextPlayer) PlayIndex(index int) error {
	p.started = append(p.started, p.Queue()[index])
	p.position = index
	return nil
}
func (p *contextPlayer) MoveQueue(from, to int) error {
	if from == p.position {
		p.position = to
	}
	return p.fakePlayer.MoveQueue(from, to)
}
func (p *contextPlayer) Shuffled() bool           { return p.shuffle }
func (p *contextPlayer) SetShuffle(on bool) error { p.shuffle = on; return nil }

func TestPlayRefsAt(t *testing.T) {
	for _, shuffle := range []bool{true, false} {
		p := &contextPlayer{fakePlayer: newFakePlayer(), shuffle: shuffle}
		s := &PlayerService{player: p, index: newTagIndex(), ytm: newYTMIndex(), ctx: t.Context()}
		if err := s.PlayRefsAt([]string{"a", "b", "", "a", "c"}, 3); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(p.started, []string{"a"}) || p.position != 2 || !slices.Equal(p.Queue(), []string{"a", "b", "a", "c"}) || p.shuffle != shuffle {
			t.Fatal(p.started, p.position, p.Queue(), p.shuffle)
		}
		if err := s.PlayRefsAt([]string{"a", ""}, 1); err != molo.ErrIndexOutOfRange {
			t.Fatal(err)
		}
	}
}
