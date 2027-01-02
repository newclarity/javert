package publish

import (
	"strings"
	"testing"
)

func TestDropAnalytics(t *testing.T) {
	const before, after = "<!doctype html><head><script src=/js/site.js></script>", "<script>site()</script></head><body>x"
	gtm := `<script>(function(w,d,s,l,i){w[l]=w[l]||[];w[l].push({'gtm.start':new Date().getTime(),event:'gtm.js'});var f=d.getElementsByTagName(s)[0],j=d.createElement(s);j.src='https://www.googletagmanager.com/gtm.js?id='+i;f.parentNode.insertBefore(j,f);})(window,document,'script','dataLayer','GTM-X');</script>`
	for _, script := range []string{
		`<script defer src=https://static.cloudflareinsights.com/beacon.min.js data-cf-beacon='{"token": "x"}'></script>`,
		`<script data-cf-beacon='{"token":"x"}' src="https://static.cloudflareinsights.com/beacon.min.js/v123"></script>`,
		`<SCRIPT async SRC="//www.googletagmanager.com/gtag/js?id=G-X&amp;l=y"></SCRIPT>`,
		`<script src="https://www.google-analytics.com/analytics.js"></script>`,
		`<script defer data-domain="x.test" src="https://plausible.io/js/script.js"></script>`,
		`<script data-goatcounter="https://x.goatcounter.com/count" async src="//gc.zgo.at/count.js"></script>`,
		`<script src="https://cdn.x.matomo.cloud/x/container.js"></script>`,
		`<script src="/stats/matomo.js"></script>`,
		gtm,
		`<noscript><iframe src="https://www.googletagmanager.com/ns.html?id=GTM-X" height="0"></iframe></noscript>`,
	} {
		if got := string(dropAnalytics([]byte(before + script + after))); got != before+after {
			t.Errorf("%s\nleaves %s", script, got)
		}
	}
	for _, other := range []string{
		`<script src="https://cdn.x.test/beacon.min.js"></script>`,
		`<script src="https://plausible.io.x.test/js/script.js"></script>`,
		`<script src="https://plausible.io/widget.js"></script>`,
		`<script>var s = "https://static.cloudflareinsights.com/beacon.min.js"; menu()</script>`,
		strings.Replace(gtm, "(window,", strings.Repeat(" menu();", maxSnippet/8)+"(window,", 1),
		`<noscript><link rel=stylesheet href=/a.css></noscript>`,
		`<!-- <script src="https://plausible.io/js/script.js"></script> -->`,
		`<pre>&lt;script src="https://plausible.io/js/script.js"&gt;</pre>`,
		`<script>"</scr" + "ipt>"</script>`,
	} {
		if got := string(dropAnalytics([]byte(before + other + after))); got != before+other+after {
			t.Errorf("%s\nbecomes %s", other, got)
		}
	}
}

func TestStagingHasNoAnalytics(t *testing.T) {
	const script = `<script defer src="https://static.cloudflareinsights.com/beacon.min.js"></script>`
	f := newStaging(t, "", map[string]string{
		"layouts/all.html": strings.Replace(document, "</head>", script+"<script src=/menu.js></script></head>", 1),
		"static/_headers":  "/fonts/*\n  Cache-Control: max-age=99",
	})
	f.save("content/a.md", "---\ntitle: A2\n---\n")
	f.stages()
	if got := f.pushed("a/index.html"); strings.Contains(got, "cloudflareinsights") || !strings.Contains(got, "<script src=/menu.js></script>") {
		t.Errorf("%s", got)
	}
	if got := f.pushed("_headers"); got != "/*\n  X-Robots-Tag: noindex\n\n/fonts/*\n  Cache-Control: max-age=99" {
		t.Errorf("_headers is %s", got)
	}
}
