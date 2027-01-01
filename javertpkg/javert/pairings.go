package javert

import (
	"io"
	"os"
	"time"

	"golang.org/x/term"

	"github.com/newclarity/javert/internal/clipboard"
	"github.com/newclarity/javert/localapi"
	"github.com/newclarity/javert/pairing"
)

// Pair prints a code for the browser extension, and copies it if a person is
// there to read that.
func Pair(args Args) (err error) {
	var info localapi.Info
	var running bool
	var code pairing.Code
	copied := "It could not be copied to the clipboard, so type it.\n"
	enter := "Type"

	folder, err := args.Options.Folder()
	if err != nil {
		goto end
	}
	// The code says which port the service is on, so it must be running.
	info, running, err = localapi.Running(folder)
	if err != nil {
		goto end
	}
	if !running {
		err = NewErr(ErrNotRunning)
		goto end
	}
	if info.Place == 0 {
		err = NewErr(ErrStartingUp)
		goto end
	}
	code, err = pairing.NewDesk(folder, "").NewCode(info.Place)
	if err != nil {
		goto end
	}
	switch {
	case args.Writer.Quiet(), !isTerminal(args.Writer.Writer()):
		// A script reads this, and the clipboard is the user's.
		copied = ""
	case clipboard.Copy(args.Context, code.Text) == nil:
		copied = "It is on the clipboard, ready to paste.\n"
		enter = "Paste"
	}
	args.Writer.Printf(`Your code is  %s
%s
1. In your browser, open the Javert extension.
2. Choose to pair it with this computer.
3. %s the code there.

It works once, until %s. Give it to nobody: it lets a browser on this
computer read and change your sites.
`, code.Text, copied, enter, code.Expires.Local().Format("15:04"))
end:
	return err
}

func isTerminal(w io.Writer) bool {
	file, ok := w.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}

// ListPairings prints the browsers that were paired.
func ListPairings(args Args) (err error) {
	var pairings []pairing.Pairing
	var rows [][]any

	folder, err := args.Options.Folder()
	if err != nil {
		goto end
	}
	pairings, err = pairing.NewDesk(folder, "").Pairings()
	if err != nil {
		goto end
	}
	if len(pairings) == 0 {
		args.Writer.Printf("Nothing is paired yet. Pair a browser with `javert pair`.\n")
		goto end
	}
	for _, p := range pairings {
		used := "yes"
		if !p.Used {
			used = "no"
		}
		rows = append(rows, []any{p.ID, p.Name, p.Created.Local().Format(time.DateTime), used, p.Origin})
	}
	err = printTable(args.Writer, []any{"ID", "NAME", "PAIRED", "USED", "EXTENSION"}, rows)
end:
	return err
}

// RemovePairing ends a pairing. A running service notices at once.
func RemovePairing(args Args, id string) (err error) {
	var p pairing.Pairing

	folder, err := args.Options.Folder()
	if err != nil {
		goto end
	}
	p, err = pairing.NewDesk(folder, "").Remove(id)
	if err != nil {
		goto end
	}
	args.Writer.Printf("%s can no longer use Javert.\n", p.Name)
end:
	return err
}
