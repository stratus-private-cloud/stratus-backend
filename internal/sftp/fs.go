package sftp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage"
)

// tree is the one collection under the root, and the prefix every path the
// file layer is asked about has had taken off.
const tree = "files"

// handlers answers one SFTP session over the file layer.
type handlers struct {
	// ctx is the server's rather than the request's: pkg/sftp's request
	// context ends with the packet, and a write outlives every packet of it.
	ctx         context.Context
	files       *files.Service
	owner       string
	collections map[string]opener
	// trash is what a deletion is put back and destroyed through, and nil
	// when there is no trash collection to do it in.
	trash Trash
}

// generated is the collection a client's path is in and the path inside it,
// and ok false for the root, /files and anything that is not one.
func (h *handlers) generated(p string) (c collection, rel string, ok bool) {
	top, rel, _ := strings.Cut(strings.Trim(path.Clean("/"+p), "/"), "/")
	open, ok := h.collections[top]
	if !ok {
		return nil, "", false
	}
	return open(h.owner), rel, true
}

// where is a client's path as the file layer names it: "" for /files itself,
// and ok false for the root and anything beside /files, which are not rows.
func where(p string) (rel string, ok bool) {
	p = strings.Trim(path.Clean("/"+p), "/")
	if p == tree {
		return "", true
	}
	if rel, found := strings.CutPrefix(p, tree+"/"); found {
		return rel, true
	}
	return "", false
}

// Fileread implements sftp.FileReader.
func (h *handlers) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	if c, rel, ok := h.generated(r.Filepath); ok {
		n, err := c.resolve(h.ctx, rel)
		switch {
		case err != nil:
			return nil, mapErr(err)
		case n.dir:
			return nil, sftp.ErrSSHFxPermissionDenied
		case n.body != nil:
			return bytes.NewReader(n.body), nil
		}
		body, err := h.files.OpenFile(h.ctx, n.file)
		if err != nil {
			return nil, mapErr(err)
		}
		return &reader{body: body, size: n.file.Size}, nil
	}
	rel, ok := where(r.Filepath)
	if !ok || rel == "" {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	body, f, err := h.files.Open(h.ctx, h.owner, rel)
	if err != nil {
		return nil, mapErr(err)
	}
	return &reader{body: body, size: f.Size}, nil
}

// Filewrite implements sftp.FileWriter: a stream into files.Write that is
// committed when the client closes the handle, as a PUT is when its body ends.
func (h *handlers) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	rel, ok := where(r.Filepath)
	if !ok || rel == "" {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	flags := r.Pflags()
	if flags.Append {
		return nil, sftp.ErrSSHFxOpUnsupported
	}
	if !flags.Creat && !flags.Trunc {
		// Writing into the middle of a file that is already there is a write
		// at an offset into stored bytes, which no blob store here can do.
		if _, err := h.files.Stat(h.ctx, h.owner, rel); err == nil {
			return nil, sftp.ErrSSHFxOpUnsupported
		}
	}
	return newWriter(h.ctx, h.files, h.owner, rel), nil
}

// Filecmd implements sftp.FileCmder.
func (h *handlers) Filecmd(r *sftp.Request) error {
	if c, crel, generated := h.generated(r.Filepath); generated {
		return h.generatedCmd(r, c, crel)
	}
	rel, ok := where(r.Filepath)
	switch r.Method {
	case "Setstat":
		// A mode, an owner and a time are accepted and kept nowhere: the
		// schema has none of them, and a client told no would fail an upload
		// that had already succeeded (WinSCP and rsync set the time after).
		if !ok {
			return sftp.ErrSSHFxPermissionDenied
		}
		return nil
	case "Mkdir":
		if !ok || rel == "" {
			return sftp.ErrSSHFxPermissionDenied
		}
		_, err := h.files.Mkdir(h.ctx, h.owner, rel)
		return mapErr(err)
	case "Rename", "PosixRename":
		to, toOK := where(r.Target)
		if !ok || rel == "" || !toOK || to == "" {
			return sftp.ErrSSHFxPermissionDenied
		}
		return mapErr(h.files.Move(h.ctx, h.owner, rel, to))
	case "Remove":
		if !ok || rel == "" {
			return sftp.ErrSSHFxPermissionDenied
		}
		f, err := h.files.Stat(h.ctx, h.owner, rel)
		if err != nil {
			return mapErr(err)
		}
		if f.IsDir {
			return fmt.Errorf("%s is a directory", r.Filepath)
		}
		return mapErr(h.files.Remove(h.ctx, h.owner, rel))
	case "Rmdir":
		if !ok || rel == "" {
			return sftp.ErrSSHFxPermissionDenied
		}
		// SFTP's rmdir is for an empty directory, and a client relies on that
		// to delete a tree one entry at a time; files.Remove would take
		// everything under it at once.
		children, err := h.files.List(h.ctx, h.owner, rel)
		if err != nil {
			return mapErr(err)
		}
		if len(children) > 0 {
			return fmt.Errorf("%s is not empty", r.Filepath)
		}
		return mapErr(h.files.Remove(h.ctx, h.owner, rel))
	default:
		// Link and Symlink: there is no such thing in the tree.
		return sftp.ErrSSHFxOpUnsupported
	}
}

