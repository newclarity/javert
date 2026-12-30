package engine

import (
	"bytes"
	"context"
	"errors"
	"io"

	"gopkg.in/yaml.v3"

	"github.com/newclarity/javert/sitefiles"
)

// SettingsFile is where a site keeps its own rules for Javert. A site does
// not need one.
const SettingsFile sitefiles.Path = "javert.yaml"

// Settings are the rules that differ from site to site and that the Hugo
// config does not cover. Anything particular to one site belongs here and
// never in the engine.
type Settings struct {
	// Ignore lists content files to leave out, as paths from the site's root
	// in which * matches within a folder and ** across folders.
	Ignore []string `yaml:"ignore"`
	// DataFiles lists other files to load, in the same form, so that they can
	// be edited and saved together with the pages.
	DataFiles []string `yaml:"data_files"`
	// PublishGrace is how long after a page was first published it can still
	// be deleted or made a draft, such as 4h or 30m.
	PublishGrace *Duration `yaml:"publish_grace"`
}

func loadSettings(ctx context.Context, store sitefiles.Store) (settings Settings, err error) {
	var data []byte
	var dec *yaml.Decoder

	data, err = store.Read(ctx, SettingsFile)
	if errors.Is(err, sitefiles.ErrNotFound) {
		err = nil
		goto end
	}
	if err != nil {
		goto end
	}
	dec = yaml.NewDecoder(bytes.NewReader(data))
	// A misspelled setting must not go unnoticed.
	dec.KnownFields(true)
	err = dec.Decode(&settings)
	if errors.Is(err, io.EOF) {
		err = nil
	}
end:
	if err != nil {
		err = NewErr(ErrInvalidSettings, "file", SettingsFile, err)
	}
	return settings, err
}
