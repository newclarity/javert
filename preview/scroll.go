package preview

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// scrollScript keeps the reader's place when a preview is loaded again. The
// page that has the preview in a frame cannot, since it is on another host.
//
//go:embed scroll.js
var scrollScript []byte

// scrollPath is where the previews' own address has the script. It is a file,
// since a page's Content-Security-Policy more often allows that.
const scrollPath = "/_javert/scroll.js"

const policyHeader = "Content-Security-Policy"

// headTag and beforeHead find the place for the script: at the start of the
// head, before a policy in a meta tag, which only counts for what is after it.
var headTag = regexp.MustCompile(`(?i)<head(\s[^>]*)?>`)
var beforeHead = regexp.MustCompile(`(?i)^\s*(<!--.*?-->\s*)*(<!doctype[^>]*>)?\s*(<html(\s[^>]*)?>)?`)

func serveScroll(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// If this fails, the browser went away.
	_, _ = w.Write(scrollScript)
}

// wantsPage reports whether a browser asks for a page to show, and not for a
// piece of HTML that a script of the page puts somewhere.
func wantsPage(r *http.Request) bool {
	return r.Method == http.MethodGet && slices.Contains([]string{"", "document", "iframe", "frame"}, r.Header.Get("Sec-Fetch-Dest"))
}

// scrolling adds the script to a page of HTML on its way to the browser. Other
// replies go through as they are.
type scrolling struct {
	http.ResponseWriter
	// host is where the previews are, as in http://localhost:1234.
	host    string
	started bool
	code    int
	// page holds what was written, if it is a page.
	page *bytes.Buffer
}

func (s *scrolling) WriteHeader(code int) {
	h := s.Header()
	kind, _, _ := mime.ParseMediaType(h.Get("Content-Type"))
	if s.started {
		return
	}
	s.started, s.code = true, code
	if code == http.StatusOK && kind == "text/html" && h.Get("Content-Encoding") == "" {
		s.page = &bytes.Buffer{}
		return
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *scrolling) Write(data []byte) (n int, err error) {
	if !s.started {
		s.WriteHeader(http.StatusOK)
	}
	if s.page != nil {
		return s.page.Write(data)
	}
	return s.ResponseWriter.Write(data)
}

// finish sends the page, if it was one.
func (s *scrolling) finish() {
	var page []byte
	var nonce string

	if s.page == nil {
		return
	}
	h := s.Header()
	nonce = rand.Text()
	for i, policy := range h.Values(policyHeader) {
		h[policyHeader][i] = allowScript(policy, s.host+scrollPath, nonce)
	}
	page = addScript(s.page.Bytes(), `<script src="`+scrollPath+`" nonce="`+nonce+`"></script>`)
	h.Set("Content-Length", strconv.Itoa(len(page)))
	h.Del("ETag")
	h.Del("Accept-Ranges")
	s.ResponseWriter.WriteHeader(s.code)
	// If this fails, the browser went away.
	_, _ = s.ResponseWriter.Write(page)
}

func addScript(page []byte, script string) []byte {
	var at int

	head := headTag.FindIndex(page)
	switch {
	case head != nil:
		at = head[1]
	default:
		at = beforeHead.FindIndex(page)[1]
	}
	return slices.Concat(page[:at], []byte(script), page[at:])
}

// allowScript adds one script to what a policy allows, and nothing else.
func allowScript(header, url, nonce string) string {
	policies := strings.Split(header, ",")
	for i, policy := range policies {
		directives := strings.Split(policy, ";")
		// The first of these that is there decides about script files.
		at := -1
		for _, name := range []string{"script-src-elem", "script-src", "default-src"} {
			at = slices.IndexFunc(directives, func(d string) bool {
				fields := strings.Fields(d)
				return len(fields) > 0 && strings.EqualFold(fields[0], name)
			})
			if at >= 0 {
				break
			}
		}
		if at < 0 {
			continue
		}
		sources := strings.Fields(directives[at])
		allowed := slices.DeleteFunc(slices.Clone(sources[1:]), func(s string) bool { return strings.EqualFold(s, "'none'") })
		extra := url
		if slices.ContainsFunc(allowed, func(s string) bool { return strings.EqualFold(s, "'strict-dynamic'") }) {
			// Then no URL counts. Elsewhere a nonce could switch off what the
			// policy allows inline.
			extra = "'nonce-" + nonce + "'"
		}
		allowed = append(allowed, extra)
		if strings.EqualFold(sources[0], "default-src") {
			directives = append(directives, " script-src-elem "+strings.Join(allowed, " "))
		} else {
			directives[at] = " " + sources[0] + " " + strings.Join(allowed, " ")
		}
		policies[i] = strings.TrimSpace(strings.Join(directives, ";"))
	}
	return strings.Join(policies, ", ")
}
