package files

import (
	"context"
	"errors"
)

// ErrLocked is a write to a path somebody holds a lock on.
var ErrLocked = errors.New("files: locked")

// Locks is the table of claims on paths, which belongs to WebDAV: LOCK is its
// method and nothing else here has one. It is asked from this package so that
// a lock binds every door (#674) -- an editor holding one over WebDAV used to
// be overwritten from the web, by a resumable upload or over SFTP, and its
// next save silently won.
type Locks interface {
	// Hold claims each path until release is called, or answers an error
	// wrapping ErrLocked when somebody else holds one of them or a folder
	// above it.
	Hold(paths ...string) (release func(), err error)
}

// WithLocks has every write ask first. Without it nothing is asked, which is
// every test and the import.
func WithLocks(l Locks) Option {
	return func(s *Service) { s.locks = l }
}

type locksSettled struct{}

// LocksSettled marks a request whose locks have been answered for already.
// WebDAV's own gate does that with the client's If header in hand, and a
// second question here would be refused by the claim the first one took.
func LocksSettled(ctx context.Context) context.Context {
	return context.WithValue(ctx, locksSettled{}, true)
}

// hold claims the paths a write is about to change.
func (s *Service) hold(ctx context.Context, paths ...string) (func(), error) {
	if s.locks == nil || ctx.Value(locksSettled{}) != nil {
		return func() {}, nil
	}
	return s.locks.Hold(paths...)
}