// PosixRename implements sftp.PosixRenameFileCmder, without which the library
// hands posix-rename@openssh.com on as a plain rename. The extension's whole
// difference is that it replaces a file that is there, which is how a client
// saves through a temporary one (#688). Outside the tree it is the rename it
// always was.
func (h *handlers) PosixRename(r *sftp.Request) error {
	if _, _, generated := h.generated(r.Filepath); generated {
		return h.Filecmd(r)
	}
	rel, ok := where(r.Filepath)
	to, toOK := where(r.Target)
	if !ok || rel == "" || !toOK || to == "" {
		return sftp.ErrSSHFxPermissionDenied
	}
	return mapErr(h.files.MoveOver(h.ctx, h.owner, rel, to))
}

// StatVFS implements sftp.StatVFSFileCmder, the statvfs@openssh.com the
// library advertises whether or not anything answers it (#688): it is what
// df says over sshfs and the room a file manager shows.
//
// The store knows what is free and not how big it is, so the total is the
// free room too. One that cannot say -- a bucket -- is a pebibyte: a number a
// client can multiply, where the largest one there is overflows.
func (h *handlers) StatVFS(_ *sftp.Request) (*sftp.StatVFS, error) {
	const block, unbounded = 4096, 1 << 50
	free, err := h.files.FreeSpace(h.ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	if free == storage.Unlimited {
		free = unbounded
	}
	blocks := uint64(max(free, 0)) / block
	return &sftp.StatVFS{
		Bsize: block, Frsize: block,
		Blocks: blocks, Bfree: blocks, Bavail: blocks,
		Namemax: 255,
	}, nil
}

// Filelist implements sftp.FileLister.
func (h *handlers) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	clean := path.Clean("/" + r.Filepath)
	rel, ok := where(r.Filepath)
	switch r.Method {
	case "List":
		if clean == "/" {
			return h.root(), nil
		}
		if c, crel, generated := h.generated(r.Filepath); generated {
			kids, err := c.children(h.ctx, crel)
			if err != nil {
				return nil, mapErr(err)
			}
			out := make(listing, 0, len(kids))
			for _, k := range kids {
				out = append(out, k.info())
			}
			return out, nil
		}
		if !ok {
			return nil, os.ErrNotExist
		}
		rows, err := h.files.List(h.ctx, h.owner, rel)
		if err != nil {
			return nil, mapErr(err)
		}
		out := make(listing, 0, len(rows))
		for _, f := range rows {
			out = append(out, rowInfo(f))
		}
		return out, nil
	case "Stat":
		if clean == "/" {
			return listing{dirInfo("/", time.Time{})}, nil
		}
		if c, crel, generated := h.generated(r.Filepath); generated {
			n, err := c.resolve(h.ctx, crel)
			if err != nil {
				return nil, mapErr(err)
			}
			if n.name == "" {
				n.name = path.Base(clean)
			}
			return listing{n.info()}, nil
		}
		if !ok {
			return nil, os.ErrNotExist
		}
		if rel == "" {
			return listing{dirInfo(tree, time.Time{})}, nil
		}
		f, err := h.files.Stat(h.ctx, h.owner, rel)
		if err != nil {
			return nil, mapErr(err)
		}
		return listing{rowInfo(f)}, nil
	default:
		return nil, sftp.ErrSSHFxOpUnsupported
	}
}

