package localapi

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/newclarity/javert/internal/testgit"
	"github.com/newclarity/javert/publish"
)

type backupSite struct {
	*paired
	dir, host string
	repo      testgit.Repo
}

func newBackupSite(t *testing.T) (s *backupSite) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	// No test asks another computer.
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	service := startWith(t, Args{Folder: newTestFolder(t), NoLiveCheck: true})
	s = &backupSite{}
	s.dir = service.addSite("ice", map[string]string{
		"hugo.yaml":           "baseURL: https://ice.test/\n",
		"content/a.md":        "---\ntitle: A\ndate: 2020-01-02\n---\n",
		".javert/config.yaml": "publish_grace: 1m\n",
		"content/live.md":     "---\ntitle: Live\ndate: 2020-01-02\n---\n",
	})
	s.repo, s.host = online(t, s.dir)
	s.paired = service.pair(service.newCode(), extension)
	s.waitFor("ice", ready)
	s.waitForURLs("ice")
	return s
}

func (s *backupSite) backup() reply {
	s.t.Helper()
	return s.do("GET", "/sites/ice/backup")
}

func (s *backupSite) put(body string) reply {
	s.t.Helper()
	return s.with("PUT", "/sites/ice/backup", body, "If-Match", s.backup().Header.Get("ETag"))
}

// done waits until no backup is being made.
func (s *backupSite) done() (r reply) {
	s.t.Helper()
	for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		r = s.backup()
		if r.json["running"] == false && r.json["waiting"] == false {
			return r
		}
	}
	s.t.Fatalf("no backup: %s", r.text)
	return r
}

func (s *backupSite) refs() string {
	s.t.Helper()
	return s.repo.Git("--git-dir="+s.host, "for-each-ref", "--format=%(refname)", "refs/javert")
}

func TestBackups(t *testing.T) {
	s := newBackupSite(t)
	if r := s.backup(); r.json["state"] != "on" || r.json["visibility"] != nil || r.json["last_success"] != nil || r.json["last_attempt"] != nil || r.json["dismissed"] != false {
		t.Errorf("before: %s", r.text)
	}
	if r := s.with("POST", "/sites/ice/backups", ""); r.StatusCode != 200 || s.refs() != "" {
		t.Errorf("nothing to back up: %d %s", r.StatusCode, r.text)
	}
	s.repo.Write("content/a.md", "---\ntitle: Backed Up\ndate: 2020-01-02\n---\n")
	s.repo.Write("content/new.md", "---\ntitle: New\ndraft: true\n---\n")
	s.do("POST", "/sites/ice/load")
	r := s.with("POST", "/sites/ice/backups", "")
	if r.StatusCode != 202 || r.json["running"] != true {
		t.Errorf("%d %s", r.StatusCode, r.text)
	}
	r = s.done()
	attempt, _ := r.json["last_attempt"].(map[string]any)
	if r.json["visibility"] != "private" || r.json["last_success"] == nil || attempt["state"] != "done" || r.json["repository"] != s.host || s.refs() == "" {
		t.Errorf("%s", r.text)
	}
	list := s.do("GET", "/sites/ice/backups")
	if list.json["total"] != 1.0 {
		t.Fatalf("%s", list.text)
	}
	id := list.items()[0].(map[string]any)["id"].(string)
	if r = s.do("POST", "/sites/ice/check-backups"); r.json["total"] != 1.0 {
		t.Errorf("%s", r.text)
	}

	s.repo.Write("content/a.md", "---\ntitle: Later\ndate: 2020-01-02\n---\n")
	r = s.do("GET", "/sites/ice/backups/"+id)
	files := r.json["files"].(map[string]any)["items"].([]any)
	first := files[0].(map[string]any)
	if len(files) != 2 || first["action"] != "change" || first["title"] != "Backed Up" || first["page_id"] == nil || files[1].(map[string]any)["action"] != "none" {
		t.Errorf("%s", r.text)
	}
	r = s.do("GET", "/sites/ice/backups/"+id+"/files/"+url.PathEscape("content/a.md"))
	if !strings.Contains(r.text, `"now":{"kind":"text"`) || !strings.Contains(r.text, "title: Backed Up") || !strings.Contains(r.text, "title: Later") {
		t.Errorf("%s", r.text)
	}
	s.want(s.do("GET", "/sites/ice/backups/"+id+"/files/"+url.PathEscape("hugo.yaml")), 404, CodeNotFound)
	s.want(s.do("GET", "/sites/ice/backups/"+strings.Repeat("a", 40)), 404, CodeNotFound)

	restore := func(version, more string) reply {
		return s.with("POST", "/sites/ice/backups/"+id+"/restore", fmt.Sprintf(`{"files": [{"path": "content/a.md", "version": %q}]%s}`, version, more))
	}
	s.want(restore("old", ""), 412, CodeFileChanged)
	s.want(s.with("POST", "/sites/ice/backups/"+id+"/restore", `{}`), 400, CodeBadRequest)
	r = restore(first["version"].(string), "")
	if r.StatusCode != 200 || r.json["change"] == nil || fmt.Sprint(r.json["files"]) != "[content/a.md]" || r.json["safety_backup"] == nil || r.json["safety_backup"] == id {
		t.Errorf("%d %s", r.StatusCode, r.text)
	}
	data, err := os.ReadFile(filepath.Join(s.dir, "content/a.md"))
	if err != nil || !strings.Contains(string(data), "Backed Up") {
		t.Errorf("%s, %v", data, err)
	}
	if r = s.do("GET", "/sites/ice/changes"); !strings.Contains(r.text, "Restore content/a.md from a backup") {
		t.Errorf("%s", r.text)
	}
}

