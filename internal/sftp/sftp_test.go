package sftp_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	pkgsftp "github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/stratus-private-cloud/stratus-backend/internal/auth"
	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/files/filestest"
	"github.com/stratus-private-cloud/stratus-backend/internal/music"
	"github.com/stratus-private-cloud/stratus-backend/internal/sftp"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage"
)

const owner, password = "edu", "secret"

type fixture struct {
	files  *files.Service
	blobs  storage.Storage
	meta   db.Store
	addr   string
	signer ssh.Signer
}

// serve runs the real server over the real file layer on a loopback port, and
// talks to it with a real SSH client: an adapter tested only against fakes
// tests the fakes.
func serve(t *testing.T, opts ...files.Option) fixture {
	t.Helper()
	blobs, meta := filestest.Backends(t)
	service := files.New(blobs, meta, opts...)
	signer, err := sftp.HostKey(t.Context(), "", meta, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	verifier := auth.NewThrottle(auth.Credentials{Username: owner, Password: password}, auth.DefaultThrottle)
	server := sftp.New(t.Context(), signer, verifier, owner, service, sftp.Sources{
		Dates: meta, Music: meta, People: meta, Faces: func() bool { return false },
		Trash: service, Playlists: music.New(meta),
	})

	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(t.Context(), l) }()
	// t.Context is cancelled before cleanups run, and the backends' temporary
	// directory is removed after this one: wait for the server to let go.
	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Errorf("Serve = %v", err)
		}
	})
	return fixture{files: service, blobs: blobs, meta: meta, addr: l.Addr().String(), signer: signer}
}

func (f fixture) dial(t *testing.T, pass string) (*ssh.Client, error) {
	t.Helper()
	return ssh.Dial("tcp", f.addr, &ssh.ClientConfig{
		User:            owner,
		Auth:            []ssh.AuthMethod{ssh.Password(pass)},
		HostKeyCallback: ssh.FixedHostKey(f.signer.PublicKey()),
		Timeout:         5 * time.Second,
	})
}

func (f fixture) client(t *testing.T) *pkgsftp.Client {
	t.Helper()
	conn, err := f.dial(t, password)
	if err != nil {
		t.Fatal(err)
	}
	c, err := pkgsftp.NewClient(conn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = c.Close()
		_ = conn.Close()
	})
	return c
}

func TestAWrongPasswordIsRefused(t *testing.T) {
	t.Parallel()
	f := serve(t)
	if conn, err := f.dial(t, "wrong"); err == nil {
		_ = conn.Close()
		t.Fatal("a wrong password was let in")
	}
}

func TestTheRootHoldsTheTreeAndTheCollections(t *testing.T) {
	t.Parallel()
	f := serve(t)
	c := f.client(t)

	entries, err := c.ReadDir("/")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			t.Errorf("%s in the root is not a directory", e.Name())
		}
		names = append(names, e.Name())
	}
	if got := strings.Join(names, " "); got != "files music people photos playlists trash videos" {
		t.Fatalf("root = %s", got)
	}
	if _, err := c.Create("/notes.txt"); err == nil {
		t.Error("a file was written beside /files")
	}
	if err := c.Mkdir("/files"); err == nil {
		t.Error("/files itself was made again")
	}
}

