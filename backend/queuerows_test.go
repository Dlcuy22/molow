package backend

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dlcuy22/molo"
	"github.com/dlcuy22/molo/meta"
	"github.com/dlcuy22/molow/internal/trackcache"
	ytm "github.com/dlcuy22/ytm-go"
)

// A media-kind stub entry must not block the trackcache meta fill for the
// active queue row: the stub has no title, and lookup hits it forever.
func TestQueueRowsFillsMetaPastMediaKindStub(t *testing.T) {
	dir := t.TempDir()
	store, err := trackcache.Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	tmpAudio := filepath.Join(dir, "download.tmp")
	if err := os.WriteFile(tmpAudio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	committed, err := store.CommitFileExtMeta("vid123", ".webm", tmpAudio, &trackcache.Meta{
		Ref:      "ytm:lib1:vid123",
		NativeID: "vid123",
		Title:    "Song One",
		Artist:   "Artist One",
		Album:    "Album One",
		CoverID:  "cover1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !committed {
		t.Fatal("seed commit did not store the pair")
	}

	svc := &PlayerService{ytm: newYTMIndex(), tracks: store}
	svc.ytm.setMediaKind("ytm:lib1:vid123", "song")

	rows := svc.queueRows([]string{"ytm:lib1:vid123"}, 0)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if rows[0].Title != "Song One" || rows[0].Artist != "Artist One" || rows[0].Album != "Album One" || rows[0].CoverID != "cover1" {
		t.Fatalf("row = %+v, want meta filled from trackcache pair past the stub", rows[0])
	}
}

// Same stub on an upcoming row: adding a whole home shelf queues many refs
// at once, and rows past the active one must fill their meta too.
func TestQueueRowsFillsUpcomingRowPastMediaKindStub(t *testing.T) {
	dir := t.TempDir()
	store, err := trackcache.Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	seed := func(id, title string) {
		tmpAudio := filepath.Join(dir, id+".tmp")
		if err := os.WriteFile(tmpAudio, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		committed, err := store.CommitFileExtMeta(id, ".webm", tmpAudio, &trackcache.Meta{
			Ref:      "ytm:lib1:" + id,
			NativeID: id,
			Title:    title,
			Artist:   "Artist " + id,
			Album:    "Album " + id,
			CoverID:  "cover-" + id,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !committed {
			t.Fatalf("seed commit for %s did not store the pair", id)
		}
	}
	seed("vidA", "Song A")
	seed("vidB", "Song B")

	svc := &PlayerService{ytm: newYTMIndex(), tracks: store}
	svc.ytm.setMediaKind("ytm:lib1:vidB", "song")

	rows := svc.queueRows([]string{"ytm:lib1:vidA", "ytm:lib1:vidB"}, 0)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[1].Title != "Song B" || rows[1].Artist != "Artist vidB" || rows[1].Album != "Album vidB" || rows[1].CoverID != "cover-vidB" {
		t.Fatalf("upcoming row = %+v, want meta filled from trackcache pair past the stub", rows[1])
	}
}

// A ref known nowhere queues blank until a background song lookup fills the
// index, and the lookup runs once per ref.
func TestQueueRowsHydratesUnknownRef(t *testing.T) {
	var calls int32
	svc := &PlayerService{ytm: newYTMIndex(), ctx: context.Background()}
	svc.ytmProv = &ytmProvider{
		index: svc.ytm,
		loadSong: func(_ context.Context, id string) (*ytm.Song, error) {
			atomic.AddInt32(&calls, 1)
			return &ytm.Song{
				ID:         id,
				Name:       "Song X",
				Artists:    []ytm.Artist{{Name: "Sān-Z - Topic", ID: "UC1"}},
				DurationMs: 180000,
			}, nil
		},
	}

	rows := svc.queueRows([]string{"ytm:lib1:vidX"}, -1)
	if rows[0].Title != "" {
		t.Fatalf("first row = %+v, want blank before hydration lands", rows[0])
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		rows = svc.queueRows([]string{"ytm:lib1:vidX"}, -1)
		if rows[0].Title == "Song X" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("row never hydrated: %+v", rows[0])
		}
		time.Sleep(10 * time.Millisecond)
	}
	if rows[0].Artist != "Sān-Z" {
		t.Fatalf("hydrated row artist = %q, want %q", rows[0].Artist, "Sān-Z")
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("loadSong calls = %d, want 1", got)
	}
}

// Cleaning lives in snapshot assembly only: raw upstream names leave
// queueRows trimmed.
func TestQueueRowsTrimTopicArtist(t *testing.T) {
	svc := &PlayerService{ytm: newYTMIndex(), index: newTagIndex()}
	svc.index.finish(`C:\music\song.opus`, trackTags{Title: "Song", Artist: "Sān-Z - Topic"})

	rows := svc.queueRows([]string{`C:\music\song.opus`}, 0)
	if rows[0].Artist != "Sān-Z" {
		t.Fatalf("row artist = %q, want %q", rows[0].Artist, "Sān-Z")
	}
}

func TestSnapshotMetaTrimsTopicArtist(t *testing.T) {
	svc := &PlayerService{ytm: newYTMIndex(), index: newTagIndex()}
	snap := molo.Snapshot{
		Path:       "ytm:vid1",
		QueueIndex: -1,
		Meta:       meta.Meta{Tags: meta.Tags{Title: "Song", Artist: "Sān-Z - Topic"}},
	}

	_, artist, _, _ := svc.snapshotMeta(snap, nil)
	if artist != "Sān-Z" {
		t.Fatalf("snapshot artist = %q, want %q", artist, "Sān-Z")
	}
}
