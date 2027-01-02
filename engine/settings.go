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
const SettingsFile sitefiles.Path = ".javert/config.yaml"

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
	// TermLists are the places in data files that have terms.
	TermLists []TermList `yaml:"term_lists"`
	// PublishGrace is how long after a page was first published it can still
	// be deleted or made a draft, such as 4h or 30m.
	PublishGrace *Duration `yaml:"publish_grace"`
	// LiveURLs are where the site is, besides the base URL in the Hugo config,
	// such as https://www.example.com/. A page there can be found by its URL.
	LiveURLs []string `yaml:"live_urls"`
	// Publish says how the site is published. A site that is deployed when a
	// branch of its Git repository is pushed needs none of it.
	Publish PublishSettings `yaml:"publish"`
	// Staging says where a copy of the site goes for others to look at before it
	// is published.
	Staging StagingSettings `yaml:"staging"`
	// ExternalLinks says when links to other sites are checked: ExternalDaily,
	// or "" for only when the user asks.
	ExternalLinks string `yaml:"external_links"`
	// TrialBuild is false if a plan should not build the site to see what the
	// edit breaks, as that takes long for a very large site.
	TrialBuild *bool `yaml:"trial_build"`
}

// ExternalDaily has links to other sites checked once a day.
const ExternalDaily = "daily"

// PublishSettings are for a site that is published in a way of its own.
type PublishSettings struct {
	// Before is a command that makes files anew that are not part of the site,
	// such as a list of redirects for the host.
	Before BeforeSettings `yaml:"before"`
	// Check is a command that must succeed before the site is published.
	Check string `yaml:"check"`
	// Deploy is a command that publishes the site, in place of a push.
	Deploy string `yaml:"deploy"`
	// Commit is false if Javert should not commit what it changed.
	Commit *bool `yaml:"commit"`
	// Branch is the one to push to, if Javert cannot tell.
	Branch string `yaml:"branch"`
}

// BeforeSettings are for a command that runs each time that there is something
// to publish, before the commit.
type BeforeSettings struct {
	Run string `yaml:"run"`
	// Commit lists the files that it writes and that are to be committed too, as
	// paths from the site's folder. Hugo may not read them.
	Commit []string `yaml:"commit"`
}

// StagingSettings are for a copy of the site on a host of its own. They are not
// checked here, so that a mistake in them does not keep the site from loading.
type StagingSettings struct {
	// URL is where people see it, and Repository the Git repository, for the
	// finished pages alone, that the host serves.
	URL        string `yaml:"url"`
	Repository string `yaml:"repository"`
	// Branch is the one to push to. Without it, that is the repository's default.
	Branch string `yaml:"branch"`
}

// Settings returns the site's settings, as they are in the file now.
func (s *Site) Settings(ctx context.Context) (Settings, error) {
	return loadSettings(ctx, s.store)
}

func loadSettings(ctx context.Context, store sitefiles.Store) (settings Settings, err error) {
	var data []byte

	data, err = store.Read(ctx, SettingsFile)
	if errors.Is(err, sitefiles.ErrNotFound) {
		err = nil
	}
	if err != nil {
		err = NewErr(ErrInvalidSettings, "file", SettingsFile, err)
		goto end
	}
	settings, err = parseSettings(data)
end:
	return settings, err
}

func parseSettings(data []byte) (settings Settings, err error) {
	var dec *yaml.Decoder

	dec = yaml.NewDecoder(bytes.NewReader(data))
	// A misspelled setting must not go unnoticed.
	dec.KnownFields(true)
	err = dec.Decode(&settings)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	if err == nil && settings.ExternalLinks != "" && settings.ExternalLinks != ExternalDaily {
		err = NewErr(ErrInvalidSettings, "external_links", settings.ExternalLinks, "allowed", ExternalDaily)
	}
	for _, list := range settings.TermLists {
		if err == nil {
			err = list.check()
		}
	}
	if err != nil {
		err = NewErr(ErrInvalidSettings, "file", SettingsFile, err)
	}
	return settings, err
}
