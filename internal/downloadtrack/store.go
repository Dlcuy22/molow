// Package downloadtrack persists manually downloaded tracks in the user's
// Music/MoLow folder with metadata embedded directly inside each audio file,
// indexed in a small config-dir lookup file rather than sidecar JSON in Music.
package downloadtrack

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	appSubdir    = "MoLow"
	indexName    = "downloads.json"
	maxNameRunes = 120
)

// ErrInUse reports that a downloaded file cannot be removed or replaced while
// open for playback.
var ErrInUse = errors.New("track is in use")

// TrackMeta holds metadata and cover bytes embedded into downloaded audio files.
type TrackMeta struct {
	Title       string
	Artist      string
	Album       string
	AlbumArtist string
	Genre       string
	Year        int
	TrackNo     int
	DiscNo      int
	DurationMs  int64
	Cover       []byte
	CoverMIME   string
}

// Entry records one downloaded file's lookup key, remote ref, and path.
type Entry struct {
	Key          string `json:"key"`
	Ref          string `json:"ref"`
	LibraryID    string `json:"libraryId,omitempty"`
	Folder       string `json:"folder,omitempty"`
	Path         string `json:"path"`
	Size         int64  `json:"size"`
	DownloadedAt int64  `json:"downloadedAt"`
}

// Stats summarizes the downloaded track store count, byte total, and root folder.
type Stats struct {
	Count      int
	TotalBytes int64
	Dir        string
}

// Store tracks manually downloaded audio files on disk and pins active readers
// against deletion on Windows.
type Store struct {
	dir       string
	indexPath string

	mu         sync.Mutex
	items      map[string]Entry
	inUse      map[string]int
	totalBytes int64
	lastAt     int64

	now     func() time.Time
	changed chan struct{}
}

// DefaultDir returns the default download root (<OS Music>/MoLow), creating it.
func DefaultDir() (string, error) {
	base, err := defaultMusicDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, appSubdir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}

	return dir, nil
}

// DefaultIndexPath returns the persistent lookup index under UserConfigDir.
func DefaultIndexPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(base, "molow", indexName), nil
}

// Open loads the download index and prunes any entries whose audio file was
// removed outside the app.
func Open(dir, indexPath string) (*Store, error) {
	if dir == "" {
		var err error
		dir, err = DefaultDir()
		if err != nil {
			return nil, err
		}
	} else if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if indexPath == "" {
		var err error
		indexPath, err = DefaultIndexPath()
		if err != nil {
			return nil, err
		}
	}

	s := &Store{
		dir:       dir,
		indexPath: indexPath,
		items:     make(map[string]Entry),
		inUse:     make(map[string]int),
		now:       time.Now,
		changed:   make(chan struct{}, 1),
	}

	loaded, err := readIndex(indexPath)
	if err != nil {
		return nil, err
	}
	pruned := false
	for _, ent := range loaded {
		if ent.Key == "" {
			ent.Key = ent.Ref
		}
		if ent.Ref == "" {
			ent.Ref = ent.Key
		}
		ent.Folder = sanitizeFolder(ent.Folder)
		if ent.Key == "" || ent.Path == "" {
			pruned = true
			continue
		}
		info, err := os.Stat(ent.Path)
		if err != nil || info.IsDir() || info.Size() <= 0 {
			pruned = true
			continue
		}
		ent.Size = info.Size()
		if ent.DownloadedAt > s.lastAt {
			s.lastAt = ent.DownloadedAt
		}
		slot := slotKey(ent.Key, ent.Folder)
		if prev, exists := s.items[slot]; exists {
			s.totalBytes = max(0, s.totalBytes-prev.Size)
		}
		s.items[slot] = ent
		s.totalBytes += ent.Size
	}
	if pruned {
		_ = s.saveLocked()
	}

	return s, nil
}

// Dir returns the download root directory, or "" when s is nil.
func (s *Store) Dir() string {
	if s == nil {
		return ""
	}

	return s.dir
}

// Changes signals commits and removals so UI shelves can refresh.
func (s *Store) Changes() <-chan struct{} {
	if s == nil {
		return nil
	}

	return s.changed
}

