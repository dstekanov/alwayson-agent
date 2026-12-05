package logger

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestNewWithWriterRejectsLevelsOutsideTheFlagSet(t *testing.T) {
	for _, level := range []string{"", "nope", "panic", "disabled", "warning"} {
		_, err := NewWithWriter(level, "json", io.Discard)
		if err == nil {
			t.Fatalf("level %q: expected an error", level)
		}
		if !strings.Contains(err.Error(), "--log-level") {
			t.Fatalf("level %q: error %q does not name --log-level", level, err)
		}
	}
}

func TestNewWithWriterRejectsUnknownFormat(t *testing.T) {
	_, err := NewWithWriter("info", "yaml", io.Discard)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "--log-format") {
		t.Fatalf("error %q does not name --log-format", err)
	}
}

func TestNewWithWriterAcceptsLevelAndFormatCase(t *testing.T) {
	var buf bytes.Buffer
	log, err := NewWithWriter("INFO", "JSON", &buf)
	if err != nil {
		t.Fatal(err)
	}
	log.Info().Msg("hello")
	if !strings.Contains(buf.String(), "hello") {
		t.Fatalf("log output %q", buf.String())
	}
}

func TestNewWithWriterJSONIncludesLevelAndMessage(t *testing.T) {
	var buf bytes.Buffer
	log, err := NewWithWriter("info", "json", &buf)
	if err != nil {
		t.Fatal(err)
	}
	log.Info().Msg("hello")

	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("unmarshal %q: %v", buf.String(), err)
	}
	if rec["level"] != "info" || rec["message"] != "hello" {
		t.Fatalf("record %+v", rec)
	}
	if _, ok := rec["time"].(string); !ok {
		t.Fatalf("record %+v missing time", rec)
	}
}

func TestNewWithWriterConsoleIncludesLevelAndMessage(t *testing.T) {
	var buf bytes.Buffer
	log, err := NewWithWriter("info", "console", &buf)
	if err != nil {
		t.Fatal(err)
	}
	log.Info().Msg("hello")
	got := buf.String()
	if !strings.Contains(got, "INF") || !strings.Contains(got, "hello") {
		t.Fatalf("console output %q", got)
	}
}

func TestInfoLevelHidesDebugAndShowsWarn(t *testing.T) {
	var buf bytes.Buffer
	log, err := NewWithWriter("info", "json", &buf)
	if err != nil {
		t.Fatal(err)
	}
	log.Debug().Msg("hidden-debug")
	log.Warn().Msg("shown-warn")
	got := buf.String()
	if strings.Contains(got, "hidden-debug") {
		t.Fatalf("debug was logged: %s", got)
	}
	if !strings.Contains(got, "shown-warn") {
		t.Fatalf("warn was dropped: %s", got)
	}
}
