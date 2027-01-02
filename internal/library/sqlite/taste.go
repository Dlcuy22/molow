package sqlite

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/dlcuy22/molow/internal/library"
)

const (
	tastePlayWindowDays       = 90
	tasteArtistWindowDays     = 30
	tasteMostPlayedWindowDays = 30
	tasteSkipWindowDays       = 14
	tasteForgottenWindowDays = 21
	tasteDecayDays           = 14.0
	tasteLikeBoost           = 1.5
	tasteSkipArtistThreshold = 3
	tasteMostPlayedMax       = 32
)

// SkipEvent records an early-skipped track so home recommendations avoid it.
type SkipEvent struct {
	LibraryID string
	Ref       string
	Artist    string
	SkippedAt int64
}

// TasteArtist summarizes plays and metadata for one artist over the taste window.
type TasteArtist struct {
	Name     string
	ArtistID string
	Plays    int
	Score    float64
	CoverID  string
	ImageURL string
}

// TasteGenre summarizes weighted listening affinity for one genre.
type TasteGenre struct {
	Name  string
	Plays int
	Score float64
}

// HomeTaste aggregates a library's local plays, likes, and skips for home shelves.
type HomeTaste struct {
	RecentTracks       []library.Track
	RecentAlbums       []library.Album
	MonthMostPlayed    []library.Track
	ForgottenFavorites []library.Track
	LikedTracks        []library.Track
	RankedTracks       []library.Track
	TrackScores        map[string]float64
	AvoidRefs          map[string]bool
	AvoidArtists       map[string]bool
	TopArtists         []TasteArtist
	TopGenres          []TasteGenre
	ArtistIDs          map[string]string
}

// RecordSkip stores one early skip and prunes entries older than the skip window.
func (s *Store) RecordSkip(ev SkipEvent) error {
	if ev.LibraryID == "" || ev.Ref == "" {
		return nil
	}
	at := ev.SkippedAt
	if at <= 0 {
		at = time.Now().Unix()
	}
	if _, err := s.db.Exec(
		`INSERT INTO skip_event (library_id, ref, artist, skipped_at) VALUES (?, ?, ?, ?)`,
		ev.LibraryID, ev.Ref, strings.TrimSpace(ev.Artist), at,
	); err != nil {
		return fmt.Errorf("library: record skip: %w", err)
	}
	cutoff := at - int64(tasteSkipWindowDays*86400)
	_, _ = s.db.Exec(
		`DELETE FROM skip_event WHERE library_id = ? AND skipped_at < ?`,
		ev.LibraryID, cutoff,
	)

	return nil
}

