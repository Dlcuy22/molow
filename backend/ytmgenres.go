package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	ytm "github.com/dlcuy22/ytm-go"
)

const (
	ytmGenreLookupTimeout = 8 * time.Second
	ytmItunesSearchURL    = "https://itunes.apple.com/search"
)

type ytmGenreTile struct {
	Title    string
	BrowseID string
	Params   string
}

type ytmGenreFamily struct {
	itunes []string
	ytm    []string
}

// Specific families come before broad ones so K-Pop matches before Pop and
// Alternative matches before Rock.
var ytmGenreFamilies = []ytmGenreFamily{
	{itunes: []string{"k-pop"}, ytm: []string{"k-pop", "kpop"}},
	{itunes: []string{"j-pop", "anime"}, ytm: []string{"j-pop", "jpop"}},
	{itunes: []string{"mandopop", "cantopop", "c-pop", "chinese"}, ytm: []string{"mandopop", "cantopop"}},
	{itunes: []string{"hip-hop", "hip hop", "rap"}, ytm: []string{"hip-hop", "hip hop", "hiphop", "rap"}},
	{itunes: []string{"r&b", "soul", "funk"}, ytm: []string{"r&b", "soul"}},
	{itunes: []string{"electronic", "dance", "house", "techno", "trance", "edm", "dubstep"}, ytm: []string{"dance", "electr", "elektr", "dansa", "électr", "eletr"}},
	{itunes: []string{"metal"}, ytm: []string{"metal"}},
	{itunes: []string{"latin", "reggaeton", "salsa", "bachata"}, ytm: []string{"latin"}},
	{itunes: []string{"alternative", "indie"}, ytm: []string{"indie", "altern"}},
	{itunes: []string{"rock", "punk", "grunge"}, ytm: []string{"rock"}},
	{itunes: []string{"jazz"}, ytm: []string{"jazz"}},
	{itunes: []string{"classical", "opera"}, ytm: []string{"classical", "klasik", "clásic", "classiq", "klassik", "clássic", "classic"}},
	{itunes: []string{"country", "americana"}, ytm: []string{"country"}},
	{itunes: []string{"reggae", "dancehall", "caribbean"}, ytm: []string{"reggae"}},
	{itunes: []string{"blues"}, ytm: []string{"blues"}},
	{itunes: []string{"folk", "singer/songwriter", "acoustic"}, ytm: []string{"folk", "akustik", "acoustic", "acústic"}},
	{itunes: []string{"christian", "gospel"}, ytm: []string{"christian", "gospel", "kristen", "rohani", "cristian", "chrétien"}},
	{itunes: []string{"soundtrack"}, ytm: []string{"soundtrack", "musical"}},
	{itunes: []string{"afro", "african", "amapiano"}, ytm: []string{"afric", "afrika", "afro"}},
	{itunes: []string{"arabic"}, ytm: []string{"arab"}},
	{itunes: []string{"bollywood", "indian", "hindi", "punjabi", "tamil"}, ytm: []string{"india"}},
	{itunes: []string{"brazil", "mpb", "sertanejo", "samba", "bossa"}, ytm: []string{"brazil", "brasil"}},
	{itunes: []string{"dangdut"}, ytm: []string{"dangdut"}},
	{itunes: []string{"pop"}, ytm: []string{"pop"}},
}

type ytmGenreCache struct {
	mu           sync.Mutex
	artistGenres map[string]string
	tiles        []ytmGenreTile
}

func newYTMGenreCache() *ytmGenreCache {
	return &ytmGenreCache{
		artistGenres: make(map[string]string),
	}
}

func (c *ytmGenreCache) lookupArtistGenre(ctx context.Context, httpClient *http.Client, searchURL, artist string) string {
	key := strings.ToLower(strings.TrimSpace(artist))
	if key == "" {
		return ""
	}
	c.mu.Lock()
	if genre, ok := c.artistGenres[key]; ok {
		c.mu.Unlock()
		return genre
	}
	c.mu.Unlock()

	genre := fetchItunesArtistGenre(ctx, httpClient, searchURL, artist)

	c.mu.Lock()
	if len(c.artistGenres) >= 256 {
		c.artistGenres = make(map[string]string)
	}
	c.artistGenres[key] = genre
	c.mu.Unlock()
	return genre
}

func (c *ytmGenreCache) getTiles(ctx context.Context, httpClient *http.Client, apiURL string) []ytmGenreTile {
	c.mu.Lock()
	if len(c.tiles) > 0 {
		out := append([]ytmGenreTile(nil), c.tiles...)
		c.mu.Unlock()
		return out
	}
	c.mu.Unlock()

	tiles := fetchYTMGenreTiles(ctx, httpClient, apiURL)
	if len(tiles) == 0 {
		return nil
	}
	c.mu.Lock()
	c.tiles = tiles
	c.mu.Unlock()
	return append([]ytmGenreTile(nil), tiles...)
}

