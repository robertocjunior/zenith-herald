package logger

import (
	"io"
	"log/slog"
	"os"
	"strings"
)

var sensitiveKeyFragments = []string{
	"password",
	"secret",
	"token",
	"authorization",
	"cookie",
	"private_key",
}

// New cria um logger estruturado baseado em log/slog com redação automática de campos sensíveis.
func New(level, format string) *slog.Logger {
	return NewWithWriter(os.Stdout, level, format)
}

// NewWithWriter cria um logger estruturado escrevendo em w (útil para testes).
func NewWithWriter(w io.Writer, level, format string) *slog.Logger {
	var slogLevel slog.Level
	switch strings.ToLower(level) {
	case "debug":
		slogLevel = slog.LevelDebug
	case "warn":
		slogLevel = slog.LevelWarn
	case "error":
		slogLevel = slog.LevelError
	default:
		slogLevel = slog.LevelInfo
	}

	opts := &slog.HandlerOptions{
		Level:       slogLevel,
		ReplaceAttr: redactSensitiveAttr,
	}

	var handler slog.Handler
	if strings.EqualFold(format, "text") {
		handler = slog.NewTextHandler(w, opts)
	} else {
		handler = slog.NewJSONHandler(w, opts)
	}

	return slog.New(handler)
}

func redactSensitiveAttr(_ []string, a slog.Attr) slog.Attr {
	lowerKey := strings.ToLower(a.Key)
	if lowerKey == "pat" || strings.HasSuffix(lowerKey, "_pat") {
		return slog.String(a.Key, "[REDACTED]")
	}
	for _, frag := range sensitiveKeyFragments {
		if strings.Contains(lowerKey, frag) {
			return slog.String(a.Key, "[REDACTED]")
		}
	}
	return a
}
