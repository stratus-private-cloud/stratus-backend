package dbtest

import (
	"errors"
	"testing"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
)

// RunResume executes the play queue and bookmark cases against the store
// built by newStore. A store, since a queue is saved in a transaction.
func RunResume(t *testing.T, newStore func(t *testing.T) db.Store) {
	t.Helper()

	cases := []struct {
		name string
		fn   func(t *testing.T, s db.Store)
	}{
		{"a queue comes back as it was saved, and the next one replaces it", queueRoundTrip},
		{"a queue saved empty is no queue", queueCleared},
		{"a deleted file leaves the queue, and is no longer what was playing", queueCascade},
		{"a queue naming a file that is not there is not saved at all", queueMissingFile},
		{"a long queue is stored whole", queueLong},
		{"a bookmark is kept, moved and deleted", bookmarkRoundTrip},
		{"a bookmark goes with its file, and one on no file is ErrNotFound", bookmarkCascade},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.fn(t, newStore(t))
		})
	}
}

var resumeAt = time.Date(2024, 9, 1, 20, 0, 0, 125_000_000, time.UTC)

func saveQueue(t *testing.T, s db.Store, q db.PlayQueue) error {
	t.Helper()
	return s.Tx(t.Context(), func(r db.Repo) error { return r.SetPlayQueue(t.Context(), q) })
}

func queueTitles(t *testing.T, s db.Repo) []string {
	t.Helper()
	got, err := s.PlayQueueTracks(t.Context())
	if err != nil {
		t.Fatalf("PlayQueueTracks: %v", err)
	}
	return trackTitles(got)
}

func queueRoundTrip(t *testing.T, s db.Store) {
	if _, err := s.PlayQueue(t.Context()); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("PlayQueue of nothing = %v, want ErrNotFound", err)
	}
	a := track(t, s, owner, "music/a.flac", song("Autechre", "Autechre", "Tri Repetae", "Rotar", 1))
	b := track(t, s, owner, "music/b.flac", song("Burial", "Burial", "Untrue", "Archangel", 1))

	first := db.PlayQueue{FileIDs: []int64{b.ID, a.ID, b.ID}, Current: a.ID, PositionMS: 45_000, Changed: resumeAt, ChangedBy: "phone"}
	if err := saveQueue(t, s, first); err != nil {
		t.Fatal(err)
	}
	got, err := s.PlayQueue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Current != a.ID || got.PositionMS != 45_000 || !got.Changed.Equal(resumeAt) || got.ChangedBy != "phone" {
		t.Errorf("PlayQueue = %+v", got)
	}
	if titles := queueTitles(t, s); !equal(titles, []string{"Archangel", "Rotar", "Archangel"}) {
		t.Errorf("tracks = %v, want the order saved, the repeat included", titles)
	}

	// No current track is a queue all the same.
	if err = saveQueue(t, s, db.PlayQueue{FileIDs: []int64{a.ID}, Changed: resumeAt.Add(time.Hour), ChangedBy: "desk"}); err != nil {
		t.Fatal(err)
	}
	got, err = s.PlayQueue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Current != 0 || got.PositionMS != 0 || got.ChangedBy != "desk" {
		t.Errorf("PlayQueue after a second save = %+v", got)
	}
	if titles := queueTitles(t, s); !equal(titles, []string{"Rotar"}) {
		t.Errorf("tracks after a second save = %v", titles)
	}
}

func queueCleared(t *testing.T, s db.Store) {
	a := track(t, s, owner, "music/a.flac", song("Autechre", "Autechre", "Tri Repetae", "Rotar", 1))
	if err := saveQueue(t, s, db.PlayQueue{FileIDs: []int64{a.ID}, Current: a.ID, Changed: resumeAt}); err != nil {
		t.Fatal(err)
	}
	if err := saveQueue(t, s, db.PlayQueue{Changed: resumeAt}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PlayQueue(t.Context()); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("PlayQueue after an empty save = %v, want ErrNotFound", err)
	}
	if titles := queueTitles(t, s); len(titles) != 0 {
		t.Errorf("tracks = %v, want none", titles)
	}
}

