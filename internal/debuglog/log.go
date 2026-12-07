package debuglog

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

// redactRe masks sensitive token/secret values in JSON-RPC payloads before logging.
var redactRe = regexp.MustCompile(`(?i)("(?:token|access_token|refresh_token|api_key|apikey|authorization|cookie|secret)"\s*:\s*)"[^"]*"`)

// Logger writes timestamped, redacted debug records to a file when enabled.
type Logger struct {
	mu      sync.Mutex
	file    *os.File
	path    string
	enabled bool
}

// New creates a Logger. When enabled is false, it returns a no-op logger.
func New(enabled bool) (*Logger, error) {
	if !enabled {
		return &Logger{}, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve home dir for debug log: %w", err)
	}
	dir := filepath.Join(home, ".local", "state", "owl")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create debug log dir: %w", err)
	}
	name := fmt.Sprintf("debug-%s.log", time.Now().Format("20060102-150405"))
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open debug log %s: %w", path, err)
	}
	return &Logger{file: f, path: path, enabled: true}, nil
}

// Path returns the active log file path, or "" if logging is disabled.
func (l *Logger) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// Enabled reports whether file logging is active.
func (l *Logger) Enabled() bool {
	return l != nil && l.enabled
}

// Log writes a tagged line (e.g. "IN", "OUT", "STDERR", "TUI") with redaction.
func (l *Logger) Log(direction, line string) {
	if l == nil || !l.enabled {
		return
	}
	sanitized := redactRe.ReplaceAllString(line, `$1"[REDACTED]"`)
	ts := time.Now().Format(time.RFC3339Nano)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_, _ = fmt.Fprintf(l.file, "%s [%s] %s\n", ts, direction, sanitized)
	}
}

// Close closes the underlying log file if open.
func (l *Logger) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}
