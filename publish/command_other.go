//go:build !unix

package publish

import (
	"os/exec"
)

func alone(*exec.Cmd) {}

func shell(command string) []string { return []string{"cmd", "/c", command} }
