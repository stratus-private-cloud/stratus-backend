package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/calendar"
	"github.com/stratus-private-cloud/stratus-backend/internal/config"
	"github.com/stratus-private-cloud/stratus-backend/internal/contacts"
	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/db/dbtest"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/files/filestest"
	"github.com/stratus-private-cloud/stratus-backend/internal/incoming"
	"github.com/stratus-private-cloud/stratus-backend/internal/media"
	"github.com/stratus-private-cloud/stratus-backend/internal/media/thumb"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage"
	"github.com/stratus-private-cloud/stratus-backend/internal/web"
)

// TestCollectorSurvivesAFailedPass is the property the whole loop exists to
// have: a sweep that cannot do its work logs and waits for the next tick. A
// background goroutine that took the process down with it would turn a full
// disk into an outage.
//
// Internal because it drives the loop directly: what a pass decides belongs to
// internal/files, and what is under test here is only that a refusal is
// survivable.
func TestCollectorSurvivesAFailedPass(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)

	a := New(config.Config{Values: config.Values{GCInterval: time.Millisecond, GCGrace: time.Hour}}, "test", "2026-01-01T09:30:00Z")
	broken := dbtest.FailOn(t, meta, "ExpiredUploads")
	deps := Deps{Storage: blobs, Database: broken, Files: files.New(blobs, broken)}

	// Long enough for several passes to fail, short enough that the test is not
	// waiting on anything: the loop ends when the context does.
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	done := make(chan struct{})
	go func() {
		a.collectPeriodically(ctx, deps)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the collector did not stop with its context")
	}
}

// TestTheTrashCanBeHeld is #296 from the collector's side: the same
// deletion that a retention empties survives the pass with the retention at
// never. The sweep behind it is not this function's, and runs either way.
func TestTheTrashCanBeHeld(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)
	service := files.New(blobs, meta)
	if _, err := service.Write(t.Context(), "u", "old.txt", strings.NewReader("x"), 1, "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := service.Remove(t.Context(), "u", "old.txt"); err != nil {
		t.Fatal(err)
	}
	held := func() int64 {
		totals, err := service.TrashTotals(t.Context(), "u")
		if err != nil {
			t.Fatal(err)
		}
		return totals.Files
	}

	never := New(config.Config{}, "test", "2026-01-01T09:30:00Z")
	if !never.emptyTrash(t.Context(), service, never.cfg.TrashRetention, &web.Sweep{}) || held() != 1 {
		t.Errorf("with the trash held the pass left %d files in it, want 1", held())
	}
	// A retention so short that the deletion is already past it, which only
	// a test can set: config refuses anything under a day.
	brief := New(config.Config{Values: config.Values{TrashRetention: time.Nanosecond}}, "test", "2026-01-01T09:30:00Z")
	if !brief.emptyTrash(t.Context(), service, brief.cfg.TrashRetention, &web.Sweep{}) || held() != 0 {
		t.Errorf("with a retention the pass left %d files in the trash, want 0", held())
	}

	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if brief.emptyTrash(gone, service, brief.cfg.TrashRetention, &web.Sweep{}) {
		t.Error("a pass whose context had gone did not say so")
	}
	if retention(0) != "never" || retention(time.Hour) != time.Hour {
		t.Error("the log value of the retention is wrong")
	}
}

