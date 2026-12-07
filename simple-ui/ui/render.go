package ui

import (
	"fmt"
	"math"

	"github.com/dlcuy22/molow-simple/core"
)

// Render draws the full Simple UI frame onto c from vs, optional cover image, and theme.
func Render(c Canvas, w, h int, scale float64, vs core.ViewState, cover Image, theme Theme) {
	c.FillRect(core.Rect{L: 0, T: 0, R: w, B: h}, theme.Bg)
	renderTabs(c, scale, vs, theme)
	if vs.Tab == core.TabQueue {
		renderQueue(c, scale, vs, theme)
	} else {
		renderPlayer(c, scale, vs, cover, theme)
	}
}

func renderTabs(c Canvas, scale float64, vs core.ViewState, theme Theme) {
	lay := vs.Layout
	queueLbl := "Queue"
	if len(vs.Snapshot.Queue) > 0 {
		queueLbl = fmt.Sprintf("Queue (%d)", len(vs.Snapshot.Queue))
	}
	renderTabButton(c, scale, lay.PlayerTab, "Player", vs.Tab == core.TabPlayer, vs.Hover.Kind == core.HitTabPlayer, theme)
	renderTabButton(c, scale, lay.QueueTab, queueLbl, vs.Tab == core.TabQueue, vs.Hover.Kind == core.HitTabQueue, theme)

	if lay.MainUIRect.W() > 0 && lay.MainUIRect.H() > 0 {
		txtCol := theme.Muted
		if vs.Hover.Kind == core.HitMainUI {
			c.FillRect(lay.MainUIRect, theme.Hover)
			txtCol = theme.Fg
		}
		const label = "Main UI"
		txtW := c.MeasureText(FontTab, label)
		iconSz := core.ScalePx(14, scale)
		gap := core.ScalePx(5, scale)
		totalW := min(lay.MainUIRect.W(), txtW+gap+iconSz)
		startX := lay.MainUIRect.L + (lay.MainUIRect.W()-totalW)/2
		txtRect := core.Rect{L: startX, T: lay.MainUIRect.T, R: min(lay.MainUIRect.R, startX+txtW), B: lay.MainUIRect.B}
		c.DrawText(FontTab, txtRect, label, txtCol, AlignLeft)
		iconX := txtRect.R + gap
		if iconX+iconSz <= lay.MainUIRect.R {
			PaintArrowSquareOutIcon(c, core.Rect{L: iconX, T: lay.MainUIRect.T, R: iconX + iconSz, B: lay.MainUIRect.B}, iconSz, txtCol)
		}
	}
	c.FillRect(lay.DividerRect, theme.Divider)
}

func renderTabButton(c Canvas, scale float64, r core.Rect, label string, active, hovered bool, theme Theme) {
	if hovered && !active {
		c.FillRect(r, theme.Hover)
	}
	txtCol := theme.Muted
	if active {
		txtCol = theme.Fg
		barH := core.ScalePx(2, scale)
		padX := core.ScalePx(24, scale)
		c.FillRect(core.Rect{L: r.L + padX, T: r.B - barH, R: max(r.L+padX, r.R-padX), B: r.B}, theme.Fg)
	}
	c.DrawText(FontTab, r, label, txtCol, AlignCenter)
}

