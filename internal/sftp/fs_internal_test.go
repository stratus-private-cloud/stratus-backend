package sftp

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/pkg/sftp"

	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/files/filestest"
)

// TestTheWriterPutsChunksBackInOrder: what a worker delivers early is held
// until the bytes before it arrive, which is the reordering pkg/sftp's eight
// workers make necessary and a test over the wire only hits by chance.
func TestTheWriterPutsChunksBackInOrder(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)
	service := files.New(blobs, meta)

	w := newWriter(t.Context(), service, "edu", "ordered.txt")
	for _, c := range []struct {
		off  int64
		data string
	}{{8, "ijkl"}, {4, "efgh"}, {0, "abcd"}, {12, "mn"}} {
		if _, err := w.WriteAt([]byte(c.data), c.off); err != nil {
			t.Fatalf("WriteAt(%q, %d) = %v", c.data, c.off, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	body, _, err := service.Open(t.Context(), "edu", "ordered.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = body.Close() }()
	got, _ := io.ReadAll(body)
	if string(got) != "abcdefghijklmn" {
		t.Errorf("stored %q", got)
	}
}

func TestTheWriterRefusesWhatCannotBeStreamed(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)
	service := files.New(blobs, meta)

	// Behind what has already gone into the stream.
	w := newWriter(t.Context(), service, "edu", "behind.txt")
	if _, err := w.WriteAt([]byte("abcd"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteAt([]byte("ab"), 0); !errors.Is(err, sftp.ErrSSHFxOpUnsupported) {
		t.Errorf("a rewrite = %v, want unsupported", err)
	}
	if _, err := w.WriteAt([]byte("ef"), 4); err == nil {
		t.Error("a write was taken after the stream failed")
	}
	if err := w.Close(); err == nil {
		t.Error("a failed write closed cleanly")
	}

	// A hole left at the end.
	w = newWriter(t.Context(), service, "edu", "hole.txt")
	if _, err := w.WriteAt([]byte("late"), 10); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); !errors.Is(err, sftp.ErrSSHFxOpUnsupported) {
		t.Errorf("closing over a hole = %v, want unsupported", err)
	}

	// A connection that went with the handle open.
	w = newWriter(t.Context(), service, "edu", "dropped.txt")
	if _, err := w.WriteAt([]byte("abcd"), 0); err != nil {
		t.Fatal(err)
	}
	w.TransferError(io.ErrUnexpectedEOF)
	if err := w.Close(); err == nil {
		t.Error("a dropped transfer closed cleanly")
	}
	if _, err := service.Stat(t.Context(), "edu", "dropped.txt"); err == nil {
		t.Error("a dropped transfer was committed")
	}
}

// TestTheReaderAnswersBackwardsFromMemory: a read a little behind the last
// one is answered from what was kept, one a little ahead reads on rather than
// seeking, and only a jump outside the window seeks.
func TestTheReaderAnswersBackwardsFromMemory(t *testing.T) {
	t.Parallel()
	data := make([]byte, 3*readWindow)
	for i := range data {
		data[i] = byte(i * 7)
	}
	seeker := &countingSeeker{ReadSeeker: bytes.NewReader(data)}
	r := &reader{body: seeker, size: int64(len(data))}

	read := func(off int64, n int) {
		t.Helper()
		p := make([]byte, n)
		got, err := r.ReadAt(p, off)
		if err != nil && !errors.Is(err, io.EOF) {
			t.Fatalf("ReadAt(%d) = %v", off, err)
		}
		if !bytes.Equal(p[:got], data[off:off+int64(got)]) {
			t.Fatalf("ReadAt(%d) read the wrong bytes", off)
		}
	}
	read(64<<10, 32<<10)
	read(0, 32<<10)
	read(32<<10, 32<<10)
	if seeker.seeks != 0 {
		t.Errorf("%d seeks for reads inside the window, want none", seeker.seeks)
	}
	read(2*readWindow+10, 100)
	read(5, 10)
	if seeker.seeks != 2 {
		t.Errorf("%d seeks, want one more for each jump outside the window", seeker.seeks)
	}
	if n, err := r.ReadAt(make([]byte, 10), int64(len(data))); n != 0 || !errors.Is(err, io.EOF) {
		t.Errorf("ReadAt past the end = %d, %v", n, err)
	}
	if n, err := r.ReadAt(make([]byte, 10), int64(len(data)-4)); n != 4 || !errors.Is(err, io.EOF) {
		t.Errorf("ReadAt over the end = %d, %v", n, err)
	}
	if err := r.Close(); err != nil {
		t.Error(err)
	}
}

// TestTheReaderKeepsItsWindowAcrossATrim: a download read in order, each
// packet followed by the one before it again, never seeks -- what is kept is
// trimmed now and then, and never to less than the window.
func TestTheReaderKeepsItsWindowAcrossATrim(t *testing.T) {
	t.Parallel()
	data := make([]byte, 5*readWindow)
	for i := range data {
		data[i] = byte(i * 13)
	}
	seeker := &countingSeeker{ReadSeeker: bytes.NewReader(data)}
	r := &reader{body: seeker, size: int64(len(data))}
	const packet = 32 << 10
	p := make([]byte, packet)
	for off := int64(0); off < int64(len(data)); off += packet {
		for _, at := range []int64{off, max(off-readWindow+packet, 0)} {
			n, err := r.ReadAt(p, at)
			if err != nil || !bytes.Equal(p[:n], data[at:at+packet]) {
				t.Fatalf("ReadAt(%d) = %d, %v", at, n, err)
			}
		}
		if len(r.buf) > 2*readWindow {
			t.Fatalf("%d bytes kept at %d, want no more than two windows", len(r.buf), off)
		}
	}
	if seeker.seeks != 0 {
		t.Errorf("%d seeks for a download read in order, want none", seeker.seeks)
	}
}

type countingSeeker struct {
	io.ReadSeeker
	seeks int
}

func (c *countingSeeker) Seek(off int64, whence int) (int64, error) {
	c.seeks++
	return c.ReadSeeker.Seek(off, whence)
}

func (c *countingSeeker) Close() error { return nil }
