package localapi

import (
	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/sitelist"
	"github.com/newclarity/javert/userstate"
)

const (
	stagingFile = dt.Filename("staging.json")
	stagingDir  = dt.PathSegment("staging")
	toolsDir    = dt.PathSegment("tools")
)

// StagingState is what Javert keeps about staging sites outside the sites, where
// only this computer's user can change it: no request of the service does without
// asking.
type StagingState struct {
	folder *userstate.Folder
}

// stagingContents is what the file holds.
type stagingContents struct {
	// Folder is where staging sites are built, or "" for the usual place.
	Folder dt.DirPath `json:"folder,omitempty"`
	// Confirmed has the repository that the user confirmed for a site, by the
	// site's folder.
	Confirmed map[dt.DirPath]string `json:"confirmed,omitempty"`
}

// NewStagingState returns the state kept in folder.
func NewStagingState(folder *userstate.Folder) StagingState {
	return StagingState{folder: folder}
}

// Root returns the folder for all staging sites.
func (s StagingState) Root() (dir dt.DirPath, err error) {
	var c stagingContents

	err = s.folder.Read(stagingFile, &c)
	dir = c.Folder
	if dir == "" {
		dir = dt.DirPathJoin(s.folder.Dir(), stagingDir)
	}
	return dir, err
}

// SetRoot changes the folder for all staging sites. "" is the usual one. What is
// in the old folder stays there.
func (s StagingState) SetRoot(dir dt.DirPath) (err error) {
	var c stagingContents

	return s.folder.Update(stagingFile, &c, func() error {
		c.Folder = dir
		return nil
	})
}

// Folder returns the folder for one site's staging.
func (s StagingState) Folder(site sitelist.Site) (dir dt.DirPath, err error) {
	dir, err = s.Root()
	return dt.DirPathJoin(dir, dt.PathSegment(site.Name)), err
}

// Tools returns the folder for programs that Javert fetches.
func (s StagingState) Tools() dt.DirPath {
	return dt.DirPathJoin(s.folder.Dir(), toolsDir)
}

// Confirmed reports whether the user confirmed the repository for a site.
func (s StagingState) Confirmed(site sitelist.Site, repository string) (yes bool, err error) {
	var c stagingContents

	err = s.folder.Read(stagingFile, &c)
	return err == nil && repository != "" && c.Confirmed[site.Folder] == repository, err
}

// Confirm remembers that the user confirmed the repository for a site. Call it
// only after the system has asked who is at the keyboard.
func (s StagingState) Confirm(site sitelist.Site, repository string) (err error) {
	var c stagingContents

	return s.folder.Update(stagingFile, &c, func() error {
		if c.Confirmed == nil {
			c.Confirmed = map[dt.DirPath]string{}
		}
		c.Confirmed[site.Folder] = repository
		return nil
	})
}

// StagingQuestion completes the sentence "Javert is trying to …".
func StagingQuestion(site, repository string) string {
	return "put a copy of the site " + site + ", with the drafts that are picked for it, in the repository " + repository
}
