// Package core holds the platform-independent bridge client, state,
// layout geometry, hit-testing, and slider reconciliation for Simple UI.
package core

import (
	"fmt"
	"image"
	"math"
	"time"
)

// Tab identifies the active top-level view in the Simple UI window.
type Tab int

const (
	TabPlayer Tab = iota
	TabQueue
)

// HitKind identifies which interactive region a pointer coordinate hits.
type HitKind int

const (
	HitNone HitKind = iota
	HitTabPlayer
	HitTabQueue
	HitSeek
	HitShuffle
	HitPrev
	HitPlay
	HitNext
	HitRepeat
	HitMute
	HitVolume
	HitQueueRow
	HitMainUI
)

// Rect represents integer screen coordinates with exclusive R and B bounds.
type Rect struct {
	L, T, R, B int
}

// W returns the non-negative width of r.
func (r Rect) W() int { return max(0, r.R-r.L) }

// H returns the non-negative height of r.
func (r Rect) H() int { return max(0, r.B-r.T) }

// Contains reports whether (x, y) lies inside r.
func (r Rect) Contains(x, y int) bool {
	return x >= r.L && x < r.R && y >= r.T && y < r.B
}

// Layout stores computed pixel regions for all visible Simple UI elements.
type Layout struct {
	TabH        int
	DividerRect Rect
	PlayerTab   Rect
	QueueTab    Rect
	MainUIRect  Rect

	CoverRect   Rect
	TitleRect   Rect
	ArtistRect  Rect
	SeekBarRect Rect
	PosTimeRect Rect
	DurTimeRect Rect

	ShuffleRect Rect
	PrevRect    Rect
	PlayRect    Rect
	NextRect    Rect
	RepeatRect  Rect

	MuteRect     Rect
	VolBarRect   Rect
	VolLabelRect Rect

	QueueViewport Rect
	QueueRowH     int
	ScrollTrack   Rect
	ScrollThumb   Rect
	MaxScroll     int
}

// HitTarget pairs a hit-tested control with its queue index when Kind is HitQueueRow.
type HitTarget struct {
	Kind     HitKind
	QueueIdx int
}

// ScalePx converts logical dp to physical pixels using scale, rounding to at least 1px.
func ScalePx(dp, scale float64) int {
	if dp <= 0 {
		return 0
	}
	return max(1, int(math.Round(dp*scale)))
}