// root is /files and the generated collections beside it, in the order the
// WebDAV root lists them.
func (h *handlers) root() listing {
	names := make([]string, 0, 1+len(h.collections))
	names = append(names, tree)
	for name := range h.collections {
		names = append(names, name)
	}
	slices.Sort(names)
	out := make(listing, 0, len(names))
	for _, name := range names {
		out = append(out, dirInfo(name, time.Time{}))
	}
	return out
}

// generatedCmd is what may be done inside a generated collection, which is
// nothing but the two things done to a whole deletion in the trash: renamed
// into /files it is put back there, and removed it is destroyed -- WebDAV's
// MOVE and DELETE on the same folder (stratus-app#179).
func (h *handlers) generatedCmd(r *sftp.Request, c collection, rel string) error {
	top, _, _ := strings.Cut(strings.Trim(path.Clean("/"+r.Filepath), "/"), "/")
	if top != "trash" || rel == "" {
		return sftp.ErrSSHFxPermissionDenied
	}
	switch r.Method {
	case "Rename", "PosixRename", "Remove", "Rmdir":
	default:
		return sftp.ErrSSHFxPermissionDenied
	}
	n, err := c.resolve(h.ctx, rel)
	if err != nil {
		return mapErr(err)
	}
	if n.batch == "" {
		return fmt.Errorf("only a whole deletion can be put back or destroyed: %w", sftp.ErrSSHFxPermissionDenied)
	}
	if r.Method == "Remove" || r.Method == "Rmdir" {
		_, _, err = h.trash.DestroyTrashed(h.ctx, h.owner, n.batch)
		return mapErr(err)
	}
	to, toOK := where(r.Target)
	if !toOK || to == "" {
		return fmt.Errorf("a deletion is put back somewhere under /%s: %w", tree, sftp.ErrSSHFxPermissionDenied)
	}
	_, err = h.trash.RestoreTo(h.ctx, h.owner, n.batch, to)
	return mapErr(err)
}

func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, db.ErrNotFound), errors.Is(err, storage.ErrNotFound):
		return os.ErrNotExist
	case errors.Is(err, db.ErrInvalidPath), errors.Is(err, storage.ErrInvalidKey):
		return sftp.ErrSSHFxBadMessage
	case errors.Is(err, files.ErrLocked):
		return sftp.ErrSSHFxPermissionDenied
	default:
		// The text goes to the client, which is the only place a reason can be
		// shown: "already exists", "no space", "store unavailable".
		return err
	}
}

type listing []os.FileInfo

func (l listing) ListAt(out []os.FileInfo, offset int64) (int, error) {
	if offset >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(out, l[offset:])
	if n < len(out) {
		return n, io.EOF
	}
	return n, nil
}

// info is a row as an os.FileInfo, with the one owner and a fixed mode: the
// schema keeps neither, and a client still has to be told something.
type info struct {
	name  string
	size  int64
	mtime time.Time
	dir   bool
}

func rowInfo(f db.File) info {
	return info{name: path.Base(f.Path), size: f.Size, mtime: f.MTime, dir: f.IsDir}
}

func dirInfo(name string, mtime time.Time) info { return info{name: name, mtime: mtime, dir: true} }

func (i info) Name() string       { return i.name }
func (i info) Size() int64        { return i.size }
func (i info) ModTime() time.Time { return i.mtime }
func (i info) IsDir() bool        { return i.dir }
func (i info) Sys() any           { return nil }
func (i info) Mode() fs.FileMode {
	if i.dir {
		return fs.ModeDir | 0o755
	}
	return 0o644
}

// readWindow is how far behind the furthest byte read a ReadAt is still
// answered from memory. pkg/sftp hands reads to eight workers, so a client
// reading in order arrives slightly out of it, and on S3 every step backwards
// through the blob reader would be a new ranged GET.
const readWindow = 1 << 20

// reader answers ReadAt over a blob reader that is cheap only when read
// forwards, keeping the last readWindow bytes it went past.
type reader struct {
	mu   sync.Mutex
	body io.ReadSeekCloser
	size int64
	// buf holds the bytes from bufAt to pos, pos being where body is.
	buf   []byte
	bufAt int64
	pos   int64
}