// TestRestoreKeepsPages restores a deletion of a page that is live.
func TestRestoreKeepsPages(t *testing.T) {
	s := newBackupSite(t)
	name := filepath.Join(s.dir, "content/live.md")
	text, err := os.ReadFile(name)
	if err == nil {
		err = os.Remove(name)
	}
	if err != nil {
		t.Fatal(err)
	}
	s.do("POST", "/sites/ice/load")
	s.with("POST", "/sites/ice/backups", "")
	s.done()
	id := s.do("GET", "/sites/ice/backups").items()[0].(map[string]any)["id"].(string)
	s.repo.Write("content/live.md", string(text))
	s.do("POST", "/sites/ice/load")
	s.waitForURLs("ice")
	files := s.do("GET", "/sites/ice/backups/"+id).json["files"].(map[string]any)["items"].([]any)
	version := files[0].(map[string]any)["version"]
	r := s.with("POST", "/sites/ice/backups/"+id+"/restore", fmt.Sprintf(`{"files": [{"path": "content/live.md", "version": %q}]}`, version))
	s.want(r, 409, CodeWasPublished)
	if _, err = os.Stat(name); err != nil || !strings.Contains(r.text, "refused_pages") {
		t.Errorf("%v, %s", err, r.text)
	}
}

func TestBackupSettings(t *testing.T) {
	s := newBackupSite(t)
	s.want(s.with("PUT", "/sites/ice/backup", `{"enabled": false}`), 428, CodeVersionMissing)
	s.want(s.with("PUT", "/sites/ice/backup", `{"enabled": false}`, "If-Match", `"old"`), 412, CodeFileChanged)
	if r := s.put(`{"enabled": false}`); r.json["state"] != "off" || r.json["visibility"] != "private" {
		t.Errorf("%s", r.text)
	}
	if r := s.put(`{"enabled": true}`); r.json["state"] != "on" {
		t.Errorf("%s", r.text)
	}
	s.done()
	// Nobody can tell who reads it, as the service looks at nothing online.
	s.repo.Git("remote", "set-url", "origin", "https://git.test/ann/site.git")
	s.repo.Write("content/new.md", "---\ntitle: New\n---\n")
	s.do("POST", "/sites/ice/load")
	r := s.with("POST", "/sites/ice/backups", "")
	s.want(r, 409, CodeNeedsConfirmation)
	if !strings.Contains(r.text, `"visibility":"unknown"`) || !strings.Contains(r.text, "We recommend a private repository") {
		t.Errorf("%s", r.text)
	}
	if r = s.backup(); r.json["state"] != "ask" || r.json["repository"] != "https://git.test/ann/site.git" || r.json["waiting"] != true {
		t.Errorf("%s", r.text)
	}
	if r = s.put(`{"enabled": true}`); r.json["state"] != "ask" {
		t.Errorf("%s", r.text)
	}
	if r = s.put(`{"dismissed": true}`); r.json["state"] != "ask" || r.json["dismissed"] != true {
		t.Errorf("%s", r.text)
	}
	if r = s.put(`{"allow_public": true}`); r.json["state"] != "on" {
		t.Errorf("%s", r.text)
	}
	// Neither counts for another repository, and a yes to backups none for Publish.
	may, err := s.shelf.sources.MayPublish("https://git.test/ann/site.git")
	if err != nil || may {
		t.Errorf("publishing is allowed too: %v", err)
	}
	s.repo.Git("remote", "set-url", "origin", "https://git.test/ann/other.git")
	if r = s.put(`{}`); r.json["state"] != "ask" || r.json["dismissed"] != false {
		t.Errorf("%s", r.text)
	}
	s.repo.Git("remote", "remove", "origin")
	r = s.backup()
	if r.json["state"] != "unavailable" || r.json["repository"] != nil || !strings.Contains(r.text, "no remote") {
		t.Errorf("%s", r.text)
	}
	s.want(s.with("POST", "/sites/ice/backups", ""), 409, CodeBackupUnavailable)
}

