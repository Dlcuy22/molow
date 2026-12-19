package backend

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("YTM_EXP_LIVE") == "" {
		root, err := os.MkdirTemp("", "molow-backend-test-*")
		if err != nil {
			panic(err)
		}
		defer os.RemoveAll(root)

		configDir := filepath.Join(root, "config")
		cacheDir := filepath.Join(root, "cache")
		dataDir := filepath.Join(root, "data")
		musicDir := filepath.Join(root, "music")
		for _, d := range []string{configDir, cacheDir, dataDir, musicDir} {
			_ = os.MkdirAll(d, 0o755)
		}

		// Redirect every OS config/cache/data root before any test runs so
		// forgetting isolateConfig(t) can never touch the developer's files.
		_ = os.Setenv("HOME", root)
		_ = os.Setenv("XDG_CONFIG_HOME", configDir)
		_ = os.Setenv("XDG_CACHE_HOME", cacheDir)
		_ = os.Setenv("XDG_DATA_HOME", dataDir)
		_ = os.Setenv("AppData", configDir)
		_ = os.Setenv("LocalAppData", cacheDir)
		_ = os.Setenv("MOLOW_MUSIC_DIR", musicDir)
	}

	os.Exit(m.Run())
}
