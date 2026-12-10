package lyrics

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The provider fixtures run each endpoint family against httptest servers;
// swapEndpoints points the chain at them and restores the defaults after.

func testClient(t *testing.T) *http.Client {
	t.Helper()

	return &http.Client{Timeout: 2 * time.Second}
}

// swapEndpoints points the chain at test URLs and returns the restore. Each
// endpoint keeps the exact shape its call site builds, trailing "?" included
// where the production default carries one.
func swapEndpoints(m map[string]string) func() {
	saved := providersEnd
	if m != nil {
		providersEnd.unison = ""
	}
	if base, ok := m["unison"]; ok {
		providersEnd.unison = base + "/lyrics"
	}
	if base, ok := m["betterlyrics"]; ok {
		providersEnd.betterLyrics = base + "/getLyrics"
	}
	if base, ok := m["lyricsplus"]; ok {
		providersEnd.lyricsPlus = []string{base}
	}
	if base, ok := m["binimum"]; ok {
		providersEnd.binimum = base + "?"
	}
	if base, ok := m["kugou"]; ok {
		providersEnd.kugouSong = base + "?"
		providersEnd.kugouLyrics = base + "?"
		providersEnd.kugouFetch = base + "?"
	}
	if base, ok := m["lrclib"]; ok {
		providersEnd.lrcGet = base + "?"
		providersEnd.lrcSearch = base + "?"
	}
	if base, ok := m["petitlyrics"]; ok {
		providersEnd.petitlyrics = base + "/GetPetitLyricsData.php"
	}

	return func() { providersEnd = saved }
}

const wordTTML = `<tt><body><div><p begin="00:01" end="00:04"><span begin="00:01" end="00:02">hi</span><span begin="00:02" end="00:04">there</span></p></div></body></tt>`

func TestTransformLyricsPlusWordPayload(t *testing.T) {
	resp := &lyricsPlusResult{
		Type: "Word",
		Lyrics: []lyricsPlusSyntax{
			{
				Time: 4230,
				Text: "just a line",
				Syllabus: []lyricsPlusSylla{
					{Time: 4230, Duration: 200, Text: "just"},
					{Time: 4430, Duration: 200, Text: "hi"},
					{Time: 4630, Duration: 500, Text: "line"},
				},
			},
			// A line whose text is the authority: the rebuilt text must not
			// grow spaces the payload never had.
			{
				Time: 7200,
				Text: "あのね",
				Syllabus: []lyricsPlusSylla{
					{Time: 7200, Duration: 300, Text: "あの"},
					{Time: 7500, Duration: 300, Text: "ね"},
				},
			},
		},
	}
	raw, err := lyricsPlusToLRC(resp)
	if err != nil {
		t.Fatal(err)
	}
	lines, synced, parseErr := Parse(raw)
	if parseErr != nil || !synced || len(lines) != 2 {
		t.Fatalf("round trip: %q -> %+v err %v", raw, lines, parseErr)
	}
	if len(lines[0].Words) != 3 {
		t.Fatalf("words: %+v", lines[0].Words)
	}
	w := lines[0].Words[2]
	if w.Text != "line" || w.StartMs != 4630 || w.EndMs != 5130 {
		t.Fatalf("last word: %+v", w)
	}
	if lines[1].Text != "あのね" {
		t.Fatalf("line text = %q, want the payload's own あのね", lines[1].Text)
	}
}

func TestLyricsPlusStickyServers(t *testing.T) {
	restore := swapEndpoints(nil)
	defer restore()
	lyricsPlusSticky = providersEnd.lyricsPlus[1]
	defer func() { lyricsPlusSticky = "" }()

	got := lyricsPlusStickyServers()
	if got[0] != providersEnd.lyricsPlus[1] || len(got) != len(providersEnd.lyricsPlus) {
		t.Fatalf("sticky order: %v", got)
	}
}

func TestKuGouStripsCredits(t *testing.T) {
	head := "[00:00.10]Composer: credit\n[00:00.20]Lyrics by: credit\n[00:00.30]Arranged: credit\n"
	body := "[00:01.00]そら\n[00:02.00]かぜ"
	tail := "[02:00.00]Translated by: credit\n"

	if got := kugouNormalize(head + body + "\n" + tail); got != body {
		t.Fatalf("normalized: %q", got)
	}
}

