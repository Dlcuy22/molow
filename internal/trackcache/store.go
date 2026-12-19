// Package trackcache stores streamed online audio tracks on disk under a
// size-bounded LRU. Each track is kept as a raw <key>.webm file; filesystem
// mtime is the source of truth across restarts and an in-memory refcount keeps
// actively playing files out of eviction on Windows.
package trackcache

import (
	"container/list"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultMaxBytes is the default disk budget for cached tracks (512 MiB).
	DefaultMaxBytes int64 = 512 << 20

	trackExt      = ".webm"
	metaSubdir    = "meta"
	mtimeThrottle = time.Minute
)

var allowedExts = map[string]bool{
	".webm": true,
	".flac": true,
	".mp3":  true,
	".m4a":  true,
	".mp4":  true,
	".opus": true,
	".ogg":  true,
	".oga":  true,
	".wav":  true,
	".aac":  true,
}

func normalizeExt(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext != "" && !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	if allowedExts[ext] {
		return ext
	}

	return trackExt
}

// Stats reports the current size and capacity of a [Store].
type Stats struct {
	ProtectedBytes int64
	Count          int
	TotalBytes     int64
	MaxBytes       int64
	Dir            string
}

type entry struct {
	key       string
	ext       string
	size      int64
	mtime     time.Time
	lastTouch time.Time
	meta      Meta
	hasMeta   bool
}

// Store owns the on-disk track cache directory and its in-memory LRU index.
// All methods are safe for concurrent use; a nil *Store behaves as a disabled
// cache that always misses and ignores writes.
type Store struct {
	dir     string
	metaDir string

	mu             sync.Mutex
	maxBytes       int64
	totalBytes     int64
	protectedBytes int64
	// lastCachedAt is the newest download timestamp handed out. It only moves
	// under mu, so pair timestamps stay strictly increasing.
	lastCachedAt int64
	order        *list.List // front = MRU, back = LRU
	items        map[string]*list.Element
	inUse        map[string]int

	now     func() time.Time
	changed chan struct{}
}

// DefaultDir returns the platform track cache directory
// (<UserCacheDir>/molow/tracks), creating it on first use.
func DefaultDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "molow", "tracks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}

	return dir, nil
}

// Open returns a [Store] rooted at dir with budget maxBytes, creating dir when
// needed. When dir is empty, [DefaultDir] is used. Stale temp files are swept
// and any excess entries are evicted oldest-first before returning.
func Open(dir string, maxBytes int64) (*Store, error) {
	if dir == "" {
		var err error
		dir, err = DefaultDir()
		if err != nil {
			return nil, err
		}
	} else if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	metaDir := filepath.Join(dir, metaSubdir)
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		return nil, err
	}

	s := &Store{
		dir:      dir,
		metaDir:  metaDir,
		maxBytes: maxBytes,
		order:    list.New(),
		items:    make(map[string]*list.Element),
		inUse:    make(map[string]int),
		now:      time.Now,
		changed:  make(chan struct{}, 1),
	}

	pairs, err := s.loadPairs()
	if err != nil {
		return nil, err
	}
	for _, meta := range pairs {
		if meta.CachedAt > s.lastCachedAt {
			s.lastCachedAt = meta.CachedAt
		}
	}

	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("trackcache: read dir: %w", err)
	}

	var found []entry
	purged := 0
	for _, de := range dirEntries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		full := filepath.Join(dir, name)
		if strings.Contains(name, ".tmp") {
			_ = os.Remove(full)
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		if !allowedExts[ext] {
			continue
		}
		key := strings.TrimSuffix(name, ext)
		if !safeKey(key) {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		if info.Size() <= 0 {
			_ = os.Remove(full)
			continue
		}
		meta, hasMeta := pairs[key]
		if !hasMeta {
			// Audio without a pair cannot appear in the cached list and would
			// keep answering cache hits, so it never gets a pair again. The
			// cache is disposable, so drop it and let a replay fetch it anew.
			if err := os.Remove(full); err == nil || errors.Is(err, os.ErrNotExist) {
				purged++
			}
			continue
		}
		found = append(found, entry{
			key:     key,
			ext:     ext,
			size:    info.Size(),
			mtime:   info.ModTime(),
			meta:    meta,
			hasMeta: true,
		})
	}
	s.sweepOrphanPairs(pairs, found)
	if purged > 0 {
		slog.Info("trackcache: purged audio without a pair", "files", purged)
	}

	// Sort oldest-first so PushFront puts the oldest entry at Back (LRU tail)
	// and the newest entry at Front (MRU head).
	sort.Slice(found, func(i, j int) bool {
		if found[i].mtime.Equal(found[j].mtime) {
			return found[i].key < found[j].key
		}

		return found[i].mtime.Before(found[j].mtime)
	})

	for i := range found {
		ent := found[i]
		elem := s.order.PushFront(&ent)
		s.items[ent.key] = elem
		s.totalBytes += ent.size
		if ent.meta.Protected {
			s.protectedBytes += ent.size
		}
	}
	s.evictLocked()

	return s, nil
}

