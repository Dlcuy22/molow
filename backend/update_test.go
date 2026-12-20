package backend

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

func writePendingFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateAssetMatcherPicksAppBinary(t *testing.T) {
	assets := []github.ReleaseAsset{
		{Name: "molow-windows-amd64-0.7.0-dev.9-installer.exe"},
		{Name: "molow-simple-windows-amd64-0.7.0-dev.9.exe"},
		{Name: "molow-linux-amd64-0.7.0-dev.9.AppImage"},
		{Name: "molow-linux-amd64-0.7.0-dev.9.deb"},
		{Name: "molow-0.7.0-dev.9-x86_64.rpm"},
		{Name: "SHA256SUMS"},
		{Name: "molow-windows-amd64-0.7.0-dev.9.exe"},
		{Name: "molow-linux-amd64-0.7.0-dev.9"},
	}

	win := updateAssetMatcher(updater.CheckRequest{Platform: "windows", Arch: "amd64"}, assets)
	if win < 0 || assets[win].Name != "molow-windows-amd64-0.7.0-dev.9.exe" {
		t.Fatalf("windows pick = %d, want the plain app exe", win)
	}
	lin := updateAssetMatcher(updater.CheckRequest{Platform: "linux", Arch: "amd64"}, assets)
	if lin < 0 || assets[lin].Name != "molow-linux-amd64-0.7.0-dev.9" {
		t.Fatalf("linux pick = %d, want the linux binary", lin)
	}
	if got := updateAssetMatcher(updater.CheckRequest{Platform: "darwin", Arch: "arm64"}, assets); got != -1 {
		t.Fatalf("darwin pick = %d, want -1 (no darwin asset)", got)
	}
}

func TestUpdateAssetMatcherForMethodLinuxPackages(t *testing.T) {
	assets := []github.ReleaseAsset{
		{Name: "molow-linux-amd64-0.10.0-dev.70"},
		{Name: "molow-0.10.0-dev.70-amd64.deb"},
		{Name: "molow-0.10.0-dev.70-arm64.deb"},
		{Name: "molow-0.10.0-dev.70-x86_64.rpm"},
		{Name: "molow-0.10.0-dev.70-aarch64.rpm"},
		{Name: "molow-0.10.0-dev.70-x86_64.pkg.tar.zst"},
		{Name: "molow-0.10.0-dev.70-x86_64.AppImage"},
		{Name: "SHA256SUMS"},
	}

	cases := []struct {
		method string
		arch   string
		want   string
	}{
		{method: "deb", arch: "amd64", want: "molow-0.10.0-dev.70-amd64.deb"},
		{method: "deb", arch: "arm64", want: "molow-0.10.0-dev.70-arm64.deb"},
		{method: "rpm", arch: "amd64", want: "molow-0.10.0-dev.70-x86_64.rpm"},
		{method: "rpm", arch: "arm64", want: "molow-0.10.0-dev.70-aarch64.rpm"},
		{method: "arch", arch: "amd64", want: "molow-0.10.0-dev.70-x86_64.pkg.tar.zst"},
		{method: "", arch: "amd64", want: "molow-linux-amd64-0.10.0-dev.70"},
	}

	for _, tc := range cases {
		idx := updateAssetMatcherForMethod(tc.method, updater.CheckRequest{Platform: "linux", Arch: tc.arch}, assets)
		if idx < 0 || assets[idx].Name != tc.want {
			t.Fatalf("method=%q arch=%q picked idx=%d (%v), want %q", tc.method, tc.arch, idx, assets, tc.want)
		}
	}

	if got := updateAssetMatcherForMethod("arch", updater.CheckRequest{Platform: "linux", Arch: "arm64"}, assets); got != -1 {
		t.Fatalf("missing arm64 pkg.tar.zst picked %d, want -1", got)
	}
}

func TestApplyPendingSimpleUpdateReplacesSibling(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "molow-simple.exe")
	writePendingFile(t, target, "old")

	pending := target + ".pending"
	writePendingFile(t, pending, "new-binary")
	sum := sha256.Sum256([]byte("new-binary"))
	writePendingFile(t, pending+".sha256", hex.EncodeToString(sum[:])+"\n")

	applyPendingSimpleAt(target)

	got, err := os.ReadFile(target)
	if err != nil || string(got) != "new-binary" {
		t.Fatalf("sibling = %q, %v; want new-binary", got, err)
	}
	for _, leftover := range []string{pending, pending + ".sha256", target + ".update-tmp", target + ".old-update"} {
		if _, err := os.Stat(leftover); !os.IsNotExist(err) {
			t.Fatalf("leftover %s should be gone", leftover)
		}
	}
}

func TestApplyPendingSimpleUpdateBadDigestKeepsSibling(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "molow-simple.exe")
	writePendingFile(t, target, "old")

	pending := target + ".pending"
	writePendingFile(t, pending, "tampered")
	writePendingFile(t, pending+".sha256", "00\n")

	applyPendingSimpleAt(target)

	got, err := os.ReadFile(target)
	if err != nil || string(got) != "old" {
		t.Fatalf("sibling = %q, %v; want untouched old", got, err)
	}
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Fatal("bad pending download should be discarded")
	}
}

func TestApplyPendingSimpleUpdateNoPendingIsNoop(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "molow-simple.exe")
	writePendingFile(t, target, "old")

	applyPendingSimpleAt(target)

	got, err := os.ReadFile(target)
	if err != nil || string(got) != "old" {
		t.Fatalf("sibling = %q, %v; want untouched old", got, err)
	}
}

func TestCheckForUpdatesDefaultsOnForOldSettings(t *testing.T) {
	s := normalizeAppSettings(AppSettings{}, rawFieldPresence([]byte(`{}`)))
	if !s.General.CheckForUpdates {
		t.Fatal("missing checkForUpdates should default on")
	}
	s = normalizeAppSettings(AppSettings{}, rawFieldPresence([]byte(`{"general":{"checkForUpdates":false}}`)))
	if s.General.CheckForUpdates {
		t.Fatal("explicit false should stay off")
	}
}

func TestLinuxStagedPackageStatusAndDiscard(t *testing.T) {
	pkg := filepath.Join(t.TempDir(), "molow-update.rpm")
	writePendingFile(t, pkg, "rpm-bytes")

	s := &PlayerService{
		updater: &appUpdater{
			installMethod: "rpm",
			release:       &updater.Release{Version: "0.10.0-dev.72"},
			stagedPkgPath: pkg,
			stagedVersion: "0.10.0-dev.72",
		},
	}

	if got := s.updateStatus().State; got != string(updater.StateReady) {
		t.Fatalf("state = %q, want %q", got, updater.StateReady)
	}

	s.discardStagedPackage()
	if _, err := os.Stat(pkg); !os.IsNotExist(err) {
		t.Fatalf("expected discardStagedPackage to remove %s", pkg)
	}
	if got := s.updateStatus().State; got != "" {
		t.Fatalf("state after discard = %q, want empty", got)
	}
}