func renderPlayer(c Canvas, scale float64, vs core.ViewState, cover Image, theme Theme) {
	lay := vs.Layout
	snap := vs.Snapshot
	hasQueue := len(snap.Queue) > 0

	if lay.CoverRect.W() > 0 && lay.CoverRect.H() > 0 {
		rad := core.ScalePx(12, scale)
		c.FillRoundRect(lay.CoverRect, rad, theme.CoverEdge)
		inner := core.Rect{L: lay.CoverRect.L + 1, T: lay.CoverRect.T + 1, R: lay.CoverRect.R - 1, B: lay.CoverRect.B - 1}
		c.ClipRoundRect(inner, max(1, rad-1))
		c.FillRect(inner, theme.Surface)
		if cover != nil {
			c.DrawImage(cover, inner)
		} else {
			PaintMusicNoteIcon(c, inner, max(16, inner.W()/3), theme.Dim)
		}
		c.ResetClip()
	}

	title := snap.Title
	if title == "" {
		title = "Nothing playing"
	}
	artist := snap.Artist
	if artist == "" && snap.Title == "" {
		artist = vs.AppTitle
	}
	c.DrawText(FontTitle, lay.TitleRect, title, theme.Fg, AlignCenter)
	c.DrawText(FontArtist, lay.ArtistRect, artist, theme.Muted, AlignCenter)

	renderSlider(c, scale, lay.SeekBarRect, vs.SeekFrac, hasQueue && snap.Duration > 0, vs.Hover.Kind == core.HitSeek || vs.DragKind == core.HitSeek, theme)
	c.DrawText(FontSmall, lay.PosTimeRect, core.FormatDuration(vs.DisplayPos), theme.Muted, AlignLeft)
	c.DrawText(FontSmall, lay.DurTimeRect, core.FormatDuration(snap.Duration), theme.Muted, AlignRight)

	iconCol := theme.Fg
	mutedCol := theme.Muted
	if !hasQueue {
		iconCol = theme.Dim
		mutedCol = theme.Dim
	}
	shufCol := mutedCol
	if snap.Shuffled && hasQueue {
		shufCol = theme.Fg
	}
	repCol := mutedCol
	repActive := snap.Repeat != "" && snap.Repeat != "off" && hasQueue
	if repActive {
		repCol = theme.Fg
	}

	renderCircleButton(c, scale, lay.ShuffleRect, hasQueue && vs.Hover.Kind == core.HitShuffle, snap.Shuffled && hasQueue, theme)
	PaintShuffleIcon(c, lay.ShuffleRect, core.ScalePx(20, scale), shufCol)

	renderCircleButton(c, scale, lay.PrevRect, hasQueue && vs.Hover.Kind == core.HitPrev, false, theme)
	PaintPrevIcon(c, lay.PrevRect, core.ScalePx(22, scale), iconCol)

	playCol := iconCol
	if hasQueue && vs.Hover.Kind == core.HitPlay {
		playCol = theme.FgHover
	}
	renderCircleButton(c, scale, lay.PlayRect, hasQueue && vs.Hover.Kind == core.HitPlay, false, theme)
	if snap.State == "playing" {
		PaintPauseIcon(c, lay.PlayRect, core.ScalePx(32, scale), playCol)
	} else {
		PaintPlayIcon(c, lay.PlayRect, core.ScalePx(32, scale), playCol)
	}

	renderCircleButton(c, scale, lay.NextRect, hasQueue && vs.Hover.Kind == core.HitNext, false, theme)
	PaintNextIcon(c, lay.NextRect, core.ScalePx(22, scale), iconCol)

	renderCircleButton(c, scale, lay.RepeatRect, hasQueue && vs.Hover.Kind == core.HitRepeat, repActive, theme)
	PaintRepeatIcon(c, lay.RepeatRect, core.ScalePx(20, scale), snap.Repeat, repCol)

	pct := int(math.Round(vs.VolFrac * 100))
	renderCircleButton(c, scale, lay.MuteRect, vs.Hover.Kind == core.HitMute, false, theme)
	PaintVolumeIcon(c, lay.MuteRect, core.ScalePx(18, scale), pct == 0, theme.Muted)
	renderSlider(c, scale, lay.VolBarRect, vs.VolFrac, true, vs.Hover.Kind == core.HitVolume || vs.DragKind == core.HitVolume, theme)
	c.DrawText(FontSmall, lay.VolLabelRect, fmt.Sprintf("%d%%", pct), theme.Muted, AlignRight)
}

func renderCircleButton(c Canvas, scale float64, r core.Rect, hovered, activeDot bool, theme Theme) {
	if hovered {
		c.FillEllipse(r, theme.Hover)
	}
	if activeDot {
		dotR := max(2, core.ScalePx(2, scale))
		cx := (r.L + r.R) / 2
		cy := r.B - core.ScalePx(3, scale)
		c.FillEllipse(core.Rect{L: cx - dotR, T: cy - dotR, R: cx + dotR, B: cy + dotR}, theme.Fg)
	}
}

