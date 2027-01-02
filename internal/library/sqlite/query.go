package sqlite

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dlcuy22/molow/internal/library"
)

// refSQL derives a row's playable ref. A local track is played by its file
// path, which track_file owns so a moved file resolves to its new path without
// touching a stored ref; a missing file has no ref, which the caller treats as
// unplayable. Remote tracks in a remote library emit an instance-scoped ref
// ("<kind>:<libraryId>:<nativeId>"), while remote tracks imported into a local
// library emit an unscoped ref ("<kind>:<nativeId>").
const refSQL = `CASE
	WHEN t.kind = 'local' THEN COALESCE((SELECT f.path FROM track_file f
	                                     WHERE f.track_id = t.id AND f.missing = 0
	                                     ORDER BY f.path LIMIT 1), '')
	WHEN t.kind <> '' AND lib.kind <> 'local' THEN t.kind || ':' || t.library_id || ':' || t.native_id
	WHEN t.kind <> '' THEN t.kind || ':' || t.native_id
	ELSE ''
END`

const trackColumns = `
	t.library_id, t.kind, t.native_id, t.title, t.artist, t.album, t.album_artist,
	t.genre, t.year, t.track_no, t.disc_no, t.duration_ms, t.cover_id,
	` + refSQL + ` AS ref,
	(l.ref IS NOT NULL) AS liked`

const trackFrom = ` FROM track t
	JOIN library lib ON lib.id = t.library_id
	LEFT JOIN like l ON l.ref = (` + refSQL + `)`

func scanTrack(rows *sql.Rows) (library.Track, error) {
	var t library.Track
	err := rows.Scan(
		&t.LibraryID, &t.Kind, &t.NativeID, &t.Title, &t.Artist, &t.Album,
		&t.AlbumArtist, &t.Genre, &t.Year, &t.TrackNo, &t.DiscNo, &t.DurationMs,
		&t.CoverID, &t.Ref, &t.Liked,
	)
	t.Flags = library.FlagPlayable
	if t.Ref == "" {
		t.Flags = 0
	}

	return t, err
}

// Tracks returns the catalogue in album order: artist, album, disc, track.
func (s *Store) Tracks(libraryID string, limit, offset int) ([]library.Track, int, error) {
	return s.QueryTracks(libraryID, TrackQuery{}, limit, offset, nil)
}

type TrackQuery struct {
	Field   string `json:"field"`
	Desc    bool   `json:"desc"`
	Liked   bool   `json:"liked"`
	Offline bool   `json:"offline"`
	Search  string `json:"search"`
}

