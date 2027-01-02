package publish

import (
	"cmp"
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/newclarity/javert/sitecheck"
	"github.com/newclarity/javert/siteurls"
)

// LiveCheck is what Javert knows about whether the changes are online.
type LiveCheck string

const (
	// LiveNone means that Javert does not look.
	LiveNone LiveCheck = "none"
	// LiveWaiting means that it looks from time to time.
	LiveWaiting LiveCheck = "waiting"
	// LiveSeen means that it has seen them.
	LiveSeen LiveCheck = "seen"
	// LiveUnconfirmed means that it gave up. The host may be slow, or change
	// the pages.
	LiveUnconfirmed LiveCheck = "unconfirmed"
)

// liveWaits are the times between looks: about ten minutes in all.
var liveWaits = []time.Duration{10 * time.Second, 10 * time.Second, 15 * time.Second, 15 * time.Second, 20 * time.Second, 30 * time.Second,
	45 * time.Second, 60 * time.Second, 60 * time.Second, 75 * time.Second, 75 * time.Second, 90 * time.Second, 90 * time.Second}

const (
	// maxSigns is how many pages are looked at, and how many texts in each.
	maxSigns = 5
	// tellingText is how long a text is that is hardly there by chance.
	tellingText = 12
	maxLivePage = 8 << 20
	// userAgent says nothing about the user.
	userAgent = "Javert"
)

// sign is how to tell that a page online is the new one.
type sign struct {
	url string
	// there are texts that only the new page has, and gone those that only the
	// old one had.
	there, gone []string
}

// signs works out what to look for in the pages that change.
func (j *job) signs(c *comparison) (signs []sign) {
	var pages []siteurls.Page

	base, err := url.Parse(j.config.BaseURL)
	if err != nil || base.Scheme != "https" && base.Scheme != "http" || base.Host == "" {
		return nil
	}
	seen := map[string]bool{}
	for _, p := range slices.Concat(c.after, c.before) {
		if p.File != "" && p.URL != "" && slices.Contains(c.changed, p.File) && !seen[p.URL] {
			seen[p.URL] = true
			pages = append(pages, p)
		}
	}
	for _, p := range pages {
		if len(signs) == maxSigns {
			break
		}
		old, now := textsAt(j.path(liveFolder), c.base, p), textsAt(c.public, c.base, p)
		s := sign{url: base.Scheme + "://" + base.Host + p.URL, there: only(now, old), gone: only(old, now)}
		if len(s.there) > 0 || len(s.gone) > 0 {
			signs = append(signs, s)
		}
	}
	return signs
}

// textsAt returns the texts of a page in a built site, or nil.
func textsAt(public, base string, p siteurls.Page) []string {
	rest, _ := strings.CutPrefix(plain(p.URL), base)
	file := filepath.Join(public, filepath.FromSlash(rest))
	if rest == "" || strings.HasSuffix(rest, "/") {
		file = filepath.Join(file, "index.html")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	return sitecheck.Texts(data)
}

// only returns the longest texts that are in some and not in others.
func only(some, others []string) (texts []string) {
	all := strings.Join(others, "\n")
	for _, text := range some {
		if len(text) >= tellingText && !strings.Contains(all, text) && !slices.Contains(texts, text) {
			texts = append(texts, text)
		}
	}
	slices.SortStableFunc(texts, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	return texts[:min(maxSigns, len(texts))]
}

// isLive reports whether every page is the new one.
func isLive(ctx context.Context, browser *http.Client, signs []sign) bool {
	return !slices.ContainsFunc(signs, func(s sign) bool {
		text, ok := look(ctx, browser, s.url)
		return !ok || slices.ContainsFunc(s.there, func(part string) bool { return !strings.Contains(text, part) }) ||
			slices.ContainsFunc(s.gone, func(part string) bool { return strings.Contains(text, part) })
	})
}

// look returns the text at a URL. A page that is not there has a text too.
func look(ctx context.Context, browser *http.Client, at string) (text string, ok bool) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, at, nil)
	if err != nil {
		return "", false
	}
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Cache-Control", "no-cache")
	response, err := browser.Do(request)
	if err != nil {
		return "", false
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxLivePage))
	closeErr := response.Body.Close()
	ok = err == nil && closeErr == nil && response.StatusCode < http.StatusInternalServerError
	return strings.Join(sitecheck.Texts(data), "\n"), ok
}

// news is what the user hears in the end: seen, or not.
type news struct {
	seen, unseen string
}

var liveNews = news{
	seen:   " The changes are live now.",
	unseen: " Javert has not seen the changes on the live site yet. That need not mean that something went wrong; look for yourself.",
}

// watch looks at a site until the changes are there.
func (d *Desk) watch(e *filed, signs []sign, n news) {
	for _, wait := range d.waits {
		select {
		case <-time.After(wait):
		case <-d.life.Done():
			return
		}
		if isLive(d.life, d.site.Browser, signs) {
			d.set(e, func(p *Publication) {
				p.Live, p.LiveCheck = true, LiveSeen
				p.Message += n.seen
			})
			return
		}
	}
	d.set(e, func(p *Publication) {
		p.LiveCheck = LiveUnconfirmed
		p.Message += n.unseen
	})
}
