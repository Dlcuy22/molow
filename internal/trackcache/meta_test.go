package trackcache

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeTmpFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestCommitWritesPairAndEntriesSortNewestFirst(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }

	first := writeTmpFile(t, dir, "a.tmp1", []byte("aaaa"))
	if ok, err := s.CommitFileExtMeta("vidA", ".webm", first, &Meta{
		Ref:        "ytm:lib1:vidA",
		LibraryID:  "lib1",
		Kind:       "ytm",
		NativeID:   "vidA",
		Title:      "First",
		Artist:     "Artist",
		DurationMs: 210000,
	}); err != nil || !ok {
		t.Fatalf("commit A = (%v, %v)", ok, err)
	}

	clock = clock.Add(5 * time.Minute)
	second := writeTmpFile(t, dir, "b.tmp2", []byte("bbbb"))
	if ok, err := s.CommitFileExtMeta("vidB", ".webm", second, &Meta{
		Ref:       "ytm:lib1:vidB",
		LibraryID: "lib1",
		Kind:      "ytm",
		NativeID:  "vidB",
		Title:     "Second",
	}); err != nil || !ok {
		t.Fatalf("commit B = (%v, %v)", ok, err)
	}

	entries := s.Entries()
	if len(entries) != 2 {
		t.Fatalf("Entries() = %d rows, want 2", len(entries))
	}
	if entries[0].Key != "vidB" || entries[1].Key != "vidA" {
		t.Fatalf("Entries() order = %q, %q, want newest first", entries[0].Key, entries[1].Key)
	}
	if entries[1].Meta.Title != "First" || entries[1].Size != 4 {
		t.Fatalf("entry A = %+v", entries[1])
	}

	got, ok := s.Meta("vidA")
	if !ok || got.Ref != "ytm:lib1:vidA" || got.DurationMs != 210000 {
		t.Fatalf("Meta(vidA) = (%+v, %v)", got, ok)
	}
	if _, err := os.Stat(filepath.Join(dir, metaSubdir, "vidA.json")); err != nil {
		t.Fatalf("pair file missing: %v", err)
	}
}

func TestSameMillisecondCommitsStillOrderByDownload(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	// A frozen clock forces both commits into one millisecond, which is what a
	// fast machine does to two small test files.
	fixed := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }

	first := writeTmpFile(t, dir, "a.tmp1", []byte("aaaa"))
	if ok, err := s.CommitFileExtMeta("vidA", ".webm", first, &Meta{Ref: "ytm:vidA"}); err != nil || !ok {
		t.Fatalf("commit A = (%v, %v)", ok, err)
	}
	second := writeTmpFile(t, dir, "b.tmp2", []byte("bbbb"))
	if ok, err := s.CommitFileExtMeta("vidB", ".webm", second, &Meta{Ref: "ytm:vidB"}); err != nil || !ok {
		t.Fatalf("commit B = (%v, %v)", ok, err)
	}

	entries := s.Entries()
	if len(entries) != 2 || entries[0].Key != "vidB" || entries[1].Key != "vidA" {
		t.Fatalf("Entries() = %v, want the later download first", entries)
	}
	if entries[0].Meta.CachedAt <= entries[1].Meta.CachedAt {
		t.Fatalf("CachedAt values = %d, %d, want strictly increasing",
			entries[1].Meta.CachedAt, entries[0].Meta.CachedAt)
	}
}

func TestPutMetaKeepsDownloadTimeAndRewrites(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }

	tmp := writeTmpFile(t, dir, "a.tmp1", []byte("aaaa"))
	if ok, err := s.CommitFileExtMeta("vidA", ".webm", tmp, &Meta{Ref: "ytm:vidA", Title: "Old"}); err != nil || !ok {
		t.Fatalf("commit = (%v, %v)", ok, err)
	}
	before, _ := s.Meta("vidA")

	clock = clock.Add(time.Hour)
	if err := s.PutMeta("vidA", Meta{Ref: "ytm:vidA", Title: "New", CoverID: "cover1"}); err != nil {
		t.Fatalf("PutMeta: %v", err)
	}

	got, ok := s.Meta("vidA")
	if !ok || got.Title != "New" || got.CoverID != "cover1" {
		t.Fatalf("Meta after PutMeta = (%+v, %v)", got, ok)
	}
	if got.CachedAt != before.CachedAt {
		t.Fatalf("PutMeta changed CachedAt from %d to %d", before.CachedAt, got.CachedAt)
	}

	// The pair on disk must survive a reopen.
	reopened, err := Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	disk, ok := reopened.Meta("vidA")
	if !ok || disk.Title != "New" || disk.CoverID != "cover1" {
		t.Fatalf("reopened Meta = (%+v, %v)", disk, ok)
	}
	if len(reopened.Entries()) != 1 {
		t.Fatalf("reopened Entries() = %d rows, want 1", len(reopened.Entries()))
	}
}

