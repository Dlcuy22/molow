package backend

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/dlcuy22/molo"
	"github.com/dlcuy22/molow/internal/library"
)

const (
	// autoMixLowWatermark triggers a continuation fetch before Up Next runs dry
	// so sequential track completions never wait on a network round trip.
	autoMixLowWatermark = 5

	// autoMixRecentLimit caps cross-page deduplication memory so long listening
	// sessions stay bounded while avoiding immediate repeats.
	autoMixRecentLimit = 500

	// autoMixFetchTimeout bounds a single InnerTube /next radio fetch.
	autoMixFetchTimeout = 20 * time.Second

	// autoMixPromotedTTL keeps a just-promoted track recognized across the brief
	// delay between InsertQueueAndPlay and TrackChanged landing.
	autoMixPromotedTTL = 30 * time.Second
)

type autoMixItem struct {
	row   QueueRow
	track ytmTrack
}

type autoMixState struct {
	mu           sync.Mutex
	disabled     bool
	seedRef      string
	promotedRef  string
	promotedAt   time.Time
	continuation string
	fetching     bool
	loading      bool
	fetchGen     uint64
	items        []autoMixItem
	recentIDs    []string
	recentSet    map[string]struct{}
	pendingEOF   bool
}

func (a *autoMixState) setDisabled(disabled bool) {
	a.mu.Lock()
	a.disabled = disabled
	if disabled {
		a.clearLocked()
	}
	a.mu.Unlock()
}

func (a *autoMixState) resetMix() {
	a.mu.Lock()
	a.clearLocked()
	a.mu.Unlock()
}

func (a *autoMixState) clearPendingEOF() {
	a.mu.Lock()
	a.pendingEOF = false
	a.mu.Unlock()
}

func (a *autoMixState) clearLocked() {
	a.seedRef = ""
	a.promotedRef = ""
	a.promotedAt = time.Time{}
	a.continuation = ""
	a.fetching = false
	a.loading = false
	a.fetchGen++
	a.items = nil
	a.pendingEOF = false
}

func (a *autoMixState) snapshot() (rows []QueueRow, disabled bool, loading bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	disabled = a.disabled
	loading = a.loading
	if len(a.items) == 0 {
		return []QueueRow{}, disabled, loading
	}
	rows = make([]QueueRow, len(a.items))
	for i, it := range a.items {
		row := it.row
		row.Index = i
		rows[i] = row
	}

	return rows, disabled, loading
}

func (a *autoMixState) protectedRefs() []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	refs := make([]string, 0, len(a.items)+1)
	if a.seedRef != "" {
		refs = append(refs, a.seedRef)
	}
	for _, it := range a.items {
		if it.row.Path != "" {
			refs = append(refs, it.row.Path)
		}
	}

	return refs
}

func (a *autoMixState) rememberLocked(ids ...string) {
	if a.recentSet == nil {
		a.recentSet = make(map[string]struct{}, autoMixRecentLimit)
	}
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := a.recentSet[id]; ok {
			continue
		}
		if len(a.recentIDs) >= autoMixRecentLimit {
			evict := a.recentIDs[0]
			copy(a.recentIDs, a.recentIDs[1:])
			a.recentIDs[len(a.recentIDs)-1] = id
			delete(a.recentSet, evict)
		} else {
			a.recentIDs = append(a.recentIDs, id)
		}
		a.recentSet[id] = struct{}{}
	}
}

func (a *autoMixState) pruneQueuedLocked(queue []QueueRow) {
	if len(a.items) == 0 || len(queue) == 0 {
		return
	}
	inQueue := make(map[string]struct{}, len(queue)*2)
	for _, r := range queue {
		if r.Path != "" {
			inQueue[r.Path] = struct{}{}
		}
		if id := ytmID(r.Path); id != "" {
			inQueue[id] = struct{}{}
		}
	}
	kept := a.items[:0]
	for _, it := range a.items {
		if _, dupPath := inQueue[it.row.Path]; dupPath {
			continue
		}
		if it.track.ID != "" {
			if _, dupID := inQueue[it.track.ID]; dupID {
				continue
			}
		}
		it.row.Index = len(kept)
		kept = append(kept, it)
	}
	a.items = kept
}

func (a *autoMixState) popHead() (autoMixItem, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.disabled || len(a.items) == 0 {
		return autoMixItem{}, false
	}

	return a.popAtLocked(0, true)
}

