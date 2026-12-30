// Package sitefiles defines how the engine reaches a site's files. The engine
// does not know whether they are in a local folder, a Git host or somewhere
// else; each of those is one implementation of Store.
package sitefiles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"time"
)

// Path is a file's path from the site's root, with forward slashes.
type Path string

// Valid reports whether p names something inside the site.
func (p Path) Valid() bool {
	return p != "." && fs.ValidPath(string(p))
}

// Version identifies a file's content. Equal content has an equal Version,
// and the empty Version means there is no file.
type Version string

// NoFile is the Version of a file that does not exist.
const NoFile Version = ""

// VersionOf returns the Version of a file holding data.
func VersionOf(data []byte) Version {
	sum := sha256.Sum256(data)
	return Version(hex.EncodeToString(sum[:]))
}

// Short returns enough of the version to tell files apart in names.
func (v Version) Short() string {
	return string(v[:min(len(v), 16)])
}

// Content is what a file holds, or that it does not exist.
type Content struct {
	Exists bool   `json:"exists"`
	Data   []byte `json:"data,omitempty"`
	// Mode is the file's permissions, or 0 if they are not known. It matters
	// only for making a file again; it is not part of the Version.
	Mode fs.FileMode `json:"mode,omitempty"`
}

// FileContent returns the Content of a file that holds data.
func FileContent(data []byte) Content {
	return Content{Exists: true, Data: data}
}

// Version returns the content's Version.
func (c Content) Version() Version {
	if !c.Exists {
		return NoFile
	}
	return VersionOf(c.Data)
}

// Edit changes one file: it creates it when Before does not exist, and
// deletes it when After does not.
type Edit struct {
	Path   Path    `json:"path"`
	Before Content `json:"before"`
	After  Content `json:"after"`
}

// Batch is a set of edits that are saved together or not at all.
type Batch struct {
	// ID is unique to this batch.
	ID     string `json:"id"`
	Author string `json:"author"`
	// Source is what the change came through, and SourceID and SourceName say
	// which one.
	Source     string    `json:"source,omitempty"`
	SourceID   string    `json:"source_id,omitempty"`
	SourceName string    `json:"source_name,omitempty"`
	Message    string    `json:"message"`
	Reason     string    `json:"reason,omitempty"`
	Time       time.Time `json:"time"`
	// Undoes is the ID of the batch this one takes back, if any.
	Undoes string `json:"undoes,omitempty"`
	Edits  []Edit `json:"edits"`
}

// Validate checks that a batch makes sense before anything is written.
func (b Batch) Validate() (err error) {
	seen := map[Path]bool{}
	if b.ID == "" || len(b.Edits) == 0 {
		err = NewErr(ErrInvalidBatch, "reason", "it needs an ID and at least one edit")
		goto end
	}
	for _, e := range b.Edits {
		if !e.Path.Valid() {
			err = NewErr(ErrInvalidBatch, ErrInvalidPath, "path", e.Path)
			goto end
		}
		if seen[e.Path] {
			err = NewErr(ErrInvalidBatch, "reason", "it edits a file twice", "path", e.Path)
			goto end
		}
		seen[e.Path] = true
	}
end:
	return err
}

// Store reads and changes the files of one site.
type Store interface {
	// List returns the files below dir, at any depth, sorted. "." is the
	// whole site. A dir that does not exist holds no files.
	List(ctx context.Context, dir Path) ([]Path, error)

	// Read returns a file's content, or ErrNotFound.
	Read(ctx context.Context, path Path) ([]byte, error)

	// Mode returns a file's permissions, or 0 if the store has none.
	Mode(ctx context.Context, path Path) (fs.FileMode, error)

	// Apply saves every edit in the batch, or none. If a file no longer
	// holds what the edit's Before says, it returns ErrFileChanged.
	Apply(ctx context.Context, batch Batch) error

	// Recover cleans up after a save that was cut off, for example by a
	// crash, so that all of its edits are saved or none are. It returns the
	// batches that were saved but not confirmed yet, oldest first.
	Recover(ctx context.Context) ([]Batch, error)

	// Confirm tells the store that the caller has recorded a saved batch, so
	// Recover need not return it again.
	Confirm(ctx context.Context, batchID string) error
}
