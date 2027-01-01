// Package clipboard puts text on the clipboard, with the program that the
// system has for it.
package clipboard

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

var (
	ErrNoProgram = errors.New("there is no program that can copy to the clipboard")
	ErrNotCopied = errors.New("the text could not be copied to the clipboard")
)

// patience is how long a program may take. Some hang when there is no desktop.
const patience = 2 * time.Second

// Copy puts text on the clipboard. Only if it returns nil is the text there.
func Copy(ctx context.Context, text string) error {
	return copyWith(ctx, programs(runtime.GOOS), text, patience)
}

// programs returns the commands that copy their standard input on a system,
// the best one first.
func programs(system string) (commands [][]string) {
	switch system {
	case "darwin":
		commands = [][]string{{"pbcopy"}}
	case "windows":
		commands = [][]string{{"clip.exe"}}
	default:
		commands = [][]string{
			{"wl-copy"},
			{"xclip", "-selection", "clipboard"},
			{"xsel", "--clipboard", "--input"},
		}
	}
	return commands
}

// copyWith copies with the first of the commands that is installed. The text
// goes through standard input, as others can see a program's arguments.
func copyWith(ctx context.Context, commands [][]string, text string, limit time.Duration) (err error) {
	var cmd *exec.Cmd

	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for _, words := range commands {
		path, lookErr := exec.LookPath(words[0])
		if lookErr != nil {
			continue
		}
		cmd = exec.CommandContext(ctx, path, words[1:]...)
		break
	}
	if cmd == nil {
		err = NewErr(ErrNoProgram)
		goto end
	}
	cmd.Stdin = strings.NewReader(text)
	// Something it started could keep its input open.
	cmd.WaitDelay = limit
	err = cmd.Run()
	if err != nil {
		err = NewErr(ErrNotCopied, "program", cmd.Path, err)
	}
end:
	return err
}