func safeKey(key string) bool {
	return key != "" &&
		!strings.HasPrefix(key, ".") &&
		!strings.ContainsAny(key, `/\.:*?"<>|`)
}

func (s *Store) path(key, ext string) string {
	return filepath.Join(s.dir, key+normalizeExt(ext))
}

func (s *Store) entryPath(ent *entry) string {
	return s.path(ent.key, ent.ext)
}

func (s *Store) metaPath(key string) string {
	return filepath.Join(s.metaDir, key+metaExt)
}

// loadPairs reads every pair file into memory, dropping malformed ones. It runs
// before the audio scan so an entry can be built with its metadata in one pass.
func (s *Store) loadPairs() (map[string]Meta, error) {
	entries, err := os.ReadDir(s.metaDir)
	if err != nil {
		return nil, fmt.Errorf("trackcache: read meta dir: %w", err)
	}
	pairs := make(map[string]Meta, len(entries))
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		full := filepath.Join(s.metaDir, name)
		if strings.Contains(name, ".tmp") {
			_ = os.Remove(full)
			continue
		}
		if !strings.HasSuffix(name, metaExt) {
			continue
		}
		key := strings.TrimSuffix(name, metaExt)
		if !safeKey(key) {
			_ = os.Remove(full)
			continue
		}
		meta, ok := readMetaFile(full)
		if !ok {
			_ = os.Remove(full)
			continue
		}
		pairs[key] = meta
	}

	return pairs, nil
}

// sweepOrphanPairs removes pair files whose audio is gone. They can only appear
// after a crash between the two writes or a manual delete of the audio file.
func (s *Store) sweepOrphanPairs(pairs map[string]Meta, found []entry) {
	if len(pairs) == 0 {
		return
	}
	keep := make(map[string]struct{}, len(found))
	for i := range found {
		keep[found[i].key] = struct{}{}
	}
	for key := range pairs {
		if _, ok := keep[key]; ok {
			continue
		}
		_ = os.Remove(s.metaPath(key))
	}
}

// Dir returns the directory backing s, or "" when s is nil.
func (s *Store) Dir() string {
	if s == nil {
		return ""
	}

	return s.dir
}

// Has reports whether key is currently tracked in the cache index. It does not
// update LRU order or open the file.
func (s *Store) Has(key string) bool {
	if s == nil || !safeKey(key) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	elem := s.items[key]
	if elem == nil {
		return false
	}
	ent := elem.Value.(*entry)
	info, err := os.Stat(s.entryPath(ent))
	if errors.Is(err, os.ErrNotExist) || (err == nil && info.Size() != ent.size) {
		s.removeElemLocked(elem)
		return false
	}
	return err == nil
}

// Protect upgrades an existing download without changing its playback recency.
func (s *Store) Protect(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	elem := s.items[key]
	if elem == nil {
		return os.ErrNotExist
	}
	ent := elem.Value.(*entry)
	if ent.meta.Protected {
		return nil
	}
	if !ent.hasMeta {
		return errors.New("trackcache: missing metadata")
	}
	meta := ent.meta
	meta.Protected = true
	if err := writeMetaFile(s.metaPath(key), meta); err != nil {
		return err
	}
	ent.meta = meta
	s.protectedBytes += ent.size
	return nil
}

var ErrInUse = errors.New("track is in use")

func (s *Store) Remove(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	elem := s.items[key]
	if elem == nil {
		return nil
	}
	if s.inUse[key] > 0 {
		return ErrInUse
	}
	if err := os.Remove(s.entryPath(elem.Value.(*entry))); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	s.removeElemLocked(elem)
	return nil
}

// Changes coalesces writes while a listener is refreshing a catalogue page.
func (s *Store) Changes() <-chan struct{} { return s.changed }

func (s *Store) notifyLocked() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

