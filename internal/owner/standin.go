//go:build javerttest

package owner

import (
	"context"
	"os"
)

// StandInEnv names the variable with the answer: yes, no or cannot. It means
// something only in a Javert that was built for tests, with -tags javerttest.
const StandInEnv = "JAVERT_TEST_OWNER"

func init() {
	standIn = func(context.Context, string) (err error) {
		switch os.Getenv(StandInEnv) {
		case "yes":
		case "no":
			err = NewErr(ErrNotConfirmed)
		default:
			err = NewErr(ErrCannotAsk)
		}
		return err
	}
}