func TestFetchChainStopsAtAWordHit(t *testing.T) {
	// BetterLyrics answers with a word-tier sheet; the line-tier provider
	// behind it must never be called.
	var lrclibCalled bool
	better := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ttml":` + strconv.Quote(wordTTML) + `}`))
	}))
	lrclib := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lrclibCalled = true
		_, _ = w.Write([]byte(`[{"trackName":"Song","artistName":"Artist","duration":100,"syncedLyrics":"[00:01.00]line"}]`))
	}))
	t.Cleanup(better.Close)
	t.Cleanup(lrclib.Close)
	restore := swapEndpoints(map[string]string{"betterlyrics": better.URL, "lrclib": lrclib.URL})
	defer restore()

	payload, source, err := Fetch(context.Background(), testClient(t),
		TrackMeta{Title: "Song", Artist: "Artist", DurationSec: 100}, nil, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if source != "betterlyrics" || Quality(payload) != 3 {
		t.Fatalf("source %q quality(%.40s...) = %d", source, payload, Quality(payload))
	}
	if lrclibCalled {
		t.Fatal("chain kept asking after a word-synced hit")
	}
}

func TestFetchChainWordFromLaterProviderWins(t *testing.T) {
	// BetterLyrics misses; LyricsPlus' word-tier answer beats the
	// line-synced answer waiting behind it.
	better := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	lrclib := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("a word hit from LyricsPlus must end the chain")
	}))
	lyricsplus := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"type":"Word","lyrics":[{"time":1000,"text":"hey","syllabus":[{"time":1000,"duration":3000,"text":"hey"}]}]}`))
	}))
	t.Cleanup(better.Close)
	t.Cleanup(lrclib.Close)
	t.Cleanup(lyricsplus.Close)
	restore := swapEndpoints(map[string]string{
		"betterlyrics": better.URL,
		"lyricsplus":   lyricsplus.URL,
		"lrclib":       lrclib.URL,
	})
	defer restore()

	payload, source, err := Fetch(context.Background(), testClient(t),
		TrackMeta{Title: "Song", Artist: "Artist", DurationSec: 100}, nil, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if source != "lyricsplus" || Quality(payload) != 3 {
		t.Fatalf("source %q quality = %d", source, Quality(payload))
	}
}

func TestFetchChainFallsThroughToLrcLib(t *testing.T) {
	// Nothing has words; LrcLib is last but still answers the chain.
	better := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	lyricsplus := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	kugou := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"info":[]}}`))
	}))
	lrclib := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"trackName":"Song","artistName":"Artist","duration":100,"syncedLyrics":"[00:01.00]line"}]`))
	}))
	for _, s := range []*httptest.Server{better, lyricsplus, kugou, lrclib} {
		t.Cleanup(s.Close)
	}
	restore := swapEndpoints(map[string]string{
		"betterlyrics": better.URL,
		"lyricsplus":   lyricsplus.URL,
		"binimum":      kugou.URL,
		"kugou":        kugou.URL,
		"lrclib":       lrclib.URL,
	})
	defer restore()

	payload, source, err := Fetch(context.Background(), testClient(t),
		TrackMeta{Title: "Song", Artist: "Artist", DurationSec: 100}, nil, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if source != "lrclib" || Quality(payload) != 2 {
		t.Fatalf("source %q quality = %d", source, Quality(payload))
	}
}

func TestFetchSkipsDisabledProviders(t *testing.T) {
	every := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a disabled provider was called: %s", r.URL.Path)
	}))
	t.Cleanup(every.Close)
	restore := swapEndpoints(map[string]string{
		"unison":       every.URL,
		"betterlyrics": every.URL,
		"lyricsplus":   every.URL,
		"kugou":        every.URL,
		"lrclib":       every.URL,
	})
	defer restore()

	if _, _, err := Fetch(context.Background(), testClient(t),
		TrackMeta{Title: "Song", Artist: "Artist"}, map[string]bool{
			"unison": false, "betterlyrics": false, "lyricsplus": false, "kugou": false, "lrclib": false,
		}, nil); err == nil {
		t.Fatal("the chain must miss with everything disabled")
	}
}

func TestFetchUnisonTTMLAndAttribution(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("v") != "fNiVZZSg3r4" {
			t.Fatalf("unexpected v param: %q", r.URL.RawQuery)
		}
		ttml := `<tt xml:lang="id"><head><metadata><ttm:agent xml:id="v1" type="person"/><ttm:agent xml:id="v2" type="person"/></metadata></head><body><div>` +
			`<p begin="0:30.626" end="0:34.429" ttm:agent="v1"><span begin="0:30.626" end="0:30.894">Lu</span><span begin="0:30.894" end="0:31.134">pa</span><span ttm:role="x-bg"><span begin="0:33.896" end="0:34.158">(Ra</span><span begin="0:34.158" end="0:34.429">sa)</span></span></p>` +
			`<p begin="0:35.000" end="0:36.000" ttm:agent="v2"><span begin="0:35.000" end="0:36.000">Halo</span></p>` +
			`</div></body></tt>`
		_, _ = w.Write([]byte(`{"success":true,"data":{"videoId":"fNiVZZSg3r4","format":"ttml","language":"id","lyrics":` + strconv.Quote(ttml) + `,"submitter":{"displayName":"Alice","keyId":"key123"}}}`))
	}))
	defer srv.Close()
	restore := swapEndpoints(map[string]string{"unison": srv.URL})
	defer restore()

	raw, source, err := Fetch(context.Background(), testClient(t), TrackMeta{VideoID: "fNiVZZSg3r4", Title: "Song", Artist: "Artist"}, nil, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if source != "unison" || Quality(raw) != 3 {
		t.Fatalf("source=%q quality=%d", source, Quality(raw))
	}
	tagged := TagProvider(raw, source)
	lines, synced, err := Parse(tagged)
	if err != nil || !synced || len(lines) != 2 {
		t.Fatalf("parse: lines=%+v synced=%v err=%v", lines, synced, err)
	}
	if lines[0].Text != "Lupa" || lines[0].Agent != "v1" || lines[1].Agent != "v2" {
		t.Fatalf("unexpected lines: %+v", lines)
	}
	if lines[0].Background == nil || lines[0].Background.Text != "(Rasa)" || len(lines[0].Background.Words) != 2 {
		t.Fatalf("unexpected bg: %+v", lines[0].Background)
	}
	prov, lang, credit := ParseMeta(tagged)
	if prov != "unison" || lang != "id" || credit == nil || credit.VideoID != "fNiVZZSg3r4" || credit.Submitter != "Alice" || credit.SubmitterKey != "key123" {
		t.Fatalf("meta = (%q, %q, %+v)", prov, lang, credit)
	}
}

func TestLrcLibAliasContainment(t *testing.T) {
	// The query in one half of a dual-language tag must still match a
	// catalogue entry carrying the other half.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"trackName":"夕景","artistName":"なとり","duration":100,"syncedLyrics":"[00:01.00]line"},{"trackName":"Other","artistName":"Someone else","duration":100,"syncedLyrics":"[00:01.00]no"}]`))
	}))
	t.Cleanup(srv.Close)
	restore := swapEndpoints(map[string]string{"lrclib": srv.URL})
	defer restore()

	got, err := fetchLrcLib(context.Background(), testClient(t),
		TrackMeta{Title: "夕景", Artist: "natori / なとり", DurationSec: 100})
	if err != nil {
		t.Fatal(err)
	}
	if got != "[00:01.00]line" {
		t.Fatalf("got %q", got)
	}
}

