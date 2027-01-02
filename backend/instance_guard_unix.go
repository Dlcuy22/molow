//go:build !windows

package backend

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func instanceSocketDir(id string) string {
	base := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR"))
	if base == "" {
		base = filepath.Join(os.TempDir(), fmt.Sprintf("molow-%d", os.Getuid()))
	} else {
		base = filepath.Join(base, id)
	}
	return base
}

func instanceSocketPath(id string, pid int) string {
	return filepath.Join(instanceSocketDir(id), fmt.Sprintf("instance-%d.sock", pid))
}

func instanceEndpointsForApp(id string, selfPID int) func() []instanceEndpoint {
	return func() []instanceEndpoint {
		dir := instanceSocketDir(id)
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil
		}
		var out []instanceEndpoint
		for _, e := range entries {
			name := e.Name()
			if !strings.HasPrefix(name, "instance-") || !strings.HasSuffix(name, ".sock") {
				continue
			}
			pidStr := strings.TrimSuffix(strings.TrimPrefix(name, "instance-"), ".sock")
			pid, err := strconv.Atoi(pidStr)
			if err != nil || pid <= 0 || pid == selfPID {
				continue
			}
			out = append(out, instanceEndpoint{
				addr: filepath.Join(dir, name),
				pid:  pid,
			})
		}
		return out
	}
}

func listenInstance(id string, pid int) (net.Listener, string, error) {
	dir := instanceSocketDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, "", err
	}
	addr := instanceSocketPath(id, pid)
	_ = os.Remove(addr)
	ln, err := net.Listen("unix", addr)
	if err != nil {
		return nil, "", err
	}
	return ln, addr, nil
}

func dialInstance(addr string, timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout("unix", addr, timeout)
}

func cleanupStaleInstance(addr string) {
	if addr != "" {
		_ = os.Remove(addr)
	}
}

func allowSetForeground(uint32) {}
