package sitequery

import (
	"context"
	"encoding/json"
)

// Language is one of the site's.
type Language struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
}

// Problem is a content file that could not be read, and was left alone.
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// SiteDetail is the site as it was loaded.
type SiteDetail struct {
	Title      string     `json:"title"`
	BaseURL    string     `json:"base_url"`
	Languages  []Language `json:"languages"`
	Taxonomies []Taxonomy `json:"taxonomies"`
	// Revision identifies the content of all the site's files.
	Revision string    `json:"revision"`
	Warnings []string  `json:"warnings"`
	Problems []Problem `json:"problems"`
	// URLsError is why the URLs of terms are unknown, or "" if they are known.
	URLsError string `json:"urls_error"`
}

// Site returns what there is to know about the site itself.
func Site(ctx context.Context, q Querier) (d SiteDetail, err error) {
	d, err = one(ctx, q, func(scan scanFunc) (d SiteDetail, err error) {
		var warnings string
		err = scan(&d.Title, &d.BaseURL, &d.Revision, &warnings, &d.URLsError)
		if err == nil {
			err = json.Unmarshal([]byte(warnings), &d.Warnings)
		}
		return d, err
	}, `SELECT title, base_url, revision, warnings, urls_error FROM site`)
	if err != nil {
		goto end
	}
	d.Languages, err = all(ctx, q, func(scan scanFunc) (l Language, err error) {
		err = scan(&l.Name, &l.Default)
		return l, err
	}, `SELECT name, is_default FROM languages ORDER BY is_default DESC, name`)
	if err != nil {
		goto end
	}
	d.Taxonomies, err = Taxonomies(ctx, q)
	if err != nil {
		goto end
	}
	d.Problems, err = all(ctx, q, func(scan scanFunc) (p Problem, err error) {
		err = scan(&p.Path, &p.Message)
		return p, err
	}, `SELECT path, message FROM problems ORDER BY path`)
end:
	return d, err
}
