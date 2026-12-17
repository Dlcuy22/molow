package backend

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// installDesktop registers a standalone Linux binary in place for this user.
func installDesktop(path string, icon []byte) error {
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "=\r\n\t") {
		return fmt.Errorf("unsupported desktop launcher path %q", path)
	}
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		data = filepath.Join(home, ".local", "share")
	}

	// Desktop entries unescape backslashes before parsing quoted Exec fields.
	exec := strings.NewReplacer(
		`\`, `\\\\`, `"`, `\\"`, `$`, `\\$`, "`", "\\\\`", `%`, `%%`,
	).Replace(path)
	entry := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=%s
Exec="%s"
Icon=%s
Categories=AudioVideo;Audio;Player;
Terminal=false
StartupNotify=true
`, appName, exec, appID)

	write := func(dir, name string, content []byte) error {
		dir = filepath.Join(data, dir)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(dir, ".molow-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		_, err = tmp.Write(content)
		if closeErr := tmp.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		if err := os.Chmod(tmp.Name(), 0644); err != nil {
			return err
		}
		return os.Rename(tmp.Name(), filepath.Join(dir, name))
	}
	if err := write("icons/hicolor/256x256/apps", appID+".png", icon); err != nil {
		return err
	}
	// Invalidate cached theme lookups even when the apps directory existed.
	now := time.Now()
	if err := os.Chtimes(filepath.Join(data, "icons/hicolor"), now, now); err != nil {
		return err
	}
	return write("applications", appID+".desktop", []byte(entry))
}
