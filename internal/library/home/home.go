// Package home builds personalized HomePage shelves from SQLite listening
// taste signals (plays, likes, early skips) and catalogue/remote sources.
//
// Taste weighting, shelf structure, and recommendation interleaving are
// adapted from Mochy Desktop (https://github.com/ryukeicii/Mochy-Desktop).
package home

import (
	"math"
	"math/rand"
	"sort"
	"strings"
	"time"

	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/sqlite"
)

const (
	heroTileCount       = 20
	heroTotalCount      = heroTileCount + 1
	speedDialMax        = 16
	recentlyPlayedMax   = 15
	recRowTrackLimit    = 12
	recRowMinTracks     = 4
	recPerArtistCap     = 2
	moreLikePerArtist   = 1
	newFromArtistsLimit = 12
	newFromArtistsMin   = 2
)

// NewClockRNG returns a per-call RNG so refreshes vary weighted picks.
func NewClockRNG(salt int64) *rand.Rand {
	return rand.New(rand.NewSource(time.Now().UnixNano() ^ (salt * 0x517cc1b727220a95)))
}

// TrackScoreMap returns a lookup map of track ref to weighted taste score.
func TrackScoreMap(taste sqlite.HomeTaste) map[string]float64 {
	return taste.TrackScores
}

// WeightedSampleTracks selects up to count tracks without replacement,
// favoring higher scores via Efraimidis-Spirakis weighted sampling.
func WeightedSampleTracks(tracks []library.Track, scores map[string]float64, count int, rng *rand.Rand) []library.Track {
	if count <= 0 || len(tracks) == 0 {
		return nil
	}
	if rng == nil {
		rng = NewClockRNG(1)
	}
	type keyed struct {
		tr  library.Track
		key float64
	}
	pool := make([]keyed, 0, len(tracks))
	for _, tr := range tracks {
		w := scores[tr.Ref]
		if w <= 0 {
			w = 1.0
		}
		u := rng.Float64()
		if u < 1e-9 {
			u = 1e-9
		}
		pool = append(pool, keyed{tr: tr, key: math.Log(u) / w})
	}
	sort.SliceStable(pool, func(i, j int) bool {
		return pool[i].key > pool[j].key
	})
	n := min(count, len(pool))
	out := make([]library.Track, n)
	for i := 0; i < n; i++ {
		out[i] = pool[i].tr
	}
	return out
}

// PickSongSeeds returns up to limit weighted non-avoided seed tracks with
// distinct lead artists so recommendation rows cover varied artists.
func PickSongSeeds(taste sqlite.HomeTaste, limit int, rng *rand.Rand) []library.Track {
	if limit <= 0 || len(taste.RankedTracks) == 0 {
		return nil
	}
	seenArtist := make(map[string]bool)
	candidates := make([]library.Track, 0, 14)
	for _, tr := range taste.RankedTracks {
		if IsAvoided(taste, tr) || tr.Ref == "" {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(tr.Artist))
		if key == "" {
			key = tr.Ref
		}
		if seenArtist[key] {
			continue
		}
		seenArtist[key] = true
		candidates = append(candidates, tr)
		if len(candidates) >= 14 {
			break
		}
	}
	return WeightedSampleTracks(candidates, taste.TrackScores, limit, rng)
}

// IsAvoided reports whether tr or its artist is suppressed by recent early skips.
func IsAvoided(taste sqlite.HomeTaste, tr library.Track) bool {
	if tr.Ref != "" && taste.AvoidRefs[tr.Ref] {
		return true
	}
	return tr.Artist != "" && taste.AvoidArtists[strings.ToLower(strings.TrimSpace(tr.Artist))]
}