func TestFetchBinimumEmptyTitleDoesNotPanic(t *testing.T) {
	if _, err := fetchBinimum(context.Background(), testClient(t), TrackMeta{}); err == nil {
		t.Fatal("expected error for empty TrackMeta, got nil")
	}
}

func TestFetchOrderPresetWideVsBalanced(t *testing.T) {
	better := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ttml":` + strconv.Quote(wordTTML) + `}`))
	}))
	petit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(petitWrap("00000000", "3", petitFixture(t))))
	}))
	t.Cleanup(better.Close)
	t.Cleanup(petit.Close)
	restore := swapEndpoints(map[string]string{
		"betterlyrics": better.URL,
		"petitlyrics":  petit.URL,
	})
	defer restore()

	meta := TrackMeta{Title: "いますぐ輪廻", Artist: "なきそ", DurationSec: 122}

	if _, src, err := FetchOrder(context.Background(), testClient(t), meta, ChainOrderForPreset(PresetBalanced), nil, slog.Default()); err != nil || src != "betterlyrics" {
		t.Fatalf("balanced source = (%q, %v), want betterlyrics", src, err)
	}
	if _, src, err := FetchOrder(context.Background(), testClient(t), meta, ChainOrderForPreset(PresetWide), nil, slog.Default()); err != nil || src != "petitlyrics" {
		t.Fatalf("wide source = (%q, %v), want petitlyrics", src, err)
	}
}

