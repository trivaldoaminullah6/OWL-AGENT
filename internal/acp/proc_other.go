//go:build !linux

package acp

import (
	"os/exec"

	"owl-agent/internal/backend"
)

// EnableSubreaper is a no-op on non-Linux platforms.
func EnableSubreaper() error {
	return backend.EnableSubreaper()
}

func configureCmd(cmd *exec.Cmd) {
	backend.ConfigureCmd(cmd)
}

func startCommandLocked(cmd *exec.Cmd) (int, <-chan error, error) {
	return backend.StartCommandLocked(cmd)
}

func killProcessGroup(pgid int) {
	backend.KillProcessGroup(pgid)
}
