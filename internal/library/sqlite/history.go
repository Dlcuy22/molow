package sqlite

import (
	"database/sql"
	"errors"
	"fmt"
)

// PlayEvent is one recorded play. Snapshot fields freeze the track as played
// because catalogue rows move or disappear while history must keep reading as it did.
type PlayEvent struct {
	ID               int64
	TrackID          int64
	LibraryID        string
	Ref              string
	Title            string
	Artist           string
	Album            string
	CoverID          string
	ImageURL         string
	DurationMs       int64
	StartedAt        int64
	PlayedMs         int64
	Completed        bool
	Origin           string
	RemoteToken      string
	RemoteLabel      string
	RemoteOrder      int
	RemoteAccountKey string
	UtcOffsetMinutes int64
	HasUtcOffset     bool

	// DayStartUnix and DayEndUnix bound the local day a remote bucket starts
	// in. UpsertRemoteHistory uses them to match token-less repeats; they are
	// never stored.
	DayStartUnix int64
	DayEndUnix   int64
}

const playEventColumns = `
	id, track_id, library_id, ref, title, artist, album, cover_id, image_url,
	duration_ms, started_at, played_ms, completed, origin, remote_token,
	remote_label, remote_order, remote_account_key, utc_offset_minutes`

type playEventScanner interface {
	Scan(dest ...any) error
}

func scanPlayEvent(rows *sql.Rows) (PlayEvent, error) {
	return scanPlayEventRow(rows)
}

func scanPlayEventRow(rows playEventScanner) (PlayEvent, error) {
	var (
		ev        PlayEvent
		trackID   sql.NullInt64
		token     sql.NullString
		completed int
		offset    sql.NullInt64
	)
	err := rows.Scan(
		&ev.ID, &trackID, &ev.LibraryID, &ev.Ref, &ev.Title, &ev.Artist,
		&ev.Album, &ev.CoverID, &ev.ImageURL, &ev.DurationMs, &ev.StartedAt,
		&ev.PlayedMs, &completed, &ev.Origin, &token, &ev.RemoteLabel,
		&ev.RemoteOrder, &ev.RemoteAccountKey, &offset,
	)
	if trackID.Valid {
		ev.TrackID = trackID.Int64
	}
	if token.Valid {
		ev.RemoteToken = token.String
	}
	ev.Completed = completed != 0
	if offset.Valid {
		ev.UtcOffsetMinutes = offset.Int64
		ev.HasUtcOffset = true
	}

	return ev, err
}

func playEventArgs(ev PlayEvent) []any {
	var trackID any
	if ev.TrackID != 0 {
		trackID = ev.TrackID
	}
	var token any
	if ev.RemoteToken != "" {
		token = ev.RemoteToken
	}
	var offset any
	if ev.HasUtcOffset {
		offset = ev.UtcOffsetMinutes
	}
	completed := 0
	if ev.Completed {
		completed = 1
	}
	origin := ev.Origin
	if origin == "" {
		origin = "local"
	}

	return []any{
		trackID, ev.LibraryID, ev.Ref, ev.Title, ev.Artist, ev.Album,
		ev.CoverID, ev.ImageURL, ev.DurationMs, ev.StartedAt, ev.PlayedMs,
		completed, origin, token, ev.RemoteLabel, ev.RemoteOrder,
		ev.RemoteAccountKey, offset,
	}
}

