package dav_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/stratus-private-cloud/stratus-backend/internal/dav"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/files/filestest"
)

// TestALockBindsEveryDoor is #674: the file layer asks the table LOCK writes
// to, so what a WebDAV client holds is refused to the web, tus and SFTP --
// which all end in these calls -- and WebDAV is not refused by itself.
func TestALockBindsEveryDoor(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)
	locks := dav.NewLocks()
	svc := files.New(blobs, meta, files.WithLocks(locks))
	h := withUser(dav.HandlerWithLocks(prefix, svc, meta, locks), "edu")
	ctx := t.Context()
	write := func(p string) error {
		_, err := svc.Write(ctx, "edu", p, strings.NewReader("theirs"), 6, "text/plain")
		return err
	}

	// Nothing locked: both doors write, and a PUT's own claim is given back.
	if rec := do(t, h, http.MethodPut, "/files/notes.txt", "mine"); rec.Code != http.StatusCreated {
		t.Fatalf("PUT = %d, want 201", rec.Code)
	}
	if err := write("notes.txt"); err != nil {
		t.Fatalf("a write to an unlocked file = %v", err)
	}
	if rec := do(t, h, "MKCOL", "/files/album", ""); rec.Code != http.StatusCreated {
		t.Fatalf("MKCOL = %d, want 201", rec.Code)
	}

	file := do(t, h, "LOCK", "/files/notes.txt", lockRequest)
	folder := do(t, h, "LOCK", "/files/album", lockRequest)
	// A LOCK on nothing makes the empty file under its own lock.
	fresh := do(t, h, "LOCK", "/files/new.txt", lockRequest)
	if file.Code != http.StatusOK || folder.Code != http.StatusOK || fresh.Code != http.StatusCreated {
		t.Fatalf("LOCK = %d, %d, %d, want 200, 200, 201", file.Code, folder.Code, fresh.Code)
	}

	for name, err := range map[string]error{
		"a write":                  write("notes.txt"),
		"a write under the folder": write("album/photo.jpg"),
		"a delete":                 svc.Remove(ctx, "edu", "notes.txt"),
		"a move away":              svc.Move(ctx, "edu", "notes.txt", "other.txt"),
		"a move onto itself":       svc.Move(ctx, "edu", "notes.txt", "notes.txt"),
	} {
		if !errors.Is(err, files.ErrLocked) {
			t.Errorf("%s against a WebDAV lock = %v, want ErrLocked", name, err)
		}
	}
	if err := write("elsewhere.txt"); err != nil {
		t.Errorf("a write beside the locks = %v", err)
	}

	// The holder carries on, and is the only one who does.
	token := file.Header().Get("Lock-Token")
	if rec := do(t, h, http.MethodPut, "/files/notes.txt", "saved", "If", "("+token+")"); rec.Code != http.StatusNoContent {
		t.Errorf("the holder's PUT = %d, want 204", rec.Code)
	}
	if rec := do(t, h, http.MethodPut, "/files/notes.txt", "other"); rec.Code != dav.StatusLocked {
		t.Errorf("a PUT without the token = %d, want 423", rec.Code)
	}

	if rec := do(t, h, "UNLOCK", "/files/notes.txt", "", "Lock-Token", token); rec.Code != http.StatusNoContent {
		t.Fatalf("UNLOCK = %d, want 204", rec.Code)
	}
	if err := write("notes.txt"); err != nil {
		t.Errorf("a write once the lock is given back = %v", err)
	}
}
