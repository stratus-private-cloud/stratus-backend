package media

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/files/filestest"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage"
)

const owner = "edu"

// indexer wires the real backends. The extractors are what have unit tests;
// this is about the loop that feeds them and the rows it writes.
//
// ffprobe is deliberately absent: the toolchain container has no media tools,
// and a file that needs one has to fail in a way that does not block the queue.
func indexer(t *testing.T) (*Indexer, *files.Service, db.Store) {
	t.Helper()
	dir := t.TempDir()

	blobs, meta := filestest.Backends(t)

	tmp, err := TempDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	service := files.New(blobs, meta)
	return NewIndexer(service, meta, tmp, "ffprobe-does-not-exist"), service, meta
}

func write(t *testing.T, s *files.Service, path string, body []byte, mimeType string) db.File {
	t.Helper()
	// The tree invariant applies here too: a file needs its directory, and
	// every directory above it. Made one segment at a time and tolerant of one
	// that is already there, so a case can write two files into one folder.
	var built string
	for seg := range strings.SplitSeq(db.ParentOf(path), "/") {
		if seg == "" {
			continue
		}
		if built != "" {
			built += "/"
		}
		built += seg
		if _, err := s.Mkdir(t.Context(), owner, built); err != nil && !errors.Is(err, db.ErrConflict) {
			t.Fatalf("Mkdir(%q): %v", built, err)
		}
	}
	f, err := s.Write(t.Context(), owner, path, bytes.NewReader(body), int64(len(body)), mimeType)
	if err != nil {
		t.Fatalf("Write(%q): %v", path, err)
	}
	return f
}

func TestIndexAPhoto(t *testing.T) {
	t.Parallel()
	indexer, service, meta := indexer(t)
	f := write(t, service, "photos/IMG_0001.jpg", exifJPEG(t), "image/jpeg")

	n, err := indexer.IndexBatch(t.Context(), time.Now())
	if err != nil {
		t.Fatalf("IndexBatch: %v", err)
	}
	if n != 1 {
		t.Fatalf("IndexBatch indexed %d files, want 1", n)
	}

	got, err := meta.MediaByFile(t.Context(), f.ID)
	if err != nil {
		t.Fatalf("MediaByFile: %v", err)
	}
	if !got.Indexed() {
		t.Fatalf("extraction failed: %s", got.Error)
	}
	if got.Kind != db.KindImage || got.Width != 4032 || got.Camera != "Apple iPhone 15 Pro" {
		t.Errorf("got %+v", got)
	}
	if got.Version != Version {
		t.Errorf("Version = %d, want %d", got.Version, Version)
	}

	// And it does not come back.
	if n, err := indexer.IndexBatch(t.Context(), time.Now()); err != nil || n != 0 {
		t.Errorf("a second pass indexed %d files, %v", n, err)
	}
}

// TestIndexSkipsWhatHasNoMetadata still writes a row. Without one, every text
// file in the library would be offered again on every pass forever.
func TestIndexSkipsWhatHasNoMetadata(t *testing.T) {
	t.Parallel()
	indexer, service, meta := indexer(t)
	f := write(t, service, "notes.txt", []byte("nothing to extract"), "text/plain")

	if _, err := indexer.IndexBatch(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}

	got, err := meta.MediaByFile(t.Context(), f.ID)
	if err != nil {
		t.Fatalf("MediaByFile: %v", err)
	}
	if got.Kind != db.KindOther || !got.Indexed() {
		t.Errorf("got %+v, want a plain row with no error", got)
	}
	if n, _ := indexer.IndexBatch(t.Context(), time.Now()); n != 0 {
		t.Error("the text file came back")
	}
}

