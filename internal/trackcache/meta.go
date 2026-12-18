package trackcache

import (
	"encoding/json"
	"os"
	"path/filepath"
)

const metaExt = ".json"

// Meta is what the app knows about one cached track beyond its bytes. A pair
// for key lives in the meta subdirectory, so the audio directory holds only
// audio and the small JSON stays out of the way.
//
// Ref is the playable reference the track was cached under. It is required:
// a Navidrome cache key is a one way hash, so the reference cannot be rebuilt
// from the file name after the fact.
type Meta struct {
	Protected    bool   `json:"protected,omitempty"`
	Ref          string `json:"ref"`
	LibraryID    string `json:"libraryId,omitempty"`
	Kind         string `json:"kind,omitempty"`
	NativeID     string `json:"nativeId,omitempty"`
	Title        string `json:"title,omitempty"`
	Artist       string `json:"artist,omitempty"`
	Album        string `json:"album,omitempty"`
	DurationMs   int64  `json:"durationMs,omitempty"`
	CoverID      string `json:"coverId,omitempty"`
	ThumbnailURL string `json:"thumbnailUrl,omitempty"`
	MediaKind    string `json:"mediaKind,omitempty"`
	// CachedAt is set by the store when the pair is first written, in unix
	// milliseconds. Callers leave it zero and the store keeps an existing value
	// on rewrite, so refreshing metadata does not reorder a list.
	CachedAt int64 `json:"cachedAt"`
}

// Entry is one cached track: its key, file details, and metadata. It is a
// snapshot; the store keeps the live row.
type Entry struct {
	Key  string
	Ext  string
	Size int64
	Meta Meta
}

func readMetaFile(path string) (Meta, bool) {
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return Meta{}, false
	}
	var m Meta
	if err := json.Unmarshal(data, &m); err != nil || m.Ref == "" {
		return Meta{}, false
	}

	return m, true
}

func writeMetaFile(path string, m Meta) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()

		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	return os.Rename(tmpName, path)
}
