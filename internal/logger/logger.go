package logger

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/rs/zerolog"
)

// NewWithWriter builds a zerolog logger from the --log-level and --log-format values.
// level must be trace, debug, info, warn, or error. format must be json or console.
// Comparison is case-insensitive. w receives every record that passes the level.
func NewWithWriter(level, format string, w io.Writer) (zerolog.Logger, error) {
	parsed, err := parseLevel(level)
	if err != nil {
		return zerolog.Logger{}, err
	}
	out, err := writer(format, w)
	if err != nil {
		return zerolog.Logger{}, err
	}

	// zerolog reads this package global when it formats a timestamp.
	zerolog.TimeFieldFormat = time.RFC3339
	return zerolog.New(out).Level(parsed).With().Timestamp().Logger(), nil
}

func parseLevel(level string) (zerolog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "trace", "debug", "info", "warn", "error":
	default:
		return zerolog.NoLevel, fmt.Errorf("invalid --log-level %q (want trace, debug, info, warn, or error)", level)
	}
	parsed, err := zerolog.ParseLevel(strings.ToLower(strings.TrimSpace(level)))
	if err != nil {
		return zerolog.NoLevel, fmt.Errorf("invalid --log-level %q (want trace, debug, info, warn, or error)", level)
	}
	return parsed, nil
}

func writer(format string, w io.Writer) (io.Writer, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "json":
		return w, nil
	case "console":
		return zerolog.ConsoleWriter{Out: w, TimeFormat: time.RFC3339}, nil
	default:
		return nil, fmt.Errorf("invalid --log-format %q (want json or console)", format)
	}
}
