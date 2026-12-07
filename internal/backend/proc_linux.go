//go:build linux

package backend

import (
	"fmt"
	"os/exec"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// EnableSubreaper marks the current process as a child subreaper so any
// grandchild process that escapes its PGID gets reparented to owl.
func EnableSubreaper() error {
	return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0)
}

// ConfigureCmd configures cmd to run in its own process group with Linux Pdeathsig.
func ConfigureCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid:   true,
		Pdeathsig: syscall.SIGKILL,
	}
}

// StartCommandLocked starts cmd on a locked OS thread and keeps that goroutine
// alive calling cmd.Wait() so Linux Pdeathsig only fires if owl itself dies,
// not when a starter goroutine exits.
func StartCommandLocked(cmd *exec.Cmd) (int, <-chan error, error) {
	type startRes struct {
		pgid int
		err  error
	}
	started := make(chan startRes, 1)
	waitCh := make(chan error, 1)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		if err := cmd.Start(); err != nil {
			started <- startRes{err: err}
			close(waitCh)
			return
		}
		pgid := cmd.Process.Pid
		if g, err := syscall.Getpgid(cmd.Process.Pid); err == nil {
			pgid = g
		}
		started <- startRes{pgid: pgid}
		waitCh <- cmd.Wait()
		close(waitCh)
	}()

	res := <-started
	if res.err != nil {
		return 0, nil, fmt.Errorf("start %s: %w", cmd.Path, res.err)
	}
	return res.pgid, waitCh, nil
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
