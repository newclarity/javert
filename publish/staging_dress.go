package publish

import (
	"bytes"
	"errors"
	"html"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	htmlparse "golang.org/x/net/html"
)

const (
	// stagingStyle and stagingMark are the files that Javert adds.
	stagingStyle = "javert-staging.css"
	stagingMark  = "javert-staging.txt"

	homePage = "https://javert.app"

	noindexTag = `<meta name="robots" content="noindex">`
	styleTag   = `<link rel="stylesheet" href="/` + stagingStyle + `">`

	// allowRobots lets crawlers in, since one that may not read a page does not
	// see that it should not be listed.
	allowRobots = "User-agent: *\nDisallow:\n"
)

// styles are for the banner alone. It is a part of the page and moves it down, so
// that it covers nothing. The style is in a file because a site can forbid styles
// in its pages.
const styles = `#javert-staging, #javert-staging * {
  all: revert !important;
}
#javert-staging {
  display: block !important;
  box-sizing: border-box !important;
  flex: none !important;
  grid-column: 1 / -1 !important;
  margin: 0 !important;
  padding: 8px 16px !important;
  background: #ffe08a !important;
  color: #1c1c1c !important;
  font: 400 16px/1.4 system-ui, sans-serif !important;
  text-align: center !important;
}
#javert-staging a {
  color: inherit !important;
  text-decoration: underline !important;
}
#javert-staging a:focus-visible {
  outline: 2px solid #1c1c1c !important;
  outline-offset: 2px !important;
}
`

func bannerFor(liveHost string) string {
	title := "Staging site"
	if liveHost != "" {
		title += " for " + html.EscapeString(liveHost)
	}
	return `<div id="javert-staging" role="region" aria-label="About this staging site">` + title +
		`. This is for review before publishing and may change. Made with <a href="` + homePage + `">Javert</a>.</div>`
}

// dress makes the pages that Hugo built into those of a staging site: each says
// what it is, asks not to be listed by search engines, and counts no visitors.
func dress(public, banner, host string) (err error) {
	var headers []byte

	files := map[string]string{stagingStyle: styles, "robots.txt": allowRobots, ".nojekyll": ""}
	err = filepath.WalkDir(public, func(name string, e fs.DirEntry, err error) error {
		var data []byte

		if err != nil || !e.Type().IsRegular() {
			return err
		}
		switch strings.ToLower(filepath.Ext(name)) {
		case ".html", ".htm":
			data, err = os.ReadFile(name)
			if err == nil {
				err = os.WriteFile(name, dressPage(dropAnalytics(data), banner), 0o600)
			}
		case ".xml":
			if isSitemap(e.Name()) {
				err = os.Remove(name)
			}
		}
		return err
	})
	if err != nil {
		goto end
	}
	err = os.Remove(filepath.Join(public, hostFile))
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		goto end
	}
	if !strings.HasSuffix(host, sharedHost) {
		files[hostFile] = host + "\n"
	}
	headers, err = os.ReadFile(filepath.Join(public, headersFile))
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		goto end
	}
	files[headersFile] = noindexHeader
	if len(headers) > 0 {
		// The site's own rules stay. Some hosts read only so many of them.
		files[headersFile] += "\n" + string(headers)
	}
	for name, text := range files {
		err = os.WriteFile(filepath.Join(public, name), []byte(text), 0o600)
		if err != nil {
			goto end
		}
	}
end:
	return err
}

const (
	// headersFile has HTTP headers, for hosts that read one.
	headersFile = "_headers"
	// noindexHeader says for every file what the tag says for a page.
	noindexHeader = "/*\n  X-Robots-Tag: noindex\n"
)

// hostFile says which host GitHub Pages serves a site on.
const hostFile = "CNAME"

func isSitemap(name string) bool {
	return strings.EqualFold(name, "sitemap.xml")
}

// inHead are the elements that come before the visible part of a page.
var inHead = []string{"base", "link", "meta", "noscript", "script", "style", "template", "title"}

// closed are those of them that have an end tag.
var closed = []string{"noscript", "script", "style", "template", "title"}

// dressPage adds the tags to the head of a page, and the banner at the start of
// its body. Everything else stays as it is, byte for byte. Hugo may have left
// out the tags of the head and the body, as HTML allows.
func dressPage(page []byte, banner string) []byte {
	var head, body, at int
	var isDocument, leadsAway, inBody bool
	var within string
	var out bytes.Buffer

	if bytes.HasPrefix(bytes.TrimSpace(bytes.TrimPrefix(page, []byte("\xef\xbb\xbf"))), []byte("<?xml")) {
		// A feed can have the name of a page.
		return page
	}
	body = -1
	z := htmlparse.NewTokenizer(bytes.NewReader(page))
	for body < 0 {
		kind := z.Next()
		if kind == htmlparse.ErrorToken {
			break
		}
		raw := z.Raw()
		start, end := at, at+len(raw)
		at = end
		blank := kind == htmlparse.TextToken && len(bytes.TrimSpace(raw)) == 0
		name, more := z.TagName()
		tag := string(name)
		switch {
		case within != "":
			// Whatever is in an element of the head is not the body.
			if kind == htmlparse.EndTagToken && tag == within {
				within = ""
			}
		case kind == htmlparse.DoctypeToken:
			isDocument, head = true, end
		case kind == htmlparse.CommentToken, blank:
		case kind == htmlparse.StartTagToken && (tag == "html" || tag == "head"):
			isDocument, head = true, end
		case kind == htmlparse.EndTagToken && tag == "head":
			inBody = true
		case kind == htmlparse.StartTagToken && tag == "body":
			isDocument, body = true, end
		case !inBody && slices.Contains(inHead, tag):
			isDocument = isDocument || tag == "title"
			leadsAway = leadsAway || tag == "meta" && refreshes(z, more)
			if kind == htmlparse.StartTagToken && slices.Contains(closed, tag) {
				within = tag
			}
		default:
			body = start
		}
	}
	if body < 0 {
		body = len(page)
	}
	out.Write(page[:head])
	out.WriteString(noindexTag)
	if isDocument && !leadsAway {
		out.WriteString(styleTag)
	}
	out.Write(page[head:body])
	if isDocument && !leadsAway {
		out.WriteString(banner)
	}
	out.Write(page[body:])
	return out.Bytes()
}

// refreshes reports whether a meta element sends the browser elsewhere. Nobody
// reads such a page.
func refreshes(z *htmlparse.Tokenizer, more bool) (yes bool) {
	var key, value []byte

	for more {
		key, value, more = z.TagAttr()
		yes = yes || string(key) == "http-equiv" && strings.EqualFold(string(value), "refresh")
	}
	return yes
}