// Get opens the cached track for key and returns a seekable reader, its byte
// size, and true. Calling Close on the returned reader releases the in-use pin
// so the entry can be evicted again when space is needed.
func (s *Store) Get(key string) (io.ReadSeekCloser, int64, bool) {
	if s == nil || !safeKey(key) {
		return nil, 0, false
	}

	s.mu.Lock()
	elem, ok := s.items[key]
	if !ok {
		s.mu.Unlock()

		return nil, 0, false
	}
	ent := elem.Value.(*entry)
	now := s.now()
	touch := ent.lastTouch.IsZero() || now.Sub(ent.lastTouch) >= mtimeThrottle
	if touch {
		ent.lastTouch = now
		ent.mtime = now
	}
	s.order.MoveToFront(elem)
	// Pin before dropping the lock so a concurrent eviction cannot unlink the
	// file before os.Open runs.
	s.inUse[key]++
	size := ent.size
	p := s.entryPath(ent)
	s.mu.Unlock()

	f, err := os.Open(p)
	if err != nil {
		s.mu.Lock()
		s.releaseLocked(key)
		if errors.Is(err, os.ErrNotExist) {
			if cur, exists := s.items[key]; exists {
				s.removeElemLocked(cur)
			}
		}
		s.mu.Unlock()

		return nil, 0, false
	}

	if touch {
		_ = os.Chtimes(p, now, now)
	}
	if info, err := f.Stat(); err == nil && info.Size() > 0 {
		size = info.Size()
	}

	return &trackedFile{File: f, store: s, key: key}, size, true
}

