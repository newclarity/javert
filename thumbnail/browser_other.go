//go:build !unix

package thumbnail

import (
	"os"
	"os/exec"
)

func alone(*exec.Cmd) {}

func endGroup(pid int) (err error) {
	var process *os.Process

	process, err = os.FindProcess(pid)
	if err == nil {
		err = process.Kill()
	}
	return err
}

func slowDown(int) error { return nil }