// HomeTaste computes play, like, and skip signals for libraryID as of now.
func (s *Store) HomeTaste(libraryID string, now time.Time) (HomeTaste, error) {
	if now.IsZero() {
		now = time.Now()
	}
	out := HomeTaste{
		TrackScores:  make(map[string]float64),
		AvoidRefs:    make(map[string]bool),
		AvoidArtists: make(map[string]bool),
		ArtistIDs:    make(map[string]string),
	}

	if err := s.loadSkips(libraryID, now, &out); err != nil {
		return HomeTaste{}, err
	}
	if err := s.loadArtistIDMap(libraryID, &out); err != nil {
		return HomeTaste{}, err
	}

	liked, _, err := s.QueryTracks(libraryID, TrackQuery{Liked: true, Field: "added", Desc: true}, 80, 0, nil)
	if err != nil {
		return HomeTaste{}, err
	}
	// QueryTracks omits thumbnail_url; enrich liked remote tracks if available.
	if err := s.fillTrackImages(libraryID, liked); err != nil {
		return HomeTaste{}, err
	}
	out.LikedTracks = liked

	type trackAgg struct {
		track       library.Track
		score       float64
		localByDay  map[string]int
		remoteByDay map[string]int
		lastAt      int64
	}
	aggs := make(map[string]*trackAgg)
	ensureAgg := func(tr library.Track) *trackAgg {
		if a, ok := aggs[tr.Ref]; ok {
			if a.track.Title == "" && tr.Title != "" {
				a.track.Title = tr.Title
			}
			if a.track.Artist == "" && tr.Artist != "" {
				a.track.Artist = tr.Artist
			}
			if a.track.Album == "" && tr.Album != "" {
				a.track.Album = tr.Album
			}
			if a.track.AlbumArtist == "" && tr.AlbumArtist != "" {
				a.track.AlbumArtist = tr.AlbumArtist
			}
			if a.track.CoverID == "" && tr.CoverID != "" {
				a.track.CoverID = tr.CoverID
			}
			if a.track.ImageURL == "" && tr.ImageURL != "" {
				a.track.ImageURL = tr.ImageURL
			}
			if a.track.Genre == "" && tr.Genre != "" {
				a.track.Genre = tr.Genre
			}
			if a.track.Year == 0 && tr.Year != 0 {
				a.track.Year = tr.Year
			}
			if a.track.DurationMs == 0 && tr.DurationMs != 0 {
				a.track.DurationMs = tr.DurationMs
			}
			if tr.Liked {
				a.track.Liked = true
			}
			return a
		}
		a := &trackAgg{track: tr}
		aggs[tr.Ref] = a
		return a
	}

	artistScores := make(map[string]*TasteArtist)
	genreScores := make(map[string]*TasteGenre)
	recentAlbumSeen := make(map[string]bool)

	nowUnix := now.Unix()
	playCutoff := nowUnix - int64(tastePlayWindowDays*86400)
	artistCutoff := nowUnix - int64(tasteArtistWindowDays*86400)
	// Rolling 30-day window avoids resetting Most played on the 1st of each month.
	mostPlayedCutoff := nowUnix - int64(tasteMostPlayedWindowDays*86400)

	rows, err := s.db.Query(
		`SELECT e.ref,
		        COALESCE(NULLIF(t.title, ''), e.title),
		        COALESCE(NULLIF(t.artist, ''), e.artist),
		        COALESCE(NULLIF(t.album, ''), e.album),
		        COALESCE(t.album_artist, ''),
		        COALESCE(NULLIF(t.cover_id, ''), e.cover_id),
		        COALESCE(NULLIF(t.thumbnail_url, ''), e.image_url),
		        COALESCE(NULLIF(t.duration_ms, 0), e.duration_ms),
		        COALESCE(t.genre, ''),
		        COALESCE(t.year, 0),
		        COALESCE(t.artist_id, ''),
		        COALESCE(t.kind, ''),
		        COALESCE(t.native_id, ''),
		        e.started_at,
		        COALESCE(e.origin, 'local'),
		        EXISTS(SELECT 1 FROM like l WHERE l.ref = e.ref)
		 FROM play_event e
		 LEFT JOIN track t ON t.id = e.track_id
		 WHERE e.library_id = ? AND e.started_at >= ?
		 ORDER BY e.started_at DESC, e.remote_order DESC, e.id DESC`,
		libraryID, playCutoff,
	)
	if err != nil {
		return HomeTaste{}, fmt.Errorf("library: taste plays: %w", err)
	}
	defer rows.Close()

	recentSeen := make(map[string]bool)
	for rows.Next() {
		var (
			tr        library.Track
			artistID  string
			kind      string
			nativeID  string
			startedAt int64
			origin    string
		)
		if err := rows.Scan(
			&tr.Ref, &tr.Title, &tr.Artist, &tr.Album, &tr.AlbumArtist, &tr.CoverID, &tr.ImageURL,
			&tr.DurationMs, &tr.Genre, &tr.Year, &artistID, &kind, &nativeID,
			&startedAt, &origin, &tr.Liked,
		); err != nil {
			return HomeTaste{}, err
		}
		if tr.Ref == "" {
			continue
		}
		tr.LibraryID = libraryID
		tr.ImageURL = safeImageURL(tr.ImageURL)
		if kind == "" || nativeID == "" {
			if rk, _, rnat, ok := library.ParseRemoteRef(tr.Ref); ok {
				if kind == "" {
					kind = string(rk)
				}
				if nativeID == "" {
					nativeID = rnat
				}
			}
		}
		tr.Kind = library.Kind(kind)
		tr.NativeID = nativeID
		tr.Flags = library.FlagPlayable
		if tr.Kind != "" {
			tr.Flags |= library.FlagLikeable
		}

		if artistID != "" && tr.Artist != "" {
			out.ArtistIDs[strings.ToLower(tr.Artist)] = artistID
		} else if artistID == "" && tr.Artist != "" {
			artistID = out.ArtistIDs[strings.ToLower(tr.Artist)]
		}

		if !recentSeen[tr.Ref] {
			recentSeen[tr.Ref] = true
			if len(out.RecentTracks) < 40 {
				out.RecentTracks = append(out.RecentTracks, tr)
			}
		}
		albArtist := tr.AlbumArtist
		if albArtist == "" {
			albArtist = tr.Artist
		}
		if tr.Album != "" && albArtist != "" {
			albKey := strings.ToLower(tr.Album) + "\x00" + strings.ToLower(albArtist)
			if !recentAlbumSeen[albKey] && len(out.RecentAlbums) < 15 {
				recentAlbumSeen[albKey] = true
				out.RecentAlbums = append(out.RecentAlbums, library.Album{
					ID:        albumID(libraryID, tr.Album, albArtist),
					LibraryID: libraryID,
					Name:      tr.Album,
					Artist:    albArtist,
					CoverID:   tr.CoverID,
					ImageURL:  tr.ImageURL,
					Year:      tr.Year,
				})
			}
		}

		ageDays := float64(max(0, nowUnix-startedAt)) / 86400.0
		w := math.Exp(-ageDays / tasteDecayDays)
		a := ensureAgg(tr)
		a.score += w
		if startedAt > a.lastAt {
			a.lastAt = startedAt
		}
		if startedAt > mostPlayedCutoff {
			day := time.Unix(startedAt, 0).In(now.Location()).Format("2006-01-02")
			if origin == "local" || origin == "" {
				if a.localByDay == nil {
					a.localByDay = make(map[string]int)
				}
				a.localByDay[day]++
			} else {
				if a.remoteByDay == nil {
					a.remoteByDay = make(map[string]int)
				}
				a.remoteByDay[day]++
			}
		}

		if tr.Artist != "" && startedAt >= artistCutoff && !out.AvoidArtists[strings.ToLower(tr.Artist)] {
			key := strings.ToLower(tr.Artist)
			ta, ok := artistScores[key]
			if !ok {
				ta = &TasteArtist{
					Name:     tr.Artist,
					ArtistID: artistID,
					CoverID:  tr.CoverID,
					ImageURL: tr.ImageURL,
				}
				artistScores[key] = ta
			}
			if ta.ArtistID == "" && artistID != "" {
				ta.ArtistID = artistID
			}
			if ta.CoverID == "" && tr.CoverID != "" {
				ta.CoverID = tr.CoverID
			}
			if ta.ImageURL == "" && tr.ImageURL != "" {
				ta.ImageURL = tr.ImageURL
			}
			ta.Plays++
			ta.Score += w
		}

		if tr.Genre != "" {
			for _, g := range splitGenres(tr.Genre) {
				gk := strings.ToLower(g)
				tg, ok := genreScores[gk]
				if !ok {
					tg = &TasteGenre{Name: g}
					genreScores[gk] = tg
				}
				tg.Plays++
				tg.Score += w
			}
		}
	}
	if err := rows.Err(); err != nil {
		return HomeTaste{}, err
	}

	for _, tr := range liked {
		a := ensureAgg(tr)
		a.score += tasteLikeBoost
		if tr.Artist != "" && !out.AvoidArtists[strings.ToLower(tr.Artist)] {
			key := strings.ToLower(tr.Artist)
			ta, ok := artistScores[key]
			if !ok {
				ta = &TasteArtist{
					Name:     tr.Artist,
					ArtistID: out.ArtistIDs[key],
					CoverID:  tr.CoverID,
					ImageURL: tr.ImageURL,
				}
				artistScores[key] = ta
			}
			ta.Score += tasteLikeBoost * 0.5
		}
		if tr.Genre != "" {
			for _, g := range splitGenres(tr.Genre) {
				gk := strings.ToLower(g)
				tg, ok := genreScores[gk]
				if !ok {
					tg = &TasteGenre{Name: g}
					genreScores[gk] = tg
				}
				tg.Score += tasteLikeBoost * 0.5
			}
		}
	}

	type monthEntry struct {
		track  library.Track
		plays  int
		lastAt int64
	}
	var monthList []monthEntry
	for _, a := range aggs {
		out.TrackScores[a.track.Ref] = a.score
		if !out.isAvoided(a.track) {
			out.RankedTracks = append(out.RankedTracks, a.track)
		}
		plays := 0
		for day, n := range a.localByDay {
			if rn := a.remoteByDay[day]; rn > n {
				plays += rn
			} else {
				plays += n
			}
		}
		for day, rn := range a.remoteByDay {
			if _, ok := a.localByDay[day]; !ok {
				plays += rn
			}
		}
		// Keep skipped artists in Most played so counts stay truthful.
		if plays > 0 {
			monthList = append(monthList, monthEntry{track: a.track, plays: plays, lastAt: a.lastAt})
		}
	}

	sort.SliceStable(out.RankedTracks, func(i, j int) bool {
		return out.TrackScores[out.RankedTracks[i].Ref] > out.TrackScores[out.RankedTracks[j].Ref]
	})

	sort.SliceStable(monthList, func(i, j int) bool {
		if monthList[i].plays != monthList[j].plays {
			return monthList[i].plays > monthList[j].plays
		}
		return monthList[i].lastAt > monthList[j].lastAt
	})
	for i := 0; i < len(monthList) && i < tasteMostPlayedMax; i++ {
		out.MonthMostPlayed = append(out.MonthMostPlayed, monthList[i].track)
	}

	for _, ta := range artistScores {
		out.TopArtists = append(out.TopArtists, *ta)
	}
	sort.SliceStable(out.TopArtists, func(i, j int) bool {
		if out.TopArtists[i].Plays != out.TopArtists[j].Plays {
			return out.TopArtists[i].Plays > out.TopArtists[j].Plays
		}
		return out.TopArtists[i].Score > out.TopArtists[j].Score
	})
	if len(out.TopArtists) > 14 {
		out.TopArtists = out.TopArtists[:14]
	}

	for _, tg := range genreScores {
		out.TopGenres = append(out.TopGenres, *tg)
	}
	sort.SliceStable(out.TopGenres, func(i, j int) bool {
		if out.TopGenres[i].Score != out.TopGenres[j].Score {
			return out.TopGenres[i].Score > out.TopGenres[j].Score
		}
		return out.TopGenres[i].Plays > out.TopGenres[j].Plays
	})
	if len(out.TopGenres) > 8 {
		out.TopGenres = out.TopGenres[:8]
	}

	forgotten, err := s.loadForgottenFavorites(libraryID, nowUnix-int64(tasteForgottenWindowDays*86400), &out)
	if err != nil {
		return HomeTaste{}, err
	}
	out.ForgottenFavorites = forgotten

	_ = s.fillTrackArtists(out.RecentTracks)
	_ = s.fillTrackArtists(out.MonthMostPlayed)
	_ = s.fillTrackArtists(out.RankedTracks)
	_ = s.fillTrackArtists(out.ForgottenFavorites)

	return out, nil
}

