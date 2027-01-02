//go:build windows

package backend

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"gopkg.in/natefinch/npipe.v2"
)

var (
	user32Inst                 = windows.NewLazySystemDLL("user32.dll")
	procAllowSetForegroundWin  = user32Inst.NewProc("AllowSetForegroundWindow")
)

func pipePrefix(id string) string {
	return id + "."
}

func pipeAddr(id string, pid int) string {
	return fmt.Sprintf(`\\.\pipe\%s%d`, pipePrefix(id), pid)
}

func instanceEndpointsForApp(id string, selfPID int) func() []instanceEndpoint {
	return func() []instanceEndpoint {
		prefix := strings.ToLower(pipePrefix(id))
		pattern, err := windows.UTF16PtrFromString(`\\.\pipe\` + pipePrefix(id) + `*`)
		if err != nil {
			return nil
		}
		var data windows.Win32finddata
		h, err := windows.FindFirstFile(pattern, &data)
		if err != nil {
			return nil
		}
		defer windows.FindClose(h)

		var out []instanceEndpoint
		for {
			name := windows.UTF16ToString(data.FileName[:])
			if strings.HasPrefix(strings.ToLower(name), prefix) {
				pidStr := name[len(prefix):]
				if pid, err := strconv.Atoi(pidStr); err == nil && pid > 0 && pid != selfPID {
					out = append(out, instanceEndpoint{
						addr: `\\.\pipe\` + name,
						pid:  pid,
					})
				}
			}
			if err := windows.FindNextFile(h, &data); err != nil {
				break
			}
		}
		return out
	}
}

func listenInstance(id string, pid int) (net.Listener, string, error) {
	addr := pipeAddr(id, pid)
	ln, err := npipe.Listen(addr)
	if err != nil {
		return nil, "", err
	}
	return ln, addr, nil
}

func dialInstance(addr string, timeout time.Duration) (net.Conn, error) {
	return npipe.DialTimeout(addr, timeout)
}

func cleanupStaleInstance(string) {
	// Windows named pipes disappear automatically when the last handle closes.
}

func allowSetForeground(pid uint32) {
	if pid == 0 {
		return
	}
	_, _, _ = procAllowSetForegroundWin.Call(uintptr(pid))
}
