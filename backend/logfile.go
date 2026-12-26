// The log sinks are global because slog's default logger is. The console chain
// the app registered is rebuilt when the level moves, and the optional log
// file is fanned out beside it; the service re-applies both from the settings
// document at startup and on every save.

package backend

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lmittmann/tint"
	"github.com/mattn/go-isatty"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// logSink holds the console chain, the level it was built at, and, once armed,
// the file records are fanned out to.
var logSink struct {
	mu          sync.Mutex
	console     slog.Handler
	level       slog.Level
	file        *os.File
	fileHandler slog.Handler
	fileLevel   slog.Level
	armed       bool
	path        string
}

// resolveLogLevel maps the persisted choice to a level. MOLOW_DEBUG stays an
// escape hatch above it: a debug run is verbose whatever the panel says.
func resolveLogLevel(setting string) slog.Level {
	if setting == "debug" || os.Getenv("MOLOW_DEBUG") != "" {
		return slog.LevelDebug
	}

	return slog.LevelInfo
}

// tintDebugBlue is ANSI bright blue (matching tint's bright green/yellow/red
// defaults for INF/WRN/ERR) so DBG lines stand out from plain log text.
const tintDebugBlue uint8 = 12

// consoleHandler builds the stderr chain for a level: tinted on a terminal,
// plain when piped, and collapsed when tidy is on.
func consoleHandler(level slog.Level) *tidyHandler {
	tty := isatty.IsTerminal(os.Stderr.Fd())

	return newTidyHandler(tint.NewTextHandler(os.Stderr, &tint.Options{
		Level:      level,
		NoColor:    !tty || os.Getenv("NO_COLOR") != "",
		TimeFormat: time.Kitchen,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if a.Key == slog.LevelKey && len(groups) == 0 {
				if lvl, ok := a.Value.Any().(slog.Level); ok && lvl < slog.LevelInfo {
					return tint.Attr(tintDebugBlue, a)
				}
			}

			return a
		},
	}))
}

// registerConsoleLogHandler records the console chain the app built at
// startup, so a later apply can rebuild the default logger around it instead
// of replacing it.
func registerConsoleLogHandler(console slog.Handler, level slog.Level) {
	logSink.mu.Lock()
	logSink.console = console
	logSink.level = level
	logSink.mu.Unlock()
}

// flushConsoleLog flushes any pending repeat summary on the active console
// handler before process exit.
func flushConsoleLog() {
	logSink.mu.Lock()
	console := logSink.console
	logSink.mu.Unlock()
	if h, ok := console.(*tidyHandler); ok {
		_ = h.Flush()
	}
}

// logRedirect is the logger the app installs as its default. applyLog swaps
// the chain it forwards to, so a logger captured before a settings change
// keeps following the current sinks instead of going stale.
var logRedirect atomic.Pointer[redirectHandler]

// installLogRedirect points the default logger at a redirect over sink, once.
func installLogRedirect(sink slog.Handler) {
	h := &redirectHandler{}
	h.base.Store(&sink)
	h.rebuild()
	logRedirect.Store(h)
	slog.SetDefault(slog.New(h))
}

// redirectHandler forwards every record to the sink chain applyLog last
// installed, re-applying the attrs and groups a Logger attached to it. The
// service and the components it hands a logger to capture slog.Default()
// once; the redirect is what keeps those captures live.
type redirectHandler struct {
	base   atomic.Pointer[slog.Handler]
	attrs  []slog.Attr
	groups []string
	cur    atomic.Pointer[slog.Handler]
}

func (h *redirectHandler) set(sink slog.Handler) {
	h.base.Store(&sink)
	h.rebuild()
}

func (h *redirectHandler) rebuild() {
	next := *h.base.Load()
	for _, g := range h.groups {
		next = next.WithGroup(g)
	}
	if len(h.attrs) > 0 {
		next = next.WithAttrs(h.attrs)
	}
	h.cur.Store(&next)
}

func (h *redirectHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return (*h.cur.Load()).Enabled(ctx, level)
}

func (h *redirectHandler) Handle(ctx context.Context, r slog.Record) error {
	return (*h.cur.Load()).Handle(ctx, r)
}

func (h *redirectHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	merged := make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	merged = append(merged, h.attrs...)
	merged = append(merged, attrs...)

	return h.derive(merged, h.groups)
}

