package detect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"owl-agent/internal/config"
)

// DefaultTimeout limits how long each CLI probe may run during startup or refresh.
const DefaultTimeout = 15 * time.Second

// Status represents the availability and authentication state of a CLI backend.
type Status string

const (
	StatusChecking        Status = "checking"
	StatusMissing         Status = "missing"
	StatusUnauthenticated Status = "unauthenticated"
	StatusReady           Status = "ready"
	StatusTimeout         Status = "timeout"
)

// ToolStatus summarizes detection results for one backend CLI.
type ToolStatus struct {
	ID          string
	Name        string
	Status      Status
	BinPath     string
	Version     string
	Message     string
	InstallHint string
	AuthHint    string
	CheckedAt   time.Time
}

// Selectable reports whether the tool can still be selected or auto-started.
func (s ToolStatus) Selectable() bool {
	return s.Status == StatusReady || (s.Status == StatusTimeout && (s.BinPath != "" || s.Version != ""))
}

// InitialCheckingStatuses returns placeholder statuses shown immediately at startup
// before parallel detection completes.
func InitialCheckingStatuses() []ToolStatus {
	return []ToolStatus{
		{
			ID:          "antigravity",
			Name:        "antigravity-cli",
			Status:      StatusChecking,
			Message:     "checking...",
			InstallHint: "Pasang Antigravity CLI (`agy`) secara manual lalu pastikan ada di PATH.",
			AuthHint:    "Jalankan `agy` dan selesaikan login akun terlebih dahulu.",
		},
		{
			ID:          "claude",
			Name:        "claude-cli",
			Status:      StatusChecking,
			Message:     "checking...",
			InstallHint: "Pasang Claude Code CLI (`claude`) secara manual lalu pastikan ada di PATH.",
			AuthHint:    "Jalankan `claude` / `claude auth login` di terminal terlebih dahulu.",
		},
	}
}

// DetectAll probes Antigravity and Claude CLIs in parallel with DefaultTimeout per CLI.
func DetectAll(ctx context.Context, cfg config.Config, agyFlag, claudeFlag string) []ToolStatus {
	return DetectAllWithTimeout(ctx, DefaultTimeout, cfg, agyFlag, claudeFlag)
}

// DetectAllWithTimeout probes both CLIs in parallel with an explicit per-CLI timeout.
func DetectAllWithTimeout(ctx context.Context, timeout time.Duration, cfg config.Config, agyFlag, claudeFlag string) []ToolStatus {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	results := make([]ToolStatus, 2)
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		cctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		results[0] = detectAntigravity(cctx, cfg, agyFlag)
	}()

	go func() {
		defer wg.Done()
		cctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		results[1] = detectClaude(cctx, cfg, claudeFlag)
	}()

	wg.Wait()
	return results
}

func detectAntigravity(ctx context.Context, cfg config.Config, agyFlag string) ToolStatus {
	st := ToolStatus{
		ID:          "antigravity",
		Name:        "antigravity-cli",
		InstallHint: "Pasang Antigravity CLI (`agy`) secara manual lalu pastikan ada di PATH.",
		AuthHint:    "Jalankan `agy` dan login akun terlebih dahulu.",
		CheckedAt:   time.Now(),
	}

	binPath, err := config.ResolveAgyPath(agyFlag, cfg)
	if err != nil {
		st.Status = StatusMissing
		st.Message = "belum terpasang"
		return st
	}
	st.BinPath = binPath

	verOut, verErr, verr := runCmd(ctx, binPath, "--version")
	if isTimeoutErr(ctx, verr) {
		st.Status = StatusTimeout
		st.Message = "timeout saat cek versi agy"
		return st
	}
	st.Version = firstLine(firstNonEmpty(verOut, verErr))

	out, errOut, aerr := runCmd(ctx, binPath, "usage", "--json")
	if isTimeoutErr(ctx, aerr) {
		st.Status = StatusTimeout
		st.Message = "timeout saat cek status agy"
		return st
	}
	if aerr != nil {
		st.Status = StatusUnauthenticated
		st.Message = classifyAuthMsg(firstNonEmpty(errOut, out), aerr, "belum login atau sesi agy tidak aktif")
		return st
	}

	var parsed struct {
		Status string `json:"status"`
	}
	if jerr := json.Unmarshal([]byte(out), &parsed); jerr == nil && parsed.Status != "" && parsed.Status != "SUCCESS" {
		st.Status = StatusUnauthenticated
		st.Message = fmt.Sprintf("status agy: %s", parsed.Status)
		return st
	}

	st.Status = StatusReady
	st.Message = "ready"
	return st
}

func detectClaude(ctx context.Context, cfg config.Config, claudeFlag string) ToolStatus {
	st := ToolStatus{
		ID:          "claude",
		Name:        "claude-cli",
		InstallHint: "Pasang Claude Code CLI (`claude`) secara manual lalu pastikan ada di PATH.",
		AuthHint:    "Jalankan `claude auth login` di terminal terlebih dahulu.",
		CheckedAt:   time.Now(),
	}

	binPath, err := config.ResolveClaudePath(claudeFlag, cfg)
	if err != nil {
		st.Status = StatusMissing
		st.Message = "belum terpasang"
		return st
	}
	st.BinPath = binPath

	verOut, verErr, verr := runCmd(ctx, binPath, "--version")
	if isTimeoutErr(ctx, verr) {
		st.Status = StatusTimeout
		st.Message = "timeout saat cek versi claude"
		return st
	}
	st.Version = firstLine(firstNonEmpty(verOut, verErr))

	out, errOut, aerr := runCmd(ctx, binPath, "auth", "status")
	if isTimeoutErr(ctx, aerr) {
		st.Status = StatusTimeout
		st.Message = "timeout saat cek login claude"
		return st
	}
	if aerr != nil {
		st.Status = StatusUnauthenticated
		st.Message = classifyAuthMsg(firstNonEmpty(errOut, out), aerr, "belum login claude")
		return st
	}

	var authParsed struct {
		LoggedIn *bool `json:"loggedIn"`
	}
	if jerr := json.Unmarshal([]byte(out), &authParsed); jerr == nil && authParsed.LoggedIn != nil && !*authParsed.LoggedIn {
		st.Status = StatusUnauthenticated
		st.Message = "belum login claude"
		return st
	}

	st.Status = StatusReady
	st.Message = "ready"
	return st
}

func runCmd(ctx context.Context, bin string, args ...string) (string, string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	cmd.WaitDelay = 500 * time.Millisecond
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String()), err
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func isTimeoutErr(ctx context.Context, err error) bool {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return true
	}
	return err != nil && errors.Is(err, context.DeadlineExceeded)
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l != "" {
			return l
		}
	}
	return ""
}

func classifyAuthMsg(out string, err error, fallback string) string {
	low := strings.ToLower(out)
	if strings.Contains(low, "login") || strings.Contains(low, "auth") || strings.Contains(low, "token") {
		return firstLine(out)
	}
	if out != "" {
		return firstLine(out)
	}
	if err != nil {
		return fallback
	}
	return fallback
}
