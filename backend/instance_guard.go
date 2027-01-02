package backend

import (
	"bufio"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	instanceBypassEnv      = "BYPASS_DOUBLE_DIALOG"
	instancePromptTitle    = appName
	instancePromptMessage  = "There is already a molow instance running, start another one or open existing?"
	instanceBtnCancel      = "Cancel"
	instanceBtnStartNew    = "Start new"
	instanceBtnOpenExist   = "Open Existing"
	instanceDialTimeout    = 250 * time.Millisecond
	instanceRequestTimeout = 1 * time.Second
)

type instanceAction int

const (
	instanceActionCancel instanceAction = iota
	instanceActionStartNew
	instanceActionOpenExisting
)

type instanceEndpoint struct {
	addr string
	pid  int
}

func bypassDoubleDialog() bool {
	v := strings.TrimSpace(os.Getenv(instanceBypassEnv))
	return v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
}

// guardExistingInstance checks for any live MoLow instance and asks the user
// whether to cancel, start another instance, or focus an existing one. It
// returns true when this process should continue starting up.
func guardExistingInstance() bool {
	if isServerBuild || bypassDoubleDialog() {
		return true
	}
	return guardExistingInstanceWith(
		instanceEndpointsForApp(appID, os.Getpid()),
		promptDoubleInstance,
	)
}

func guardExistingInstanceWith(
	listFn func() []instanceEndpoint,
	promptFn func() instanceAction,
) bool {
	live := findLiveInstances(listFn)
	if len(live) == 0 {
		return true
	}

	switch promptFn() {
	case instanceActionCancel:
		slog.Info("instance: cancelled duplicate launch")
		return false
	case instanceActionOpenExisting:
		target := live[0]
		if target.pid > 0 {
			allowSetForeground(uint32(target.pid))
		}
		if err := sendInstanceCommand(target.addr, "focus"); err != nil {
			slog.Warn("instance: failed to focus existing instance", "addr", target.addr, "error", err)
		}
		return false
	case instanceActionStartNew:
		slog.Info("instance: starting additional instance")
		return true
	default:
		return false
	}
}

func findLiveInstances(listFn func() []instanceEndpoint) []instanceEndpoint {
	candidates := listFn()
	var live []instanceEndpoint
	for _, ep := range candidates {
		pid, err := probeInstance(ep.addr)
		if err != nil {
			cleanupStaleInstance(ep.addr)
			continue
		}
		if pid > 0 {
			ep.pid = pid
		}
		live = append(live, ep)
	}
	return live
}

func probeInstance(addr string) (int, error) {
	conn, err := dialInstance(addr, instanceDialTimeout)
	if err != nil {
		return 0, err
	}
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(instanceRequestTimeout))
	if _, err := conn.Write([]byte("probe\n")); err != nil {
		return 0, err
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return 0, err
	}
	return parseInstanceAck(line)
}

func sendInstanceCommand(addr, cmd string) error {
	conn, err := dialInstance(addr, instanceDialTimeout)
	if err != nil {
		return err
	}
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(instanceRequestTimeout))
	if _, err := fmt.Fprintf(conn, "%s\n", cmd); err != nil {
		return err
	}
	_, err = bufio.NewReader(conn).ReadString('\n')
	return err
}

func parseInstanceAck(line string) (int, error) {
	fields := strings.Fields(strings.TrimSpace(line))
	if len(fields) == 0 || fields[0] != "ok" {
		return 0, fmt.Errorf("instance: unexpected reply %q", strings.TrimSpace(line))
	}
	if len(fields) >= 2 {
		if pid, err := strconv.Atoi(fields[1]); err == nil && pid > 0 {
			return pid, nil
		}
	}
	return 0, nil
}

// startInstanceListener binds a per-PID endpoint for this running process so
// future launches can detect and focus it even if earlier instances exit.
func startInstanceListener(onFocus func()) func() {
	if isServerBuild {
		return func() {}
	}
	ln, addr, err := listenInstance(appID, os.Getpid())
	if err != nil {
		slog.Warn("instance: listener unavailable", "error", err)
		return func() {}
	}
	return serveInstanceListener(ln, addr, os.Getpid(), onFocus)
}

func serveInstanceListener(ln net.Listener, addr string, pid int, onFocus func()) func() {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go handleInstanceConn(conn, pid, onFocus)
		}
	}()

	return func() {
		_ = ln.Close()
		cleanupStaleInstance(addr)
		<-done
	}
}

func handleInstanceConn(conn net.Conn, pid int, onFocus func()) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(instanceRequestTimeout))

	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return
	}
	cmd := strings.TrimSpace(line)
	_, _ = fmt.Fprintf(conn, "ok %d\n", pid)
	if cmd == "focus" && onFocus != nil {
		go onFocus()
	}
}
