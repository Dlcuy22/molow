package backend

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPickYTCaptionTrack(t *testing.T) {
	onlyASR := []ytCaptionTrack{
		{BaseURL: "https://example.com/asr", LanguageCode: "en", Kind: "asr", VssID: "a.en"},
	}
	if _, ok := pickYTCaptionTrack(onlyASR, "en"); ok {
		t.Fatal("expected ASR-only tracks to be ignored")
	}

	singleManual := []ytCaptionTrack{
		{BaseURL: "https://example.com/id-asr", LanguageCode: "id", Kind: "asr", VssID: "a.id"},
		{BaseURL: "https://example.com/id", LanguageCode: "id", VssID: ".id"},
	}
	got, ok := pickYTCaptionTrack(singleManual, "en")
	if !ok || got.LanguageCode != "id" {
		t.Fatalf("single manual track = (%+v, %v), want id", got, ok)
	}

	multi := []ytCaptionTrack{
		{BaseURL: "https://example.com/ko", LanguageCode: "ko", VssID: ".ko"},
		{BaseURL: "https://example.com/en", LanguageCode: "en", VssID: ".en"},
		{BaseURL: "https://example.com/ja", LanguageCode: "ja", VssID: ".ja"},
	}
	if got, ok := pickYTCaptionTrack(multi, "ja"); !ok || got.LanguageCode != "ja" {
		t.Fatalf("pref ja = (%+v, %v), want ja", got, ok)
	}
	if got, ok := pickYTCaptionTrack(multi, "en-US"); !ok || got.LanguageCode != "en" {
		t.Fatalf("pref en-US = (%+v, %v), want en", got, ok)
	}
	if got, ok := pickYTCaptionTrack(multi, "fr"); !ok || got.LanguageCode != "en" {
		t.Fatalf("unmatched pref fr = (%+v, %v), want en fallback", got, ok)
	}

	noEn := []ytCaptionTrack{
		{BaseURL: "https://example.com/id", LanguageCode: "id", VssID: ".id"},
		{BaseURL: "https://example.com/ja", LanguageCode: "ja", VssID: ".ja"},
	}
	if got, ok := pickYTCaptionTrack(noEn, "fr"); !ok || got.LanguageCode != "id" {
		t.Fatalf("no en fallback = (%+v, %v), want first manual (id)", got, ok)
	}
}

func TestParseYTTimedTextKeepsCues(t *testing.T) {
	raw := []byte(`<?xml version="1.0" encoding="utf-8" ?><timedtext format="3">
<body>
<p t="2269" d="3553">P, P, there&#39;s a P</p>
<p t="5822" d="1000">[Music]</p>
<p t="7000" d="1200">   </p>
<p t="1000" d="500">Intro
line</p>
</body></timedtext>`)
	lines, err := parseYTTimedText(raw)
	if err != nil {
		t.Fatalf("parseYTTimedText error: %v", err)
	}
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3: %+v", len(lines), lines)
	}
	if lines[0].TimeMs != 1000 || lines[0].Text != "Intro line" {
		t.Fatalf("line 0 = %+v, want 1000ms 'Intro line'", lines[0])
	}
	if lines[1].TimeMs != 2269 || lines[1].Text != "P, P, there's a P" {
		t.Fatalf("line 1 = %+v, want 2269ms unescaped apostrophe", lines[1])
	}
	if lines[2].TimeMs != 5822 || lines[2].Text != "[Music]" {
		t.Fatalf("line 2 = %+v, want 5822ms '[Music]'", lines[2])
	}
}

func TestFetchYouTubeCaptions(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"captions": map[string]any{
					"playerCaptionsTracklistRenderer": map[string]any{
						"captionTracks": []ytCaptionTrack{
							{BaseURL: srv.URL + "/cap-asr", LanguageCode: "en", Kind: "asr", VssID: "a.en"},
							{BaseURL: srv.URL + "/cap-en", LanguageCode: "en", VssID: ".en"},
							{BaseURL: srv.URL + "/cap-ja", LanguageCode: "ja", VssID: ".ja"},
						},
					},
				},
			})
			return
		}
		if r.URL.Path != "/cap-ja" {
			t.Errorf("unexpected caption path %s, want /cap-ja", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?><timedtext format="3"><body><p t="2269" d="3553">ぴ</p></body></timedtext>`))
	}))
	t.Cleanup(srv.Close)

	orig := ytCaptionPlayerURL
	ytCaptionPlayerURL = srv.URL
	t.Cleanup(func() { ytCaptionPlayerURL = orig })

	doc, ok := fetchYouTubeCaptions(t.Context(), srv.Client(), "BFSmN6fQ_04", "ja")
	if !ok || doc == nil {
		t.Fatal("expected synced caption document")
	}
	if !doc.Synced || doc.Provider != "native" || len(doc.Lines) != 1 || doc.Lines[0].Text != "ぴ" {
		t.Fatalf("unexpected doc: %+v", doc)
	}
}
