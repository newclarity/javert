// Package sitelist remembers which sites a user works on: a short name and a
// folder for each. It never changes anything in a site's folder.
package sitelist

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/sitefiles/localdir"
	"github.com/newclarity/javert/userstate"
)

const (
	listFile    = dt.Filename("sites.json")
	databaseDir = dt.PathSegment("databases")
)

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
var notInNames = regexp.MustCompile(`[^a-z0-9._-]+`)

// Site is one site in the list.
type Site struct {
	// Name is unique, and safe in the path of a URL.
	Name   string     `json:"name"`
	Folder dt.DirPath `json:"folder"`
	Added  time.Time  `json:"added"`
}

// List is the list in one state folder.
type List struct {
	folder *userstate.Folder
}

// contents is what the file holds.
type contents struct {
	Sites []Site `json:"sites"`
}

// NewList returns the list kept in folder.
func NewList(folder *userstate.Folder) *List {
	return &List{folder: folder}
}

// Sites returns the sites, by name.
func (l *List) Sites() (sites []Site, err error) {
	var c contents

	err = l.folder.Read(listFile, &c)
	return c.Sites, err
}

// Add puts the Hugo site in dir in the list. Without a name it gets the host
// of its base URL, or else the name of its folder.
func (l *List) Add(ctx context.Context, dir dt.DirPath, name string) (site Site, err error) {
	var c contents
	var derived string

	dir, err = realFolder(dir)
	if err != nil {
		goto end
	}
	derived, err = nameOf(ctx, dir)
	if err != nil {
		goto end
	}
	if name == "" {
		name = derived
	}
	if !namePattern.MatchString(name) {
		err = NewErr(ErrInvalidName, "name", name)
		goto end
	}
	site = Site{Name: name, Folder: dir, Added: time.Now().UTC().Truncate(time.Second)}
	err = l.folder.Update(listFile, &c, func() (err error) {
		for _, other := range c.Sites {
			switch {
			case other.Folder == dir:
				err = NewErr(ErrListed, "name", other.Name)
			case other.Name == name:
				err = NewErr(ErrNameTaken, "name", name)
			}
			if err != nil {
				goto end
			}
		}
		c.Sites = append(c.Sites, site)
		slices.SortFunc(c.Sites, func(a, b Site) int { return strings.Compare(a.Name, b.Name) })
	end:
		return err
	})
end:
	if err != nil {
		err = NewErr(ErrAdding, dir.ErrKV(), err)
	}
	return site, err
}

// Remove takes a site off the list. Its files are not touched, and neither is
// its database, which may hold edits that were not saved: if the same folder
// is added again, it is used again.
func (l *List) Remove(name string) (site Site, err error) {
	var c contents

	err = l.folder.Update(listFile, &c, func() (err error) {
		i := slices.IndexFunc(c.Sites, func(s Site) bool { return s.Name == name })
		if i < 0 {
			err = NewErr(ErrNoSite, "name", name)
			goto end
		}
		site = c.Sites[i]
		c.Sites = slices.Delete(c.Sites, i, i+1)
	end:
		return err
	})
	return site, err
}

// Database returns the site's SQLite file, making an empty one if it is new.
func (l *List) Database(site Site) (dt.Filepath, error) {
	sum := sha256.Sum256([]byte(site.Folder))
	return l.folder.Private(databaseDir, dt.Filename(hex.EncodeToString(sum[:16])+".db"))
}

// realFolder returns the one path that every way to write dir leads to.
func realFolder(dir dt.DirPath) (real dt.DirPath, err error) {
	var isDir bool

	real, err = dir.Abs()
	if err != nil {
		goto end
	}
	real, err = real.EvalSymlinks()
	if err != nil {
		goto end
	}
	isDir, err = real.Exists()
	if err == nil && !isDir {
		err = NewErr(ErrNotFolder)
	}
end:
	return real, err
}

// nameOf reads the site's config, which shows that it is a Hugo site, and
// works out a name for it.
func nameOf(ctx context.Context, dir dt.DirPath) (name string, err error) {
	var store *localdir.Store
	var config *hugoconf.Config
	var base *url.URL

	store, err = localdir.Open(dir)
	if err != nil {
		goto end
	}
	config, err = hugoconf.Load(ctx, store, hugoconf.Production)
	err = CombineErrs([]error{err, store.Close()})
	if err != nil {
		goto end
	}
	base, err = url.Parse(config.BaseURL)
	if err == nil {
		name = strings.ToLower(base.Hostname())
	}
	// A base URL that cannot be read only means there is no host to use.
	err = nil
	if !namePattern.MatchString(name) {
		name = strings.Trim(notInNames.ReplaceAllString(strings.ToLower(string(dir.Base())), "-"), "-._")
	}
end:
	return name, err
}
