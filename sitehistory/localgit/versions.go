package localgit

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitehistory"
)

const (
	// commitMark starts a commit in the log. No path starts with it, and
	// neither does a change, which starts with a colon.
	commitMark = "\x01"

	regularMode    = "100644"
	executableMode = "100755"
	repositoryMode = "160000"
)

var _ sitehistory.Source = Source{}

// change is what one commit did to one file.
type change struct {
	time time.Time
	// mode and blob are the file's after it.
	mode, blob string
	// from is the file's earlier path if it was renamed, or else "".
	from, path string
}

// Versions implements sitehistory.Source.
func (s Source) Versions(ctx context.Context, wanted func(sitefiles.Path) bool, each func(sitehistory.Version) error) (coverage sitehistory.Coverage, err error) {
	var prefix string
	var shallow, started bool
	var changes []change

	prefix, shallow, err = s.repository(ctx)
	if err != nil {
		goto end
	}
	started, err = s.hasCommits(ctx)
	if err != nil || !started {
		// Without commits nothing was ever published from here.
		goto end
	}
	changes, err = s.cachedLog(ctx, shallow)
	if err != nil {
		goto end
	}
	if shallow {
		coverage.Missing = "this copy of the Git repository has only the newest commits"
	}
	if prefix != "" && !slices.ContainsFunc(changes, func(c change) bool { return strings.HasPrefix(c.path, prefix) }) {
		coverage.Missing = "the site is in a folder that the Git repository around it does not track"
	}
	for _, c := range changes {
		dir, inSite := strings.CutPrefix(c.path, prefix)
		if inSite && c.mode == repositoryMode {
			coverage.Elsewhere = append(coverage.Elsewhere, sitefiles.Path(dir))
		}
	}
	err = s.give(ctx, versionsOf(changes, prefix, wanted), each)
end:
	if err != nil {
		err = NewErr(sitehistory.ErrUnknown, "site", s.Dir, err)
	}
	return coverage, err
}

// repository returns the site's folder in its repository, as "" or "a/b/",
// and whether the history was cut off when it was cloned.
func (s Source) repository(ctx context.Context) (prefix string, shallow bool, err error) {
	var lines []string

	lines, err = s.lines(ctx, "rev-parse", "--is-shallow-repository", "--show-prefix")
	if err != nil {
		goto end
	}
	if len(lines) != 2 {
		err = NewErr(ErrOutput, "lines", len(lines))
		goto end
	}
	shallow, prefix = lines[0] == "true", lines[1]
end:
	return prefix, shallow, err
}

func (s Source) hasCommits(ctx context.Context) (has bool, err error) {
	var out []byte

	out, err = s.run(ctx, nil, append([]string{"rev-list", "--max-count=1"}, everywhere...)...)
	return len(out) > 0, err
}

// everywhere names every commit that counts. Unlike --all it leaves out the
// stash, which was never published.
var everywhere = []string{"--branches", "--remotes", "--tags", "--ignore-missing", "HEAD"}

// log returns every change to a file in the history. A merge is compared with
// its first parent, so that what was only made in the merge counts too.
func (s Source) log(ctx context.Context) (changes []change, err error) {
	var out []byte
	var at int64
	var fields []string

	out, err = s.run(ctx, nil, append([]string{"-c", "log.showSignature=false", "log", "--root", "--diff-merges=first-parent",
		"--find-renames", "-l100000", "--raw", "-z", "--no-abbrev", "--no-ext-diff", "--no-textconv", "--no-notes",
		"--format=" + commitMark + "%ct"}, everywhere...)...)
	if err != nil {
		goto end
	}
	// Everything ends with a NUL, except that a line break comes after the
	// heading of a commit that has changes.
	fields = strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		field := strings.TrimPrefix(fields[i], "\n")
		seconds, isCommit := strings.CutPrefix(field, commitMark)
		if isCommit {
			at, err = strconv.ParseInt(seconds, 10, 64)
			if err != nil {
				err = NewErr(ErrOutput, "commit_time", seconds, err)
				goto end
			}
			continue
		}
		if field == "" {
			continue
		}
		// Such as ":100644 100644 <blob> <blob> R100", then one or two paths.
		words := strings.Fields(strings.TrimPrefix(field, ":"))
		if len(words) != 5 || !strings.HasPrefix(field, ":") || i+1 >= len(fields) {
			err = NewErr(ErrOutput, "change", field)
			goto end
		}
		c := change{time: time.Unix(at, 0).UTC(), mode: words[1], blob: words[3]}
		if words[4][0] == 'R' {
			i++
			c.from = fields[i]
		}
		i++
		if i >= len(fields) {
			err = NewErr(ErrOutput, "change", field)
			goto end
		}
		c.path = fields[i]
		changes = append(changes, c)
	}
