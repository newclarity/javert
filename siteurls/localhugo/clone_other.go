//go:build !darwin

package localhugo

// clone is for systems that can copy a whole folder at once.
func clone(string, string) (done bool, err error) { return false, nil }
