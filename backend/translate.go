package backend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/dlcuy22/molow/internal/lyrics"
)

type translationCache struct {
	Translations []string `json:"translations"`
}

func (s *PlayerService) translationsDir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		return ""
	}

	return filepath.Join(base, "molow", "translations")
}

func (s *PlayerService) translationPrefs() (lang, provider string) {
	s.appSettingsMu.Lock()
	cfg := s.appSettings.Playback.Lyrics
	s.appSettingsMu.Unlock()

	lang = strings.TrimSpace(cfg.TranslationLanguage)
	if lang == "" {
		lang = "en"
	}
	switch cfg.TranslationProvider {
	case "unison", "google":
		provider = cfg.TranslationProvider
	default:
		provider = "auto"
	}

	return lang, provider
}

// TranslateLyrics returns the lyric sheet for path with missing line
// translations populated via the configured remote provider and cached on disk.
func (s *PlayerService) TranslateLyrics(path string) (*lyrics.Document, error) {
	doc, err := s.Lyrics(path)
	if err != nil || doc == nil {
		return doc, err
	}
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}

	return s.translateDocument(ctx, doc)
}

func (s *PlayerService) translateDocument(ctx context.Context, doc *lyrics.Document) (*lyrics.Document, error) {
	if doc == nil {
		return nil, nil
	}

	targetLang, provider := s.translationPrefs()
	out := make([]lyrics.Line, len(doc.Lines))
	var needIdx []int
	var needTexts []string

	for i, line := range doc.Lines {
		out[i] = line
		if out[i].Translation != "" && out[i].TranslationLang != "" && !lyrics.SameLang(out[i].TranslationLang, targetLang) {
			out[i].Translation = ""
			out[i].TranslationLang = ""
		}
		trimmed := strings.TrimSpace(out[i].Text)
		if trimmed != "" && trimmed != lyrics.InstrumentalMark && out[i].Translation == "" {
			needIdx = append(needIdx, i)
			needTexts = append(needTexts, trimmed)
		}
	}

	resultDoc := func() *lyrics.Document {
		return &lyrics.Document{
			Lines:    out,
			Synced:   doc.Synced,
			Source:   doc.Source,
			Provider: doc.Provider,
			Language: doc.Language,
			Unison:   doc.Unison,
		}
	}

	if len(needIdx) == 0 {
		return resultDoc(), nil
	}

	cachePath := s.translationCachePath(doc.Language, targetLang, provider, needTexts)
	if cachePath != "" {
		if raw, err := os.ReadFile(cachePath); err == nil {
			var cached translationCache
			if json.Unmarshal(raw, &cached) == nil && len(cached.Translations) == len(needTexts) {
				for k, idx := range needIdx {
					if cached.Translations[k] != "" {
						out[idx].Translation = cached.Translations[k]
						out[idx].TranslationLang = targetLang
					}
				}
				return resultDoc(), nil
			}
		}
	}

	translated, err := lyrics.TranslateLines(ctx, lyricsHTTP, needTexts, doc.Language, targetLang, provider)
	if err != nil {
		return nil, err
	}

	if cachePath != "" && len(translated) == len(needTexts) {
		_ = writeTranslationCache(cachePath, translationCache{Translations: translated})
	}
	for k, idx := range needIdx {
		if k < len(translated) && translated[k] != "" {
			out[idx].Translation = translated[k]
			out[idx].TranslationLang = targetLang
		}
	}

	return resultDoc(), nil
}

func (s *PlayerService) translationCachePath(docLang, targetLang, provider string, texts []string) string {
	dir := s.translationsDir()
	if dir == "" {
		return ""
	}
	h := sha256.New()
	_, _ = h.Write([]byte(docLang))
	_, _ = h.Write([]byte{0})
	for _, t := range texts {
		_, _ = h.Write([]byte(t))
		_, _ = h.Write([]byte{'\n'})
	}
	sum := hex.EncodeToString(h.Sum(nil))[:24]
	name := sum + "_" + safeCacheToken(targetLang) + "_" + safeCacheToken(provider) + ".json"

	return filepath.Join(dir, name)
}

func safeCacheToken(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "default"
	}

	return b.String()
}

func writeTranslationCache(path string, c translationCache) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".trans-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Chmod(name, 0o644); err != nil {
		os.Remove(name)
		return err
	}

	return os.Rename(name, path)
}
