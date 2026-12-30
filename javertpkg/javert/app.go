// Package javert holds what the commands do, and their global options.
package javert

import (
	"github.com/mikeschinkel/go-dt"
	"github.com/mikeschinkel/go-dt/appinfo"
)

const (
	AppName    = "javert"
	AppDescr   = "Manage Hugo sites from your browser"
	AppSlug    = dt.PathSegment("javert")
	ConfigSlug = dt.PathSegment("javert")
	ExeName    = dt.Filename("javert")
	InfoURL    = dt.URL("https://github.com/newclarity/javert")
)

// Version is set at build time with -ldflags "-X ...javert.Version=v1.2.3".
var Version = "v0.0.0-dev"

// AppInfo describes the app for help output.
func AppInfo() appinfo.AppInfo {
	return appinfo.New(appinfo.Args{
		Name:        AppName,
		Description: AppDescr,
		Version:     dt.Version(Version),
		AppSlug:     AppSlug,
		ConfigSlug:  ConfigSlug,
		ExeName:     ExeName,
		InfoURL:     InfoURL,
	})
}