// TestALargeUploadArrivesWhole: pkg/sftp's client pipelines its writes and its
// server hands them to eight workers, so the chunks of an in-order upload reach
// the writer out of order -- which is what the reordering is for.
func TestALargeUploadArrivesWhole(t *testing.T) {
	t.Parallel()
	f := serve(t)
	c := f.client(t)

	want := make([]byte, 5<<20+123)
	if _, err := rand.Read(want); err != nil {
		t.Fatal(err)
	}
	if err := c.Mkdir("/files/photos"); err != nil {
		t.Fatal(err)
	}
	w, err := c.Create("/files/photos/big.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.ReadFrom(bytes.NewReader(want)); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}

	row, err := f.files.Stat(t.Context(), owner, "photos/big.bin")
	if err != nil {
		t.Fatal(err)
	}
	if row.Size != int64(len(want)) {
		t.Fatalf("stored %d bytes, want %d", row.Size, len(want))
	}

	r, err := c.Open("/files/photos/big.bin")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	var got bytes.Buffer
	if _, err := r.WriteTo(&got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Fatal("what was read back is not what was written")
	}
}

func TestAWriteFarOutOfOrderIsRefusedAndNothingLands(t *testing.T) {
	t.Parallel()
	f := serve(t)
	c := f.client(t)

	w, err := c.Create("/files/holes.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteAt([]byte("late"), 64<<20); err == nil {
		t.Error("a write 64 MiB ahead was taken")
	}
	_ = w.Close()
	if _, err := f.files.Stat(t.Context(), owner, "holes.bin"); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("Stat = %v, want nothing stored", err)
	}
}