// QueryTracks applies the list order before slicing. Only availability queries
// require checking files beyond the requested page.
func (s *Store) QueryTracks(libraryID string, q TrackQuery, limit, offset int, available func(string) bool) ([]library.Track, int, error) {
	where := ` WHERE t.library_id = ?`
	args := []any{libraryID}
	if q.Liked {
		where += ` AND l.ref IS NOT NULL`
	}
	for _, word := range strings.Fields(q.Search) {
		where += ` AND instr(lower(t.title || ' ' || t.artist || ' ' || t.album || ' ' || COALESCE(NULLIF(t.year,0),'')),lower(?)) > 0`
		args = append(args, word)
	}
	order := `t.artist COLLATE NOCASE, t.album COLLATE NOCASE,
	          COALESCE(NULLIF(t.disc_no, 0), 1),
	          CASE WHEN t.track_no > 0 THEN 0 ELSE 1 END,
	          t.track_no, t.title COLLATE NOCASE`
	field := map[string]string{"title": "t.title COLLATE NOCASE", "artist": "t.artist COLLATE NOCASE", "album": "t.album COLLATE NOCASE", "duration": "t.duration_ms", "year": "t.year=0, t.year", "added": "t.added_at", "liked": "liked"}[q.Field]
	if field != "" {
		if q.Desc {
			field += " DESC"
		}
		order = field + ", " + order
	}
	order += ", t.id"
	full := q.Offline || q.Field == "cached"
	countFrom := ` FROM track t`
	if q.Liked {
		countFrom = trackFrom
	}
	total, err := s.count(`SELECT COUNT(*)`+countFrom+where, args...)
	if err != nil {
		return nil, 0, err
	}
	query := `SELECT` + trackColumns + trackFrom + where + " ORDER BY " + order
	if !full {
		query += " LIMIT ? OFFSET ?"
		args = append(args, limit, offset)
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items, _, err := collectTracks(rows, total)
	_ = rows.Close()
	if err == nil {
		_ = s.fillTrackArtists(items)
	}
	if err != nil {
		return nil, 0, err
	}
	if available != nil {
		for i := range items {
			items[i].Cached = available(items[i].Ref)
		}
	}
	if full {
		if q.Offline {
			items = slices.DeleteFunc(items, func(t library.Track) bool { return !t.Cached })
		}
		if q.Field == "cached" {
			slices.SortStableFunc(items, func(a, b library.Track) int {
				if a.Cached == b.Cached {
					return 0
				}
				if a.Cached == q.Desc {
					return -1
				}
				return 1
			})
		}
		total = len(items)
		items = items[min(total, max(offset, 0)):]
		if limit >= 0 {
			items = items[:min(len(items), limit)]
		}
	}
	return items, total, nil
}

// RecentTracks returns the newest-first tracks for libraryID.
func (s *Store) RecentTracks(libraryID string, limit int) ([]library.Track, error) {
	rows, err := s.db.Query(
		`SELECT`+trackColumns+trackFrom+
			` WHERE t.library_id = ?
			 ORDER BY t.added_at DESC, t.id DESC LIMIT ?`,
		libraryID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, _, err := collectTracks(rows, limit)
	_ = rows.Close()
	if err == nil {
		_ = s.fillTrackArtists(out)
	}

	return out, err
}

// Albums groups the catalogue by album and album artist. An album with no
// album-artist tag groups under its track artist, which is what a compilation
// without the tag actually is.
func (s *Store) Albums(libraryID string, limit, offset int) ([]library.Album, int, error) {
	total, err := s.count(
		`SELECT COUNT(*) FROM (
		   SELECT 1 FROM track WHERE library_id = ? AND album <> ''
		   GROUP BY album, COALESCE(NULLIF(album_artist, ''), artist)
		 )`, libraryID,
	)
	if err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(
		`SELECT t.album,
		        COALESCE(NULLIF(t.album_artist, ''), t.artist) AS album_artist,
		        COUNT(*), COALESCE(SUM(t.duration_ms), 0),
		        MIN(NULLIF(t.year, 0)),
		        COALESCE((SELECT t2.cover_id FROM track t2
		                  WHERE t2.library_id = t.library_id
		                    AND t2.album = t.album
		                    AND COALESCE(NULLIF(t2.album_artist, ''), t2.artist) = COALESCE(NULLIF(t.album_artist, ''), t.artist)
		                    AND t2.cover_id <> ''
		                  LIMIT 1), '') AS cover_id
		 FROM track t
		 WHERE t.library_id = ? AND t.album <> ''
		 GROUP BY t.album, COALESCE(NULLIF(t.album_artist, ''), t.artist)
		 ORDER BY MAX(t.added_at) DESC, t.album COLLATE NOCASE
		 LIMIT ? OFFSET ?`,
		libraryID, limit, offset,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []library.Album
	for rows.Next() {
		var (
			a     library.Album
			year  sql.NullInt64
			count int
		)
		if err := rows.Scan(&a.Name, &a.Artist, &count, &a.DurationMs, &year, &a.CoverID); err != nil {
			return nil, 0, err
		}
		a.LibraryID = libraryID
		a.SongCount = count
		if year.Valid {
			a.Year = int(year.Int64)
		}
		a.ID = albumID(libraryID, a.Name, a.Artist)
		out = append(out, a)
	}

	return out, total, rows.Err()
}

// AlbumTracks returns one album in disc and track order, treating disc_no 0 as disc 1.
func (s *Store) AlbumTracks(libraryID, album, artist string) ([]library.Track, error) {
	rows, err := s.db.Query(
		`SELECT`+trackColumns+trackFrom+
			` WHERE t.library_id = ? AND t.album = ?
			   AND COALESCE(NULLIF(t.album_artist, ''), t.artist) = ?
			 ORDER BY COALESCE(NULLIF(t.disc_no, 0), 1),
			          CASE WHEN t.track_no > 0 THEN 0 ELSE 1 END,
			          t.track_no, t.title COLLATE NOCASE`,
		libraryID, album, artist,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, _, err := collectTracks(rows, 0)
	_ = rows.Close()
	if err == nil {
		_ = s.fillTrackArtists(out)
	}

	return out, err
}

// ArtistTracks returns every track by one artist in album and track order.
func (s *Store) ArtistTracks(libraryID, artist string) ([]library.Track, error) {
	rows, err := s.db.Query(
		`SELECT`+trackColumns+trackFrom+
			` WHERE t.library_id = ? AND (
			       t.artist = ? COLLATE NOCASE
			       OR EXISTS (
			           SELECT 1 FROM track_artist ta
			           WHERE ta.library_id = t.library_id AND ta.native_id = t.native_id
			             AND (ta.name = ? COLLATE NOCASE OR (ta.artist_id <> '' AND ta.artist_id = ?))
			       )
			   )
			 ORDER BY t.album COLLATE NOCASE,
			          COALESCE(NULLIF(t.disc_no, 0), 1),
			          CASE WHEN t.track_no > 0 THEN 0 ELSE 1 END,
			          t.track_no, t.title COLLATE NOCASE`,
		libraryID, artist, artist, artist,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, _, err := collectTracks(rows, 0)
	_ = rows.Close()
	if err == nil {
		_ = s.fillTrackArtists(out)
	}

	return out, err
}

const artistCreditsCTE = `
	WITH raw_credits AS (
		SELECT
			t.library_id,
			t.native_id,
			t.album,
			t.cover_id,
			ta.name AS name,
			ta.artist_id AS artist_id
		FROM track_artist ta
		JOIN track t ON t.library_id = ta.library_id AND t.native_id = ta.native_id
		WHERE t.library_id = ? AND ta.name <> ''
		UNION ALL
		SELECT
			t.library_id,
			t.native_id,
			t.album,
			t.cover_id,
			t.artist AS name,
			t.artist_id AS artist_id
		FROM track t
		WHERE t.library_id = ? AND t.artist <> ''
		  AND NOT EXISTS (
			  SELECT 1 FROM track_artist ta
			  WHERE ta.library_id = t.library_id AND ta.native_id = t.native_id
		  )
	),
	resolved_ids AS (
		SELECT lower(name) AS lname, MIN(artist_id) AS known_id
		FROM raw_credits
		WHERE artist_id <> ''
		GROUP BY lower(name)
	),
	credits AS (
		SELECT
			rc.library_id,
			rc.native_id,
			rc.album,
			rc.cover_id,
			rc.name AS name,
			COALESCE(NULLIF(rc.artist_id, ''), r.known_id, '') AS artist_id,
			CASE
				WHEN COALESCE(NULLIF(rc.artist_id, ''), r.known_id, '') <> ''
					THEN 'id:' || COALESCE(NULLIF(rc.artist_id, ''), r.known_id)
				ELSE 'name:' || lower(rc.name)
			END AS artist_key
		FROM raw_credits rc
		LEFT JOIN resolved_ids r ON r.lname = lower(rc.name)
	) `

// Artists groups the catalogue by structured artist credit (deduped by
// artist_id when present, else case-insensitive name), falling back to
// track.artist for rows without track_artist entries.
func (s *Store) Artists(libraryID string, limit, offset int) ([]library.Artist, int, error) {
	total, err := s.count(
		artistCreditsCTE+`SELECT COUNT(DISTINCT artist_key) FROM credits`, libraryID, libraryID,
	)
	if err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(
		artistCreditsCTE+`
		 SELECT artist_key, MIN(name), COUNT(DISTINCT native_id), COUNT(DISTINCT album),
		        COALESCE(MAX(NULLIF(cover_id, '')), ''),
		        COALESCE(MAX(NULLIF(artist_id, '')), '')
		 FROM credits
		 GROUP BY artist_key
		 ORDER BY MIN(name) COLLATE NOCASE
		 LIMIT ? OFFSET ?`,
		libraryID, libraryID, limit, offset,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []library.Artist
	for rows.Next() {
		var (
			key string
			a   library.Artist
		)
		if err := rows.Scan(&key, &a.Name, &a.SongCount, &a.AlbumCount, &a.CoverID, &a.BrowseID); err != nil {
			return nil, 0, err
		}
		a.LibraryID = libraryID
		a.ID = libraryID + "\x00" + key
		out = append(out, a)
	}

	return out, total, rows.Err()
}

// Search runs the FTS index. Each term is quoted, so punctuation in a query is
// a literal rather than FTS syntax.
func (s *Store) Search(libraryID, query string, limit int) ([]library.Track, error) {
	match := ftsQuery(query)
	if match == "" {
		return nil, nil
	}
	rows, err := s.db.Query(
		`SELECT`+trackColumns+
			` FROM track t
			  JOIN library lib ON lib.id = t.library_id
			  JOIN track_fts ON track_fts.rowid = t.id
			  LEFT JOIN like l ON l.ref = (`+refSQL+`)
			  WHERE t.library_id = ? AND track_fts MATCH ?
			  ORDER BY rank LIMIT ?`,
		libraryID, match, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, _, err := collectTracks(rows, limit)
	_ = rows.Close()
	if err == nil {
		_ = s.fillTrackArtists(out)
	}

	return out, err
}

// SearchAlbums matches albums in libraryID whose album title or album artist
// contains every word of query.
func (s *Store) SearchAlbums(libraryID, query string, limit int) ([]library.Album, error) {
	words := strings.Fields(query)
	if len(words) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	where := ` WHERE t.library_id = ? AND t.album <> ''`
	args := []any{libraryID}
	for _, w := range words {
		where += ` AND instr(lower(t.album || ' ' || COALESCE(NULLIF(t.album_artist, ''), t.artist)), lower(?)) > 0`
		args = append(args, w)
	}
	trimmed := strings.TrimSpace(query)
	args = append(args, trimmed, trimmed, limit)

	rows, err := s.db.Query(
		`SELECT t.album,
		        COALESCE(NULLIF(t.album_artist, ''), t.artist) AS album_artist,
		        COUNT(*), COALESCE(SUM(t.duration_ms), 0),
		        MIN(NULLIF(t.year, 0)),
		        COALESCE((SELECT t2.cover_id FROM track t2
		                  WHERE t2.library_id = t.library_id
		                    AND t2.album = t.album
		                    AND COALESCE(NULLIF(t2.album_artist, ''), t2.artist) = COALESCE(NULLIF(t.album_artist, ''), t.artist)
		                    AND t2.cover_id <> ''
		                  LIMIT 1), '') AS cover_id
		 FROM track t`+where+`
		 GROUP BY t.album, COALESCE(NULLIF(t.album_artist, ''), t.artist)
		 ORDER BY CASE
		            WHEN lower(t.album) = lower(?) THEN 0
		            WHEN instr(lower(t.album), lower(?)) = 1 THEN 1
		            ELSE 2
		          END,
		          MAX(t.added_at) DESC, t.album COLLATE NOCASE
		 LIMIT ?`,
		args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []library.Album
	for rows.Next() {
		var (
			a     library.Album
			year  sql.NullInt64
			count int
		)
		if err := rows.Scan(&a.Name, &a.Artist, &count, &a.DurationMs, &year, &a.CoverID); err != nil {
			return nil, err
		}
		a.LibraryID = libraryID
		a.SongCount = count
		if year.Valid {
			a.Year = int(year.Int64)
		}
		a.ID = albumID(libraryID, a.Name, a.Artist)
		out = append(out, a)
	}

	return out, rows.Err()
}

// SearchArtists matches artists in libraryID whose name contains every word of
// query.
func (s *Store) SearchArtists(libraryID, query string, limit int) ([]library.Artist, error) {
	words := strings.Fields(query)
	if len(words) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	where := ` WHERE 1=1`
	args := []any{libraryID, libraryID}
	for _, w := range words {
		where += ` AND instr(lower(name), lower(?)) > 0`
		args = append(args, w)
	}
	trimmed := strings.TrimSpace(query)
	args = append(args, trimmed, trimmed, limit)

	rows, err := s.db.Query(
		artistCreditsCTE+
			`SELECT artist_key, MIN(name) AS display_name, COUNT(DISTINCT native_id), COUNT(DISTINCT album),
			        COALESCE(MAX(NULLIF(cover_id, '')), ''),
			        COALESCE(MAX(NULLIF(artist_id, '')), '')
			 FROM credits`+where+`
			 GROUP BY artist_key
			 ORDER BY CASE
			            WHEN lower(MIN(name)) = lower(?) THEN 0
			            WHEN instr(lower(MIN(name)), lower(?)) = 1 THEN 1
			            ELSE 2
			          END,
			          COUNT(DISTINCT native_id) DESC, MIN(name) COLLATE NOCASE
			 LIMIT ?`,
		args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []library.Artist
	for rows.Next() {
		var (
			key string
			a   library.Artist
		)
		if err := rows.Scan(&key, &a.Name, &a.SongCount, &a.AlbumCount, &a.CoverID, &a.BrowseID); err != nil {
			return nil, err
		}
		a.LibraryID = libraryID
		a.ID = libraryID + "\x00" + key
		out = append(out, a)
	}

	return out, rows.Err()
}

// SearchPlaylists matches playlists in libraryID whose name or description
// contains every word of query.
func (s *Store) SearchPlaylists(libraryID, query string, limit int) ([]library.Playlist, error) {
	words := strings.Fields(query)
	if len(words) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	where := ` WHERE p.library_id = ?`
	args := []any{libraryID}
	for _, w := range words {
		where += ` AND instr(lower(p.name || ' ' || p.description), lower(?)) > 0`
		args = append(args, w)
	}
	trimmed := strings.TrimSpace(query)
	args = append(args, trimmed, trimmed, limit)

	rows, err := s.db.Query(
		`SELECT p.id, p.name, p.description, p.remote_id, p.source_path, p.watched,
		        p.cover_id, p.custom_cover, p.owned,
		        (SELECT COUNT(*) FROM playlist_entry e WHERE e.playlist_id = p.id)
		 FROM playlist p`+where+`
		 ORDER BY CASE
		            WHEN lower(p.name) = lower(?) THEN 0
		            WHEN instr(lower(p.name), lower(?)) = 1 THEN 1
		            ELSE 2
		          END,
		          p.updated_at DESC, p.name COLLATE NOCASE
		 LIMIT ?`,
		args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []library.Playlist
	for rows.Next() {
		var (
			p           library.Playlist
			watched     int
			customCover int
			owned       int
		)
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.RemoteID, &p.SourcePath, &watched, &p.CoverID, &customCover, &owned, &p.TrackCount); err != nil {
			return nil, err
		}
		p.LibraryID = libraryID
		p.Watched = watched != 0
		p.CustomCover = customCover != 0
		p.Owned = owned != 0
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].CoverID != "" {
			continue
		}
		covers, err := s.PlaylistCoverIDs(out[i].ID, 4)
		if err != nil {
			return nil, err
		}
		out[i].CoverIDs = covers
	}

	return out, nil
}

// SearchPage runs multi-kind catalogue search across tracks, albums, artists,
// and playlists for libraryID and returns populated shelves.
func (s *Store) SearchPage(libraryID, query string, limit int) (library.Page, error) {
	if strings.TrimSpace(query) == "" {
		return library.Page{}, nil
	}
	if limit <= 0 {
		limit = 40
	}
	tracks, err := s.Search(libraryID, query, limit)
	if err != nil {
		return library.Page{}, err
	}
	albums, err := s.SearchAlbums(libraryID, query, limit)
	if err != nil {
		return library.Page{}, err
	}
	artists, err := s.SearchArtists(libraryID, query, limit)
	if err != nil {
		return library.Page{}, err
	}
	playlists, err := s.SearchPlaylists(libraryID, query, limit)
	if err != nil {
		return library.Page{}, err
	}

	var shelves []library.Shelf
	if len(tracks) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "search-tracks", Title: "Songs", Layout: "list", Kind: "tracks", Items: tracks,
		})
	}
	if len(albums) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "search-albums", Title: "Albums", Layout: "grid", Kind: "albums", Albums: albums,
		})
	}
	if len(artists) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "search-artists", Title: "Artists", Layout: "grid", Kind: "artists", Artists: artists,
		})
	}
	if len(playlists) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "search-playlists", Title: "Playlists", Layout: "grid", Kind: "playlists", Playlists: playlists,
		})
	}

	return library.Page{Shelves: shelves}, nil
}

