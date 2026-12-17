package sqlite

import "testing"

func TestRecordPlayAndHistoryPage(t *testing.T) {
	s := newTestStore(t)
	seed(t, s)

	track, ok, err := s.TrackByRef("/music/a/01.flac")
	if err != nil || !ok {
		t.Fatalf("resolve: %v %v", err, ok)
	}
	if _, err := s.RecordPlay(PlayEvent{
		LibraryID: "local:test", Ref: track.Ref, Title: track.Title,
		Artist: track.Artist, Album: track.Album, CoverID: track.CoverID,
		DurationMs: track.DurationMs, StartedAt: 1000, PlayedMs: 60_000,
		Completed: true, Origin: "local",
	}); err != nil {
		t.Fatalf("record: %v", err)
	}
	if _, err := s.RecordPlay(PlayEvent{
		LibraryID: "local:test", Ref: "/music/a/02.flac", Title: "Second",
		Artist: "Artist", StartedAt: 2000, PlayedMs: 30_000, Origin: "local",
	}); err != nil {
		t.Fatalf("record: %v", err)
	}

	page, total, err := s.HistoryPage("local:test", 10, 0)
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if total != 2 || len(page) != 2 {
		t.Fatalf("page = %d of %d, want 2 of 2", len(page), total)
	}
	if page[0].Title != "Second" || page[1].Title != "First" {
		t.Fatalf("order = %q, %q, want newest first", page[0].Title, page[1].Title)
	}
	if !page[1].Completed || page[1].PlayedMs != 60_000 {
		t.Fatalf("snapshot = %+v, want completed 60s play", page[1])
	}

	page, total, err = s.HistoryPage("", 1, 1)
	if err != nil || total != 2 || len(page) != 1 || page[0].Title != "First" {
		t.Fatalf("offset page = %+v total %d err %v, want First of 2", page, total, err)
	}
}

func TestHistorySurvivesTrackDelete(t *testing.T) {
	s := newTestStore(t)
	seed(t, s)

	track, ok, err := s.TrackByRef("/music/a/01.flac")
	if err != nil || !ok {
		t.Fatalf("resolve: %v %v", err, ok)
	}
	// The store has no public track delete; remove the row directly the way a
	// resync prune would.
	var trackID int64
	if err := s.db.QueryRow(`SELECT id FROM track WHERE title = 'First'`).Scan(&trackID); err != nil {
		t.Fatalf("resolve track id: %v", err)
	}
	id, err := s.RecordPlay(PlayEvent{
		TrackID: trackID, LibraryID: "local:test", Ref: track.Ref, Title: "First",
		Artist: "Artist", StartedAt: 1000, PlayedMs: 10_000,
	})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if _, err := s.db.Exec(`DELETE FROM track WHERE id = ?`, trackID); err != nil {
		t.Fatalf("delete track: %v", err)
	}
	page, total, err := s.HistoryPage("local:test", 10, 0)
	if err != nil || total != 1 || len(page) != 1 || page[0].ID != id || page[0].Title != "First" || page[0].TrackID != 0 {
		t.Fatalf("page after delete = %+v total %d err %v, want the snapshot row unlinked", page, total, err)
	}
}

func TestUpsertRemoteHistoryInsertsUpdatesAndSkipsLocal(t *testing.T) {
	s := newTestStore(t)
	seed(t, s)

	if _, err := s.RecordPlay(PlayEvent{
		LibraryID: "ytm:acc", Ref: "ytm:local1", Title: "Local",
		StartedAt: 5000, PlayedMs: 9000, Origin: "local", RemoteToken: "local-tok",
	}); err != nil {
		t.Fatalf("record local: %v", err)
	}

	incoming := []PlayEvent{
		{
			LibraryID: "ytm:acc", Ref: "ytm:vid1", Title: "Remote One",
			Artist: "Artist", StartedAt: 86400, Origin: "ytm",
			RemoteToken: "tok1", RemoteLabel: "Today", RemoteOrder: 0,
			RemoteAccountKey: "acc", DayStartUnix: 86400, DayEndUnix: 172800,
		},
		{
			LibraryID: "ytm:acc", Ref: "ytm:vid1", Title: "Remote One Again",
			Artist: "Artist", StartedAt: 86400, Origin: "ytm",
			RemoteToken: "tok2", RemoteLabel: "Today", RemoteOrder: -1,
			RemoteAccountKey: "acc", DayStartUnix: 86400, DayEndUnix: 172800,
		},
		{
			LibraryID: "ytm:acc", Ref: "ytm:local1", Title: "Local",
			StartedAt: 86400, Origin: "ytm", RemoteToken: "local-tok",
			RemoteLabel: "Today", RemoteOrder: 0, RemoteAccountKey: "acc",
			DayStartUnix: 86400, DayEndUnix: 172800,
		},
	}
	changed, err := s.UpsertRemoteHistory(incoming)
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if changed != 2 {
		t.Fatalf("changed = %d, want 2 inserts (local match skipped)", changed)
	}

	// Same page again: token matches are unchanged, so nothing writes.
	changed, err = s.UpsertRemoteHistory(incoming)
	if err != nil || changed != 0 {
		t.Fatalf("re-upsert changed = %d err %v, want 0", changed, err)
	}

	// A token-less repeat lands on the same-day row at its position instead
	// of inserting a second copy.
	changed, err = s.UpsertRemoteHistory([]PlayEvent{{
		LibraryID: "ytm:acc", Ref: "ytm:vid1", Title: "Remote One Again",
		Artist: "Artist", StartedAt: 86400, Origin: "ytm",
		RemoteLabel: "Today", RemoteOrder: -1, RemoteAccountKey: "acc",
		DayStartUnix: 86400, DayEndUnix: 172800,
	}})
	if err != nil || changed != 1 {
		t.Fatalf("day rematch changed = %d err %v, want 1 update", changed, err)
	}

	page, total, err := s.HistoryPage("ytm:acc", 10, 0)
	if err != nil || total != 3 {
		t.Fatalf("total = %d err %v, want 3 rows", total, err)
	}
	titles := []string{page[0].Title, page[1].Title, page[2].Title}
	// Bucket rows (86400) sort ahead of the local row (5000); within the
	// bucket, order 0 precedes -1.
	want := []string{"Remote One", "Remote One Again", "Local"}
	for i := range want {
		if titles[i] != want[i] {
			t.Fatalf("order = %v, want %v", titles, want)
		}
	}
	if page[2].PlayedMs != 9000 || page[2].Origin != "local" {
		t.Fatalf("local row rewritten by sync: %+v", page[2])
	}

	tokenSet := map[string]bool{}
	for _, ev := range page {
		tokenSet[ev.RemoteToken] = true
	}
	if len(tokenSet) != 3 || !tokenSet["tok1"] || !tokenSet["tok2"] || !tokenSet["local-tok"] {
		t.Fatalf("tokens = %v, want tok1, tok2, and local-tok", tokenSet)
	}
	if err := s.DeleteHistory([]int64{page[0].ID}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, total, err := s.HistoryPage("ytm:acc", 10, 0); err != nil || total != 2 {
		t.Fatalf("total after delete = %d err %v, want 2", total, err)
	}
}
