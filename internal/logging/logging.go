// Package logging configures structured logging. Values whose key looks sensitive are redacted
// even if a caller forgets to wrap them in config.Secret.
package logging

import (
	"io"
	"log/slog"
	"strings"
)

var sensitive = []string{"password", "secret", "token", "apikey", "api_key", "authorization", "cookie", "key"}

// New returns a logger writing to w in the given format ("json" or "text") and level.
func New(w io.Writer, format, level string) *slog.Logger {
	var lvl slog.Level
	_ = lvl.UnmarshalText([]byte(level))
	opts := &slog.HandlerOptions{Level: lvl, ReplaceAttr: redact}
	if format == "text" {
		return slog.New(slog.NewTextHandler(w, opts))
	}
	return slog.New(slog.NewJSONHandler(w, opts))
}

func redact(_ []string, a slog.Attr) slog.Attr {
	k := strings.ToLower(a.Key)
	for _, s := range sensitive {
		if strings.Contains(k, s) {
			return slog.String(a.Key, "[redacted]")
		}
	}
	return a
}