// BuildHero constructs the 20(+1) hero shelf from taste first, then backfill.
func BuildHero(taste sqlite.HomeTaste, backfill []library.Track, rng *rand.Rand) library.Shelf {
	if rng == nil {
		rng = NewClockRNG(2)
	}
	var lead *library.Track
	for _, src := range [][]library.Track{taste.RecentTracks, taste.RankedTracks, backfill} {
		for i := range src {
			tr := src[i]
			if tr.Ref == "" || IsAvoided(taste, tr) {
				continue
			}
			lead = &tr
			break
		}
		if lead != nil {
			break
		}
	}
	if lead == nil {
		return library.Shelf{}
	}

	items := []library.Track{*lead}
	seen := map[string]bool{lead.Ref: true}

	// Build a personal pool (ranked taste + likes) and sample 20 tiles from it.
	var personalPool []library.Track
	poolSeen := map[string]bool{lead.Ref: true}
	for _, tr := range append(append([]library.Track{}, taste.RankedTracks...), taste.LikedTracks...) {
		if tr.Ref == "" || poolSeen[tr.Ref] || IsAvoided(taste, tr) {
			continue
		}
		poolSeen[tr.Ref] = true
		personalPool = append(personalPool, tr)
		if len(personalPool) >= 60 {
			break
		}
	}
	sampled := WeightedSampleTracks(personalPool, taste.TrackScores, heroTileCount, rng)
	for _, tr := range sampled {
		if len(items) >= heroTotalCount {
			break
		}
		if seen[tr.Ref] {
			continue
		}
		seen[tr.Ref] = true
		items = append(items, tr)
	}

	for _, tr := range backfill {
		if len(items) >= heroTotalCount {
			break
		}
		if tr.Ref == "" || seen[tr.Ref] || IsAvoided(taste, tr) {
			continue
		}
		seen[tr.Ref] = true
		items = append(items, tr)
	}

	return library.Shelf{
		ID:      "mix",
		Title:   "",
		Layout:  "hero",
		Kind:    "tracks",
		PlayAll: true,
		Items:   items,
	}
}