// rowQuerier is the read surface both a store and a transaction expose, so a
// ref resolves the same way inside and outside a transaction.
type rowQuerier interface {
	QueryRow(query string, args ...any) *sql.Row
}

// refTrackIDInLibrary resolves ref to its track row strictly within libraryID,
// ensuring playlists in one library never link to tracks owned by another.
func refTrackIDInLibrary(q rowQuerier, libraryID, ref string) (int64, error) {
	var id int64
	if kind, refLibID, native, ok := library.ParseRemoteRef(ref); ok {
		if refLibID != "" && refLibID != libraryID {
			return 0, sql.ErrNoRows
		}
		err := q.QueryRow(
			`SELECT id FROM track WHERE library_id = ? AND kind = ? AND native_id = ? LIMIT 1`,
			libraryID, string(kind), native,
		).Scan(&id)

		return id, err
	}
	err := q.QueryRow(
		`SELECT track_id FROM track_file WHERE library_id = ? AND path = ? LIMIT 1`,
		libraryID, ref,
	).Scan(&id)

	return id, err
}

// TrackByRef resolves a playable ref back to its catalogue row. Scoped refs
// match strictly by owning library_id; unscoped remote refs prefer a local
// import row before falling back to remote libraries.
func (s *Store) TrackByRef(ref string) (library.Track, bool, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if kind, libID, native, ok := library.ParseRemoteRef(ref); ok {
		if libID != "" {
			rows, err = s.db.Query(
				`SELECT`+trackColumns+trackFrom+
					` WHERE t.library_id = ? AND t.kind = ? AND t.native_id = ? ORDER BY t.id LIMIT 1`,
				libID, string(kind), native,
			)
		} else {
			rows, err = s.db.Query(
				`SELECT`+trackColumns+trackFrom+
					` WHERE t.kind = ? AND t.native_id = ?
					  ORDER BY (CASE WHEN lib.kind = 'local' THEN 0 ELSE 1 END), t.id LIMIT 1`,
				string(kind), native,
			)
		}
	} else {
		rows, err = s.db.Query(
			`SELECT`+trackColumns+
				` FROM track t
				  JOIN library lib ON lib.id = t.library_id
				  JOIN track_file f ON f.track_id = t.id AND f.path = ?
				  LEFT JOIN like l ON l.ref = (`+refSQL+`)
				  ORDER BY t.id LIMIT 1`, ref,
		)
	}
	if err != nil {
		return library.Track{}, false, err
	}
	defer rows.Close()
	out, _, err := collectTracks(rows, 1)
	_ = rows.Close()
	if err == nil {
		_ = s.fillTrackArtists(out)
	}
	if err != nil || len(out) == 0 {
		return library.Track{}, false, err
	}

	return out[0], true, nil
}

