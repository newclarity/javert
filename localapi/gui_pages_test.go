package localapi

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/newclarity/javert/webui"
)

// TestPages gets the service's own pages as a browser does, without a token.
func TestPages(t *testing.T) {
	s := startService(t, newTestFolder(t))
	files, err := webui.Files()
	if err != nil {
		t.Fatal(err)
	}
	for path, contentType := range map[string]string{"/": "text/html; charset=utf-8", "/app.js": "text/javascript; charset=utf-8", "/app.css": "text/css; charset=utf-8"} {
		response, err := http.Get(s.Origin() + path)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil || response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != contentType {
			t.Errorf("%s: %s, %v, %v", path, response.Status, response.Header, err)
		}
		found := false
		for _, f := range files {
			found = found || f.Path == path && string(f.Data) == string(data)
		}
		if !found {
			t.Errorf("%s is not the file that was built", path)
		}
		policy := response.Header.Get("Content-Security-Policy")
		if !strings.Contains(policy, "frame-ancestors 'none'") || strings.Contains(policy, "unsafe") || response.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s has the headers %v", path, response.Header)
		}
	}
	// The pages answer only to the service's own name, as all else does.
	s.want(s.send("GET", "/", "", "Host", "stranger.test"), 421, CodeWrongHost)
}