func queueCascade(t *testing.T, s db.Store) {
	a := track(t, s, owner, "music/a.flac", song("Autechre", "Autechre", "Tri Repetae", "Rotar", 1))
	b := track(t, s, owner, "music/b.flac", song("Burial", "Burial", "Untrue", "Archangel", 1))
	c := track(t, s, owner, "music/c.flac", song("Coil", "Coil", "Horse Rotorvator", "Ostia", 1))
	if err := saveQueue(t, s, db.PlayQueue{FileIDs: []int64{a.ID, b.ID, c.ID}, Current: a.ID, PositionMS: 7, Changed: resumeAt}); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteFile(t.Context(), owner, "music/a.flac"); err != nil {
		t.Fatal(err)
	}
	// And one that is no longer audio is not listed.
	photo := song("", "", "", "", 0)
	photo.Kind, photo.FileID = db.KindImage, c.ID
	if err := s.PutMedia(t.Context(), photo); err != nil {
		t.Fatal(err)
	}

	if titles := queueTitles(t, s); !equal(titles, []string{"Archangel"}) {
		t.Errorf("tracks = %v, want what is left and still audio", titles)
	}
	got, err := s.PlayQueue(t.Context())
	if err != nil {
		t.Fatalf("PlayQueue after its current file was deleted: %v", err)
	}
	if got.Current != 0 {
		t.Errorf("current = %d, want none", got.Current)
	}
}

func queueMissingFile(t *testing.T, s db.Store) {
	a := track(t, s, owner, "music/a.flac", song("Autechre", "Autechre", "Tri Repetae", "Rotar", 1))
	if err := saveQueue(t, s, db.PlayQueue{FileIDs: []int64{a.ID}, Changed: resumeAt, ChangedBy: "phone"}); err != nil {
		t.Fatal(err)
	}

	for name, q := range map[string]db.PlayQueue{
		"an entry":    {FileIDs: []int64{a.ID, 424242}, Changed: resumeAt, ChangedBy: "desk"},
		"the current": {FileIDs: []int64{a.ID}, Current: 424242, Changed: resumeAt, ChangedBy: "desk"},
	} {
		if err := saveQueue(t, s, q); !errors.Is(err, db.ErrNotFound) {
			t.Errorf("saving a queue with %s that is not there = %v, want ErrNotFound", name, err)
		}
	}
	got, err := s.PlayQueue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.ChangedBy != "phone" {
		t.Errorf("the queue is %q's, want the one saved before the refusals", got.ChangedBy)
	}
	if titles := queueTitles(t, s); !equal(titles, []string{"Rotar"}) {
		t.Errorf("tracks = %v", titles)
	}
}

func queueLong(t *testing.T, s db.Store) {
	a := track(t, s, owner, "music/a.flac", song("Autechre", "Autechre", "Tri Repetae", "Rotar", 1))
	// Past one batch of the insert, and not a multiple of it.
	ids := make([]int64, 2500)
	for i := range ids {
		ids[i] = a.ID
	}
	if err := saveQueue(t, s, db.PlayQueue{FileIDs: ids, Changed: resumeAt}); err != nil {
		t.Fatal(err)
	}
	if got := queueTitles(t, s); len(got) != len(ids) {
		t.Errorf("%d tracks, want %d", len(got), len(ids))
	}
}

func bookmarksOf(t *testing.T, s db.Repo) []db.Bookmark {
	t.Helper()
	got, err := s.Bookmarks(t.Context())
	if err != nil {
		t.Fatalf("Bookmarks: %v", err)
	}
	return got
}

