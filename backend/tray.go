package backend

import (
	"fmt"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// windowsTooltipMaxUTF16 caps Shell_NotifyIconW szTip length (128 code units incl. NUL).
const windowsTooltipMaxUTF16 = 127

type trayState struct {
	mu            sync.Mutex
	systray       *application.SystemTray
	menu          *application.Menu
	playPauseItem *application.MenuItem
	nextItem      *application.MenuItem
	prevItem      *application.MenuItem
	overlayItem   *application.MenuItem
	initialized   bool
	lastPlaying   bool
	lastHasQueue  bool
	lastTooltip   string
}

type trayViewState struct {
	playing        bool
	hasQueue       bool
	playPauseLabel string
	tooltip        string
}

func trayMenuState(snap Snapshot) trayViewState {
	playing := snap.State == "playing"
	label := "Play"
	if playing {
		label = "Pause"
	}

	tooltip := appName
	if snap.Title != "" {
		if snap.Artist != "" {
			tooltip = fmt.Sprintf("%s Playing %s - %s", appName, snap.Title, snap.Artist)
		} else {
			tooltip = fmt.Sprintf("%s Playing %s", appName, snap.Title)
		}
	}

	return trayViewState{
		playing:        playing,
		hasQueue:       len(snap.Queue) > 0,
		playPauseLabel: label,
		tooltip:        truncateUTF16(tooltip, windowsTooltipMaxUTF16),
	}
}

func truncateUTF16(s string, maxUnits int) string {
	if maxUnits <= 0 || len(utf16.Encode([]rune(s))) <= maxUnits {
		return s
	}
	const ellipsis = "..."
	budget := maxUnits - len(ellipsis)
	if budget <= 0 {
		return ellipsis[:maxUnits]
	}
	units := 0
	cut := 0
	for i, r := range s {
		n := utf16.RuneLen(r)
		if n < 0 {
			n = 1
		}
		if units+n > budget {
			break
		}
		units += n
		cut = i + len(string(r))
	}
	return s[:cut] + ellipsis
}

func initTray(app *application.App, service *PlayerService, icon []byte) {
	if app == nil || isServerBuild {
		return
	}

	systray := app.SystemTray.New()
	if len(icon) > 0 {
		systray.SetIcon(icon)
	}
	systray.SetTooltip(appName)

	menu := app.NewMenu()
	menu.Add("Open Main Window").OnClick(func(*application.Context) {
		showOrCreateMainWindow(app, service)
	})
	menu.AddSeparator()

	playPauseItem := menu.Add("Play")
	playPauseItem.SetEnabled(false)
	playPauseItem.OnClick(func(*application.Context) {
		go func() {
			_ = service.TogglePause()
		}()
	})

	nextItem := menu.Add("Next")
	nextItem.SetEnabled(false)
	nextItem.OnClick(func(*application.Context) {
		go func() {
			_ = service.Next()
		}()
	})

	prevItem := menu.Add("Previous")
	prevItem.SetEnabled(false)
	prevItem.OnClick(func(*application.Context) {
		go func() {
			_ = service.Prev()
		}()
	})

	var overlayItem *application.MenuItem
	if service.OverlaySupported() {
		overlayItem = menu.Add("Show Overlay")
		overlayItem.SetChecked(service.overlayEnabledSetting())
		overlayItem.OnClick(func(*application.Context) {
			go service.toggleOverlay()
		})
	}

	menu.AddSeparator()
	menu.Add("Quit").OnClick(func(*application.Context) {
		app.Quit()
	})

	systray.SetMenu(menu)
	systray.OnClick(func() {
		go sweepStaleTrayIcons()
		showOrCreateMainWindow(app, service)
	})
	// Replacing the default right-click handler: it must still open the menu.
	systray.OnRightClick(func() {
		go sweepStaleTrayIcons()
		systray.OpenMenu()
	})

	service.tray.mu.Lock()
	service.tray.systray = systray
	service.tray.menu = menu
	service.tray.playPauseItem = playPauseItem
	service.tray.nextItem = nextItem
	service.tray.prevItem = prevItem
	service.tray.overlayItem = overlayItem
	service.tray.initialized = true
	service.tray.lastPlaying = false
	service.tray.lastHasQueue = false
	service.tray.lastTooltip = appName
	service.tray.mu.Unlock()

	// Icons of instances that were killed earlier are still in the tray.
	// Wait for the shell to place ours, then clear them.
	time.AfterFunc(time.Second, sweepStaleTrayIcons)
}

func (s *PlayerService) syncTray(snap Snapshot) {
	next := trayMenuState(snap)

	s.tray.mu.Lock()
	systray := s.tray.systray
	menu := s.tray.menu
	playPauseItem := s.tray.playPauseItem
	nextItem := s.tray.nextItem
	prevItem := s.tray.prevItem
	if systray == nil || menu == nil {
		s.tray.mu.Unlock()
		return
	}
	menuChanged := !s.tray.initialized || next.playing != s.tray.lastPlaying || next.hasQueue != s.tray.lastHasQueue
	tooltipChanged := !s.tray.initialized || next.tooltip != s.tray.lastTooltip
	if !menuChanged && !tooltipChanged {
		s.tray.mu.Unlock()
		return
	}
	s.tray.initialized = true
	s.tray.lastPlaying = next.playing
	s.tray.lastHasQueue = next.hasQueue
	s.tray.lastTooltip = next.tooltip
	s.tray.mu.Unlock()

	application.InvokeAsync(func() {
		s.tray.mu.Lock()
		active := s.tray.systray == systray
		s.tray.mu.Unlock()
		if !active {
			return
		}
		if menuChanged {
			if playPauseItem != nil {
				playPauseItem.SetLabel(next.playPauseLabel)
				playPauseItem.SetEnabled(next.hasQueue)
			}
			if nextItem != nil {
				nextItem.SetEnabled(next.hasQueue)
			}
			if prevItem != nil {
				prevItem.SetEnabled(next.hasQueue)
			}
			menu.Update()
		}
		if tooltipChanged {
			systray.SetTooltip(next.tooltip)
		}
	})
}

// closeActionIsExit reports whether closing the main window should quit the
// app instead of leaving it in the tray.
func (s *PlayerService) closeActionIsExit() bool {
	s.appSettingsMu.Lock()
	defer s.appSettingsMu.Unlock()

	return s.appSettings.General.CloseAction == closeActionExit
}

// syncTrayOverlayItem keeps the tray checkbox in step with the persisted switch.
func (s *PlayerService) syncTrayOverlayItem(enabled bool) {
	if isServerBuild {
		return
	}
	s.tray.mu.Lock()
	item := s.tray.overlayItem
	menu := s.tray.menu
	s.tray.mu.Unlock()
	if item == nil {
		return
	}
	application.InvokeAsync(func() {
		item.SetChecked(enabled)
		if menu != nil {
			menu.Update()
		}
	})
}

func (s *PlayerService) stopTray() {
	s.tray.mu.Lock()
	systray := s.tray.systray
	s.tray.systray = nil
	s.tray.menu = nil
	s.tray.playPauseItem = nil
	s.tray.nextItem = nil
	s.tray.prevItem = nil
	s.tray.overlayItem = nil
	s.tray.mu.Unlock()
	if systray != nil {
		systray.Destroy()
	}
}