func (h *redirectHandler) WithGroup(name string) slog.Handler {
	groups := make([]string, 0, len(h.groups)+1)
	groups = append(groups, h.groups...)
	groups = append(groups, name)

	return h.derive(h.attrs, groups)
}

func (h *redirectHandler) derive(attrs []slog.Attr, groups []string) *redirectHandler {
	n := &redirectHandler{attrs: attrs, groups: groups}
	n.base.Store(h.base.Load())
	n.rebuild()

	return n
}

// wailsLogHandler forwards wails' internal records to the app's sinks but
// floors them at info. A debug run is the app's diagnostics: wails' own debug
// lines (per-request, per-binding chatter) would bury them, while its info
// lines still follow the level like any other record.
type wailsLogHandler struct {
	base slog.Handler
}

func (w wailsLogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= slog.LevelInfo && w.base.Enabled(ctx, level)
}

func (w wailsLogHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level < slog.LevelInfo {
		return nil
	}

	return w.base.Handle(ctx, r)
}

func (w wailsLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return wailsLogHandler{base: w.base.WithAttrs(attrs)}
}

func (w wailsLogHandler) WithGroup(name string) slog.Handler {
	return wailsLogHandler{base: w.base.WithGroup(name)}
}

// logFilePath resolves the file the sink writes to: the user's path, made
// absolute so the panel's field and the log line name the same file, or the
// default molow.log in the config folder.
func logFilePath(path string) (string, error) {
	if path != "" {
		if filepath.IsAbs(path) {
			return path, nil
		}

		return filepath.Abs(path)
	}
	p, err := settingsPath()
	if err != nil {
		return "", err
	}

	return filepath.Join(filepath.Dir(p), "molow.log"), nil
}

// fanoutHandler sends every record to the sinks that take its level. The
// console and the file can sit at different levels, so each is asked before it
// is handed a record.
type fanoutHandler struct {
	console slog.Handler
	file    slog.Handler
}

func (f fanoutHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return f.console.Enabled(ctx, level) || f.file.Enabled(ctx, level)
}

// Handle delivers the record to each sink that takes the level. The console
// gets a clone because Handle implementations may retain the record they are
// given; the file gets the original, which is the last handler that sees it.
func (f fanoutHandler) Handle(ctx context.Context, r slog.Record) error {
	var first error
	if f.console.Enabled(ctx, r.Level) {
		if err := f.console.Handle(ctx, r.Clone()); err != nil {
			first = err
		}
	}
	if f.file.Enabled(ctx, r.Level) {
		if err := f.file.Handle(ctx, r); err != nil && first == nil {
			first = err
		}
	}

	return first
}

func (f fanoutHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return fanoutHandler{console: f.console.WithAttrs(attrs), file: f.file.WithAttrs(attrs)}
}

func (f fanoutHandler) WithGroup(name string) slog.Handler {
	return fanoutHandler{console: f.console.WithGroup(name), file: f.file.WithGroup(name)}
}

// setDefaultLocked rebuilds the default logger from the current state. Tests
// run with no registered console chain, so they get the file alone; an apply
// with nothing to point at leaves the installed default alone.
func setDefaultLocked() {
	var next slog.Handler
	switch {
	case logSink.console != nil && logSink.armed && logSink.fileHandler != nil:
		next = fanoutHandler{console: logSink.console, file: logSink.fileHandler}
	case logSink.console != nil:
		next = logSink.console
	case logSink.armed && logSink.fileHandler != nil:
		next = logSink.fileHandler
	default:
		return
	}
	// The app's default logger is the redirect, so a swap moves the sinks
	// under every logger the app captured; tests without a redirect fall
	// back to a plain SetDefault.
	if r := logRedirect.Load(); r != nil {
		r.set(next)

		return
	}
	slog.SetDefault(slog.New(next))
}