func fetchItunesArtistGenre(ctx context.Context, httpClient *http.Client, searchURL, artist string) string {
	name := strings.TrimSpace(artist)
	if name == "" {
		return ""
	}
	if searchURL == "" {
		searchURL = ytmItunesSearchURL
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: ytmGenreLookupTimeout}
	}
	u, err := url.Parse(searchURL)
	if err != nil {
		return ""
	}
	q := u.Query()
	q.Set("term", name)
	q.Set("media", "music")
	q.Set("entity", "musicArtist")
	q.Set("limit", "5")
	u.RawQuery = q.Encode()

	reqCtx, cancel := context.WithTimeout(ctx, ytmGenreLookupTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")

	resp, err := httpClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return ""
	}
	var parsed struct {
		Results []struct {
			ArtistName       string `json:"artistName"`
			PrimaryGenreName string `json:"primaryGenreName"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || len(parsed.Results) == 0 {
		return ""
	}
	wanted := strings.ToLower(name)
	for _, r := range parsed.Results {
		if strings.ToLower(strings.TrimSpace(r.ArtistName)) == wanted {
			if g := strings.TrimSpace(r.PrimaryGenreName); g != "" {
				return g
			}
		}
	}
	return strings.TrimSpace(parsed.Results[0].PrimaryGenreName)
}

func fetchYTMGenreTiles(ctx context.Context, httpClient *http.Client, apiURL string) []ytmGenreTile {
	if apiURL == "" {
		apiURL = ytm.DefaultAPIURL
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: ytmGenreLookupTimeout}
	}
	payload := map[string]any{
		"browseId": "FEmusic_moods_and_genres",
		"context": map[string]any{
			"client": ytm.GetContextWebRemix(ytm.DefaultHL),
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	reqCtx, cancel := context.WithTimeout(ctx, ytmGenreLookupTimeout)
	defer cancel()
	endpoint := strings.TrimRight(apiURL, "/") + "/browse?prettyPrint=false"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", ytm.YtmUserAgent)

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil
	}

	var doc struct {
		Contents struct {
			SingleColumnBrowseResultsRenderer *struct {
				Tabs []struct {
					TabRenderer struct {
						Content *struct {
							SectionListRenderer *struct {
								Contents []struct {
									GridRenderer *struct {
										Items []struct {
											MusicNavigationButtonRenderer *struct {
												ButtonText struct {
													Runs []struct {
														Text string `json:"text"`
													} `json:"runs"`
												} `json:"buttonText"`
												ClickCommand struct {
													BrowseEndpoint struct {
														BrowseID string `json:"browseId"`
														Params   string `json:"params"`
													} `json:"browseEndpoint"`
												} `json:"clickCommand"`
											} `json:"musicNavigationButtonRenderer"`
										} `json:"items"`
									} `json:"gridRenderer"`
								} `json:"contents"`
							} `json:"sectionListRenderer"`
						} `json:"content"`
					} `json:"tabRenderer"`
				} `json:"tabs"`
			} `json:"singleColumnBrowseResultsRenderer"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil
	}
	sc := doc.Contents.SingleColumnBrowseResultsRenderer
	if sc == nil || len(sc.Tabs) == 0 || sc.Tabs[0].TabRenderer.Content == nil || sc.Tabs[0].TabRenderer.Content.SectionListRenderer == nil {
		return nil
	}

	var best []ytmGenreTile
	bestScore := -1
	for _, sec := range sc.Tabs[0].TabRenderer.Content.SectionListRenderer.Contents {
		if sec.GridRenderer == nil {
			continue
		}
		var grid []ytmGenreTile
		for _, item := range sec.GridRenderer.Items {
			btn := item.MusicNavigationButtonRenderer
			if btn == nil || len(btn.ButtonText.Runs) == 0 {
				continue
			}
			title := strings.TrimSpace(btn.ButtonText.Runs[0].Text)
			ep := btn.ClickCommand.BrowseEndpoint
			if title == "" || ep.BrowseID == "" {
				continue
			}
			grid = append(grid, ytmGenreTile{
				Title:    title,
				BrowseID: ep.BrowseID,
				Params:   ep.Params,
			})
		}
		if len(grid) == 0 {
			continue
		}
		score := ytmGenreGridScore(grid)
		if score > bestScore {
			bestScore = score
			best = grid
		}
	}
	return best
}

func isYTMGenreTitle(title string) bool {
	lower := strings.ToLower(strings.TrimSpace(title))
	for _, fam := range ytmGenreFamilies {
		for _, name := range fam.ytm {
			if strings.Contains(lower, name) {
				return true
			}
		}
	}
	return false
}

func ytmGenreGridScore(tiles []ytmGenreTile) int {
	score := 0
	for _, t := range tiles {
		if isYTMGenreTitle(t.Title) {
			score++
		}
	}
	return score
}

func matchYTMGenreTile(itunesGenre string, tiles []ytmGenreTile) (int, bool) {
	genre := strings.ToLower(strings.TrimSpace(itunesGenre))
	if genre == "" || len(tiles) == 0 {
		return 0, false
	}
	var fam *ytmGenreFamily
	for i := range ytmGenreFamilies {
		for _, needle := range ytmGenreFamilies[i].itunes {
			if strings.Contains(genre, needle) {
				fam = &ytmGenreFamilies[i]
				break
			}
		}
		if fam != nil {
			break
		}
	}
	if fam == nil {
		return 0, false
	}

	titles := make([]string, len(tiles))
	for i, t := range tiles {
		titles[i] = strings.ToLower(strings.TrimSpace(t.Title))
	}
	for i, title := range titles {
		for _, y := range fam.ytm {
			if title == y {
				return i, true
			}
		}
	}
	for i, title := range titles {
		for _, y := range fam.ytm {
			if strings.Contains(title, y) {
				return i, true
			}
		}
	}
	return 0, false
}
