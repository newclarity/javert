//go:build !unix

package localdir

import (
	"os"
)

func flush(f *os.File) error {
	return f.Sync()
}

// Windows cannot flush a folder, and does not need to.
const canFlushDirs = false