// ComputeLayout lays out the tab bar, player controls, and scrollable queue viewport.
func ComputeLayout(w, h int, scale float64, tab Tab, queueLen, scrollY int) Layout {
	if scale <= 0 {
		scale = 1
	}
	dp := func(v float64) int { return ScalePx(v, scale) }

	var lay Layout
	lay.TabH = dp(42)
	colW := w / 3
	lay.PlayerTab = Rect{0, 0, colW, lay.TabH}
	lay.QueueTab = Rect{colW, 0, 2 * colW, lay.TabH}
	lay.MainUIRect = Rect{2 * colW, 0, w, lay.TabH}
	divH := dp(1)
	lay.DividerRect = Rect{0, lay.TabH, w, lay.TabH + divH}
	bodyTop := lay.DividerRect.B

	if tab == TabQueue {
		padX := dp(10)
		padY := dp(8)
		lay.QueueRowH = dp(48)
		lay.QueueViewport = Rect{padX, bodyTop + padY, max(padX, w-padX), max(bodyTop+padY, h-padY)}

		totalH := queueLen * lay.QueueRowH
		viewH := lay.QueueViewport.H()
		lay.MaxScroll = max(0, totalH-viewH)
		if lay.MaxScroll > 0 && viewH > 0 {
			barW := dp(4)
			lay.ScrollTrack = Rect{lay.QueueViewport.R - barW, lay.QueueViewport.T, lay.QueueViewport.R, lay.QueueViewport.B}
			lay.QueueViewport.R -= barW + dp(4)

			clamped := min(max(0, scrollY), lay.MaxScroll)
			thumbH := max(dp(24), (viewH*viewH)/max(1, totalH))
			thumbH = min(thumbH, viewH)
			travel := viewH - thumbH
			thumbTop := lay.QueueViewport.T
			if lay.MaxScroll > 0 && travel > 0 {
				thumbTop += (clamped * travel) / lay.MaxScroll
			}
			lay.ScrollThumb = Rect{lay.ScrollTrack.L, thumbTop, lay.ScrollTrack.R, thumbTop + thumbH}
		}
		return lay
	}

	padX := dp(22)
	padTop := dp(18)
	padBot := dp(18)
	contentW := max(0, w-2*padX)
	curY := h - padBot

	// Place bottom controls first so the cover uses whatever upper height remains.
	volRowH := dp(28)
	volTop := curY - volRowH
	muteW := dp(28)
	volLblW := dp(36)
	volGap := dp(10)
	barH := dp(20)
	lay.MuteRect = Rect{padX, volTop, padX + muteW, volTop + volRowH}
	lay.VolLabelRect = Rect{w - padX - volLblW, volTop, w - padX, volTop + volRowH}
	barL := lay.MuteRect.R + volGap
	barR := max(barL, lay.VolLabelRect.L-volGap)
	barT := volTop + (volRowH-barH)/2
	lay.VolBarRect = Rect{barL, barT, barR, barT + barH}
	curY = volTop - dp(14)

	transH := dp(48)
	transTop := curY - transH
	wShuf, wPrev, wPlay, wNext, wRep := dp(34), dp(38), dp(48), dp(38), dp(34)
	rem := max(0, contentW-(wShuf+wPrev+wPlay+wNext+wRep))
	gap := rem / 6
	x := padX + gap
	lay.ShuffleRect = Rect{x, transTop + (transH-wShuf)/2, x + wShuf, transTop + (transH+wShuf)/2}
	x += wShuf + gap
	lay.PrevRect = Rect{x, transTop + (transH-wPrev)/2, x + wPrev, transTop + (transH+wPrev)/2}
	x += wPrev + gap
	lay.PlayRect = Rect{x, transTop, x + wPlay, transTop + transH}
	x += wPlay + gap
	lay.NextRect = Rect{x, transTop + (transH-wNext)/2, x + wNext, transTop + (transH+wNext)/2}
	x += wNext + gap
	lay.RepeatRect = Rect{x, transTop + (transH-wRep)/2, x + wRep, transTop + (transH+wRep)/2}
	curY = transTop - dp(12)

	timeH := dp(16)
	timeTop := curY - timeH
	halfW := contentW / 2
	lay.PosTimeRect = Rect{padX, timeTop, padX + halfW, timeTop + timeH}
	lay.DurTimeRect = Rect{padX + halfW, timeTop, w - padX, timeTop + timeH}
	seekTop := timeTop - dp(2) - barH
	lay.SeekBarRect = Rect{padX, seekTop, w - padX, seekTop + barH}
	curY = seekTop - dp(16)

	artistH := dp(18)
	artistTop := curY - artistH
	lay.ArtistRect = Rect{padX, artistTop, w - padX, artistTop + artistH}
	titleH := dp(24)
	titleTop := artistTop - dp(4) - titleH
	lay.TitleRect = Rect{padX, titleTop, w - padX, titleTop + titleH}

	coverAreaTop := bodyTop + padTop
	coverAreaBot := max(coverAreaTop, titleTop-dp(16))
	availH := coverAreaBot - coverAreaTop
	side := min(contentW, availH)
	maxSide := dp(280)
	if side > maxSide {
		side = maxSide
	}
	if side > 0 {
		cx := padX + (contentW-side)/2
		cy := coverAreaTop + (availH-side)/2
		lay.CoverRect = Rect{cx, cy, cx + side, cy + side}
	}

	return lay
}

// HitTest resolves the target control at pixel position (x, y).
func HitTest(lay Layout, tab Tab, queueLen, scrollY, x, y int) HitTarget {
	if lay.PlayerTab.Contains(x, y) {
		return HitTarget{Kind: HitTabPlayer}
	}
	if lay.QueueTab.Contains(x, y) {
		return HitTarget{Kind: HitTabQueue}
	}
	if lay.MainUIRect.Contains(x, y) {
		return HitTarget{Kind: HitMainUI}
	}

	if tab == TabQueue {
		if lay.QueueRowH > 0 && lay.QueueViewport.Contains(x, y) {
			idx := (y - lay.QueueViewport.T + scrollY) / lay.QueueRowH
			if idx >= 0 && idx < queueLen {
				return HitTarget{Kind: HitQueueRow, QueueIdx: idx}
			}
		}
		return HitTarget{Kind: HitNone}
	}

	switch {
	case lay.SeekBarRect.Contains(x, y):
		return HitTarget{Kind: HitSeek}
	case lay.ShuffleRect.Contains(x, y):
		return HitTarget{Kind: HitShuffle}
	case lay.PrevRect.Contains(x, y):
		return HitTarget{Kind: HitPrev}
	case lay.PlayRect.Contains(x, y):
		return HitTarget{Kind: HitPlay}
	case lay.NextRect.Contains(x, y):
		return HitTarget{Kind: HitNext}
	case lay.RepeatRect.Contains(x, y):
		return HitTarget{Kind: HitRepeat}
	case lay.MuteRect.Contains(x, y):
		return HitTarget{Kind: HitMute}
	case lay.VolBarRect.Contains(x, y):
		return HitTarget{Kind: HitVolume}
	default:
		return HitTarget{Kind: HitNone}
	}
}

