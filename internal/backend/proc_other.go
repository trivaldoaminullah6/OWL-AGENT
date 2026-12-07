//go:build !linux

package backend

import (
	"fmt"
	"os/exec"
	"syscall"
	"time"
)

// EnableSubreaper is a no-op on non-Linux platforms.
func EnableSubreaper() error {
	return nil
}

// ConfigureCmd configures cmd to run in its own process group.
func ConfigureCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true,
	}
}

// StartCommandLocked starts cmd and waits on it in a dedicated goroutine.
func StartCommandLocked(cmd *exec.Cmd) (int, <-chan error, error) {
	if err := cmd.Start(); err != nil {
		return 0, nil, fmt.Errorf("start %s: %w", cmd.Path, err)
	}
	pgid := cmd.Process.Pid
	if g, err := syscall.Getpgid(cmd.Process.Pid); err == nil {
		pgid = g
	}
	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
		close(waitCh)
	}()
	return pgid, waitCh, nil
}

// KillProcessGroup terminates the process group pgid with SIGTERM followed by SIGKILL.
func KillProcessGroup(pgid int) {
	if pgid <= 0 {
		return
	}
	if err := syscall.Kill(-pgid, syscall.SIGTERM); err == syscall.ESRCH {
		return
	}
	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(-pgid, 0); err == syscall.ESRCH {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
}
