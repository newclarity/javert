package pagelinks

import (
	"slices"
	"strings"
	"testing"
)

var moves = []Move{
	{From: "/tags/ajax/", To: "/tags/what-now/"},
	{From: "/tags/caf%C3%A9/", To: "/tags/gr%C3%B6%C3%9Fe/"},
	{From: "/tags/c++/", To: "/tags/cpp/"},
}

func TestRewrite(t *testing.T) {
	const old, now = "/tags/ajax/", "/tags/what-now/"
	r := NewRewriter("https://site.test/", "/", moves)
	for _, tt := range []struct {
		name, body string
		// want is empty if nothing may change.
		want   string
		unsure bool
	}{
		{name: "inline", body: "See [it](/tags/ajax/).\n", want: "See [it](/tags/what-now/).\n"},
		{name: "without the slash", body: "[a](/tags/ajax)", want: "[a](/tags/what-now)"},
		{name: "query and fragment", body: "[a](/tags/ajax/?x=1&y=2#z) [b](/tags/ajax#z)", want: "[a](/tags/what-now/?x=1&y=2#z) [b](/tags/what-now#z)"},
		{name: "title and brackets", body: `[a](</tags/ajax/> "/tags/ajax/") ![i](/tags/ajax/ 'x')`, want: `[a](</tags/what-now/> "/tags/ajax/") ![i](/tags/what-now/ 'x')`},
		{name: "absolute", body: "[a](https://site.test/tags/ajax/) [b](http://SITE.test/tags/ajax) [c](//site.test/tags/ajax/#z)",
			want: "[a](https://site.test/tags/what-now/) [b](http://SITE.test/tags/what-now) [c](//site.test/tags/what-now/#z)"},
		{name: "another host", body: "[a](https://other.test/tags/ajax/) [b](https://my.site.test/tags/ajax/) [c](https://site.test.evil/tags/ajax/)"},
		{name: "reference", body: "[a][1] and [two]\n\n[1]: /tags/ajax/ \"t\"\n[two]: <https://site.test/tags/ajax>\n",
			want: "[a][1] and [two]\n\n[1]: /tags/what-now/ \"t\"\n[two]: <https://site.test/tags/what-now>\n"},
		{name: "reference nobody uses", body: "Text.\n\n[1]: /tags/ajax/\n", want: "Text.\n\n[1]: /tags/what-now/\n"},
		{name: "bare address", body: "At https://site.test/tags/ajax/. Or <https://site.test/tags/ajax/>, too.", want: "At https://site.test/tags/what-now/. Or <https://site.test/tags/what-now/>, too."},
		{name: "text of a link", body: "[/tags/ajax/](/tags/ajax/)", want: "[/tags/ajax/](/tags/what-now/)"},
		{name: "only mentioned", body: "The address /tags/ajax/ was used.\n"},
		{name: "longer addresses", body: "[a](/tags/ajax/page/2/) [b](/tags/ajax-2/) [c](/x/tags/ajax/) [d](/tags/ajax.html) [e](/tags/ajax/index.xml) [f](../tags/ajax/)"},
		{name: "inline code", body: "`[a](/tags/ajax/)` and ``<a href=\"/tags/ajax/\">``"},
		{name: "code blocks", body: "```md\n[a](/tags/ajax/)\n```\n\n    [b](/tags/ajax/)\n\n~~~\n<a href=\"/tags/ajax/\">\n~~~\n"},
		{name: "code beside a link", body: "`/tags/ajax/` [a](/tags/ajax/)\n\n- x\n\n  ```\n  [a](/tags/ajax/)\n  ```\n", want: "`/tags/ajax/` [a](/tags/what-now/)\n\n- x\n\n  ```\n  [a](/tags/ajax/)\n  ```\n"},
		{name: "escaped link", body: `\[a](/tags/ajax/)`},
		{name: "HTML in a line", body: `Go <a class="x" href="/tags/ajax/#z">there</a> or <a href='/tags/ajax'>here</a>.`, want: `Go <a class="x" href="/tags/what-now/#z">there</a> or <a href='/tags/what-now'>here</a>.`},
		{name: "HTML block", body: "<div>\n<A HREF=/tags/ajax/>x</A> <img alt=\"/tags/ajax/\">\n</div>\n", want: "<div>\n<A HREF=/tags/what-now/>x</A> <img alt=\"/tags/ajax/\">\n</div>\n"},
		{name: "HTML comment", body: "<!-- <a href=\"/tags/ajax/\"> -->\n"},
		{name: "table", body: "| a |\n| --- |\n| [x](/tags/ajax/) |\n", want: "| a |\n| --- |\n| [x](/tags/what-now/) |\n"},
		{name: "escapes", body: "[a](/tags/café/) [b](/tags/caf%C3%A9/) [c](/tags/caf%c3%a9)", want: "[a](/tags/größe/) [b](/tags/gr%C3%B6%C3%9Fe/) [c](/tags/gr%C3%B6%C3%9Fe)"},
		{name: "plus signs", body: "[a](/tags/c++/) [b](/tags/c%2B%2B/) [c](/tags/c/)", want: "[a](/tags/cpp/) [b](/tags/cpp/) [c](/tags/c/)"},
		{name: "other bytes", body: "\ufeffA  \r\n[a](/tags/ajax/)\t\r\n\x00é\xff", want: "\ufeffA  \r\n[a](/tags/what-now/)\t\r\n\x00é\xff"},
		{name: "shortcode argument", body: `{{< button href="/tags/ajax/" >}} [a](/tags/ajax/)`, want: `{{< button href="/tags/ajax/" >}} [a](/tags/what-now/)`, unsure: true},
		{name: "inside a shortcode", body: "{{< box >}}\n[a](/tags/ajax/)\n{{< /box >}}\n", unsure: true},
		{name: "inside a Markdown shortcode", body: "{{% box %}}\n[a](/tags/ajax/)\n{{% /box %}}\n", want: "{{% box %}}\n[a](/tags/what-now/)\n{{% /box %}}\n"},
		{name: "highlight", body: "{{< highlight html >}}\n<a href=\"/tags/ajax/\">\n{{< /highlight >}}\n"},
		{name: "ref", body: `[a]({{< ref "/tags/ajax" >}})`, unsure: true},
		{name: "relref to the file", body: `[a]({{% relref "tags/ajax/_index.md#z" %}})`, unsure: true},
		{name: "ref to another", body: `[a]({{< ref "/tags/ajax-2" >}}) [b]({{< ref "/posts/ajax" >}})`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := r.Rewrite(tt.body, Markdown)
			want := tt.want
			if want == "" {
				want = tt.body
			}
			if got.Text != want || (got.Changed > 0) != (want != tt.body) {
				t.Errorf("%d changed\ngot  %q\nwant %q", got.Changed, got.Text, want)
			}
			if (len(got.Unsure) > 0) != tt.unsure {
				t.Errorf("unsure of %q", got.Unsure)
			}
		})
	}
	html := r.Rewrite(`<p>/tags/ajax/ <a href="`+old+`">x</a></p>`, HTML)
	if html.Text != `<p>/tags/ajax/ <a href="`+now+`">x</a></p>` {
		t.Errorf("HTML: %s", html.Text)
	}
	other := r.Rewrite("link:/tags/ajax/[x]", Other)
	if other.Changed != 0 || !slices.Equal(other.Unsure, []string{old}) {
		t.Errorf("other markup: %+v", other)
	}
}