func (a *autoMixState) popAt(index int) (autoMixItem, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if index < 0 || index >= len(a.items) {
		return autoMixItem{}, false
	}

	return a.popAtLocked(index, true)
}

func (a *autoMixState) removeAt(index int) (autoMixItem, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if index < 0 || index >= len(a.items) {
		return autoMixItem{}, false
	}

	return a.popAtLocked(index, false)
}

func (a *autoMixState) popAtLocked(index int, record bool) (autoMixItem, bool) {
	it := a.items[index]
	copy(a.items[index:], a.items[index+1:])
	a.items[len(a.items)-1] = autoMixItem{}
	a.items = a.items[:len(a.items)-1]
	for i := range a.items {
		a.items[i].row.Index = i
	}
	if record {
		a.promotedRef = it.row.Path
		a.promotedAt = time.Now()
	}
	if it.track.ID != "" {
		a.rememberLocked(it.track.ID)
	}

	return it, true
}

// SetAutoMixDisabled persists the Disable Auto Mix preference and clears or
// re-seeds staged Up Next suggestions immediately.
func (s *PlayerService) SetAutoMixDisabled(disabled bool) error {
	s.stateMu.Lock()
	changed := s.state.AutoMixDisabled != disabled
	if changed {
		s.state.AutoMixDisabled = disabled
	}
	s.stateMu.Unlock()
	if changed {
		s.saveStateNow()
	}

	s.autoMix.setDisabled(disabled)
	if s.player == nil {
		return nil
	}
	snap := s.Snapshot()
	if !disabled {
		s.syncAutoMix(snap)
		snap = s.Snapshot()
	}
	s.emitState(snap)

	return nil
}

// PlayUpNext promotes one Up Next track at index into the end of the queue and
// starts it without affecting any tracks the user queued before playback ends.
func (s *PlayerService) PlayUpNext(index int) error {
	if s.player == nil {
		return fmt.Errorf("player is not initialized")
	}
	item, ok := s.autoMix.popAt(index)
	if !ok {
		return fmt.Errorf("%w: %d", molo.ErrIndexOutOfRange, index)
	}
	s.autoMix.clearPendingEOF()
	s.ytm.put(item.track)

	return s.command(func() error {
		snap := s.player.Snapshot()
		queue := s.player.Queue()
		at := len(queue)
		if snap.State != molo.Playing && snap.State != molo.Paused {
			return s.player.InsertQueueAndPlay(at, []string{item.row.Path})
		}
		if err := s.player.InsertQueue(at, []string{item.row.Path}); err != nil {
			return err
		}
		if snap.QueueIndex == at-1 {
			return s.player.Next()
		}
		// Wait briefly for the engine control loop to adopt the inserted ref
		// before PlayIndex validates the grown queue length.
		deadline := time.Now().Add(500 * time.Millisecond)
		for time.Now().Before(deadline) {
			if len(s.player.Queue()) > at {
				break
			}
			time.Sleep(time.Millisecond)
		}

		return s.player.PlayIndex(at)
	})
}

// InsertNextUpNext pops one Up Next track at index and inserts it right after
// the active queue track (or starts playback if stopped/idle).
func (s *PlayerService) InsertNextUpNext(index int) error {
	if s.player == nil {
		return fmt.Errorf("player is not initialized")
	}
	item, ok := s.autoMix.removeAt(index)
	if !ok {
		return fmt.Errorf("%w: %d", molo.ErrIndexOutOfRange, index)
	}
	s.ytm.put(item.track)

	return s.command(func() error {
		snap := s.player.Snapshot()
		if snap.QueueIndex >= 0 && (snap.State == molo.Playing || snap.State == molo.Paused) {
			return s.player.InsertQueue(snap.QueueIndex+1, []string{item.row.Path})
		}

		return s.player.InsertQueueAndPlay(0, []string{item.row.Path})
	})
}

// AppendUpNext pops one Up Next track at index and appends it to the end of
// the queue without interrupting playback.
func (s *PlayerService) AppendUpNext(index int) error {
	if s.player == nil {
		return fmt.Errorf("player is not initialized")
	}
	item, ok := s.autoMix.removeAt(index)
	if !ok {
		return fmt.Errorf("%w: %d", molo.ErrIndexOutOfRange, index)
	}
	s.ytm.put(item.track)

	return s.command(func() error {
		return s.player.InsertQueue(len(s.player.Queue()), []string{item.row.Path})
	})
}