// TestIndexRecordsAFailure is the rule that keeps one bad file from being read
// on every pass for the rest of time.
func TestIndexRecordsAFailure(t *testing.T) {
	t.Parallel()
	indexer, service, meta := indexer(t)
	// Named like a photo and full of something else, which is what a truncated
	// upload or a renamed file looks like.
	f := write(t, service, "broken.jpg", []byte("this is not a jpeg"), "image/jpeg")

	if _, err := indexer.IndexBatch(t.Context(), time.Now()); err != nil {
		t.Fatalf("IndexBatch must not fail because one file did: %v", err)
	}

	got, err := meta.MediaByFile(t.Context(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Indexed() {
		t.Error("a file that is not an image was indexed without complaint")
	}
	if got.Kind != db.KindImage {
		t.Errorf("Kind = %q, want what it claimed to be", got.Kind)
	}
	if n, _ := indexer.IndexBatch(t.Context(), time.Now()); n != 0 {
		t.Error("the broken file came back")
	}
}

// TestIndexWithoutFFprobe covers the media the toolchain cannot read here: it
// has to fail into a row like anything else rather than stop the pass.
func TestIndexWithoutFFprobe(t *testing.T) {
	t.Parallel()
	indexer, service, meta := indexer(t)
	track := write(t, service, "music/song.mp3", []byte("ID3 and then some"), "audio/mpeg")
	photo := write(t, service, "photo.jpg", exifJPEG(t), "image/jpeg")

	if _, err := indexer.IndexBatch(t.Context(), time.Now()); err != nil {
		t.Fatalf("IndexBatch: %v", err)
	}

	got, err := meta.MediaByFile(t.Context(), track.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Indexed() {
		t.Error("an mp3 was indexed with no ffprobe available")
	}
	if got.Kind != db.KindAudio {
		t.Errorf("Kind = %q", got.Kind)
	}
	// And the photo beside it went through, because one file failing is not the
	// batch failing.
	if photoMedia, err := meta.MediaByFile(t.Context(), photo.ID); err != nil || !photoMedia.Indexed() {
		t.Errorf("the photo was not indexed: %+v %v", photoMedia, err)
	}
}

// TestTempDirSweepsWhatWasLeftBehind: a spooled video from a process that died
// is the same kind of garbage as an interrupted upload, and is dealt with the
// same way.
func TestTempDirSweepsWhatWasLeftBehind(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	first, err := TempDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	leftover := filepath.Join(first, "probe-interrupted")
	if err := os.WriteFile(leftover, []byte("half a video"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := TempDir(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(leftover); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a spooled file survived a restart: %v", err)
	}
}

// TestIndexClassifiesByContent is #146: the name goes last, because the two
// files it gets wrong are the ones a phone and a camcorder produce.
//
// ffprobe is absent here, so what the video cases prove is the classification
// and the honest failure behind it -- the row says what the file is and why it
// could not be read, which is what puts it out of the queue for good.
func TestIndexClassifiesByContent(t *testing.T) {
	t.Parallel()
	idx, service, meta := indexer(t)

	// A TypeScript source file with the extension of a transport stream. By the
	// name alone this is a video, and every pass would hand it to ffprobe.
	source := []byte("import { Stratus } from './stratus'\nexport const backup = 1\n")
	typescript := write(t, service, "src/backup.ts", source, "")

	// An MP4 with no extension at all, which is what a camera roll copied off a
	// phone by some tools looks like.
	video := write(t, service, "clips/IMG_0001", readFixture(t, "moov-last.mp4"), "")

	// And a photograph that says it is a text file, which is a client that got
	// it wrong rather than a file that lies.
	photo := write(t, service, "photos/holiday", readFixture(t, "tiny.heic"), "text/plain")

	if _, err := idx.IndexBatch(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		file db.File
		want db.Kind
	}{
		{"typescript named .ts", typescript, db.KindOther},
		{"an mp4 with no extension", video, db.KindVideo},
		{"a heic declared as text", photo, db.KindImage},
	} {
		got, err := meta.MediaByFile(t.Context(), tc.file.ID)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got.Kind != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, got.Kind, tc.want)
		}
	}

	// The source file is not a failure either: nothing was extracted from it
	// because there is nothing in it to extract, which is a row with no error.
	if got, _ := meta.MediaByFile(t.Context(), typescript.ID); !got.Indexed() {
		t.Errorf("the TypeScript file was recorded as unreadable: %q", got.Error)
	}
}

// TestIndexRefusesToDownloadAFilm is the rule that arrived with #145: nothing
// large is copied to be looked at, and what a file does not say in its head
// stays unsaid.
//
// The container here is one no reader of ours claims -- AVI, where a truncated
// file gives ffprobe a plausible and wrong duration, which is why it is not
// read in place either. So the only way to probe it is to download it, and the
// answer is that we do not.
func TestIndexRefusesToDownloadAFilm(t *testing.T) {
	t.Parallel()
	idx, service, meta := indexer(t)

	// A small blob with a row that says it is a film. Small, so that a Spool
	// would have worked: what is being tested is the refusal, not a failure.
	f := write(t, service, "films/holiday.avi", readFixture(t, "moov-last.mp4"), "video/x-msvideo")
	f.Size = MaxSpool + 1
	stored, err := meta.PutFile(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}

	if _, ierr := idx.IndexBatch(t.Context(), time.Now()); ierr != nil {
		t.Fatal(ierr)
	}

	got, err := meta.MediaByFile(t.Context(), stored.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The kind survives, because reading the head is not downloading the file:
	// what is refused is the copy, not the classification.
	if got.Kind != db.KindVideo {
		t.Errorf("kind = %q, want it classified anyway", got.Kind)
	}
	if !strings.Contains(got.Error, "downloading the whole file") {
		t.Errorf("error = %q, want the refusal and its reason", got.Error)
	}
	// And it is out of the queue: a refusal that came back every pass would be
	// the same download, once a minute.
	pending, err := meta.PendingMedia(t.Context(), Version, time.Now(), 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pending {
		if p.ID == stored.ID {
			t.Error("the file is still queued, so the refusal will be made again on every pass")
		}
	}
}

// refusing is a database that will not store one file's row, which is what
// PostgreSQL does with a value SQLite takes.
type refusing struct {
	db.Store
	file int64
}

func (r refusing) PutMedia(ctx context.Context, m db.Media) error {
	if m.FileID == r.file && m.Error == "" {
		return errors.New("value out of range for type integer")
	}
	return r.Store.PutMedia(ctx, m)
}

// TestARowTheDatabaseRefusesDoesNotStopTheBatch is #559: the first refused
// row returned from the batch with nothing written, so the same batch came
// back with the same file at its head and nothing after it was ever indexed.
func TestARowTheDatabaseRefusesDoesNotStopTheBatch(t *testing.T) {
	t.Parallel()
	_, service, meta := indexer(t)
	bad := write(t, service, "a.txt", []byte("one"), "text/plain")
	good := write(t, service, "b.txt", []byte("two"), "text/plain")
	dir := t.TempDir()
	tmp, err := TempDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	ix := NewIndexer(service, refusing{Store: meta, file: bad.ID}, tmp, "ffprobe-does-not-exist")

	if _, berr := ix.IndexBatch(t.Context(), time.Now()); berr != nil {
		t.Fatalf("IndexBatch = %v, want one refused row not to stop it", berr)
	}
	if after, gerr := meta.MediaByFile(t.Context(), good.ID); gerr != nil || after.Version != Version {
		t.Errorf("the file after the refused one = %+v, %v; want it indexed", after, gerr)
	}
	got, err := meta.MediaByFile(t.Context(), bad.ID)
	if err != nil || !strings.Contains(got.Error, "could not store") {
		t.Errorf("the refused file = %+v, %v; want a row saying why", got, err)
	}
	if n, _ := ix.IndexBatch(t.Context(), time.Now()); n != 0 {
		t.Errorf("a second batch indexed %d, want the refused file not back at the head", n)
	}
}

// tripped is a store whose object at key panics whoever reads it, which is
// what a parser does over bytes it was not written for.
type tripped struct {
	storage.Storage
	key string
}

type trippedBody struct{ io.ReadCloser }

func (trippedBody) Read([]byte) (int, error) { panic("index out of range") }

func (s tripped) Get(ctx context.Context, key string, rng storage.Range) (io.ReadCloser, storage.ObjectInfo, error) {
	body, info, err := s.Storage.Get(ctx, key, rng)
	if err == nil && key == s.key {
		body = trippedBody{body}
	}
	return body, info, err
}

// TestAFileThatPanicsAReaderDoesNotStopTheBatch is #659: the only recover was
// the loop's, which started the pass again with the same file at the head of
// the queue, so nothing behind it was ever read.
func TestAFileThatPanicsAReaderDoesNotStopTheBatch(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)
	plain := files.New(blobs, meta)
	bad := write(t, plain, "a.txt", []byte("one"), "text/plain")
	good := write(t, plain, "b.txt", []byte("two"), "text/plain")
	tmp, err := TempDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ix := NewIndexer(files.New(tripped{Storage: blobs, key: bad.BlobKey}, meta), meta, tmp, "ffprobe-does-not-exist")

	if n, berr := ix.IndexBatch(t.Context(), time.Now()); berr != nil || n != 2 {
		t.Fatalf("IndexBatch = %d, %v, want a verdict on both", n, berr)
	}
	if after, gerr := meta.MediaByFile(t.Context(), good.ID); gerr != nil || after.Version != Version || after.Error != "" {
		t.Errorf("the file after the one that panicked = %+v, %v; want it indexed", after, gerr)
	}
	got, err := meta.MediaByFile(t.Context(), bad.ID)
	if err != nil || !strings.Contains(got.Error, "panicked while reading") {
		t.Errorf("the file that panicked = %+v, %v; want a row saying so", got, err)
	}
	if n, _ := ix.IndexBatch(t.Context(), time.Now()); n != 0 {
		t.Errorf("a second batch indexed %d, want the file that panicked not back at the head", n)
	}
}