// SetLiked inserts or removes a global like for ref.
func (s *Store) SetLiked(ref string, liked bool) error {
	if ref == "" {
		return fmt.Errorf("library: empty ref")
	}
	if liked {
		_, err := s.db.Exec(
			`INSERT INTO like (ref, created_at) VALUES (?, ?)
			 ON CONFLICT(ref) DO NOTHING`, ref, time.Now().Unix(),
		)

		return err
	}
	_, err := s.db.Exec(`DELETE FROM like WHERE ref = ?`, ref)

	return err
}

// ReconcileLibraryLikes ensures every ref in refs carries a like and, when
// pruneMissing is true, removes stale scoped likes for libraryID absent from refs.
func (s *Store) ReconcileLibraryLikes(libraryID string, refs []string, pruneMissing bool) error {
	if libraryID == "" {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().Unix()
	keep := make(map[string]bool, len(refs))
	for _, ref := range refs {
		if ref == "" {
			continue
		}
		keep[ref] = true
		if _, err := tx.Exec(
			`INSERT INTO like (ref, created_at) VALUES (?, ?)
			 ON CONFLICT(ref) DO NOTHING`, ref, now,
		); err != nil {
			return err
		}
	}

	if pruneMissing {
		prefix := "ytm:" + libraryID + ":"
		rows, err := tx.Query(
			`SELECT ref FROM like WHERE substr(ref, 1, length(?)) = ?`,
			prefix, prefix,
		)
		if err != nil {
			return err
		}
		var drop []string
		for rows.Next() {
			var ref string
			if err := rows.Scan(&ref); err != nil {
				_ = rows.Close()
				return err
			}
			if !keep[ref] {
				drop = append(drop, ref)
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
		for _, ref := range drop {
			if _, err := tx.Exec(`DELETE FROM like WHERE ref = ?`, ref); err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}

// Liked reports whether ref carries a global like.
func (s *Store) Liked(ref string) (bool, error) {
	if ref == "" {
		return false, nil
	}
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM like WHERE ref = ?`, ref).Scan(&n)

	return n > 0, err
}

// ToggleLiked flips one global like and returns its new state.
func (s *Store) ToggleLiked(ref string) (bool, error) {
	if ref == "" {
		return false, fmt.Errorf("library: empty ref")
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM like WHERE ref = ?`, ref).Scan(&n); err != nil {
		return false, err
	}
	if n > 0 {
		_, err := s.db.Exec(`DELETE FROM like WHERE ref = ?`, ref)

		return false, err
	}
	_, err := s.db.Exec(`INSERT INTO like (ref, created_at) VALUES (?, ?)`, ref, time.Now().Unix())

	return true, err
}

// Playlists lists a library's playlists with their entry counts.
func (s *Store) Playlists(libraryID string) ([]library.Playlist, error) {
	rows, err := s.db.Query(
		`SELECT p.id, p.name, p.description, p.remote_id, p.source_path, p.watched,
		        p.cover_id, p.custom_cover, p.owned,
		        (SELECT COUNT(*) FROM playlist_entry e WHERE e.playlist_id = p.id)
		 FROM playlist p WHERE p.library_id = ?
		 ORDER BY p.updated_at DESC, p.name COLLATE NOCASE`,
		libraryID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []library.Playlist
	for rows.Next() {
		var (
			p           library.Playlist
			watched     int
			customCover int
			owned       int
		)
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.RemoteID, &p.SourcePath, &watched, &p.CoverID, &customCover, &owned, &p.TrackCount); err != nil {
			return nil, err
		}
		p.LibraryID = libraryID
		p.Watched = watched != 0
		p.CustomCover = customCover != 0
		p.Owned = owned != 0
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Close the outer cursor before running follow-up queries on the single SQLite connection.
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].CoverID != "" {
			continue
		}
		covers, err := s.PlaylistCoverIDs(out[i].ID, 4)
		if err != nil {
			return nil, err
		}
		out[i].CoverIDs = covers
	}

	return out, nil
}

// PlaylistCoverIDs returns up to limit distinct non-empty track cover ids in playlist order.
func (s *Store) PlaylistCoverIDs(playlistID string, limit int) ([]string, error) {
	rows, err := s.db.Query(
		`SELECT t.cover_id
		 FROM playlist_entry e
		 JOIN track t ON t.id = e.track_id
		 WHERE e.playlist_id = ? AND t.cover_id <> ''
		 ORDER BY e.position`,
		playlistID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	seen := make(map[string]struct{}, limit)
	var out []string
	for rows.Next() {
		var cid string
		if err := rows.Scan(&cid); err != nil {
			return nil, err
		}
		if _, dup := seen[cid]; dup {
			continue
		}
		seen[cid] = struct{}{}
		out = append(out, cid)
		if len(out) == limit {
			break
		}
	}

	return out, rows.Err()
}

// SetPlaylistCover updates a playlist's stored cover_id. When custom is false,
// rows with custom_cover = 1 are left untouched so automatic mutations never
// overwrite user-selected artwork.
func (s *Store) SetPlaylistCover(playlistID, coverID string, custom bool) error {
	if custom {
		_, err := s.db.Exec(
			`UPDATE playlist SET cover_id = ?, custom_cover = 1 WHERE id = ?`,
			coverID, playlistID,
		)

		return err
	}
	_, err := s.db.Exec(
		`UPDATE playlist SET cover_id = ? WHERE id = ? AND custom_cover = 0`,
		coverID, playlistID,
	)

	return err
}

// PlaylistTracks reads a playlist in position order.
func (s *Store) PlaylistTracks(playlistID string, limit, offset int) ([]library.Track, error) {
	rows, err := s.db.Query(
		`SELECT`+trackColumns+
			` FROM playlist_entry e
			  JOIN track t ON t.id = e.track_id
			  JOIN library lib ON lib.id = t.library_id
			  LEFT JOIN like l ON l.ref = (`+refSQL+`)
			  WHERE e.playlist_id = ?
			  ORDER BY e.position LIMIT ? OFFSET ?`,
		playlistID, limit, offset,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, _, err := collectTracks(rows, limit)
	_ = rows.Close()
	if err == nil {
		_ = s.fillTrackArtists(out)
	}

	return out, err
}

// PlaylistTrackCount reports how many entries a playlist holds.
func (s *Store) PlaylistTrackCount(playlistID string) (int, error) {
	return s.count(`SELECT COUNT(*) FROM playlist_entry WHERE playlist_id = ?`, playlistID)
}

// CreatePlaylist adds a playlist and returns it.
func (s *Store) CreatePlaylist(libraryID, name string) (library.Playlist, error) {
	return s.createPlaylist(libraryID, name, "", "", false, true)
}

// CreatePlaylistWithRemote adds a playlist that mirrors a remote list, so the
// row remembers which list it came from. Imported local remote playlists start
// watched so sync picks up upstream changes.
func (s *Store) CreatePlaylistWithRemote(libraryID, name, remoteID string) (library.Playlist, error) {
	return s.createPlaylist(libraryID, name, remoteID, "", remoteID != "", true)
}

// CreatePlaylistWithSource adds a playlist backed by a watched local folder.
func (s *Store) CreatePlaylistWithSource(libraryID, name, sourcePath string, watched bool) (library.Playlist, error) {
	return s.createPlaylist(libraryID, name, "", sourcePath, watched, true)
}

func (s *Store) createPlaylistWithRemoteOwned(libraryID, name, remoteID string, owned bool) (library.Playlist, error) {
	return s.createPlaylist(libraryID, name, remoteID, "", false, owned)
}

func (s *Store) createPlaylist(libraryID, name, remoteID, sourcePath string, watched, owned bool) (library.Playlist, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return library.Playlist{}, err
	}
	id := "playlist:" + hex.EncodeToString(raw[:])
	now := time.Now().Unix()
	ownedInt := 0
	if owned {
		ownedInt = 1
	}
	watchedInt := 0
	if watched {
		watchedInt = 1
	}
	_, err := s.db.Exec(
		`INSERT INTO playlist (id, library_id, name, remote_id, source_path, watched, owned, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, libraryID, name, remoteID, sourcePath, watchedInt, ownedInt, now, now,
	)
	if err != nil {
		return library.Playlist{}, err
	}

	return library.Playlist{
		ID:         id,
		LibraryID:  libraryID,
		Name:       name,
		RemoteID:   remoteID,
		SourcePath: sourcePath,
		Watched:    watched,
		Owned:      owned,
	}, nil
}

// UpsertRemotePlaylist finds a playlist by (libraryID, remoteID), updating its
// name and ownership if present or inserting a new row when missing.
func (s *Store) UpsertRemotePlaylist(libraryID, name, remoteID string, owned bool) (library.Playlist, error) {
	if remoteID == "" {
		return s.CreatePlaylist(libraryID, name)
	}
	var (
		id            string
		existingName  string
		existingOwned int
	)
	err := s.db.QueryRow(
		`SELECT id, name, owned FROM playlist WHERE library_id = ? AND remote_id = ? LIMIT 1`,
		libraryID, remoteID,
	).Scan(&id, &existingName, &existingOwned)
	if errors.Is(err, sql.ErrNoRows) {
		return s.createPlaylistWithRemoteOwned(libraryID, name, remoteID, owned)
	}
	if err != nil {
		return library.Playlist{}, err
	}
	ownedInt := 0
	if owned {
		ownedInt = 1
	}
	// Avoid bumping updated_at when sync sees an unchanged playlist so it does
	// not jump ahead of older catalogue entries.
	if existingName != name {
		if _, err := s.db.Exec(
			`UPDATE playlist SET name = ?, owned = ?, updated_at = ? WHERE id = ?`,
			name, ownedInt, time.Now().Unix(), id,
		); err != nil {
			return library.Playlist{}, err
		}
	} else if existingOwned != ownedInt {
		if _, err := s.db.Exec(
			`UPDATE playlist SET owned = ? WHERE id = ?`,
			ownedInt, id,
		); err != nil {
			return library.Playlist{}, err
		}
	}
	return library.Playlist{ID: id, LibraryID: libraryID, Name: name, RemoteID: remoteID, Owned: owned}, nil
}

// PlaylistByID returns the playlist row matching (libraryID, playlistID).
func (s *Store) PlaylistByID(libraryID, playlistID string) (library.Playlist, bool, error) {
	return s.scanSinglePlaylist(
		`SELECT p.id, p.name, p.description, p.remote_id, p.source_path, p.watched,
		        p.cover_id, p.custom_cover, p.owned,
		        (SELECT COUNT(*) FROM playlist_entry e WHERE e.playlist_id = p.id)
		 FROM playlist p WHERE p.library_id = ? AND p.id = ? LIMIT 1`,
		libraryID, playlistID,
	)
}

// PlaylistBySourcePath returns the playlist row backed by sourcePath in libraryID.
func (s *Store) PlaylistBySourcePath(libraryID, sourcePath string) (library.Playlist, bool, error) {
	return s.scanSinglePlaylist(
		`SELECT p.id, p.name, p.description, p.remote_id, p.source_path, p.watched,
		        p.cover_id, p.custom_cover, p.owned,
		        (SELECT COUNT(*) FROM playlist_entry e WHERE e.playlist_id = p.id)
		 FROM playlist p WHERE p.library_id = ? AND p.source_path = ? LIMIT 1`,
		libraryID, sourcePath,
	)
}

// PlaylistByRemoteID returns the mirrored playlist row matching (libraryID, remoteID).
func (s *Store) PlaylistByRemoteID(libraryID, remoteID string) (library.Playlist, bool, error) {
	return s.scanSinglePlaylist(
		`SELECT p.id, p.name, p.description, p.remote_id, p.source_path, p.watched,
		        p.cover_id, p.custom_cover, p.owned,
		        (SELECT COUNT(*) FROM playlist_entry e WHERE e.playlist_id = p.id)
		 FROM playlist p WHERE p.library_id = ? AND p.remote_id = ? LIMIT 1`,
		libraryID, remoteID,
	)
}

func (s *Store) scanSinglePlaylist(query, libraryID, arg string) (library.Playlist, bool, error) {
	var (
		p           library.Playlist
		watched     int
		customCover int
		owned       int
	)
	err := s.db.QueryRow(query, libraryID, arg).Scan(
		&p.ID, &p.Name, &p.Description, &p.RemoteID, &p.SourcePath, &watched,
		&p.CoverID, &customCover, &owned, &p.TrackCount,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return library.Playlist{}, false, nil
	}
	if err != nil {
		return library.Playlist{}, false, err
	}
	p.LibraryID = libraryID
	p.Watched = watched != 0
	p.CustomCover = customCover != 0
	p.Owned = owned != 0
	return p, true, nil
}

// SetPlaylistWatched toggles automatic watching for a folder-backed or remote-backed
// playlist and keeps any matching library_root row in sync.
func (s *Store) SetPlaylistWatched(libraryID, playlistID string, watched bool) (library.Playlist, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return library.Playlist{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var sourcePath, remoteID string
	err = tx.QueryRow(
		`SELECT source_path, remote_id FROM playlist WHERE library_id = ? AND id = ? LIMIT 1`,
		libraryID, playlistID,
	).Scan(&sourcePath, &remoteID)
	if errors.Is(err, sql.ErrNoRows) {
		return library.Playlist{}, fmt.Errorf("playlist: unknown id %q", playlistID)
	}
	if err != nil {
		return library.Playlist{}, err
	}
	if sourcePath == "" && remoteID == "" {
		return library.Playlist{}, fmt.Errorf("playlist: %q has no watched source", playlistID)
	}

	w := 0
	if watched {
		w = 1
	}
	if _, err := tx.Exec(
		`UPDATE playlist SET watched = ?, updated_at = ? WHERE library_id = ? AND id = ?`,
		w, time.Now().Unix(), libraryID, playlistID,
	); err != nil {
		return library.Playlist{}, err
	}
	if sourcePath != "" {
		if _, err := tx.Exec(
			`UPDATE library_root SET watched = ? WHERE library_id = ? AND path = ?`,
			w, libraryID, sourcePath,
		); err != nil {
			return library.Playlist{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return library.Playlist{}, err
	}

	pl, _, err := s.PlaylistByID(libraryID, playlistID)
	return pl, err
}

// WatchedRemotePlaylists returns watched imported remote playlists in libraryID.
func (s *Store) WatchedRemotePlaylists(libraryID string) ([]library.Playlist, error) {
	return s.queryPlaylists(
		`SELECT p.id, p.name, p.description, p.remote_id, p.source_path, p.watched,
		        p.cover_id, p.custom_cover, p.owned,
		        (SELECT COUNT(*) FROM playlist_entry e WHERE e.playlist_id = p.id)
		 FROM playlist p WHERE p.library_id = ? AND p.remote_id <> '' AND p.watched = 1
		 ORDER BY p.rowid`,
		libraryID,
	)
}

// WatchedFolderPlaylists returns watched folder-backed playlists in libraryID.
func (s *Store) WatchedFolderPlaylists(libraryID string) ([]library.Playlist, error) {
	return s.queryPlaylists(
		`SELECT p.id, p.name, p.description, p.remote_id, p.source_path, p.watched,
		        p.cover_id, p.custom_cover, p.owned,
		        (SELECT COUNT(*) FROM playlist_entry e WHERE e.playlist_id = p.id)
		 FROM playlist p WHERE p.library_id = ? AND p.source_path <> '' AND p.watched = 1
		 ORDER BY p.rowid`,
		libraryID,
	)
}

func (s *Store) queryPlaylists(query, libraryID string) ([]library.Playlist, error) {
	rows, err := s.db.Query(query, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []library.Playlist
	for rows.Next() {
		var (
			p           library.Playlist
			watched     int
			customCover int
			owned       int
		)
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.RemoteID, &p.SourcePath, &watched, &p.CoverID, &customCover, &owned, &p.TrackCount); err != nil {
			return nil, err
		}
		p.LibraryID = libraryID
		p.Watched = watched != 0
		p.CustomCover = customCover != 0
		p.Owned = owned != 0
		out = append(out, p)
	}
	return out, rows.Err()
}

// LinkLegacyFolderPlaylist attaches source_path and root watch state to an
// existing folder-import playlist created before migration 008.
func (s *Store) LinkLegacyFolderPlaylist(libraryID, root, baseName string) error {
	if root == "" || baseName == "" {
		return nil
	}
	if _, ok, err := s.PlaylistBySourcePath(libraryID, root); err != nil || ok {
		return err
	}

	var id string
	err := s.db.QueryRow(
		`SELECT id FROM playlist
		 WHERE library_id = ? AND source_path = '' AND remote_id = '' AND name = ?
		 ORDER BY rowid LIMIT 1`,
		libraryID, baseName,
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

	watched := 1
	_ = s.db.QueryRow(
		`SELECT watched FROM library_root WHERE library_id = ? AND path = ?`,
		libraryID, root,
	).Scan(&watched)

	_, err = s.db.Exec(
		`UPDATE playlist SET source_path = ?, watched = ? WHERE id = ?`,
		root, watched, id,
	)
	return err
}

// ReplacePlaylistEntries atomically replaces all entries in playlistID with refs
// in dense 0..N-1 position order, skipping unresolved or duplicate track IDs.
func (s *Store) ReplacePlaylistEntries(playlistID string, refs []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var libraryID string
	if err := tx.QueryRow(`SELECT library_id FROM playlist WHERE id = ?`, playlistID).Scan(&libraryID); err != nil {
		return err
	}

	seen := make(map[int64]bool, len(refs))
	targetIDs := make([]int64, 0, len(refs))
	for _, ref := range refs {
		id, err := refTrackIDInLibrary(tx, libraryID, ref)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		targetIDs = append(targetIDs, id)
	}

	rows, err := tx.Query(
		`SELECT track_id, added_at FROM playlist_entry WHERE playlist_id = ? ORDER BY position ASC`,
		playlistID,
	)
	if err != nil {
		return err
	}
	var existingIDs []int64
	addedAtByID := make(map[int64]int64)
	for rows.Next() {
		var (
			trackID int64
			addedAt int64
		)
		if err := rows.Scan(&trackID, &addedAt); err != nil {
			_ = rows.Close()
			return err
		}
		existingIDs = append(existingIDs, trackID)
		if _, ok := addedAtByID[trackID]; !ok {
			addedAtByID[trackID] = addedAt
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	if slices.Equal(existingIDs, targetIDs) {
		return nil
	}

	membershipChanged := len(existingIDs) != len(targetIDs) || len(addedAtByID) != len(targetIDs)
	if !membershipChanged {
		for _, id := range targetIDs {
			if _, ok := addedAtByID[id]; !ok {
				membershipChanged = true
				break
			}
		}
	}

	if _, err := tx.Exec(`DELETE FROM playlist_entry WHERE playlist_id = ?`, playlistID); err != nil {
		return err
	}

	now := time.Now().Unix()
	for pos, id := range targetIDs {
		entryAddedAt := now
		if prev, ok := addedAtByID[id]; ok && prev > 0 {
			entryAddedAt = prev
		}
		if _, err := tx.Exec(
			`INSERT INTO playlist_entry (playlist_id, position, track_id, added_at)
			 VALUES (?, ?, ?, ?)`,
			playlistID, pos, id, entryAddedAt,
		); err != nil {
			return err
		}
	}
	if membershipChanged {
		if _, err := tx.Exec(`UPDATE playlist SET updated_at = ? WHERE id = ?`, now, playlistID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PruneRemotePlaylists deletes mirrored playlists in libraryID whose remote_id
// is absent from keepRemoteIDs.
func (s *Store) PruneRemotePlaylists(libraryID string, keepRemoteIDs map[string]bool) error {
	rows, err := s.db.Query(
		`SELECT id, remote_id FROM playlist WHERE library_id = ? AND remote_id <> ''`,
		libraryID,
	)
	if err != nil {
		return err
	}
	var dropIDs []string
	for rows.Next() {
		var id, remoteID string
		if err := rows.Scan(&id, &remoteID); err != nil {
			rows.Close()
			return err
		}
		if !keepRemoteIDs[remoteID] {
			dropIDs = append(dropIDs, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, id := range dropIDs {
		if _, err := s.db.Exec(`DELETE FROM playlist WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}

// PruneOrphanedRemoteTracks deletes remote track rows in libraryID that have no
// local track_file, belong to no playlist, and hold no active library like.
func (s *Store) PruneOrphanedRemoteTracks(libraryID string) error {
	prefix := "ytm:" + libraryID + ":"
	_, err := s.db.Exec(
		`DELETE FROM track
		 WHERE library_id = ?
		   AND NOT EXISTS (SELECT 1 FROM track_file tf WHERE tf.track_id = track.id)
		   AND NOT EXISTS (SELECT 1 FROM playlist_entry pe WHERE pe.track_id = track.id)
		   AND NOT EXISTS (SELECT 1 FROM like l WHERE l.ref = (? || track.native_id))`,
		libraryID, prefix,
	)
	return err
}

// SetSyncTime records when a YTM sync scope completed.
func (s *Store) SetSyncTime(libraryID, scope string, at int64) error {
	_, err := s.db.Exec(
		`INSERT INTO ytm_sync (library_id, scope, synced_at)
		 VALUES (?, ?, ?)
		 ON CONFLICT(library_id, scope) DO UPDATE SET synced_at = excluded.synced_at`,
		libraryID, scope, at,
	)
	return err
}

// SyncTime returns the unix timestamp when scope last synced, or 0 if never.
func (s *Store) SyncTime(libraryID, scope string) (int64, error) {
	var at int64
	err := s.db.QueryRow(
		`SELECT synced_at FROM ytm_sync WHERE library_id = ? AND scope = ?`,
		libraryID, scope,
	).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return at, err
}

// AddTombstone records a deleted or unsaved remote key so a pull before YTM
// settles does not resurrect the row.
func (s *Store) AddTombstone(libraryID, key string, now int64) error {
	_, err := s.db.Exec(
		`INSERT INTO ytm_tombstone (library_id, key, deleted_at)
		 VALUES (?, ?, ?)
		 ON CONFLICT(library_id, key) DO UPDATE SET deleted_at = excluded.deleted_at`,
		libraryID, key, now,
	)
	return err
}

// ActiveTombstones returns keys deleted at or after cutoff.
func (s *Store) ActiveTombstones(libraryID string, cutoff int64) (map[string]bool, error) {
	rows, err := s.db.Query(
		`SELECT key FROM ytm_tombstone WHERE library_id = ? AND deleted_at >= ?`,
		libraryID, cutoff,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]bool)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		out[key] = true
	}
	return out, rows.Err()
}

// ReconcileTombstones drops tombstones that have expired before cutoff or whose
// key has already vanished from remoteKeys.
func (s *Store) ReconcileTombstones(libraryID string, remoteKeys map[string]bool, cutoff int64) error {
	rows, err := s.db.Query(
		`SELECT key, deleted_at FROM ytm_tombstone WHERE library_id = ?`,
		libraryID,
	)
	if err != nil {
		return err
	}
	var drop []string
	for rows.Next() {
		var (
			key       string
			deletedAt int64
		)
		if err := rows.Scan(&key, &deletedAt); err != nil {
			rows.Close()
			return err
		}
		if deletedAt < cutoff || !remoteKeys[key] {
			drop = append(drop, key)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, key := range drop {
		if _, err := s.db.Exec(`DELETE FROM ytm_tombstone WHERE library_id = ? AND key = ?`, libraryID, key); err != nil {
			return err
		}
	}
	return nil
}

// PlaylistHasTrack reports whether playlistID already contains ref.
func (s *Store) PlaylistHasTrack(playlistID, ref string) (bool, error) {
	var libraryID string
	if err := s.db.QueryRow(`SELECT library_id FROM playlist WHERE id = ?`, playlistID).Scan(&libraryID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	trackID, err := refTrackIDInLibrary(s.db, libraryID, ref)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var count int
	if err := s.db.QueryRow(
		`SELECT COUNT(*) FROM playlist_entry WHERE playlist_id = ? AND track_id = ?`,
		playlistID, trackID,
	).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// RenamePlaylist sets a playlist's name. The library id is checked so a
// playlist from another library cannot be renamed by a stale id.
func (s *Store) RenamePlaylist(libraryID, playlistID, name string) error {
	res, err := s.db.Exec(
		`UPDATE playlist SET name = ?, updated_at = ? WHERE id = ? AND library_id = ?`,
		name, time.Now().Unix(), playlistID, libraryID,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("playlist: unknown id %q", playlistID)
	}

	return nil
}

// DeletePlaylist drops a playlist. Its entries go with it through the
// ON DELETE CASCADE on playlist_entry.
func (s *Store) DeletePlaylist(libraryID, playlistID string) error {
	res, err := s.db.Exec(
		`DELETE FROM playlist WHERE id = ? AND library_id = ?`, playlistID, libraryID,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("playlist: unknown id %q", playlistID)
	}

	return nil
}

// AddToPlaylist appends refs from the playlist's owning library, skipping ones
// already present.
func (s *Store) AddToPlaylist(playlistID string, refs []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var libraryID string
	if err := tx.QueryRow(`SELECT library_id FROM playlist WHERE id = ?`, playlistID).Scan(&libraryID); err != nil {
		return err
	}

	var pos int
	if err := tx.QueryRow(
		`SELECT COALESCE(MAX(position) + 1, 0) FROM playlist_entry WHERE playlist_id = ?`, playlistID,
	).Scan(&pos); err != nil {
		return err
	}

	for _, ref := range refs {
		id, err := refTrackIDInLibrary(tx, libraryID, ref)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		var exists int
		if err := tx.QueryRow(
			`SELECT COUNT(*) FROM playlist_entry WHERE playlist_id = ? AND track_id = ?`,
			playlistID, id,
		).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		if _, err := tx.Exec(
			`INSERT INTO playlist_entry (playlist_id, position, track_id, added_at)
			 VALUES (?, ?, ?, ?)`, playlistID, pos, id, time.Now().Unix(),
		); err != nil {
			return err
		}
		pos++
	}
	if _, err := tx.Exec(`UPDATE playlist SET updated_at = ? WHERE id = ?`, time.Now().Unix(), playlistID); err != nil {
		return err
	}

	return tx.Commit()
}

// PrependToPlaylist inserts refs at position 0 in order, moving any matching
// existing entries to the front while preserving relative order of remaining tracks.
func (s *Store) PrependToPlaylist(playlistID string, refs []string) error {
	if len(refs) == 0 {
		return nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var libraryID string
	if err := tx.QueryRow(`SELECT library_id FROM playlist WHERE id = ?`, playlistID).Scan(&libraryID); err != nil {
		return err
	}

	seen := make(map[int64]bool, len(refs))
	headIDs := make([]int64, 0, len(refs))
	for _, ref := range refs {
		id, err := refTrackIDInLibrary(tx, libraryID, ref)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		headIDs = append(headIDs, id)
	}
	if len(headIDs) == 0 {
		return nil
	}

	rows, err := tx.Query(
		`SELECT track_id, added_at FROM playlist_entry WHERE playlist_id = ? ORDER BY position ASC`,
		playlistID,
	)
	if err != nil {
		return err
	}
	type existingEntry struct {
		trackID int64
		addedAt int64
	}
	var tail []existingEntry
	for rows.Next() {
		var e existingEntry
		if err := rows.Scan(&e.trackID, &e.addedAt); err != nil {
			_ = rows.Close()
			return err
		}
		if !seen[e.trackID] {
			tail = append(tail, e)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	if _, err := tx.Exec(`DELETE FROM playlist_entry WHERE playlist_id = ?`, playlistID); err != nil {
		return err
	}

	now := time.Now().Unix()
	pos := 0
	for _, id := range headIDs {
		if _, err := tx.Exec(
			`INSERT INTO playlist_entry (playlist_id, position, track_id, added_at)
			 VALUES (?, ?, ?, ?)`, playlistID, pos, id, now,
		); err != nil {
			return err
		}
		pos++
	}
	for _, e := range tail {
		if _, err := tx.Exec(
			`INSERT INTO playlist_entry (playlist_id, position, track_id, added_at)
			 VALUES (?, ?, ?, ?)`, playlistID, pos, e.trackID, e.addedAt,
		); err != nil {
			return err
		}
		pos++
	}

	if _, err := tx.Exec(`UPDATE playlist SET updated_at = ? WHERE id = ?`, now, playlistID); err != nil {
		return err
	}

	return tx.Commit()
}

// RemoveFromPlaylist deletes refs belonging to the playlist's owning library
// and closes the position gaps.
func (s *Store) RemoveFromPlaylist(playlistID string, refs []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var libraryID string
	if err := tx.QueryRow(`SELECT library_id FROM playlist WHERE id = ?`, playlistID).Scan(&libraryID); err != nil {
		return err
	}

	for _, ref := range refs {
		id, err := refTrackIDInLibrary(tx, libraryID, ref)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}

			return err
		}
		if _, err := tx.Exec(
			`DELETE FROM playlist_entry WHERE playlist_id = ? AND track_id = ?`, playlistID, id,
		); err != nil {
			return err
		}
	}

	// Positions are dense, so a delete leaves a hole. Renumber in Go rather
	// than with a correlated UPDATE: SQLite may rewrite rows one at a time, and
	// a subquery over the table being updated would then read half-new values.
	rows, err := tx.Query(
		`SELECT track_id FROM playlist_entry WHERE playlist_id = ? ORDER BY position`, playlistID,
	)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()

			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	for i, id := range ids {
		if _, err := tx.Exec(
			`UPDATE playlist_entry SET position = ? WHERE playlist_id = ? AND track_id = ?`,
			i, playlistID, id,
		); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE playlist SET updated_at = ? WHERE id = ?`, time.Now().Unix(), playlistID); err != nil {
		return err
	}

	return tx.Commit()
}

// ReferencedCoverIDs returns every non-empty cover_id referenced by tracks,
// libraries, or playlists so artwork cache pruning never removes an active or
// composite cover.
func (s *Store) ReferencedCoverIDs() (map[string]struct{}, error) {
	rows, err := s.db.Query(`
		SELECT cover_id FROM track WHERE cover_id <> ''
		UNION
		SELECT cover_id FROM library WHERE cover_id <> ''
		UNION
		SELECT cover_id FROM playlist WHERE cover_id <> ''
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]struct{})
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if id != "" {
			out[id] = struct{}{}
		}
	}

	return out, rows.Err()
}

func (s *Store) count(query string, args ...any) (int, error) {
	var n int
	err := s.db.QueryRow(query, args...).Scan(&n)

	return n, err
}

func collectTracks(rows *sql.Rows, total int) ([]library.Track, int, error) {
	var out []library.Track
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, t)
	}

	return out, total, rows.Err()
}

func (s *Store) fillTrackArtists(tracks []library.Track) error {
	if len(tracks) == 0 {
		return nil
	}
	type trackKey struct {
		libID    string
		nativeID string
	}
	byLib := make(map[string][]string)
	seen := make(map[trackKey]struct{}, len(tracks))
	for i := range tracks {
		if tracks[i].LibraryID == "" || tracks[i].NativeID == "" {
			continue
		}
		k := trackKey{tracks[i].LibraryID, tracks[i].NativeID}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		byLib[tracks[i].LibraryID] = append(byLib[tracks[i].LibraryID], tracks[i].NativeID)
	}
	if len(byLib) == 0 {
		return nil
	}

	loaded := make(map[trackKey][]library.ArtistRef, len(seen))
	const chunkSize = 400
	for libID, nativeIDs := range byLib {
		for start := 0; start < len(nativeIDs); start += chunkSize {
			end := min(start+chunkSize, len(nativeIDs))
			chunk := nativeIDs[start:end]
			placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
			args := make([]any, 0, len(chunk)+1)
			args = append(args, libID)
			for _, nid := range chunk {
				args = append(args, nid)
			}
			rows, err := s.db.Query(
				`SELECT native_id, name, artist_id FROM track_artist
				 WHERE library_id = ? AND native_id IN (`+placeholders+`)
				 ORDER BY native_id, pos`,
				args...,
			)
			if err != nil {
				return err
			}
			for rows.Next() {
				var nid string
				var ref library.ArtistRef
				if err := rows.Scan(&nid, &ref.Name, &ref.ID); err != nil {
					_ = rows.Close()
					return err
				}
				k := trackKey{libID, nid}
				loaded[k] = append(loaded[k], ref)
			}
			if err := rows.Close(); err != nil {
				return err
			}
		}
	}

	for i := range tracks {
		k := trackKey{tracks[i].LibraryID, tracks[i].NativeID}
		if refs := loaded[k]; len(refs) > 0 {
			tracks[i].Artists = refs
		}
	}

	// Imported YTM tracks inside a local library have no local track_artist
	// rows; reuse structured credits from another library sharing the native_id.
	var missingNative []string
	missingSeen := make(map[string]struct{})
	for i := range tracks {
		if len(tracks[i].Artists) > 0 || tracks[i].Kind != library.KindYTM || tracks[i].NativeID == "" {
			continue
		}
		if _, ok := missingSeen[tracks[i].NativeID]; ok {
			continue
		}
		missingSeen[tracks[i].NativeID] = struct{}{}
		missingNative = append(missingNative, tracks[i].NativeID)
	}
	if len(missingNative) == 0 {
		return nil
	}

	fallback := make(map[string][]library.ArtistRef, len(missingNative))
	fallbackLib := make(map[string]string, len(missingNative))
	for start := 0; start < len(missingNative); start += chunkSize {
		end := min(start+chunkSize, len(missingNative))
		chunk := missingNative[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, 0, len(chunk))
		for _, nid := range chunk {
			args = append(args, nid)
		}
		rows, err := s.db.Query(
			`SELECT native_id, library_id, name, artist_id FROM track_artist
			 WHERE native_id IN (`+placeholders+`)
			 ORDER BY native_id, library_id, pos`,
			args...,
		)
		if err != nil {
			return err
		}
		for rows.Next() {
			var nid, libID string
			var ref library.ArtistRef
			if err := rows.Scan(&nid, &libID, &ref.Name, &ref.ID); err != nil {
				_ = rows.Close()
				return err
			}
			if chosen, ok := fallbackLib[nid]; !ok {
				fallbackLib[nid] = libID
			} else if chosen != libID {
				continue
			}
			fallback[nid] = append(fallback[nid], ref)
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}

	for i := range tracks {
		if len(tracks[i].Artists) > 0 || tracks[i].Kind != library.KindYTM || tracks[i].NativeID == "" {
			continue
		}
		if refs := fallback[tracks[i].NativeID]; len(refs) > 0 {
			tracks[i].Artists = refs
		}
	}
	return nil
}

func albumID(libraryID, album, artist string) string {
	return libraryID + "\x00" + album + "\x00" + artist
}

// ftsQuery quotes each word so a query is data, not FTS syntax. Prefix matching
// is kept because a search is normally typed left to right.
func ftsQuery(q string) string {
	fields := strings.Fields(q)
	if len(fields) == 0 {
		return ""
	}
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.ReplaceAll(f, `"`, `""`)
		parts = append(parts, `"`+f+`"*`)
	}

	return strings.Join(parts, " AND ")
}
