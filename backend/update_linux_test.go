//go:build linux

package backend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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

func TestDownloadLinuxPackageToTemp(t *testing.T) {
	payload := []byte("rpm-package-payload")
	sum := sha256.Sum256(payload)
	wantDigest := hex.EncodeToString(sum[:])

	var srv *httptest.Server
	sumsBody := wantDigest + "  molow-0.10.0-dev.72-x86_64.rpm\n0000  molow-0.10.0-dev.72-amd64.deb\n"
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/dlcuy22/molow/releases/tags/v0.10.0-dev.72":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"assets": []map[string]string{
					{"name": "molow-0.10.0-dev.72-x86_64.rpm", "browser_download_url": srv.URL + "/assets/pkg.rpm"},
					{"name": "molow-0.10.0-dev.72-amd64.deb", "browser_download_url": srv.URL + "/assets/pkg.deb"},
					{"name": "SHA256SUMS", "browser_download_url": srv.URL + "/assets/SHA256SUMS"},
				},
			})
		case "/assets/SHA256SUMS":
			_, _ = w.Write([]byte(sumsBody))
		case "/assets/pkg.rpm", "/assets/pkg.deb":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var progressCalls int
	pkgPath, err := downloadLinuxPackageToTemp(context.Background(), srv.URL, "0.10.0-dev.72", "amd64", "rpm", func(written, total int64) {
		if written > 0 {
			progressCalls++
		}
	})
	if err != nil {
		t.Fatalf("downloadLinuxPackageToTemp(rpm) failed: %v", err)
	}
	defer os.Remove(pkgPath)

	if filepath.Dir(pkgPath) != filepath.Clean(os.TempDir()) {
		t.Fatalf("pkg dir = %q, want %q", filepath.Dir(pkgPath), filepath.Clean(os.TempDir()))
	}
	if !strings.HasSuffix(pkgPath, ".rpm") {
		t.Fatalf("pkg path %q missing .rpm suffix", pkgPath)
	}
	if progressCalls == 0 {
		t.Fatal("expected download progress callback to fire")
	}
	info, err := os.Stat(pkgPath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Fatalf("pkg perm = %o, want 0644", perm)
	}
	got, err := os.ReadFile(pkgPath)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("pkg read = %q, %v", got, err)
	}

	_, err = downloadLinuxPackageToTemp(context.Background(), srv.URL, "0.10.0-dev.72", "amd64", "deb", nil)
	if err == nil || !strings.Contains(err.Error(), "digest mismatch") {
		t.Fatalf("expected digest mismatch error, got %v", err)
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
