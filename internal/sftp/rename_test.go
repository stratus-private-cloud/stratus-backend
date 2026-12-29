package sftp_test

import (
	"errors"
	"io"
	"os"
	"testing"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/files/filestest"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage"
)

// TestAPosixRenameReplacesAFile is #688: saving through a temporary file and
// a rename over the original is what sshfs, gvfs and WinSCP do, and the
// rename was refused because the name was taken.
func TestAPosixRenameReplacesAFile(t *testing.T) {
	t.Parallel()
	f := serve(t)
	c := f.client(t)
	put := func(p, body string) {
		t.Helper()
		w, err := c.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
		if err = w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	put("/files/notes.txt", "old")
	put("/files/.notes.txt.tmp", "new")
	old, err := f.files.Stat(t.Context(), owner, "notes.txt")
	if err != nil {
		t.Fatal(err)
	}

	// The plain rename is the one that may not replace.
	if err = c.Rename("/files/.notes.txt.tmp", "/files/notes.txt"); err == nil {
		t.Fatal("a plain rename replaced a file")
	}
	if err = c.PosixRename("/files/.notes.txt.tmp", "/files/notes.txt"); err != nil {
		t.Fatalf("PosixRename over a file: %v", err)
	}

	r, _, err := f.files.Open(t.Context(), owner, "notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(r)
	_ = r.Close()
	if string(got) != "new" {
		t.Errorf("notes.txt holds %q, want what was renamed over it", got)
	}
	if _, err = c.Stat("/files/.notes.txt.tmp"); err == nil {
		t.Error("the temporary file is still there")
	}
	// Replaced, not deleted: nothing in the trash and no bytes kept.
	if batches, terr := f.files.Trash(t.Context(), owner, db.TrashCursor{}, 10); terr != nil || len(batches) != 0 {
		t.Errorf("the trash = %+v, %v; want nothing in it", batches, terr)
	}
	if _, err = f.blobs.Stat(t.Context(), old.BlobKey); err == nil {
		t.Error("the replaced blob is still in the store")
	}

	// A folder is not replaced, and does not replace.
	if err = c.Mkdir("/files/docs"); err != nil {
		t.Fatal(err)
	}
	if err = c.PosixRename("/files/notes.txt", "/files/docs"); err == nil {
		t.Error("a file was renamed over a folder")
	}
	if err = c.PosixRename("/files/docs", "/files/notes.txt"); err == nil {
		t.Error("a folder was renamed over a file")
	}
	if err = c.PosixRename("/files/notes.txt", "/files/docs/notes.txt"); err != nil {
		t.Errorf("PosixRename onto a free name: %v", err)
	}
}

func TestStatVFSSaysHowMuchRoomThereIs(t *testing.T) {
	t.Parallel()
	f := serve(t)
	c := f.client(t)

	vfs, err := c.StatVFS("/files")
	if err != nil {
		t.Fatalf("StatVFS: %v", err)
	}
	free, err := f.blobs.FreeSpace(t.Context())
	if err != nil || free == storage.Unlimited {
		t.Fatalf("FreeSpace = %d, %v", free, err)
	}
	// The disk moves under a parallel suite, so near and not equal.
	got, want := vfs.FreeSpace(), uint64(free) //nolint:gosec // a disk's free room
	if got == 0 || got > 2*want || want > 2*got {
		t.Errorf("StatVFS says %d bytes free, the store %d", got, want)
	}
	if vfs.Namemax == 0 {
		t.Errorf("Namemax = %d", vfs.Namemax)
	}
}

// TestALockedFileIsRefused is #674 on this wire: permission denied, which is
// the nearest thing SFTP has to somebody else's lock.
func TestALockedFileIsRefused(t *testing.T) {
	t.Parallel()
	locks := filestest.LockedAt()
	f := serve(t, files.WithLocks(locks))
	c := f.client(t)
	w, err := c.Create("/files/notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}

	locks.Set("notes.txt")
	if err = c.Remove("/files/notes.txt"); !errors.Is(err, os.ErrPermission) {
		t.Errorf("removing a locked file = %v, want permission denied", err)
	}
	if _, err = f.files.Stat(t.Context(), owner, "notes.txt"); err != nil {
		t.Errorf("the locked file is gone: %v", err)
	}
}
