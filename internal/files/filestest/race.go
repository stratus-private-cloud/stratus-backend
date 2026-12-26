package filestest

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage/disk"
)

// held is a store whose PutFile waits to be let through, which is a write
// stopped between checking its folder and committing its row.
type held struct {
	db.Store
	reached chan struct{}
	release chan struct{}
	once    *sync.Once
}

func (h held) Tx(ctx context.Context, fn func(db.Repo) error) error {
	return h.Store.Tx(ctx, func(r db.Repo) error { return fn(heldRepo{Repo: r, held: h}) })
}

type heldRepo struct {
	db.Repo
	held held
}

func (r heldRepo) PutFile(ctx context.Context, f db.File) (db.File, error) {
	r.held.once.Do(func() { close(r.held.reached) })
	<-r.held.release
	return r.Repo.PutFile(ctx, f)
}

// NoRowUnderAFolderThatLeft is #673, for each engine's own tests to run
// against a store of theirs: a write that has checked its folder and a delete
// of that folder must not both go through, or the row is committed under a
// parent that is gone and is in no listing. SQLite's single writer never
// allowed it; PostgreSQL and MySQL did.
func NoRowUnderAFolderThatLeft(t *testing.T, meta db.Store) {
	t.Helper()
	blobs, err := disk.New(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = blobs.Close() })

	const owner = "edu"
	h := held{Store: meta, reached: make(chan struct{}), release: make(chan struct{}), once: &sync.Once{}}
	s := files.New(blobs, h)
	if _, err = s.Mkdir(t.Context(), owner, "roll"); err != nil {
		t.Fatal(err)
	}

	var wrote, removed error
	var both sync.WaitGroup
	both.Go(func() {
		_, wrote = s.Write(t.Context(), owner, "roll/a.jpg", strings.NewReader("a"), 1, "image/jpeg")
	})
	<-h.reached
	both.Go(func() { removed = s.Remove(t.Context(), owner, "roll") })
	// Long enough for a delete nothing holds back to commit.
	time.Sleep(300 * time.Millisecond)
	close(h.release)
	both.Wait()
	if removed != nil {
		t.Fatalf("Remove = %v", removed)
	}

	_, folder := s.Stat(t.Context(), owner, "roll")
	_, file := s.Stat(t.Context(), owner, "roll/a.jpg")
	if file == nil && errors.Is(folder, db.ErrNotFound) {
		t.Errorf("a row was committed under a folder that is gone (Write = %v)", wrote)
	}
}
