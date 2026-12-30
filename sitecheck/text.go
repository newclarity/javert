package sitecheck

import (
	"bytes"
	"slices"
	"strings"

	"golang.org/x/net/html"
)

// Texts returns the pieces of text that a page shows, without extra spaces. It
// is the same for a page that was minified.
func Texts(page []byte) (texts []string) {
	var hidden int

	z := html.NewTokenizer(bytes.NewReader(page))
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			break
		}
		t := z.Token()
		isHidden := slices.Contains([]string{"script", "style", "template", "noscript"}, t.Data)
		switch {
		case kind == html.StartTagToken && isHidden:
			hidden++
		case kind == html.EndTagToken && isHidden && hidden > 0:
			hidden--
		case kind == html.TextToken && hidden == 0:
			text := strings.Join(strings.Fields(t.Data), " ")
			if text != "" {
				texts = append(texts, text)
			}
		}
	}
	return texts
}
