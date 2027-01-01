package sitecheck

import "testing"

func TestRedirects(t *testing.T) {
	to := func(address string) string {
		return `<meta http-equiv="refresh" content="0; url=https://x.test` + address + `">`
	}
	files := map[string]string{
		"new/index.html":    "x",
		"good/index.html":   to("/new/"),
		"twice/index.html":  to("/good/"),
		"dead/index.html":   to("/none/"),
		"old.html":          to("/none/"),
		"a/index.html":      to("/b/"),
		"b/index.html":      to("/a/"),
		"away/index.html":   `<meta http-equiv="refresh" content="0; url=https://y.test/none/">`,
		"ruled/index.html":  to("/rule"),
		"spaced/index.html": to("/caf%C3%A9/"),
		"café/index.html":   "x",
		"_redirects": "/rule /new/ 301\n/slash /slash/\n/gone /nothing/\n/all/* /nothing/:splat\n/all2/:x /nothing/\n" +
			"/new /nothing/\n/out https://y.test/none/\n/th%C3%A9 /new/\n",
	}
	now := build(t, "https://x.test/", files)
	if !now.Has("/thé") || !now.Has("/thé/") {
		t.Error("a rule that is escaped does not count")
	}
	check(t, "redirects", redirects(nil, now),
		"old redirects /a/ It leads in a circle, by way of /b/.", "old redirects /b/ It leads in a circle, by way of /a/.",
		"old redirects /dead/ It leads to /none/, and nothing is there.", "old redirects /gone/ It leads to /nothing/, and nothing is there.",
		"old redirects /old.html It leads to /none/, and nothing is there.")
	files["new/index.html"] = to("/none/")
	problems := redirects(now, build(t, "https://x.test/", files))
	added := 0
	for _, p := range problems {
		if p.New && p.Serious {
			added++
		}
	}
	// Those that led to /new/, and that address and the rules to it.
	if added != 6 {
		t.Errorf("%d are new: %v", added, lines(problems))
	}
}
