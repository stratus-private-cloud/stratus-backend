package filestest

import (
	"fmt"
	"slices"
	"sync"

	"github.com/stratus-private-cloud/stratus-backend/internal/files"
)

// Locked is a lock table in which somebody else holds each of those paths,
// for an adapter's tests: what they assert is what a refusal looks like on
// their wire, and the table that decides one is internal/dav's.
type Locked struct {
	mu    sync.Mutex
	paths []string
	held  int
}

// LockedAt holds paths.
func LockedAt(paths ...string) *Locked { return &Locked{paths: paths} }

// Hold implements files.Locks.
func (l *Locked) Hold(paths ...string) (func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, p := range paths {
		if slices.Contains(l.paths, p) {
			return nil, fmt.Errorf("%w: %q", files.ErrLocked, p)
		}
	}
	l.held++
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.held--
	}, nil
}

// Set changes which paths are held, and none gives every one back.
func (l *Locked) Set(paths ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.paths = paths
}

// Held is how many claims have not been released.
func (l *Locked) Held() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.held
}
