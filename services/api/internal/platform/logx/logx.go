// Package logx configures the process-wide structured logger (log/slog).
package logx

import (
	"log/slog"
	"os"
	"strings"
)

// New returns a JSON logger in staging/prod and a human-readable text logger in dev.
func New(appEnv, level string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lvl}
	var h slog.Handler
	if appEnv == "dev" || appEnv == "test" {
		h = slog.NewTextHandler(os.Stdout, opts)
	} else {
		h = slog.NewJSONHandler(os.Stdout, opts)
	}
	return slog.New(h).With("service", "bookmyseat-api")
}
