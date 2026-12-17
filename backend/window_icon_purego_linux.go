//go:build linux && !cgo && purego && !server && !gtk3

package backend

import (
	"log/slog"

	"github.com/ebitengine/purego"
)

func setWindowIconName(name string) {
	// Wails loads GTK4 globally before creating the application.
	addr, err := purego.Dlsym(purego.RTLD_DEFAULT, "gtk_window_set_default_icon_name")
	if err != nil {
		slog.Warn("GTK window icon unavailable", "error", err)
		return
	}
	var setIcon func(string)
	purego.RegisterFunc(&setIcon, addr)
	setIcon(name)
}