func bookmarkRoundTrip(t *testing.T, s db.Store) {
	if got := bookmarksOf(t, s); len(got) != 0 {
		t.Fatalf("Bookmarks of nothing = %v", got)
	}
	a := track(t, s, owner, "music/a.flac", song("Autechre", "Autechre", "Tri Repetae", "Rotar", 1))
	b := track(t, s, owner, "music/b.flac", song("Burial", "Burial", "Untrue", "Archangel", 1))

	first := db.Bookmark{FileID: a.ID, PositionMS: 1000, Comment: "the drop", Created: resumeAt, Changed: resumeAt}
	second := db.Bookmark{FileID: b.ID, PositionMS: 2000, Created: resumeAt.Add(time.Minute), Changed: resumeAt.Add(time.Minute)}
	for _, bm := range []db.Bookmark{first, second} {
		if err := s.PutBookmark(t.Context(), bm); err != nil {
			t.Fatalf("PutBookmark: %v", err)
		}
	}
	if got := bookmarksOf(t, s); len(got) != 2 || got[0] != second || got[1] != first {
		t.Errorf("Bookmarks = %+v, want the newer first", got)
	}

	// Moving one keeps when it was made.
	moved := db.Bookmark{FileID: a.ID, PositionMS: 9000, Comment: "later", Created: resumeAt.Add(time.Hour), Changed: resumeAt.Add(time.Hour)}
	if err := s.PutBookmark(t.Context(), moved); err != nil {
		t.Fatal(err)
	}
	moved.Created = resumeAt
	if got := bookmarksOf(t, s); len(got) != 2 || got[0] != moved {
		t.Errorf("Bookmarks after a move = %+v, want %+v first", got, moved)
	}

	for range 2 {
		if err := s.DeleteBookmark(t.Context(), a.ID); err != nil {
			t.Fatalf("DeleteBookmark: %v", err)
		}
	}
	if got := bookmarksOf(t, s); len(got) != 1 || got[0] != second {
		t.Errorf("Bookmarks after a delete = %+v", got)
	}
}

func bookmarkCascade(t *testing.T, s db.Store) {
	a := track(t, s, owner, "music/a.flac", song("Autechre", "Autechre", "Tri Repetae", "Rotar", 1))
	if err := s.PutBookmark(t.Context(), db.Bookmark{FileID: a.ID, Created: resumeAt, Changed: resumeAt}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteFile(t.Context(), owner, "music/a.flac"); err != nil {
		t.Fatal(err)
	}
	if got := bookmarksOf(t, s); len(got) != 0 {
		t.Errorf("Bookmarks = %v after the file was deleted", got)
	}
	err := s.PutBookmark(t.Context(), db.Bookmark{FileID: 424242, Created: resumeAt, Changed: resumeAt})
	if !errors.Is(err, db.ErrNotFound) {
		t.Errorf("PutBookmark on a file that is not there = %v, want ErrNotFound", err)
	}
}

// ResumeOnAClosedStore asserts every call here answers an error once the
// store is closed: the error paths a driver test cannot otherwise reach.
func ResumeOnAClosedStore(t *testing.T, store db.Store) {
	t.Helper()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	calls := map[string]func() error{
		"SetPlayQueue":    func() error { return store.SetPlayQueue(ctx, db.PlayQueue{FileIDs: []int64{1}, Changed: resumeAt}) },
		"PlayQueue":       func() error { _, err := store.PlayQueue(ctx); return err },
		"PlayQueueTracks": func() error { _, err := store.PlayQueueTracks(ctx); return err },
		"PutBookmark": func() error {
			return store.PutBookmark(ctx, db.Bookmark{FileID: 1, Created: resumeAt, Changed: resumeAt})
		},
		"DeleteBookmark": func() error { return store.DeleteBookmark(ctx, 1) },
		"Bookmarks":      func() error { _, err := store.Bookmarks(ctx); return err },
	}
	for name, call := range calls {
		if err := call(); err == nil {
			t.Errorf("%s against a closed store reported no error", name)
		}
	}
}
