package backend

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/sqlite"
	ytm "github.com/dlcuy22/ytm-go"
)

// historyMinPlayedMs is the listened time a play must reach before it is
// recorded, so skips and accidental taps stay out of history.
const historyMinPlayedMs = 30_000

// historyTrackMeta freezes what the player showed for one track session.
// The recorder reads it at track end, when the live snapshot has already
// moved on to the next track.
type historyTrackMeta struct {
	Ref        string
	Title      string
	Artist     string
	Album      string
	CoverID    string
	ImageURL   string
	DurationMs int64
}

func (s *PlayerService) pauseListenHistory() bool {
	s.appSettingsMu.Lock()
	defer s.appSettingsMu.Unlock()

	return s.appSettings.Playback.PauseListenHistory
}

func (s *PlayerService) shareHistoryToYTM() bool {
	s.appSettingsMu.Lock()
	defer s.appSettingsMu.Unlock()

	return s.appSettings.Playback.ShareHistoryToYTM
}

func (s *PlayerService) activeLibraryIDValue() string {
	s.libMu.Lock()
	defer s.libMu.Unlock()

	return s.activeLibraryID
}

// historyMetaFromSnapshot captures the display meta for the snapshot's track.
// Remote thumbnails the snapshot does not carry come from the YTM index.
func (s *PlayerService) historyMetaFromSnapshot(snap Snapshot) historyTrackMeta {
	meta := historyTrackMeta{
		Ref:        snap.Path,
		Title:      snap.Title,
		Artist:     snap.Artist,
		Album:      snap.Album,
		CoverID:    snap.CoverID,
		DurationMs: snap.Duration,
	}
	if snap.Path != "" {
		if t, ok := s.ytm.lookup(snap.Path); ok {
			meta.ImageURL = t.ThumbnailURL
		}
	}

	return meta
}

// recordHistoryPlay writes one finished play session to the store. Plays
// below the listened threshold record an early skip when appropriate instead.
// A remote track with no catalogue row is upserted first so the event can link
// to it; the snapshot fields carry the display either way.
func (s *PlayerService) recordHistoryPlay(meta historyTrackMeta, listenedMs int64, startedAt time.Time) {
	if s.libStore == nil || meta.Ref == "" || listenedMs <= 0 || s.pauseListenHistory() {
		return
	}
	if listenedMs < historyMinPlayedMs {
		if meta.DurationMs <= 0 || listenedMs < meta.DurationMs/2 {
			s.recordHistorySkip(meta, startedAt)
		}
		return
	}
	ev := sqlite.PlayEvent{
		Ref:          meta.Ref,
		Title:        meta.Title,
		Artist:       meta.Artist,
		Album:        meta.Album,
		CoverID:      meta.CoverID,
		ImageURL:     meta.ImageURL,
		DurationMs:   meta.DurationMs,
		StartedAt:    startedAt.Unix(),
		PlayedMs:     listenedMs,
		Origin:       "local",
		HasUtcOffset: true,
	}
	_, offset := startedAt.Zone()
	ev.UtcOffsetMinutes = int64(offset / 60)
	if meta.DurationMs > 0 && listenedMs >= meta.DurationMs/2 {
		ev.Completed = true
	}

	if tr, found, err := s.libStore.TrackByRef(meta.Ref); err == nil && found {
		ev.LibraryID = tr.LibraryID
		if ev.Title == "" {
			ev.Title = tr.Title
		}
		if ev.Artist == "" {
			ev.Artist = tr.Artist
		}
		if ev.Album == "" {
			ev.Album = tr.Album
		}
		if ev.CoverID == "" {
			ev.CoverID = tr.CoverID
		}
		if ev.ImageURL == "" {
			ev.ImageURL = tr.ImageURL
		}
		if id, ok, err := s.libStore.TrackIDForRef(meta.Ref); err == nil && ok {
			ev.TrackID = id
		}
	} else if kind, libID, native, ok := library.ParseRemoteRef(meta.Ref); ok {
		if libID == "" {
			libID = s.resolveHistoryRemoteLibrary(kind)
		} else if !s.libraryAcceptsTrackKind(libID, kind) {
			libID = ""
		}
		if libID != "" {
			id, err := s.libStore.UpsertRemoteTrack(libID, kind, sqlite.TrackRow{
				NativeID:     native,
				Title:        ev.Title,
				Artist:       ev.Artist,
				Album:        ev.Album,
				DurationMs:   ev.DurationMs,
				CoverID:      ev.CoverID,
				ThumbnailURL: ev.ImageURL,
			})
			if err == nil {
				ev.TrackID = id
				ev.LibraryID = libID
			}
		}
	}
	if ev.ImageURL == "" && s.ytm != nil {
		if t, ok := s.ytm.lookup(meta.Ref); ok {
			ev.ImageURL = t.ThumbnailURL
		}
	}
	if ev.LibraryID == "" {
		if kind, _, _, ok := library.ParseRemoteRef(meta.Ref); ok {
			ev.LibraryID = s.resolveHistoryRemoteLibrary(kind)
		} else {
			ev.LibraryID = s.activeLibraryIDValue()
		}
	}

	if _, err := s.libStore.RecordPlay(ev); err != nil {
		s.logger().Warn("history: record play failed", "ref", meta.Ref, "error", err)
	}
}

