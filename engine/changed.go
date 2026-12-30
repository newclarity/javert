package engine

import (
	"context"

	"github.com/newclarity/javert/sitefiles"
)

// ChangedFiles returns every file that was ever saved or undone here, with
// what the last of those changes left in it.
func (s *Site) ChangedFiles(ctx context.Context) (files map[sitefiles.Path]sitefiles.Content, err error) {
	files = map[sitefiles.Path]sitefiles.Content{}
	err = eachRow(ctx, s.db, `SELECT path, after IS NOT NULL, after FROM change_files ORDER BY change_id`, func(scan scanFunc) error {
		var file sitefiles.Path
		var c sitefiles.Content
		err := scan(&file, &c.Exists, &c.Data)
		files[file] = c
		return err
	})
	if err != nil {
		err = NewErr(ErrDatabase, err)
	}
	return files, err
}