// RemoveUpNext removes one track at index from staged Up Next suggestions.
func (s *PlayerService) RemoveUpNext(index int) error {
	if _, ok := s.autoMix.removeAt(index); !ok {
		return fmt.Errorf("%w: %d", molo.ErrIndexOutOfRange, index)
	}
	if s.player == nil {
		return nil
	}
	snap := s.Snapshot()
	s.syncAutoMix(snap)
	snap = s.Snapshot()
	s.emitState(snap)

	return nil
}

func (s *PlayerService) nextWithAutoMix() error {
	s.autoMix.clearPendingEOF()
	if s.player == nil {
		return nil
	}
	snap := s.player.Snapshot()
	queue := s.player.Queue()
	if repeatName(snap.Repeat) == "off" && len(queue) > 0 && snap.QueueIndex >= len(queue)-1 {
		if item, ok := s.autoMix.popHead(); ok {
			s.ytm.put(item.track)
			return s.command(func() error {
				curSnap := s.player.Snapshot()
				curQueue := s.player.Queue()
				at := len(curQueue)
				if curSnap.State != molo.Playing && curSnap.State != molo.Paused {
					return s.player.InsertQueueAndPlay(at, []string{item.row.Path})
				}
				if err := s.player.InsertQueue(at, []string{item.row.Path}); err != nil {
					return err
				}
				return s.player.Next()
			})
		}
	}

	return s.command(func() error { return s.player.Next() })
}

func (s *PlayerService) noteAutoMixEvent(ev molo.Event, snap Snapshot) {
	if s.player == nil {
		return
	}

	var promote *autoMixItem
	s.autoMix.mu.Lock()
	switch e := ev.(type) {
	case molo.TrackEnded:
		if !s.autoMix.disabled && snap.Repeat == "off" && len(snap.Queue) > 0 && snap.QueueIdx >= len(snap.Queue)-1 {
			s.autoMix.pendingEOF = true
		} else {
			s.autoMix.pendingEOF = false
		}
	case molo.StateChanged:
		if e.To != molo.Stopped && e.To != molo.Idle {
			s.autoMix.pendingEOF = false
		}
	default:
		s.autoMix.mu.Unlock()
		return
	}

	if s.autoMix.pendingEOF && !s.autoMix.disabled &&
		(snap.State == "stopped" || snap.State == "idle") &&
		snap.Repeat == "off" &&
		len(snap.Queue) > 0 && snap.QueueIdx >= len(snap.Queue)-1 {
		s.autoMix.pendingEOF = false
		if len(s.autoMix.items) > 0 {
			it, _ := s.autoMix.popAtLocked(0, true)
			promote = &it
		}
	}
	s.autoMix.mu.Unlock()

	if promote == nil {
		return
	}

	s.ytm.put(promote.track)
	if err := s.player.InsertQueueAndPlay(len(snap.Queue), []string{promote.row.Path}); err != nil {
		s.logger().Debug("automix: promote skipped", "path", promote.row.Path, "error", err)
	}
}

func (s *PlayerService) syncAutoMix(snap Snapshot) {
	if s.ytmProv == nil {
		return
	}

	var (
		startFetch bool
		gen        uint64
		seedRef    string
		cont       *string
	)

	s.autoMix.mu.Lock()
	if s.autoMix.disabled {
		s.autoMix.mu.Unlock()
		return
	}
	if len(snap.Queue) == 0 || snap.State == "idle" {
		s.autoMix.clearLocked()
		s.autoMix.mu.Unlock()
		return
	}

	s.autoMix.pruneQueuedLocked(snap.Queue)
	if s.autoMix.promotedRef != "" && snap.Path == s.autoMix.promotedRef && time.Since(s.autoMix.promotedAt) < autoMixPromotedTTL {
		s.autoMix.promotedRef = ""
		s.autoMix.promotedAt = time.Time{}
	}

	seedInQueue := false
	if s.autoMix.seedRef != "" {
		for _, r := range snap.Queue {
			if r.Path == s.autoMix.seedRef {
				seedInQueue = true
				break
			}
		}
	}

	if s.autoMix.seedRef == "" || !seedInQueue {
		if isYTMRef(snap.Path) {
			s.autoMix.clearLocked()
			s.autoMix.seedRef = snap.Path
			s.autoMix.loading = true
			s.autoMix.fetching = true
			for _, r := range snap.Queue {
				if id := ytmID(r.Path); id != "" {
					s.autoMix.rememberLocked(id)
				}
			}
			gen = s.autoMix.fetchGen
			seedRef = s.autoMix.seedRef
			startFetch = true
		} else if !seedInQueue {
			s.autoMix.clearLocked()
		}
	} else if len(s.autoMix.items) < autoMixLowWatermark && s.autoMix.continuation != "" && !s.autoMix.fetching {
		s.autoMix.fetching = true
		gen = s.autoMix.fetchGen
		seedRef = s.autoMix.seedRef
		c := s.autoMix.continuation
		cont = &c
		startFetch = true
	}
	s.autoMix.mu.Unlock()

	if startFetch {
		go s.fetchAutoMixPage(gen, seedRef, cont)
	}
}