func (s *PlayerService) recordHistorySkip(meta historyTrackMeta, at time.Time) {
	var libID string
	artist := meta.Artist
	if tr, found, err := s.libStore.TrackByRef(meta.Ref); err == nil && found {
		libID = tr.LibraryID
		if artist == "" {
			artist = tr.Artist
		}
	} else if kind, parsedLibID, _, ok := library.ParseRemoteRef(meta.Ref); ok {
		if parsedLibID == "" {
			libID = s.resolveHistoryRemoteLibrary(kind)
		} else if s.libraryAcceptsTrackKind(parsedLibID, kind) {
			libID = parsedLibID
		}
	} else {
		libID = s.activeLibraryIDValue()
	}
	if libID == "" {
		return
	}
	if err := s.libStore.RecordSkip(sqlite.SkipEvent{
		LibraryID: libID,
		Ref:       meta.Ref,
		Artist:    artist,
		SkippedAt: at.Unix(),
	}); err != nil {
		s.logger().Warn("history: record skip failed", "ref", meta.Ref, "error", err)
	}
}

func (s *PlayerService) libraryAcceptsTrackKind(libraryID string, kind library.Kind) bool {
	if s == nil || s.libStore == nil || libraryID == "" {
		return false
	}
	row, err := s.libStore.LibraryRow(libraryID)
	if err != nil {
		return false
	}

	return row.Kind == library.KindLocal || row.Kind == kind
}

func (s *PlayerService) resolveHistoryRemoteLibrary(kind library.Kind) string {
	active := s.activeLibraryIDValue()
	if s.libraryAcceptsTrackKind(active, kind) {
		return active
	}
	if kind == library.KindYTM {
		return s.ytmScopeLibrary()
	}

	return ""
}

