package lyrics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"
)

const (
	unisonTranslateURL = "https://unison.betterlyrics.org/translate"
	batchSeparator     = "\n\n;\n\n"
	translateTimeout   = 15 * time.Second
)

var googleTranslateEndpoints = [][2]string{
	{"https://translate.googleapis.com/translate_a/single", "gtx"},
	{"https://clients5.google.com/translate_a/single", "dict-chrome-ex"},
}

type translateEndpoints struct {
	unison string
	google [][2]string
}

var translateEnd = translateEndpoints{
	unison: unisonTranslateURL,
	google: googleTranslateEndpoints,
}

// SameLang reports whether two BCP-47 language tags share the same base subtag.
func SameLang(a, b string) bool {
	base := func(s string) string {
		s = strings.TrimSpace(s)
		if i := strings.IndexAny(s, "-_"); i >= 0 {
			s = s[:i]
		}
		return strings.ToLower(s)
	}
	ba, bb := base(a), base(b)
	return ba != "" && ba == bb
}

// NonLatin reports whether s contains alphabetic characters outside the Latin script.
func NonLatin(s string) bool {
	for _, r := range s {
		if !unicode.IsLetter(r) {
			continue
		}
		if r <= 0x024F ||
			(r >= 0x1E00 && r <= 0x1EFF) ||
			(r >= 0x2C60 && r <= 0x2C7F) ||
			(r >= 0xA720 && r <= 0xA7FF) ||
			(r >= 0xFF21 && r <= 0xFF5A) {
			continue
		}
		return true
	}
	return false
}

// TranslateLines translates lines into targetLang using provider ("auto", "unison", or "google").
// Results are index-aligned with lines; skipped, identical, or instrumental lines are "".
func TranslateLines(ctx context.Context, h *http.Client, lines []string, docLang, targetLang, provider string) ([]string, error) {
	if len(lines) == 0 {
		return nil, nil
	}
	if targetLang == "" {
		targetLang = "en"
	}
	if provider == "" {
		provider = "auto"
	}

	uniq := make([]string, 0, len(lines))
	uniqIdx := make(map[string]int, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == InstrumentalMark {
			continue
		}
		if _, ok := uniqIdx[trimmed]; !ok {
			uniqIdx[trimmed] = len(uniq)
			uniq = append(uniq, trimmed)
		}
	}
	if len(uniq) == 0 {
		return make([]string, len(lines)), nil
	}

	if docLang != "" && SameLang(docLang, targetLang) {
		anyNonLatin := false
		for _, u := range uniq {
			if NonLatin(u) {
				anyNonLatin = true
				break
			}
		}
		if !anyNonLatin {
			return make([]string, len(lines)), nil
		}
	}

	trans := make([]string, len(uniq))
	var firstErr error

	if provider == "auto" || provider == "unison" {
		rows, err := translateViaUnison(ctx, h, uniq, docLang, targetLang)
		if err != nil {
			if provider == "unison" {
				return nil, err
			}
			firstErr = err
		} else {
			for i, r := range rows {
				if r != "" && !strings.EqualFold(r, uniq[i]) {
					trans[i] = r
				}
			}
		}
	}

	if provider == "auto" || provider == "google" {
		var need []int
		for i := range uniq {
			if trans[i] == "" {
				need = append(need, i)
			}
		}
		if len(need) > 0 && (docLang == "" || !SameLang(docLang, targetLang) || anyNonLatinAt(uniq, need)) {
			// Sort non-Latin lines first so Google's auto language detection locks onto the source script.
			sort.SliceStable(need, func(a, b int) bool {
				return NonLatin(uniq[need[a]]) && !NonLatin(uniq[need[b]])
			})
			texts := make([]string, len(need))
			for k, i := range need {
				texts[k] = uniq[i]
			}
			rows, err := translateViaGoogle(ctx, h, texts, targetLang)
			if err != nil {
				if firstErr != nil || provider == "google" || !hasAny(trans) {
					return nil, err
				}
			} else {
				for k, i := range need {
					if k < len(rows) && rows[k] != "" && !strings.EqualFold(rows[k], uniq[i]) {
						trans[i] = rows[k]
					}
				}
			}
		}
	}

	out := make([]string, len(lines))
	for i, line := range lines {
		if idx, ok := uniqIdx[strings.TrimSpace(line)]; ok {
			out[i] = trans[idx]
		}
	}
	return out, nil
}

