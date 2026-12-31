package javert

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/localapi"
)

// Args is what each command needs.
type Args struct {
	Context context.Context
	Options *Options
	Writer  cliutil.Writer
	// Input is where the user answers questions.
	Input io.Reader
}

// Serve runs the service until the user or the system stops it.
func Serve(args Args) (err error) {
	var service *localapi.Service
	var looks bool

	ctx, cancel := signal.NotifyContext(args.Context, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	folder, err := args.Options.Folder()
	if err != nil {
		goto end
	}
	looks, err = liveCheck()
	if err != nil {
		goto end
	}
	service, err = localapi.Start(localapi.Args{
		Folder:      folder,
		Logger:      slog.New(slog.NewTextHandler(args.Writer.ErrWriter(), nil)),
		NoLiveCheck: !looks,
		Browser:     os.Getenv(BrowserEnv),
	})
	if err != nil {
		goto end
	}
	args.Writer.Printf("Javert is running at %s. Press Ctrl+C to stop it.\n", service.Origin())
	err = service.Run(ctx)
end:
	return err
}