func TestFetchOrderDetailedRecordsAllTriedAttempts(t *testing.T) {
	unison := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	lrclib := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"syncedLyrics":"[00:01.00]line hit\n"}`))
	}))
	better := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ttml":` + strconv.Quote(wordTTML) + `}`))
	}))
	t.Cleanup(unison.Close)
	t.Cleanup(lrclib.Close)
	t.Cleanup(better.Close)

	restore := swapEndpoints(map[string]string{
		"unison":       unison.URL,
		"lrclib":       lrclib.URL + "?",
		"betterlyrics": better.URL,
	})
	defer restore()

	meta := TrackMeta{Title: "Song", Artist: "Artist", DurationSec: 180}
	order := []string{"unison", "lrclib", "betterlyrics", "petitlyrics"}
	raw, winner, tried, err := FetchOrderDetailed(context.Background(), testClient(t), meta, order, nil, slog.Default())
	if err != nil || winner != "betterlyrics" || raw == "" {
		t.Fatalf("FetchOrderDetailed = (%d bytes, %q, %v), want betterlyrics", len(raw), winner, err)
	}
	if len(tried) != 3 {
		t.Fatalf("tried len = %d (%+v), want 3 stopped at word-synced hit", len(tried), tried)
	}
	if tried[0].Provider != "unison" || tried[0].Raw != "" {
		t.Fatalf("tried[0] = %+v, want unison miss", tried[0])
	}
	if tried[1].Provider != "lrclib" || !strings.Contains(tried[1].Raw, "line hit") {
		t.Fatalf("tried[1] = %+v, want lrclib line-synced hit recorded", tried[1])
	}
	if tried[2].Provider != "betterlyrics" || tried[2].Raw == "" {
		t.Fatalf("tried[2] = %+v, want betterlyrics hit", tried[2])
	}
}

func TestPresetForOrder(t *testing.T) {
	if got := PresetForOrder(ChainOrderForPreset(PresetBalanced), true); got != PresetBalanced {
		t.Fatalf("balanced order with petit on = %q, want %q", got, PresetBalanced)
	}
	if got := PresetForOrder(ChainOrderForPreset(PresetWide), true); got != PresetWide {
		t.Fatalf("wide order with petit on = %q, want %q", got, PresetWide)
	}
	if got := PresetForOrder(ChainOrderForPreset(PresetQuality), false); got != PresetQuality {
		t.Fatalf("default order with petit off = %q, want %q", got, PresetQuality)
	}
	if got := PresetForOrder(ChainOrderForPreset(PresetWide), false); got != PresetCustom {
		t.Fatalf("wide order with petit off = %q, want %q", got, PresetCustom)
	}
	if got := PresetForOrder([]string{"kugou", "unison"}, true); got != PresetCustom {
		t.Fatalf("custom order with petit on = %q, want %q", got, PresetCustom)
	}
	if got := PresetForOrder([]string{"kugou", "unison"}, false); got != PresetCustom {
		t.Fatalf("custom order with petit off = %q, want %q", got, PresetCustom)
	}
}

func TestFetchLyricsPlusMirrorsRacesPastStalledMirror(t *testing.T) {
	stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(lyricsPlusResult{
			Type: "Word",
			Lyrics: []lyricsPlusSyntax{
				{
					Time:     1000,
					Text:     "hello world",
					Syllabus: []lyricsPlusSylla{{Time: 1000, Duration: 400, Text: "hello"}, {Time: 1400, Duration: 400, Text: "world"}},
				},
			},
		})
	}))
	t.Cleanup(stalled.Close)
	t.Cleanup(healthy.Close)

	restore := swapEndpoints(nil)
	defer restore()
	lyricsPlusMu.Lock()
	prevSticky := lyricsPlusSticky
	lyricsPlusSticky = stalled.URL
	lyricsPlusMu.Unlock()
	defer func() {
		lyricsPlusMu.Lock()
		lyricsPlusSticky = prevSticky
		lyricsPlusMu.Unlock()
	}()
	providersEnd.lyricsPlus = []string{stalled.URL, healthy.URL}

	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	got, err := fetchLyricsPlus(ctx, testClient(t), TrackMeta{Title: "Song", Artist: "Artist"})
	if err != nil || !strings.Contains(got, "hello world") {
		t.Fatalf("fetchLyricsPlus = (%q, %v), want healthy mirror hit before stalled mirror times out", got, err)
	}
	if sticky := lyricsPlusStickyServers()[0]; sticky != healthy.URL {
		t.Fatalf("sticky mirror = %q, want healthy mirror %q", sticky, healthy.URL)
	}
}

