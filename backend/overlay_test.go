package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"

	"github.com/dlcuy22/molow/internal/artwork"
	"github.com/dlcuy22/molow/internal/overlay"
)

func TestOverlayModelTracksAndNextRow(t *testing.T) {
	snap := Snapshot{
		State:    "playing",
		Path:     "/song.flac",
		Title:    "Song",
		Artist:   "Band",
		CoverID:  "cover-a",
		QueueIdx: 1,
		Queue: []QueueRow{
			{Index: 0, Title: "Prev", Artist: "A", Path: "/prev.flac"},
			{Index: 1, Title: "Song", Artist: "Band", Path: "/song.flac"},
			{Index: 2, Title: "Next", Artist: "B", Path: "/next.flac"},
		},
	}
	svc := &PlayerService{appSettings: AppSettings{General: GeneralSettings{OverlayOpacity: 40}}}
	m, curPath, nextPath := svc.overlayModel(snap)
	if !m.Playing || !m.HasContent() {
		t.Fatalf("model = %+v", m)
	}
	if m.Opacity != 40 {
		t.Fatalf("opacity = %d, want 40", m.Opacity)
	}
	if overlayTracksEqual(m, overlay.Model{Current: m.Current, Next: m.Next, HasNext: m.HasNext, Playing: m.Playing}) {
		t.Fatal("models with different opacity compared equal")
	}
	if m.Current != (overlay.Track{Title: "Song", Artist: "Band", CoverID: "cover-a"}) {
		t.Fatalf("current = %+v", m.Current)
	}
	if !m.HasNext || m.Next != (overlay.Track{Title: "Next", Artist: "B", CoverID: ""}) {
		t.Fatalf("next = %+v hasNext=%v", m.Next, m.HasNext)
	}
	if curPath != "/song.flac" || nextPath != "/next.flac" {
		t.Fatalf("paths = %q, %q", curPath, nextPath)
	}
}

func TestOverlayModelRepeatModes(t *testing.T) {
	base := Snapshot{
		State:    "paused",
		Title:    "Song",
		Artist:   "Band",
		QueueIdx: 1,
		Queue: []QueueRow{
			{Title: "First", Artist: "A", Path: "/first.flac"},
			{Title: "Second", Artist: "B", Path: "/second.flac"},
		},
	}

	off := base
	off.Repeat = "off"
	m, _, nextPath := (&PlayerService{}).overlayModel(off)
	if m.HasNext {
		t.Fatalf("repeat off at end has next row: %+v", m.Next)
	}
	if nextPath != "" {
		t.Fatalf("nextPath = %q, want empty", nextPath)
	}
	if m.Playing {
		t.Fatal("paused snapshot reported playing")
	}

	all := base
	all.Repeat = "all"
	m, _, _ = (&PlayerService{}).overlayModel(all)
	if !m.HasNext || m.Next.Title != "First" {
		t.Fatalf("repeat all next = %+v hasNext=%v, want wrapped First", m.Next, m.HasNext)
	}

	one := base
	one.Repeat = "one"
	m, _, _ = (&PlayerService{}).overlayModel(one)
	if !m.HasNext || m.Next.Title != "Second" {
		t.Fatalf("repeat one next = %+v hasNext=%v, want current Second", m.Next, m.HasNext)
	}

	empty := base
	empty.Queue = nil
	empty.QueueIdx = 0
	m, _, _ = (&PlayerService{}).overlayModel(empty)
	if m.HasNext {
		t.Fatalf("empty queue has next row: %+v", m.Next)
	}

	upNext := base
	upNext.Repeat = "off"
	upNext.UpNext = []QueueRow{{Title: "AutoNext", Artist: "C", Path: "ytm:auto1", CoverID: "ytm-abc"}}
	m, _, nextPath = (&PlayerService{}).overlayModel(upNext)
	if !m.HasNext || m.Next.Title != "AutoNext" || m.Next.CoverID != "ytm-abc" || nextPath != "ytm:auto1" {
		t.Fatalf("repeat off with UpNext = (%+v, hasNext=%v, nextPath=%q)", m.Next, m.HasNext, nextPath)
	}

	disabled := upNext
	disabled.AutoMixDisabled = true
	m, _, _ = (&PlayerService{}).overlayModel(disabled)
	if m.HasNext {
		t.Fatalf("disabled AutoMix should not preview UpNext: %+v", m.Next)
	}
}

func TestOverlayModelFallsBackToQueueName(t *testing.T) {
	snap := Snapshot{
		State:    "playing",
		Title:    "Song",
		QueueIdx: 0,
		Queue: []QueueRow{
			{Title: "Song"},
			{Name: "next-file.flac", Artist: "Artist"},
		},
	}
	m, _, _ := (&PlayerService{}).overlayModel(snap)
	if !m.HasNext || m.Next.Title != "next-file.flac" || m.Next.Artist != "Artist" {
		t.Fatalf("next = %+v hasNext=%v", m.Next, m.HasNext)
	}
}

