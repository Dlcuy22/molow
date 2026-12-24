package backend

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"sync"
	"time"

	"github.com/dlcuy22/molo"
	"github.com/dlcuy22/molow/internal/library"
	libhome "github.com/dlcuy22/molow/internal/library/home"
	ndlib "github.com/dlcuy22/molow/internal/library/navidrome"
	"github.com/dlcuy22/molow/internal/library/sqlite"
	nd "github.com/dlcuy22/molow/internal/navidrome"
)

const (
	// autoMixLowWatermark triggers a background refill before Up Next runs dry
	// so sequential track completions never wait on a network round trip.
	autoMixLowWatermark = 5

	// autoMixRecentLimit caps cross-page deduplication memory so long listening
	// sessions stay bounded while avoiding immediate repeats.
	autoMixRecentLimit = 500

	// autoMixFetchTimeout bounds a single remote radio fetch.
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
	refillSeed   string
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
	a.refillSeed = ""
	a.promotedRef = ""
	a.promotedAt = time.Time{}
	a.continuation = ""
	a.fetching = false
	a.loading = false
	a.fetchGen++
	a.items = nil
	a.pendingEOF = false
}

func autoMixKind(ref string) string {
	switch {
	case isYTMRef(ref):
		return "ytm"
	case isNavidromeRef(ref):
		return "navidrome"
	default:
		return ""
	}
}

