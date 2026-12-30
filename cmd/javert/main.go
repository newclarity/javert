// Command javert runs the service that the browser extension uses to manage
// Hugo sites on this computer, and sets it up.
package main

import (
	"os"

	"github.com/newclarity/javert/javertpkg"
)

func main() {
	os.Exit(javertpkg.RunCLI(os.Args[1:]))
}
