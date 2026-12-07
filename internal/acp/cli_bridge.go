package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// UsageReport matches `agy usage --json`.
type UsageReport struct {
	Status  string `json:"status"`
	Command struct {
		Name string    `json:"name"`
		Data UsageData `json:"data"`
	} `json:"command"`
}

type UsageData struct {
	Description string       `json:"description"`
	Groups      []UsageGroup `json:"groups"`
}

type UsageGroup struct {
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Buckets     []UsageBucket `json:"buckets"`
}

type UsageBucket struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Description       string  `json:"description"`
	Window            string  `json:"window"`
	RemainingFraction float64 `json:"remaining_fraction"`
	ResetTime         string  `json:"reset_time"`
}

// FetchUsage runs `agy usage --json` as a fallback/quota source.
func FetchUsage(ctx context.Context, agyPath string) (*UsageReport, error) {
	out, err := runCLI(ctx, agyPath, "usage", "--json")
	if err != nil {
		return nil, fmt.Errorf("run %s usage --json: %w", agyPath, err)
	}
	return ParseUsageJSON(out)
}

// ParseUsageJSON decodes the JSON payload from `agy usage --json`.
func ParseUsageJSON(data []byte) (*UsageReport, error) {
	var rep UsageReport
	if err := json.Unmarshal(bytes.TrimSpace(data), &rep); err != nil {
		return nil, fmt.Errorf("parse agy usage json: %w", err)
	}
	if rep.Status != "" && rep.Status != "SUCCESS" {
		return nil, fmt.Errorf("agy usage returned status %q", rep.Status)
	}
	return &rep, nil
}

// FetchModels runs `agy models` as a fallback model list source.
func FetchModels(ctx context.Context, agyPath string) ([]ModelInfo, error) {
	out, err := runCLI(ctx, agyPath, "models")
	if err != nil {
		return nil, fmt.Errorf("run %s models: %w", agyPath, err)
	}
	return ParseModelsText(string(out)), nil
}

func runCLI(ctx context.Context, bin string, args ...string) ([]byte, error) {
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
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

// ParseModelsText strips spinner artifacts and parses `<modelId> <name>` lines.
func ParseModelsText(raw string) []ModelInfo {
	normalized := strings.ReplaceAll(raw, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	var models []ModelInfo
	seen := make(map[string]struct{})
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, "Fetching available models") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		id := fields[0]
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		name := strings.TrimSpace(strings.TrimPrefix(line, id))
		models = append(models, ModelInfo{ModelID: id, Name: name})
	}
	return models
}