func TestBackupClock(t *testing.T) {
	var c backupClock
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	after := func(d time.Duration) time.Time { return now.Add(d) }
	for _, step := range []struct {
		changes int64
		at      time.Duration
		want    bool
	}{{1, 0, false}, {1, time.Minute, false}, {2, 2 * time.Minute, false}, {2, 4 * time.Minute, false}, {2, 5 * time.Minute, true}, {2, time.Hour, false}} {
		if got := c.due(step.changes, after(step.at)); got != step.want {
			t.Errorf("%+v: %v", step, got)
		}
	}
	// Someone who keeps writing gets one after ten minutes all the same.
	c = backupClock{}
	for i := range 20 {
		if got := c.due(int64(i+1), after(time.Duration(i)*time.Minute)); got != (i == 10) {
			t.Errorf("after %d minutes: %v", i, got)
		}
		if i == 10 {
			break
		}
	}
	c = backupClock{}
	for i, want := range []time.Duration{5, 15, 30, 60, 60} {
		c.failed(publish.Unreachable, i+1, now)
		if c.next != after(want*time.Minute) || c.due(0, after(want*time.Minute-time.Second)) || !c.due(0, after(want*time.Minute)) {
			t.Errorf("failure %d: next %v", i+1, c.next)
		}
	}
	c.failed(publish.NeedsConsent, 1, now)
	if c.due(0, after(100*time.Hour)) {
		t.Error("the user would be asked again and again")
	}
}

func TestAutomaticBackup(t *testing.T) {
	wait, last := backupAfter, backupAtLast
	backupAfter, backupAtLast = 100*time.Millisecond, time.Second
	t.Cleanup(func() { backupAfter, backupAtLast = wait, last })
	s := newBackupSite(t)
	page := s.with("POST", "/sites/ice/pages", `{"section": "ice", "fields": {"title": "Draft", "draft": true}}`)
	if page.StatusCode != 201 {
		t.Fatal(page.text)
	}
	for end := time.Now().Add(30 * time.Second); s.refs() == "" && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
	}
	if refs := s.refs(); refs == "" || !strings.Contains(s.repo.Git("--git-dir="+s.host, "ls-tree", "-r", "--name-only", refs), "files/content/ice/draft") {
		t.Errorf("no backup: %s", s.backup().text)
	}
}

// TestBackupAfterYes agrees to a repository while a snapshot waits. The GUI also
// asks for a backup right after that.
func TestBackupAfterYes(t *testing.T) {
	for _, body := range []string{`{"allow_public": true}`, `{"enabled": true}`} {
		for _, more := range []bool{false, true} {
			t.Run(fmt.Sprint(body, more), func(t *testing.T) {
				s := newBackupSite(t)
				s.repo.Write("content/new.md", "---\ntitle: New\n---\n")
				s.do("POST", "/sites/ice/load")
				agreed := strings.Contains(body, "allow_public")
				if !agreed {
					s.put(`{"enabled": false}`)
				}
				if agreed {
					// A folder whose name Git understands, and Javert cannot judge.
					s.repo.Git("remote", "set-url", "origin", "../"+filepath.Base(filepath.Dir(s.host))+"/host.git")
					err := os.Symlink(filepath.Dir(s.host), filepath.Join(filepath.Dir(s.dir), filepath.Base(filepath.Dir(s.host))))
					if err != nil && !os.IsExist(err) {
						t.Fatal(err)
					}
					s.want(s.with("POST", "/sites/ice/backups", ""), 409, CodeNeedsConfirmation)
				}
				r := s.put(body)
				if r.StatusCode != 200 || r.json["state"] != "on" || r.json["running"] != true {
					t.Errorf("%d %s", r.StatusCode, r.text)
				}
				if more {
					if r = s.with("POST", "/sites/ice/backups", ""); r.StatusCode != 202 && r.StatusCode != 200 {
						t.Errorf("%d %s", r.StatusCode, r.text)
					}
				}
				for end := time.Now().Add(20 * time.Second); s.refs() == "" && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				}
				r = s.done()
				attempt, _ := r.json["last_attempt"].(map[string]any)
				if attempt["state"] != "done" || r.json["last_success"] == nil || r.json["next_attempt"] != nil {
					t.Errorf("%s", r.text)
				}
				if total := s.do("GET", "/sites/ice/backups").json["total"]; total != 1.0 || strings.Contains(s.refs(), "\n") {
					t.Errorf("%v snapshots, and %s", total, s.refs())
				}
			})
		}
	}
}