// BarFraction returns the clamped [0, 1] horizontal position of x inside r.
func BarFraction(r Rect, x int) float64 {
	if r.W() <= 0 {
		return 0
	}
	return Clamp01(float64(x-r.L) / float64(r.W()))
}

// NextRepeatMode advances the repeat mode cycle ("off" -> "all" -> "one" -> "off").
func NextRepeatMode(cur string) string {
	switch cur {
	case "off", "":
		return "all"
	case "all":
		return "one"
	default:
		return "off"
	}
}

// FormatDuration formats milliseconds as M:SS, clamping negatives to 0:00.
func FormatDuration(ms int64) string {
	if ms <= 0 {
		return "0:00"
	}
	totalSec := ms / 1000
	mins := totalSec / 60
	secs := totalSec % 60
	return fmt.Sprintf("%d:%02d", mins, secs)
}

// Clamp01 clamps v into the inclusive unit range [0, 1].
func Clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// CenterSquareCrop returns the centered square sub-rectangle inside b.
func CenterSquareCrop(b image.Rectangle) image.Rectangle {
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return image.Rectangle{}
	}
	side := min(w, h)
	x0 := b.Min.X + (w-side)/2
	y0 := b.Min.Y + (h-side)/2
	return image.Rect(x0, y0, x0+side, y0+side)
}

const (
	// SeekOverrideTTL bounds how long optimistic seek holds before yielding to the server.
	SeekOverrideTTL = 1200 * time.Millisecond
	// VolOverrideTTL bounds how long optimistic volume holds before yielding to the server.
	VolOverrideTTL = 1200 * time.Millisecond
)

// SliderOverrides holds temporary optimistic slider targets while backend updates settle.
type SliderOverrides struct {
	hasSeek    bool
	seekPath   string
	seekTarget int64
	seekBase   int64
	seekUntil  time.Time

	hasVol    bool
	volTarget float64
	volUntil  time.Time
}

// HasSeek reports whether an optimistic seek target is active.
func (o *SliderOverrides) HasSeek() bool { return o.hasSeek }

// HasVolume reports whether an optimistic volume target is active.
func (o *SliderOverrides) HasVolume() bool { return o.hasVol }

// SetSeek records an optimistic target position for the current track path.
func (o *SliderOverrides) SetSeek(path string, basePos, targetMs int64, now time.Time) {
	o.hasSeek = true
	o.seekPath = path
	o.seekBase = basePos
	o.seekTarget = max(int64(0), targetMs)
	o.seekUntil = now.Add(SeekOverrideTTL)
}

// SetVolume records an optimistic target volume level in [0, 1].
func (o *SliderOverrides) SetVolume(v float64, now time.Time) {
	o.hasVol = true
	o.volTarget = Clamp01(v)
	o.volUntil = now.Add(VolOverrideTTL)
}

// Reconcile clears pending overrides once confirmed by snap or expired, so stale
// ticks and intermediate drag updates do not snap sliders backward.
func (o *SliderOverrides) Reconcile(snap Snapshot, now time.Time) {
	if o.hasSeek {
		if snap.Path != o.seekPath || !now.Before(o.seekUntil) {
			o.hasSeek = false
		} else if o.seekTarget > o.seekBase {
			if snap.Position >= max(o.seekBase+1, o.seekTarget-150) && snap.Position <= o.seekTarget+750 {
				o.hasSeek = false
			}
		} else if o.seekTarget < o.seekBase {
			if snap.Position <= min(o.seekBase-1, o.seekTarget+750) && snap.Position >= o.seekTarget-150 {
				o.hasSeek = false
			}
		} else {
			o.hasSeek = false
		}
	}

	if o.hasVol {
		if !now.Before(o.volUntil) || math.Abs(snap.Volume-o.volTarget) <= 0.005 {
			o.hasVol = false
		}
	}
}

// Resolve reconciles against snap and returns the effective position and volume to draw.
func (o *SliderOverrides) Resolve(snap Snapshot, now time.Time) (posMs int64, vol float64) {
	o.Reconcile(snap, now)
	posMs = snap.Position
	if o.hasSeek {
		posMs = o.seekTarget
	}
	vol = Clamp01(snap.Volume)
	if o.hasVol {
		vol = o.volTarget
	}
	return posMs, vol
}
