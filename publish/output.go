package publish

import (
	"regexp"
	"strings"
	"sync"
)

// maxOutput is how much of the output is kept: the end of it.
const maxOutput = 256 << 10

// signIn matches a name or password in a URL.
var signIn = regexp.MustCompile(`(://)[^/@\s]+@`)

// output keeps what the commands print.
type output struct {
	mu   sync.Mutex
	text strings.Builder
	// hidden are folders whose names say nothing to the user, the longest first.
	hidden []string
}

func (o *output) Write(data []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.text.Write(data)
	if o.text.Len() > 2*maxOutput {
		text := o.text.String()
		o.text.Reset()
		o.text.WriteString(text[len(text)-maxOutput:])
	}
	return len(data), nil
}

// hide leaves the name of a folder out, longer names first.
func (o *output) hide(dirs ...string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.hidden = append(dirs, o.hidden...)
}

func (o *output) line(text string) {
	// Write does not fail.
	_, _ = o.Write([]byte(text + "\n"))
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	text := o.text.String()
	text = text[max(0, len(text)-maxOutput):]
	for _, dir := range o.hidden {
		text = strings.ReplaceAll(text, dir+"/", "")
	}
	return signIn.ReplaceAllString(strings.ToValidUTF8(text, "\uFFFD"), "$1")
}
