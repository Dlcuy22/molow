package home

import (
	"math/rand"
	"slices"
	"strings"
	"time"

	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/sqlite"
)

const (
	defaultRadioLimit     = 18
	defaultRadioPerArtist = 2
)

// RadioPoolInput supplies remote similarity matches, listening taste, and
// exclusion filters used to assemble one Up Next mix batch.
type RadioPoolInput struct {
	Seed        library.Track
	Remote      []library.Track
	SeedGenre   []library.Track
	LikedGenre  []library.Track
	Taste       sqlite.HomeTaste
	Catalog     []library.Track
	ExcludeRefs map[string]bool
	RecentRefs  map[string]bool
	PerArtist   int
	Limit       int
	AllowFilter func(library.Track) bool
}

// BuildNavidromeMix gathers local taste signals and genre neighbors from store
// and blends them with remote similar tracks into one Up Next batch.
func BuildNavidromeMix(
	store *sqlite.Store,
	libraryID string,
	seed library.Track,
	remote []library.Track,
	excludeRefs map[string]bool,
	recentRefs map[string]bool,
	allowFilter func(library.Track) bool,
	now time.Time,
	rng *rand.Rand,
) ([]library.Track, sqlite.HomeTaste, error) {
	if rng == nil {
		rng = NewClockRNG(11)
	}
	if store == nil || libraryID == "" {
		return BuildRadioPool(RadioPoolInput{
			Seed:        seed,
			Remote:      remote,
			ExcludeRefs: excludeRefs,
			RecentRefs:  recentRefs,
			AllowFilter: allowFilter,
		}, rng), sqlite.HomeTaste{}, nil
	}

	taste, err := store.HomeTaste(libraryID, now)
	if err != nil {
		return nil, sqlite.HomeTaste{}, err
	}

	seedGenreTracks := loadGenrePool(store, libraryID, seed.Genre, seed.Artist, 36, 2)
	var likedGenreTracks []library.Track
	for _, likedSeed := range PickSongSeeds(taste, 2, rng) {
		rows := loadGenrePool(store, libraryID, likedSeed.Genre, likedSeed.Artist, 20, 1)
		likedGenreTracks = append(likedGenreTracks, rows...)
	}

	catalog, _ := store.RecentTracks(libraryID, 60)
	tracks := BuildRadioPool(RadioPoolInput{
		Seed:        seed,
		Remote:      remote,
		SeedGenre:   seedGenreTracks,
		LikedGenre:  likedGenreTracks,
		Taste:       taste,
		Catalog:     catalog,
		ExcludeRefs: excludeRefs,
		RecentRefs:  recentRefs,
		AllowFilter: allowFilter,
	}, rng)

	return tracks, taste, nil
}

func loadGenrePool(store *sqlite.Store, libraryID, rawGenre, artist string, perGenreLimit, maxGenres int) []library.Track {
	var genres []string
	for _, g := range strings.FieldsFunc(rawGenre, func(r rune) bool {
		return r == ',' || r == ';' || r == '/'
	}) {
		if trimmed := strings.TrimSpace(g); trimmed != "" {
			genres = append(genres, trimmed)
		}
	}
	if len(genres) == 0 && artist != "" {
		genres, _ = store.ArtistGenres(libraryID, artist)
	}
	var out []library.Track
	for i, g := range genres {
		if i >= maxGenres {
			break
		}
		rows, err := store.TracksByGenre(libraryID, g, "", perGenreLimit)
		if err == nil {
			out = append(out, rows...)
		}
	}

	return out
}

// BuildRadioPool interleaves seed-similar tracks, personal favorites, recently
// played tracks, and catalog backfill while respecting skips and artist caps.
func BuildRadioPool(in RadioPoolInput, rng *rand.Rand) []library.Track {
	if rng == nil {
		rng = NewClockRNG(11)
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultRadioLimit
	}
	perArtist := in.PerArtist
	if perArtist <= 0 {
		perArtist = defaultRadioPerArtist
	}

	seedPool := make([]library.Track, 0, len(in.Remote)+len(in.SeedGenre))
	seedPool = append(seedPool, in.Remote...)
	if len(in.SeedGenre) > 0 {
		seedPool = append(seedPool, WeightedSampleTracks(in.SeedGenre, in.Taste.TrackScores, len(in.SeedGenre), rng)...)
	}

	tasteRaw := make([]library.Track, 0, len(in.Taste.LikedTracks)+len(in.LikedGenre)+len(in.Taste.RankedTracks))
	tasteRaw = append(tasteRaw, in.Taste.LikedTracks...)
	tasteRaw = append(tasteRaw, in.LikedGenre...)
	tasteRaw = append(tasteRaw, in.Taste.RankedTracks...)
	tastePool := WeightedSampleTracks(tasteRaw, in.Taste.TrackScores, len(tasteRaw), rng)

	historyPool := make([]library.Track, 0, len(in.Taste.RecentTracks)+len(in.Taste.ForgottenFavorites))
	historyPool = append(historyPool, in.Taste.RecentTracks...)
	historyPool = append(historyPool, in.Taste.ForgottenFavorites...)
	Shuffle(historyPool, rng)

	catalogPool := slices.Clone(in.Catalog)
	Shuffle(catalogPool, rng)

	out := make([]library.Track, 0, limit)
	seen := make(map[string]bool, limit*2)
	artistCount := make(map[string]int, limit)

	runPass := func(allowRecent bool) {
		var si, ti, hi int
		take := func(pool []library.Track, idx *int, maxTake int) {
			taken := 0
			for *idx < len(pool) && len(out) < limit && taken < maxTake {
				tr := pool[*idx]
				*idx++
				if !eligibleRadioTrack(tr, in, seen, artistCount, perArtist, allowRecent) {
					continue
				}
				seen[tr.Ref] = true
				if ak := radioArtistKey(tr); ak != "" {
					artistCount[ak]++
				}
				out = append(out, tr)
				taken++
			}
		}

		for len(out) < limit && (si < len(seedPool) || ti < len(tastePool) || hi < len(historyPool)) {
			before := len(out)
			take(seedPool, &si, 2)
			take(tastePool, &ti, 2)
			take(historyPool, &hi, 1)
			if len(out) == before && si >= len(seedPool) && ti >= len(tastePool) && hi >= len(historyPool) {
				break
			}
		}
		ci := 0
		take(catalogPool, &ci, limit)
	}

	runPass(false)
	if len(out) < limit {
		runPass(true)
	}

	return out
}

func radioArtistKey(tr library.Track) string {
	return strings.ToLower(strings.TrimSpace(tr.Artist))
}

func eligibleRadioTrack(
	tr library.Track,
	in RadioPoolInput,
	seen map[string]bool,
	artistCount map[string]int,
	perArtist int,
	allowRecent bool,
) bool {
	if tr.Ref == "" || (in.Seed.Ref != "" && tr.Ref == in.Seed.Ref) {
		return false
	}
	if seen[tr.Ref] || in.ExcludeRefs[tr.Ref] || IsAvoided(in.Taste, tr) {
		return false
	}
	if !allowRecent && in.RecentRefs[tr.Ref] {
		return false
	}
	if in.AllowFilter != nil && !in.AllowFilter(tr) {
		return false
	}
	if ak := radioArtistKey(tr); ak != "" && artistCount[ak] >= perArtist {
		return false
	}

	return true
}