const playEventInsert = `INSERT INTO play_event (
	track_id, library_id, ref, title, artist, album, cover_id, image_url,
	duration_ms, started_at, played_ms, completed, origin, remote_token,
	remote_label, remote_order, remote_account_key, utc_offset_minutes
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

// TrackIDForRef resolves a playable ref to its catalogue row id, mirroring
// TrackByRef. History rows link to the track when one exists so a later jump
// to the track stays possible after the snapshot fields take over display.
func (s *Store) TrackIDForRef(ref string) (int64, bool, error) {
	track, found, err := s.TrackByRef(ref)
	if err != nil || !found {
		return 0, found, err
	}
	var id int64
	err = s.db.QueryRow(
		`SELECT t.id`+trackFrom+` WHERE t.library_id = ? AND t.kind = ? AND t.native_id = ? ORDER BY t.id LIMIT 1`,
		track.LibraryID, string(track.Kind), track.NativeID,
	).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}

	return id, id != 0, nil
}

// RecordPlay writes one locally played event and returns its id.
func (s *Store) RecordPlay(ev PlayEvent) (int64, error) {
	res, err := s.db.Exec(playEventInsert, playEventArgs(ev)...)
	if err != nil {
		return 0, fmt.Errorf("library: record play: %w", err)
	}

	return res.LastInsertId()
}

// HistoryPage returns recorded plays newest first, optionally scoped to one
// library. Rows sharing a started_at keep server order through remote_order.
func (s *Store) HistoryPage(libraryID string, limit, offset int) ([]PlayEvent, int, error) {
	where := ""
	args := []any{}
	if libraryID != "" {
		where = " WHERE library_id = ?"
		args = append(args, libraryID)
	}
	total, err := s.count(`SELECT COUNT(*) FROM play_event`+where, args...)
	if err != nil {
		return nil, 0, err
	}
	queryArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.Query(
		`SELECT`+playEventColumns+` FROM play_event`+where+
			` ORDER BY started_at DESC, remote_order DESC, id DESC LIMIT ? OFFSET ?`,
		queryArgs...,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []PlayEvent
	for rows.Next() {
		ev, err := scanPlayEvent(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, ev)
	}

	return out, total, rows.Err()
}

// HistoryByIDs returns the given play events in no particular order.
func (s *Store) HistoryByIDs(ids []int64) ([]PlayEvent, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var out []PlayEvent
	for start := 0; start < len(ids); start += 500 {
		end := min(start+500, len(ids))
		args := make([]any, 0, end-start)
		placeholders := ""
		for _, id := range ids[start:end] {
			if placeholders != "" {
				placeholders += ","
			}
			placeholders += "?"
			args = append(args, id)
		}
		rows, err := s.db.Query(`SELECT`+playEventColumns+` FROM play_event WHERE id IN (`+placeholders+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			ev, err := scanPlayEvent(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, ev)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	return out, nil
}

// DeleteHistory removes the given play events.
func (s *Store) DeleteHistory(ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	for start := 0; start < len(ids); start += 500 {
		end := min(start+500, len(ids))
		args := make([]any, 0, end-start)
		placeholders := ""
		for _, id := range ids[start:end] {
			if placeholders != "" {
				placeholders += ","
			}
			placeholders += "?"
			args = append(args, id)
		}
		if _, err := s.db.Exec(`DELETE FROM play_event WHERE id IN (`+placeholders+`)`, args...); err != nil {
			return fmt.Errorf("library: delete history: %w", err)
		}
	}

	return nil
}

// samePlayEvent compares the fields an upstream refresh may change. A zero
// track link on either side counts as matching.
func samePlayEvent(a, b PlayEvent) bool {
	trackOK := a.TrackID == 0 || b.TrackID == 0 || a.TrackID == b.TrackID

	return trackOK &&
		a.LibraryID == b.LibraryID && a.Ref == b.Ref && a.Title == b.Title &&
		a.Artist == b.Artist && a.Album == b.Album && a.CoverID == b.CoverID &&
		a.ImageURL == b.ImageURL && a.DurationMs == b.DurationMs &&
		a.StartedAt == b.StartedAt && a.RemoteToken == b.RemoteToken &&
		a.RemoteLabel == b.RemoteLabel && a.RemoteOrder == b.RemoteOrder &&
		a.RemoteAccountKey == b.RemoteAccountKey
}

func queryPlayEvent(db interface {
	QueryRow(query string, args ...any) *sql.Row
}, query string, args ...any) (PlayEvent, bool, error) {
	ev, err := scanPlayEventRow(db.QueryRow(query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return PlayEvent{}, false, nil
	}
	if err != nil {
		return PlayEvent{}, false, err
	}

	return ev, true, nil
}

// UpsertRemoteHistory merges one fetched upstream page into the play events.
// A token match refreshes the stored row in place. Without a token match, a
// same-track row from the same local day matches by position, because the
// upstream carries no per-play time to key on. A match against a locally
// recorded row is left alone: sync never converts or rewrites local plays.
// It returns how many rows were inserted or changed.
func (s *Store) UpsertRemoteHistory(events []PlayEvent) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	batchTokens := make(map[string]bool)
	for _, ev := range events {
		if ev.RemoteToken != "" {
			batchTokens[ev.RemoteToken] = true
		}
	}

	changed := 0
	for _, ev := range events {
		if ev.Ref == "" && ev.RemoteToken == "" {
			continue
		}
		ev.Origin = "ytm"

		var existing PlayEvent
		var found bool
		if ev.RemoteToken != "" {
			existing, found, err = queryPlayEvent(tx,
				`SELECT`+playEventColumns+` FROM play_event WHERE remote_token = ?`, ev.RemoteToken)
			if err != nil {
				return 0, err
			}
		}
		if !found && ev.Ref != "" && ev.DayStartUnix != 0 && ev.DayEndUnix > ev.DayStartUnix {
			// A row whose token another entry in this batch will claim
			// belongs to that exact match, never to this day fallback.
			candidates, qerr := tx.Query(
				`SELECT`+playEventColumns+` FROM play_event
				  WHERE origin = 'ytm' AND ref = ? AND started_at >= ? AND started_at < ?
				  ORDER BY (remote_order = ?) DESC, id DESC LIMIT 20`,
				ev.Ref, ev.DayStartUnix, ev.DayEndUnix, ev.RemoteOrder)
			if qerr != nil {
				return 0, qerr
			}
			for candidates.Next() {
				cand, serr := scanPlayEvent(candidates)
				if serr != nil {
					candidates.Close()
					return 0, serr
				}
				if cand.RemoteToken != "" && cand.RemoteToken != ev.RemoteToken && batchTokens[cand.RemoteToken] {
					continue
				}
				existing, found = cand, true
				break
			}
			if cerr := candidates.Err(); cerr != nil {
				candidates.Close()
				return 0, cerr
			}
			candidates.Close()
		}
		if found {
			if existing.Origin != "ytm" {
				continue
			}
			if samePlayEvent(existing, ev) {
				continue
			}
			if ev.TrackID == 0 {
				ev.TrackID = existing.TrackID
			}
			if ev.RemoteToken == "" {
				ev.RemoteToken = existing.RemoteToken
			}
			if !ev.HasUtcOffset && existing.HasUtcOffset {
				ev.HasUtcOffset = true
				ev.UtcOffsetMinutes = existing.UtcOffsetMinutes
			}
			ev.PlayedMs = existing.PlayedMs
			ev.Completed = existing.Completed
			args := playEventArgs(ev)
			if _, err := tx.Exec(
				`UPDATE play_event SET track_id = ?, library_id = ?, ref = ?, title = ?,
					artist = ?, album = ?, cover_id = ?, image_url = ?, duration_ms = ?,
					started_at = ?, played_ms = ?, completed = ?, origin = ?,
					remote_token = ?, remote_label = ?, remote_order = ?,
					remote_account_key = ?, utc_offset_minutes = ?
				  WHERE id = ?`,
				append(args, existing.ID)...,
			); err != nil {
				return 0, err
			}
			changed++
			continue
		}
		if _, err := tx.Exec(playEventInsert, playEventArgs(ev)...); err != nil {
			return 0, err
		}
		changed++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}

	return changed, nil
}