func (t HomeTaste) isAvoided(tr library.Track) bool {
	if t.AvoidRefs[tr.Ref] {
		return true
	}
	return tr.Artist != "" && t.AvoidArtists[strings.ToLower(tr.Artist)]
}

func (s *Store) loadSkips(libraryID string, now time.Time, out *HomeTaste) error {
	cutoff := now.Unix() - int64(tasteSkipWindowDays*86400)
	rows, err := s.db.Query(
		`SELECT ref, artist FROM skip_event WHERE library_id = ? AND skipped_at >= ?`,
		libraryID, cutoff,
	)
	if err != nil {
		return fmt.Errorf("library: load skips: %w", err)
	}
	defer rows.Close()

	artistSkips := make(map[string]int)
	for rows.Next() {
		var ref, artist string
		if err := rows.Scan(&ref, &artist); err != nil {
			return err
		}
		if ref != "" {
			out.AvoidRefs[ref] = true
		}
		if artist != "" {
			artistSkips[strings.ToLower(artist)]++
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for artist, n := range artistSkips {
		if n >= tasteSkipArtistThreshold {
			out.AvoidArtists[artist] = true
		}
	}

	return nil
}

func (s *Store) loadArtistIDMap(libraryID string, out *HomeTaste) error {
	rows, err := s.db.Query(
		`SELECT artist, artist_id FROM track
		 WHERE library_id = ? AND artist <> '' AND artist_id <> ''
		 GROUP BY artist`,
		libraryID,
	)
	if err != nil {
		return fmt.Errorf("library: artist ids: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var artist, id string
		if err := rows.Scan(&artist, &id); err != nil {
			return err
		}
		out.ArtistIDs[strings.ToLower(artist)] = id
	}
	return rows.Err()
}

func (s *Store) fillTrackImages(libraryID string, tracks []library.Track) error {
	if len(tracks) == 0 {
		return nil
	}
	rows, err := s.db.Query(
		`SELECT `+refSQL+`, t.thumbnail_url FROM track t
		 JOIN library lib ON lib.id = t.library_id
		 WHERE t.library_id = ? AND t.thumbnail_url <> ''`,
		libraryID,
	)
	if err != nil {
		return err
	}
	defer rows.Close()

	imgs := make(map[string]string)
	for rows.Next() {
		var ref, img string
		if err := rows.Scan(&ref, &img); err != nil {
			return err
		}
		img = safeImageURL(img)
		if ref != "" && img != "" {
			imgs[ref] = img
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range tracks {
		if tracks[i].ImageURL == "" {
			tracks[i].ImageURL = imgs[tracks[i].Ref]
		}
	}
	return nil
}

func (s *Store) loadForgottenFavorites(libraryID string, cutoffUnix int64, taste *HomeTaste) ([]library.Track, error) {
	rows, err := s.db.Query(
		`SELECT e.ref,
		        MAX(COALESCE(NULLIF(t.title, ''), e.title)),
		        MAX(COALESCE(NULLIF(t.artist, ''), e.artist)),
		        MAX(COALESCE(NULLIF(t.album, ''), e.album)),
		        MAX(COALESCE(NULLIF(t.cover_id, ''), e.cover_id)),
		        MAX(COALESCE(NULLIF(t.thumbnail_url, ''), e.image_url)),
		        MAX(COALESCE(NULLIF(t.duration_ms, 0), e.duration_ms)),
		        COALESCE(MAX(t.kind), ''),
		        COALESCE(MAX(t.native_id), ''),
		        COUNT(*) AS plays,
		        MAX(e.started_at) AS last_at
		 FROM play_event e
		 LEFT JOIN track t ON t.id = e.track_id
		 WHERE e.library_id = ?
		 GROUP BY e.ref
		 HAVING plays >= 3 AND last_at < ?
		 ORDER BY plays DESC, last_at DESC
		 LIMIT 30`,
		libraryID, cutoffUnix,
	)
	if err != nil {
		return nil, fmt.Errorf("library: forgotten favorites: %w", err)
	}
	defer rows.Close()

	var out []library.Track
	for rows.Next() {
		var (
			tr       library.Track
			kind     string
			nativeID string
			plays    int
			lastAt   int64
		)
		if err := rows.Scan(
			&tr.Ref, &tr.Title, &tr.Artist, &tr.Album, &tr.CoverID, &tr.ImageURL,
			&tr.DurationMs, &kind, &nativeID, &plays, &lastAt,
		); err != nil {
			return nil, err
		}
		if tr.Ref == "" {
			continue
		}
		tr.LibraryID = libraryID
		tr.ImageURL = safeImageURL(tr.ImageURL)
		if kind == "" || nativeID == "" {
			if rk, _, rnat, ok := library.ParseRemoteRef(tr.Ref); ok {
				if kind == "" {
					kind = string(rk)
				}
				if nativeID == "" {
					nativeID = rnat
				}
			}
		}
		tr.Kind = library.Kind(kind)
		tr.NativeID = nativeID
		tr.Flags = library.FlagPlayable
		if tr.Kind != "" {
			tr.Flags |= library.FlagLikeable
		}
		if taste.isAvoided(tr) {
			continue
		}
		out = append(out, tr)
		if len(out) >= 20 {
			break
		}
	}
	return out, rows.Err()
}

// TracksByGenre returns up to limit tracks in libraryID whose genre matches genre,
// optionally excluding excludeArtist.
func (s *Store) TracksByGenre(libraryID, genre, excludeArtist string, limit int) ([]library.Track, error) {
	if genre == "" || limit <= 0 {
		return nil, nil
	}
	rows, err := s.db.Query(
		`SELECT`+trackColumns+trackFrom+
			` WHERE t.library_id = ? AND t.genre <> ''`,
		libraryID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	all, _, err := collectTracks(rows, 0)
	_ = rows.Close()
	if err == nil {
		_ = s.fillTrackArtists(all)
	}
	if err != nil {
		return nil, err
	}

	wantGenre := strings.ToLower(strings.TrimSpace(genre))
	excl := strings.ToLower(strings.TrimSpace(excludeArtist))
	var out []library.Track
	for _, tr := range all {
		if excl != "" && strings.EqualFold(strings.TrimSpace(tr.Artist), excl) {
			continue
		}
		for _, g := range splitGenres(tr.Genre) {
			if strings.ToLower(g) == wantGenre {
				out = append(out, tr)
				break
			}
		}
		if len(out) >= limit {
			break
		}
	}

	return out, nil
}

// ArtistGenres returns the distinct genre labels present on artist's tracks in libraryID.
func (s *Store) ArtistGenres(libraryID, artist string) ([]string, error) {
	if artist == "" {
		return nil, nil
	}
	rows, err := s.db.Query(
		`SELECT DISTINCT genre FROM track WHERE library_id = ? AND LOWER(artist) = LOWER(?) AND genre <> ''`,
		libraryID, artist,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	seen := make(map[string]bool)
	var out []string
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		for _, g := range splitGenres(raw) {
			key := strings.ToLower(g)
			if !seen[key] {
				seen[key] = true
				out = append(out, g)
			}
		}
	}
	return out, rows.Err()
}

// NewAlbumsByArtists returns albums in libraryID from artists released in minYear or newer.
func (s *Store) NewAlbumsByArtists(libraryID string, artists []string, minYear, limit int) ([]library.Album, error) {
	if len(artists) == 0 || limit <= 0 {
		return nil, nil
	}
	albums, _, err := s.Albums(libraryID, 300, 0)
	if err != nil {
		return nil, err
	}
	wanted := make(map[string]bool, len(artists))
	for _, a := range artists {
		if k := strings.ToLower(strings.TrimSpace(a)); k != "" {
			wanted[k] = true
		}
	}
	var out []library.Album
	for _, a := range albums {
		if a.Year < minYear {
			continue
		}
		if !wanted[strings.ToLower(strings.TrimSpace(a.Artist))] {
			continue
		}
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Year > out[j].Year
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// CatalogueAlbumsRanked ranks catalogue albums by artist and genre taste scores.
func (s *Store) CatalogueAlbumsRanked(libraryID string, topArtists []TasteArtist, topGenres []TasteGenre, recentAlbums []library.Album, limit int) ([]library.Album, error) {
	if limit <= 0 {
		return nil, nil
	}
	albums, _, err := s.Albums(libraryID, 250, 0)
	if err != nil {
		return nil, err
	}
	if len(albums) == 0 {
		return nil, nil
	}

	genreRows, err := s.db.Query(
		`SELECT album, COALESCE(NULLIF(album_artist, ''), artist), genre
		 FROM track
		 WHERE library_id = ? AND album <> '' AND genre <> ''
		 GROUP BY album, COALESCE(NULLIF(album_artist, ''), artist), genre`,
		libraryID,
	)
	if err != nil {
		return nil, err
	}
	defer genreRows.Close()

	albumGenres := make(map[string][]string)
	for genreRows.Next() {
		var alb, art, g string
		if err := genreRows.Scan(&alb, &art, &g); err != nil {
			return nil, err
		}
		key := albumID(libraryID, alb, art)
		albumGenres[key] = append(albumGenres[key], splitGenres(g)...)
	}
	if err := genreRows.Err(); err != nil {
		return nil, err
	}

	artistScore := make(map[string]float64, len(topArtists))
	for _, a := range topArtists {
		artistScore[strings.ToLower(a.Name)] = a.Score
	}
	genreScore := make(map[string]float64, len(topGenres))
	for _, g := range topGenres {
		genreScore[strings.ToLower(g.Name)] = g.Score
	}
	recentScore := make(map[string]float64, len(recentAlbums))
	for i, a := range recentAlbums {
		recentScore[a.ID] = float64(len(recentAlbums)-i) * 0.5
	}

	type scoredAlbum struct {
		album library.Album
		score float64
		idx   int
	}
	scored := make([]scoredAlbum, 0, len(albums))
	for i, a := range albums {
		sc := artistScore[strings.ToLower(a.Artist)]*2.0 + recentScore[a.ID]
		for _, g := range albumGenres[a.ID] {
			sc += genreScore[strings.ToLower(g)]
		}
		scored = append(scored, scoredAlbum{album: a, score: sc, idx: i})
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].idx < scored[j].idx
	})
	n := min(limit, len(scored))
	out := make([]library.Album, n)
	for i := 0; i < n; i++ {
		out[i] = scored[i].album
	}
	return out, nil
}

func splitGenres(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '/'
	})
	var out []string
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		if s := strings.TrimSpace(raw); s != "" {
			return []string{s}
		}
	}
	return slices.Compact(out)
}

func safeImageURL(raw string) string {
	// Skip opaque provider tokens (such as Navidrome coverArt ids stored in
	// thumbnail_url for sync change tracking) so cached CoverID artwork renders.
	if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "/") {
		return raw
	}
	return ""
}