// applyLog points the default logger at the console chain and, when enabled,
// at the log file as well, both at level. A level move rebuilds the console
// chain, so the panel's choice moves the console too, not only the file. The
// swap is atomic, so a record in flight lands in one sink or the other; the
// worst an apply can cost is one record that still held the old logger when
// its file was closed. An apply that changes nothing does not reopen the
// file, so a panel save that touches another setting leaves the sinks alone.
func applyLog(level slog.Level, enabled bool, path string) error {
	logSink.mu.Lock()
	defer logSink.mu.Unlock()

	consoleRebuilt := false
	if logSink.console != nil && level != logSink.level {
		if prev, ok := logSink.console.(*tidyHandler); ok {
			_ = prev.Flush()
		}
		logSink.console = consoleHandler(level)
		consoleRebuilt = true
	}
	logSink.level = level

	if !enabled {
		if logSink.file != nil {
			_ = logSink.file.Close()
			logSink.file = nil
		}
		logSink.fileHandler = nil
		logSink.armed = false
		logSink.path = ""
		setDefaultLocked()

		return nil
	}

	p, err := logFilePath(path)
	if err != nil {
		return err
	}
	// The file handler cannot change its level in place, so a level move or a
	// new path rebuilds it around a fresh open. Nothing moved means the open
	// file stays.
	if logSink.armed && p == logSink.path && level == logSink.fileLevel {
		if consoleRebuilt {
			setDefaultLocked()
		}

		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}

	if logSink.file != nil {
		_ = logSink.file.Close()
	}
	logSink.file = f
	logSink.fileHandler = slog.NewTextHandler(f, &slog.HandlerOptions{Level: level})
	logSink.fileLevel = level
	logSink.armed = true
	logSink.path = p
	setDefaultLocked()
	slog.Info("log file: writing", "path", p)

	return nil
}

// PickLogFileFolder shows the native folder picker for the log file. The file
// keeps its molow.log name in the chosen folder; a custom name is typed into
// the field instead. It queues nothing; storage happens through SetAppSettings.
func (s *PlayerService) PickLogFileFolder() (string, error) {
	app := application.Get()
	if app == nil {
		return "", fmt.Errorf("no application")
	}

	dir, err := app.Dialog.OpenFile().
		SetTitle("Choose a log folder").
		CanChooseDirectories(true).
		CanChooseFiles(false).
		PromptForSingleSelection()
	if err != nil {
		return "", err
	}

	return filepath.Join(dir, "molow.log"), nil
}

// OpenLogFileFolder opens the folder containing the active log file in the
// system file manager, creating it first if it does not exist yet.
func (s *PlayerService) OpenLogFileFolder() error {
	app := application.Get()
	if app == nil {
		return fmt.Errorf("no application")
	}
	s.appSettingsMu.Lock()
	path := s.appSettings.General.LogFile
	s.appSettingsMu.Unlock()
	p, err := logFilePath(path)
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	return app.Env.OpenFileManager(dir, false)
}

// LogFileClear reports what ClearLogFile freed: the log file's size when one
// existed.
type LogFileClear struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// ClearLogFile empties the log file in place, so a press starts the log over
// at zero and the file never goes away. Windows refuses to delete a file a
// handle is open on, so the clear truncates instead of removing it. The
// truncation opens its own handle because the sink's was opened append-only,
// which Windows does not allow to resize. A missing file reports already
// empty.
func (s *PlayerService) ClearLogFile() (LogFileClear, error) {
	removed := LogFileClear{}

	s.appSettingsMu.Lock()
	path := s.appSettings.General.LogFile
	s.appSettingsMu.Unlock()

	p, err := logFilePath(path)
	if err != nil {
		return removed, err
	}

	info, err := os.Stat(p)
	if os.IsNotExist(err) {
		return removed, nil
	}
	if err != nil {
		return removed, err
	}
	removed.Files = 1
	removed.Bytes = info.Size()
	if err := os.Truncate(p, 0); err != nil {
		return removed, err
	}

	logSink.mu.Lock()
	armed := logSink.armed && logSink.path == p
	logSink.mu.Unlock()
	if armed {
		slog.Info("log file: cleared", "bytes", removed.Bytes)
	}

	return removed, nil
}

// applyLogSettings applies the level and the log file from the settings
// document. It runs at startup and on every save, so both follow the panel
// without a restart; a failure only costs the file, never the console.
func (s *PlayerService) applyLogSettings() {
	s.appSettingsMu.Lock()
	enabled := s.appSettings.General.LogFileEnabled
	path := s.appSettings.General.LogFile
	setting := s.appSettings.General.LogLevel
	s.appSettingsMu.Unlock()

	if err := applyLog(resolveLogLevel(setting), enabled, path); err != nil {
		s.log.Warn("log file: could not apply", "error", err)
	}
}
