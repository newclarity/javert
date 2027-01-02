package publish

import (
	"bytes"
	"net/url"
	"slices"
	"strings"

	htmlparse "golang.org/x/net/html"
)

// tracker is the address of a script that counts visitors. host can start with a
// dot, for every host below it, and path is how the path starts.
type tracker struct {
	host, path string
}

// trackers are the services that Javert knows. Visits to a staging site say
// nothing about the live one. Keep the list in docs/api.md the same.
var trackers = []tracker{
	{"static.cloudflareinsights.com", "/beacon"},
	{"www.googletagmanager.com", "/"},
	{"www.google-analytics.com", "/"},
	{"ssl.google-analytics.com", "/"},
	{"plausible.io", "/js/"},
	{"cloud.umami.is", "/"},
	{"gc.zgo.at", "/"},
	{"cdn.usefathom.com", "/"},
	{"scripts.simpleanalyticscdn.com", "/"},
	{"static.hotjar.com", "/"},
	{"www.clarity.ms", "/tag/"},
	{".matomo.cloud", "/"},
}

// trackerFiles are names of scripts that a site can have on its own host.
var trackerFiles = []string{"matomo.js", "piwik.js"}

// snippets are parts of the short scripts that a service has the user paste into
// a page. All parts of one have to be there.
var snippets = [][]string{
	{"gtm.start", "googletagmanager.com/gtm.js"},
	{"GoogleAnalyticsObject", "google-analytics.com/analytics.js"},
	{"_hjSettings", "static.hotjar.com/"},
	{"clarity", "www.clarity.ms/tag/"},
	{"_paq", "matomo.js"},
	{"_paq", "piwik.js"},
}

// maxSnippet is longer than any of them. A longer script does something else too.
const maxSnippet = 1500

// counts reports whether the script at an address is one of trackers.
func counts(src string) bool {
	u, err := url.Parse(strings.TrimSpace(src))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	name := u.Path[strings.LastIndexByte(u.Path, '/')+1:]
	return slices.Contains(trackerFiles, name) || slices.ContainsFunc(trackers, func(t tracker) bool {
		onHost := host == t.host || strings.HasPrefix(t.host, ".") && strings.HasSuffix(host, t.host)
		return onHost && strings.HasPrefix(u.Path, t.path)
	})
}

func isSnippet(script []byte) bool {
	return len(script) <= maxSnippet && slices.ContainsFunc(snippets, func(parts []string) bool {
		return !slices.ContainsFunc(parts, func(part string) bool { return !bytes.Contains(script, []byte(part)) })
	})
}

// dropAnalytics returns a page without the scripts that count visitors. All other
// scripts stay as they are, byte for byte.
func dropAnalytics(page []byte) []byte {
	var out bytes.Buffer
	var at, kept, from, inside int
	var open string
	var drop bool

	z := htmlparse.NewTokenizer(bytes.NewReader(page))
	for {
		kind := z.Next()
		if kind == htmlparse.ErrorToken {
			break
		}
		start := at
		at += len(z.Raw())
		name, more := z.TagName()
		tag := string(name)
		switch {
		case kind == htmlparse.StartTagToken && open == "" && (tag == "script" || tag == "noscript"):
			open, from, inside = tag, start, at
			drop = tag == "script" && counts(sourceOf(z, more))
		case kind == htmlparse.EndTagToken && tag == open && open != "":
			text := page[inside:start]
			drop = drop || open == "script" && isSnippet(text) || open == "noscript" && isTagManagerFrame(text)
			if drop {
				out.Write(page[kept:from])
				kept = at
			}
			open, drop = "", false
		}
	}
	out.Write(page[kept:])
	return out.Bytes()
}

// isTagManagerFrame recognizes what Google Tag Manager has for browsers without
// scripts.
func isTagManagerFrame(text []byte) bool {
	return len(text) <= maxSnippet && bytes.Contains(text, []byte("<iframe")) && bytes.Contains(text, []byte("googletagmanager.com/ns.html"))
}

func sourceOf(z *htmlparse.Tokenizer, more bool) (src string) {
	var key, value []byte

	for more {
		key, value, more = z.TagAttr()
		if string(key) == "src" {
			src = string(value)
			break
		}
	}
	return src
}