// TestRewriteBelowAFolder has a site that is not at the root of its host, in
// a language with a folder of its own.
func TestRewriteBelowAFolder(t *testing.T) {
	r := NewRewriter("https://site.test/sub/", "/sub/de/", []Move{{From: "/sub/de/tags/c/", To: "/sub/de/tags/c-sharp/"}})
	got := r.Rewrite("[a](/sub/de/tags/c/) [b](https://site.test/sub/de/tags/c) [c](/tags/c/) [d](/sub/tags/c/)\n", Markdown)
	if want := "[a](/sub/de/tags/c-sharp/) [b](https://site.test/sub/de/tags/c-sharp) [c](/tags/c/) [d](/sub/tags/c/)\n"; got.Text != want {
		t.Errorf("got %s", got.Text)
	}
	got = r.Rewrite(`{{< ref "tags/c" >}}`, Markdown)
	if len(got.Unsure) != 1 {
		t.Error("the ref was not noticed")
	}
}

// TestSwappedAddresses checks that a new address is not taken for an old one.
func TestSwappedAddresses(t *testing.T) {
	r := NewRewriter("https://site.test/", "/", []Move{{From: "/a/", To: "/b/"}, {From: "/b/", To: "/a/"}, {From: "/c/", To: "/c/"}})
	got := r.Rewrite("[1](/a/) [2](/b/) [3](/c/)", Markdown)
	if got.Text != "[1](/b/) [2](/a/) [3](/c/)" || got.Changed != 2 {
		t.Errorf("got %+v", got)
	}
}

func FuzzRewrite(f *testing.F) {
	f.Add("[a](/tags/ajax/) `x` {{< y >}}")
	f.Add("<a href='/tags/ajax/'>\n\n[1]: /tags/ajax/")
	r := NewRewriter("https://site.test/", "/", moves[:1])
	f.Fuzz(func(t *testing.T, body string) {
		got := r.Rewrite(body, Markdown)
		// Undoing the replacements must give the text back, so nothing else
		// has changed.
		if strings.Contains(body, "what-now") {
			t.Skip()
		}
		if strings.ReplaceAll(got.Text, "/tags/what-now", "/tags/ajax") != strings.NewReplacer("%61", "a").Replace(body) && !strings.Contains(body, "%") {
			t.Errorf("%q became %q", body, got.Text)
		}
	})
}
