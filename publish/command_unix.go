//go:build unix

package publish

import (
	"os/exec"
	"syscall"
)

// alone makes a command stop with everything that it started.
func alone(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
}

// shell returns the program that runs the commands in a site's settings.
func shell(command string) []string { return []string{"/bin/sh", "-c", command} }
