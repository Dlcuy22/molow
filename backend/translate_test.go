package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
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

func TestQueuePreprocessFetchesAndCachesTranslation(t *testing.T) {
	root := isolateConfig(t)

	var lyricsHits atomic.Int32
	var translateHits atomic.Int32

	origHTTP := lyricsHTTP
	t.Cleanup(func() { lyricsHTTP = origHTTP })
	lyricsHTTP = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch {
			case r.URL.Host == "unison.betterlyrics.org" && r.URL.Path == "/lyrics":
				lyricsHits.Add(1)
				body := `{"data":{"lyrics":"[00:01.00]こんにちは\n","videoId":"next123"}}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(bytes.NewBufferString(body)),
				}, nil
			case r.URL.Host == "unison.betterlyrics.org" && r.URL.Path == "/translate":
				translateHits.Add(1)
				resp, _ := json.Marshal(map[string]any{
					"lines": []map[string]string{{"translation": "Hello"}},
				})
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(bytes.NewReader(resp)),
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Body:       io.NopCloser(bytes.NewBuffer(nil)),
				}, nil
			}
		}),
	}

	svc := newPlayerService()
	svc.appSettings.Playback.Lyrics.Providers = map[string]bool{
		"unison": true,
	}

	// Active track already has a sidecar on disk so only the upcoming queue
	// track triggers fetch + translation pre-processing.
	activeMedia := filepath.Join(root, "01. Active.flac")
	if err := os.WriteFile(activeMedia, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "01. Active.lrc"), []byte("[00:01.00]Active\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	svc.syncLyrics(Snapshot{
		Path:     activeMedia,
		Title:    "Active",
		Duration: 120000,
		QueueIdx: 0,
		Queue: []QueueRow{
			{Index: 0, Path: activeMedia, Title: "Active", Active: true},
			{Index: 1, Path: "ytm:next123", Title: "Next Song", Artist: "Artist"},
		},
	})

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		svc.lyrics.mu.Lock()
		done := svc.lyrics.preDone["ytm:next123"] != "" && !svc.lyrics.preRunning
		svc.lyrics.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if lyricsHits.Load() != 1 {
		t.Fatalf("lyrics hits = %d, want 1", lyricsHits.Load())
	}
	if translateHits.Load() != 1 {
		t.Fatalf("translate hits = %d, want 1", translateHits.Load())
	}

	// Subsequent TranslateLyrics must hit both sidecar and translation caches
	// with zero additional HTTP calls.
	doc, err := svc.TranslateLyrics("ytm:next123")
	if err != nil {
		t.Fatalf("TranslateLyrics: %v", err)
	}
	if doc == nil || len(doc.Lines) != 1 || doc.Lines[0].Translation != "Hello" {
		t.Fatalf("doc = %+v", doc)
	}
	if lyricsHits.Load() != 1 || translateHits.Load() != 1 {
		t.Fatalf("expected cache hit with no extra HTTP calls; got lyrics=%d translate=%d", lyricsHits.Load(), translateHits.Load())
	}
}
