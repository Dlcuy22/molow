package lyrics

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// TrackMeta is the search record one provider query is built from.
type TrackMeta struct {
	VideoID string
	Title   string
	Artist  string
	Album   string
	// DurationSec is the sound's length; 0 means unknown, and providers that
	// rely on it skip their duration-dependent steps.
	DurationSec int
}

// providerEndpoints holds the endpoints the chain calls. They live in a struct
// rather than loose constants so a test server can take over the whole chain;
// production reads the defaults below and never changes them.
type providerEndpoints struct {
	unison       string   // Unison lyrics GET URL
	betterLyrics string   // full getLyrics URL
	lyricsPlus   []string // mirror bases
	binimum      string   // search base
	kugouSong    string
	kugouLyrics  string
	kugouFetch   string
	lrcGet       string
	lrcSearch    string
	petitlyrics  string // full GetPetitLyricsData.php URL
}

var providersEnd = providerEndpoints{
	unison:       "https://unison.betterlyrics.org/lyrics",
	betterLyrics: "https://lyrics-api.boidu.dev/getLyrics",
	lyricsPlus: []string{
		"https://lyricsplus.binimum.org",
		"https://lyricsplus.atomix.one",
		"https://lyricsplus.prjktla.my.id",
		"https://lyricsplus-seven.vercel.app",
	},
	binimum:     "https://lyrics-api.binimum.org?",
	kugouSong:   "https://mobileservice.kugou.com/api/v3/search/song?",
	kugouLyrics: "https://lyrics.kugou.com/search?",
	kugouFetch:  "https://lyrics.kugou.com/download?",
	lrcGet:      "https://lrclib.net/api/get?",
	lrcSearch:   "https://lrclib.net/api/search?",
	petitlyrics: "https://on.petitlyrics.com/api/GetPetitLyricsData.php",
}

const (
	// PresetWide places PetitLyrics second for widest coverage at the cost of looser timings.
	PresetWide = "wide"
	// PresetBalanced keeps BetterLyrics and LyricsPlus ahead of PetitLyrics.
	PresetBalanced = "balanced"
	// PresetQuality turns off PetitLyrics for stricter timing and song accuracy.
	PresetQuality = "quality"
	// PresetCustom is selected automatically when the user sets a custom provider order.
	PresetCustom = "custom"
)

// ErrNoLyrics is a provider's clean miss: the catalogue answered and has no
// sheet for the track. Any other provider error is a failure, not a miss.
var ErrNoLyrics = errors.New("no lyrics")

// ChainProviders is the order the chain runs in, and a lower index wins a tie.
// Word-synced hits end the run, so betterlyrics and lyricsplus lead ahead of
// petitlyrics because petitlyrics suffers from offset drift and loose matches.
var ChainProviders = []string{"unison", "betterlyrics", "lyricsplus", "petitlyrics", "kugou", "lrclib", "native"}

// ChainOrderForPreset returns the provider query order for preset.
func ChainOrderForPreset(preset string) []string {
	if preset == PresetWide {
		return []string{"unison", "petitlyrics", "betterlyrics", "lyricsplus", "kugou", "lrclib", "native"}
	}

	return ChainProviders
}

