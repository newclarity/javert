package publish

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const (
	pagefindVersion = "1.6.0"
	pagefindProgram = "pagefind_extended"
	// pagefindFolder is where a site expects the index.
	pagefindFolder = "pagefind"

	maxDownload  = 64 << 20
	maxProgram   = 512 << 20
	downloadWait = 5 * time.Minute
)

// pagefindSums are the SHA-256 sums of the archives of pagefindVersion for each
// kind of computer, as GitHub lists them for the release. A new version needs new
// ones.
var pagefindSums = map[string]string{
	"aarch64-apple-darwin":       "4b4b97af1ae233b53a388f1cb180f341c88f1e5e49b12406d9f2e725e8c4e6f8",
	"aarch64-pc-windows-msvc":    "d773f560aa259dddbc9bd2f94140d3a283e0a292f6e4bd1f60bd9496bc57f658",
	"aarch64-unknown-linux-musl": "46bc248d9b9fa361044d90d7adce4e7fb42156da5256c16da3c7ca6fbc15c9eb",
	"x86_64-apple-darwin":        "9bc236d1551fe7fcd6f89eee37320246c2105bb3b8eb5aff58cf2e448b001056",
	"x86_64-pc-windows-msvc":     "e7abb1f50f89a2c96913bb18400d1fbcb2bbd7933d2589642fe6b5506ac5471b",
	"x86_64-unknown-freebsd":     "c8431fff21158f4f19cb2fe50325e7ac49683b73f109b95301bcf7ad72551d1d",
	"x86_64-unknown-linux-musl":  "20a992fd64af2ee4fbf39b99245a1135303b6813f79af7ac72a5e27247919b07",
}

// pagefind fetches and runs the program that makes search indexes.
type pagefind struct {
	// releases is where its versions are, and sums what their archives have to be.
	releases string
	sums     map[string]string
	browser  *http.Client
}

var usualPagefind = pagefind{
	releases: "https://github.com/Pagefind/pagefind/releases/download",
	sums:     pagefindSums,
	browser:  &http.Client{Timeout: downloadWait},
}

// kindOfComputer returns what Pagefind calls this kind of computer.
func kindOfComputer() string {
	cpu := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	system := map[string]string{"darwin": "apple-darwin", "linux": "unknown-linux-musl", "windows": "pc-windows-msvc", "freebsd": "unknown-freebsd"}[runtime.GOOS]
	return cpu + "-" + system
}

var (
	// pagefindTag matches an attribute for Pagefind in a tag. In a text about
	// Pagefind, the < is written in another way.
	pagefindTag = regexp.MustCompile(`<[a-zA-Z][^<>]*\sdata-pagefind-[a-z]`)
	// pagefindFile matches the name of one of its files in a tag or a script.
	pagefindFile = regexp.MustCompile("[\"'`(=]/?(?:[\\w.-]+/)*pagefind/pagefind[\\w-]*\\.(?:js|css)")
)

// usesPagefind reports whether a built site expects an index, and has none yet.
func usesPagefind(public string) (uses bool, err error) {
	_, statErr := os.Stat(filepath.Join(public, pagefindFolder))
	if statErr == nil {
		goto end
	}
	err = filepath.WalkDir(public, func(name string, e fs.DirEntry, err error) error {
		var data []byte

		if err != nil || !e.Type().IsRegular() {
			return err
		}
		switch strings.ToLower(filepath.Ext(name)) {
		case ".html", ".htm":
			data, err = os.ReadFile(name)
			uses = pagefindTag.Match(data) || pagefindFile.Match(data)
		case ".js", ".mjs":
			data, err = os.ReadFile(name)
			uses = bytes.Contains(data, []byte("/"+pagefindFolder+"/"))
		}
		if err == nil && uses {
			err = fs.SkipAll
		}
		return err
	})
end:
	return uses, err
}

// makeIndex has Pagefind make the index of the pages in public. site is the
// folder with the site's own settings for it, if there are any, and tools where
// the program is kept.
func (p pagefind) makeIndex(ctx context.Context, site, public, tools string, log io.Writer) (err error) {
	var program string
	var cmd *exec.Cmd

	program, err = p.program(ctx, tools)
	if err != nil {
		goto end
	}
	cmd = exec.CommandContext(ctx, program, "--site", public)
	cmd.Dir = site
	cmd.Env = environment()
	cmd.Stdout, cmd.Stderr = log, log
	cmd.WaitDelay = stopWait
	alone(cmd)
	err = cmd.Run()
	if err != nil {
		err = refuse(SearchFailed, "Pagefind could not make the site's search index, so nothing was pushed to the staging site. The output says why", NewErr(ErrCommand, errors.Join(ctx.Err(), err)))
	}
end:
	return err
}

