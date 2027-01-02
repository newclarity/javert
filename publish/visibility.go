package publish

import (
	"context"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// Visibility is who can read a repository.
type Visibility string

const (
	Private Visibility = "private"
	Public  Visibility = "public"
	// Hidden means that nobody can tell.
	Hidden Visibility = "unknown"
)

const visibilityWait = 15 * time.Second

// SourceBrowser returns a client for finding out who can read a repository. It
// has no sign-in to offer, and follows a host to no other scheme.
func SourceBrowser() *http.Client {
	return &http.Client{Timeout: visibilityWait, CheckRedirect: func(r *http.Request, before []*http.Request) error {
		if r.URL.Scheme != "https" || len(before) > 5 {
			return http.ErrUseLastResponse
		}
		return nil
	}}
}

// folderVisibility is who can read a repository that is a folder on this computer,
// or one that it has in reach. Only a Javert that was built for tests has another
// answer.
var folderVisibility = func() Visibility { return Private }

// visibilityOf finds out whether anybody can read the repository at an address,
// by asking for it as somebody without an account. Git itself is not used, since
// the user's settings can make it sign in all the same.
func visibilityOf(ctx context.Context, browser *http.Client, address string) Visibility {
	var response *http.Response

	at, ok := webAddress(address)
	if at == "" && ok {
		return folderVisibility()
	}
	if !ok || browser == nil {
		return Hidden
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, at+"/info/refs?service=git-upload-pack", nil)
	if err != nil {
		return Hidden
	}
	request.Header.Set("User-Agent", userAgent)
	response, err = browser.Do(request)
	if err != nil {
		return Hidden
	}
	err = response.Body.Close()
	isGit := strings.HasPrefix(response.Header.Get("Content-Type"), "application/x-git-upload-pack")
	switch {
	case err != nil:
		return Hidden
	case response.StatusCode == http.StatusOK && isGit:
		return Public
	case response.StatusCode == http.StatusUnauthorized && response.Header.Get("WWW-Authenticate") != "":
		// The host has such repositories here, and wants to know who asks.
		return Private
	}
	return Hidden
}

// webAddress returns the address that a browser would use for a repository. It is
// "" for a folder, and ok is false if there is none.
func webAddress(address string) (at string, ok bool) {
	var u *url.URL
	var err error

	short := hostAndPath.FindStringSubmatch(address)
	switch {
	case filepath.IsAbs(address):
		ok = true
		goto end
	case !strings.Contains(address, "://") && short != nil:
		u = &url.URL{Host: short[1], Path: "/" + strings.TrimPrefix(short[2], "/")}
	default:
		u, err = url.Parse(address)
		if err != nil {
			goto end
		}
	}
	switch u.Scheme {
	case "file":
		ok = true
		goto end
	case "ssh", "git", "git+ssh":
		// Its port is not that of the web.
		u.Host = u.Hostname()
	case "", "https", "http":
	default:
		goto end
	}
	u.Scheme, u.User, u.RawQuery, u.Fragment = "https", nil, "", ""
	if u.Host == "" || strings.Trim(u.Path, "/") == "" {
		goto end
	}
	u.Path = strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), ".git") + ".git"
	at, ok = u.String(), true
end:
	return at, ok
}
