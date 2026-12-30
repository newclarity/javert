package engine

import (
	"slices"
	"strings"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitefiles"
)

// BodyKey stands for a page's text, and WholeFile for a file as a whole, in
// a Conflict and in a FileChange.
const (
	BodyKey   = "(body)"
	WholeFile = "(file)"
)

// Conflict is something that changed in two places, to two different values.
type Conflict struct {
	Path sitefiles.Path
	// Key is the front matter key, or BodyKey or WholeFile.
	Key string
	// Base, Database and File are the value as loaded, as it is in the
	// database, and as it is in the file now. For an undo, Database is the
	// value being restored. They are empty for a body or a whole file.
	Base, Database, File frontmatter.Value
	// Reason says more where the values do not.
	Reason string
}

// ConflictError has everything that is in conflict. errors.Is finds ErrConflict
// in it.
type ConflictError struct {
	Conflicts []Conflict
}

// Error implements error.
func (e *ConflictError) Error() string {
	var errs []error
	for _, c := range e.Conflicts {
		errs = append(errs, NewErr(ErrConflict, "path", c.Path, "key", c.Key, "loaded", string(c.Base),
			"database", string(c.Database), "file", string(c.File), "reason", c.Reason))
	}
	return CombineErrs(errs).Error()
}

// Unwrap returns ErrConflict.
func (e *ConflictError) Unwrap() error {
	return ErrConflict
}

// sides are two versions of a page: the one an edit started from and the one
// it wants.
type sides struct {
	base, want func(key string) frontmatter.Value
	// keys are the keys to compare.
	keys               []string
	baseBody, wantBody string
}

// mergeInto brings the changes between a page's two sides into doc, which
// holds the file as it is now and may have changed too. It returns what it
// changed.
func mergeInto(doc *frontmatter.Doc, file sitefiles.Path, s sides, isTaxonomy func(string) bool) (changed []string, conflicts []Conflict, err error) {
	for _, key := range s.keys {
		merge := mergeValue
		if isTaxonomy(key) {
			merge = mergeTerms
		}
		base, want, now := s.base(key), s.want(key), doc.Get(key)
		result, ok := merge(base, want, now)
		if !ok {
			conflicts = append(conflicts, Conflict{Path: file, Key: key, Base: base, Database: want, File: now})
			continue
		}
		if result.Equal(now) {
			continue
		}
		err = doc.Set(key, result)
		if err != nil {
			goto end
		}
		changed = append(changed, key)
	}
	switch {
	case s.wantBody == s.baseBody, s.wantBody == doc.Body():
	case doc.Body() == s.baseBody:
		doc.SetBody(s.wantBody)
		changed = append(changed, BodyKey)
	default:
		conflicts = append(conflicts, Conflict{Path: file, Key: BodyKey, Reason: "the text changed in both places"})
	}
end:
	return changed, conflicts, err
}

// mergeValue merges one value. A value changed on one side only is taken from
// that side. Lists changed on both are merged item by item; anything else
// changed on both is a conflict.
func mergeValue(base, want, now frontmatter.Value) (result frontmatter.Value, ok bool) {
	var b, w, n []frontmatter.Value
	var isList [3]bool

	ok = true
	switch {
	case want.Equal(base), want.Equal(now):
		result = now
		goto end
	case now.Equal(base):
		result = want
		goto end
	}
	b, isList[0] = base.Items()
	w, isList[1] = want.Items()
	n, isList[2] = now.Items()
	ok = !slices.Contains(isList[:], false)
	if !ok {
		goto end
	}
	result = joinItems(mergeList(b, w, n, frontmatter.Value.Canonical))
end:
	return result, ok
}

// mergeTerms merges a page's terms in one taxonomy.
func mergeTerms(base, want, now frontmatter.Value) (result frontmatter.Value, ok bool) {
	var b, w, n, merged []string
	var isTerms [3]bool

	b, isTerms[0] = termLabels(base)
	w, isTerms[1] = termLabels(want)
	n, isTerms[2] = termLabels(now)
	ok = true
	if slices.Contains(isTerms[:], false) {
		result, ok = mergeValue(base, want, now)
		goto end
	}
	merged = mergeList(b, w, n, func(s string) string { return s })
	if slices.Equal(merged, n) {
		result = now
		goto end
	}
	result = writeTerms(merged, now)
end:
	return result, ok
}

// writeTerms returns labels as a value, keeping what the file has now where
// it can: a lone term stays text rather than a list, and a number stays one.
func writeTerms(labels []string, now frontmatter.Value) (v frontmatter.Value) {
	var items []frontmatter.Value

	old, isList := now.Items()
	if len(labels) == 1 && !isList {
		v = frontmatter.StringValue(labels[0])
		goto end
	}
	for _, label := range labels {
		item := frontmatter.StringValue(label)
		for _, prev := range old {
			text, ok := prev.Text()
			if ok && text == label {
				item = prev
				break
			}
		}
		items = append(items, item)
	}
	v = joinItems(items)
end:
	return v
}

// joinItems makes a list; an empty one is an absent key.
func joinItems(items []frontmatter.Value) (v frontmatter.Value) {
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = string(item)
	}
	if len(parts) > 0 {
		v = frontmatter.Value("[" + strings.Join(parts, ",") + "]")
	}
	return v
}

// mergeList merges two edits of a list. If only one side changed, even just
// the order, that side is the result. Otherwise it is the file's order, less
// what the other side removed, plus what it added.
func mergeList[T any](base, want, now []T, id func(T) T) (merged []T) {
	var baseIDs, wantIDs, nowIDs, seen []any

	ids := func(items []T) (out []any) {
		for _, item := range items {
			out = append(out, id(item))
		}
		return out
	}
	baseIDs, wantIDs, nowIDs = ids(base), ids(want), ids(now)
	merged = now
	switch {
	case slices.Equal(wantIDs, nowIDs), slices.Equal(wantIDs, baseIDs):
		goto end
	case slices.Equal(nowIDs, baseIDs):
		merged = want
		goto end
	}
	merged = nil
	for i, item := range now {
		removed := slices.Contains(baseIDs, nowIDs[i]) && !slices.Contains(wantIDs, nowIDs[i])
		if removed || slices.Contains(seen, nowIDs[i]) {
			continue
		}
		seen = append(seen, nowIDs[i])
		merged = append(merged, item)
	}
	for i, item := range want {
		if slices.Contains(baseIDs, wantIDs[i]) || slices.Contains(seen, wantIDs[i]) {
			continue
		}
		seen = append(seen, wantIDs[i])
		merged = append(merged, item)
	}
end:
	return merged
}