// program returns the program, and fetches it the first time.
func (p pagefind) program(ctx context.Context, tools string) (file string, err error) {
	var archive, data []byte
	var sum [sha256.Size]byte
	var dir string

	kind := kindOfComputer()
	name := pagefindProgram
	if !filepath.IsAbs(tools) {
		err = NewErr(ErrNoTools, "folder", tools)
		goto end
	}
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dir = filepath.Join(tools, pagefindFolder+"-"+pagefindVersion+"-"+kind)
	file = filepath.Join(dir, name)
	if isFile(file) {
		goto end
	}
	if p.sums[kind] == "" {
		err = refuse(SearchFailed, "The site has a search made with Pagefind, which there is none of for this kind of computer, so nothing was pushed to the staging site", nil)
		goto end
	}
	archive, err = p.download(ctx, p.releases+"/v"+pagefindVersion+"/"+pagefindProgram+"-v"+pagefindVersion+"-"+kind+".tar.gz")
	if err != nil {
		err = refuse(SearchFailed, "The site has a search made with Pagefind, which Javert gets from github.com the first time, and that did not work. "+
			"Nothing was pushed to the staging site. Check the connection, and try again", errors.Join(ctx.Err(), err))
		goto end
	}
	sum = sha256.Sum256(archive)
	if hex.EncodeToString(sum[:]) != p.sums[kind] {
		err = refuse(SearchFailed, "The file with Pagefind that came from github.com is not the one that Javert knows, so it was not used, and nothing was pushed to the staging site. "+
			"Something between this computer and GitHub may have changed it. Try again on another connection", nil)
		goto end
	}
	data, err = unpack(archive, name)
	if err == nil {
		err = putProgram(dir, file, data)
	}
end:
	return file, err
}

func (p pagefind) download(ctx context.Context, from string) (data []byte, err error) {
	var request *http.Request
	var response *http.Response

	request, err = http.NewRequestWithContext(ctx, http.MethodGet, from, nil)
	if err != nil {
		goto end
	}
	request.Header.Set("User-Agent", userAgent)
	response, err = cmp.Or(p.browser, http.DefaultClient).Do(request)
	if err != nil {
		goto end
	}
	data, err = io.ReadAll(io.LimitReader(response.Body, maxDownload+1))
	err = errors.Join(err, response.Body.Close())
	if err == nil && (response.StatusCode != http.StatusOK || len(data) > maxDownload) {
		err = NewErr(ErrDownload, "url", from, "answer", response.Status)
	}
end:
	return data, err
}

// unpack returns one file of an archive.
func unpack(archive []byte, name string) (data []byte, err error) {
	var header *tar.Header
	var files *tar.Reader

	unzipped, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		goto end
	}
	files = tar.NewReader(unzipped)
	for {
		header, err = files.Next()
		if err != nil {
			goto end
		}
		if header.Typeflag == tar.TypeReg && path.Base(header.Name) == name {
			break
		}
	}
	data, err = io.ReadAll(io.LimitReader(files, maxProgram))
end:
	return data, err
}

func isFile(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.Mode().IsRegular()
}

// putProgram writes a program whole, or not at all.
func putProgram(dir, file string, data []byte) (err error) {
	err = os.MkdirAll(dir, 0o700)
	if err == nil {
		err = putFile(file, data, 0o700)
	}
	return err
}

// putFile writes a file whole, or not at all.
func putFile(file string, data []byte, mode fs.FileMode) (err error) {
	var temp *os.File
	var written string

	temp, err = os.CreateTemp(filepath.Dir(file), "new-*")
	if err != nil {
		goto end
	}
	written = temp.Name()
	_, err = temp.Write(data)
	err = errors.Join(err, temp.Chmod(mode), temp.Close())
	if err == nil {
		err = os.Rename(written, file)
	}
	if err != nil {
		err = errors.Join(err, os.Remove(written))
	}
end:
	return err
}
