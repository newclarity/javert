// Package owner makes sure that the person at the keyboard is the computer's
// user, by having the system ask for Touch ID or the password. Javert never
// sees either.
package owner

import (
	"context"
	_ "embed"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

var (
	ErrNotConfirmed = errors.New("it was not confirmed that you are this computer's user")
	ErrCannotAsk    = errors.New("the system cannot ask who you are")
)

// Check asks, and returns nil only if the answer was right.
type Check func(ctx context.Context, reason string) error

type contextKey struct{}

// With returns a context in which another check is used, for tests. There is
// deliberately no setting for it.
func With(ctx context.Context, check Check) context.Context {
	return context.WithValue(ctx, contextKey{}, check)
}

// Confirm asks the computer's user to show who they are. reason completes the
// sentence "Javert is trying to …".
func Confirm(ctx context.Context, reason string) (err error) {
	check := replacement(ctx)
	switch {
	case check != nil:
		err = check(ctx, reason)
	case runtime.GOOS == "darwin":
		err = askMac(ctx, reason, "")
	default:
		err = askSudo(ctx)
	}
	return err
}

// ConfirmOnScreen is Confirm for a program without a terminal: the system shows a
// window, or the error is ErrCannotAsk.
func ConfirmOnScreen(ctx context.Context, reason string) (err error) {
	check := replacement(ctx)
	switch {
	case check != nil:
		err = check(ctx, reason)
	case runtime.GOOS == "darwin":
		err = askMac(ctx, reason, "")
	default:
		err = NewErr(ErrCannotAsk)
	}
	return err
}

// standIn answers in place of the user in a Javert that was built for tests. In
// any other it is nil, and nothing can set it.
var standIn Check

func replacement(ctx context.Context) (check Check) {
	check, replaced := ctx.Value(contextKey{}).(Check)
	if !replaced {
		check = standIn
	}
	return check
}

//go:embed confirm.js
var macScript string

// askMac has macOS ask for Touch ID, an Apple Watch or the password.
func askMac(ctx context.Context, reason, mode string) (err error) {
	var out []byte
	var answer string

	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-", reason, mode)
	cmd.Stdin = strings.NewReader(macScript)
	out, err = cmd.Output()
	if err != nil {
		err = NewErr(ErrCannotAsk, err)
		goto end
	}
	answer = strings.TrimSpace(string(out))
	if answer != "yes" {
		err = NewErr(ErrNotConfirmed, "reason", strings.TrimPrefix(answer, "no: "))
	}
end:
	return err
}

// askSudo has sudo ask for the password, even if it was given a moment ago.
func askSudo(ctx context.Context) (err error) {
	var cmd *exec.Cmd

	_, err = exec.LookPath("sudo")
	if err != nil {
		err = NewErr(ErrCannotAsk, err)
		goto end
	}
	cmd = exec.CommandContext(ctx, "sudo", "--reset-timestamp", "--validate")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = cmd.Run()
	if err != nil {
		err = NewErr(ErrNotConfirmed, err)
	}
end:
	return err
}
