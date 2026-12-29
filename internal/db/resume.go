package db

import (
	"context"
	"time"
)

// PlayQueue is what a player was in the middle of: the tracks lined up, which
// of them was playing and how far in. There is one, not one per client, since
// its whole purpose is that another device picks it up.
type PlayQueue struct {
	// FileIDs is the queue in order, and is what SetPlayQueue writes. A read
	// leaves it empty: what the queue holds now is PlayQueueTracks.
	FileIDs []int64
	// Current is the file that was playing, or zero when none was named or it
	// has been deleted since.
	Current    int64
	PositionMS int64
	Changed    time.Time
	// ChangedBy is the client that saved it, by the name it gives itself.
	ChangedBy string
}

// Normalize is PlayQueue the way every driver stores it.
func (q PlayQueue) Normalize() PlayQueue {
	q.Changed = q.Changed.UTC().Truncate(time.Millisecond)
	return q
}

// Bookmark is a position kept in one track, with a note.
type Bookmark struct {
	FileID     int64
	PositionMS int64
	Comment    string
	Created    time.Time
	Changed    time.Time
}

// Normalize is Bookmark the way every driver stores it.
func (b Bookmark) Normalize() Bookmark {
	b.Created = b.Created.UTC().Truncate(time.Millisecond)
	b.Changed = b.Changed.UTC().Truncate(time.Millisecond)
	return b
}

// Resume is the repository for where playback was left (#687). No owner, as
// passkeys have none: there is one user.
type Resume interface {
	// SetPlayQueue replaces the queue with q, and an empty q.FileIDs leaves
	// none. It is several statements, so the caller gives it a transaction. A
	// file that is not there is ErrNotFound.
	SetPlayQueue(ctx context.Context, q PlayQueue) error

	// PlayQueue returns the queue without its tracks, or ErrNotFound when
	// none is saved.
	PlayQueue(ctx context.Context) (PlayQueue, error)

	// PlayQueueTracks returns what the queue holds, in its order. Like
	// PlaylistTracks it lists only what the library can play.
	PlayQueueTracks(ctx context.Context) ([]Track, error)

	// PutBookmark keeps b, replacing the position and comment of one already
	// on that file and keeping when it was first made. A file that is not
	// there is ErrNotFound.
	PutBookmark(ctx context.Context, b Bookmark) error

	// DeleteBookmark removes the one on fileID, and is not an error when
	// there is none.
	DeleteBookmark(ctx context.Context, fileID int64) error

	// Bookmarks lists them, most recently changed first. One whose file was
	// deleted went with it.
	Bookmarks(ctx context.Context) ([]Bookmark, error)
}
