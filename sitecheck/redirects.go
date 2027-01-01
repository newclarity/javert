package sitecheck

import (
	"path"
	"slices"
	"strings"
)

// forwards returns where each old address leads on the site's own host. It is
// about the pages that Hugo makes for aliases, and the rules for the host.
func (s *Site) forwards() (to map[string]string) {
	to = map[string]string{}
	for _, r := range s.redirects {
		at, ok := s.target(s.base, r.to)
		if r.to != "" && ok && trimmed(at) != trimmed(r.start) {
			to[trimmed(r.start)] = at
		}
	}
	for _, p := range s.pages {
		at, ok := s.target(p.url, p.to)
		if p.forward && p.to != "" && ok {
			to[trimmed(p.url)] = at
		}
		if !p.forward {
			// Hosts give a page that is there, whatever the rules say.
			delete(to, trimmed(p.url))
		}
	}
	return to
}

// trimmed is the same for an address with and without a slash at the end.
func trimmed(address string) string { return strings.TrimSuffix(address, "/") }

// astray returns what is wrong with where each old address leads.
func (s *Site) astray() (wrong map[string]string) {
	wrong = map[string]string{}
	to := s.forwards()
	for from, next := range to {
		seen := []string{from}
		for {
			after, goesOn := to[trimmed(next)]
			if slices.Contains(seen, trimmed(next)) {
				wrong[from] = "It leads in a circle, by way of " + to[from] + "."
				break
			}
			if !goesOn {
				found, inside := s.has(next)
				if inside && !found {
					wrong[from] = "It leads to " + next + ", and nothing is there."
				}
				break
			}
			seen = append(seen, trimmed(next))
			next = after
		}
	}
	return wrong
}

// redirects finds old addresses that lead nowhere.
func redirects(old, now *Site) (problems []Problem) {
	var before map[string]string

	if old != nil {
		before = old.astray()
	}
	for from, message := range now.astray() {
		_, had := before[from]
		p := NewProblem(Redirects, from)
		if path.Ext(from) == "" {
			from += "/"
		}
		p.URL, p.Message = from, message
		p.New = old != nil && !had
		p.Serious = p.New
		problems = append(problems, p)
	}
	return problems
}
