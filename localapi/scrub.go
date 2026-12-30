package localapi

import (
	"os"
	"regexp"
	"strings"

	"github.com/mikeschinkel/go-dt"
)

const elsewhere = "(a path outside the site)"

// systemPath matches paths in the usual folders of a computer.
var systemPath = regexp.MustCompile(`(^|[\s"'=(\[:,])(/(Users|Volumes|private|var|tmp|opt|usr|etc|root)/|[A-Za-z]:\\)[^\s"',;:)\]]*`)

// scrubber takes the paths of this computer out of messages that leave it.
// Paths in the site are made relative to it.
type scrubber struct {
	site    dt.DirPath
	outside []*regexp.Regexp
}

func newScrubber(site dt.DirPath, private ...dt.DirPath) (s scrubber) {
	s.site = site
	temp := dt.TempDir()
	private = append(private, temp)
	real, err := temp.EvalSymlinks()
	if err == nil {
		private = append(private, real)
	}
	home, err := os.UserHomeDir()
	if err == nil {
		private = append(private, dt.DirPath(home))
	}
	for _, dir := range private {
		text := strings.TrimRight(string(dir), `/\`)
		if text != "" {
			s.outside = append(s.outside, regexp.MustCompile(regexp.QuoteMeta(text)+`[^\s"',;:)\]]*`))
		}
	}
	return s
}

func (s scrubber) clean(message string) string {
	message = strings.ReplaceAll(message, string(s.site)+"/", "")
	message = strings.ReplaceAll(message, string(s.site), "(the site)")
	for _, path := range s.outside {
		message = path.ReplaceAllLiteralString(message, elsewhere)
	}
	message = systemPath.ReplaceAllString(message, "${1}"+elsewhere)
	return strings.Join(strings.FieldsFunc(message, func(r rune) bool { return r == '\n' || r == '\r' }), "; ")
}

// cleanLines is clean for a text of several lines.
func (s scrubber) cleanLines(text string) string {
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = s.clean(lines[i])
	}
	return strings.Join(lines, "\n")
}