func autoMixTrackKeys(ref string) []string {
	if ref == "" {
		return nil
	}
	if isYTMRef(ref) {
		if id := ytmID(ref); id != "" && id != ref {
			return []string{ref, id}
		}
	}

	return []string{ref}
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
		row.Artist = trimArtistTopic(row.Artist)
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
		for _, k := range autoMixTrackKeys(r.Path) {
			inQueue[k] = struct{}{}
		}
	}
	kept := a.items[:0]
	for _, it := range a.items {
		dup := false
		for _, k := range autoMixTrackKeys(it.row.Path) {
			if _, ok := inQueue[k]; ok {
				dup = true
				break
			}
		}
		if !dup && it.track.ID != "" {
			if _, ok := inQueue[it.track.ID]; ok {
				dup = true
			}
		}
		if dup {
			continue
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

func sortedUniqueIndices(indices []int) []int {
	sorted := slices.Clone(indices)
	slices.Sort(sorted)
	return slices.Compact(sorted)
}

func (a *autoMixState) validateIndicesLocked(sorted, orig []int) error {
	if sorted[0] < 0 || sorted[len(sorted)-1] >= len(a.items) {
		return fmt.Errorf("%w: %v", molo.ErrIndexOutOfRange, orig)
	}
	return nil
}

func (a *autoMixState) popIndices(indices []int) ([]autoMixItem, error) {
	if len(indices) == 0 {
		return nil, nil
	}
	sorted := sortedUniqueIndices(indices)

	a.mu.Lock()
	defer a.mu.Unlock()

	if err := a.validateIndicesLocked(sorted, indices); err != nil {
		return nil, err
	}
	out := make([]autoMixItem, len(sorted))
	for i, idx := range sorted {
		out[i] = a.items[idx]
	}
	for i := len(sorted) - 1; i >= 0; i-- {
		a.popAtLocked(sorted[i], false)
	}

	return out, nil
}

func (a *autoMixState) moveIndices(indices []int, to int) error {
	if len(indices) == 0 {
		return fmt.Errorf("%w: empty indices", molo.ErrIndexOutOfRange)
	}
	sorted := sortedUniqueIndices(indices)

	a.mu.Lock()
	defer a.mu.Unlock()

	if err := a.validateIndicesLocked(sorted, indices); err != nil {
		return err
	}
	if to < 0 || to > len(a.items)-len(sorted) {
		return fmt.Errorf("%w: %d", molo.ErrIndexOutOfRange, to)
	}

	sel := make(map[int]bool, len(sorted))
	moved := make([]autoMixItem, len(sorted))
	for i, idx := range sorted {
		sel[idx] = true
		moved[i] = a.items[idx]
	}
	rest := make([]autoMixItem, 0, len(a.items)-len(moved))
	for i, it := range a.items {
		if !sel[i] {
			rest = append(rest, it)
		}
	}
	next := make([]autoMixItem, 0, len(a.items))
	next = append(next, rest[:to]...)
	next = append(next, moved...)
	next = append(next, rest[to:]...)
	for i := range next {
		next[i].row.Index = i
	}
	a.items = next

	return nil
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
	if isNavidromeRef(it.row.Path) {
		a.rememberLocked(it.row.Path)
	}

	return it, true
}

func (s *PlayerService) stageAutoMixItem(it autoMixItem) {
	if isYTMRef(it.row.Path) && it.track.ID != "" {
		s.ytm.put(it.track)
	}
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
	s.stageAutoMixItem(item)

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
	s.stageAutoMixItem(item)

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
	s.stageAutoMixItem(item)

	return s.command(func() error {
		return s.player.InsertQueue(len(s.player.Queue()), []string{item.row.Path})
	})
}

// PromoteUpNextIndices pops all Up Next tracks at indices and inserts them as a
// contiguous block at position to in the queue without interrupting playback.
func (s *PlayerService) PromoteUpNextIndices(indices []int, to int) error {
	if s.player == nil {
		return fmt.Errorf("player is not initialized")
	}
	items, err := s.autoMix.popIndices(indices)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	paths := make([]string, len(items))
	for i, it := range items {
		s.stageAutoMixItem(it)
		paths[i] = it.row.Path
	}

	return s.command(func() error {
		queue := s.player.Queue()
		at := max(0, min(len(queue), to))
		return s.player.InsertQueue(at, paths)
	})
}

// MoveUpNext reorders one staged Up Next suggestion from index from to index to.
func (s *PlayerService) MoveUpNext(from, to int) error {
	return s.MoveUpNextIndices([]int{from}, to)
}

// MoveUpNextIndices gathers staged Up Next tracks at indices into a contiguous
// block at position to without altering playback.
func (s *PlayerService) MoveUpNextIndices(indices []int, to int) error {
	if err := s.autoMix.moveIndices(indices, to); err != nil {
		return err
	}
	if s.player != nil {
		s.emitState(s.Snapshot())
	}

	return nil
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
			s.stageAutoMixItem(item)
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

	s.stageAutoMixItem(*promote)
	if err := s.player.InsertQueueAndPlay(len(snap.Queue), []string{promote.row.Path}); err != nil {
		s.logger().Debug("automix: promote skipped", "path", promote.row.Path, "error", err)
	}
}

func (s *PlayerService) canMixNavidrome() bool {
	if _, ok := s.libraryStore(); ok {
		return true
	}
	s.ndMgrMu.Lock()
	mgr := s.ndMgr
	s.ndMgrMu.Unlock()
	if mgr == nil {
		return false
	}
	mgr.mu.RLock()
	has := len(mgr.clients) > 0
	mgr.mu.RUnlock()

	return has
}

func (s *PlayerService) syncAutoMix(snap Snapshot) {
	canYTM := s.ytmProv != nil
	canNavidrome := s.canMixNavidrome()
	if !canYTM && !canNavidrome {
		return
	}

	var (
		startYTM       bool
		startNavidrome bool
		gen            uint64
		seedRef        string
		cont           *string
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

	activeKind := autoMixKind(snap.Path)
	seedKind := autoMixKind(s.autoMix.seedRef)
	rememberQueued := func() {
		for _, r := range snap.Queue {
			for _, k := range autoMixTrackKeys(r.Path) {
				s.autoMix.rememberLocked(k)
			}
		}
	}

	if s.autoMix.seedRef == "" || !seedInQueue || (activeKind != "" && activeKind != seedKind) {
		switch {
		case activeKind == "ytm" && canYTM:
			s.autoMix.clearLocked()
			s.autoMix.seedRef = snap.Path
			s.autoMix.loading = true
			s.autoMix.fetching = true
			rememberQueued()
			gen = s.autoMix.fetchGen
			seedRef = s.autoMix.seedRef
			startYTM = true
		case activeKind == "navidrome" && canNavidrome:
			s.autoMix.clearLocked()
			s.autoMix.seedRef = snap.Path
			s.autoMix.refillSeed = snap.Path
			s.autoMix.loading = true
			s.autoMix.fetching = true
			rememberQueued()
			gen = s.autoMix.fetchGen
			seedRef = s.autoMix.seedRef
			startNavidrome = true
		case !seedInQueue:
			s.autoMix.clearLocked()
		}
	} else if len(s.autoMix.items) < autoMixLowWatermark && !s.autoMix.fetching {
		switch {
		case seedKind == "ytm" && canYTM && s.autoMix.continuation != "":
			s.autoMix.fetching = true
			gen = s.autoMix.fetchGen
			seedRef = s.autoMix.seedRef
			c := s.autoMix.continuation
			cont = &c
			startYTM = true
		case seedKind == "navidrome" && activeKind == "navidrome" && canNavidrome && snap.Path != s.autoMix.refillSeed:
			// Navidrome has no pagination cursor, so low-watermark refills re-seed from the playing track.
			s.autoMix.seedRef = snap.Path
			s.autoMix.refillSeed = snap.Path
			s.autoMix.fetching = true
			if len(s.autoMix.items) == 0 {
				s.autoMix.loading = true
			}
			rememberQueued()
			gen = s.autoMix.fetchGen
			seedRef = s.autoMix.seedRef
			startNavidrome = true
		}
	}
	s.autoMix.mu.Unlock()

	if startYTM {
		go s.fetchAutoMixPage(gen, seedRef, cont)
	} else if startNavidrome {
		go s.fetchNavidromeMixPage(gen, seedRef)
	}
}

func (s *PlayerService) liveQueueKeys() map[string]struct{} {
	var liveQueue []string
	if s.player != nil {
		liveQueue = s.player.Queue()
	}
	inQueue := make(map[string]struct{}, len(liveQueue)*2)
	for _, ref := range liveQueue {
		for _, k := range autoMixTrackKeys(ref) {
			inQueue[k] = struct{}{}
		}
	}

	return inQueue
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
	inQueue := s.liveQueueKeys()

	var (
		fresh    []autoMixItem
		fallback []autoMixItem
		toCache  []ytmTrack
	)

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

		fresh = make([]autoMixItem, 0, len(results))
		fallback = make([]autoMixItem, 0, len(results))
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
	s.autoMix.mu.Unlock()

	for _, t := range toCache {
		s.ytm.put(t)
		s.recordCoverHint(t.coverID(), ytmRef(t.ID))
	}
	if s.player != nil {
		s.emitState(s.Snapshot())
	}
}

func (s *PlayerService) fetchNavidromeMixPage(gen uint64, seedRef string) {
	libID, songID, ok := ndlib.ParseRef(seedRef)
	if !ok {
		s.clearAutoMixLoading(gen, seedRef)
		return
	}

	parent := s.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, autoMixFetchTimeout)
	defer cancel()

	store, hasStore := s.libraryStore()
	var (
		seedTrack    library.Track
		seedArtistID string
	)
	seedTrack.Ref = seedRef
	seedTrack.LibraryID = libID
	seedTrack.Kind = library.KindNavidrome
	seedTrack.NativeID = songID
	if hasStore {
		if tr, found, err := store.TrackByRef(seedRef); err == nil && found {
			seedTrack = tr
		}
		if rm, found, err := store.TrackRemoteMeta(seedRef); err == nil && found {
			seedArtistID = rm.ArtistID
		}
	}

	client, clientSongID, hasClient := s.navidromeClient(libID, seedRef)
	if songID == "" {
		songID = clientSongID
	}

	remoteTracks, offline := s.fetchNavidromeSimilar(ctx, client, hasClient, hasStore, store, libID, songID, &seedTrack, seedArtistID)

	inQueue := s.liveQueueKeys()
	excludeRefs := make(map[string]bool, len(inQueue)+8)
	for k := range inQueue {
		excludeRefs[k] = true
	}
	recentRefs := make(map[string]bool)

	s.autoMix.mu.Lock()
	if s.autoMix.disabled || s.autoMix.fetchGen != gen || s.autoMix.seedRef != seedRef {
		s.autoMix.mu.Unlock()
		return
	}
	for _, it := range s.autoMix.items {
		if it.row.Path != "" {
			excludeRefs[it.row.Path] = true
		}
	}
	for k := range s.autoMix.recentSet {
		recentRefs[k] = true
	}
	s.autoMix.mu.Unlock()

	var allowFilter func(library.Track) bool
	if offline {
		allowFilter = func(tr library.Track) bool {
			return s.availableOffline(tr.Ref)
		}
	}

	mixTracks, _, err := libhome.BuildNavidromeMix(store, libID, seedTrack, remoteTracks, excludeRefs, recentRefs, allowFilter, time.Now(), nil)
	if err != nil {
		s.logger().Info("automix: build navidrome mix failed", "seed", seedRef, "error", err)
	}

	liveQueue := s.liveQueueKeys()
	var hints []autoMixItem

	s.autoMix.mu.Lock()
	if s.autoMix.disabled || s.autoMix.fetchGen != gen || s.autoMix.seedRef != seedRef {
		s.autoMix.mu.Unlock()
		return
	}
	s.autoMix.fetching = false
	s.autoMix.loading = false

	inMix := make(map[string]struct{}, len(s.autoMix.items))
	for _, it := range s.autoMix.items {
		if it.row.Path != "" {
			inMix[it.row.Path] = struct{}{}
		}
	}
	for _, tr := range mixTracks {
		if tr.Ref == "" {
			continue
		}
		if _, queued := liveQueue[tr.Ref]; queued {
			continue
		}
		if _, dup := inMix[tr.Ref]; dup {
			continue
		}
		inMix[tr.Ref] = struct{}{}
		item := autoMixItem{
			row: QueueRow{
				Index:   len(s.autoMix.items),
				Path:    tr.Ref,
				Name:    tr.Title,
				Title:   tr.Title,
				Artist:  tr.Artist,
				Album:   tr.Album,
				CoverID: tr.CoverID,
			},
		}
		s.autoMix.items = append(s.autoMix.items, item)
		hints = append(hints, item)
	}
	s.autoMix.mu.Unlock()

	for _, it := range hints {
		s.recordCoverHint(it.row.CoverID, it.row.Path)
	}
	if s.player != nil {
		s.emitState(s.Snapshot())
	}
}

func (s *PlayerService) navidromeClient(libID, ref string) (*nd.Client, string, bool) {
	s.ndMgrMu.Lock()
	mgr := s.ndMgr
	s.ndMgrMu.Unlock()
	if mgr == nil {
		return nil, "", false
	}
	if libID != "" {
		if c, ok := mgr.clientForLibrary(libID); ok {
			_, songID, _ := ndlib.ParseRef(ref)
			return c, songID, true
		}
	}

	return mgr.clientForRef(ref)
}

func (s *PlayerService) clearAutoMixLoading(gen uint64, seedRef string) {
	cleared := false
	s.autoMix.mu.Lock()
	if !s.autoMix.disabled && s.autoMix.fetchGen == gen && s.autoMix.seedRef == seedRef {
		cleared = s.autoMix.loading || s.autoMix.fetching
		s.autoMix.fetching = false
		s.autoMix.loading = false
	}
	s.autoMix.mu.Unlock()
	if cleared && s.player != nil {
		s.emitState(s.Snapshot())
	}
}

func (s *PlayerService) fetchNavidromeSimilar(
	ctx context.Context,
	client *nd.Client,
	hasClient bool,
	hasStore bool,
	store *sqlite.Store,
	libID string,
	songID string,
	seedTrack *library.Track,
	seedArtistID string,
) ([]library.Track, bool) {
	if !hasClient || client == nil {
		return nil, true
	}

	if (seedTrack.Title == "" || seedArtistID == "") && songID != "" {
		if sg, err := client.GetSong(ctx, songID); err == nil {
			if seedTrack.Title == "" {
				seedTrack.Title = sg.Title
				seedTrack.Artist = sg.Artist
				seedTrack.Album = sg.Album
				seedTrack.Genre = sg.Genre
				seedTrack.Year = sg.Year
			}
			if seedArtistID == "" {
				seedArtistID = sg.ArtistID
			}
		}
	}

	var (
		wg       sync.WaitGroup
		simSongs []nd.Song
		simErr   error
		artSongs []nd.Song
		artErr   error
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		simSongs, simErr = client.GetSimilarSongs(ctx, songID, 30)
	}()
	if seedArtistID != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			artSongs, artErr = client.GetSimilarSongs2(ctx, seedArtistID, 20)
		}()
	}
	wg.Wait()

	var apiErr *nd.APIError
	simNetErr := simErr != nil && !errors.As(simErr, &apiErr)
	artNetErr := artErr != nil && !errors.As(artErr, &apiErr)
	offline := simNetErr && (seedArtistID == "" || artNetErr)
	if simErr != nil && !errors.Is(simErr, context.Canceled) {
		s.logger().Info("automix: GetSimilarSongs failed", "songId", songID, "error", simErr)
	}

	combined := make([]nd.Song, 0, len(simSongs)+len(artSongs))
	combined = append(combined, simSongs...)
	combined = append(combined, artSongs...)
	if len(combined) == 0 && !offline && !hasStore {
		if rnd, err := client.GetRandomSongs(ctx, 25, seedTrack.Genre); err == nil {
			combined = append(combined, rnd...)
		}
	}

	seen := make(map[string]bool, len(combined))
	out := make([]library.Track, 0, len(combined))
	for _, sg := range combined {
		if sg.ID == "" {
			continue
		}
		ref := navidromeRefPrefix + sg.ID
		if libID != "" {
			ref = library.ScopedRemoteRef(library.KindNavidrome, libID, sg.ID)
		}
		if seen[ref] {
			continue
		}
		seen[ref] = true
		if hasStore {
			if tr, found, err := store.TrackByRef(ref); err == nil && found {
				out = append(out, tr)
				continue
			}
		}
		coverID := ""
		if sg.CoverArt != "" {
			coverID = navidromeCoverHintID(libID, sg.CoverArt)
		}
		out = append(out, library.Track{
			Ref:        ref,
			LibraryID:  libID,
			Kind:       library.KindNavidrome,
			NativeID:   sg.ID,
			Title:      sg.Title,
			Artist:     sg.Artist,
			Album:      sg.Album,
			Genre:      sg.Genre,
			Year:       sg.Year,
			DurationMs: int64(sg.Duration) * 1000,
			CoverID:    coverID,
			Flags:      library.FlagPlayable | library.FlagLikeable,
		})
	}
	return out, offline
}

// navidromeCoverHintID builds a deterministic short id so unsynced remote tracks
// trigger /art/<id> lazy materialization via recordCoverHint and CoverBytes.
func navidromeCoverHintID(libID, coverArt string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(libID))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(coverArt))

	return fmt.Sprintf("ndc_%016x", h.Sum64())
}
