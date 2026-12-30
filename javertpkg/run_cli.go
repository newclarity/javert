// Package javertpkg runs the javert command line.
package javertpkg

import (
	"context"
	"errors"

	"github.com/mikeschinkel/go-cliutil"
	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/javertpkg/javert"
	_ "github.com/newclarity/javert/javertpkg/javertcmds"
)

// RunCLI runs one command line, given without the program's name, and returns
// the process exit code.
func RunCLI(words []string) (code int) {
	return Run(context.Background(), words, nil)
}

// Run is RunCLI with a context that can stop the command, and with other
// streams than the process's own unless io is nil.
func Run(ctx context.Context, words []string, io dt.StdIO) (code int) {
	var err error
	var runner *cliutil.CmdRunner

	err = cliutil.Initialize()
	if err != nil {
		cliutil.Stderrf("Error: %v\n", err)
		code = cliutil.ExitInitializationError
		goto end
	}
	if io == nil {
		io = dt.NewDefaultStdIO()
	}
	runner = cliutil.NewCmdRunner(cliutil.CmdRunnerArgs{
		AppInfo: javert.AppInfo(),
		Context: ctx,
		Options: javert.NewOptions,
		IO:      io,
	})
	err = runner.Run(words)
	if err != nil && !errors.Is(err, cliutil.ErrOmitUserNotify) {
		cliutil.NewWriter(&cliutil.WriterArgs{IO: io, Verbosity: cliutil.LowVerbosity}).Errorf("Error: %v\n", err)
	}
	code = cliutil.ExitCode(err)
end:
	return code
}
