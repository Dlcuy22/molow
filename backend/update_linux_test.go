//go:build linux

package backend

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDetectLinuxInstallMethodAt(t *testing.T) {
	has := func(tools ...string) func(string) (string, error) {
		return func(name string) (string, error) {
			if slices.Contains(tools, name) {
				return "/usr/bin/" + name, nil
			}
			return "", errors.New("not found")
		}
	}

	if got := detectLinuxInstallMethodAt("/usr/bin/molow", has("rpm", "dpkg-query"), func(tool string, _ ...string) bool {
		return tool == "rpm"
	}); got != "rpm" {
		t.Fatalf("got %q, want rpm", got)
	}

	if got := detectLinuxInstallMethodAt("/usr/bin/molow", has("dpkg-query"), func(tool string, _ ...string) bool {
		return tool == "dpkg-query"
	}); got != "deb" {
		t.Fatalf("got %q, want deb", got)
	}

	if got := detectLinuxInstallMethodAt("/usr/bin/molow", has("pacman"), func(tool string, _ ...string) bool {
		return tool == "pacman"
	}); got != "arch" {
		t.Fatalf("got %q, want arch", got)
	}

	if got := detectLinuxInstallMethodAt("/home/user/molow", has("rpm", "dpkg-query", "pacman"), func(string, ...string) bool {
		return false
	}); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestLinuxPackageInstallCmd(t *testing.T) {
	has := func(tools ...string) func(string) (string, error) {
		return func(name string) (string, error) {
			if slices.Contains(tools, name) {
				return "/usr/bin/" + name, nil
			}
			return "", errors.New("not found")
		}
	}

	cases := []struct {
		method string
		tools  []string
		want   []string
	}{
		{
			method: "rpm",
			tools:  []string{"dnf", "rpm"},
			want:   []string{"dnf", "--nogpgcheck", "install", "-y", "/tmp/pkg.rpm"},
		},
		{
			method: "rpm",
			tools:  []string{"zypper", "rpm"},
			want:   []string{"zypper", "--non-interactive", "--no-gpg-checks", "install", "--allow-unsigned-rpm", "/tmp/pkg.rpm"},
		},
		{
			method: "rpm",
			tools:  []string{"rpm"},
			want:   []string{"rpm", "-Uvh", "/tmp/pkg.rpm"},
		},
		{
			method: "deb",
			tools:  []string{"apt-get", "dpkg"},
			want:   []string{"env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "install", "-y", "/tmp/pkg.rpm"},
		},
		{
			method: "deb",
			tools:  []string{"dpkg"},
			want:   []string{"dpkg", "-i", "/tmp/pkg.rpm"},
		},
		{
			method: "arch",
			tools:  []string{"pacman"},
			want:   []string{"pacman", "-U", "--noconfirm", "/tmp/pkg.rpm"},
		},
	}

	for _, tc := range cases {
		got, err := linuxPackageInstallCmd(tc.method, "/tmp/pkg.rpm", has(tc.tools...))
		if err != nil {
			t.Fatalf("method=%s tools=%v err=%v", tc.method, tc.tools, err)
		}
		if !slices.Equal(got, tc.want) {
			t.Fatalf("method=%s tools=%v got=%v want=%v", tc.method, tc.tools, got, tc.want)
		}
	}

	if _, err := linuxPackageInstallCmd("arch", "/tmp/pkg", has()); err == nil {
		t.Fatal("expected error when pacman missing")
	}
}

func TestStageLinuxPackageForInstall(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "molow.pkg.tar.zst")
	if err := os.WriteFile(src, []byte("package-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	staged, cleanup, err := stageLinuxPackageForInstall(src, "arch")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(staged, ".pkg.tar.zst") {
		cleanup()
		t.Fatalf("staged path %q missing .pkg.tar.zst suffix", staged)
	}
	info, err := os.Stat(staged)
	if err != nil {
		cleanup()
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		cleanup()
		t.Fatalf("staged perm = %o, want 0644", perm)
	}
	got, err := os.ReadFile(staged)
	if err != nil || string(got) != "package-bytes" {
		cleanup()
		t.Fatalf("staged read = %q, %v", got, err)
	}

	cleanup()
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatalf("expected cleanup to remove %s", staged)
	}
}

func TestDetectInstalledRPMHostTool(t *testing.T) {
	rpmPath, err := exec.LookPath("rpm")
	if err != nil {
		t.Skip("rpm not installed on host")
	}
	if resolved, err := filepath.EvalSymlinks(rpmPath); err == nil {
		rpmPath = resolved
	}
	if got := detectLinuxInstallMethodAt(rpmPath, exec.LookPath, runOwnerCheck); got != "rpm" {
		t.Fatalf("detectLinuxInstallMethodAt(%q) = %q, want rpm", rpmPath, got)
	}
}
