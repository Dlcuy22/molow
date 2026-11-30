package backend

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestTranslateLyricsPreservesShippedAndClearsCacheOnClearLyricsCache(t *testing.T) {
	isolateConfig(t)

	dir := t.TempDir()
	media := filepath.Join(dir, "01. Song.flac")
	if err := os.WriteFile(media, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	lrc := "[re:molow/unison]\n[lang:ja]\n[00:01.00]こんにちは\n<tr:en:Hello>\n"
	if err := os.WriteFile(filepath.Join(dir, "01. Song.lrc"), []byte(lrc), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := &PlayerService{
		closing:     make(chan struct{}),
		ctx:         context.Background(),
		appSettings: defaultAppSettings(),
	}

	doc, err := svc.TranslateLyrics(media)
	if err != nil {
		t.Fatalf("TranslateLyrics: %v", err)
	}
	if doc == nil || len(doc.Lines) != 1 || doc.Lines[0].Translation != "Hello" {
		t.Fatalf("doc = %+v", doc)
	}

	// Write a translation cache file and ensure ClearLyricsCache removes it.
	cacheFile := svc.translationCachePath("ja", "en", "auto", []string{"こんにちは"})
	if err := writeTranslationCache(cacheFile, translationCache{Translations: []string{"Hello"}}); err != nil {
		t.Fatalf("writeTranslationCache: %v", err)
	}
	res, err := svc.ClearLyricsCache()
	if err != nil {
		t.Fatalf("ClearLyricsCache: %v", err)
	}
	if res.Files != 1 {
		t.Fatalf("removed files = %d, want 1", res.Files)
	}
	if _, err := os.Stat(cacheFile); !os.IsNotExist(err) {
		t.Fatal("translation cache file was not removed")
	}
}