// BuildSpeedDial interleaves personal tracks, playlists, and albums, then appends
// extra YTM/catalogue tiles while skipping heroRef preference conflicts and any
// track, album, or playlist already shown in excluded.
func BuildSpeedDial(
	taste sqlite.HomeTaste,
	playlists []library.Playlist,
	albums []library.Album,
	backfillTracks []library.Track,
	extraSpeed []library.SpeedItem,
	heroRefs map[string]bool,
	excluded []library.SpeedItem,
	rng *rand.Rand,
) library.Shelf {
	if rng == nil {
		rng = NewClockRNG(3)
	}

	usedRef := make(map[string]bool)
	usedPl := make(map[string]bool)
	usedAlb := make(map[string]bool)
	for _, item := range excluded {
		switch {
		case item.Track != nil && item.Track.Ref != "":
			usedRef[item.Track.Ref] = true
		case item.Playlist != nil && item.Playlist.ID != "":
			usedPl[item.Playlist.ID] = true
		case item.Album != nil && item.Album.ID != "":
			usedAlb[item.Album.ID] = true
		}
	}

	// Prefer non-hero taste tracks first so Speed dial does not repeat the hero verbatim.
	var trackCands []library.Track
	trackSeen := make(map[string]bool)
	addTrack := func(tr library.Track) {
		if tr.Ref == "" || trackSeen[tr.Ref] || usedRef[tr.Ref] || IsAvoided(taste, tr) {
			return
		}
		trackSeen[tr.Ref] = true
		trackCands = append(trackCands, tr)
	}
	for _, list := range [][]library.Track{taste.RecentTracks, taste.LikedTracks, taste.RankedTracks, backfillTracks} {
		for _, tr := range list {
			if !heroRefs[tr.Ref] {
				addTrack(tr)
			}
		}
	}
	for _, list := range [][]library.Track{taste.RecentTracks, taste.LikedTracks, taste.RankedTracks, backfillTracks} {
		for _, tr := range list {
			addTrack(tr)
		}
	}

	var plCands []library.Playlist
	for _, p := range playlists {
		if p.Virtual || p.TrackCount == 0 || usedPl[p.ID] {
			continue
		}
		plCands = append(plCands, p)
		if len(plCands) >= 6 {
			break
		}
	}

	var albCands []library.Album
	albSeen := make(map[string]bool)
	for _, a := range append(append([]library.Album{}, taste.RecentAlbums...), albums...) {
		if a.ID == "" || albSeen[a.ID] || usedAlb[a.ID] {
			continue
		}
		albSeen[a.ID] = true
		albCands = append(albCands, a)
		if len(albCands) >= 6 {
			break
		}
	}

	var (
		out        []library.SpeedItem
		playAll    []library.Track
		ti, pi, ai int
	)

	pushTrack := func(tr library.Track) bool {
		if tr.Ref == "" || usedRef[tr.Ref] || IsAvoided(taste, tr) {
			return false
		}
		usedRef[tr.Ref] = true
		t := tr
		out = append(out, library.SpeedItem{Title: t.Title, ImageURL: t.ImageURL, Track: &t})
		playAll = append(playAll, t)
		return true
	}
	pushPlaylist := func(p library.Playlist) bool {
		if p.ID == "" || usedPl[p.ID] {
			return false
		}
		usedPl[p.ID] = true
		pl := p
		if pl.CoverID == "" && len(pl.CoverIDs) > 0 {
			pl.CoverID = pl.CoverIDs[0]
		}
		out = append(out, library.SpeedItem{Title: pl.Name, Playlist: &pl})
		return true
	}
	pushAlbum := func(a library.Album) bool {
		if a.ID == "" || usedAlb[a.ID] {
			return false
		}
		usedAlb[a.ID] = true
		alb := a
		out = append(out, library.SpeedItem{Title: alb.Name, ImageURL: alb.ImageURL, Album: &alb})
		return true
	}

	// Interleave 2 tracks, 1 album/playlist in rounds so the 2-row grid feels lively.
	for len(out) < speedDialMax && (ti < len(trackCands) || pi < len(plCands) || ai < len(albCands)) {
		before := len(out)
		for k := 0; k < 2 && len(out) < speedDialMax && ti < len(trackCands); k++ {
			pushTrack(trackCands[ti])
			ti++
		}
		if len(out) < speedDialMax && ai < len(albCands) {
			pushAlbum(albCands[ai])
			ai++
		}
		if len(out) < speedDialMax && pi < len(plCands) {
			pushPlaylist(plCands[pi])
			pi++
		}
		if len(out) == before {
			break
		}
	}

	for _, item := range extraSpeed {
		if len(out) >= speedDialMax {
			break
		}
		switch {
		case item.Track != nil:
			if heroRefs[item.Track.Ref] && len(out) > 4 {
				continue
			}
			pushTrack(*item.Track)
		case item.Playlist != nil:
			pushPlaylist(*item.Playlist)
		case item.Album != nil:
			pushAlbum(*item.Album)
		}
	}

	if len(out) == 0 {
		return library.Shelf{}
	}
	return library.Shelf{
		ID:         "speed_dial",
		Title:      "Speed dial",
		Layout:     "speeddial",
		Kind:       "speeddial",
		PlayAll:    len(playAll) > 0,
		Items:      playAll,
		SpeedItems: out,
	}
}

