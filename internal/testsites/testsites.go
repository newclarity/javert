// Package testsites finds the real Hugo sites that tests run on. See
// testsites.txt at the root of the repository.
package testsites

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// needAll is an environment variable that makes a missing site a failure.
const needAll = "JAVERT_NEED_TEST_SITES"

// Site is a real site. Tests must not change it; use Copy.
type Site struct {
	Name string
	// Dir is the folder with the Hugo config. It is "" if the site has not
	// been fetched.
	Dir string
}

// All returns the sites listed in testsites.txt and in .work/testsites.txt,
// which Git ignores, and any others that are in .work/test-sites.
func All(t *testing.T) (sites []Site) {
	t.Helper()
	fetched := filepath.Join(Repo(t), ".work", "test-sites")
	list, err := os.ReadFile(filepath.Join(Repo(t), "testsites.txt"))
	if err != nil {
		t.Fatal(err)
	}
	private, err := os.ReadFile(filepath.Join(Repo(t), ".work", "testsites.txt"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for line := range strings.Lines(string(list) + "\n" + string(private)) {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		if len(fields) != 3 {
			t.Fatalf("testsites.txt: want a name, a repository and a folder: %s", line)
		}
		listed[fields[0]] = true
		site := Site{Name: fields[0], Dir: filepath.Join(fetched, fields[0], fields[2])}
		_, err = os.Stat(site.Dir)
		if err != nil {
			site.Dir = ""
		}
		sites = append(sites, site)
	}
	others, err := os.ReadDir(fetched)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range others {
		if e.IsDir() && !listed[e.Name()] {
			sites = append(sites, Site{Name: e.Name(), Dir: filepath.Join(fetched, e.Name())})
		}
	}
	return sites
}

// Need skips the test if the site has not been fetched, or fails it when all
// sites are asked for.
func (s Site) Need(t *testing.T) {
	t.Helper()
	if s.Dir != "" {
		return
	}
	if os.Getenv(needAll) != "" {
		t.Fatalf("%s is missing; run `just fetch-test-sites`", s.Name)
	}
	t.Skipf("%s is missing; `just fetch-test-sites` gets it", s.Name)
}

// Copy returns a temporary copy of the site without what Git and Hugo make.
func (s Site) Copy(t *testing.T) (dir string) {
	t.Helper()
	s.Need(t)
	dir = filepath.Join(t.TempDir(), "site")
	err := os.MkdirAll(dir, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		switch e.Name() {
		case ".git", "public", "resources", "node_modules":
			continue
		}
		from, to := filepath.Join(s.Dir, e.Name()), filepath.Join(dir, e.Name())
		if e.IsDir() {
			err = os.CopyFS(to, os.DirFS(from))
		}
		if e.Type().IsRegular() {
			err = copyFile(from, to)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func copyFile(from, to string) (err error) {
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, data, 0o644)
}

// Repo returns the root of this repository.
func Repo(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot tell where the source is")
	}
	return filepath.Join(filepath.Dir(file), "..", "..")
}
