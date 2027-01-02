package publish

import (
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/newclarity/javert/engine"
)

// transports are the ways to reach a repository that staging may use. Git knows
// others that run a command.
const transports = "https:ssh:file"

// hostAndPath matches the short form of an SSH address, as in git@host:path.
var hostAndPath = regexp.MustCompile(`^(?:[A-Za-z0-9_][A-Za-z0-9._-]*@)?([A-Za-z0-9][A-Za-z0-9.-]*):([^:\s][^\s]*)$`)

// sharedHost is the domain on which GitHub Pages gives every account a host. Such
// a host needs no CNAME file.
const sharedHost = ".github.io"

// StagingURL reads the address of a staging site. It has to be the top of a
// host of its own, since many sites have links that start there. The error is
// ErrStagingURL, with what is wrong as its "reason".
func StagingURL(text string) (u *url.URL, err error) {
	var reason string

	u, err = url.Parse(text)
	switch {
	case err != nil:
		reason = "it cannot be read"
	case u.Scheme != "https":
		reason = "it has to start with https://"
	case u.User != nil:
		reason = "it may not have a user name or a password"
	case u.Hostname() == "":
		reason = "it has no host"
	case strings.Trim(u.Path, "/") != "":
		reason = "it may not have a folder, as links that start at the top of the site would break there; use a host of its own, such as staging.example.com"
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		reason = "it may not have anything after the host"
	}
	if reason != "" {
		u, err = nil, NewErr(ErrStagingURL, "reason", reason)
		goto end
	}
	u.Host, u.Path = strings.ToLower(u.Host), "/"
end:
	return u, err
}

// CheckStagingRepository returns ErrStagingRepository, with what is wrong as its
// "reason", if Git could take the text for something else than the address of a
// repository, or if it has a secret in it.
func CheckStagingRepository(text string) (err error) {
	var u *url.URL
	var reason string

	switch {
	case text == "":
		reason = "it is empty"
	case strings.HasPrefix(text, "-"):
		reason = "it may not start with a dash"
	case strings.ContainsFunc(text, func(r rune) bool { return r < ' ' || r == 0x7f }):
		reason = "it has characters that an address cannot have"
	case filepath.IsAbs(text):
	case strings.Contains(text, "::"):
		reason = "Javert does not use addresses that run a command"
	case strings.Contains(text, "://"):
		u, err = url.Parse(text)
		switch {
		case err != nil:
			reason = "it cannot be read"
		case u.Scheme == "file":
		case u.Scheme != "https" && u.Scheme != "ssh":
			reason = "it has to start with https:// or ssh://, or look like git@github.com:name/repository.git"
		case u.Hostname() == "" || strings.HasPrefix(u.Hostname(), "-"):
			reason = "it has no host"
		case u.Scheme == "https" && u.User != nil:
			reason = "it may not have a user name, a password or a token, as the settings are kept in the site's repository"
		case strings.Trim(u.Path, "/") == "":
			reason = "it does not say which repository"
		}
	case !hostAndPath.MatchString(text):
		reason = "it has to start with https:// or ssh://, or look like git@github.com:name/repository.git"
	}
	if reason != "" {
		err = NewErr(ErrStagingRepository, "reason", reason)
	}
	return err
}

// MissingStaging returns the names of the settings that staging still needs.
func MissingStaging(s engine.StagingSettings) (missing []string) {
	missing = []string{}
	if s.URL == "" {
		missing = append(missing, "url")
	}
	if s.Repository == "" {
		missing = append(missing, "repository")
	}
	return missing
}

// sameRepository reports whether two addresses are of one repository, however
// each is written.
func sameRepository(a, b string) bool {
	return placeOf(a) == placeOf(b)
}

// placeOf returns the host and the path of a repository's address.
func placeOf(address string) (place string) {
	var u *url.URL
	var err error

	short := hostAndPath.FindStringSubmatch(address)
	switch {
	case filepath.IsAbs(address):
		place = localPlace(address)
		goto end
	case !strings.Contains(address, "://") && short != nil:
		place = short[1] + "/" + short[2]
	default:
		u, err = url.Parse(address)
		if err != nil {
			place = address
			goto end
		}
		if u.Scheme == "file" {
			place = localPlace(u.Path)
			goto end
		}
		place = u.Hostname() + "/" + u.Path
	}
	// Git hosts do not tell capitals apart.
	place = strings.ToLower(strings.TrimSuffix(path.Clean(place), ".git"))
end:
	return place
}

func localPlace(name string) string {
	real, err := filepath.EvalSymlinks(name)
	if err != nil {
		real = filepath.Clean(name)
	}
	return strings.TrimSuffix(real, ".git")
}

// bareHost returns a host without the www that often leads to the same site.
func bareHost(host string) string {
	return strings.TrimPrefix(strings.ToLower(host), "www.")
}