// NormalizeOrder returns known ChainProviders in order with duplicates removed,
// appending any omitted providers in fallback order.
func NormalizeOrder(order, fallback []string) []string {
	if len(fallback) == 0 {
		fallback = ChainProviders
	}
	known := make(map[string]bool, len(ChainProviders))
	for _, p := range ChainProviders {
		known[p] = true
	}
	seen := make(map[string]bool, len(ChainProviders))
	out := make([]string, 0, len(ChainProviders))
	for _, raw := range order {
		p := strings.ToLower(strings.TrimSpace(raw))
		if known[p] && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, p := range fallback {
		if known[p] && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}

	return out
}

// PromoteOrder returns order with provider placed at index 0.
func PromoteOrder(order []string, provider string) []string {
	p := strings.ToLower(strings.TrimSpace(provider))
	for _, known := range ChainProviders {
		if known == p {
			return NormalizeOrder(append([]string{p}, order...), nil)
		}
	}

	return NormalizeOrder(order, nil)
}

// PresetForOrder returns the built-in preset whose chain order matches order
// given petitLyricsEnabled, or [PresetCustom] when the order is customized.
func PresetForOrder(order []string, petitLyricsEnabled bool) string {
	normalized := NormalizeOrder(order, ChainProviders)
	if petitLyricsEnabled {
		if slices.Equal(normalized, ChainOrderForPreset(PresetWide)) {
			return PresetWide
		}
		if slices.Equal(normalized, ChainOrderForPreset(PresetBalanced)) {
			return PresetBalanced
		}

		return PresetCustom
	}
	if slices.Equal(normalized, ChainOrderForPreset(PresetQuality)) {
		return PresetQuality
	}

	return PresetCustom
}

// ChainBudget is the most one whole chain run may take, so a slow provider
// cannot outlast the patience a track change gets. providerTimeout is the
// ceiling for a single provider.
const ChainBudget = 10 * time.Second

// providerTimeout is the most one provider may take. It is shorter than the
// budget, so the chain can still reach the providers after it.
const providerTimeout = 6 * time.Second

// Fetch runs [ChainProviders] and returns the winning LRC text and the provider
// it came from.
func Fetch(ctx context.Context, h *http.Client, meta TrackMeta, enabled map[string]bool, log *slog.Logger) (string, string, error) {
	return FetchOrder(ctx, h, meta, ChainProviders, enabled, log)
}

// ExtraFetcher queries an application-supplied provider inside the lyric chain.
type ExtraFetcher func(ctx context.Context, meta TrackMeta) (string, error)

// FetchProvider queries a single named provider within the per-provider timeout.
func FetchProvider(ctx context.Context, h *http.Client, name string, meta TrackMeta) (string, error) {
	return fetchWithTimeout(ctx, meta, func(pctx context.Context, m TrackMeta) (string, error) {
		return fetchOne(pctx, h, name, m)
	})
}

func fetchWithTimeout(ctx context.Context, meta TrackMeta, fn ExtraFetcher) (string, error) {
	timeout := providerTimeout
	if d, ok := ctx.Deadline(); ok {
		if remaining := time.Until(d); remaining < timeout {
			timeout = remaining
		}
	}
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	raw, err := fn(pctx, meta)
	if err != nil && pctx.Err() != nil {
		return "", pctx.Err()
	}

	return raw, err
}

// ProviderResult records one completed provider attempt from [FetchOrderDetailed].
type ProviderResult struct {
	Provider string
	Raw      string
	Err      error
}

// FetchOrder runs the chain in order and returns the winning LRC text and the
// provider it came from. A word-synced hit ends the run, a line-synced winner
// waits for something better, and one provider's failure never fails the chain.
// Debug lines go to log; nil means the default logger.
func FetchOrder(ctx context.Context, h *http.Client, meta TrackMeta, order []string, enabled map[string]bool, log *slog.Logger) (string, string, error) {
	best, bestSource, _, err := FetchOrderDetailed(ctx, h, meta, order, enabled, log)

	return best, bestSource, err
}

// FetchOrderDetailed runs the chain in order and returns the winning LRC text,
// the winning provider, and every completed attempt made before stopping.
func FetchOrderDetailed(ctx context.Context, h *http.Client, meta TrackMeta, order []string, enabled map[string]bool, log *slog.Logger) (string, string, []ProviderResult, error) {
	return FetchOrderWithExtras(ctx, h, meta, order, enabled, nil, log)
}

// FetchOrderWithExtras runs the chain in order with optional custom fetchers
// (such as source-native lyrics) overriding built-in lookup functions by name.
func FetchOrderWithExtras(ctx context.Context, h *http.Client, meta TrackMeta, order []string, enabled map[string]bool, extras map[string]ExtraFetcher, log *slog.Logger) (string, string, []ProviderResult, error) {
	if len(order) == 0 {
		order = ChainProviders
	}
	if log == nil {
		log = slog.Default()
	}

	// The caller may bring its own deadline. Without one, the budget caps the
	// whole run rather than each provider.
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, ChainBudget)
		defer cancel()
	}

	best, bestSource, bestQ := "", "", 0
	var tried []ProviderResult
	for _, name := range order {
		if enabled != nil && !enabled[name] {
			log.Debug("lyrics: provider disabled", "provider", name)

			continue
		}
		if ctx.Err() != nil {
			// A cancelled run reports the cancellation, not a partial
			// winner, so no caller can persist a sheet the user has
			// already moved past.
			return "", "", tried, ctx.Err()
		}
		var (
			raw string
			err error
		)
		if fn := extras[name]; fn != nil {
			raw, err = fetchWithTimeout(ctx, meta, fn)
		} else {
			raw, err = FetchProvider(ctx, h, name, meta)
		}
		if ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			tried = append(tried, ProviderResult{Provider: name, Raw: raw, Err: err})
		}
		if ctx.Err() != nil {
			// The provider answered as the run was cancelled. The attempt
			// counts as tried, but the run reports the cancellation so
			// the caller never persists its winner.
			if len(tried) == 0 || tried[len(tried)-1].Provider != name {
				tried = append(tried, ProviderResult{Provider: name, Raw: raw, Err: err})
			}
			return "", "", tried, ctx.Err()
		}
		if err != nil || raw == "" {
			log.Debug("lyrics: provider missing", "provider", name, "error", err)

			continue
		}
		q := Quality(raw)
		log.Debug("lyrics: provider sheet", "provider", name, "quality", q, "bytes", len(raw))
		if q > bestQ {
			best, bestSource, bestQ = raw, name, q
		}
		if bestQ >= 3 {
			log.Debug("lyrics: word-synced ends the chain", "provider", bestSource, "quality", bestQ)

			return best, bestSource, tried, nil
		}
	}
	if best == "" {
		return "", "", tried, fmt.Errorf("lyrics: no provider returned lyrics for %q", meta.Title)
	}

	log.Debug("lyrics: chain winner", "provider", bestSource, "quality", bestQ)

	return best, bestSource, tried, nil
}

