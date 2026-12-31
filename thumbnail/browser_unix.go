//go:build unix

package thumbnail

import (
	"errors"
	"os/exec"
	"syscall"
)

// lowPriority is how much a browser stays behind other programs, from 0 to 19.
const lowPriority = 10

// alone puts a command in a process group, to end it with all that it starts.
func alone(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// endGroup ends a process group at once. A browser that hangs ignores anything
// less, and its profile is thrown away.
func endGroup(pid int) (err error) {
	err = syscall.Kill(-pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		err = nil
	}
	return err
}

func slowDown(pid int) error {
	return syscall.Setpriority(syscall.PRIO_PGRP, pid, lowPriority)
}