// BuildRecentlyPlayed interleaves recently played tracks, albums, and playlists.
func BuildRecentlyPlayed(taste sqlite.HomeTaste, playlists []library.Playlist) library.Shelf {
	if len(taste.RecentTracks) == 0 && len(taste.RecentAlbums) == 0 {
		return library.Shelf{}
	}
	var pls []library.Playlist
	for _, p := range playlists {
		if !p.Virtual && p.TrackCount > 0 {
			pls = append(pls, p)
			if len(pls) >= 6 {
				break
			}
		}
	}

	maxSongs := min(len(taste.RecentTracks), 8)
	maxAlbs := min(len(taste.RecentAlbums), 6)
	maxPls := len(pls)
	rounds := max(maxSongs, max(maxAlbs, maxPls))

	var (
		out     []library.SpeedItem
		playAll []library.Track
		seenTr  = make(map[string]bool)
		seenAlb = make(map[string]bool)
		seenPl  = make(map[string]bool)
	)
	for i := 0; i < rounds && len(out) < recentlyPlayedMax; i++ {
		if i < maxSongs && len(out) < recentlyPlayedMax {
			tr := taste.RecentTracks[i]
			if tr.Ref != "" && !seenTr[tr.Ref] {
				seenTr[tr.Ref] = true
				out = append(out, library.SpeedItem{Title: tr.Title, ImageURL: tr.ImageURL, Track: &tr})
				playAll = append(playAll, tr)
			}
		}
		if i < maxAlbs && len(out) < recentlyPlayedMax {
			alb := taste.RecentAlbums[i]
			if alb.ID != "" && !seenAlb[alb.ID] {
				seenAlb[alb.ID] = true
				out = append(out, library.SpeedItem{Title: alb.Name, ImageURL: alb.ImageURL, Album: &alb})
			}
		}
		if i < maxPls && len(out) < recentlyPlayedMax {
			pl := pls[i]
			if pl.ID != "" && !seenPl[pl.ID] {
				seenPl[pl.ID] = true
				if pl.CoverID == "" && len(pl.CoverIDs) > 0 {
					pl.CoverID = pl.CoverIDs[0]
				}
				out = append(out, library.SpeedItem{Title: pl.Name, Playlist: &pl})
			}
		}
	}
	if len(out) == 0 {
		return library.Shelf{}
	}
	return library.Shelf{
		ID:         "recently_played",
		Title:      "Recently played",
		Layout:     "speeddial",
		Kind:       "speeddial",
		PlayAll:    len(playAll) > 0,
		Items:      playAll,
		SpeedItems: out,
	}
}

// BuildMostPlayed returns the ranked current-month top tracks shelf.
func BuildMostPlayed(taste sqlite.HomeTaste) library.Shelf {
	if len(taste.MonthMostPlayed) == 0 {
		return library.Shelf{}
	}
	return library.Shelf{
		ID:      "most_played",
		Title:   "Most played",
		Layout:  "grid2",
		Kind:    "tracks",
		PlayAll: true,
		Ranked:  true,
		Items:   taste.MonthMostPlayed,
	}
}

// BuildForgottenFavorites merges local forgotten favorites with optional remote picks.
func BuildForgottenFavorites(taste sqlite.HomeTaste, extra []library.Track) library.Shelf {
	var items []library.Track
	seen := make(map[string]bool)
	for _, list := range [][]library.Track{taste.ForgottenFavorites, extra} {
		for _, tr := range list {
			if tr.Ref == "" || seen[tr.Ref] || IsAvoided(taste, tr) {
				continue
			}
			seen[tr.Ref] = true
			items = append(items, tr)
			if len(items) >= 20 {
				break
			}
		}
	}
	if len(items) == 0 {
		return library.Shelf{}
	}
	return library.Shelf{
		ID:      "forgotten",
		Title:   "Don't forget these songs",
		Layout:  "grid2",
		Kind:    "tracks",
		PlayAll: true,
		Items:   items,
	}
}

// MergeAlbums returns up to limit unique albums prioritizing personal entries before extra.
func MergeAlbums(personal, extra []library.Album, limit int) []library.Album {
	if limit <= 0 {
		limit = 12
	}
	var out []library.Album
	seen := make(map[string]bool)
	add := func(a library.Album) {
		if a.ID == "" && a.Name == "" {
			return
		}
		key := a.ID
		if key == "" {
			key = strings.ToLower(a.Name) + "\x00" + strings.ToLower(a.Artist)
		}
		nameKey := strings.ToLower(a.Name) + "\x00" + strings.ToLower(a.Artist)
		if seen[key] || seen[nameKey] {
			return
		}
		seen[key] = true
		seen[nameKey] = true
		out = append(out, a)
	}
	for _, a := range personal {
		if len(out) >= limit {
			break
		}
		add(a)
	}
	for _, a := range extra {
		if len(out) >= limit {
			break
		}
		add(a)
	}
	return out
}

