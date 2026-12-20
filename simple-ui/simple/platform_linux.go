//go:build linux

package simple

import (
	"github.com/dlcuy22/molow-simple/core"
	"github.com/dlcuy22/molow-simple/gtk4"
)

func newPlatformRunner(cfg Config, client *core.BackendClient) Runner {
	return gtk4.New(gtk4.Options{
		Title:     cfg.Title,
		Width:     cfg.Width,
		Height:    cfg.Height,
		MinWidth:  cfg.MinWidth,
		MinHeight: cfg.MinHeight,
	}, client)
}
