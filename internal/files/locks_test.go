package files_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/files/filestest"
)

// TestALockRefusesEveryWrite is #674 from this side: whichever door a write
// comes through, it asks the table first, and a refusal changes nothing.
func TestALockRefusesEveryWrite(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)
	locks := filestest.LockedAt()
	s := files.New(blobs, meta, files.WithLocks(locks))
	ctx := t.Context()
	put := func(p string) error {
		_, err := s.Write(ctx, "edu", p, strings.NewReader("mine"), 4, "text/plain")
		return err
	}
	for _, p := range []string{"held.txt", "free.txt"} {
		if err := put(p); err != nil {
			t.Fatal(err)
		}
	}
	u, err := s.BeginUpload(ctx, "edu", "held.txt", 0, "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	locks.Set("held.txt")

	refused := map[string]func() error{
		"Write": func() error { return put("held.txt") },
		"Reserve": func() error {
			_, rerr := s.Reserve(ctx, "edu", "held.txt", "text/plain")
			return rerr
		},
		"Remove":        func() error { return s.Remove(ctx, "edu", "held.txt") },
		"Move from":     func() error { return s.Move(ctx, "edu", "held.txt", "other.txt") },
		"MoveOver onto": func() error { return s.MoveOver(ctx, "edu", "free.txt", "held.txt") },
		"Copy onto": func() error {
			_, cerr := s.Copy(ctx, "edu", "free.txt", "held.txt", true)
			return cerr
		},
		"BeginUpload": func() error {
			_, berr := s.BeginUpload(ctx, "edu", "held.txt", 4, "text/plain")
			return berr
		},
		"CompleteUpload": func() error {
			_, cerr := s.CompleteUpload(ctx, "edu", u.ID)
			return cerr
		},
	}
	for name, write := range refused {
		if err = write(); !errors.Is(err, files.ErrLocked) {
			t.Errorf("%s under a lock = %v, want ErrLocked", name, err)
		}
	}
	if f, serr := s.Stat(ctx, "edu", "held.txt"); serr != nil || f.Size != 4 {
		t.Errorf("the locked file is %+v, %v: a refused write changed it", f, serr)
	}

	// Whoever answered for the locks already is not asked again.
	if _, err = s.Write(files.LocksSettled(ctx), "edu", "held.txt", strings.NewReader("theirs"), 6, "text/plain"); err != nil {
		t.Errorf("a write whose locks were settled = %v", err)
	}

	// And the upload the lock stopped is still there to finish.
	locks.Set()
	if _, err = s.CompleteUpload(ctx, "edu", u.ID); err != nil {
		t.Errorf("completing once the lock is gone = %v", err)
	}
	if err = s.Remove(ctx, "edu", "held.txt"); err != nil {
		t.Errorf("Remove once the lock is gone = %v", err)
	}
	if n := locks.Held(); n != 0 {
		t.Errorf("%d claims were never given back", n)
	}
}
