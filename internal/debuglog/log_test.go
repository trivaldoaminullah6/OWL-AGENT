package debuglog

import (
	"os"
	"strings"
	"testing"
)

func TestLoggerDisabledNoOp(t *testing.T) {
	l, err := New(false)
	if err != nil {
		t.Fatalf("New(false): %v", err)
	}
	if l.Enabled() || l.Path() != "" {
		t.Fatalf("expected disabled logger, got enabled=%v path=%q", l.Enabled(), l.Path())
	}
	l.Log("IN", `{"token":"secret"}`)
	if err := l.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestLoggerRedactsTokens(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	l, err := New(true)
	if err != nil {
		t.Fatalf("New(true): %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })

	l.Log("OUT", `{"access_token":"abc123","api_key":"xyz789","normal":"hello"}`)
	_ = l.Close()

	b, err := os.ReadFile(l.Path())
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	got := string(b)
	if strings.Contains(got, "abc123") || strings.Contains(got, "xyz789") {
		t.Fatalf("secret leaked in log: %s", got)
	}
	if !strings.Contains(got, "[REDACTED]") || !strings.Contains(got, `"normal":"hello"`) {
		t.Fatalf("expected redacted placeholder and preserved fields, got: %s", got)
	}
}
