package javert

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/internal/testsites"
	"github.com/newclarity/javert/sitefiles/localdir"
)

// The engine must work for any Hugo site, so nothing in it may be about one
// site. A site's rules belong in its Hugo config or its settings file. These
// tests read the source and fail on anything that looks like one site's.

// siteWords may not appear anywhere in the source, comments included.
var siteWords = regexp.MustCompile(`(?i)mikeschinkel\\?\.com|newclarity\\?\.(net|us)|valjean|` +
	`giscus|cloudflare|wp_id|legacy_comments|redirectcheck|testset|` +
	`(current|topics|series|taxonomy)\.yaml|(terms|redirects|services)\.json`)

// siteTexts may not be a whole text in the source: folders, URLs and names
// that only some sites have.
var siteTexts = regexp.MustCompile(`(?i)^(topics?|post_types?|series|origin|legacy|` +
	`/?(content/)?(posts?|blog|archive|dates|pages|how-to)(/.*)?|` +
	`.*(\\d\{4\}|YYYY|%d/%s).*)$`)

// hugoOnly holds texts that are Hugo's own defaults. Only the package that
// reads the Hugo config may know them.
var hugoOnly = []string{"tags", "tag", "categories", "category"}

// commandNames are names of commands that a real site also uses for something.
// Only the package that declares the commands may have them.
var commandNames = []string{"archive"}

// analyticsList knows services by their address, for any site that uses one of
// them. One of them has the name of a host that a real site uses.
const analyticsList = "publish/staging_analytics.go"

// commonKeys are front matter keys that any site may have, and other names
// that a real site happens to share with the engine.
var commonKeys = []string{"title", "linktitle", "date", "lastmod", "publishdate", "expirydate", "draft", "archived",
	"description", "summary", "slug", "url", "aliases", "layout", "type", "weight", "build", "sitemap", "menus",
	"outputs", "images", "keywords", "params", "taxonomy"}

// finding is something in the source that is about one site.
type finding struct {
	where, what string
}

// checkSource looks through one source file. banned holds texts that real
// sites use, in lowercase.
func checkSource(name, src string, banned map[string]string) (found []finding) {
	line := func(offset int) string {
		return name + ":" + strconv.Itoa(1+strings.Count(src[:offset], "\n"))
	}
	checkText := func(where, text string) {
		if strings.HasPrefix(name, "javertpkg/javertcmds/") && slices.Contains(commandNames, text) {
			return
		}
		_, isBanned := banned[strings.ToLower(text)]
		isHugos := slices.Contains(hugoOnly, strings.ToLower(text)) && !strings.HasPrefix(name, "hugoconf/")
		if isBanned || isHugos || siteTexts.MatchString(text) {
			found = append(found, finding{where, text})
		}
	}
	for _, m := range siteWords.FindAllStringIndex(src, -1) {
		if name == analyticsList && strings.EqualFold(src[m[0]:m[1]], "cloudflare") {
			continue
		}
		found = append(found, finding{line(m[0]), src[m[0]:m[1]]})
	}
	if strings.HasSuffix(name, ".sql") {
		code := regexp.MustCompile(`--.*`).ReplaceAllString(src, "")
		for _, word := range regexp.MustCompile(`'[^']*'|\w+`).FindAllString(code, -1) {
			if word != "pages" {
				checkText(name, strings.Trim(word, "'"))
			}
		}
		return found
	}
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, name, src, 0)
	if err != nil {
		return append(found, finding{name, err.Error()})
	}
	ast.Inspect(file, func(n ast.Node) bool {
		if _, isImport := n.(*ast.ImportSpec); isImport {
			return false
		}
		literal, ok := n.(*ast.BasicLit)
		if ok && literal.Kind == token.STRING {
			text, err := strconv.Unquote(literal.Value)
			if err == nil {
				checkText(files.Position(literal.Pos()).String(), text)
			}
		}
		return true
	})
	return found
}

