//go:build linux

package backend

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	webkitCleanupDelay = 150 * time.Millisecond
	webkitCleanupPoll  = 25 * time.Millisecond
	webkitCleanupWait  = 500 * time.Millisecond
)

// scheduleWebKitCleanup terminates WebKit child processes after all Wails
// windows close so memory is released despite Wails v3.1.0 retaining the
// destroyed GTK4 window reference on Linux.
func scheduleWebKitCleanup(app *application.App, logger *slog.Logger) {
	if app == nil {
		return
	}
	go func() {
		// Wait for Wails's own WindowClosing handler to finish removing the window.
		deadline := time.Now().Add(webkitCleanupWait)
		for len(app.Window.GetAll()) > 0 {
			if time.Now().After(deadline) {
				return
			}
			time.Sleep(webkitCleanupPoll)
		}
		time.Sleep(webkitCleanupDelay)
		if len(app.Window.GetAll()) > 0 {
			return
		}

		pids := findWebKitChildPIDs(os.Getpid(), "/proc")
		if len(pids) == 0 {
			return
		}
		for _, pid := range pids {
			if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
				logger.Debug("webkit cleanup: kill failed", "pid", pid, "error", err)
			}
		}
		logger.Debug("webkit cleanup: terminated idle child processes", "pids", pids)
	}()
}

// findWebKitChildPIDs returns descendant PIDs of rootPID whose argv[0] basename
// is WebKitWebProcess or WebKitNetworkProcess. Walking descendants is required
// because WebKitWebProcess runs inside bubblewrap wrapper processes.
func findWebKitChildPIDs(rootPID int, procDir string) []int {
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return nil
	}

	children := make(map[int][]int)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		ppid, ok := readPPID(filepath.Join(procDir, e.Name(), "stat"))
		if !ok {
			continue
		}
		children[ppid] = append(children[ppid], pid)
	}

	var result []int
	seen := map[int]bool{rootPID: true}
	queue := []int{rootPID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, child := range children[cur] {
			if seen[child] {
				continue
			}
			seen[child] = true
			queue = append(queue, child)
			if isWebKitChild(filepath.Join(procDir, strconv.Itoa(child), "cmdline")) {
				result = append(result, child)
			}
		}
	}
	return result
}

func readPPID(statPath string) (int, bool) {
	data, err := os.ReadFile(statPath)
	if err != nil {
		return 0, false
	}
	end := bytes.LastIndexByte(data, ')')
	if end < 0 || end+2 >= len(data) {
		return 0, false
	}
	fields := strings.Fields(string(data[end+2:]))
	if len(fields) < 2 {
		return 0, false
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, false
	}
	return ppid, true
}

func isWebKitChild(cmdlinePath string) bool {
	data, err := os.ReadFile(cmdlinePath)
	if err != nil || len(data) == 0 {
		return false
	}
	if i := bytes.IndexByte(data, 0); i >= 0 {
		data = data[:i]
	}
	base := filepath.Base(string(data))
	return base == "WebKitWebProcess" || base == "WebKitNetworkProcess"
}
