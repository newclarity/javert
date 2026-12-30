// Package javertcmds declares javert's commands. Each is a thin shim over a
// function in package javert.
package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

func argsOf(args cliutil.HandleArgs) javert.Args {
	return javert.Args{
		Context: args.Context,
		Options: args.OptionsAs[*javert.Options](),
		Writer:  args.Writer,
		Input:   args.IO.Input(),
	}
}
