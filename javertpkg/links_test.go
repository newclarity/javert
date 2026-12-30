package javertpkg

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestCheckLinksCommand uses a site without links to others, as the command
// asks real sites.
func TestCheckLinksCommand(t *testing.T) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	newHome(t)
	dir := newSite(t)
	want(t, true, "Added ice.test", "site", "add", dir)
	want(t, true, "No dead links among 0", "site", "check-links")
	want(t, false, "", "site", "check-links", "--site", "none")
	// One that this computer must not ask counts as neither good nor dead.
	err = os.MkdirAll(filepath.Join(dir, "layouts"), 0o755)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "layouts", "all.html"), []byte(`<a href="http://127.0.0.1:1/">`), 0o644)
	}
	if err != nil {
		t.Fatal(err)
	}
	want(t, true, "No dead links among 1", "site", "check-links")
	err = os.WriteFile(filepath.Join(dir, "hugo.toml"), []byte("title = [\n"), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	want(t, false, "Hugo could not build the site", "site", "check-links")
}
