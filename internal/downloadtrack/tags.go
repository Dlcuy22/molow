package downloadtrack

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/dlcuy22/molo/core"
	"github.com/dlcuy22/molo/decode"
	"github.com/dlcuy22/tag"
)

type durationCacheKey struct {
	path        string
	size        int64
	modTimeNano int64
}

var durationCache struct {
	mu    sync.RWMutex
	items map[durationCacheKey]int64
}

// ReadFileDurationMs probes audio container headers at path via decode.Default
// and returns the track duration in milliseconds, or 0 when unavailable.
func ReadFileDurationMs(path string) int64 {
	if strings.TrimSpace(path) == "" {
		return 0
	}
	st, err := os.Stat(path)
	if err != nil {
		return 0
	}
	key := durationCacheKey{
		path:        path,
		size:        st.Size(),
		modTimeNano: st.ModTime().UnixNano(),
	}

	durationCache.mu.RLock()
	if cached, ok := durationCache.items[key]; ok {
		durationCache.mu.RUnlock()
		return cached
	}
	durationCache.mu.RUnlock()

	var duration int64
	if prober, ok := decode.Default.Probe(path); ok {
		if stream, perr := prober.Probe(path, decode.ProbeOptions{Duration: core.DurationProbe}); perr == nil {
			duration = stream.Duration().Milliseconds()
		}
	}

	durationCache.mu.Lock()
	if durationCache.items == nil || len(durationCache.items) >= 8192 {
		durationCache.items = make(map[durationCacheKey]int64)
	}
	durationCache.items[key] = duration
	durationCache.mu.Unlock()

	return duration
}

// ReadFileTags extracts embedded container tags and cover art directly from path.
func ReadFileTags(path string) TrackMeta {
	t, err := tag.ReadFileTags(path)
	if err != nil {
		return TrackMeta{}
	}
	out := TrackMeta{
		Title:       t.Title,
		Artist:      t.Artist,
		Album:       t.Album,
		AlbumArtist: t.AlbumArtist,
		Genre:       t.Genre,
		Year:        t.Year,
		TrackNo:     t.Track,
		DiscNo:      t.Disc,
	}
	if len(t.Artists) > 0 && out.Artist == "" {
		out.Artist = t.Artists[0]
	}
	pic := t.Picture
	if pic == nil && len(t.Pictures) > 0 {
		pic = t.Pictures[0]
	}
	if pic != nil && len(pic.Data) > 0 {
		out.Cover = pic.Data
		out.CoverMIME = normalizeCoverMIME(pic.Data, pic.MIMEType)
	}

	return out
}

func trackMetaToTags(meta TrackMeta) tag.Tags {
	out := tag.Tags{
		Title:       meta.Title,
		Artist:      meta.Artist,
		Album:       meta.Album,
		AlbumArtist: meta.AlbumArtist,
		Genre:       meta.Genre,
		Year:        meta.Year,
		Track:       meta.TrackNo,
		Disc:        meta.DiscNo,
	}
	if len(meta.Cover) > 0 {
		out.Picture = &tag.Picture{
			MIMEType: normalizeCoverMIME(meta.Cover, meta.CoverMIME),
			Type:     "Cover (front)",
			Data:     meta.Cover,
		}
	}
	return out
}

// PrepareTaggedFile guarantees downloaded files embed available metadata and
// cover art inside the audio container itself. WebM Opus streams are remuxed
// losslessly to Ogg Opus (.opus), while formats already carrying full tags are
// preserved unchanged.
func PrepareTaggedFile(srcPath, ext, tempDir string, meta TrackMeta) (finalPath, finalExt string, err error) {
	normExt := normalizeAudioExt(ext, srcPath)
	if normExt == ".webm" {
		dst, derr := tempTaggedPath(tempDir, ".opus")
		if derr != nil {
			return "", "", derr
		}
		if rerr := remuxWebMToOpus(srcPath, dst, meta); rerr != nil {
			_ = os.Remove(dst)
			return "", "", rerr
		}
		_ = os.Remove(srcPath)
		return dst, ".opus", nil
	}
	if !hasMetaContent(meta) {
		return srcPath, normExt, nil
	}

	existing := ReadFileTags(srcPath)
	merged, needsWrite := mergeMissingTags(existing, meta)
	if !needsWrite {
		return srcPath, normExt, nil
	}

	dst, derr := tempTaggedPath(tempDir, normExt)
	if derr != nil {
		return "", "", derr
	}
	switch normExt {
	case ".m4a", ".mp4", ".flac", ".mp3", ".opus", ".ogg", ".oga", ".wav":
		err = tag.WriteFile(srcPath, dst, trackMetaToTags(merged), tag.WriteOptions{Mode: tag.WriteMerge})
	default:
		_ = os.Remove(dst)
		return srcPath, normExt, nil
	}
	if err != nil {
		_ = os.Remove(dst)
		return "", "", err
	}
	_ = os.Remove(srcPath)

	return dst, normExt, nil
}

func tempTaggedPath(dir, ext string) (string, error) {
	f, err := os.CreateTemp(dir, ".molow-tag-*"+ext)
	if err != nil {
		return "", err
	}
	p := f.Name()
	_ = f.Close()

	return p, nil
}

func normalizeAudioExt(ext, path string) string {
	e := strings.ToLower(strings.TrimSpace(ext))
	if e == "" {
		e = strings.ToLower(filepath.Ext(path))
	}
	if e != "" && !strings.HasPrefix(e, ".") {
		e = "." + e
	}
	if e == "" {
		return ".opus"
	}

	return e
}

func hasMetaContent(m TrackMeta) bool {
	return m.Title != "" || m.Artist != "" || m.Album != "" || m.AlbumArtist != "" ||
		m.Genre != "" || m.Year > 0 || m.TrackNo > 0 || m.DiscNo > 0 || len(m.Cover) > 0
}

func mergeMissingTags(existing, fallback TrackMeta) (TrackMeta, bool) {
	out := existing
	changed := false
	fillStr := func(dst *string, src string) {
		if *dst == "" && strings.TrimSpace(src) != "" {
			*dst = strings.TrimSpace(src)
			changed = true
		}
	}
	fillInt := func(dst *int, src int) {
		if *dst == 0 && src > 0 {
			*dst = src
			changed = true
		}
	}

	fillStr(&out.Title, fallback.Title)
	fillStr(&out.Artist, fallback.Artist)
	fillStr(&out.Album, fallback.Album)
	fillStr(&out.AlbumArtist, fallback.AlbumArtist)
	fillStr(&out.Genre, fallback.Genre)
	fillInt(&out.Year, fallback.Year)
	fillInt(&out.TrackNo, fallback.TrackNo)
	fillInt(&out.DiscNo, fallback.DiscNo)
	if len(out.Cover) == 0 && len(fallback.Cover) > 0 {
		out.Cover = fallback.Cover
		out.CoverMIME = normalizeCoverMIME(fallback.Cover, fallback.CoverMIME)
		changed = true
	}

	return out, changed
}

func normalizeCoverMIME(cover []byte, mime string) string {
	m := strings.ToLower(strings.TrimSpace(mime))
	if m == "image/png" || m == "image/jpeg" {
		return m
	}
	if http.DetectContentType(cover) == "image/png" {
		return "image/png"
	}

	return "image/jpeg"
}
