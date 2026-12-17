package backend

import (
	"slices"
	"testing"

	"github.com/dlcuy22/molo"
)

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
