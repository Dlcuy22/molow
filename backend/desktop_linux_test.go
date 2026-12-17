package backend

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallDesktop(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	icon := []byte("embedded icon")
	for _, path := range []string{"/opt/molow", "/home/test/Music Apps/100%/molow"} {
		if err := installDesktop(path, icon); err != nil {
			t.Fatal(err)
		}
	}
	entry, err := os.ReadFile(filepath.Join(data, "applications", appID+".desktop"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"Name=MoLow", "Icon=" + appID, `Exec="/home/test/Music Apps/100%%/molow"`} {
		if !strings.Contains(string(entry), "\n"+line+"\n") {
			t.Fatalf("missing %q in %s", line, entry)
		}
	}
	got, err := os.ReadFile(filepath.Join(data, "icons/hicolor/256x256/apps", appID+".png"))
	if err != nil || !bytes.Equal(got, icon) {
		t.Fatalf("icon = %q, error = %v", got, err)
	}
	if err := installDesktop("/opt/molow\nExec=other", icon); err == nil {
		t.Fatal("accepted a newline in the launcher path")
	}
}
