package patch

import (
	"context"
	"errors"
	"sync"
)

type resolvedCommit struct {
	once    sync.Once
	hash    string
	version string
	err     error
}

var resolvedCommits sync.Map

// cachedResolveCommitHash resolves the commit of an action version once per process, as the same
// actions (e.g. actions/checkout@v4) are used by most repositories of an owner. Concurrent calls for
// the same action wait for the first one. Failures other than an unresolved version are not cached.
func cachedResolveCommitHash(ctx context.Context, action, version string) (string, string, error) {
	key := actionRepository(action) + "@" + version

	v, _ := resolvedCommits.LoadOrStore(key, &resolvedCommit{})
	c := v.(*resolvedCommit)
	c.once.Do(func() {
		c.hash, c.version, c.err = ResolveCommitHashForAction(ctx, action, version)
	})

	if c.err != nil && !errors.Is(c.err, errUnresolvedVersion) {
		resolvedCommits.CompareAndDelete(key, v)
	}

	return c.hash, c.version, c.err
}
