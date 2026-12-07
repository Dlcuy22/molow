//go:build windows

package simple

import (
	"github.com/dlcuy22/molow-simple/core"
	"github.com/dlcuy22/molow-simple/win32"
)

func newPlatformRunner(cfg Config, client *core.BackendClient) Runner {
	return win32.New(win32.Options{
		Title:     cfg.Title,
		Width:     cfg.Width,
		Height:    cfg.Height,
		MinWidth:  cfg.MinWidth,
		MinHeight: cfg.MinHeight,
	}, client)
}
