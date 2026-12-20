//go:build linux

package backend

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

func TestFindWebKitChildPIDs(t *testing.T) {
	procDir := t.TempDir()
	addProc := func(pid, ppid int, comm, cmdline string) {
		dir := filepath.Join(procDir, strconv.Itoa(pid))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		stat := strconv.Itoa(pid) + " (" + comm + ") S " + strconv.Itoa(ppid) + " 0 0 0\n"
		if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(cmdline), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	addProc(100, 1, "molow", "bin/molow\x00")
	addProc(101, 100, "WebKitNetworkPr", "/usr/libexec/webkitgtk-6.0/WebKitNetworkProcess\x001\x0031\x00")
	addProc(102, 100, "bwrap (wrap)", "/usr/bin/bwrap\x00--args\x0042\x00--\x00/usr/libexec/webkitgtk-6.0/WebKitWebProcess\x00")
	addProc(103, 102, "bwrap", "/usr/bin/bwrap\x00--args\x0042\x00--\x00/usr/libexec/webkitgtk-6.0/WebKitWebProcess\x00")
	addProc(104, 103, "WebKitWebProces", "/usr/libexec/webkitgtk-6.0/WebKitWebProcess\x004\x0037\x00")
	addProc(105, 100, "molow-simple", "/usr/bin/molow-simple\x00")
	addProc(200, 1, "WebKitWebProces", "/usr/libexec/webkitgtk-6.0/WebKitWebProcess\x009\x009\x00")

	got := findWebKitChildPIDs(100, procDir)
	slices.Sort(got)
	want := []int{101, 104}
	if !slices.Equal(got, want) {
		t.Fatalf("findWebKitChildPIDs() = %v, want %v", got, want)
	}
}
