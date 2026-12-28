package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/dlcuy22/molow/internal/lyrics"
)

const (
	ytCaptionClientName    = "ANDROID"
	ytCaptionClientVersion = "20.10.38"
	ytCaptionAndroidSDK    = 34
	ytCaptionUserAgent     = "com.google.android.youtube/20.10.38 (Linux; U; Android 14)"
	ytCaptionMaxBytes      = 2 << 20
)

// ytCaptionPlayerURL points at YouTube's InnerTube player endpoint; tests swap
// it with an httptest server.
var ytCaptionPlayerURL = "https://www.youtube.com/youtubei/v1/player?prettyPrint=false"

type ytCaptionTrack struct {
	BaseURL      string `json:"baseUrl"`
	LanguageCode string `json:"languageCode"`
	Kind         string `json:"kind"`
	VssID        string `json:"vssId"`
}

func isManualYTCaption(t ytCaptionTrack) bool {
	return t.BaseURL != "" && t.Kind != "asr" && !strings.HasPrefix(t.VssID, "a.")
}

func normLangTag(tag string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(tag), "_", "-"))
}

func baseLangTag(tag string) string {
	n := normLangTag(tag)
	if base, _, ok := strings.Cut(n, "-"); ok {
		return base
	}

	return n
}

func matchYTCaptionLang(tracks []ytCaptionTrack, lang string) (ytCaptionTrack, bool) {
	want := normLangTag(lang)
	if want == "" {
		return ytCaptionTrack{}, false
	}
	wantBase := baseLangTag(want)
	for _, t := range tracks {
		if normLangTag(t.LanguageCode) == want {
			return t, true
		}
	}
	for _, t := range tracks {
		if baseLangTag(t.LanguageCode) == wantBase {
			return t, true
		}
	}

	return ytCaptionTrack{}, false
}

// pickYTCaptionTrack selects a manual (non-ASR) caption track. A single manual
// track wins unconditionally; otherwise it prefers prefLang, then English, then
// the first manual track.
func pickYTCaptionTrack(tracks []ytCaptionTrack, prefLang string) (ytCaptionTrack, bool) {
	manual := make([]ytCaptionTrack, 0, len(tracks))
	for _, t := range tracks {
		if isManualYTCaption(t) {
			manual = append(manual, t)
		}
	}
	if len(manual) == 0 {
		return ytCaptionTrack{}, false
	}
	if len(manual) == 1 {
		return manual[0], true
	}
	if t, ok := matchYTCaptionLang(manual, prefLang); ok {
		return t, true
	}
	if t, ok := matchYTCaptionLang(manual, "en"); ok {
		return t, true
	}

	return manual[0], true
}

type ytTimedText struct {
	Body struct {
		Ps []struct {
			T    int64  `xml:"t,attr"`
			Text string `xml:",chardata"`
		} `xml:"p"`
	} `xml:"body"`
}

// parseYTTimedText parses YouTube's timedtext format="3" XML into line-synced
// lyrics lines, keeping bracketed and symbol cues intact.
func parseYTTimedText(data []byte) ([]lyrics.Line, error) {
	var parsed ytTimedText
	if err := xml.Unmarshal(data, &parsed); err != nil {
		return nil, err
	}
	lines := make([]lyrics.Line, 0, len(parsed.Body.Ps))
	for _, p := range parsed.Body.Ps {
		text := strings.Join(strings.Fields(p.Text), " ")
		if text == "" {
			continue
		}
		lines = append(lines, lyrics.Line{
			TimeMs: p.T,
			Text:   text,
		})
	}
	sort.SliceStable(lines, func(i, j int) bool {
		return lines[i].TimeMs < lines[j].TimeMs
	})

	return lines, nil
}

// fetchYouTubeCaptions retrieves manual line-synced subtitles for videoID via
// the ANDROID InnerTube player endpoint, which serves timedtext XML without a
// web PO token.
func fetchYouTubeCaptions(ctx context.Context, client *http.Client, videoID, prefLang string) (*lyrics.Document, bool) {
	if videoID == "" {
		return nil, false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return nil, false
	}
	if client == nil {
		client = lyricsHTTP
	}

	payload, err := json.Marshal(map[string]any{
		"context": map[string]any{
			"client": map[string]any{
				"clientName":        ytCaptionClientName,
				"clientVersion":     ytCaptionClientVersion,
				"androidSdkVersion": ytCaptionAndroidSDK,
				"hl":                "en",
				"gl":                "US",
			},
		},
		"videoId": videoID,
	})
	if err != nil {
		return nil, false
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ytCaptionPlayerURL, bytes.NewReader(payload))
	if err != nil {
		return nil, false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", ytCaptionUserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}

	var playerResp struct {
		Captions struct {
			Renderer struct {
				CaptionTracks []ytCaptionTrack `json:"captionTracks"`
			} `json:"playerCaptionsTracklistRenderer"`
		} `json:"captions"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, ytCaptionMaxBytes)).Decode(&playerResp); err != nil {
		return nil, false
	}

	track, ok := pickYTCaptionTrack(playerResp.Captions.Renderer.CaptionTracks, prefLang)
	if !ok {
		return nil, false
	}

	creq, err := http.NewRequestWithContext(ctx, http.MethodGet, track.BaseURL, nil)
	if err != nil {
		return nil, false
	}
	creq.Header.Set("User-Agent", ytCaptionUserAgent)

	cresp, err := client.Do(creq)
	if err != nil {
		return nil, false
	}
	defer cresp.Body.Close()
	if cresp.StatusCode != http.StatusOK {
		return nil, false
	}

	raw, err := io.ReadAll(io.LimitReader(cresp.Body, ytCaptionMaxBytes))
	if err != nil || len(raw) == 0 {
		return nil, false
	}

	lines, err := parseYTTimedText(raw)
	if err != nil || len(lines) == 0 {
		return nil, false
	}

	return &lyrics.Document{
		Lines:    lines,
		Synced:   true,
		Provider: "native",
	}, true
}
