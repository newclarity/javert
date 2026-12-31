package javert

import (
	"cmp"
	"os"
	"strings"

	"github.com/mikeschinkel/go-cliutil"
	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/userstate"
)

// StateDirEnv names the environment variable that says where Javert keeps
// its own files.
const StateDirEnv = "JAVERT_STATE_DIR"

// LiveCheckEnv names the environment variable that, set to off, keeps the
// service from looking at the live site after it published. It is for trying
// Javert on a copy of a site, whose address is that of the real one.
const LiveCheckEnv = "JAVERT_LIVE_CHECK"

// BrowserEnv names the environment variable with the Chromium browser that makes
// the pictures of home pages. Without it one is looked for, and off means none.
const BrowserEnv = "JAVERT_BROWSER"

const stateDirFlag = "state-dir"

var _ cliutil.Options = (*Options)(nil)

// Options are javert's global flags.
type Options struct {
	*cliutil.GlobalOptions
	stateDir string
}

// NewOptions builds a fresh Options value for each run.
func NewOptions() cliutil.Options {
	return &Options{
		GlobalOptions: cliutil.NewGlobalOptions(cliutil.GlobalOptionsArgs{
			Omit: []string{cliutil.TimeoutFlagName, cliutil.DryRunFlagName, cliutil.ForceFlagName},
		}),
	}
}

// FlagDefs declares javert's own global flags.
func (o *Options) FlagDefs() []cliutil.FlagDef {
	return []cliutil.FlagDef{
		{Name: stateDirFlag, Usage: "Folder for Javert's own files; default $" + StateDirEnv + ", or else ~/.config/javert", String: &o.stateDir},
	}
}

// Folder opens the folder for Javert's own files: the one the flag names, or
// the environment variable, or else ~/.config/javert.
func (o *Options) Folder() (folder *userstate.Folder, err error) {
	var dir dt.DirPath

	dir, err = stateDir(cmp.Or(o.stateDir, os.Getenv(StateDirEnv)))
	if err != nil {
		goto end
	}
	folder, err = userstate.Open(dir)
end:
	return folder, err
}

func stateDir(chosen string) (dir dt.DirPath, err error) {
	var home string

	dir = dt.DirPath(chosen)
	if dir != "" {
		goto end
	}
	home, err = os.UserHomeDir()
	if err != nil {
		err = NewErr(ErrNoHome, err)
		goto end
	}
	dir = dt.DirPathJoin3(home, ".config", ConfigSlug)
end:
	return dir, err
}

// liveCheck reports whether the service may look at the live site. A value
// that is not understood is an error: whoever sets it wants to be sure that
// nobody looks.
func liveCheck() (on bool, err error) {
	value := os.Getenv(LiveCheckEnv)
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "on", "true", "1":
		on = true
	case "off", "false", "0":
	default:
		err = NewErr(ErrBadLiveCheck, "value", value)
	}
	return on, err
}
