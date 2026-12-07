// Package simple provides the unified entry API for launching Simple UI across
// native platform backends.
package simple

import (
	"errors"
	"strings"

	"github.com/dlcuy22/molow-simple/core"
)

const (
	defaultTitle     = "MoLow"
	defaultWidth     = 360
	defaultHeight    = 580
	defaultMinWidth  = 300
	defaultMinHeight = 440
)

// Config configures a Simple UI window and its backend connection.
type Config struct {
	BaseURL   string
	Token     string
	Title     string
	Width     int
	Height    int
	MinWidth  int
	MinHeight int
}

// Runner executes a native Simple UI window event loop.
type Runner interface {
	Run() error
}

// App hosts the Simple UI client and active platform runner.
type App struct {
	cfg    Config
	client *core.BackendClient
	runner Runner
}

// New validates cfg, applies default window dimensions, and constructs an App.
func New(cfg Config) (*App, error) {
	cfg.BaseURL = strings.TrimSpace(cfg.BaseURL)
	cfg.Token = strings.TrimSpace(cfg.Token)
	if cfg.BaseURL == "" || cfg.Token == "" {
		return nil, errors.New("simple: BaseURL and Token are required")
	}
	if cfg.Title == "" {
		cfg.Title = defaultTitle
	}
	if cfg.Width <= 0 {
		cfg.Width = defaultWidth
	}
	if cfg.Height <= 0 {
		cfg.Height = defaultHeight
	}
	if cfg.MinWidth <= 0 {
		cfg.MinWidth = defaultMinWidth
	}
	if cfg.MinHeight <= 0 {
		cfg.MinHeight = defaultMinHeight
	}
	cfg.MinWidth = min(cfg.MinWidth, cfg.Width)
	cfg.MinHeight = min(cfg.MinHeight, cfg.Height)

	client := core.NewBackendClient(cfg.BaseURL, cfg.Token)
	return &App{
		cfg:    cfg,
		client: client,
		runner: newPlatformRunner(cfg, client),
	}, nil
}

// Run opens the platform Simple UI window and runs its event loop until exit.
func (a *App) Run() error {
	return a.runner.Run()
}
