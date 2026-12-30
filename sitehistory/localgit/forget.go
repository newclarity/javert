package localgit

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/sitefiles"
)

// Traces is where a page is in the Git history.
type Traces struct {
	// Files has every path that the page and its files ever had, from the root
	// of the repository.
	Files []string
	// StillUsed has earlier paths of the page that another file has now. Their
	// history stays, as it is that file's too.
	StillUsed []string
}

// Trace looks for a page in the history, under earlier names as well. If folder
// is true, everything that ever was in the page's own folder belongs to it. It
// changes nothing, but fails if Forget could not work here.
func (s Source) Trace(ctx context.Context, page sitefiles.Path, folder bool) (t Traces, err error) {
	var prefix, start string
	var shallow bool
	var lines, worktrees []string
	var changes []change
	var now = map[string]bool{}
	var found = map[string]bool{}

	prefix, shallow, err = s.repository(ctx)
	if err != nil {
		goto end
	}
	if shallow {
		err = NewErr(ErrCannotRewrite, "reason", "this copy of the repository has only the newest commits; get the rest with `git fetch --unshallow`")
		goto end
	}
	_, err = s.run(ctx, nil, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		err = NewErr(ErrCannotRewrite, "reason", "no branch is checked out", err)
		goto end
	}
	worktrees, err = s.lines(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		goto end
	}
	if n := len(slices.DeleteFunc(worktrees, func(line string) bool { return !strings.HasPrefix(line, "worktree ") })); n != 1 {
		err = NewErr(ErrCannotRewrite, "reason", "the repository has other worktrees, whose files would no longer fit its history; remove them first")
		goto end
	}
	lines, err = s.zeroed(ctx, "ls-tree", "-r", "-z", "--name-only", "--full-tree", "HEAD")
	if err != nil {
		goto end
	}
	for _, name := range lines {
		now[name] = true
	}
	changes, err = s.log(ctx)
	if err != nil {
		goto end
	}
	start = prefix + string(page)
	found[start] = true
	for grown := true; grown; {
		grown = false
		add := func(name string) {
			if !found[name] {
				found[name], grown = true, true
			}
		}
		for _, c := range changes {
			if found[c.path] && c.from != "" {
				add(c.from)
			}
			for _, name := range []string{c.path, c.from} {
				if folder && name != "" && inFolderOf(found, name) {
					add(name)
				}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(found)) {
		own := name == start || folder && strings.HasPrefix(name, path.Dir(start)+"/")
		if now[name] && !own {
			t.StillUsed = append(t.StillUsed, name)
			continue
		}
		t.Files = append(t.Files, name)
	}
end:
	return t, err
}

// inFolderOf reports whether a file is in the folder of one of the pages, or
// below it. A page has a folder if its file is an index.
func inFolderOf(pages map[string]bool, name string) (in bool) {
	for dir := path.Dir(name); dir != "." && !in; dir = path.Dir(dir) {
		for page := range pages {
			if path.Dir(page) == dir && strings.HasPrefix(path.Base(page), "index.") {
				in = true
				break
			}
		}
	}
	return in
}

// Forgotten is what Forget did, and what is left for the user to do.
type Forgotten struct {
	// Refs has the branches and tags that are different now.
	Refs []string
	// Push has the commands that replace them on the servers that have them.
	// They cannot be undone, so nothing but the user may run them.
	Push []string
	// CleanUp has the commands that remove the old commits from this computer,
	// once the servers have the new ones.
	CleanUp []string
	// Remaining has branches on servers, without a branch of that name here,
	// and other places that still have the files.
	Remaining []string
}

// Forget makes every branch and tag of the repository anew without the files.
// Each commit that comes after the first of them gets another name, and
// signatures are lost. The working folder stays as it is. Nothing is sent to
// any server.
func (s Source) Forget(ctx context.Context, files []string) (f Forgotten, err error) {
	var before, after map[string]string
	var top, out []byte
	var stream bytes.Buffer
	var root Source

	top, err = s.run(ctx, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		goto end
	}
	root = Source{Dir: dt.DirPath(strings.TrimRight(string(top), "\r\n")), Git: s.Git}
	before, err = root.refs(ctx)
	if err != nil {
		goto end
	}
	out, err = root.run(ctx, nil, "fast-export", "--branches", "--tags", "--no-data", "--use-done-feature", "--reencode=no",
		"--signed-tags=strip", "--tag-of-filtered-object=rewrite")
	if err != nil {
		goto end
	}
	err = leaveOut(&stream, out, files)
	if err != nil {
		goto end
	}
	// Until it has read all of the stream it changes no branch.
	_, err = root.run(ctx, &stream, "fast-import", "--force", "--quiet", "--done")
	if err != nil {
		goto end
	}
	// A page that was deleted just now may still be staged.
	_, err = root.run(ctx, nil, append([]string{"--literal-pathspecs", "rm", "--cached", "-r", "-f", "-q", "--ignore-unmatch", "--"}, files...)...)
	if err != nil {
		goto end
	}
	after, err = root.refs(ctx)
	if err != nil {
		goto end
	}
	out, err = root.run(ctx, nil, append([]string{"--literal-pathspecs", "log", "--branches", "--tags", "--format=%H", "--max-count=1", "--"}, files...)...)
	if err != nil {
		goto end
	}
	if len(out) > 0 {
		err = NewErr(ErrStillThere, "commit", strings.TrimSpace(string(out)))
		goto end
	}
	f, err = root.leftToDo(ctx, before, after, files)
end:
	return f, err
}

// refs returns the commit or tag that each ref is at.
func (s Source) refs(ctx context.Context) (refs map[string]string, err error) {
	var lines []string

	refs = map[string]string{}
	lines, err = s.lines(ctx, "for-each-ref", "--format=%(objectname) %(refname)")
	for _, line := range lines {
		object, name, _ := strings.Cut(line, " ")
		refs[name] = object
	}
	return refs, err
}

func (s Source) leftToDo(ctx context.Context, before, after map[string]string, files []string) (f Forgotten, err error) {
	var remotes []string
	var out []byte
	var branches, tags []string
	// replaced has the branches on servers that a push will replace.
	var replaced = map[string]bool{}

	for _, name := range slices.Sorted(maps.Keys(after)) {
		if before[name] == after[name] {
			continue
		}
		branch, isBranch := strings.CutPrefix(name, "refs/heads/")
		if isBranch {
			branches = append(branches, branch)
		}
		tag, isTag := strings.CutPrefix(name, "refs/tags/")
		if isTag {
			tags = append(tags, tag)
		}
		f.Refs = append(f.Refs, name)
	}
	remotes, err = s.lines(ctx, "remote")
	if err != nil {
		goto end
	}
	for _, remote := range remotes {
		var there []string
		for _, branch := range branches {
			if after["refs/remotes/"+remote+"/"+branch] != "" {
				there = append(there, branch)
				replaced["refs/remotes/"+remote+"/"+branch] = true
			}
		}
		if len(there) > 0 {
			f.Push = append(f.Push, "git push --force-with-lease "+quoteAll(append([]string{remote}, there...)))
		}
		if len(tags) > 0 {
			f.Push = append(f.Push, "git push --force "+quoteAll(append([]string{remote}, prefixed("refs/tags/", tags)...)))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(after)) {
		if replaced[name] || after[name] != before[name] || strings.HasPrefix(name, "refs/heads/") || strings.HasPrefix(name, "refs/tags/") || strings.HasSuffix(name, "/HEAD") {
			continue
		}
		out, err = s.run(ctx, nil, append([]string{"--literal-pathspecs", "log", name, "--format=%H", "--max-count=1", "--"}, files...)...)
		if err != nil {
			goto end
		}
		if len(out) > 0 {
			f.Remaining = append(f.Remaining, name)
		}
	}
	if len(f.Refs) > 0 {
		f.CleanUp = []string{"git reflog expire --expire=now --expire-unreachable=now --all", "git gc --prune=now"}
	}
end:
	return f, err
}

func prefixed(prefix string, names []string) (out []string) {
	for _, name := range names {
		out = append(out, prefix+name)
	}
	return out
}

// quoteAll writes words for a shell.
func quoteAll(words []string) string {
	out := make([]string, len(words))
	for i, word := range words {
		out[i] = word
		if strings.ContainsFunc(word, func(r rune) bool {
			return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./@+=", r)
		}) {
			out[i] = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
		}
	}
	return strings.Join(out, " ")
}

// zeroed runs Git and returns what it prints, taken apart at each NUL.
func (s Source) zeroed(ctx context.Context, args ...string) (fields []string, err error) {
	var out []byte

	out, err = s.run(ctx, nil, args...)
	if len(out) > 0 {
		fields = strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	}
	return fields, err
}

// leaveOut copies a stream of git fast-export without the changes to files.
func leaveOut(to *bytes.Buffer, stream []byte, files []string) (err error) {
	var line, name string
	var size int
	var words []string

	left := map[string]bool{}
	for _, file := range files {
		left[file] = true
	}
	from := bufio.NewReader(bytes.NewReader(stream))
	for {
		line, err = from.ReadString('\n')
		if err == io.EOF && line == "" {
			err = nil
			break
		}
		if err != nil {
			break
		}
		text := strings.TrimSuffix(line, "\n")
		count, isData := strings.CutPrefix(text, "data ")
		if isData {
			// Such as the message of a commit, where anything can be.
			size, err = strconv.Atoi(count)
			if err != nil {
				break
			}
			to.WriteString(line)
			_, err = io.CopyN(to, from, int64(size))
			if err != nil {
				break
			}
			continue
		}
		name = ""
		switch {
		case strings.HasPrefix(text, "D "):
			name, err = unquote(text[len("D "):])
		case strings.HasPrefix(text, "M "):
			words = strings.SplitN(text, " ", 4)
			if len(words) != 4 {
				err = NewErr(ErrOutput, "change", text)
				break
			}
			name, err = unquote(words[3])
		case strings.HasPrefix(text, "R "), strings.HasPrefix(text, "C "):
			// They were not asked for.
			err = NewErr(ErrOutput, "change", text)
		}
		if err != nil {
			break
		}
		if !left[name] {
			to.WriteString(line)
		}
	}
	return err
}

// unquote reads a path as Git writes it: as it is, or like a text in C if it
// has quotes, control characters or other unusual ones.
func unquote(text string) (name string, err error) {
	var out []byte
	var plain = map[byte]byte{'a': '\a', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', 'v': '\v', '"': '"', '\\': '\\'}

	name = text
	if !strings.HasPrefix(text, `"`) {
		goto end
	}
	if len(text) < 2 || !strings.HasSuffix(text, `"`) {
		err = NewErr(ErrOutput, "path", text)
		goto end
	}
	text = text[1 : len(text)-1]
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' {
			out = append(out, text[i])
			continue
		}
		i++
		if i < len(text) && plain[text[i]] != 0 {
			out = append(out, plain[text[i]])
			continue
		}
		if i+3 > len(text) {
			err = NewErr(ErrOutput, "path", text)
			goto end
		}
		value, parseErr := strconv.ParseUint(text[i:i+3], 8, 8)
		if parseErr != nil {
			err = NewErr(ErrOutput, "path", text, parseErr)
			goto end
		}
		out = append(out, byte(value))
		i += 2
	}
	name = string(out)
end:
	return name, err
}
