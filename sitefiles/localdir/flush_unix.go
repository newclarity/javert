//go:build unix

package localdir

import (
	"os"
	"syscall"
)

// flush hands a file or folder to the drive. The drive may still hold it in
// its own cache; the next full flush, File.Sync, empties that for all files.
// On macOS that is far cheaper than a full flush for each.
func flush(f *os.File) error {
	return syscall.Fsync(int(f.Fd()))
}

const canFlushDirs = true