// Put writes data atomically under key, updates the LRU index, and evicts the
// oldest unused entries until total bytes fit within the budget. Empty data,
// disabled caches (maxBytes == 0), oversized tracks (> maxBytes), and keys
// currently held open by a reader are skipped without error.
func (s *Store) Put(key string, data []byte) error {
	if s == nil || !safeKey(key) || len(data) == 0 {
		return nil
	}

	size := int64(len(data))
	s.mu.Lock()
	if (s.maxBytes >= 0 && size > s.maxBytes) || s.inUse[key] > 0 {
		s.mu.Unlock()

		return nil
	}
	s.mu.Unlock()

	tmp, err := os.CreateTemp(s.dir, key+".tmp*")
	if err != nil {
		return fmt.Errorf("trackcache: temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()

		return fmt.Errorf("trackcache: write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("trackcache: close: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.commitLocked(key, trackExt, tmpName, size, nil); err != nil {
		return err
	}
	cleanup = false

	return nil
}

// CommitFile promotes an already-written temp file into the cache under key
// using an atomic rename, returning true when the file was stored. Empty files,
// disabled caches (maxBytes == 0), oversized files (> maxBytes), and keys
// currently held open by a reader return (false, nil) without removing tmpPath.
func (s *Store) CommitFile(key, tmpPath string) (bool, error) {
	return s.CommitFileExt(key, trackExt, tmpPath)
}

// CommitFileExt is like CommitFile, preserving ext (e.g. ".flac", ".mp3") for
// codecs whose decoders dispatch by extension. It stores audio only, so the
// entry has no pair and is treated as unpaired on the next open.
func (s *Store) CommitFileExt(key, ext, tmpPath string) (bool, error) {
	return s.CommitFileExtMeta(key, ext, tmpPath, nil)
}

// CommitFileExtMeta promotes a temp file and writes its metadata pair in the
// same critical section. A pair write failure removes the audio again so the
// entry never exists without metadata.
func (s *Store) CommitFileExtMeta(key, ext, tmpPath string, meta *Meta) (bool, error) {
	if s == nil || !safeKey(key) || tmpPath == "" {
		return false, nil
	}
	info, err := os.Stat(tmpPath)
	if err != nil {
		return false, err
	}
	size := info.Size()
	if size <= 0 {
		return false, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	return s.commitLocked(key, ext, tmpPath, size, meta)
}

func (s *Store) commitLocked(key, ext, tmpPath string, size int64, meta *Meta) (bool, error) {
	ext = normalizeExt(ext)
	// Re-check budget and pin under the lock in case SetMaxBytes or Get raced
	// with the write; on Windows os.Rename fails over an open file.
	if old := s.items[key]; old != nil && old.Value.(*entry).meta.Protected {
		return false, nil
	}
	protected := meta != nil && meta.Protected && meta.Ref != ""
	if (!protected && s.maxBytes >= 0 && size > s.maxBytes) || s.inUse[key] > 0 {
		return false, nil
	}
	dst := s.path(key, ext)
	if err := os.Rename(tmpPath, dst); err != nil {
		return false, fmt.Errorf("trackcache: commit: %w", err)
	}

	prev, replacing := s.items[key]
	stored, hasMeta := s.metaForCommitLocked(prev, replacing, meta)
	if hasMeta {
		if err := writeMetaFile(s.metaPath(key), stored); err != nil {
			_ = os.Remove(dst)

			return false, fmt.Errorf("trackcache: meta write: %w", err)
		}
	}

	now := s.now()
	if replacing {
		ent := prev.Value.(*entry)
		if ent.ext != "" && ent.ext != ext {
			_ = os.Remove(s.entryPath(ent))
		}
		s.totalBytes -= ent.size
		ent.ext = ext
		ent.size = size
		ent.mtime = now
		ent.lastTouch = now
		ent.meta = stored
		ent.hasMeta = hasMeta
		s.totalBytes += size
		s.order.MoveToFront(prev)
	} else {
		elem := s.order.PushFront(&entry{
			key:       key,
			ext:       ext,
			size:      size,
			mtime:     now,
			lastTouch: now,
			meta:      stored,
			hasMeta:   hasMeta,
		})
		s.items[key] = elem
		s.totalBytes += size
	}
	if protected {
		s.protectedBytes += size
	}
	s.evictLocked()

	s.notifyLocked()
	return true, nil
}

// nextCachedAtLocked returns a download timestamp strictly greater than any
// the store has handed out or loaded. Two commits inside one millisecond would
// otherwise share a timestamp and fall back to key order, so the second
// download would not sort first. The caller must hold mu.
func (s *Store) nextCachedAtLocked() int64 {
	now := s.now().UnixMilli()
	if now <= s.lastCachedAt {
		now = s.lastCachedAt + 1
	}
	s.lastCachedAt = now

	return now
}

// metaForCommitLocked resolves what a commit should persist. A nil request on a
// replacement keeps whatever pair the entry already had, so an audio-only
// rewrite cannot erase metadata. A fresh pair takes the current time unless it
// is replacing one, in which case the original download time is kept.
func (s *Store) metaForCommitLocked(elem *list.Element, replacing bool, meta *Meta) (Meta, bool) {
	if elem != nil {
		ent := elem.Value.(*entry)
		if meta == nil || meta.Ref == "" {
			if ent.hasMeta {
				return ent.meta, true
			}

			return Meta{}, false
		}
		out := *meta
		if ent.hasMeta && ent.meta.CachedAt > 0 {
			out.CachedAt = ent.meta.CachedAt
		}
		if out.CachedAt <= 0 {
			out.CachedAt = s.nextCachedAtLocked()
		}

		return out, true
	}
	if meta == nil || meta.Ref == "" {
		return Meta{}, false
	}
	out := *meta
	if out.CachedAt <= 0 {
		out.CachedAt = s.nextCachedAtLocked()
	}

	return out, true
}

// SetMaxBytes updates the cache byte budget and immediately evicts unused
// automatic entries until the new limit is met. Zero disables automatic
// retention; a negative limit keeps all completed downloads.
func (s *Store) SetMaxBytes(maxBytes int64) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	s.maxBytes = maxBytes
	s.evictLocked()
	s.mu.Unlock()

	return nil
}

// Clear deletes automatic copies that are not currently open.
func (s *Store) Clear() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var firstErr error
	for elem := s.order.Back(); elem != nil; {
		prev := elem.Prev()
		ent := elem.Value.(*entry)
		if ent.meta.Protected || s.inUse[ent.key] > 0 {
			elem = prev
			continue
		}
		err := os.Remove(s.entryPath(ent))
		if err == nil || errors.Is(err, os.ErrNotExist) {
			s.removeElemLocked(elem)
		} else if firstErr == nil {
			firstErr = err
		}
		elem = prev
	}

	return firstErr
}

// Meta returns the metadata pair stored beside key, or false when the key is
// not cached or has no pair.
func (s *Store) Meta(key string) (Meta, bool) {
	if s == nil || !safeKey(key) {
		return Meta{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	elem, ok := s.items[key]
	if !ok {
		return Meta{}, false
	}
	ent := elem.Value.(*entry)
	if !ent.hasMeta {
		return Meta{}, false
	}

	return ent.meta, true
}

// PutMeta writes a fresh pair for an already cached key. An existing download
// time is kept, so refreshing a cover or a missing album does not reorder the
// cached list. A key that is not cached is ignored.
func (s *Store) PutMeta(key string, meta Meta) error {
	if s == nil || !safeKey(key) || meta.Ref == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	elem, ok := s.items[key]
	if !ok {
		return nil
	}
	ent := elem.Value.(*entry)
	meta.Protected = ent.meta.Protected
	if ent.hasMeta {
		meta = mergeMeta(ent.meta, meta)
	}
	if meta.CachedAt <= 0 {
		meta.CachedAt = s.nextCachedAtLocked()
	}
	if err := writeMetaFile(s.metaPath(key), meta); err != nil {
		return err
	}
	ent.meta = meta
	ent.hasMeta = true

	return nil
}

// mergeMeta folds a fresh pair over the stored one. A field the caller does not
// know stays as it was, so refreshing a cover cannot blank a title that was
// recorded when the track was downloaded.
func mergeMeta(old, next Meta) Meta {
	out := next
	if out.Ref == "" {
		out.Ref = old.Ref
	}
	if out.LibraryID == "" {
		out.LibraryID = old.LibraryID
	}
	if out.Kind == "" {
		out.Kind = old.Kind
	}
	if out.NativeID == "" {
		out.NativeID = old.NativeID
	}
	if out.Title == "" {
		out.Title = old.Title
	}
	if out.Artist == "" {
		out.Artist = old.Artist
	}
	if out.Album == "" {
		out.Album = old.Album
	}
	if out.DurationMs <= 0 {
		out.DurationMs = old.DurationMs
	}
	if out.CoverID == "" {
		out.CoverID = old.CoverID
	}
	if out.ThumbnailURL == "" {
		out.ThumbnailURL = old.ThumbnailURL
	}
	if out.MediaKind == "" {
		out.MediaKind = old.MediaKind
	}
	out.CachedAt = old.CachedAt

	return out
}

// Entries returns every cached entry with a known pair, newest download first.
// A nil store or an empty cache returns nil.
func (s *Store) Entries() []Entry {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	out := make([]Entry, 0, len(s.items))
	for _, elem := range s.items {
		ent := elem.Value.(*entry)
		if !ent.hasMeta || ent.meta.Ref == "" {
			continue
		}
		out = append(out, Entry{
			Key:  ent.key,
			Ext:  ent.ext,
			Size: ent.size,
			Meta: ent.meta,
		})
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Meta.CachedAt == out[j].Meta.CachedAt {
			return out[i].Key < out[j].Key
		}

		return out[i].Meta.CachedAt > out[j].Meta.CachedAt
	})

	return out
}

// Stats returns a snapshot of the store's count, size, budget, and directory.
func (s *Store) Stats() Stats {
	if s == nil {
		return Stats{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	return Stats{
		Count:          len(s.items),
		TotalBytes:     s.totalBytes,
		ProtectedBytes: s.protectedBytes,
		MaxBytes:       s.maxBytes,
		Dir:            s.dir,
	}
}

func (s *Store) evictLocked() {
	if s.maxBytes < 0 {
		return
	}
	for elem := s.order.Back(); elem != nil && s.totalBytes-s.protectedBytes > s.maxBytes; {
		prev := elem.Prev()
		ent := elem.Value.(*entry)
		if ent.meta.Protected || s.inUse[ent.key] > 0 {
			elem = prev
			continue
		}
		err := os.Remove(s.entryPath(ent))
		if err == nil || errors.Is(err, os.ErrNotExist) {
			s.removeElemLocked(elem)
			slog.Debug("trackcache: evicted", "id", ent.key, "bytes", ent.size, "totalBytes", s.totalBytes)
		}
		elem = prev
	}
}

func (s *Store) removeElemLocked(elem *list.Element) {
	ent := elem.Value.(*entry)
	s.order.Remove(elem)
	delete(s.items, ent.key)
	s.notifyLocked()
	_ = os.Remove(s.metaPath(ent.key))
	if ent.meta.Protected {
		s.protectedBytes -= ent.size
	}
	s.totalBytes -= ent.size
	if s.totalBytes < 0 {
		s.totalBytes = 0
	}
}

func (s *Store) releaseLocked(key string) {
	if n := s.inUse[key]; n <= 1 {
		delete(s.inUse, key)
	} else {
		s.inUse[key] = n - 1
	}
}

type trackedFile struct {
	*os.File
	store *Store
	key   string
	once  sync.Once
}

func (f *trackedFile) Close() error {
	var err error
	f.once.Do(func() {
		// Release the OS handle before unpinning so Windows permits eviction to
		// remove the file immediately if the cache is over budget.
		err = f.File.Close()
		f.store.mu.Lock()
		f.store.releaseLocked(f.key)
		if f.store.totalBytes > f.store.maxBytes {
			f.store.evictLocked()
		}
		f.store.mu.Unlock()
	})

	return err
}
