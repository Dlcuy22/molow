//go:build !linux

package backend

import (
	"log/slog"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func scheduleWebKitCleanup(_ *application.App, _ *slog.Logger) {}
