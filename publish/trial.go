package publish

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/sitecheck"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls"
	"github.com/newclarity/javert/siteurls/localhugo"
)

// Trial builds a site with edits that nobody has made yet, and finds what they
// would break. It changes nothing in the site.
type Trial struct {
	Hugo localhugo.Source
	// Work is a folder for the trials of this site alone, where Hugo keeps what
	// it can use again.
	Work dt.DirPath
}

// Problems returns the serious problems that the site has with the edits and
// not without them. before and after are its pages without and with them. The
// error is ErrBuild if Hugo cannot build the site even without the edits, as
// nothing can be told then.
func (t Trial) Problems(ctx context.Context, edits []sitefiles.Edit, before, after []siteurls.Page) (problems []sitecheck.Problem, err error) {
	var temp, base string
	var mentions []string
	var was, is *sitecheck.Site
	var old, now string

	temp, err = os.MkdirTemp("", "javert-trial-")
	if err != nil {
		goto end
	}
	old, now = filepath.Join(temp, "before"), filepath.Join(temp, "after")
	// Hugo keeps all processors busy, so two at once would not be faster.
	err = t.Hugo.BuildAfter(ctx, nil, dt.DirPath(old), t.Work)
	if err != nil {
		err = NewErr(ErrBuild, err)
		goto end
	}
	err = t.Hugo.BuildAfter(ctx, edits, dt.DirPath(now), t.Work)
	if errors.Is(err, localhugo.ErrRunning) && ctx.Err() == nil {
		problems, err = []sitecheck.Problem{failure(localhugo.Message(err))}, nil
		goto end
	}
	if err != nil || hostPerLanguage(after) {
		// The checks do not understand links from one host to another yet.
		goto end
	}
	base, err = t.Hugo.BaseURL(ctx)
	if err != nil {
		goto end
	}
	mentions, err = mentionsIn(string(t.Hugo.Dir))
	if err != nil {
		goto end
	}
	was, err = sitecheck.Open(sitecheck.Build{Public: old, Base: base, Files: filesOf(before), Mentions: mentions})
	if err != nil {
		goto end
	}
	is, err = sitecheck.Open(sitecheck.Build{Public: now, Base: base, Files: filesOf(after), Mentions: mentions})
	if err != nil {
		goto end
	}
	problems = slices.DeleteFunc(sitecheck.Compare(was, is), func(p sitecheck.Problem) bool { return !p.New || !p.Serious })
	sitecheck.Sort(problems)
end:
	if temp != "" {
		err = CombineErrs([]error{err, os.RemoveAll(temp)})
	}
	return problems, err
}

// countPrefix starts the line in which Hugo says how many errors it had.
const countPrefix = "error building site: logged "

// failure returns the problem that Hugo gave up. It has the first error, as one
// mistake often shows up in many pages.
func failure(output string) (p sitecheck.Problem) {
	var texts []string

	for line := range strings.Lines(output) {
		text, isError := strings.CutPrefix(strings.TrimSpace(line), "ERROR ")
		if isError && !slices.Contains(texts, text) {
			texts = append(texts, text)
		}
	}
	if len(texts) > 1 {
		texts = slices.DeleteFunc(texts, func(text string) bool { return strings.HasPrefix(text, countPrefix) })
	}
	slices.Sort(texts)
	if len(texts) == 0 {
		texts = []string{strings.TrimSpace(output)}
	}
	p = sitecheck.NewProblem(sitecheck.Failed, texts[0])
	p.Message, p.New, p.Serious = texts[0], true, true
	switch more := len(texts) - 1; {
	case more == 1:
		p.Message += " (and another error)"
	case more > 1:
		p.Message += fmt.Sprintf(" (and %d more errors)", more)
	}
	return p
}
