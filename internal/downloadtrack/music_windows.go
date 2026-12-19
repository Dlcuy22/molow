//go:build windows

package downloadtrack

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func defaultMusicDir() (string, error) {
	if override := strings.TrimSpace(os.Getenv("MOLOW_MUSIC_DIR")); override != "" {
		return override, nil
	}
	if p, err := windows.KnownFolderPath(windows.FOLDERID_Music, windows.KF_FLAG_DEFAULT); err == nil && p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(home, "Music"), nil
}