// HistoryEntry is one served play row: the recorded snapshot plus how the
// play happened. PlayedAt is unix seconds.
type HistoryEntry struct {
	ID          int64  `json:"id"`
	Ref         string `json:"ref"`
	LibraryID   string `json:"libraryId"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Album       string `json:"album"`
	CoverID     string `json:"coverId"`
	ImageURL    string `json:"imageUrl,omitempty"`
	DurationMs  int64  `json:"durationMs"`
	PlayedAt    int64  `json:"playedAt"`
	PlayedMs    int64  `json:"playedMs"`
	Completed   bool   `json:"completed"`
	Origin      string `json:"origin"`
	RemoteLabel string `json:"remoteLabel,omitempty"`
}

// HistoryResult is one page of history rows with the cross-library total.
type HistoryResult struct {
	Entries []HistoryEntry `json:"entries"`
	Total   int            `json:"total"`
}

// History returns recorded plays newest first. An empty libraryID reads
// across every library.
func (s *PlayerService) History(libraryID string, limit, offset int) (HistoryResult, error) {
	if s.libStore == nil {
		return HistoryResult{Entries: []HistoryEntry{}}, nil
	}
	if limit <= 0 {
		limit = 60
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	rows, total, err := s.libStore.HistoryPage(libraryID, limit, offset)
	if err != nil {
		return HistoryResult{}, err
	}
	out := make([]HistoryEntry, 0, len(rows))
	for _, ev := range rows {
		out = append(out, HistoryEntry{
			ID:          ev.ID,
			Ref:         ev.Ref,
			LibraryID:   ev.LibraryID,
			Title:       ev.Title,
			Artist:      ev.Artist,
			Album:       ev.Album,
			CoverID:     ev.CoverID,
			ImageURL:    ev.ImageURL,
			DurationMs:  ev.DurationMs,
			PlayedAt:    ev.StartedAt,
			PlayedMs:    ev.PlayedMs,
			Completed:   ev.Completed,
			Origin:      ev.Origin,
			RemoteLabel: ev.RemoteLabel,
		})
	}

	return HistoryResult{Entries: out, Total: total}, nil
}

// DeleteHistory removes the given play events locally. Upstream removal for
// imported rows rides the same call when history sharing is on.
func (s *PlayerService) DeleteHistory(ids []int64) error {
	if s.libStore == nil || len(ids) == 0 {
		return nil
	}
	if err := s.removeHistoryRemote(ids); err != nil {
		return err
	}

	return s.libStore.DeleteHistory(ids)
}

// removeHistoryRemote deletes imported rows from the account that issued
// their tokens. It runs only while history is unpaused and sharing is on,
// and a failure aborts the local delete so the rows stay in step.
func (s *PlayerService) removeHistoryRemote(ids []int64) error {
	if s.pauseListenHistory() || !s.shareHistoryToYTM() || s.libStore == nil {
		return nil
	}
	rows, err := s.libStore.HistoryByIDs(ids)
	if err != nil {
		return err
	}
	byLibrary := make(map[string][]string)
	for _, ev := range rows {
		if ev.Origin == "ytm" && ev.RemoteToken != "" {
			byLibrary[ev.LibraryID] = append(byLibrary[ev.LibraryID], ev.RemoteToken)
		}
	}
	if len(byLibrary) == 0 {
		return nil
	}
	libraryIDs := make([]string, 0, len(byLibrary))
	for libID := range byLibrary {
		libraryIDs = append(libraryIDs, libID)
	}
	slices.Sort(libraryIDs)

	for _, libID := range libraryIDs {
		srcAny, ok := s.librarySource(libID)
		if !ok {
			continue
		}
		src, ok := srcAny.(*ytmSource)
		if !ok {
			continue
		}
		ops, err := src.signedInOps()
		if err != nil {
			return err
		}
		if ops.sendFeedback == nil {
			continue
		}
		tokens := byLibrary[libID]
		for start := 0; start < len(tokens); start += 100 {
			end := min(start+100, len(tokens))
			ctx, cancel := context.WithTimeout(src.syncCtx(context.Background()), 30*time.Second)
			err := ops.sendFeedback(ctx, tokens[start:end]...)
			cancel()
			if err != nil {
				return err
			}
		}
	}

	return nil
}

// historySyncThrottle bounds upstream history imports per library. Opening
// the History page refreshes at most this often unless forced by a sync.
const historySyncThrottle = 5 * time.Minute

// SyncHistory imports upstream history for every signed-in YouTube Music
// library. It is safe to call on every History page open: the per-library
// throttle keeps repeat calls cheap.
func (s *PlayerService) SyncHistory() error {
	s.libMu.Lock()
	var libraryIDs []string
	for id, srcAny := range s.libs {
		if _, ok := srcAny.(*ytmSource); ok {
			libraryIDs = append(libraryIDs, id)
		}
	}
	s.libMu.Unlock()
	slices.Sort(libraryIDs)

	var firstErr error
	for _, id := range libraryIDs {
		if err := s.syncLibraryHistory(id, true); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	return firstErr
}

func (s *PlayerService) syncLibraryHistory(libraryID string, force bool) error {
	if s.libStore == nil || s.pauseListenHistory() {
		return nil
	}
	s.histSyncMu.Lock()
	if s.histLastSync == nil {
		s.histLastSync = make(map[string]time.Time)
	}
	if last, ok := s.histLastSync[libraryID]; ok && !force && time.Since(last) < historySyncThrottle {
		s.histSyncMu.Unlock()
		return nil
	}
	s.histSyncMu.Unlock()

	srcAny, ok := s.librarySource(libraryID)
	if !ok {
		return nil
	}
	src, ok := srcAny.(*ytmSource)
	if !ok {
		return nil
	}
	ops, err := src.signedInOps()
	if err != nil {
		return err
	}
	if ops.getHistory == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(src.syncCtx(context.Background()), 2*time.Minute)
	defer cancel()
	entries, complete, err := ops.getHistory(ctx)
	if err != nil {
		if errors.Is(err, ytm.ErrSessionExpired) {
			src.markExpired()
		}
		return err
	}
	if !complete {
		// A partial page cannot be told apart from deletions upstream, so
		// nothing is applied from it.
		s.logger().Warn("history: upstream fetch incomplete, keeping local history", "library", libraryID)
		return nil
	}

	now := time.Now()
	events := make([]sqlite.PlayEvent, 0, len(entries))
	for i, entry := range entries {
		bucket, ok := parseHistoryBucket(entry.PlayedText, now)
		if !ok {
			continue
		}
		res := ytmSongToResult(entry.Song)
		if res.VideoID == "" {
			continue
		}
		ref := library.ScopedRemoteRef(library.KindYTM, libraryID, res.VideoID)
		ev := sqlite.PlayEvent{
			LibraryID:        libraryID,
			Ref:              ref,
			Title:            res.Title,
			Artist:           trimArtistTopic(res.Artist),
			Album:            res.Album,
			ImageURL:         res.Thumbnail,
			DurationMs:       res.DurationMs,
			StartedAt:        bucket.Unix(),
			DayStartUnix:     bucket.Unix(),
			DayEndUnix:       bucket.AddDate(0, 0, 1).Unix(),
			Origin:           "ytm",
			RemoteToken:      entry.FeedbackToken,
			RemoteLabel:      entry.PlayedText,
			RemoteOrder:      -i,
			RemoteAccountKey: libraryID,
		}
		if tr, found, err := s.libStore.TrackByRef(ref); err == nil && found {
			ev.CoverID = tr.CoverID
			if id, ok, err := s.libStore.TrackIDForRef(ref); err == nil && ok {
				ev.TrackID = id
			}
		}
		events = append(events, ev)
	}
	if _, err := s.libStore.UpsertRemoteHistory(events); err != nil {
		return err
	}

	s.histSyncMu.Lock()
	s.histLastSync[libraryID] = time.Now()
	s.histSyncMu.Unlock()

	return nil
}

// parseHistoryBucket reads one upstream shelf label into the local midnight
// its plays bucket under. Labels it cannot read, and buckets starting in the
// future, report false so the caller skips those entries.
func parseHistoryBucket(text string, now time.Time) (time.Time, bool) {
	norm := strings.Join(strings.Fields(strings.ReplaceAll(strings.ToLower(text), "\u00a0", " ")), " ")
	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	monday := today.AddDate(0, 0, -(int(today.Weekday())+6)%7)
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	yearStart := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, loc)

	var start time.Time
	switch norm {
	case "today":
		start = today
	case "yesterday":
		start = today.AddDate(0, 0, -1)
	case "this week":
		start = monday
	case "last week":
		start = monday.AddDate(0, 0, -7)
	case "this month":
		start = monthStart
	case "last month":
		start = monthStart.AddDate(0, -1, 0)
	case "this year":
		start = yearStart
	case "last year":
		start = yearStart.AddDate(-1, 0, 0)
	default:
		if parsed, ok := parseRelativeBucket(norm, now, today, monday, monthStart, yearStart); ok {
			start = parsed
		} else if parsed, ok := parseMonthBucket(norm); ok {
			start = parsed
		} else {
			return time.Time{}, false
		}
	}
	if start.After(today) {
		return time.Time{}, false
	}

	return start, true
}

func parseRelativeBucket(norm string, now, today, monday, monthStart, yearStart time.Time) (time.Time, bool) {
	fields := strings.Fields(norm)
	if len(fields) != 3 || fields[2] != "ago" {
		return time.Time{}, false
	}
	n, err := strconv.Atoi(fields[0])
	if err != nil || n <= 0 {
		return time.Time{}, false
	}
	unit := strings.TrimSuffix(fields[1], "s")
	switch unit {
	case "day":
		return today.AddDate(0, 0, -n), true
	case "week":
		return monday.AddDate(0, 0, -7*n), true
	case "month":
		return monthStart.AddDate(0, -n, 0), true
	case "year":
		return yearStart.AddDate(-n, 0, 0), true
	case "hour":
		return localMidnight(now.Add(-time.Duration(n) * time.Hour)), true
	case "minute":
		return localMidnight(now.Add(-time.Duration(n) * time.Minute)), true
	case "second":
		return localMidnight(now.Add(-time.Duration(n) * time.Second)), true
	}

	return time.Time{}, false
}

func localMidnight(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func parseMonthBucket(norm string) (time.Time, bool) {
	for _, layout := range []string{"January 2006", "Jan 2006"} {
		if parsed, err := time.Parse(layout, norm); err == nil {
			return time.Date(parsed.Year(), parsed.Month(), 1, 0, 0, 0, 0, time.Local), true
		}
		if titled := titleFirst(norm); titled != norm {
			if parsed, err := time.Parse(layout, titled); err == nil {
				return time.Date(parsed.Year(), parsed.Month(), 1, 0, 0, 0, 0, time.Local), true
			}
		}
	}

	return time.Time{}, false
}
