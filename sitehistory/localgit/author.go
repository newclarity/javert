package localgit

import (
	"cmp"
	"context"
	"os/user"
	"strings"
)

// Author returns the name in Git's settings for the site, or else that of the
// computer's user. Anyone can set it to anything, so it is only a label.
func (s Source) Author(ctx context.Context) (name string, err error) {
	var out []byte
	var u *user.User

	// Git fails if there is no name, or if it is not installed.
	out, err = s.run(ctx, nil, "config", "--get", "user.name")
	name = strings.TrimSpace(string(out))
	if err == nil && name != "" {
		goto end
	}
	u, err = user.Current()
	if err != nil {
		goto end
	}
	name = cmp.Or(strings.TrimSpace(u.Name), u.Username)
end:
	return name, err
}
