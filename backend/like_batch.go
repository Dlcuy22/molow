package backend

import (
	"errors"
	"fmt"
	"time"

	"github.com/dlcuy22/molow/internal/library"
	ytm "github.com/dlcuy22/ytm-go"
)

type LikeTarget struct {
	LibraryID string `json:"libraryId"`
	Ref       string `json:"ref"`
}

// SetLikedBatch drains one ordered queue at a time. Return failed and unstarted
// refs so the UI can keep successful edits even if the session expires.
func (s *PlayerService) SetLikedBatch(queue []LikeTarget, liked bool) ([]string, error) {
	if len(queue) == 0 || len(queue) > 50 {
		return nil, errors.New("select between 1 and 50 tracks")
	}
	s.likeBatchMu.Lock()
	defer s.likeBatchMu.Unlock()

	id := queue[0].LibraryID
	ev := ActivityEvent{
		ID: "likes:" + id, LibraryID: id, Kind: "likes", State: "running",
		Title: "Liking tracks", Total: len(queue),
	}
	if !liked {
		ev.Title = "Unliking tracks"
	}
	s.emitActivity(ev)
	var failed []string
	for i, target := range queue {
		err := s.applyLike(target, liked)
		var response *ytm.InnerTubeError
		if errors.Is(err, ytm.ErrSessionExpired) || errors.Is(err, ytm.ErrRateLimited) ||
			(errors.As(err, &response) && response.ResponseCode == 429) ||
			(err != nil && s.ctx.Err() != nil) {
			for _, pending := range queue[i:] {
				failed = append(failed, pending.Ref)
			}
			break
		}
		if err != nil {
			failed = append(failed, target.Ref)
		}
		ev.Done++
		if ev.Done < ev.Total {
			s.emitActivity(ev)
		}
	}
	ev.State = "done"
	ev.Detail = "Likes updated"
	if len(failed) > 0 {
		ev.State = "error"
		ev.Detail = fmt.Sprintf("%d of %d tracks failed", len(failed), len(queue))
	}
	s.emitActivity(ev)
	return failed, nil
}

func (s *PlayerService) applyLike(target LikeTarget, liked bool) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	key := target.Ref
	if isYTMRef(key) {
		key = library.ScopedRemoteRef(library.KindYTM, target.LibraryID, ytmID(key))
	}
	if store, ok := s.libraryStore(); ok {
		row, found, err := store.TrackByRef(key)
		if err != nil || (found && row.Liked == liked) {
			return err
		}
	}
	if isYTMRef(key) {
		if delay := time.Until(s.nextYTMLike); delay > 0 {
			select {
			case <-s.ctx.Done():
				return s.ctx.Err()
			case <-time.After(delay):
			}
		}
		defer func() { s.nextYTMLike = time.Now().Add(300 * time.Millisecond) }()
	}
	return s.SetLiked(target.LibraryID, target.Ref, liked)
}