func renderSlider(c Canvas, scale float64, r core.Rect, frac float64, enabled, active bool, theme Theme) {
	w := r.W()
	if w <= 0 {
		return
	}
	trackH := max(3, core.ScalePx(4, scale))
	cy := (r.T + r.B) / 2
	trackRect := core.Rect{L: r.L, T: cy - trackH/2, R: r.R, B: cy + (trackH+1)/2}
	c.FillRoundRect(trackRect, trackH/2, theme.Track)

	fillW := int(math.Round(float64(w) * core.Clamp01(frac)))
	if fillW > 0 {
		fillCol := theme.Fg
		if !enabled {
			fillCol = theme.Dim
		}
		c.FillRoundRect(core.Rect{L: r.L, T: trackRect.T, R: r.L + fillW, B: trackRect.B}, trackH/2, fillCol)
	}

	if enabled {
		kr := core.ScalePx(4, scale)
		if active {
			kr = core.ScalePx(5, scale)
		}
		cx := min(max(r.L+kr, r.L+fillW), max(r.L+kr, r.R-kr))
		c.FillEllipse(core.Rect{L: cx - kr, T: cy - kr, R: cx + kr, B: cy + kr}, theme.Fg)
	}
}

func renderQueue(c Canvas, scale float64, vs core.ViewState, theme Theme) {
	lay := vs.Layout
	snap := vs.Snapshot
	if len(snap.Queue) == 0 {
		c.DrawText(FontTab, lay.QueueViewport, "Nothing in the queue.", theme.Muted, AlignCenter)
		return
	}

	vp := lay.QueueViewport
	c.ClipRect(vp)
	first := max(0, vs.ScrollY/lay.QueueRowH)
	last := min(len(snap.Queue)-1, (vs.ScrollY+vp.H())/lay.QueueRowH+1)
	padX := core.ScalePx(10, scale)
	iconBox := core.ScalePx(22, scale)
	rowRad := core.ScalePx(8, scale)
	gap := core.ScalePx(10, scale)

	for i := first; i <= last; i++ {
		row := snap.Queue[i]
		top := vp.T + i*lay.QueueRowH - vs.ScrollY
		rowR := core.Rect{L: vp.L, T: top, R: vp.R, B: top + lay.QueueRowH}
		if row.Active {
			c.FillRoundRect(rowR, rowRad, theme.RowActive)
		} else if vs.Hover.Kind == core.HitQueueRow && vs.Hover.QueueIdx == i {
			c.FillRoundRect(rowR, rowRad, theme.Hover)
		}

		idxR := core.Rect{L: rowR.L + padX, T: top, R: rowR.L + padX + iconBox, B: rowR.B}
		if row.Active {
			PaintPlayIcon(c, idxR, core.ScalePx(12, scale), theme.Fg)
		} else {
			c.DrawText(FontSmall, idxR, fmt.Sprintf("%d", row.Index+1), theme.Muted, AlignCenter)
		}

		txtL := idxR.R + gap
		txtR := max(txtL, rowR.R-padX)
		title := row.Title
		if title == "" {
			title = row.Path
		}
		fontTitle := FontRowTitle
		if row.Active {
			fontTitle = FontTab
		}
		if row.Artist != "" {
			mid := top + lay.QueueRowH/2 + core.ScalePx(2, scale)
			c.DrawText(fontTitle, core.Rect{L: txtL, T: top + core.ScalePx(6, scale), R: txtR, B: mid}, title, theme.Fg, AlignLeft)
			c.DrawText(FontSmall, core.Rect{L: txtL, T: mid, R: txtR, B: rowR.B - core.ScalePx(6, scale)}, row.Artist, theme.Muted, AlignLeft)
		} else {
			c.DrawText(fontTitle, core.Rect{L: txtL, T: top, R: txtR, B: rowR.B}, title, theme.Fg, AlignLeft)
		}
	}
	c.ResetClip()

	if lay.MaxScroll > 0 && lay.ScrollTrack.W() > 0 {
		c.FillRoundRect(lay.ScrollTrack, lay.ScrollTrack.W()/2, theme.Divider)
		c.FillRoundRect(lay.ScrollThumb, lay.ScrollThumb.W()/2, theme.Dim)
	}
}