func TestFetchOrderWithExtrasNativeAndSetProviderTag(t *testing.T) {
	restore := swapEndpoints(map[string]string{"lrclib": ""})
	defer restore()

	extras := map[string]ExtraFetcher{
		"native": func(context.Context, TrackMeta) (string, error) {
			return "[00:01.00]from source\n", nil
		},
	}
	raw, winner, tried, err := FetchOrderWithExtras(
		context.Background(),
		testClient(t),
		TrackMeta{Title: "Song", Artist: "Artist"},
		[]string{"native"},
		nil,
		extras,
		slog.Default(),
	)
	if err != nil || winner != "native" || !strings.Contains(raw, "from source") || len(tried) != 1 {
		t.Fatalf("FetchOrderWithExtras = (%q, %q, %+v, %v), want native hit", raw, winner, tried, err)
	}

	retagged := SetProviderTag("[re:molow/ytmusic]\n[00:01.00]line\n", "native")
	if strings.Contains(retagged, "[re:molow/ytmusic]") || !strings.HasPrefix(retagged, "[re:molow/native]\n") {
		t.Fatalf("SetProviderTag = %q, want replaced native header", retagged)
	}
}

func TestFetchOrderWithExtrasCancelledBeforeStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	raw, source, tried, err := FetchOrderWithExtras(
		ctx,
		testClient(t),
		TrackMeta{Title: "Song", Artist: "Artist"},
		[]string{"native"},
		nil,
		nil,
		slog.Default(),
	)
	if !errors.Is(err, context.Canceled) || raw != "" || source != "" {
		t.Fatalf("cancelled chain = (%q, %q, %v), want cancellation with no winner", raw, source, err)
	}
	if len(tried) != 0 {
		t.Fatalf("tried = %+v, want no attempts for a cancelled chain", tried)
	}
}

func TestFetchOrderWithExtrasCancelledAfterLineHit(t *testing.T) {
	var cancel context.CancelFunc
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	extras := map[string]ExtraFetcher{
		"lrclib": func(context.Context, TrackMeta) (string, error) {
			cancel()

			return "[00:01.00]line hit\n", nil
		},
		"betterlyrics": func(context.Context, TrackMeta) (string, error) {
			t.Error("chain kept asking after cancellation")

			return "", ErrNoLyrics
		},
	}

	raw, source, tried, err := FetchOrderWithExtras(
		ctx,
		testClient(t),
		TrackMeta{Title: "Song", Artist: "Artist"},
		[]string{"lrclib", "betterlyrics"},
		nil,
		extras,
		slog.Default(),
	)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if raw != "" || source != "" {
		t.Fatalf("raw/source = (%q, %q), want empty after cancellation", raw, source)
	}
	if len(tried) != 1 || tried[0].Provider != "lrclib" {
		t.Fatalf("tried = %+v, want the completed lrclib attempt recorded", tried)
	}
}

func TestFetchOrderWithExtrasCancelledAfterWordHit(t *testing.T) {
	var cancel context.CancelFunc
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	extras := map[string]ExtraFetcher{
		"unison": func(context.Context, TrackMeta) (string, error) {
			cancel()

			return "[00:01.00]hello\n<hello:1.0:1.5>\n", nil
		},
	}

	raw, source, _, err := FetchOrderWithExtras(
		ctx,
		testClient(t),
		TrackMeta{Title: "Song", Artist: "Artist"},
		[]string{"unison"},
		nil,
		extras,
		slog.Default(),
	)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if raw != "" || source != "" {
		t.Fatalf("raw/source = (%q, %q), want empty after cancellation", raw, source)
	}
}