// fetchOne runs a named provider's query.
func fetchOne(cxt context.Context, h *http.Client, name string, meta TrackMeta) (string, error) {
	f := map[string]func(context.Context, *http.Client, TrackMeta) (string, error){
		"unison":       fetchUnison,
		"petitlyrics":  fetchPetitLyrics,
		"betterlyrics": fetchBetterLyrics,
		"lyricsplus":   fetchLyricsPlus,
		"kugou":        fetchKuGou,
		"lrclib":       fetchLrcLib,
		"native":       func(context.Context, *http.Client, TrackMeta) (string, error) { return "", ErrNoLyrics },
	}[name]
	if f == nil {
		return "", fmt.Errorf("lyrics: unknown provider %q", name)
	}

	return f(cxt, h, meta)
}

// getJSON performs a provider's GET. A non-200 counts as that provider's miss,
// not as an error the chain reports. The body is capped, because no lyric
// endpoint returns more text than this.
// statusError turns a provider response into a result: 200 carries the
// body, 404 is a clean miss, and anything else is a transient failure.
func statusError(code int) error {
	switch code {
	case http.StatusOK:
		return nil
	case http.StatusNotFound:
		return ErrNoLyrics
	default:
		return fmt.Errorf("status %d", code)
	}
}

func getJSON(ctx context.Context, h *http.Client, endpoint string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := h.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := statusError(resp.StatusCode); err != nil {
		return err
	}

	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

func getText(ctx context.Context, h *http.Client, endpoint string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}

	resp, err := h.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if err := statusError(resp.StatusCode); err != nil {
		return "", err
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", err
	}

	return string(raw), nil
}

// titleAliases returns the names to search the title under, best first. The
// full string leads, because the video-anchored searches need it to score over
// their threshold, and the bilingual split parts follow.
func titleAliases(meta TrackMeta) []string {
	aliases := unique(append([]string{meta.Title}, Aliases(meta.Title)...))

	out := aliases[:0]
	for _, a := range aliases {
		if strings.TrimSpace(a) != "" {
			out = append(out, a)
		}
	}

	return out
}