// Has reports whether ref has a non-empty downloaded file currently on disk.
func (s *Store) Has(ref string) bool {
	_, ok := s.Entry(ref)
	return ok
}

// HasInFolder reports whether ref has a non-empty file currently on disk inside
// folder (or the root download directory when folder is empty).
func (s *Store) HasInFolder(ref, folder string) bool {
	_, ok := s.EntryInFolder(ref, folder)
	return ok
}

// Entry returns an active download record for ref after verifying disk presence,
// preferring the root single download before folder copies.
func (s *Store) Entry(ref string) (Entry, bool) {
	if s == nil || ref == "" {
		return Entry{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	_, ent, ok := s.bestEntryLocked(ref)
	return ent, ok
}

// EntryInFolder returns the active download record for ref in folder after
// verifying disk presence.
func (s *Store) EntryInFolder(ref, folder string) (Entry, bool) {
	if s == nil || ref == "" {
		return Entry{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.entryBySlotLocked(slotKey(ref, sanitizeFolder(folder)))
}

// Path returns an on-disk path for ref if present.
func (s *Store) Path(ref string) (string, bool) {
	ent, ok := s.Entry(ref)
	if !ok {
		return "", false
	}

	return ent.Path, true
}

// PathInFolder returns the on-disk path for ref inside folder if present.
func (s *Store) PathInFolder(ref, folder string) (string, bool) {
	ent, ok := s.EntryInFolder(ref, folder)
	if !ok {
		return "", false
	}

	return ent.Path, true
}

// Get opens a downloaded track copy for playback and pins it until Close.
func (s *Store) Get(ref string) (*TrackedFile, int64, bool) {
	if s == nil || ref == "" {
		return nil, 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	slot, ent, ok := s.bestEntryLocked(ref)
	if !ok {
		return nil, 0, false
	}
	f, err := os.Open(ent.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			delete(s.items, slot)
			s.totalBytes = max(0, s.totalBytes-ent.Size)
			_ = s.saveLocked()
			s.notifyLocked()
		}
		return nil, 0, false
	}
	info, err := f.Stat()
	if err != nil || info.Size() <= 0 {
		_ = f.Close()
		return nil, 0, false
	}
	s.inUse[slot]++

	return &TrackedFile{File: f, store: s, slot: slot}, info.Size(), true
}

func (s *Store) entryBySlotLocked(slot string) (Entry, bool) {
	ent, ok := s.items[slot]
	if !ok {
		return Entry{}, false
	}
	info, err := os.Stat(ent.Path)
	if err != nil || info.IsDir() || info.Size() <= 0 {
		delete(s.items, slot)
		s.totalBytes = max(0, s.totalBytes-ent.Size)
		_ = s.saveLocked()
		s.notifyLocked()
		return Entry{}, false
	}
	if info.Size() != ent.Size {
		s.totalBytes += info.Size() - ent.Size
		ent.Size = info.Size()
		s.items[slot] = ent
	}

	return ent, true
}

func (s *Store) bestEntryLocked(ref string) (string, Entry, bool) {
	var slots []string
	for slot, ent := range s.items {
		if ent.Key == ref {
			slots = append(slots, slot)
		}
	}
	if len(slots) == 0 {
		return "", Entry{}, false
	}

	var bestSlot string
	var bestEnt Entry
	pruned := false
	for _, slot := range slots {
		ent := s.items[slot]
		info, err := os.Stat(ent.Path)
		if err != nil || info.IsDir() || info.Size() <= 0 {
			delete(s.items, slot)
			s.totalBytes = max(0, s.totalBytes-ent.Size)
			pruned = true
			continue
		}
		if info.Size() != ent.Size {
			s.totalBytes += info.Size() - ent.Size
			ent.Size = info.Size()
			s.items[slot] = ent
		}
		if bestSlot == "" || betterDownloadEntry(ent, bestEnt) {
			bestSlot = slot
			bestEnt = ent
		}
	}
	if pruned {
		_ = s.saveLocked()
		s.notifyLocked()
	}
	if bestSlot == "" {
		return "", Entry{}, false
	}

	return bestSlot, bestEnt, true
}

func betterDownloadEntry(a, b Entry) bool {
	if (a.Folder == "") != (b.Folder == "") {
		return a.Folder == ""
	}
	if a.DownloadedAt != b.DownloadedAt {
		return a.DownloadedAt > b.DownloadedAt
	}

	return a.Folder < b.Folder
}

// Entries returns all downloaded tracks ordered newest download first.
func (s *Store) Entries() []Entry {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	keys := make([]string, 0, len(s.items))
	for ref := range s.items {
		keys = append(keys, ref)
	}
	out := make([]Entry, 0, len(keys))
	pruned := false
	for _, ref := range keys {
		ent := s.items[ref]
		info, err := os.Stat(ent.Path)
		if err != nil || info.IsDir() || info.Size() <= 0 {
			delete(s.items, ref)
			s.totalBytes = max(0, s.totalBytes-ent.Size)
			pruned = true
			continue
		}
		ent.Size = info.Size()
		s.items[ref] = ent
		out = append(out, ent)
	}
	if pruned {
		_ = s.saveLocked()
		s.notifyLocked()
	}
	s.mu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].DownloadedAt == out[j].DownloadedAt {
			if out[i].Ref == out[j].Ref {
				return out[i].Folder < out[j].Folder
			}
			return out[i].Ref < out[j].Ref
		}

		return out[i].DownloadedAt > out[j].DownloadedAt
	})

	return out
}

// Stats returns the downloaded file count, total bytes, and root directory.
func (s *Store) Stats() Stats {
	if s == nil {
		return Stats{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	return Stats{
		Count:      len(s.items),
		TotalBytes: s.totalBytes,
		Dir:        s.dir,
	}
}

// Commit places srcTmp at its named Music/MoLow location and records ref in the
// lookup index. Existing files for ref are replaced unless open for playback.
func (s *Store) Commit(key, ref, libraryID, folder, ext, srcTmp string, meta TrackMeta) (Entry, error) {
	if s == nil {
		return Entry{}, errors.New("downloadtrack: store unavailable")
	}
	if key == "" {
		key = ref
	}
	if ref == "" {
		ref = key
	}
	if key == "" {
		return Entry{}, errors.New("downloadtrack: missing ref")
	}
	info, err := os.Stat(srcTmp)
	if err != nil {
		return Entry{}, err
	}
	size := info.Size()
	if size <= 0 {
		return Entry{}, errors.New("downloadtrack: empty download file")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	cleanFolder := sanitizeFolder(folder)
	slot := slotKey(key, cleanFolder)
	if s.inUse[slot] > 0 {
		return Entry{}, ErrInUse
	}
	dst, err := s.targetPathLocked(slot, key, cleanFolder, ext, meta)
	if err != nil {
		return Entry{}, err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return Entry{}, err
	}

	prev, replacing := s.items[slot]
	if err := moveFile(srcTmp, dst); err != nil {
		return Entry{}, fmt.Errorf("downloadtrack: save %s: %w", filepath.Base(dst), err)
	}

	ent := Entry{
		Key:          key,
		Ref:          ref,
		LibraryID:    libraryID,
		Folder:       cleanFolder,
		Path:         dst,
		Size:         size,
		DownloadedAt: s.nextAtLocked(),
	}
	if replacing && prev.DownloadedAt > 0 {
		ent.DownloadedAt = prev.DownloadedAt
		s.totalBytes = max(0, s.totalBytes-prev.Size)
	}
	s.items[slot] = ent
	s.totalBytes += size
	if err := s.saveLocked(); err != nil {
		if replacing {
			s.items[slot] = prev
			s.totalBytes += prev.Size - size
		} else {
			delete(s.items, slot)
			s.totalBytes = max(0, s.totalBytes-size)
		}
		if !replacing || !strings.EqualFold(prev.Path, dst) {
			_ = os.Remove(dst)
		}
		return Entry{}, err
	}
	if replacing && !strings.EqualFold(prev.Path, dst) {
		_ = os.Remove(prev.Path)
		s.cleanupFolderLocked(prev.Folder, prev.Path)
	}
	s.notifyLocked()

	return ent, nil
}

// Remove deletes all downloaded audio files and index rows for ref unless open.
func (s *Store) Remove(ref string) error {
	if s == nil {
		return errors.New("downloadtrack: store unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var slots []string
	for slot, ent := range s.items {
		if ent.Key == ref {
			slots = append(slots, slot)
		}
	}
	if len(slots) == 0 {
		return nil
	}
	sort.Strings(slots)

	return s.removeSlotsLocked(slots)
}

// RemoveFromFolder deletes only the downloaded copy inside folder unless open.
func (s *Store) RemoveFromFolder(ref, folder string) error {
	if s == nil {
		return errors.New("downloadtrack: store unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	slot := slotKey(ref, sanitizeFolder(folder))
	if _, ok := s.items[slot]; !ok {
		return nil
	}

	return s.removeSlotsLocked([]string{slot})
}

func (s *Store) removeSlotsLocked(slots []string) error {
	for _, slot := range slots {
		if s.inUse[slot] > 0 {
			return ErrInUse
		}
	}
	for _, slot := range slots {
		ent := s.items[slot]
		if err := os.Remove(ent.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		delete(s.items, slot)
		s.totalBytes = max(0, s.totalBytes-ent.Size)
		s.cleanupFolderLocked(ent.Folder, ent.Path)
	}
	err := s.saveLocked()
	s.notifyLocked()

	return err
}

// RenameFolder moves downloaded files from oldFolder to newFolder when a
// playlist is renamed, updating the lookup index atomically per file.
func (s *Store) RenameFolder(libraryID, oldFolder, newFolder string) error {
	if s == nil {
		return nil
	}
	oldClean := sanitizeFolder(oldFolder)
	newClean := sanitizeFolder(newFolder)
	if oldClean == "" || newClean == "" || oldClean == newClean {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var slots []string
	for slot, ent := range s.items {
		if ent.Folder != oldClean {
			continue
		}
		if libraryID != "" && ent.LibraryID != "" && ent.LibraryID != libraryID {
			continue
		}
		slots = append(slots, slot)
	}
	if len(slots) == 0 {
		return nil
	}
	sort.Strings(slots)
	for _, slot := range slots {
		if s.inUse[slot] > 0 {
			return ErrInUse
		}
	}

	targetDir := filepath.Join(s.dir, newClean)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return err
	}

	var firstErr error
	moved := false
	for _, slot := range slots {
		ent := s.items[slot]
		oldPath := ent.Path
		newSlot := slotKey(ent.Key, newClean)
		ext := filepath.Ext(oldPath)
		stem := strings.TrimSuffix(filepath.Base(oldPath), ext)
		dst, derr := s.uniquePathLocked(newSlot, targetDir, stem, ext)
		if derr != nil {
			if firstErr == nil {
				firstErr = derr
			}
			continue
		}
		if err := moveFile(oldPath, dst); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		delete(s.items, slot)
		ent.Folder = newClean
		ent.Path = dst
		s.items[newSlot] = ent
		s.cleanupFolderLocked(oldClean, oldPath)
		moved = true
	}
	if moved {
		if serr := s.saveLocked(); serr != nil && firstErr == nil {
			firstErr = serr
		}
		s.notifyLocked()
	}

	return firstErr
}

func (s *Store) uniquePathLocked(slot, dir, base, ext string) (string, error) {
	cand := filepath.Join(dir, base+ext)
	if !s.pathConflictLocked(slot, cand) {
		return cand, nil
	}
	for n := 2; n < 1000; n++ {
		next := filepath.Join(dir, base+" ("+strconv.Itoa(n)+")"+ext)
		if !s.pathConflictLocked(slot, next) {
			return next, nil
		}
	}

	return "", errors.New("downloadtrack: exhausted duplicate filenames")
}

func (s *Store) targetPathLocked(slot, key, folder, ext string, meta TrackMeta) (string, error) {
	if ext == "" {
		ext = ".opus"
	} else if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	ext = strings.ToLower(ext)

	dir := s.dir
	if folder != "" {
		dir = filepath.Join(s.dir, folder)
	}
	base := trackBaseName(key, meta)
	return s.uniquePathLocked(slot, dir, base, ext)
}

func (s *Store) pathConflictLocked(slot, path string) bool {
	if prev, ok := s.items[slot]; ok && strings.EqualFold(prev.Path, path) {
		return false
	}
	for k, ent := range s.items {
		if k != slot && strings.EqualFold(ent.Path, path) {
			return true
		}
	}
	_, err := os.Stat(path)

	return err == nil
}

func (s *Store) cleanupFolderLocked(folder, filePath string) {
	if folder == "" {
		return
	}
	parent := filepath.Dir(filePath)
	if !strings.EqualFold(parent, filepath.Join(s.dir, folder)) {
		return
	}
	// os.Remove fails harmlessly when other files remain in the subfolder.
	_ = os.Remove(parent)
}

func (s *Store) nextAtLocked() int64 {
	now := s.now().UnixMilli()
	if now <= s.lastAt {
		now = s.lastAt + 1
	}
	s.lastAt = now

	return now
}

func (s *Store) notifyLocked() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

func (s *Store) saveLocked() error {
	list := make([]Entry, 0, len(s.items))
	for _, ent := range s.items {
		list = append(list, ent)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Key == list[j].Key {
			return list[i].Folder < list[j].Folder
		}
		return list[i].Key < list[j].Key
	})

	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.indexPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, indexName+".tmp*")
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

	return os.Rename(tmpName, s.indexPath)
}

func readIndex(path string) ([]Entry, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	var list []Entry
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("downloadtrack: read index: %w", err)
	}

	return list, nil
}

func slotKey(key, folder string) string {
	return key + "\x00" + folder
}

// TrackedFile holds an open downloaded file pinned against removal until Close.
type TrackedFile struct {
	*os.File
	store *Store
	slot  string
	once  sync.Once
}

// Close releases the underlying file handle and unpins the track.
func (f *TrackedFile) Close() error {
	var err error
	f.once.Do(func() {
		err = f.File.Close()
		f.store.mu.Lock()
		if n := f.store.inUse[f.slot]; n <= 1 {
			delete(f.store.inUse, f.slot)
		} else {
			f.store.inUse[f.slot] = n - 1
		}
		f.store.mu.Unlock()
	})

	return err
}

func trackBaseName(ref string, meta TrackMeta) string {
	title := strings.TrimSpace(meta.Title)
	artist := strings.TrimSpace(meta.Artist)
	switch {
	case artist != "" && title != "":
		return sanitizePart(artist+" - "+title, "track")
	case title != "":
		return sanitizePart(title, "track")
	default:
		return sanitizePart(ref, "track")
	}
}

func sanitizeFolder(folder string) string {
	if strings.TrimSpace(folder) == "" {
		return ""
	}

	return sanitizePart(folder, "Folder")
}

func sanitizePart(raw, fallback string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	prevSpace := false
	for _, r := range trimmed {
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		if r < 32 || unicode.IsControl(r) {
			continue
		}
		if unicode.IsSpace(r) {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		b.WriteRune(r)
	}
	out := strings.Trim(b.String(), " .")
	if out == "" || isReservedDevice(out) {
		return fallback
	}
	runes := []rune(out)
	if len(runes) > maxNameRunes {
		out = strings.TrimRight(string(runes[:maxNameRunes]), " .")
		if out == "" {
			return fallback
		}
	}

	return out
}

func isReservedDevice(name string) bool {
	switch strings.ToUpper(name) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	}

	return false
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Copy-and-remove covers cross-volume moves between AppData/Temp and Music.
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	out, err := os.CreateTemp(filepath.Dir(dst), ".molow-dl-*.tmp")
	if err != nil {
		_ = in.Close()
		return err
	}
	tmp := out.Name()
	_, copyErr := io.Copy(out, in)
	closeInErr := in.Close()
	closeOutErr := out.Close()
	if copyErr != nil || closeInErr != nil || closeOutErr != nil {
		_ = os.Remove(tmp)
		if copyErr != nil {
			return copyErr
		}
		if closeOutErr != nil {
			return closeOutErr
		}
		return closeInErr
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Remove(src)

	return nil
}
