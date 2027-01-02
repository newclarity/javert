//go:build javerttest

package publish

import "os"

// VisibilityEnv names the variable that says who can read a repository that is a
// folder on this computer: public, private or unknown. It means something only in
// a Javert that was built for tests, with -tags javerttest.
const VisibilityEnv = "JAVERT_TEST_VISIBILITY"

func init() {
	folderVisibility = func() Visibility {
		switch v := Visibility(os.Getenv(VisibilityEnv)); v {
		case Public, Hidden:
			return v
		}
		return Private
	}
}