// artistAliases returns artist search candidates, the primary artist first.
func artistAliases(meta TrackMeta) []string {
	primary := PrimaryArtist(meta.Artist)
	aliases := unique(append([]string{primary}, Aliases(meta.Artist)...))

	out := aliases[:0]
	for _, a := range aliases {
		if a != "" {
			out = append(out, a)
		}
	}

	return out
}

// pairs returns the capped (artist, title) alias combinations one provider
// query might run over.
func pairs(meta TrackMeta, max int) [][2]string {
	var out [][2]string
	for _, t := range titleAliases(meta) {
		for _, a := range artistAliases(meta) {
			out = append(out, [2]string{a, t})
			if len(out) >= max {
				return out
			}
		}
	}

	return out
}

func unique(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := in[:0]
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}

	return out
}

type unisonResponse struct {
	Success bool `json:"success"`
	Data    struct {
		VideoID   string `json:"videoId"`
		Lyrics    string `json:"lyrics"`
		Format    string `json:"format"`
		Language  string `json:"language"`
		Submitter *struct {
			DisplayName string `json:"displayName"`
			KeyID       string `json:"keyId"`
		} `json:"submitter"`
	} `json:"data"`
}

func fetchUnison(ctx context.Context, h *http.Client, meta TrackMeta) (string, error) {
	if providersEnd.unison == "" {
		return "", ErrNoLyrics
	}
	attempts := make([]url.Values, 0, 3)
	if meta.VideoID != "" {
		q := url.Values{}
		q.Set("v", meta.VideoID)
		if meta.Title != "" {
			q.Set("song", meta.Title)
		}
		if artist := PrimaryArtist(meta.Artist); artist != "" {
			q.Set("artist", artist)
		}
		if meta.Album != "" {
			q.Set("album", meta.Album)
		}
		if meta.DurationSec > 0 {
			q.Set("duration", strconv.Itoa(meta.DurationSec))
		}
		attempts = append(attempts, q)
	}
	for _, pair := range pairs(meta, 2) {
		q := url.Values{}
		q.Set("song", pair[1])
		q.Set("artist", pair[0])
		if meta.Album != "" {
			q.Set("album", meta.Album)
		}
		if meta.DurationSec > 0 {
			q.Set("duration", strconv.Itoa(meta.DurationSec))
		}
		attempts = append(attempts, q)
	}

	var firstErr error
	for _, q := range attempts {
		var body unisonResponse
		if err := getJSON(ctx, h, providersEnd.unison+"?"+q.Encode(), &body); err != nil {
			if !errors.Is(err, ErrNoLyrics) && firstErr == nil {
				firstErr = err
			}
			continue
		}
		raw := strings.TrimSpace(body.Data.Lyrics)
		if raw == "" {
			continue
		}
		credit := &UnisonCredit{VideoID: body.Data.VideoID}
		if body.Data.Submitter != nil {
			credit.Submitter = body.Data.Submitter.DisplayName
			credit.SubmitterKey = body.Data.Submitter.KeyID
		}
		if credit.VideoID == "" {
			credit.VideoID = meta.VideoID
		}
		if credit.VideoID == "" && credit.Submitter == "" && credit.SubmitterKey == "" {
			credit = nil
		}

		isTTML := strings.EqualFold(body.Data.Format, "ttml") || strings.HasPrefix(raw, "<tt")
		if isTTML {
			if doc := ParseTTML(raw); doc != nil {
				if doc.Language == "" {
					doc.Language = strings.TrimSpace(body.Data.Language)
				}
				doc.Unison = credit
				return Serialize(doc), nil
			}
			continue
		}

		var header strings.Builder
		if lang := strings.TrimSpace(body.Data.Language); lang != "" {
			header.WriteString(langTagPrefix + lang + "]\n")
		}
		if credit != nil {
			if credit.VideoID != "" {
				header.WriteString(unisonVideoTagPrefix + strings.TrimSpace(credit.VideoID) + "]\n")
			}
			if credit.Submitter != "" {
				header.WriteString(unisonSubmitterTagPrefix + sanitizeHeaderVal(credit.Submitter) + "]\n")
			}
			if credit.SubmitterKey != "" {
				header.WriteString(unisonSubmitterKeyPrefix + strings.TrimSpace(credit.SubmitterKey) + "]\n")
			}
		}
		return header.String() + raw, nil
	}
	if firstErr != nil {
		return "", firstErr
	}

	return "", ErrNoLyrics
}

