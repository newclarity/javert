package localapi

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/userstate"
)

const (
	sourcesFile = dt.Filename("sources.json")
	backupDir   = dt.PathSegment("backup")
)

// BackupFolder returns the folder with this computer's copies of a site's
// snapshots, in the state folder. It goes by the site's own folder, so that they
// stay with it whatever the site is called.
func BackupFolder(state, site dt.DirPath) dt.DirPath {
	sum := sha256.Sum256([]byte(site))
	return dt.DirPathJoin(dt.DirPathJoin(state, backupDir), dt.PathSegment(hex.EncodeToString(sum[:16])))
}

// SourceState is what the user agreed to about repositories that others can read,
// or may be able to. A yes is for one address, and for one purpose: publishing
// sends what the user chose to publish, and a backup also what is not finished.
type SourceState struct {
	folder *userstate.Folder
}

// sourceContents is what the file holds: addresses.
type sourceContents struct {
	Publish []string `json:"publish,omitempty"`
	Backup  []string `json:"backup,omitempty"`
}

// NewSourceState returns the state kept in folder.
func NewSourceState(folder *userstate.Folder) SourceState {
	return SourceState{folder: folder}
}

// MayPublish and MayBackUp report whether the user agreed.
func (s SourceState) MayPublish(repository string) (yes bool, err error) {
	var c sourceContents

	err = s.folder.Read(sourcesFile, &c)
	return slices.Contains(c.Publish, repository), err
}

func (s SourceState) MayBackUp(repository string) (yes bool, err error) {
	var c sourceContents

	err = s.folder.Read(sourcesFile, &c)
	return slices.Contains(c.Backup, repository), err
}

// AllowPublish remembers that the user agreed.
func (s SourceState) AllowPublish(repository string) error {
	return s.set(repository, true, func(c *sourceContents) *[]string { return &c.Publish })
}

// AllowBackup remembers that the user agreed, or no longer does.
func (s SourceState) AllowBackup(repository string, yes bool) error {
	return s.set(repository, yes, func(c *sourceContents) *[]string { return &c.Backup })
}

func (s SourceState) set(repository string, yes bool, list func(c *sourceContents) *[]string) error {
	var c sourceContents

	return s.folder.Update(sourcesFile, &c, func() error {
		all := list(&c)
		*all = slices.DeleteFunc(*all, func(other string) bool { return other == repository })
		if yes {
			*all = append(*all, repository)
		}
		return nil
	})
}
