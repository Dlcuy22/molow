//go:build linux

package backend

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type linuxPkgInstallSpec struct {
	tool string
	args func(pkgPath string) []string
}

var linuxPkgInstallers = map[string][]linuxPkgInstallSpec{
	"rpm": {
		{tool: "dnf", args: func(p string) []string { return []string{"dnf", "--nogpgcheck", "install", "-y", p} }},
		{tool: "zypper", args: func(p string) []string {
			return []string{"zypper", "--non-interactive", "--no-gpg-checks", "install", "--allow-unsigned-rpm", p}
		}},
		{tool: "rpm", args: func(p string) []string { return []string{"rpm", "-Uvh", p} }},
	},
	"deb": {
		{tool: "apt-get", args: func(p string) []string {
			return []string{"env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "install", "-y", p}
		}},
		{tool: "dpkg", args: func(p string) []string { return []string{"dpkg", "-i", p} }},
	},
	"arch": {
		{tool: "pacman", args: func(p string) []string { return []string{"pacman", "-U", "--noconfirm", p} }},
	},
}

// detectLinuxInstallMethod reports "rpm", "deb", or "arch" when the running
// executable is owned by that distro package manager, or "" otherwise.
func detectLinuxInstallMethod() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		exe = resolved
	}
	return detectLinuxInstallMethodAt(exe, exec.LookPath, runOwnerCheck)
}

func runOwnerCheck(cmd string, args ...string) bool {
	return exec.Command(cmd, args...).Run() == nil
}

func detectLinuxInstallMethodAt(exe string, lookPath func(string) (string, error), owns func(string, ...string) bool) string {
	checks := []struct {
		method string
		tool   string
		args   []string
	}{
		{method: "rpm", tool: "rpm", args: []string{"-qf", "--quiet", exe}},
		{method: "deb", tool: "dpkg-query", args: []string{"-S", exe}},
		{method: "arch", tool: "pacman", args: []string{"-Qoq", exe}},
	}
	for _, c := range checks {
		if _, err := lookPath(c.tool); err != nil {
			continue
		}
		if owns(c.tool, c.args...) {
			return c.method
		}
	}
	return ""
}

func linuxPkgArchLabel(arch string) string {
	switch arch {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	default:
		return arch
	}
}

func matchLinuxPackageAsset(name, arch, method string) bool {
	lower := strings.ToLower(name)
	switch method {
	case "rpm":
		return strings.HasSuffix(lower, "-"+linuxPkgArchLabel(arch)+".rpm")
	case "deb":
		return strings.HasSuffix(lower, "-"+arch+".deb")
	case "arch":
		return strings.HasSuffix(lower, "-"+linuxPkgArchLabel(arch)+".pkg.tar.zst")
	default:
		return false
	}
}

func linuxPackageInstallCmd(method, pkgPath string, lookPath func(string) (string, error)) ([]string, error) {
	specs, ok := linuxPkgInstallers[method]
	if !ok {
		return nil, fmt.Errorf("unsupported Linux package install method %q", method)
	}
	for _, spec := range specs {
		if _, err := lookPath(spec.tool); err == nil {
			return spec.args(pkgPath), nil
		}
	}
	return nil, fmt.Errorf("no supported package manager found for %s update", method)
}

// stageLinuxPackageForInstall copies pkgPath into /tmp with mode 0644 because
// pkg/updater downloads into a 0700 directory that unprivileged helpers like
// apt's _apt user cannot traverse.
func stageLinuxPackageForInstall(src, method string) (string, func(), error) {
	info, err := os.Stat(src)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return "", nil, fmt.Errorf("downloaded package %q is missing or invalid", src)
	}

	ext := "." + method
	if method == "arch" {
		ext = ".pkg.tar.zst"
	}
	tmp, err := os.CreateTemp("", "molow-update-*"+ext)
	if err != nil {
		return "", nil, fmt.Errorf("stage package: %w", err)
	}
	dst := tmp.Name()
	cleanup := func() { _ = os.Remove(dst) }

	in, err := os.Open(src)
	if err != nil {
		_ = tmp.Close()
		cleanup()
		return "", nil, err
	}
	defer in.Close()

	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		cleanup()
		return "", nil, err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		cleanup()
		return "", nil, err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return "", nil, err
	}
	return dst, cleanup, nil
}

func installLinuxPackageAndRestart(app *application.App, method, downloadedPath string) error {
	if _, err := exec.LookPath("pkexec"); err != nil {
		return fmt.Errorf("pkexec is required to install %s updates", method)
	}

	staged, cleanup, err := stageLinuxPackageForInstall(downloadedPath, method)
	if err != nil {
		return err
	}
	defer cleanup()

	args, err := linuxPackageInstallCmd(method, staged, exec.LookPath)
	if err != nil {
		return err
	}

	cmd := exec.Command("pkexec", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 126 {
			return fmt.Errorf("authentication canceled")
		}
		detail := strings.TrimSpace(string(out))
		if detail != "" {
			lines := strings.Split(detail, "\n")
			if len(lines) > 4 {
				lines = lines[len(lines)-4:]
			}
			return fmt.Errorf("package install failed: %s", strings.Join(lines, " | "))
		}
		return fmt.Errorf("package install failed: %w", err)
	}

	exe, err := os.Executable()
	if err != nil || exe == "" {
		exe = "/usr/bin/molow"
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		exe = resolved
	}

	// Wait for the current process to exit before launching the updated binary
	// so the desktop user session environment is preserved outside pkexec.
	relaunch := exec.Command("sh", "-c", `while kill -0 "$1" 2>/dev/null; do sleep 0.1; done; exec "$2"`, "_", strconv.Itoa(os.Getpid()), exe)
	relaunch.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := relaunch.Start(); err != nil {
		return fmt.Errorf("package installed, restart MoLow manually: %w", err)
	}
	_ = relaunch.Process.Release()

	go app.Quit()
	return nil
}
