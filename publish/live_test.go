package publish

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// liveSite serves a folder that a test fills, as the host of a site would.
func liveSite(t *testing.T) (server *httptest.Server, dir string, looks *atomic.Int32) {
	t.Helper()
	dir, looks = t.TempDir(), &atomic.Int32{}
	files := http.StripPrefix("/sub", http.FileServer(http.Dir(dir)))
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		looks.Add(1)
		if got := r.Header.Get("User-Agent"); got != "Javert" || len(r.Header["Cookie"])+len(r.Header["Authorization"])+len(r.Header["Referer"]) > 0 {
			t.Errorf("the headers are %v", r.Header)
		}
		files.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server, dir, looks
}

func (f *fixture) waitLive() (p Publication) {
	f.t.Helper()
	f.looking.Wait()
	p, _ = f.Find(f.list[len(f.list)-1].ID)
	return p
}

func TestSeesTheChangesOnline(t *testing.T) {
	server, online, looks := liveSite(t)
	f := newFixture(t, "", map[string]string{"hugo.yaml": "baseURL: " + server.URL + "/sub/\n",
		"layouts/all.html": "<title>{{ .Title }}</title>\n<main>\n  {{ .Content }}\n</main>"})
	f.site.Browser = server.Client()
	f.waits = []time.Duration{10 * time.Millisecond, 50 * time.Millisecond, 200 * time.Millisecond, 300 * time.Millisecond, time.Second, time.Second}
	put := func(name, text string) {
		t.Helper()
		name = filepath.Join(online, name)
		err := os.MkdirAll(filepath.Dir(name), 0o755)
		if err == nil {
			err = os.WriteFile(name, []byte(text), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	put("a/index.html", "<title>A</title><main></main>")
	f.save("content/a.md", "---\ntitle: A\n---\nThis is an entirely new text & more.\n")
	p, err := f.Start(t.Context(), Confirmation{})
	if err != nil {
		t.Fatal(err)
	}
	f.Wait()
	p, _ = f.Find(p.ID)
	if p.State != Done || p.Live || p.LiveCheck != LiveWaiting {
		t.Errorf("after the push: %+v", p)
	}
	time.Sleep(150 * time.Millisecond)
	// The host builds the site its own way.
	put("a/index.html", "<title>A</title><main><p>This is an entirely new text &amp; more.</main>")
	p = f.waitLive()
	if !p.Live || p.LiveCheck != LiveSeen || !strings.HasSuffix(p.Message, "The changes are live now.") || looks.Load() < 2 {
		t.Errorf("%+v after %d looks", p, looks.Load())
	}

	// A page goes away, which counts once it is not there any more.
	f.save("content/a.md", "")
	p, err = f.Start(t.Context(), Confirmation{Removed: []string{"content/a.md"}})
	if err != nil {
		t.Fatal(err)
	}
	f.Wait()
	time.Sleep(100 * time.Millisecond)
	if now, _ := f.Find(p.ID); now.Live {
		t.Error("the page is still online")
	}
	err = os.RemoveAll(filepath.Join(online, "a"))
	if err != nil {
		t.Fatal(err)
	}
	if p = f.waitLive(); !p.Live {
		t.Errorf("%+v", p)
	}

	// The host never gets there.
	f.waits = []time.Duration{time.Millisecond, time.Millisecond}
	f.save("content/b.md", "---\ntitle: B\n---\nThis never arrives anywhere.\n")
	f.succeedsQuietly(t)
	if p = f.waitLive(); p.Live || p.State != Done || p.LiveCheck != LiveUnconfirmed || p.Reason != "" {
		t.Errorf("%+v", p)
	}
	// Closing does not wait for the next look.
	f.waits = []time.Duration{time.Hour}
	f.save("content/b.md", "---\ntitle: B\n---\nThis does not arrive either.\n")
	f.succeedsQuietly(t)
	f.Close()
}

func (f *fixture) succeedsQuietly(t *testing.T) {
	t.Helper()
	p, err := f.Start(t.Context(), Confirmation{})
	if err != nil {
		t.Fatal(err)
	}
	f.Wait()
	p, _ = f.Find(p.ID)
	if p.State != Done {
		t.Fatalf("%+v", p)
	}
}

func TestDoesNotLookWithoutAReason(t *testing.T) {
	server, _, looks := liveSite(t)
	f := newFixture(t, "", map[string]string{"hugo.yaml": "baseURL: /\n"})
	f.site.Browser = server.Client()
	f.save("content/a.md", "---\ntitle: A\n---\nThis is an entirely new text.\n")
	p := f.succeeds(Confirmation{})
	if p.LiveCheck != LiveNone || looks.Load() > 0 {
		t.Errorf("%+v, %d looks", p, looks.Load())
	}
}
