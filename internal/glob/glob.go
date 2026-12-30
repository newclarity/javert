// Package glob matches slash-separated paths against patterns in which * and
// ? stay within one folder name and ** spans any number of them.
package glob

import (
	"regexp"
	"strings"
)

// Set is a list of patterns.
type Set []*regexp.Regexp

// Compile reads patterns. Every pattern is valid; characters other than * and
// ? stand for themselves.
func Compile(patterns []string) (set Set) {
	for _, p := range patterns {
		set = append(set, compile(p))
	}
	return set
}

// Match reports whether any pattern matches the whole path.
func (s Set) Match(path string) (matched bool) {
	for _, re := range s {
		if re.MatchString(path) {
			matched = true
			break
		}
	}
	return matched
}

func compile(pattern string) *regexp.Regexp {
	sb := strings.Builder{}
	sb.WriteString(`\A`)
	for pattern = strings.TrimPrefix(pattern, "/"); pattern != ""; {
		switch {
		case strings.HasPrefix(pattern, "**/"):
			sb.WriteString(`(?:.*/)?`)
			pattern = pattern[3:]
		case strings.HasPrefix(pattern, "**"):
			sb.WriteString(`.*`)
			pattern = pattern[2:]
		case pattern[0] == '*':
			sb.WriteString(`[^/]*`)
			pattern = pattern[1:]
		case pattern[0] == '?':
			sb.WriteString(`[^/]`)
			pattern = pattern[1:]
		default:
			end := strings.IndexAny(pattern, "*?")
			if end < 0 {
				end = len(pattern)
			}
			sb.WriteString(regexp.QuoteMeta(pattern[:end]))
			pattern = pattern[end:]
		}
	}
	sb.WriteString(`\z`)
	return regexp.MustCompile(sb.String())
}
