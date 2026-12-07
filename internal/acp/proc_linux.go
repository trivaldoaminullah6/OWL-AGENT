//go:build linux

package acp

import (
	"os/exec"

	"owl-agent/internal/backend"
)

// EnableSubreaper marks the current process as a child subreaper so any
// grandchild process that escapes its PGID gets reparented to owl.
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