func TestNothingIsAboutOneSite(t *testing.T) {
	banned := map[string]string{}
	for _, site := range testsites.All(t) {
		if site.Dir != "" {
			learnNames(t, site, banned)
		}
	}
	t.Logf("%d names learned from the test sites", len(banned))
	checked := 0
	repo := testsites.Repo(t)
	err := filepath.WalkDir(repo, func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(repo, name)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		switch {
		case e.IsDir() && (rel != "." && strings.HasPrefix(e.Name(), ".") || rel == "internal/testsites"):
			return fs.SkipDir
		case e.IsDir(), strings.HasSuffix(rel, "_test.go"), e.Name() == "doterr.go":
			return nil
		case !strings.HasSuffix(rel, ".go") && !strings.HasSuffix(rel, ".sql"):
			return nil
		}
		src, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		checked++
		for _, f := range checkSource(rel, string(src), banned) {
			t.Errorf("%s: %q is about one site; it belongs in that site's settings (%s)", f.where, f.what, banned[strings.ToLower(f.what)])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 10 {
		t.Errorf("only %d files checked", checked)
	}
}

// learnNames adds what a real site calls things: its host, taxonomies, data
// files, content folders and front matter keys.
func learnNames(t *testing.T, site testsites.Site, names map[string]string) {
	t.Helper()
	store, err := localdir.Open(dt.DirPath(site.Dir))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		err := store.Close()
		if err != nil {
			t.Error(err)
		}
	}()
	add := func(kind, name string) {
		name = strings.ToLower(name)
		if name != "" && name != "_index.md" && !slices.Contains(hugoOnly, name) && !slices.Contains(commonKeys, name) {
			names[name] = kind + " of " + site.Name
		}
	}
	config, err := hugoconf.Load(t.Context(), store, hugoconf.Production)
	if err != nil {
		t.Fatal(err)
	}
	add("title", config.Title)
	add("address", config.BaseURL)
	add("host", strings.Trim(strings.TrimPrefix(config.BaseURL, "https://"), "/"))
	for _, taxonomy := range config.Taxonomies {
		add("taxonomy", taxonomy.Name)
		add("taxonomy", taxonomy.Singular)
	}
	files, err := store.List(t.Context(), "data")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		add("data file", string(file))
		add("data file", filepath.Base(string(file)))
	}
	files, err = store.List(t.Context(), "content")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		folder, _, _ := strings.Cut(strings.TrimPrefix(string(file), "content/"), "/")
		add("content folder", folder)
		if filepath.Ext(string(file)) != ".md" {
			continue
		}
		data, err := store.Read(t.Context(), file)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := frontmatter.Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range doc.Keys() {
			add("front matter key", key)
		}
	}
}

// TestTheSiteCheckFindsThings feeds the check what hugo2db, which the engine
// started from, had written into it for one site.
func TestTheSiteCheckFindsThings(t *testing.T) {
	for name, line := range map[string]string{
		"a domain in a link pattern": "regexp.MustCompile(`https?://(?:www\\.)?mikeschinkel\\.com`)",
		"a domain":                   `"https://mikeschinkel.com/"`,
		"the blog's address":         `"/blog/"`,
		"the archive's address":      `"/archive/"`,
		"the archive's terms":        `"/archive/topics/"`,
		"where posts are":            "regexp.MustCompile(`^posts/(\\d{4})/([^/]+)/index\\.md$`)",
		"a post's address":           `fmt.Sprintf("/%d/%s/", year, slug)`,
		"the posts folder":           `"posts"`,
		"a skipped folder":           `rel == "dates"`,
		"another skipped folder":     `rel == "archive"`,
		"taxonomies":                 `[]string{"topics", "tags"}`,
		"only Hugo's taxonomies":     `[]string{"tags"}`,
		"term names":                 `"data/terms.json"`,
		"term order":                 `"data/topics.yaml"`,
		"current posts":              `"data/current.yaml"`,
		"redirects":                  `"static/redirects.json"`,
		"the redirect test file":     `"../tools/redirectcheck/testdata/redirect-testset.tsv"`,
		"comments":                   `"if it has a giscus Discussion"`,
		"WordPress columns":          `[]string{"wp_id"}`,
		"more WordPress columns":     `[]string{"legacy_comments"}`,
		"where a post came from":     `"origin"`,
		"a redirect service":         `"Cloudflare list"`,
	} {
		src := "package x\n\nvar x = " + line + "\n"
		if len(checkSource("engine/x.go", src, nil)) == 0 {
			t.Errorf("%s: not found in %s", name, line)
		}
	}
	for _, sql := range []string{
		"CREATE TABLE posts (id INTEGER);",
		"CREATE TABLE pages (wp_id INTEGER);",
		"SELECT RAISE(ABORT, 'topics');",
	} {
		if len(checkSource("engine/x.sql", sql, nil)) == 0 {
			t.Errorf("not found in %s", sql)
		}
	}
	if len(checkSource("engine/x.go", "package x\n\nvar x = \"house\"\n", map[string]string{"house": "taxonomy"})) == 0 {
		t.Error("a name learned from a test site was not found")
	}
	if found := checkSource("engine/x.go", "package x\n\nvar x = \"title\"\n", nil); len(found) > 0 {
		t.Errorf("found %v in harmless code", found)
	}
}
