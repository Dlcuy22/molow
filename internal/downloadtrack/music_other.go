//go:build !windows

package downloadtrack

import (
	"os"
	"path/filepath"
	"strings"
)

func defaultMusicDir() (string, error) {
	if override := strings.TrimSpace(os.Getenv("MOLOW_MUSIC_DIR")); override != "" {
		return override, nil
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_MUSIC_DIR")); xdg != "" {
		return xdg, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if p := readXDGMusicDir(home); p != "" {
		return p, nil
	}

	return filepath.Join(home, "Music"), nil
}

func readXDGMusicDir(home string) string {
	raw, err := os.ReadFile(filepath.Join(home, ".config", "user-dirs.dirs"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "XDG_MUSIC_DIR=") {
			continue
		}
		val := strings.TrimPrefix(line, "XDG_MUSIC_DIR=")
		val = strings.Trim(val, `"'`)
		val = strings.ReplaceAll(val, "$HOME", home)
		if val != "" && filepath.IsAbs(val) {
			return val
		}
	}

	return ""
}