func TestPutMetaNeverBlanksKnownFields(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	tmp := writeTmpFile(t, dir, "a.tmp1", []byte("aaaa"))
	if ok, err := s.CommitFileExtMeta("vidA", ".webm", tmp, &Meta{
		Ref:      "ytm:libA:vidA",
		Title:    "Song",
		Artist:   "Artist",
		CoverID:  "coverA",
		NativeID: "vidA",
	}); err != nil || !ok {
		t.Fatalf("commit = (%v, %v)", ok, err)
	}

	// A hit that knows nothing but the ref must not wipe the stored fields.
	if err := s.PutMeta("vidA", Meta{Ref: "ytm:libA:vidA"}); err != nil {
		t.Fatal(err)
	}
	got, ok := s.Meta("vidA")
	if !ok || got.Title != "Song" || got.Artist != "Artist" || got.CoverID != "coverA" {
		t.Fatalf("Meta after blank refresh = (%+v, %v)", got, ok)
	}

	// A real value still replaces the old one.
	if err := s.PutMeta("vidA", Meta{Ref: "ytm:libA:vidA", Album: "Album"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Meta("vidA"); got.Album != "Album" || got.Title != "Song" {
		t.Fatalf("Meta after album refresh = %+v", got)
	}
}

func TestEvictionAndClearDropPairs(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, 8)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }

	first := writeTmpFile(t, dir, "a.tmp1", []byte("aaaa"))
	if ok, err := s.CommitFileExtMeta("vidA", ".webm", first, &Meta{Ref: "ytm:vidA"}); err != nil || !ok {
		t.Fatalf("commit A = (%v, %v)", ok, err)
	}
	clock = clock.Add(time.Minute)
	second := writeTmpFile(t, dir, "b.tmp2", []byte("bbbb"))
	if ok, err := s.CommitFileExtMeta("vidB", ".webm", second, &Meta{Ref: "ytm:vidB"}); err != nil || !ok {
		t.Fatalf("commit B = (%v, %v)", ok, err)
	}

	// The third commit exceeds the budget and evicts the oldest.
	clock = clock.Add(time.Minute)
	third := writeTmpFile(t, dir, "c.tmp3", []byte("cccc"))
	if ok, err := s.CommitFileExtMeta("vidC", ".webm", third, &Meta{Ref: "ytm:vidC"}); err != nil || !ok {
		t.Fatalf("commit C = (%v, %v)", ok, err)
	}
	if s.Has("vidA") {
		t.Fatal("vidA should have been evicted")
	}
	if _, err := os.Stat(filepath.Join(dir, metaSubdir, "vidA.json")); !os.IsNotExist(err) {
		t.Fatal("evicted entry left its pair behind")
	}

	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"vidB", "vidC"} {
		if _, err := os.Stat(filepath.Join(dir, metaSubdir, key+".json")); !os.IsNotExist(err) {
			t.Fatalf("Clear left pair %q behind", key)
		}
	}
	if len(s.Entries()) != 0 {
		t.Fatalf("Entries() after Clear = %d rows, want 0", len(s.Entries()))
	}
}

func TestOpenDropsOrphanPair(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, metaSubdir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeMetaFile(filepath.Join(dir, metaSubdir, "gone.json"), Meta{Ref: "ytm:gone"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, 1<<20); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, metaSubdir, "gone.json")); !os.IsNotExist(err) {
		t.Fatal("orphan pair was not removed on Open")
	}
}