// PickTracks selects up to limit tracks avoiding skips, capping tracks per artist,
// and mixing mostly unheard tracks with up to 25% familiar heard tracks.
func PickTracks(candidates []library.Track, taste sqlite.HomeTaste, limit, perArtist int, rng *rand.Rand) []library.Track {
	if limit <= 0 || len(candidates) == 0 {
		return nil
	}
	if rng == nil {
		rng = NewClockRNG(4)
	}
	seen := make(map[string]bool, len(candidates))
	var unheard, heard []library.Track
	for _, tr := range candidates {
		if tr.Ref == "" || seen[tr.Ref] || IsAvoided(taste, tr) {
			continue
		}
		seen[tr.Ref] = true
		if taste.TrackScores[tr.Ref] > 0 {
			heard = append(heard, tr)
		} else {
			unheard = append(unheard, tr)
		}
	}

	familiarCap := max(1, limit/4)
	if len(unheard) > limit*2 {
		unheard = unheard[:limit*2]
	}
	Shuffle(unheard, rng)
	Shuffle(heard, rng)

	takeFamiliar := min(familiarCap, len(heard))
	takeUnheard := min(len(unheard), limit-takeFamiliar)
	if takeUnheard < limit-takeFamiliar {
		takeFamiliar = min(len(heard), limit-takeUnheard)
	}

	chosen := make([]library.Track, 0, takeUnheard+takeFamiliar)
	chosen = append(chosen, unheard[:takeUnheard]...)
	chosen = append(chosen, heard[:takeFamiliar]...)
	Shuffle(chosen, rng)
	// Append remaining unheard/heard candidates so perArtist filtering still fills up to limit.
	if perArtist > 0 {
		chosen = append(chosen, unheard[takeUnheard:]...)
		chosen = append(chosen, heard[takeFamiliar:]...)
	}

	if perArtist <= 0 {
		if len(chosen) > limit {
			return chosen[:limit]
		}
		return chosen
	}
	artistCount := make(map[string]int)
	out := make([]library.Track, 0, min(limit, len(chosen)))
	for _, tr := range chosen {
		ak := strings.ToLower(strings.TrimSpace(tr.Artist))
		if ak != "" {
			if artistCount[ak] >= perArtist {
				continue
			}
			artistCount[ak]++
		}
		out = append(out, tr)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// Shuffle performs an in-place Fisher-Yates shuffle using rng.
func Shuffle[T any](items []T, rng *rand.Rand) {
	if rng == nil || len(items) < 2 {
		return
	}
	for i := len(items) - 1; i > 0; i-- {
		j := rng.Intn(i + 1)
		items[i], items[j] = items[j], items[i]
	}
}

// DedupTrackShelves drops items already present in previous track shelves and
// filters out rows left below minItems.
func DedupTrackShelves(shelves []library.Shelf, seen map[string]bool, minItems int) []library.Shelf {
	if seen == nil {
		seen = make(map[string]bool)
	}
	var out []library.Shelf
	for _, s := range shelves {
		kept := make([]library.Track, 0, len(s.Items))
		for _, tr := range s.Items {
			if tr.Ref == "" || seen[tr.Ref] {
				continue
			}
			kept = append(kept, tr)
		}
		if len(kept) < minItems {
			continue
		}
		for _, tr := range kept {
			seen[tr.Ref] = true
		}
		s.Items = kept
		out = append(out, s)
	}
	return out
}

// InterleaveShelves deals rounds of because/moreLike/genre rows with newReleases
// placed after the first round, matching Mochy's shelf rhythm.
func InterleaveShelves(because, moreLike, genres []library.Shelf, newReleases *library.Shelf) []library.Shelf {
	rounds := max(len(because), max(len(moreLike), len(genres)))
	var ordered []library.Shelf
	for i := 0; i < rounds; i++ {
		if i < len(because) {
			ordered = append(ordered, because[i])
		}
		if i < len(moreLike) {
			ordered = append(ordered, moreLike[i])
		}
		if i < len(genres) {
			ordered = append(ordered, genres[i])
		}
		if i == 0 && newReleases != nil && len(newReleases.Albums) > 0 {
			ordered = append(ordered, *newReleases)
		}
	}
	if rounds == 0 && newReleases != nil && len(newReleases.Albums) > 0 {
		ordered = append(ordered, *newReleases)
	}
	return ordered
}

// BuildCatalogueHome constructs a full personalized HomePage from SQLite for Local
// and offline Navidrome libraries.
func BuildCatalogueHome(store *sqlite.Store, libraryID string, now time.Time, rng *rand.Rand) (library.Page, sqlite.HomeTaste, error) {
	if store == nil {
		return library.Page{}, sqlite.HomeTaste{}, nil
	}
	if rng == nil {
		rng = NewClockRNG(7)
	}
	recentTracks, err := store.RecentTracks(libraryID, 40)
	if err != nil {
		return library.Page{}, sqlite.HomeTaste{}, err
	}
	if len(recentTracks) == 0 {
		return library.Page{}, sqlite.HomeTaste{}, nil
	}

	taste, err := store.HomeTaste(libraryID, now)
	if err != nil {
		return library.Page{}, sqlite.HomeTaste{}, err
	}
	playlists, err := store.Playlists(libraryID)
	if err != nil {
		return library.Page{}, sqlite.HomeTaste{}, err
	}
	albums, err := store.CatalogueAlbumsRanked(libraryID, taste.TopArtists, taste.TopGenres, taste.RecentAlbums, 12)
	if err != nil {
		return library.Page{}, sqlite.HomeTaste{}, err
	}
	artists, _, err := store.Artists(libraryID, 5, 0)
	if err != nil {
		return library.Page{}, sqlite.HomeTaste{}, err
	}

	hero := BuildHero(taste, recentTracks, rng)
	heroRefs := make(map[string]bool, len(hero.Items))
	for _, tr := range hero.Items {
		heroRefs[tr.Ref] = true
	}

	recentShelf := BuildRecentlyPlayed(taste, playlists)
	speed := BuildSpeedDial(taste, playlists, albums, recentTracks, nil, heroRefs, recentShelf.SpeedItems, rng)
	mostPlayed := BuildMostPlayed(taste)
	forgotten := BuildForgottenFavorites(taste, nil)

	moreLike, because, genres, newReleases := buildCatalogueRecs(store, libraryID, taste, now, rng)

	recSeen := make(map[string]bool)
	because = DedupTrackShelves(because, recSeen, recRowMinTracks)
	moreLike = DedupTrackShelves(moreLike, recSeen, recRowMinTracks)
	genres = DedupTrackShelves(genres, recSeen, recRowMinTracks)
	recShelves := InterleaveShelves(because, moreLike, genres, newReleases)

	var shelves []library.Shelf
	if len(hero.Items) > 0 {
		shelves = append(shelves, hero)
	}
	if len(speed.SpeedItems) > 0 {
		shelves = append(shelves, speed)
	}
	if len(recentShelf.SpeedItems) > 0 {
		shelves = append(shelves, recentShelf)
	}
	if len(mostPlayed.Items) > 0 {
		shelves = append(shelves, mostPlayed)
	}
	if len(albums) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "albums", Title: "Albums for you", Layout: "row", Kind: "albums", Albums: albums,
		})
	}
	shelves = append(shelves, recShelves...)
	if len(forgotten.Items) > 0 {
		shelves = append(shelves, forgotten)
	}
	if len(artists) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "artists", Title: "Artists", Layout: "row", Kind: "artists", Artists: artists,
		})
	}

	return library.Page{Shelves: shelves}, taste, nil
}

