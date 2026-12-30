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

	"github.com/newclarity/javert/sitecheck"
	"github.com/newclarity/javert/siteurls"
)

// check looks for problems in the site that was built. known is true if c has
// the site as it is online too, so that new problems can be told from old
// ones.
func (j *job) check(c *comparison, known bool) (err error) {
	var before, now *sitecheck.Site
	var mentions []string
	var all []sitecheck.Problem

	mentions, err = mentionsIn(string(j.folder("src")))
	if err != nil {
		goto end
	}
	now, err = sitecheck.Open(sitecheck.Build{Public: c.public, Base: j.config.BaseURL, Files: filesOf(c.after), Mentions: mentions})
	if err != nil {
		goto end
	}
	c.redirects = now
	if hostPerLanguage(c.after) {
		// Its links lead from one host to another, which the checks do not
		// understand yet.
		j.log.line("The site has a host for each language, so its links and files were not checked")
		goto end
	}
	switch {
	case known && len(c.changed) == 0:
		before = now
	case known:
		before, err = sitecheck.Open(sitecheck.Build{Public: j.path(liveFolder), Base: j.config.BaseURL, Files: filesOf(c.before), Mentions: mentions})
	}
	if err != nil {
		goto end
	}
	all = sitecheck.Compare(before, now)
	if known {
		all = append(all, c.future()...)
	}
	all = append(all, j.hugoWarnings(known, len(c.changed) == 0)...)
	for _, p := range all {
		if p.New && p.Serious {
			j.question.Problems = append(j.question.Problems, p)
			continue
		}
		j.problems = append(j.problems, p)
	}
end:
	return err
}

// hugoWarnings returns what Hugo warned about while it built the site. same is
// true if the site is the one that was published last.
func (j *job) hugoWarnings(known, same bool) (problems []sitecheck.Problem) {
	read := func(output, dir string) (warnings []string) {
		output = strings.ReplaceAll(output, filepath.Clean(dir)+"/", "")
		for line := range strings.Lines(output) {
			text, isWarning := strings.CutPrefix(strings.TrimSpace(line), "WARN")
			text = strings.TrimSpace(text)
			if isWarning && text != "" && !slices.Contains(warnings, text) {
				warnings = append(warnings, text)
			}
		}
		return warnings
	}
	old := read(j.oldWarnings.String(), string(j.folder("live")))
	for _, text := range read(j.warnings.String(), string(j.folder("src"))) {
		p := sitecheck.NewProblem(sitecheck.Hugo, text)
		p.Message = "Hugo warns: " + text
		p.New = known && !same && !slices.Contains(old, text)
		problems = append(problems, p)
	}
	return problems
}

// sortProblems puts the problems in order, and leaves out the lost addresses
// that are in the list of pages already.
func (j *job) sortProblems() {
	listed := map[string]bool{}
	for _, p := range j.question.Pages {
		listed[plain(p.URL)] = true
	}
	j.question.Problems = slices.DeleteFunc(j.question.Problems, func(p sitecheck.Problem) bool { return p.Check == sitecheck.LostURLs && listed[p.URL] })
	sitecheck.Sort(j.question.Problems)
	sitecheck.Sort(j.problems)
}

func filesOf(pages []siteurls.Page) (files map[string]string) {
	files = map[string]string{}
	for _, p := range pages {
		if p.File != "" && p.URL != "" {
			files[plain(p.URL)] = p.File
		}
	}
	return files
}

// hostPerLanguage reports whether each language has a host. Otherwise all but
// the first have a folder.
func hostPerLanguage(pages []siteurls.Page) bool {
	top := map[string]bool{}
	for _, p := range pages {
		if !strings.HasSuffix(p.Home, "/"+p.Language+"/") {
			top[p.Language] = true
		}
	}
	return len(top) > 1
}

// future finds pages that would be published, but that Hugo leaves out because
// of their date.
func (c comparison) future() (problems []sitecheck.Problem) {
	before := map[string]siteurls.Unbuilt{}
	for _, p := range c.before {
		if p.File != "" {
			before[p.Language+" "+p.File] = p.Unbuilt
		}
	}
	for _, p := range c.after {
		was, existed := before[p.Language+" "+p.File]
		if p.File == "" || p.Unbuilt != siteurls.Future || !slices.Contains(c.changed, p.File) || existed && (was == siteurls.Future || was == siteurls.Built) {
			// A page that was online is one that would disappear.
			continue
		}
		problem := sitecheck.NewProblem(sitecheck.Future, p.Language+" "+p.File)
		problem.Path, problem.URL, problem.New, problem.Serious = p.File, p.URL, true, true
		problem.Message = "Its date is in the future, so Hugo leaves it out. It is not online until the site is built again after that date."
		problems = append(problems, problem)
	}
	return problems
}

// largeText is more than a page of text has.
const largeText = 4 << 20

// notContent are folders whose files are not what a page is about.
var notContent = []string{"layouts", "themes", "static", "public", "resources", "node_modules", "_vendor"}

// mentionsIn returns the signs of a broken template that the site's own
// content has, since a page can be about templates.
func mentionsIn(dir string) (mentions []string, err error) {
	err = filepath.WalkDir(dir, func(name string, e fs.DirEntry, err error) error {
		var info fs.FileInfo
		var data []byte

		if err != nil {
			return err
		}
		if e.IsDir() {
			if name != dir && (slices.Contains(notContent, e.Name()) || strings.HasPrefix(e.Name(), ".")) {
				return fs.SkipDir
			}
			return nil
		}
		info, err = e.Info()
		if errors.Is(err, fs.ErrNotExist) || err == nil && (!e.Type().IsRegular() || info.Size() > largeText) {
			return nil
		}
		if err == nil {
			data, err = os.ReadFile(name)
		}
		for _, sign := range sitecheck.Broken {
			if !slices.Contains(mentions, sign) && (bytes.Contains(data, []byte(sign)) || bytes.Contains(data, []byte(html.EscapeString(sign)))) {
				mentions = append(mentions, sign)
			}
		}
		return err
	})
	return mentions, err
}
