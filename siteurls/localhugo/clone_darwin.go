package localhugo

import (
	"os"

	"golang.org/x/sys/unix"
)

// clone copies a folder without copying what is in its files, which takes next
// to no time. done is false if the disk cannot do that, and then there is
// nothing at to.
func clone(from, to string) (done bool, err error) {
	done = unix.Clonefile(from, to, unix.CLONE_NOFOLLOW) == nil
	if !done {
		err = os.RemoveAll(to)
	}
	return done, err
}