end:
	return changes, err
}

// wantedVersion is a version whose content is still to be read.
type wantedVersion struct {
	blob  string
	time  time.Time
	paths []sitefiles.Path
}

// versionsOf returns the versions of the files that are wanted, with those
// they had under earlier names.
func versionsOf(changes []change, prefix string, wanted func(sitefiles.Path) bool) (versions []wantedVersion) {
	// laterNames holds what each path was renamed to.
	laterNames := map[string][]string{}
	for _, c := range changes {
		if c.from != "" && !slices.Contains(laterNames[c.from], c.path) {
			laterNames[c.from] = append(laterNames[c.from], c.path)
		}
	}
	names := map[string][]sitefiles.Path{}
	namesOf := func(path string) []sitefiles.Path {
		found, known := names[path]
		if known {
			return found
		}
		all := []string{path}
		for i := 0; i < len(all); i++ {
			for _, later := range laterNames[all[i]] {
				if !slices.Contains(all, later) {
					all = append(all, later)
				}
			}
		}
		for _, name := range all {
			rel, inSite := strings.CutPrefix(name, prefix)
			if inSite && wanted(sitefiles.Path(rel)) {
				found = append(found, sitefiles.Path(rel))
			}
		}
		names[path] = found
		return found
	}
	for _, c := range changes {
		if c.mode != regularMode && c.mode != executableMode {
			continue
		}
		paths := namesOf(c.path)
		if len(paths) > 0 {
			versions = append(versions, wantedVersion{blob: c.blob, time: c.time, paths: paths})
		}
	}
	return versions
}

// give reads the content of the versions and passes them on.
func (s Source) give(ctx context.Context, versions []wantedVersion, each func(sitehistory.Version) error) (err error) {
	var out, data []byte
	var ask bytes.Buffer
	var reader *bufio.Reader
	var contents = map[string][]byte{}

	if len(versions) == 0 {
		goto end
	}
	for _, v := range versions {
		_, asked := contents[v.blob]
		if !asked {
			contents[v.blob] = nil
			ask.WriteString(v.blob + "\n")
		}
	}
	out, err = s.run(ctx, &ask, "cat-file", "--batch")
	if err != nil {
		goto end
	}
	reader = bufio.NewReader(bytes.NewReader(out))
	for range len(contents) {
		var blob string
		blob, data, err = readBlob(reader)
		if err != nil {
			goto end
		}
		contents[blob] = data
	}
	for _, v := range versions {
		for _, path := range v.paths {
			err = each(sitehistory.Version{Path: path, Time: v.time, Data: contents[v.blob]})
			if err != nil {
				goto end
			}
		}
	}
end:
	return err
}

// readBlob reads one answer of git cat-file: "<name> blob <size>", then the
// content and a line break.
func readBlob(reader *bufio.Reader) (name string, data []byte, err error) {
	var line string
	var size int
	var words []string

	line, err = reader.ReadString('\n')
	if err != nil {
		goto end
	}
	words = strings.Fields(line)
	if len(words) != 3 || words[1] != "blob" {
		// Such as "<name> missing", in a clone without all the content.
		err = NewErr(ErrOutput, "blob", strings.TrimSpace(line))
		goto end
	}
	name = words[0]
	size, err = strconv.Atoi(words[2])
	if err != nil {
		goto end
	}
	data = make([]byte, size+1)
	_, err = io.ReadFull(reader, data)
	if err == nil {
		data = data[:size]
	}
end:
	return name, data, err
}