// TestCalendarDeletionsAreForgotten is the collector's half of #75's third
// step: a deletion older than calendar.TombstoneRetention goes, a failure is
// logged and survived, and a pass whose context has gone says so.
func TestCalendarDeletionsAreForgotten(t *testing.T) {
	t.Parallel()
	_, meta := filestest.Backends(t)
	ctx := t.Context()
	c, err := meta.CreateCalendar(ctx, db.Calendar{OwnerID: "u", Name: "default", Created: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = meta.PutCalendarObject(ctx, db.CalendarObject{
		CalendarID: c.ID, Name: "a.ics", UID: "a", Component: "VEVENT", Data: "x", Changed: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if err = meta.DeleteCalendarObject(ctx, c.ID, "a.ics", time.Now().Add(-calendar.TombstoneRetention-time.Hour)); err != nil {
		t.Fatal(err)
	}

	if !pruneCalendars(ctx, meta) {
		t.Fatal("a pass with a live context said it had gone")
	}
	changes, err := meta.CalendarChanges(ctx, c.ID, 0)
	if err != nil || len(changes) != 0 {
		t.Errorf("CalendarChanges after the pass = %+v, %v; want the deletion forgotten", changes, err)
	}

	if !pruneCalendars(ctx, dbtest.FailOn(t, meta, "PruneCalendarTombstones")) {
		t.Error("a failed pass stopped the loop")
	}
	if !pruneCalendars(ctx, nil) {
		t.Error("no database stopped the loop")
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if pruneCalendars(gone, meta) {
		t.Error("a pass whose context had gone did not say so")
	}
}

// TestThePicturePassPacesItself is what thumbsAhead decides, which is not
// whether to make a picture -- that is internal/media's -- but when to come
// back: now while a batch keeps filling, and otherwise on the hour the loop
// ticks on anyway. A pass that came straight back for one file would hold a
// decoder for as long as there is work, which is the opposite of what a
// background pass is for.
//
// Internal because it drives that one decision directly.
func TestThePicturePassPacesItself(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)

	service := files.New(blobs, meta)
	a := New(config.Config{Values: config.Values{ThumbsAhead: true}}, "test", "2026-01-01T09:30:00Z")
	deps := Deps{
		Storage: blobs, Database: meta, Files: service,
		Thumbs: thumb.New(blobs, service, meta, "ffmpeg", t.TempDir()),
	}
	// One more than a batch, so the first pass fills and the second does not.
	for i := range thumb.Batch + 1 {
		writePhoto(t, service, meta, fmt.Sprintf("%d.jpg", i))
	}

	if wait := a.thumbsAhead(t.Context(), deps); wait != thumbPause {
		t.Errorf("after a full batch the pass waits %v, want %v", wait, thumbPause)
	}
	if wait := a.thumbsAhead(t.Context(), deps); wait != 0 {
		t.Errorf("after the last file the pass waits %v, want the loop's own tick", wait)
	}

	// A context that has gone says nothing about the library: the process is
	// stopping, and the log line every other failure gets would be noise at
	// every shutdown.
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if wait := a.thumbsAhead(gone, deps); wait != 0 {
		t.Errorf("a pass whose context had gone waits %v, want nothing", wait)
	}

	// And a pass that cannot ask the database waits for the tick like every
	// other loop here: a background goroutine is not where an outage starts.
	deps.Thumbs = thumb.New(blobs, service, dbtest.FailOn(t, meta, "PendingThumbs"), "ffmpeg", t.TempDir())
	if wait := a.thumbsAhead(t.Context(), deps); wait != 0 {
		t.Errorf("a pass that could not read the queue waits %v, want the tick", wait)
	}

	// The same of the half that takes the notice: a file whose bytes are not
	// in the store is a log line, because what this does is extra and the
	// write it followed has already succeeded.
	a.thumbFor(t.Context(), deps, db.File{ID: 1, Path: "gone.jpg", BlobKey: "blobs/gone"}, nil)

	// And nothing at all for a file a grid does not draw: a track's cover is
	// a different picture answering a different surface, and everything else
	// has none.
	a.thumbFor(t.Context(), deps, db.File{ID: 1, Path: "notes.txt", BlobKey: "blobs/gone"}, nil)

	// Zero is the loop's own tick and nothing else: a nil channel never fires.
	if again := after(0); again != nil {
		t.Error("a pass that asked for no wait armed a timer")
	}
	if again := after(thumbPause); again == nil {
		t.Error("a pass that asked to come back armed nothing")
	}

	// And with the pass turned off neither half does anything at all, which is
	// the whole of what the switch is.
	off := New(config.Config{}, "test", "2026-01-01T09:30:00Z")
	if wait := off.thumbsAhead(t.Context(), deps); wait != 0 {
		t.Errorf("the pass ran with the switch off and waits %v", wait)
	}
	off.thumbFor(t.Context(), deps, db.File{ID: 1, Path: "gone.jpg", BlobKey: "blobs/gone"}, nil)
}

// TestThePicturePassStandsAside is the rule the whole pass hangs on, read from
// this side: while a request is decoding, the pass makes nothing and comes
// back in a minute rather than at the hour -- short enough that a library is
// still filled in while somebody browses it, long enough to be out of the way.
func TestThePicturePassStandsAside(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)

	// A store that holds the read of one file open, which is what a decode
	// somebody is waiting for looks like from here.
	held := &holdingStore{Storage: blobs, reading: make(chan struct{}), release: make(chan struct{})}
	service := files.New(held, meta)
	writePhoto(t, files.New(blobs, meta), meta, "holiday.jpg")

	a := New(config.Config{Values: config.Values{ThumbsAhead: true}}, "test", "2026-01-01T09:30:00Z")
	thumbs := thumb.New(blobs, service, meta, "ffmpeg", t.TempDir())
	deps := Deps{Storage: blobs, Database: meta, Files: service, Thumbs: thumbs}

	go func() { _, _, _ = thumbs.File(t.Context(), "edu", "holiday.jpg", 96) }()
	<-held.reading
	defer close(held.release)

	if wait := a.thumbsAhead(t.Context(), deps); wait != thumbBusyPause {
		t.Errorf("with a request decoding the pass waits %v, want %v", wait, thumbBusyPause)
	}
}

// holdingStore keeps one read open until it is let go, so that a test can hold
// a decoder the way a slow file does.
type holdingStore struct {
	storage.Storage
	reading chan struct{}
	release chan struct{}
	once    sync.Once
}

func (h *holdingStore) Get(ctx context.Context, key string, r storage.Range) (io.ReadCloser, storage.ObjectInfo, error) {
	h.once.Do(func() {
		close(h.reading)
		<-h.release
	})
	return h.Storage.Get(ctx, key, r)
}

// writePhoto puts a real photograph in the library and gives it the media row
// a pass works from: the extractor's half comes first, always.
func writePhoto(t *testing.T, s *files.Service, meta db.MediaIndex, path string) {
	t.Helper()

	var body bytes.Buffer
	if err := jpeg.Encode(&body, image.NewRGBA(image.Rect(0, 0, 16, 16)), nil); err != nil {
		t.Fatal(err)
	}
	f, err := s.Write(t.Context(), "edu", path, bytes.NewReader(body.Bytes()), int64(body.Len()), "image/jpeg")
	if err != nil {
		t.Fatalf("writing %q: %v", path, err)
	}
	row := db.Media{FileID: f.ID, Kind: db.KindImage, IndexedAt: time.Now(), Version: media.Version, ETag: f.ETag}
	if err := meta.PutMedia(t.Context(), row); err != nil {
		t.Fatalf("indexing %q: %v", path, err)
	}
}

// TestImporterKeepsGoingAndStopsWithItsContext: the same property as the
// collector above, for the loop that moves what lands on disk. A folder it
// cannot read is a log line and another tick, not an outage -- and the file
// dropped into one it can read is in the library a pass later.
func TestImporterKeepsGoingAndStopsWithItsContext(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)

	from := filepath.Join(t.TempDir(), "incoming")
	if err := os.MkdirAll(from, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(from, "notes.txt"), []byte("dropped in"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := files.New(blobs, meta)
	a := New(config.Config{Values: config.Values{IncomingInterval: time.Millisecond}}, "test", "2026-01-01T09:30:00Z")
	deps := Deps{Storage: blobs, Database: meta, Files: service,
		Incoming: incoming.New(from, "edu", service)}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	done := make(chan struct{})
	go func() {
		a.importPeriodically(ctx, deps)
		close(done)
	}()

	// Waited for rather than given a deadline: a file moves once two passes
	// agree about its size, and how long two passes take is the machine's
	// business. A deadline of 200 ms was not enough under -race in CI (#704).
	arrived := time.Now().Add(5 * time.Second)
	for {
		_, err := service.Stat(context.Background(), "edu", "notes.txt")
		if err == nil {
			break
		}
		if time.Now().After(arrived) {
			t.Fatalf("the file dropped in was not imported: %v", err)
		}
		time.Sleep(time.Millisecond)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the importer did not stop with its context")
	}

	if imports(deps) == nil {
		t.Error("a configured folder is not reported to the status page")
	}
	if imports(Deps{}) != nil {
		t.Error("a server with no folder reports one")
	}
}

// A loop that panics is started again rather than taking the process down, and
// stops being started once the process is stopping.
func TestKeepRunningRestartsAfterAPanic(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	runs := 0
	keepRunning(ctx, "test", time.Millisecond, func() {
		runs++
		if runs < 3 {
			panic("boom")
		}
	})
	if runs != 3 {
		t.Errorf("ran %d times, want 3: twice panicking and once returning", runs)
	}

	cancel()
	runs = 0
	keepRunning(ctx, "test", time.Hour, func() { runs++; panic("boom") })
	if runs != 1 {
		t.Errorf("ran %d times after the context ended, want 1", runs)
	}
}

func TestOldContactDeletionsAreForgotten(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	_, meta := filestest.Backends(t)
	b, err := meta.CreateAddressBook(ctx, db.AddressBook{OwnerID: "edu", Name: "contacts", Created: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = meta.PutContact(ctx, db.Contact{AddressBookID: b.ID, Name: "a.vcf", UID: "a", Data: "x", Changed: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err = meta.DeleteContact(ctx, b.ID, "a.vcf", time.Now().Add(-contacts.TombstoneRetention-time.Hour)); err != nil {
		t.Fatal(err)
	}

	if !pruneContacts(ctx, meta) {
		t.Fatal("a pass with a live context said it had gone")
	}
	if changes, err := meta.ContactChanges(ctx, b.ID, 0); err != nil || len(changes) != 0 {
		t.Errorf("ContactChanges after the pass = %+v, %v; want the deletion forgotten", changes, err)
	}
	if !pruneContacts(ctx, dbtest.FailOn(t, meta, "PruneContactTombstones")) {
		t.Error("a failed pass stopped the loop")
	}
	if !pruneContacts(ctx, nil) {
		t.Error("no database stopped the loop")
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if pruneContacts(gone, meta) {
		t.Error("a pass whose context had gone did not say so")
	}
}

// TestTheSweepIsCountedFromTheLastOne is #657: the clock was the process's,
// so one restarted more often than the interval never swept at all. What is
// due is decided by the pass written down, and an install with none written
// down starts counting instead of sweeping a store it has only just met.
func TestTheSweepIsCountedFromTheLastOne(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour

	start := func(t *testing.T, meta db.Store, blobs storage.Storage) *App {
		t.Helper()
		a := New(config.Config{Values: config.Values{GCInterval: day, GCGrace: time.Hour}}, "test", "2026-01-01T09:30:00Z")
		if !a.sweepIfDue(t.Context(), Deps{Storage: blobs, Database: meta, Files: files.New(blobs, meta)}) {
			t.Fatal("the pass stopped with a context that is alive")
		}
		return a
	}
	kept := func(t *testing.T, meta db.Store) web.Sweep {
		t.Helper()
		stored, err := meta.Settings(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var s web.Sweep
		if err := json.Unmarshal([]byte(stored[sweepSetting]), &s); err != nil {
			t.Fatalf("what was kept is %q: %v", stored[sweepSetting], err)
		}
		return s
	}
	keep := func(t *testing.T, meta db.Store, s web.Sweep) {
		t.Helper()
		raw, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		if err := meta.PutSetting(t.Context(), sweepSetting, string(raw), time.Now()); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("a new install starts counting", func(t *testing.T) {
		t.Parallel()
		blobs, meta := filestest.Backends(t)
		a := start(t, meta, blobs)
		if s := kept(t, meta); !s.At.IsZero() || s.Since.IsZero() {
			t.Errorf("kept %+v, want no pass and a clock started", s)
		}
		if !a.lastSweep().At.IsZero() {
			t.Error("a pass ran in the first moment of an install")
		}
	})

	t.Run("a restart inside the interval keeps the clock", func(t *testing.T) {
		t.Parallel()
		blobs, meta := filestest.Backends(t)
		last := web.Sweep{At: time.Now().Add(-time.Hour).Truncate(time.Second), Deleted: 3}
		keep(t, meta, last)
		a := start(t, meta, blobs)
		if got := kept(t, meta); !got.At.Equal(last.At) {
			t.Errorf("swept again at %v, an hour after %v", got.At, last.At)
		}
		// The page says what the last process did, not "not yet".
		if got := a.lastSweep(); got.Deleted != 3 {
			t.Errorf("the status forgot the last pass: %+v", got)
		}
	})

	t.Run("a pass that is due runs at the start", func(t *testing.T) {
		t.Parallel()
		for name, last := range map[string]web.Sweep{
			"swept two days ago":     {At: time.Now().Add(-2 * day)},
			"installed two days ago": {Since: time.Now().Add(-2 * day)},
		} {
			blobs, meta := filestest.Backends(t)
			keep(t, meta, last)
			start(t, meta, blobs)
			if got := kept(t, meta); time.Since(got.At) > time.Minute {
				t.Errorf("%s: no pass ran, the last is still %v", name, got.At)
			}
		}
	})

	t.Run("a pass that failed is still the last one", func(t *testing.T) {
		t.Parallel()
		blobs, meta := filestest.Backends(t)
		keep(t, meta, web.Sweep{At: time.Now().Add(-2 * day)})
		start(t, dbtest.FailOn(t, meta, "ExpiredUploads"), blobs)
		if got := kept(t, meta); time.Since(got.At) > time.Minute || got.Err == "" {
			t.Errorf("kept %+v, want a pass just now that says what failed", got)
		}
	})
}

// puts counts the media rows written through a store.
type puts struct {
	db.Store
	n atomic.Int64
}

func (p *puts) PutMedia(ctx context.Context, m db.Media) error {
	p.n.Add(1)
	return p.Store.PutMedia(ctx, m)
}

// TestPlacesAreNamedOncePerGeneration: the rows with a position are folded
// again, the mark is written, and a second start reads the mark and writes
// nothing. A pass the database stops halfway leaves no mark behind.
func TestPlacesAreNamedOncePerGeneration(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)
	service := files.New(blobs, meta)
	for name, gps := range map[string]*db.GPS{
		"lisbon.jpg": {Latitude: 38.7223, Longitude: -9.1393},
		"plain.jpg":  nil,
	} {
		f, err := service.Write(t.Context(), "edu", name, strings.NewReader("x"), 1, "image/jpeg")
		if err != nil {
			t.Fatal(err)
		}
		if err = meta.PutMedia(t.Context(), db.Media{FileID: f.ID, Kind: db.KindImage, IndexedAt: time.Now(), Version: 1, GPS: gps}); err != nil {
			t.Fatal(err)
		}
	}
	a := New(config.Config{}, "test", "2026-01-01T09:30:00Z")

	for _, method := range []string{"Settings", "PlacedMedia", "PutMedia", "PutSetting"} {
		a.namePlaces(t.Context(), Deps{Database: dbtest.FailOn(t, meta, method)})
		if stored, _ := meta.Settings(t.Context()); stored[placesSetting] != "" {
			t.Fatalf("a pass with %s failing left its mark", method)
		}
	}

	counted := &puts{Store: meta}
	a.namePlaces(t.Context(), Deps{Database: counted})
	if got := counted.n.Load(); got != 1 {
		t.Errorf("the pass wrote %d rows, want the one with a position", got)
	}
	stored, err := meta.Settings(t.Context())
	if err != nil || stored[placesSetting] != strconv.Itoa(db.PlacesGeneration) {
		t.Fatalf("the mark = %q, %v", stored[placesSetting], err)
	}
	a.namePlaces(t.Context(), Deps{Database: counted})
	if got := counted.n.Load(); got != 1 {
		t.Errorf("a second start wrote again: %d rows", got)
	}
}

// TestTheSweepSaysAFileHasNoBytes is #685: a row over a blob that is gone
// reaches the status page from the pass that found it.
func TestTheSweepSaysAFileHasNoBytes(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)
	service := files.New(blobs, meta)
	for _, name := range []string{"kept.txt", "lost.txt"} {
		if _, err := service.Write(t.Context(), "edu", name, strings.NewReader(name), int64(len(name)), "text/plain"); err != nil {
			t.Fatal(err)
		}
	}
	lost, err := service.Stat(t.Context(), "edu", "lost.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err = blobs.Delete(t.Context(), lost.BlobKey); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(web.Sweep{At: time.Now().Add(-48 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err = meta.PutSetting(t.Context(), sweepSetting, string(raw), time.Now()); err != nil {
		t.Fatal(err)
	}

	a := New(config.Config{Values: config.Values{GCInterval: 24 * time.Hour, GCGrace: time.Hour}}, "test", "2026-01-01T09:30:00Z")
	if !a.sweepIfDue(t.Context(), Deps{Storage: blobs, Database: meta, Files: service}) {
		t.Fatal("the pass stopped with a context that is alive")
	}
	if got := a.lastSweep(); got.Missing != 1 || got.Err != "" {
		t.Errorf("the last sweep is %+v, want one file with no bytes and no failure", got)
	}
}