func (s *PlayerService) fetchAutoMixPage(gen uint64, seedRef string, continuation *string) {
	parent := s.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, autoMixFetchTimeout)
	defer cancel()

	results, nextCont, err := s.ytmProv.songRadioPage(ctx, seedRef, continuation)
	if err != nil {
		s.logger().Info("automix: GetSongRadio failed", "seed", seedRef, "error", err)
	}

	libID := ytmRefLibraryID(seedRef)
	var liveQueue []string
	if s.player != nil {
		liveQueue = s.player.Queue()
	}
	inQueue := make(map[string]struct{}, len(liveQueue)*2)
	for _, ref := range liveQueue {
		if ref != "" {
			inQueue[ref] = struct{}{}
		}
		if id := ytmID(ref); id != "" {
			inQueue[id] = struct{}{}
		}
	}

	var notify bool
	var toCache []ytmTrack

	s.autoMix.mu.Lock()
	if s.autoMix.disabled || s.autoMix.fetchGen != gen || s.autoMix.seedRef != seedRef {
		s.autoMix.mu.Unlock()
		return
	}
	s.autoMix.fetching = false
	s.autoMix.loading = false

	if err == nil {
		s.autoMix.continuation = nextCont

		inMix := make(map[string]struct{}, len(s.autoMix.items))
		for _, it := range s.autoMix.items {
			if it.track.ID != "" {
				inMix[it.track.ID] = struct{}{}
			}
		}

		fresh := make([]autoMixItem, 0, len(results))
		fallback := make([]autoMixItem, 0, len(results))
		for _, r := range results {
			if r.VideoID == "" {
				continue
			}
			if _, queued := inQueue[r.VideoID]; queued {
				continue
			}
			if _, dup := inMix[r.VideoID]; dup {
				continue
			}
			ref := ytmRef(r.VideoID)
			if libID != "" {
				ref = library.ScopedRemoteRef(library.KindYTM, libID, r.VideoID)
			}
			if _, queuedRef := inQueue[ref]; queuedRef {
				continue
			}

			track := ytmTrack{
				ID:           r.VideoID,
				Title:        r.Title,
				Artist:       r.Artist,
				Album:        r.Album,
				DurationMs:   r.DurationMs,
				ThumbnailURL: r.Thumbnail,
				ArtistID:     r.ArtistID,
				MediaKind:    r.mediaKind,
			}
			if existing, ok := s.ytm.lookup(ref); ok && existing.CoverID != "" {
				track.CoverID = existing.CoverID
			}
			item := autoMixItem{
				track: track,
				row: QueueRow{
					Path:    ref,
					Name:    track.Title,
					Title:   track.Title,
					Artist:  track.Artist,
					Album:   track.Album,
					CoverID: track.coverID(),
				},
			}
			inMix[r.VideoID] = struct{}{}

			if _, seenRecent := s.autoMix.recentSet[r.VideoID]; seenRecent {
				fallback = append(fallback, item)
			} else {
				fresh = append(fresh, item)
			}
		}

		chosen := fresh
		if len(chosen) == 0 {
			chosen = fallback
		}
		for _, item := range chosen {
			item.row.Index = len(s.autoMix.items)
			s.autoMix.items = append(s.autoMix.items, item)
			toCache = append(toCache, item.track)
		}
	}
	notify = true
	s.autoMix.mu.Unlock()

	for _, t := range toCache {
		s.ytm.put(t)
		s.recordCoverHint(t.coverID(), ytmRef(t.ID))
	}
	if notify && s.player != nil {
		s.emitState(s.Snapshot())
	}
}
