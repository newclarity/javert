package engine

import (
	"bytes"
	"context"
	_ "embed"
	"path"
	"slices"

	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/sitefiles"
)

// RedirectsFile has Hugo write a file named _redirects, with every old address
// of the site, whenever it builds the site. Several hosts read it, and answer
// with a real redirect. Remove takes that back.
type RedirectsFile struct {
	Remove bool
}

// Kind implements Edit.
func (RedirectsFile) Kind() string { return "redirects_file" }

const (
	hostName       = "javert-redirects"
	hostLayoutName = hostName + ".html"
	// hostFile is what the hosts look for.
	hostFile = "_redirects"
)

var (
	//go:embed hostfile/adapter.gotmpl
	hostAdapter []byte
	//go:embed hostfile/layout.html
	hostLayout []byte
)

func (e RedirectsFile) draw(ctx context.Context, d *draft) (err error) {
	const adapter = hostName + "/_content.gotmpl"
	var files map[sitefiles.Path][]byte
	var static sitefiles.Path

	i := slices.IndexFunc(d.config.Roots, func(r hugoconf.Root) bool { return r.Target == "" && d.config.Holds(r, adapter) })
	if i < 0 || d.config.LayoutDir == "" {
		err = NewErr(ErrNoPlace, "file", adapter)
		goto end
	}
	files = map[sitefiles.Path][]byte{
		sitefiles.Path(path.Join(string(d.config.Roots[i].Source), adapter)):  hostAdapter,
		sitefiles.Path(path.Join(string(d.config.LayoutDir), hostLayoutName)): hostLayout,
	}
	d.summary = "Write the redirects to a file for the host"
	if e.Remove {
		d.summary = "No longer write the redirects to a file for the host"
	}
	if !e.Remove && d.config.StaticDir != "" {
		static = sitefiles.Path(path.Join(string(d.config.StaticDir), hostFile))
		files[static] = nil
	}
	for name, wanted := range files {
		var f *sitefiles.Edit
		f, err = d.file(ctx, name)
		if err != nil {
			goto end
		}
		if f.Before.Exists && !bytes.Contains(f.Before.Data, []byte(movedMark)) {
			err = NewErr(ErrFileInTheWay, "path", name)
			goto end
		}
		switch {
		case name == static:
		case e.Remove:
			f.After = sitefiles.Content{}
		default:
			f.After = sitefiles.FileContent(wanted)
		}
	}
	if !e.Remove && !d.config.DisableAliases {
		d.warn(WarnAliasPages, "Some hosts ignore a rule if there is a page at the old address, and Hugo makes one for each alias. Put `disableAliases: true` in the Hugo config, so that it does not.", "")
	}
end:
	return err
}