func anyNonLatinAt(uniq []string, indices []int) bool {
	for _, i := range indices {
		if NonLatin(uniq[i]) {
			return true
		}
	}
	return false
}

func hasAny(rows []string) bool {
	for _, r := range rows {
		if r != "" {
			return true
		}
	}
	return false
}

func translateViaUnison(ctx context.Context, h *http.Client, lines []string, docLang, target string) ([]string, error) {
	if translateEnd.unison == "" {
		return nil, fmt.Errorf("unison translate disabled")
	}
	payload := map[string]any{
		"lines": lines,
		"to":    target,
	}
	if docLang != "" {
		payload["from"] = docLang
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, translateTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, translateEnd.unison, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := h.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unison translate status %d", resp.StatusCode)
	}

	var parsed struct {
		Lines []struct {
			Translation      string `json:"translation"`
			NeedsTranslation *bool  `json:"needsTranslation"`
		} `json:"lines"`
		Error string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&parsed); err != nil {
		return nil, err
	}
	if len(parsed.Lines) != len(lines) {
		if parsed.Error != "" {
			return nil, fmt.Errorf("unison translate: %s", parsed.Error)
		}
		return nil, fmt.Errorf("unison translate answered %d lines for %d", len(parsed.Lines), len(lines))
	}

	out := make([]string, len(lines))
	for i, row := range parsed.Lines {
		if row.NeedsTranslation != nil && !*row.NeedsTranslation {
			continue
		}
		out[i] = strings.TrimSpace(row.Translation)
	}
	return out, nil
}

func translateViaGoogle(ctx context.Context, h *http.Client, lines []string, target string) ([]string, error) {
	if len(translateEnd.google) == 0 {
		return nil, fmt.Errorf("google translate disabled")
	}
	joined := strings.Join(lines, batchSeparator)
	var lastErr error
	for _, ep := range translateEnd.google {
		q := url.Values{}
		q.Set("client", ep[1])
		q.Set("sl", "auto")
		q.Set("tl", target)
		q.Set("dt", "t")
		form := url.Values{}
		form.Set("q", joined)

		reqCtx, cancel := context.WithTimeout(ctx, translateTimeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, ep[0]+"?"+q.Encode(), strings.NewReader(form.Encode()))
		if err != nil {
			cancel()
			lastErr = err
			continue
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		resp, err := h.Do(req)
		if err != nil {
			cancel()
			lastErr = err
			continue
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		cancel()
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("google translate status %d", resp.StatusCode)
			continue
		}
		if readErr != nil {
			lastErr = readErr
			continue
		}

		var root []any
		if err := json.Unmarshal(raw, &root); err != nil || len(root) == 0 {
			lastErr = fmt.Errorf("google translate malformed payload")
			continue
		}
		segs, ok := root[0].([]any)
		if !ok {
			lastErr = fmt.Errorf("google translate missing segments")
			continue
		}
		var text strings.Builder
		for _, item := range segs {
			pair, ok := item.([]any)
			if ok && len(pair) > 0 {
				if s, ok := pair[0].(string); ok {
					text.WriteString(s)
				}
			}
		}

		parts := splitTranslatedBatch(text.String(), len(lines))
		if parts == nil {
			lastErr = fmt.Errorf("google translate failed to split %d lines", len(lines))
			continue
		}
		return parts, nil
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("google translate failed")
	}
	return nil, lastErr
}

func splitTranslatedBatch(text string, expected int) []string {
	out := strings.Split(text, batchSeparator)
	if len(out) < expected {
		semi := nonEmptySplit(text, ";")
		nl := nonEmptySplit(text, "\n")
		switch {
		case len(semi) == expected:
			out = semi
		case len(nl) == expected:
			out = nl
		case len(out) == 1 && expected > 1:
			return nil
		}
	}
	res := make([]string, expected)
	for i := 0; i < expected && i < len(out); i++ {
		res[i] = strings.TrimSpace(out[i])
	}
	return res
}

func nonEmptySplit(s, sep string) []string {
	var out []string
	for _, part := range strings.Split(s, sep) {
		if strings.TrimSpace(part) != "" {
			out = append(out, part)
		}
	}
	return out
}
