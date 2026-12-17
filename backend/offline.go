package backend

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/sqlite"
	"github.com/dlcuy22/molow/internal/trackcache"
)

func (s *PlayerService) availableOffline(ref string) bool {
	if key := cacheKeyFor(ref); key != "" {
		return s.tracks.Has(key)
	}
	if ref == "" {
		return false
	}
	info, err := os.Stat(ref)
	return err == nil && info.Mode().IsRegular()
}

func (s *PlayerService) LibraryTrackQuery(id string, q sqlite.TrackQuery, limit, offset int) (library.Page, error) {
	store, ok := s.libraryStore()
	if !ok {
		return library.Page{}, errors.New("library unavailable")
	}
	items, total, err := store.QueryTracks(id, q, limit, offset, s.availableOffline)
	if err != nil {
		return library.Page{}, err
	}
	return library.Page{Shelves: []library.Shelf{{
		ID: "tracks", Title: "Songs", Kind: "tracks", Layout: "list", Items: items, Total: total, Cursor: ytmNextCursor(offset+len(items), total),
	}}}, nil
}

func cacheKeyFor(ref string) string {
	kind, _, id, ok := library.ParseRemoteRef(ref)
	if ok {
		switch kind {
		case library.KindYTM:
			return id
		case library.KindNavidrome:
			return navidromeStableHash(ref)
		}
	}
	return ""
}

// Manual opens use the provider's normal transfer and decoder verification,
// but never attach the decoder to the player or replace playback progress.
type offlineTransfer struct{ buffer *trackcache.StreamBuffer }
type offlineKey struct{}

func trackTransfer(ctx context.Context, tracker *trackcache.StreamTracker, ref string, b *trackcache.StreamBuffer, meta trackcache.Meta) {
	if transfer, ok := ctx.Value(offlineKey{}).(*offlineTransfer); ok {
		transfer.buffer = b
		meta.Protected = true
		b.SetMeta(meta)
		return
	}
	b.SetMeta(meta)
	tracker.Track(ref, b)
}

func (s *PlayerService) CacheTracks(refs []string) error {
	return s.changeCopies(refs, false)
}

func (s *PlayerService) RemoveCachedTracks(refs []string) error {
	return s.changeCopies(refs, true)
}

func (s *PlayerService) changeCopies(refs []string, remove bool) error {
	if s.tracks == nil {
		return errors.New("audio cache unavailable")
	}
	seen := make(map[string]bool)
	var pending []string
	for _, ref := range refs {
		key := cacheKeyFor(ref)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		pending = append(pending, ref)
	}
	if len(pending) == 0 {
		return errors.New("no remote tracks")
	}

	_, id, _, _ := library.ParseRemoteRef(pending[0])
	if id == "" {
		id = s.activeLibraryIDValue()
	}
	activity := ActivityEvent{
		ID: "cache:" + id, LibraryID: id, Kind: "cache", Title: "Caching tracks",
		State: "running", Total: len(pending),
	}
	if remove {
		activity.Title = "Removing cached tracks"
	}
	s.offlineMu.Lock()
	defer s.offlineMu.Unlock()
	var failures []error
	for i, ref := range pending {
		activity.Done = i
		s.emitActivity(activity)
		key := cacheKeyFor(ref)
		var err error
		if remove {
			err = s.tracks.Remove(key)
		} else {
			err = s.saveCopy(ref, key)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", ref, err))
		}
	}
	activity.Done = len(pending)
	activity.State = "done"
	activity.Detail = "Downloads saved or in progress"
	if remove {
		activity.Detail = "Cache removed"
	}
	err := errors.Join(failures...)
	if err != nil {
		activity.State = "error"
		activity.Detail = fmt.Sprintf("%d of %d failed: %s", len(failures), len(pending), failures[0])
	}
	s.emitActivity(activity)
	return err
}

func (s *PlayerService) saveCopy(ref, key string) error {
	if s.streams.ProtectActive(key) {
		return nil
	}
	if s.tracks.Has(key) {
		return s.tracks.Protect(key)
	}
	if s.sources == nil {
		return errors.New("source unavailable")
	}
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Minute)
	defer cancel()
	transfer := &offlineTransfer{}
	src, err := s.sources.Open(context.WithValue(ctx, offlineKey{}, transfer), ref)
	if err != nil {
		return err
	}
	if src.Opener == nil {
		return errors.New("source cannot be downloaded")
	}
	dec, err := src.Opener(ctx.Done())
	if err != nil {
		return err
	}
	if transfer.buffer != nil {
		err = transfer.buffer.Wait(ctx)
	}
	closeErr := dec.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return s.tracks.Protect(key)
}