func TestADroppedConnectionCommitsNothing(t *testing.T) {
	t.Parallel()
	f := serve(t)
	conn, err := f.dial(t, password)
	if err != nil {
		t.Fatal(err)
	}
	c, err := pkgsftp.NewClient(conn)
	if err != nil {
		t.Fatal(err)
	}
	w, err := c.Create("/files/half.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(make([]byte, 64<<10)); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()

	// The server notices the connection going on its own time.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := f.files.Stat(t.Context(), owner, "half.bin"); err == nil {
			t.Fatal("half an upload was committed")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestTheTreeIsWalkedAndChanged(t *testing.T) {
	t.Parallel()
	f := serve(t)
	c := f.client(t)
	put := func(p, body string) {
		t.Helper()
		w, err := c.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}

	if err := c.Mkdir("/files/docs"); err != nil {
		t.Fatal(err)
	}
	put("/files/docs/a.txt", "alpha")
	put("/files/docs/b.txt", "beta")

	entries, err := c.ReadDir("/files/docs")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"a.txt", "b.txt"}) {
		t.Errorf("listing = %v", names)
	}
	st, err := c.Stat("/files/docs/a.txt")
	if err != nil || st.Size() != 5 || st.IsDir() {
		t.Fatalf("Stat = %v, %v", st, err)
	}
	if _, err = c.Stat("/files/docs/missing"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Stat of nothing = %v, want not exist", err)
	}

	// An overwrite replaces, as a PUT does.
	put("/files/docs/a.txt", "ALPHA!")
	r, err := c.Open("/files/docs/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(r)
	_ = r.Close()
	if string(got) != "ALPHA!" {
		t.Errorf("after overwrite = %q", got)
	}

	if err = c.Chmod("/files/docs/a.txt", 0o600); err != nil {
		t.Errorf("chmod = %v, want accepted and ignored", err)
	}
	if err = c.Chtimes("/files/docs/a.txt", time.Now(), time.Now()); err != nil {
		t.Errorf("chtimes = %v, want accepted and ignored", err)
	}
	if err = c.Symlink("/files/docs/a.txt", "/files/docs/link"); err == nil {
		t.Error("a symlink was made")
	}

	if err = c.Rename("/files/docs/b.txt", "/files/docs/c.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err = f.files.Stat(t.Context(), owner, "docs/c.txt"); err != nil {
		t.Errorf("after rename: %v", err)
	}

	if err = c.RemoveDirectory("/files/docs"); err == nil {
		t.Error("a directory with files in it was removed")
	}
	if err = c.Remove("/files/docs/c.txt"); err != nil {
		t.Fatal(err)
	}
	batches, err := f.files.Trash(t.Context(), owner, db.TrashCursor{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(batches) != 1 {
		t.Errorf("trash holds %d deletions, want the one", len(batches))
	}
	if err = c.Remove("/files/docs/a.txt"); err != nil {
		t.Fatal(err)
	}
	if err = c.RemoveDirectory("/files/docs"); err != nil {
		t.Errorf("an empty directory: %v", err)
	}
}

func TestTheHostKeyIsKept(t *testing.T) {
	t.Parallel()
	_, meta := filestest.Backends(t)

	none, err := sftp.LoadHostKey(t.Context(), "", meta)
	if err != nil || none != nil {
		t.Fatalf("before any = %v, %v; want nothing", none, err)
	}
	first, err := sftp.HostKey(t.Context(), "", meta, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	again, err := sftp.HostKey(t.Context(), "", meta, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if sftp.Fingerprint(first) != sftp.Fingerprint(again) {
		t.Error("a second start made a second key")
	}
	if first.PublicKey().Type() != ssh.KeyAlgoED25519 {
		t.Errorf("key type = %s", first.PublicKey().Type())
	}
}

// TestWhatIsNotTheTreeIsRefused: the root and anything beside /files are not
// rows, and a name the tree cannot hold is the client's mistake.
func TestWhatIsNotTheTreeIsRefused(t *testing.T) {
	t.Parallel()
	f := serve(t)
	c := f.client(t)

	if _, err := c.Open("/files"); err == nil {
		t.Error("/files was opened as a file")
	}
	if _, err := c.Open("/elsewhere.txt"); err == nil {
		t.Error("a file beside /files was opened")
	}
	if _, err := c.Stat("/elsewhere"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Stat beside /files = %v, want not exist", err)
	}
	if _, err := c.ReadDir("/elsewhere"); err == nil {
		t.Error("a directory beside /files was listed")
	}
	st, err := c.Stat("/files")
	if err != nil || !st.IsDir() {
		t.Errorf("Stat /files = %v, %v", st, err)
	}
	if _, err = c.Open("/files/missing.txt"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Open of nothing = %v, want not exist", err)
	}
	if err = c.Rename("/files", "/files/x"); err == nil {
		t.Error("/files itself was renamed")
	}
	if err = c.Remove("/files"); err == nil {
		t.Error("/files itself was removed")
	}
	if err = c.RemoveDirectory("/files"); err == nil {
		t.Error("/files itself was removed as a directory")
	}
	if err = c.Mkdir("/files/a\x01b"); err == nil {
		t.Error("a name with a control character was made")
	}
	// The client falls back to rmdir when remove is refused, so what this
	// asks is that neither takes a directory with something in it.
	if err = c.MkdirAll("/files/docs/inner"); err != nil {
		t.Fatal(err)
	}
	if err = c.Remove("/files/docs"); err == nil {
		t.Error("remove took a directory with something in it")
	}
	if err = c.Chmod("/elsewhere", 0o600); err == nil {
		t.Error("chmod beside /files was accepted")
	}
}

// TestAnAppendIsRefused: adding to the end of stored bytes is a write into a
// blob, which no store here can do.
func TestAnAppendIsRefused(t *testing.T) {
	t.Parallel()
	f := serve(t)
	c := f.client(t)
	w, err := c.Create("/files/log.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write([]byte("one\n")); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = c.OpenFile("/files/log.txt", os.O_WRONLY|os.O_APPEND); err == nil {
		t.Error("an append was opened")
	}
	if _, err = c.OpenFile("/files/log.txt", os.O_WRONLY); err == nil {
		t.Error("a write into the middle of a stored file was opened")
	}
}

func TestAConfiguredHostKeyWins(t *testing.T) {
	t.Parallel()
	_, meta := filestest.Backends(t)
	stored, err := sftp.HostKey(t.Context(), "", meta, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	_, other := filestest.Backends(t)
	generated, err := sftp.HostKey(t.Context(), "", other, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	pemKey, err := other.Settings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	configured, err := sftp.LoadHostKey(t.Context(), pemKey[sftp.HostKeySetting], meta)
	if err != nil {
		t.Fatal(err)
	}
	if sftp.Fingerprint(configured) != sftp.Fingerprint(generated) || sftp.Fingerprint(configured) == sftp.Fingerprint(stored) {
		t.Error("the stored key was used over the configured one")
	}
	if _, err := sftp.HostKey(t.Context(), "not a key", meta, time.Now()); err == nil {
		t.Error("a configured key that does not parse was accepted")
	}
}