func fetchBetterLyrics(cxt context.Context, h *http.Client, meta TrackMeta) (string, error) {
	var body struct {
		TTML string `json:"ttml"`
	}
	var firstErr error
	for _, pair := range pairs(meta, 2) {
		q := url.Values{}
		q.Set("s", pair[1])
		q.Set("a", pair[0])
		if meta.Album != "" {
			q.Set("al", meta.Album)
		}
		if meta.DurationSec > 0 {
			q.Set("d", strconv.Itoa(meta.DurationSec))
		}
		if err := getJSON(cxt, h, providersEnd.betterLyrics+"?"+q.Encode(), &body); err != nil {
			if !errors.Is(err, ErrNoLyrics) && firstErr == nil {
				firstErr = err
			}
			continue
		}
		if doc := ParseTTML(body.TTML); doc != nil {
			return Serialize(doc), nil
		}
	}
	if firstErr != nil {
		return "", firstErr
	}

	return "", ErrNoLyrics
}

var (
	// lyricsPlusSticky is the mirror that answered last, tried first next time
	// so a working server is not rediscovered on every track.
	lyricsPlusMu     sync.Mutex
	lyricsPlusSticky string
)

type lyricsPlusResult struct {
	Type   string             `json:"type"`
	Lyrics []lyricsPlusSyntax `json:"lyrics"`
}

type lyricsPlusSyntax struct {
	Time     int64             `json:"time"`
	Text     string            `json:"text"`
	Syllabus []lyricsPlusSylla `json:"syllabus"`
}

type lyricsPlusSylla struct {
	Time     int64  `json:"time"`
	Duration int64  `json:"duration"`
	Text     string `json:"text"`
}

