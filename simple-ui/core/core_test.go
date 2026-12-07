package core

import (
	"encoding/json"
	"image"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type stubHost struct {
	invalidations int
	captures      int
	releases      int
	pointerCursor bool
	closed        bool
}

func (s *stubHost) Invalidate()               { s.invalidations++ }
func (s *stubHost) SetCapture()               { s.captures++ }
func (s *stubHost) ReleaseCapture()           { s.releases++ }
func (s *stubHost) SetPointerCursor(ptr bool) { s.pointerCursor = ptr }
func (s *stubHost) Close()                    { s.closed = true }

func TestFormatDuration(t *testing.T) {
	cases := []struct {
		ms   int64
		want string
	}{
		{-100, "0:00"},
		{0, "0:00"},
		{999, "0:00"},
		{1000, "0:01"},
		{65000, "1:05"},
		{600000, "10:00"},
	}
	for _, tc := range cases {
		if got := FormatDuration(tc.ms); got != tc.want {
			t.Fatalf("FormatDuration(%d) = %q, want %q", tc.ms, got, tc.want)
		}
	}
}

func TestNextRepeatMode(t *testing.T) {
	if got := NextRepeatMode("off"); got != "all" {
		t.Fatalf("off -> %q", got)
	}
	if got := NextRepeatMode(""); got != "all" {
		t.Fatalf("empty -> %q", got)
	}
	if got := NextRepeatMode("all"); got != "one" {
		t.Fatalf("all -> %q", got)
	}
	if got := NextRepeatMode("one"); got != "off" {
		t.Fatalf("one -> %q", got)
	}
}

func TestLayoutAndHitTesting(t *testing.T) {
	lay := ComputeLayout(360, 580, 1.0, TabPlayer, 4, 0)
	if lay.CoverRect.W() <= 0 || lay.CoverRect.W() != lay.CoverRect.H() {
		t.Fatalf("expected non-empty square cover rect, got %+v", lay.CoverRect)
	}
	if lay.CoverRect.B >= lay.TitleRect.T {
		t.Fatalf("cover overlaps title: cover=%+v title=%+v", lay.CoverRect, lay.TitleRect)
	}
	if lay.SeekBarRect.B >= lay.PlayRect.T {
		t.Fatalf("seekbar overlaps transport: seek=%+v play=%+v", lay.SeekBarRect, lay.PlayRect)
	}

	cx := (lay.PlayRect.L + lay.PlayRect.R) / 2
	cy := (lay.PlayRect.T + lay.PlayRect.B) / 2
	if ht := HitTest(lay, TabPlayer, 4, 0, cx, cy); ht.Kind != HitPlay {
		t.Fatalf("expected HitPlay at center of play button, got %+v", ht)
	}
	if lay.MainUIRect.W() <= 0 || lay.QueueTab.R > lay.MainUIRect.L {
		t.Fatalf("expected Main UI tab beside Queue tab, got queue=%+v main=%+v", lay.QueueTab, lay.MainUIRect)
	}
	mx := (lay.MainUIRect.L + lay.MainUIRect.R) / 2
	my := (lay.MainUIRect.T + lay.MainUIRect.B) / 2
	if ht := HitTest(lay, TabPlayer, 4, 0, mx, my); ht.Kind != HitMainUI {
		t.Fatalf("expected HitMainUI at center of Main UI tab, got %+v", ht)
	}

	qLay := ComputeLayout(360, 580, 1.0, TabQueue, 20, 48)
	if qLay.MaxScroll <= 0 {
		t.Fatalf("expected scrollable queue, got MaxScroll=%d", qLay.MaxScroll)
	}
	rowX := qLay.QueueViewport.L + 20
	rowY := qLay.QueueViewport.T + 10
	if ht := HitTest(qLay, TabQueue, 20, 48, rowX, rowY); ht.Kind != HitQueueRow || ht.QueueIdx != 1 {
		t.Fatalf("expected HitQueueRow index 1 when scrolled 48px, got %+v", ht)
	}
}

func TestCenterSquareCrop(t *testing.T) {
	cases := []struct {
		name string
		in   image.Rectangle
		want image.Rectangle
	}{
		{"wide", image.Rect(0, 0, 480, 360), image.Rect(60, 0, 420, 360)},
		{"tall", image.Rect(0, 0, 300, 500), image.Rect(0, 100, 300, 400)},
		{"square", image.Rect(0, 0, 384, 384), image.Rect(0, 0, 384, 384)},
		{"offset", image.Rect(10, 20, 170, 100), image.Rect(50, 20, 130, 100)},
		{"empty", image.Rect(0, 0, 0, 100), image.Rectangle{}},
	}
	for _, tc := range cases {
		if got := CenterSquareCrop(tc.in); got != tc.want {
			t.Fatalf("%s: CenterSquareCrop(%v) = %v, want %v", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestSliderOverridesOptimisticAndReconcile(t *testing.T) {
	t0 := time.Unix(1000, 0)
	var ov SliderOverrides

	ov.SetSeek("/a.flac", 10000, 90000, t0)
	if pos, _ := ov.Resolve(Snapshot{Path: "/a.flac", Position: 10250}, t0.Add(50*time.Millisecond)); pos != 90000 {
		t.Fatalf("stale tick snapped seek back to %d, want 90000", pos)
	}
	if pos, _ := ov.Resolve(Snapshot{Path: "/a.flac", Position: 90120}, t0.Add(120*time.Millisecond)); pos != 90120 || ov.HasSeek() {
		t.Fatalf("confirmed seek should clear override, got pos=%d HasSeek=%v", pos, ov.HasSeek())
	}

	ov.SetSeek("/a.flac", 10000, 60000, t0)
	if pos, _ := ov.Resolve(Snapshot{Path: "/b.flac", Position: 0}, t0.Add(20*time.Millisecond)); pos != 0 || ov.HasSeek() {
		t.Fatalf("track change should clear seek override, got pos=%d HasSeek=%v", pos, ov.HasSeek())
	}
	ov.SetSeek("/b.flac", 0, 45000, t0)
	if pos, _ := ov.Resolve(Snapshot{Path: "/b.flac", Position: 500}, t0.Add(SeekOverrideTTL)); pos != 500 || ov.HasSeek() {
		t.Fatalf("expired seek override should fall back to server pos, got pos=%d HasSeek=%v", pos, ov.HasSeek())
	}

	ov.SetVolume(0.20, t0)
	if _, vol := ov.Resolve(Snapshot{Volume: 0.50}, t0.Add(20*time.Millisecond)); math.Abs(vol-0.20) > 1e-6 {
		t.Fatalf("stale volume snapped back to %v, want 0.20", vol)
	}
	if _, vol := ov.Resolve(Snapshot{Volume: 0.38}, t0.Add(40*time.Millisecond)); math.Abs(vol-0.20) > 1e-6 {
		t.Fatalf("intermediate drag update snapped volume to %v, want 0.20", vol)
	}
	if _, vol := ov.Resolve(Snapshot{Volume: 0.20}, t0.Add(80*time.Millisecond)); math.Abs(vol-0.20) > 1e-6 || ov.HasVolume() {
		t.Fatalf("confirmed volume should clear override, got vol=%v HasVolume=%v", vol, ov.HasVolume())
	}
	ov.SetVolume(0.75, t0)
	if _, vol := ov.Resolve(Snapshot{Volume: 0.60}, t0.Add(VolOverrideTTL)); math.Abs(vol-0.60) > 1e-6 || ov.HasVolume() {
		t.Fatalf("expired volume override should fall back to server volume, got vol=%v HasVolume=%v", vol, ov.HasVolume())
	}
}

func TestControllerOptimisticDragAndKeys(t *testing.T) {
	t0 := time.Unix(2000, 0)
	host := &stubHost{}
	ctrl := NewController(nil, host, "MoLow")
	ctrl.ApplySnapshot(Snapshot{
		State:    "playing",
		Path:     "/track.flac",
		Duration: 100000,
		Position: 10000,
		Volume:   0.50,
		Queue:    []QueueRow{{Index: 0, Path: "/track.flac"}},
	}, t0)

	vs := ctrl.ViewState(360, 580, 1.0, t0)
	seekMidX := (vs.Layout.SeekBarRect.L + vs.Layout.SeekBarRect.R) / 2
	seekMidY := (vs.Layout.SeekBarRect.T + vs.Layout.SeekBarRect.B) / 2

	ctrl.HandleMouseDown(360, 580, 1.0, seekMidX, seekMidY, t0)
	if host.captures != 1 {
		t.Fatalf("expected SetCapture on seek press, got %d", host.captures)
	}
	ctrl.HandleMouseUp(seekMidX, seekMidY, t0.Add(20*time.Millisecond))
	if host.releases != 1 {
		t.Fatalf("expected ReleaseCapture on seek release, got %d", host.releases)
	}

	ctrl.ApplySnapshot(Snapshot{
		State:    "playing",
		Path:     "/track.flac",
		Duration: 100000,
		Position: 10250,
		Volume:   0.50,
		Queue:    []QueueRow{{Index: 0, Path: "/track.flac"}},
	}, t0.Add(50*time.Millisecond))
	afterSeek := ctrl.ViewState(360, 580, 1.0, t0.Add(50*time.Millisecond))
	if afterSeek.DisplayPos < 45000 || afterSeek.DisplayPos > 55000 {
		t.Fatalf("expected optimistic seek near 50000ms, got %d", afterSeek.DisplayPos)
	}

	ctrl.HandleKey(KeyVolumeUp, t0.Add(60*time.Millisecond))
	afterVol := ctrl.ViewState(360, 580, 1.0, t0.Add(70*time.Millisecond))
	if math.Abs(afterVol.VolFrac-0.55) > 1e-6 {
		t.Fatalf("expected optimistic volume 0.55 after KeyVolumeUp, got %v", afterVol.VolFrac)
	}
}

func TestShortcutMappingAndDispatch(t *testing.T) {
	cases := []struct {
		r    rune
		want Key
		ok   bool
	}{
		{' ', KeyTogglePause, true},
		{'>', KeyNext, true},
		{'.', KeyNext, true},
		{'n', KeyNext, true},
		{'N', KeyNext, true},
		{'<', KeyPrev, true},
		{',', KeyPrev, true},
		{'l', KeyRepeat, true},
		{'L', KeyRepeat, true},
		{'s', KeyShuffle, true},
		{'S', KeyShuffle, true},
		{'x', 0, false},
	}
	for _, tc := range cases {
		got, ok := MatchCharShortcut(tc.r)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("MatchCharShortcut(%q) = (%v, %v), want (%v, %v)", tc.r, got, ok, tc.want, tc.ok)
		}
	}

	gotCh := make(chan ControlRequest, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req ControlRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
			gotCh <- req
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	t0 := time.Unix(3000, 0)
	client := NewBackendClient(srv.URL, "secret")
	ctrl := NewController(client, &stubHost{}, "MoLow")
	ctrl.ApplySnapshot(Snapshot{
		State:    "playing",
		Path:     "/a.flac",
		Repeat:   "off",
		Shuffled: false,
		Queue:    []QueueRow{{Index: 0, Path: "/a.flac"}},
	}, t0)

	steps := []struct {
		key  Key
		want ControlRequest
	}{
		{KeyNext, ControlRequest{Action: "next"}},
		{KeyPrev, ControlRequest{Action: "prev"}},
		{KeyRepeat, ControlRequest{Action: "set-repeat", Repeat: "all"}},
		{KeyShuffle, ControlRequest{Action: "set-shuffle", Shuffled: true}},
	}
	for i, s := range steps {
		ctrl.HandleKey(s.key, t0)
		select {
		case got := <-gotCh:
			if got.Action != s.want.Action || got.Repeat != s.want.Repeat || got.Shuffled != s.want.Shuffled {
				t.Fatalf("step %d: got %+v, want %+v", i, got, s.want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("step %d: timed out waiting for %+v", i, s.want)
		}
	}
}
