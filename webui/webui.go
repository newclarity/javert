// Package webui holds the pages that the service shows in the browser, as
// built from web/gui with `just gui`. The built files are in Git, so that Go
// alone is enough to build Javert.
package webui

import (
	"embed"
	"io/fs"
	"mime"
	"path"
)

//go:embed dist
var dist embed.FS

const (
	folder    = "dist"
	indexFile = "index.html"
)

// Policy is the Content-Security-Policy of the pages. They run only their own
// script, talk only to the service, and may not be shown inside another page.
// The preview comes from Hugo, on localhost.
const Policy = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' blob: data:; " +
	"frame-src http://localhost:*; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// File is one file of the pages.
type File struct {
	// Path is where the service has it, such as /app.js.
	Path string
	// ContentType is its media type.
	ContentType string
	Data        []byte
}

// Files returns all files of the pages. The page itself is at /.
func Files() (files []File, err error) {
	var entries []fs.DirEntry
	var data []byte

	entries, err = dist.ReadDir(folder)
	if err != nil {
		goto end
	}
	for _, entry := range entries {
		data, err = dist.ReadFile(path.Join(folder, entry.Name()))
		if err != nil {
			goto end
		}
		file := File{Path: "/" + entry.Name(), ContentType: contentType(entry.Name()), Data: data}
		if entry.Name() == indexFile {
			file.Path = "/"
		}
		files = append(files, file)
	}
end:
	return files, err
}

// contentTypes has the ones that matter, as what mime knows depends on the
// computer.
var contentTypes = map[string]string{
	".html": "text/html; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".svg":  "image/svg+xml",
}

func contentType(name string) (found string) {
	found = contentTypes[path.Ext(name)]
	if found == "" {
		found = mime.TypeByExtension(path.Ext(name))
	}
	return found
}