func (r *reader) ReadAt(p []byte, off int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if off >= r.size {
		return 0, io.EOF
	}
	end := min(off+int64(len(p)), r.size)
	if off < r.bufAt || off > r.pos+readWindow {
		if _, err := r.body.Seek(off, io.SeekStart); err != nil {
			return 0, err
		}
		r.buf, r.bufAt, r.pos = r.buf[:0], off, off
	}
	for r.pos < end {
		want := int(min(end-r.pos, 256<<10))
		r.buf = slices.Grow(r.buf, want)
		n, err := io.ReadFull(r.body, r.buf[len(r.buf):len(r.buf)+want])
		r.buf = r.buf[:len(r.buf)+n]
		r.pos += int64(n)
		if err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
				break
			}
			return 0, err
		}
	}
	n := copy(p, r.buf[off-r.bufAt:min(end, r.pos)-r.bufAt])
	// Trimmed at twice the window and not at every read, which moved a
	// megabyte for each 32 KB packet served (#671).
	if drop := int64(len(r.buf)) - readWindow; drop >= readWindow {
		r.buf = append(r.buf[:0], r.buf[drop:]...)
		r.bufAt += drop
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (r *reader) Close() error { return r.body.Close() }

// maxPending is how much may arrive ahead of the next byte the stream needs.
// pkg/sftp's eight workers reorder an in-order upload by a few packets; a
// client that writes further out of order than this is writing at random,
// which a blob store cannot take.
const maxPending = 8 << 20

// errOutOfOrder is a write before what has already gone into the stream, or
// further ahead of it than maxPending.
var errOutOfOrder = fmt.Errorf("writes must be sequential: %w", sftp.ErrSSHFxOpUnsupported)

// writer turns WriteAt into the one stream files.Write reads, putting the
// chunks a worker delivered early back in order first.
type writer struct {
	mu      sync.Mutex
	pipe    *io.PipeWriter
	next    int64
	pending map[int64][]byte
	held    int
	failed  error
	done    chan error
}

func newWriter(ctx context.Context, service *files.Service, owner, rel string) *writer {
	pr, pw := io.Pipe()
	w := &writer{pipe: pw, pending: map[int64][]byte{}, done: make(chan error, 1)}
	go func() {
		_, err := service.Write(ctx, owner, rel, pr, -1, "")
		_ = pr.CloseWithError(err)
		w.done <- err
	}()
	return w
}

func (w *writer) WriteAt(p []byte, off int64) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failed != nil {
		return 0, w.failed
	}
	switch {
	case off == w.next:
		if err := w.push(p); err != nil {
			return 0, err
		}
		for {
			chunk, ok := w.pending[w.next]
			if !ok {
				break
			}
			delete(w.pending, w.next)
			w.held -= len(chunk)
			if err := w.push(chunk); err != nil {
				return 0, err
			}
		}
	case off > w.next && off-w.next <= maxPending && w.held+len(p) <= maxPending:
		w.pending[off] = append([]byte(nil), p...)
		w.held += len(p)
	default:
		w.fail(errOutOfOrder)
		return 0, errOutOfOrder
	}
	return len(p), nil
}

func (w *writer) push(p []byte) error {
	if _, err := w.pipe.Write(p); err != nil {
		w.fail(err)
		return err
	}
	w.next += int64(len(p))
	return nil
}

// fail abandons the write: files.Write sees the error instead of the end of
// the stream, so nothing is committed and the blob it began is the sweep's.
func (w *writer) fail(err error) {
	if w.failed == nil {
		w.failed = err
		_ = w.pipe.CloseWithError(err)
	}
}

// Close ends the stream and waits for the commit, so a client is told about a
// write that failed when it closes the handle rather than never.
func (w *writer) Close() error {
	w.mu.Lock()
	if len(w.pending) > 0 {
		w.fail(errOutOfOrder)
	}
	if w.failed == nil {
		_ = w.pipe.Close()
	}
	failed := w.failed
	w.mu.Unlock()
	err := <-w.done
	if failed != nil {
		return failed
	}
	return mapErr(err)
}

// TransferError implements sftp.TransferError: a connection that dropped with
// the handle open is an upload that did not finish, and must not be committed.
func (w *writer) TransferError(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.fail(err)
}
