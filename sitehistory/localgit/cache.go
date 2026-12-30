package localgit

import (
	"context"
	"strconv"
	"sync"
)

// Cache remembers what the commits changed for as long as every branch and
// tag stays where it is. It holds no content of files. The zero value is ready
// for use, by several goroutines, and for one site.
type Cache struct {
	mu      sync.Mutex
	key     string
	changes []change
}

// cachedLog is log, from the cache if nothing was committed or fetched since.
func (s Source) cachedLog(ctx context.Context, shallow bool) (changes []change, err error) {
	var refs, head []byte
	var key string

	if s.Cache == nil {
		changes, err = s.log(ctx)
		goto end
	}
	s.Cache.mu.Lock()
	defer s.Cache.mu.Unlock()
	refs, err = s.run(ctx, nil, "for-each-ref", "--format=%(objectname) %(refname)")
	if err != nil {
		goto end
	}
	head, err = s.run(ctx, nil, "rev-list", "--max-count=1", "--ignore-missing", "HEAD")
	if err != nil {
		goto end
	}
	key = strconv.FormatBool(shallow) + string(head) + string(refs)
	if key == s.Cache.key {
		changes = s.Cache.changes
		goto end
	}
	changes, err = s.log(ctx)
	if err == nil {
		s.Cache.key, s.Cache.changes = key, changes
	}
end:
	return changes, err
}