func TestOverlayBandsMatchesQueueCoverBarsBuckets(t *testing.T) {
	// 12 inputs, usable = 9: the top three bands are ignored, each bucket
	// blends average and peak (0.6 avg + 0.4 peak) with a 0.18 floor.
	src := []float64{0, 0.2, 0.4, 0.6, 0.8, 1.0, 0.1, 0.3, 0.5, 0.7, 0.9, 0}
	got := overlayBands(src)
	want := [overlay.Bands]float64{0.18, 0.34, 0.6, 0.94, 0.18, 0.44}
	for i := range want {
		if diff := got[i] - want[i]; diff < -1e-9 || diff > 1e-9 {
			t.Fatalf("overlayBands[%d] = %v, want %v (all: %v)", i, got[i], want[i], got)
		}
	}

	idle := [overlay.Bands]float64{0.18, 0.18, 0.18, 0.18, 0.18, 0.18}
	if empty := overlayBands(nil); empty != idle {
		t.Fatalf("nil bands = %v, want idle %v", empty, idle)
	}
	short := overlayBands([]float64{0.5, 0.75})
	wantShort := [overlay.Bands]float64{0.5, 0.5, 0.5, 0.75, 0.75, 0.75}
	if short != wantShort {
		t.Fatalf("short bands = %v, want %v", short, wantShort)
	}
	clamped := overlayBands([]float64{-0.5, 1.5})
	wantClamped := [overlay.Bands]float64{0.18, 0.18, 0.18, 1, 1, 1}
	if clamped != wantClamped {
		t.Fatalf("clamped bands = %v, want %v", clamped, wantClamped)
	}
}

func TestOverlaySettingConditionalPresence(t *testing.T) {
	var s AppSettings
	got := normalizeAppSettings(s, rawFieldPresence([]byte(`{"general":{}}`)))
	if got.General.OverlayEnabled {
		t.Fatal("missing overlayEnabled should default off")
	}
	if got.General.OverlayOpacity != defaultOverlayOpacity {
		t.Fatalf("missing overlayOpacity = %d, want default %d", got.General.OverlayOpacity, defaultOverlayOpacity)
	}

	var decoded AppSettings
	if err := json.Unmarshal([]byte(`{"general":{"overlayEnabled":true}}`), &decoded); err != nil {
		t.Fatal(err)
	}
	got = normalizeAppSettings(decoded, rawFieldPresence([]byte(`{"general":{"overlayEnabled":true}}`)))
	if !got.General.OverlayEnabled {
		t.Fatal("persisted overlayEnabled true was not kept")
	}
	if got.General.OverlayOpacity != defaultOverlayOpacity {
		t.Fatalf("omitted overlayOpacity = %d, want default %d", got.General.OverlayOpacity, defaultOverlayOpacity)
	}

	var zero AppSettings
	if err := json.Unmarshal([]byte(`{"general":{"overlayOpacity":0}}`), &zero); err != nil {
		t.Fatal(err)
	}
	got = normalizeAppSettings(zero, rawFieldPresence([]byte(`{"general":{"overlayOpacity":0}}`)))
	if got.General.OverlayOpacity != 0 {
		t.Fatalf("explicit overlayOpacity 0 = %d, want 0", got.General.OverlayOpacity)
	}

	high := AppSettings{General: GeneralSettings{OverlayOpacity: 250}}
	if got := normalizeAppSettings(high, rawFieldPresence([]byte(`{"general":{"overlayOpacity":250}}`))); got.General.OverlayOpacity != 100 {
		t.Fatalf("overlayOpacity 250 clamped to %d, want 100", got.General.OverlayOpacity)
	}
	low := AppSettings{General: GeneralSettings{OverlayOpacity: -5}}
	if got := normalizeAppSettings(low, rawFieldPresence([]byte(`{"general":{"overlayOpacity":-5}}`))); got.General.OverlayOpacity != 0 {
		t.Fatalf("overlayOpacity -5 clamped to %d, want 0", got.General.OverlayOpacity)
	}
}

func TestOverlaySupportedMatchesPlatform(t *testing.T) {
	want := runtime.GOOS == "windows" && !isServerBuild
	if got := (&PlayerService{}).OverlaySupported(); got != want {
		t.Fatalf("OverlaySupported() = %v, want %v", got, want)
	}
}

func TestOverlayCoverImageUsesInMemoryYTMThumb(t *testing.T) {
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(raw)
	}))
	defer srv.Close()

	art, err := artwork.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	idx := newYTMIndex()
	prov := newYTMProvider(idx, art, false, nil)
	prov.http = srv.Client()
	svc := &PlayerService{
		ctx:     context.Background(),
		art:     art,
		ytm:     idx,
		ytmProv: prov,
	}
	idx.put(ytmTrack{ID: "ephemeral1", Title: "Next", ThumbnailURL: srv.URL + "/cover.png"})

	gotImg, ok := svc.overlayCoverImage(overlayCoverRequest{
		id:      ytmURLID(srv.URL + "/cover.png"),
		path:    "ytm:ephemeral1",
		current: false,
	})
	if !ok || gotImg == nil {
		t.Fatalf("overlayCoverImage failed: ok=%v img=%v", ok, gotImg)
	}
	if art.Has(artwork.ID(raw)) {
		t.Fatal("ephemeral YTM overlay cover should not be persisted into artwork.Store")
	}
}
