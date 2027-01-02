package engine

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitefiles"
)

// fence is what front matter is between. A settings file has none.
const fence = "---\n"

// stagingKey is the setting that SetStaging changes.
const stagingKey = "staging"

// Staging returns the settings for the staging site as they are in the file now,
// with the file's version.
func (s *Site) Staging(ctx context.Context) (settings StagingSettings, version sitefiles.Version, err error) {
	var all Settings

	c, err := read(ctx, s.store, SettingsFile)
	if err != nil {
		goto end
	}
	version = c.Version()
	all, err = parseSettings(c.Data)
	settings = all.Staging
end:
	return settings, version, err
}

// SetStaging saves the address and the repository of the staging site in the
// site's settings, as a change that can be undone. The branch and all other
// settings stay, comments included. version is that of the file that the user
// saw; if it is another one now, the error is ErrStale.
func (s *Site) SetStaging(ctx context.Context, by By, want StagingSettings, version sitefiles.Version) (change int64, err error) {
	var before sitefiles.Content
	var data []byte
	var now Settings
	var saved Saved
	var revision Revision

	before, err = read(ctx, s.store, SettingsFile)
	if err != nil {
		goto end
	}
	if before.Version() != version {
		err = NewErr(ErrStale, "path", SettingsFile, "started_from", version, "now", before.Version())
		goto end
	}
	now, err = parseSettings(before.Data)
	if err != nil {
		goto end
	}
	if now.Staging.URL == want.URL && now.Staging.Repository == want.Repository {
		goto end
	}
	revision, err = readRevision(ctx, s.db)
	if err != nil {
		goto end
	}
	want.Branch = now.Staging.Branch
	data, err = withStaging(before.Data, want)
	if err != nil {
		goto end
	}
	saved, err = s.Save(ctx, Request{
		By: by, Message: "Set up the staging site",
		// Before says which version of the file this is made from.
		Base:  Base{Revision: revision},
		Files: []sitefiles.Edit{{Path: SettingsFile, Before: before, After: sitefiles.FileContent(data)}},
	})
	change = saved.ID
end:
	return change, err
}

// withStaging returns a settings file with other settings for staging. Front
// matter is YAML too, so the same careful edit does it.
func withStaging(data []byte, want StagingSettings) (changed []byte, err error) {
	var doc *frontmatter.Doc
	var value []byte
	var fields = map[string]string{"url": want.URL, "repository": want.Repository}

	if want.Branch != "" {
		fields["branch"] = want.Branch
	}
	if len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) {
		data = append(bytes.Clone(data), '\n')
	}
	doc, err = frontmatter.Parse([]byte(fence + string(data) + fence))
	if err != nil {
		goto end
	}
	if doc.Body() != "" {
		// It has a fence of its own, so this is only a part of it.
		err = NewErr(frontmatter.ErrUnsafeEdit)
		goto end
	}
	value, err = json.Marshal(fields)
	if err != nil {
		goto end
	}
	err = doc.Set(stagingKey, frontmatter.Value(value))
	if err != nil {
		goto end
	}
	changed = bytes.TrimSuffix(bytes.TrimPrefix(doc.Bytes(), []byte(fence)), []byte(fence))
end:
	return changed, err
}