func buildCatalogueRecs(store *sqlite.Store, libraryID string, taste sqlite.HomeTaste, now time.Time, rng *rand.Rand) (moreLike, because, genres []library.Shelf, newReleases *library.Shelf) {
	usedGenre := make(map[string]bool)

	for _, tg := range taste.TopGenres {
		if len(genres) >= 3 {
			break
		}
		cands, err := store.TracksByGenre(libraryID, tg.Name, "", 48)
		if err != nil {
			continue
		}
		picked := PickTracks(cands, taste, recRowTrackLimit, recPerArtistCap, rng)
		if len(picked) < recRowMinTracks {
			continue
		}
		usedGenre[strings.ToLower(tg.Name)] = true
		genres = append(genres, library.Shelf{
			ID:      "genre_" + slug(tg.Name),
			Title:   "Because you listen to " + tg.Name,
			Layout:  "grid2",
			Kind:    "tracks",
			PlayAll: true,
			Items:   picked,
		})
	}

	for _, artist := range taste.TopArtists {
		if len(moreLike) >= 2 {
			break
		}
		artGenres, err := store.ArtistGenres(libraryID, artist.Name)
		if err != nil || len(artGenres) == 0 {
			continue
		}
		var cands []library.Track
		for _, g := range artGenres {
			rows, err := store.TracksByGenre(libraryID, g, artist.Name, 30)
			if err == nil {
				cands = append(cands, rows...)
			}
		}
		picked := PickTracks(cands, taste, recRowTrackLimit, moreLikePerArtist, rng)
		if len(picked) < recRowMinTracks {
			continue
		}
		moreLike = append(moreLike, library.Shelf{
			ID:      "more_like_" + slug(artist.Name),
			Title:   "More like " + artist.Name,
			Layout:  "grid2",
			Kind:    "tracks",
			PlayAll: true,
			Items:   picked,
		})
	}

	for _, seed := range PickSongSeeds(taste, 4, rng) {
		if len(because) >= 2 {
			break
		}
		var seedGenres []string
		if seed.Genre != "" {
			seedGenres = []string{seed.Genre}
		} else if seed.Artist != "" {
			seedGenres, _ = store.ArtistGenres(libraryID, seed.Artist)
		}
		if len(seedGenres) == 0 {
			continue
		}
		var cands []library.Track
		for _, g := range seedGenres {
			if usedGenre[strings.ToLower(g)] && len(genres) > 0 {
				continue
			}
			rows, err := store.TracksByGenre(libraryID, g, "", 30)
			if err == nil {
				for _, r := range rows {
					if r.Ref != seed.Ref {
						cands = append(cands, r)
					}
				}
			}
		}
		picked := PickTracks(cands, taste, recRowTrackLimit, recPerArtistCap, rng)
		if len(picked) < recRowMinTracks {
			continue
		}
		because = append(because, library.Shelf{
			ID:      "because_" + slug(seed.Title),
			Title:   "Because you like " + seed.Title,
			Layout:  "grid2",
			Kind:    "tracks",
			PlayAll: true,
			Items:   picked,
		})
	}

	var artistNames []string
	for _, a := range taste.TopArtists {
		artistNames = append(artistNames, a.Name)
	}
	if len(artistNames) == 0 {
		for _, tr := range taste.LikedTracks {
			if tr.Artist != "" {
				artistNames = append(artistNames, tr.Artist)
			}
		}
	}
	if len(artistNames) > 0 {
		if rel, err := store.NewAlbumsByArtists(libraryID, artistNames, now.Year()-1, newFromArtistsLimit); err == nil && len(rel) >= newFromArtistsMin {
			newReleases = &library.Shelf{
				ID: "new_from_artists", Title: "New from your artists", Layout: "row", Kind: "albums", Albums: rel,
			}
		}
	}
	return moreLike, because, genres, newReleases
}

func slug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 {
			b.WriteByte('_')
		}
	}
	res := strings.Trim(b.String(), "_")
	if res == "" {
		return "item"
	}
	return res
}
