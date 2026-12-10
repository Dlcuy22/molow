//go:build windows

package backend

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	trayUser32       = windows.NewLazySystemDLL("user32.dll")
	procFindWindow   = trayUser32.NewProc("FindWindowW")
	procFindWindowEx = trayUser32.NewProc("FindWindowExW")
	procGetClientRct = trayUser32.NewProc("GetClientRect")
	procPostMessage  = trayUser32.NewProc("PostMessageW")
)

const (
	wmMouseMove = 0x0200

	// sweepStep is below the smallest tray icon (16px), so every icon's
	// rectangle receives at least one mouse move.
	sweepStep = 4
)

// sweepPoints lists the client coordinates that cover a w x h toolbar.
func sweepPoints(w, h int) [][2]int {
	var pts [][2]int
	for y := 0; y < h; y += sweepStep {
		for x := 0; x < w; x += sweepStep {
			pts = append(pts, [2]int{x, y})
		}
	}

	return pts
}

func findChild(parent uintptr, class string) uintptr {
	c, err := windows.UTF16PtrFromString(class)
	if err != nil {
		return 0
	}
	h, _, _ := procFindWindowEx.Call(parent, 0, uintptr(unsafe.Pointer(c)), 0)

	return h
}

func findTopLevel(class string) uintptr {
	c, err := windows.UTF16PtrFromString(class)
	if err != nil {
		return 0
	}
	h, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(c)), 0)

	return h
}

// trayToolbars returns the visible tray toolbar and the overflow flyout toolbar.
func trayToolbars() []uintptr {
	notify := findChild(findTopLevel("Shell_TrayWnd"), "TrayNotifyWnd")
	visible := findChild(findChild(notify, "SysPager"), "ToolbarWindow32")
	overflow := findChild(findTopLevel("NotifyIconOverflowWindow"), "ToolbarWindow32")

	return []uintptr{visible, overflow}
}

// sweepStaleTrayIcons makes the shell drop icons whose owning process died
// without removing them. Explorer only revalidates an icon when the pointer
// moves over it, so this posts the same mouse moves to the tray toolbars
// without touching the real cursor.
func sweepStaleTrayIcons() {
	for _, tb := range trayToolbars() {
		if tb == 0 {
			continue
		}
		var rc [4]int32
		if r, _, _ := procGetClientRct.Call(tb, uintptr(unsafe.Pointer(&rc))); r == 0 {
			continue
		}
		for _, p := range sweepPoints(int(rc[2]), int(rc[3])) {
			procPostMessage.Call(tb, wmMouseMove, 0, uintptr(p[1]<<16|p[0]))
		}
	}
}