// fetchLyricsPlus tries the community mirrors and falls back to the binimum
// search when none has the track. The quality scorer judges whatever either
// stage returns.
func fetchLyricsPlus(ctx context.Context, h *http.Client, meta TrackMeta) (string, error) {
	for _, pair := range pairs(meta, 2) {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if raw := fetchLyricsPlusMirrors(ctx, h, pair[0], pair[1], meta); raw != "" {
			return raw, nil
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}

	return fetchBinimum(ctx, h, meta)
}

// fetchLyricsPlusMirrors races every mirror concurrently so one stalled host
// cannot burn the provider timeout before healthier mirrors answer.
func fetchLyricsPlusMirrors(ctx context.Context, h *http.Client, artist, title string, meta TrackMeta) string {
	servers := lyricsPlusStickyServers()
	if len(servers) == 0 {
		return ""
	}
	q := url.Values{}
	q.Set("title", title)
	q.Set("artist", artist)
	if meta.Album != "" {
		q.Set("album", meta.Album)
	}
	if meta.DurationSec > 0 {
		q.Set("duration", strconv.Itoa(meta.DurationSec))
	}
	query := q.Encode()

	mctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type mirrorHit struct {
		base string
		raw  string
	}
	hits := make(chan mirrorHit, len(servers))
	var wg sync.WaitGroup
	for _, base := range servers {
		wg.Add(1)
		go func(base string) {
			defer wg.Done()
			var resp lyricsPlusResult
			if err := getJSON(mctx, h, base+"/v2/lyrics/get?"+query, &resp); err != nil {
				return
			}
			raw, err := lyricsPlusToLRC(&resp)
			if err != nil || raw == "" {
				return
			}
			select {
			case hits <- mirrorHit{base: base, raw: raw}:
			default:
			}
		}(base)
	}
	go func() {
		wg.Wait()
		close(hits)
	}()

	hit, ok := <-hits
	if !ok {
		return ""
	}
	cancel()
	lyricsPlusMu.Lock()
	lyricsPlusSticky = hit.base
	lyricsPlusMu.Unlock()

	return hit.raw
}

// lyricsPlusStickyServers lists the mirrors, the last successful one first.
func lyricsPlusStickyServers() []string {
	lyricsPlusMu.Lock()
	sticky := lyricsPlusSticky
	lyricsPlusMu.Unlock()

	if sticky == "" {
		return providersEnd.lyricsPlus
	}

	out := []string{sticky}
	for _, s := range providersEnd.lyricsPlus {
		if s != sticky {
			out = append(out, s)
		}
	}

	return out
}

// lyricsPlusToLRC converts the JSON payload to canonical LRC. Word timing
// comes in per-line syllables, and a line without them is line-synced. Both
// shapes read back through Parse.
func lyricsPlusToLRC(resp *lyricsPlusResult) (string, error) {
	if resp == nil || len(resp.Lyrics) == 0 {
		return "", fmt.Errorf("empty")
	}

	var b strings.Builder
	for _, line := range resp.Lyrics {
		if line.Time < 0 {
			continue
		}
		b.WriteString(formatTime(line.Time))
		var words []Word
		for _, s := range line.Syllabus {
			if text := strings.TrimSpace(s.Text); text != "" {
				words = append(words, Word{Text: text, StartMs: s.Time, EndMs: s.Time + s.Duration})
			}
		}
		if len(words) > 0 {
			// The payload's own line text is canonical: it carries the
			// original spacing, which a rebuilt line can only guess at.
			if text := strings.TrimSpace(line.Text); text != "" {
				b.WriteString(text)
			} else {
				b.WriteString(joinWordTexts(words))
			}
			b.WriteByte('\n')
			b.WriteByte('<')
			for i, w := range words {
				if i > 0 {
					b.WriteByte('|')
				}
				fmt.Fprintf(&b, "%s:%.3f:%.3f", w.Text, float64(w.StartMs)/1000, float64(w.EndMs)/1000)
			}
			b.WriteString(">\n")
		} else {
			text := strings.TrimSpace(line.Text)
			if text == "" {
				continue
			}
			b.WriteString(text)
			b.WriteByte('\n')
		}
	}

	if b.Len() == 0 {
		return "", fmt.Errorf("empty")
	}

	return strings.TrimSpace(b.String()), nil
}

// fetchBinimum is the search fallback: title and artist in, a TTML URL out,
// whose timing type only matters through the quality scorer.
func fetchBinimum(ctx context.Context, h *http.Client, meta TrackMeta) (string, error) {
	aliases := titleAliases(meta)
	if len(aliases) == 0 {
		return "", ErrNoLyrics
	}
	q := url.Values{}
	q.Set("track", aliases[0])
	if primary := PrimaryArtist(meta.Artist); primary != "" {
		q.Set("artist", primary)
	}
	if meta.Album != "" {
		q.Set("album", meta.Album)
	}
	if meta.DurationSec > 0 {
		q.Set("duration", strconv.Itoa(meta.DurationSec))
	}
	var resp struct {
		Results []struct {
			TimingType string `json:"timing_type"`
			LyricsURL  string `json:"lyricsUrl"`
		} `json:"results"`
	}
	if err := getJSON(ctx, h, providersEnd.binimum+q.Encode(), &resp); err != nil {
		return "", err
	}
	for _, r := range resp.Results {
		if r.LyricsURL == "" {
			continue
		}
		ttml, err := getText(ctx, h, r.LyricsURL)
		if err != nil {
			continue
		}
		if doc := ParseTTML(ttml); doc != nil {
			return Serialize(doc), nil
		}
	}

	return "", ErrNoLyrics
}

// fetchKuGou searches by keyword: a song search by title and artist, a lyric
// search by the matching song's hash or the keyword, then a base64 download.
// The payload carries credit metadata, which the head and tail cut removes.
func fetchKuGou(ctx context.Context, h *http.Client, meta TrackMeta) (string, error) {
	q := url.Values{}
	q.Set("version", "9108")
	q.Set("plat", "0")
	q.Set("pagesize", "8")
	q.Set("showtype", "0")
	q.Set("keyword", kugouKeyword(meta))
	if q.Get("keyword") == "" {
		return "", fmt.Errorf("empty")
	}

	var songs struct {
		Data struct {
			Info []struct {
				Duration int    `json:"duration"`
				Hash     string `json:"hash"`
			} `json:"info"`
		} `json:"data"`
	}
	if err := getJSON(ctx, h, providersEnd.kugouSong+q.Encode(), &songs); err == nil {
		for _, song := range songs.Data.Info {
			if meta.DurationSec > 0 && absInt(song.Duration-meta.DurationSec) > kugouToleranceSec {
				continue
			}
			hq := url.Values{}
			hq.Set("ver", "1")
			hq.Set("man", "yes")
			hq.Set("client", "pc")
			hq.Set("hash", song.Hash)
			if id, key, ok := kugouCandidate(ctx, h, hq); ok {
				if raw := kugouDownload(ctx, h, id, key); raw != "" {
					return raw, nil
				}
			}
		}
	}

	// Without a matching song the lyric search runs on the keyword itself.
	kq := url.Values{}
	kq.Set("ver", "1")
	kq.Set("man", "yes")
	kq.Set("client", "pc")
	kq.Set("keyword", q.Get("keyword"))
	if meta.DurationSec > 0 {
		kq.Set("duration", strconv.Itoa(meta.DurationSec*1000))
	}
	if id, key, ok := kugouCandidate(ctx, h, kq); ok {
		if raw := kugouDownload(ctx, h, id, key); raw != "" {
			return raw, nil
		}
	}

	return "", ErrNoLyrics
}

// kugouToleranceSec is how far a search result may differ in length from the
// track and still count as the same song.
const kugouToleranceSec = 8

// kugouCandidate runs one lyrics search and takes the first candidate.
func kugouCandidate(ctx context.Context, h *http.Client, q url.Values) (int64, string, bool) {
	var lyrics struct {
		Candidates []struct {
			Duration  int64  `json:"duration"`
			ID        int64  `json:"id"`
			AccessKey string `json:"accesskey"`
		} `json:"candidates"`
	}
	if err := getJSON(ctx, h, providersEnd.kugouLyrics+q.Encode(), &lyrics); err != nil {
		return 0, "", false
	}
	if len(lyrics.Candidates) == 0 {
		return 0, "", false
	}
	c := lyrics.Candidates[0]

	return c.ID, c.AccessKey, true
}

func kugouDownload(ctx context.Context, h *http.Client, id int64, accessKey string) string {
	q := url.Values{}
	q.Set("fmt", "lrc")
	q.Set("charset", "utf8")
	q.Set("client", "pc")
	q.Set("ver", "1")
	q.Set("id", strconv.FormatInt(id, 10))
	q.Set("accesskey", accessKey)
	var dl struct {
		Content string `json:"content"`
	}
	if err := getJSON(ctx, h, providersEnd.kugouFetch+q.Encode(), &dl); err != nil {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(dl.Content)
	if err != nil {
		return ""
	}

	return kugouNormalize(string(raw))
}

// kugouNormalize keeps timed lines and cuts the credit block KuGou puts at the
// head and tail, since a "Composer: ..." line would otherwise show up as a
// lyric. The cut follows the credit lines in from each end, however deep,
// because a scattered credit block means a broken payload.
func kugouNormalize(src string) string {
	var lines []string
	for _, line := range strings.Split(src, "\n") {
		if kugouAccepted.MatchString(line) {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	if len(lines) == 0 {
		return ""
	}

	head := 0
	for head < len(lines) && head < kugouCutLimit && kugouBanned.MatchString(lines[head]) {
		head++
	}
	tail := 0
	for tail < len(lines)-head && tail < kugouCutLimit && kugouBanned.MatchString(lines[len(lines)-1-tail]) {
		tail++
	}
	lines = lines[head : len(lines)-tail]
	if len(lines) == 0 {
		return ""
	}

	return strings.Join(lines, "\n")
}

// kugouCutLimit bounds how deep into the file the credit cut may reach; the
// credit block is never the whole lyric sheet.
const kugouCutLimit = 30

var (
	// kugouAccepted matches one timestamped LRC line; anything else is
	// metadata or decoration.
	kugouAccepted = regexp.MustCompile(`^\[(\d\d):(\d\d)\.(\d{2,3})\]`)
	// kugouBanned matches a timestamped "label: value" credit line.
	kugouBanned = regexp.MustCompile(`^\[.*\].+[:：].+`)
)

// kugouKeyword builds the search string "title - artist" the endpoints expect,
// cleaned first so an "(Official MV)" title does not miss the catalogue.
func kugouKeyword(meta TrackMeta) string {
	title := CleanKey(meta.Title)
	if title == "" {
		title = meta.Title
	}
	artist := PrimaryArtist(meta.Artist)
	if artist == "" {
		artist = meta.Artist
	}

	return strings.TrimSpace(title + " - " + artist)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}

	return v
}

// fetchLrcLib runs the exact tuple get first, then a scored search: alias
// containment on both sides, duration within ±5 s, proximity as tie-breaker.
// LrcLib has no word tier, so its answer is line or plain at best.
func fetchLrcLib(ctx context.Context, h *http.Client, meta TrackMeta) (string, error) {
	var hit struct {
		SyncedLyrics string `json:"syncedLyrics"`
	}
	for _, pair := range pairs(meta, 4) {
		if meta.DurationSec <= 0 {
			continue
		}
		q := url.Values{}
		q.Set("artist_name", pair[0])
		q.Set("track_name", pair[1])
		if meta.Album != "" {
			q.Set("album_name", meta.Album)
		}
		q.Set("duration", strconv.Itoa(meta.DurationSec))
		if err := getJSON(ctx, h, providersEnd.lrcGet+q.Encode(), &hit); err == nil && hit.SyncedLyrics != "" {
			return hit.SyncedLyrics, nil
		}
	}

	var relaxed []lrclibTrack
	for _, pair := range pairs(meta, 4) {
		q := url.Values{}
		q.Set("artist_name", pair[0])
		q.Set("track_name", pair[1])
		var results []lrclibTrack
		if err := getJSON(ctx, h, providersEnd.lrcSearch+q.Encode(), &results); err != nil {
			continue
		}
		titles := append([]string{meta.Title}, titleAliases(meta)...)
		artists := append([]string{meta.Artist}, artistAliases(meta)...)
		for _, r := range results {
			if r.SyncedLyrics == "" {
				continue
			}
			if !contained(r.TrackName, titles) || !contained(r.ArtistName, artists) {
				continue
			}
			if meta.DurationSec > 0 && absInt(r.Duration-meta.DurationSec) > lrclibToleranceSec {
				continue
			}
			relaxed = append(relaxed, r)
		}
	}
	if len(relaxed) > 0 {
		if meta.DurationSec > 0 {
			sort.SliceStable(relaxed, func(i, j int) bool {
				return absInt(relaxed[i].Duration-meta.DurationSec) < absInt(relaxed[j].Duration-meta.DurationSec)
			})
		}
		if relaxed[0].SyncedLyrics != "" {
			return relaxed[0].SyncedLyrics, nil
		}
	}

	return "", ErrNoLyrics
}

// lrclibToleranceSec keeps a search result within ±5 s of the sound's length;
// a closer match wins through the sort above.
const lrclibToleranceSec = 5

type lrclibTrack struct {
	TrackName    string `json:"trackName"`
	ArtistName   string `json:"artistName"`
	Duration     int    `json:"duration"`
	SyncedLyrics string `json:"syncedLyrics"`
	PlainLyrics  string `json:"plainLyrics"`
}

// contained matches with leniency in both directions, so a query in one
// language of a dual-language tag still finds the catalogue's other half.
func contained(target string, candidates []string) bool {
	t := strings.ToLower(strings.TrimSpace(target))
	for _, c := range candidates {
		low := strings.ToLower(strings.TrimSpace(c))
		if low == "" || t == "" {
			continue
		}
		if strings.Contains(t, low) || strings.Contains(low, t) {
			return true
		}
	}

	return false
}
