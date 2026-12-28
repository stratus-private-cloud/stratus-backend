// The goroutines that keep running after the server is up.
//
// They live in the composition root and not in the features they drive, because
// scheduling is lifecycle: when a pass happens, how often, and that it stops
// with the process are this package's business, while what a pass does belongs
// to internal/media and internal/files.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"log/slog"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/calendar"
	"github.com/stratus-private-cloud/stratus-backend/internal/config"
	"github.com/stratus-private-cloud/stratus-backend/internal/contacts"
	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/embed"
	"github.com/stratus-private-cloud/stratus-backend/internal/faces"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/media"
	"github.com/stratus-private-cloud/stratus-backend/internal/media/thumb"
	"github.com/stratus-private-cloud/stratus-backend/internal/semantic"
	"github.com/stratus-private-cloud/stratus-backend/internal/web"
)

// indexPeriodically extracts metadata from files that have none, and makes the
// pictures a grid will ask for out of what it has just read.
//
// A write hands over the file it just wrote, so the ordinary case is one
// extraction and no query at all. The query is the safety net behind it, and it
// runs on the interval -- or sooner, when the indexer says it dropped a notice
// and therefore does not know what landed.
//
// **The thumbnails are this loop's second half rather than a loop of their
// own** (#341), because they are the same file opened for the same reason a
// second time: the write announces it, a query finds the rest, and a verdict
// goes on the row either way. Sharing the goroutine is also what keeps the two
// from bidding against each other for the one CPU a small instance has.
//
// One worker: ffprobe on four cores that are also serving requests does not
// want company.
func (a *App) indexPeriodically(ctx context.Context, deps Deps) {
	for {
		changed := changes(deps)
		d := a.values(deps).IndexInterval
		if !a.values(deps).Faces {
			// Here as well as in the pass, because off has to mean none even
			// while indexing is.
			a.forgetFaces(ctx, deps)
		}
		if d <= 0 {
			// Off, notices included: they pile up past what the channel
			// holds, and LostTrack is what makes the query find them the day
			// the setting comes back.
			slog.Info("media indexing off until a setting changes", "reason", "STRATUS_INDEX_INTERVAL is zero")
			select {
			case <-ctx.Done():
				return
			case <-changed:
				continue
			}
		}
		if !a.indexEvery(ctx, deps, changed, d) {
			return
		}
	}
}

// indexEvery is the indexer with its safety net at d, until ctx ends (false)
// or the interval is changed (true).
func (a *App) indexEvery(ctx context.Context, deps Deps, changed <-chan struct{}, d time.Duration) bool {
	slog.Info("indexing media", "safety_net", d, "version", media.Version)

	// A ticker and not a timer armed after each pass: with a steady trickle of
	// uploads an interval that restarted every time would never arrive, and
	// what waits behind it -- a version bump, rows an import inserted, a file
	// deferred until its retry time -- would never be looked at.
	ticker := time.NewTicker(d)
	defer ticker.Stop()

	// Whatever landed while this pass was not running is nobody's notice.
	if !a.indexUntilDry(ctx, deps) {
		return false
	}

	// again is armed when the pass has said when to come back, so the next
	// batch happens then rather than on the hour -- and through the select, so
	// a file that has just landed is indexed before the next eight are
	// decoded. It starts armed: the pictures and the content are passes of
	// their own after the metadata, and a restart that left them for the
	// hour's tick would be a deploy after which nothing seems to happen.
	again := after(thumbPause)
	for {
		select {
		case <-ctx.Done():
			return false

		case <-changed:
			changed = changes(deps)
			if a.values(deps).IndexInterval != d {
				return true
			}
			// A switch turned on is a pass wanted now: the pictures or the
			// content ahead would otherwise wait for the hour's tick, which is
			// a setting that looks like it did nothing.
			again = after(thumbPause)
			continue

		case f := <-deps.Indexer.Noticed():
			if !a.arrived(ctx, deps, f) {
				return false
			}
			// What that missed -- a decoder somebody else was using, a model
			// still on its way -- waits for the pass, a minute after the
			// uploads stop coming rather than an hour.
			if again == nil && (a.semanticOn(deps) || a.facesOn(deps)) {
				again = time.After(thumbBusyPause)
			}
			continue

		case <-deps.Indexer.LostTrack():
			// More arrived at once than could be held, so what was dropped is
			// only a row now -- and a row is what the query finds.
		case <-ticker.C:
		case <-again:
		}

		if !a.indexUntilDry(ctx, deps) {
			return false
		}
		again = after(a.ahead(ctx, deps))
	}
}

// ahead runs one batch of whichever pass ahead has work, and answers how long
// to wait before the next.
func (a *App) ahead(ctx context.Context, deps Deps) time.Duration {
	wait := a.thumbsAhead(ctx, deps)
	if wait == 0 {
		// Pictures first, because the content is read off them and a
		// grid is what somebody opens; the third half gets the CPU the
		// second one has finished with, and faces what that leaves.
		wait = a.embedAhead(ctx, deps)
	}
	if wait != 0 {
		// The faces of a library read for the first time are found beside
		// the other two passes, which keep the face pass's own turn away
		// for days, so their rounds cannot wait for it.
		a.groupFaces(ctx, deps, false)
		return wait
	}
	return a.facesAhead(ctx, deps)
}

// after is the timer a pass asks for, and nothing at all for a wait of zero:
// a nil channel never fires, which is this loop waiting for its own tick.
func after(wait time.Duration) <-chan time.Time {
	if wait <= 0 {
		return nil
	}
	return time.After(wait)
}

// thumbPause is the breath between two batches of pictures, and thumbBusyPause
// how long the pass stands aside when somebody is looking at a page.
//
// Both are about being a background pass rather than a loop that holds a
// decoder for as long as there is work: a minute of being out of the way costs
// a library nothing, and the alternative -- waiting for the hour's tick --
// would mean a grid opened at the wrong moment stopped the pass until then.
const (
	thumbPause     = time.Second
	thumbBusyPause = time.Minute
)

// thumbsAhead makes one batch of the pictures nobody has asked for yet, and
// answers how long to wait before the next: thumbPause while a batch keeps
// filling, thumbBusyPause when somebody is looking, and zero for "whenever the
// loop comes round anyway".
//
// A duration rather than the timer itself, because what is worth testing here
// is the number and not the channel.
func (a *App) thumbsAhead(ctx context.Context, deps Deps) time.Duration {
	if !a.values(deps).ThumbsAhead || deps.Thumbs == nil {
		return 0
	}

	made, err := deps.Thumbs.PrepareBatch(ctx, time.Now())
	switch {
	case errors.Is(err, context.Canceled):
		return 0
	case errors.Is(err, media.ErrBusy):
		// Which is not a failure: the decoders are for whoever is looking, and
		// this is the pass getting out of the way.
		return thumbBusyPause
	case err != nil:
		slog.Error("making thumbnails ahead", "err", err)
		return 0
	case made > 0:
		slog.Info("made thumbnails ahead", "files", made)
	}

	// Only what was made counts: a batch of failures used to look full and
	// come back in a second to the same files (#557).
	if made < thumb.Batch {
		return 0
	}
	return thumbPause
}

// semanticOn is whether the third half runs: the setting, and a model to run.
func (a *App) semanticOn(deps Deps) bool {
	return a.values(deps).SemanticSearch && deps.Semantic != nil
}

// facesOn is whether the face pass runs: the setting, and models to run.
func (a *App) facesOn(deps Deps) bool {
	return a.values(deps).Faces && deps.Faces != nil
}

// facesAhead looks at one batch of photographs for faces (#519), groups what
// it found when a round is due, and answers how long to wait before the next,
// on thumbsAhead's rules. With the switch off it forgets them instead.
func (a *App) facesAhead(ctx context.Context, deps Deps) time.Duration {
	if !a.values(deps).Faces {
		a.forgetFaces(ctx, deps)
		return 0
	}
	if deps.Faces == nil {
		return 0
	}
	done, err := deps.Faces.Batch(ctx, time.Now())
	wait := thumbPause
	switch {
	case errors.Is(err, context.Canceled):
		return 0
	case errors.Is(err, media.ErrBusy), errors.Is(err, embed.ErrFetching):
		wait = thumbBusyPause
	case err != nil:
		slog.Error("looking for faces", "err", err)
		wait = 0
	case done > 0:
		slog.Info("looked for faces", "files", done)
	}
	if err == nil && done < faces.Batch {
		wait = 0
	}
	a.groupFaces(ctx, deps, wait == 0)
	return wait
}

// groupFaces runs a round of grouping when one is due: finished is whether
// the face pass has nothing left for now.
func (a *App) groupFaces(ctx context.Context, deps Deps, finished bool) {
	if !a.facesOn(deps) || !deps.Faces.Grouping(finished) {
		return
	}
	if err := deps.Faces.Group(ctx); err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("grouping faces", "err", err)
	}
}

// forgetFaces deletes every face while the switch is off: what off promises
// (#519), kept by the loop rather than by the moment it was turned off, so a
// restart in between or a database restored with faces in it still ends with
// none. With none it costs a query and three deletes of nothing.
func (a *App) forgetFaces(ctx context.Context, deps Deps) {
	if deps.Database == nil || deps.Storage == nil {
		return
	}
	if err := faces.Forget(ctx, deps.Database, deps.Storage); err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("forgetting faces", "err", err)
	}
}

// embedAhead reads one batch of photographs' content (#505), and answers how
// long to wait before the next, on thumbsAhead's rules.
func (a *App) embedAhead(ctx context.Context, deps Deps) time.Duration {
	if !a.semanticOn(deps) {
		return 0
	}
	done, err := deps.Semantic.Batch(ctx, time.Now())
	switch {
	case errors.Is(err, context.Canceled):
		return 0
	case errors.Is(err, media.ErrBusy), errors.Is(err, embed.ErrFetching):
		// The model on its way is waited out like somebody looking: it is
		// a minute's question, not an error.
		return thumbBusyPause
	case errors.Is(err, embed.ErrUnavailable):
		// The helper would not run, which retrying in a second will not
		// change; the hour's tick will try again.
		slog.Error("reading photographs' content", "err", err)
		return 0
	case err != nil:
		slog.Error("reading photographs' content", "err", err)
		return 0
	case done > 0:
		slog.Info("read photographs' content", "files", done)
	}
	if done < semantic.Batch {
		return 0
	}
	return thumbPause
}

// thumbFor makes the pictures of one file that has just been written.
//
// Only for what a grid draws, by the name: a track's cover is a second picture
// per blob and answers a different surface, and everything else has none.
func (a *App) thumbFor(ctx context.Context, deps Deps, f db.File, held io.ReadSeeker) {
	if !a.values(deps).ThumbsAhead || deps.Thumbs == nil {
		return
	}
	if !media.IsImage(f.Path) && !media.IsVideo(f.Path) {
		return
	}
	switch _, err := deps.Thumbs.PrepareFrom(ctx, f, held); {
	case err == nil, errors.Is(err, media.ErrBusy), errors.Is(err, context.Canceled):
	default:
		slog.Info("making a thumbnail ahead", "path", f.Path, "err", err)
	}
}

// arrived is what a file that has just been written gets: its metadata, its
// pictures and its content, out of one read of a photograph because on S3
// each read is a request (#519). False only when the process is stopping.
func (a *App) arrived(ctx context.Context, deps Deps, f db.File) bool {
	held := a.hold(ctx, deps, f)
	err := deps.Indexer.IndexFileFrom(ctx, time.Now(), f, held)
	a.byDate.Load().Changed()
	switch {
	case errors.Is(err, context.Canceled):
		return false
	case err != nil:
		slog.Error("indexing media", "path", f.Path, "err", err)
		return true
	}
	// The picture of a file that has just been written, while it is still in
	// hand: the phone that uploaded it is the one about to open the grid, and
	// this costs no query at all.
	a.thumbFor(ctx, deps, f, held)
	return true
}

// hold reads a photograph that has just been written whole, when its
// thumbnails are about to be made from it, so the indexer reads the same
// bytes. Nil otherwise, and nil when the store would not answer: the two then
// read for themselves and say what went wrong in their own words.
func (a *App) hold(ctx context.Context, deps Deps, f db.File) io.ReadSeeker {
	if !a.values(deps).ThumbsAhead || deps.Thumbs == nil {
		return nil
	}
	held, err := deps.Thumbs.Hold(ctx, f)
	if err != nil {
		return nil
	}
	return held
}

// faceReader hands the face pass the pixels of the thumbnails' decode while
// the switch is on (#519).
type faceReader struct {
	a    *App
	deps Deps
}

func (r faceReader) Wants(ctx context.Context, f db.File) (bool, error) {
	if !r.a.facesOn(r.deps) {
		return false, nil
	}
	return r.deps.Faces.Wants(ctx, f)
}

func (r faceReader) Size() int { return r.deps.Faces.Size() }

func (r faceReader) Read(ctx context.Context, f db.File, picture image.Image) error {
	return r.deps.Faces.Read(ctx, f, picture)
}

// contentReader hands the content pass the pixels of the thumbnails' decode
// while the switch is on (#519).
type contentReader struct {
	a    *App
	deps Deps
}

func (r contentReader) Wants(ctx context.Context, f db.File) (bool, error) {
	if !r.a.semanticOn(r.deps) {
		return false, nil
	}
	return r.deps.Semantic.Wants(ctx, f)
}

func (r contentReader) Size() int { return r.deps.Semantic.Size() }

func (r contentReader) Read(ctx context.Context, f db.File, picture image.Image) error {
	return r.deps.Semantic.Read(ctx, f, picture)
}

// indexUntilDry runs the query until it stops filling a batch, and reports
// whether the process is still meant to be running.
func (a *App) indexUntilDry(ctx context.Context, deps Deps) bool {
	for {
		indexed, err := deps.Indexer.IndexBatch(ctx, time.Now())
		switch {
		case errors.Is(err, context.Canceled):
			return false
		case err != nil:
			slog.Error("indexing media", "err", err)
		case indexed > 0:
			slog.Info("indexed media", "files", indexed)
			a.byDate.Load().Changed()
		}

		// A full batch means there is probably more, which is what makes a
		// first run over an existing library go as fast as the extractors do.
		if indexed != media.BatchSize || err != nil {
			return ctx.Err() == nil
		}
	}
}

// collectPeriodically sweeps blobs no row points at, for as long as ctx lives.
//
// Daily, counted from the last pass and not from the start of the process
// (#657), because this is the net rather than the collector: what gives
// a blob up on purpose gives it up at the moment it does (#272), and what
// reaches here is what nobody was left to announce -- a process killed between
// the blob and its row, a tidy-up the store refused, a thumbnail whose
// generator has moved on.
func (a *App) collectPeriodically(ctx context.Context, deps Deps) {
	v := a.values(deps)
	slog.Info("collecting orphan blobs, abandoned uploads and the trash",
		"every", v.GCInterval, "grace", v.GCGrace,
		"upload_ttl", files.DefaultUploadTTL, "trash_retention", retention(v.TrashRetention))

	if !a.sweepIfDue(ctx, deps) {
		return
	}
	a.every(ctx, deps, "collecting orphan blobs", func(v config.Values) time.Duration {
		return min(v.GCInterval, sweepCheck)
	}, func() bool { return a.sweepIfDue(ctx, deps) })
}

// sweepSetting is the row the last pass is kept in, beside the settings
// without being one: nobody sets it, and it has to outlive the process.
const sweepSetting = "STRATUS_GC_LAST"

// sweepCheck is how often the loop asks whether a pass is due, for the reason
// backupCheck gives: the clock that matters is the last pass's and not this
// process's. A machine that stops when idle, or is deployed every day, never
// lived through a daily interval and so never swept at all (#657).
const sweepCheck = time.Hour

// sweepIfDue runs a pass when the last one is older than the interval, and is
// false when the context has gone.
func (a *App) sweepIfDue(ctx context.Context, deps Deps) bool {
	v := a.values(deps)
	if v.GCInterval <= 0 {
		return true
	}
	last := a.swept.Load()
	if last == nil {
		stored, err := deps.Database.Settings(ctx)
		switch {
		case errors.Is(err, context.Canceled):
			return false
		case err != nil:
			slog.Error("reading when the store was last swept", "err", err)
			return true
		}
		last = &web.Sweep{}
		if raw, ok := stored[sweepSetting]; ok {
			if err := json.Unmarshal([]byte(raw), last); err != nil {
				slog.Warn("the record of the last sweep no longer parses", "err", err)
				last = &web.Sweep{}
			}
		}
		if last.At.IsZero() && last.Since.IsZero() {
			// Never swept: the clock starts now, not a pass. A database that
			// has just been pointed at a store is the one moment a sweep is
			// most likely to be looking at somebody else's objects.
			last.Since = time.Now()
			a.keepSweep(ctx, deps, last)
		}
		a.swept.Store(last)
	}
	if time.Since(last.At) < v.GCInterval || time.Since(last.Since) < v.GCInterval {
		return true
	}
	swept, ok := a.sweep(ctx, deps, v)
	if !ok {
		return false
	}
	// Kept whatever went wrong in it, so a part that fails is tried again in
	// an interval and not in an hour.
	swept.At = time.Now()
	a.swept.Store(&swept)
	a.keepSweep(ctx, deps, &swept)
	return true
}

// keepSweep writes the last pass down. Failing to costs a pass too early
// after the next restart, which is what there was before.
func (a *App) keepSweep(ctx context.Context, deps Deps, swept *web.Sweep) {
	raw, err := json.Marshal(swept)
	if err == nil {
		err = deps.Database.PutSetting(ctx, sweepSetting, string(raw), time.Now())
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("keeping when the store was last swept", "err", err)
	}
}

// sweep is one pass, and false when the context went in the middle of it.
func (a *App) sweep(ctx context.Context, deps Deps, v config.Values) (web.Sweep, bool) {
	service := deps.Files
	swept := web.Sweep{}

	// The trash first, because what leaves it becomes garbage the sweep
	// below can then take in the same pass rather than a day later: the
	// rows go, and the blobs with them.
	if !a.emptyTrash(ctx, service, v.TrashRetention, &swept) {
		return swept, false
	}

	// Uploads next: an abandoned one holds bytes that are invisible to a
	// listing, so the blob sweep below can neither see them nor free them.
	// Nothing else collects them at all.
	switch done, err := service.CollectUploads(ctx, time.Now()); {
	case errors.Is(err, context.Canceled):
		return swept, false
	case err != nil:
		slog.Error("collecting abandoned uploads", "err", err)
		failed(&swept, "collecting abandoned uploads", err)
	case done > 0:
		slog.Info("collected abandoned uploads", "count", done)
		swept.Uploads = done
	}

	if !pruneCalendars(ctx, deps.Database) || !pruneContacts(ctx, deps.Database) {
		return swept, false
	}

	done, err := service.Collect(ctx, v.GCGrace)
	if done.Missing > 0 {
		// The one thing a sweep finds that nothing puts right (#685): an
		// error, so that it is heard before somebody opens the file.
		swept.Missing = done.Missing
		slog.Error("files whose bytes are not in the store",
			"count", done.Missing, "paths", done.MissingPaths)
	}
	switch {
	case errors.Is(err, context.Canceled):
		return swept, false
	case errors.Is(err, files.ErrEmptyIndex):
		// Almost certainly a database pointed somewhere new rather than a
		// library somebody emptied, so nothing is deleted and it says so.
		slog.Warn("skipped collecting orphan blobs",
			"reason", "the database references no blobs and the store is not empty")
		failed(&swept, "collecting orphan blobs", err)
	case err != nil:
		slog.Error("collecting orphan blobs", "err", err)
		failed(&swept, "collecting orphan blobs", err)
	case done.Deleted > 0 || done.Trashed > 0:
		swept.Deleted, swept.Unaccounted = done.Deleted, done.Trashed
		swept.Freed += done.Bytes
		// Two fates and two numbers: what was destroyed is gone, and what
		// was moved is in the trash and still costs the same room (#276).
		slog.Info("swept the blob store",
			"scanned", done.Scanned, "deleted", done.Deleted,
			"freed", done.Bytes, "unaccounted", done.Trashed)
	}
	return swept, true
}

// importPeriodically moves what has landed in the import folder into the
// library, for as long as ctx lives.
//
// A ticker, like the two above, and for the same reason: the interval is also
// what decides a file has finished arriving, so a pass that restarted the clock
// after a slow import would keep moving the moment the next file qualifies.
func (a *App) importPeriodically(ctx context.Context, deps Deps) {
	slog.Info("importing what arrives on disk",
		"dir", deps.Incoming.Dir(), "every", a.values(deps).IncomingInterval)

	a.every(ctx, deps, "importing what arrived on disk", func(v config.Values) time.Duration { return v.IncomingInterval }, func() bool {
		switch imported, err := deps.Incoming.Pass(ctx); {
		case errors.Is(err, context.Canceled):
			return false
		case err != nil:
			// Logged and carried on with: the files that did import are
			// imported, and the ones that did not are still on disk.
			slog.Error("importing what arrived on disk", "imported", imported, "err", err)
		case imported > 0:
			slog.Info("imported what arrived on disk", "files", imported)
		}
		return true
	})
}

// restartPause is how long a background loop that panicked waits before it is
// started again, so that one which panics on every pass does not spin.
const restartPause = time.Minute

// placesSetting is the row that says which names of places the library is
// folded with, kept the way sweepSetting is.
const placesSetting = "STRATUS_PLACES_FOLDED"

// placesBatch is how many rows one step of that pass reads and writes.
const placesBatch = 200

// namePlaces folds again every photograph that carries a position, once per
// db.PlacesGeneration, so that one indexed before a town was part of its
// search text is found by it (#682). The position is on the row, so nothing
// is read from the store: raising media.Version would have fetched every file
// to learn what is already known.
//
// Not a transaction around the lot: writing a row twice is the same row, so a
// pass cut short starts again and the mark goes down only at the end.
func (a *App) namePlaces(ctx context.Context, deps Deps) {
	want := strconv.Itoa(db.PlacesGeneration)
	stored, err := deps.Database.Settings(ctx)
	if err != nil || stored[placesSetting] == want {
		if err != nil && !errors.Is(err, context.Canceled) {
			slog.Error("reading which places the library is named with", "err", err)
		}
		return
	}

	var after int64
	named := 0
	for {
		var rows []db.Media
		rows, err = deps.Database.PlacedMedia(ctx, after, placesBatch)
		for _, m := range rows {
			if err != nil {
				break
			}
			after = m.FileID
			// One deleted since it was listed is not a failure.
			if err = deps.Database.PutMedia(ctx, m); errors.Is(err, db.ErrNotFound) {
				err = nil
			}
			named++
		}
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				slog.Error("naming where photographs were taken", "err", err)
			}
			return
		}
		if len(rows) < placesBatch {
			break
		}
	}
	if err = deps.Database.PutSetting(ctx, placesSetting, want, time.Now()); err != nil {
		slog.Error("keeping which places the library is named with", "err", err)
		return
	}
	slog.Info("photographs are found by where they were taken", "photographs", named)
}

// keepRunning runs fn and starts it again when it panics, until ctx ends or fn
// returns.
//
// Nothing else recovers a panic in a goroutine, so without this one would take
// every surface down with it. It is the net and not the answer: a file that
// trips a reader is recovered where it is read and given a verdict (#659),
// since starting the loop again finds the same file at the head of the queue.
func keepRunning(ctx context.Context, task string, pause time.Duration, fn func()) {
	for panicked(task, fn) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

// panicked runs fn and reports whether it panicked, logging the panic if so.
func panicked(task string, fn func()) (did bool) {
	defer func() {
		if p := recover(); p != nil {
			did = true
			slog.Error("panic in the background",
				"task", task, "err", fmt.Sprint(p), "stack", string(debug.Stack()))
		}
	}()
	fn()
	return false
}

// lookupInterval is how often the pass asks what is left to look up when the
// last pass found nothing. An hour, like the indexer's safety net and for the
// same reasons: what waits behind it is a row whose retry time has come, and
// a library that arrived while nothing was running.
const lookupInterval = time.Hour

// lookupPause is the breath between two passes that both filled a batch. A
// few seconds and not nothing, because a pass is already paced a second per
// request and the pause is what lets a shutdown in between.
const lookupPause = 5 * time.Second

// lookupBackoff is how long the loop stays away after a source turned the
// client away. A minute: long enough to be a backoff -- MusicBrainz's limit
// is per address, and on a platform whose egress address is shared with
// other tenants a 503 says nothing about this server's own pace -- and short
// enough that the rest of the batch is not an hour behind one refusal.
const lookupBackoff = time.Minute

// lookupPeriodically asks outside sources about the music library, for as
// long as ctx lives (#217).
//
// The pass paces itself -- one request a second to each service -- so this
// loop only decides when to run one: again soon while a batch keeps filling,
// a minute away after a source turned the client away, and on the hour
// otherwise. The refused rows themselves wait the hour their retry time
// says; the minute is for the rest of the batch behind them.
func (a *App) lookupPeriodically(ctx context.Context, deps Deps) {
	slog.Info("looking up music metadata", "safety_net", lookupInterval)

	ticker := time.NewTicker(lookupInterval)
	defer ticker.Stop()

	// Armed at once: whatever is pending was pending while nothing ran.
	again := time.After(0)
	for {
		changed := changes(deps)
		if !a.values(deps).MusicLookup {
			// Asks nothing while the setting is off, and asks at once when
			// it is turned on: what is pending was pending all along.
			select {
			case <-ctx.Done():
				return
			case <-changed:
				again = time.After(0)
				continue
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
			continue
		case <-ticker.C:
		case <-again:
		}
		again = nil

		done, err := deps.Lookup.Pass(ctx)
		switch {
		case errors.Is(err, context.Canceled):
			return
		case err != nil:
			slog.Error("looking up music metadata", "err", err)
			continue
		case done.Albums > 0 || done.Lyrics > 0 || done.Deferred > 0:
			slog.Info("looked up music metadata",
				"albums", done.Albums, "covers", done.Covers, "lyrics", done.Lyrics, "deferred", done.Deferred)
		}
		switch {
		case done.Refused:
			again = time.After(lookupBackoff)
		case done.More:
			again = time.After(a.lookupPause)
		}
	}
}

// emptyTrash is the trash's third of a collector pass, and false when the
// context has gone.
//
// With the retention at never it does nothing at all, and only this: the
// uploads and the blob sweep behind it still run, and the trashed keys are
// still what Collect counts as referenced, so holding the trash is not a
// reason for the sweep to eat it (#296).
func (a *App) emptyTrash(ctx context.Context, service *files.Service, kept time.Duration, swept *web.Sweep) bool {
	if kept == 0 {
		return true
	}
	switch done, err := service.EmptyTrash(ctx, time.Now().Add(-kept)); {
	case errors.Is(err, context.Canceled):
		return false
	case err != nil:
		slog.Error("emptying the trash", "err", err)
		failed(swept, "emptying the trash", err)
	case done.Batches > 0:
		swept.Emptied, swept.Freed = done.Files, swept.Freed+done.Bytes
		slog.Info("emptied the trash",
			"deletions", done.Batches, "files", done.Files, "bytes", done.Bytes)
	}
	return true
}

// pruneCalendars forgets old calendar deletions, and is false when the context
// has gone. What it costs a client that synced before them is one listing of
// its calendar: see calendar.TombstoneRetention.
func pruneCalendars(ctx context.Context, meta db.Store) bool {
	if meta == nil {
		return true
	}
	switch done, err := calendar.New(meta).Prune(ctx); {
	case errors.Is(err, context.Canceled):
		return false
	case err != nil:
		slog.Error("forgetting old calendar deletions", "err", err)
	case done > 0:
		slog.Info("forgot old calendar deletions", "count", done)
	}
	return true
}

// pruneContacts is pruneCalendars for address books (#423).
func pruneContacts(ctx context.Context, meta db.Store) bool {
	if meta == nil {
		return true
	}
	switch done, err := contacts.New(meta).Prune(ctx); {
	case errors.Is(err, context.Canceled):
		return false
	case err != nil:
		slog.Error("forgetting old contact deletions", "err", err)
	case done > 0:
		slog.Info("forgot old contact deletions", "count", done)
	}
	return true
}

// retention is the setting as a log value: zero is never, and a log line
// saying "0s" would say the opposite.
func retention(d time.Duration) any {
	if d == 0 {
		return "never"
	}
	return d
}

// failed keeps the first thing that went wrong in a pass, for the status
// page: the parts after it still ran, and the log has the rest.
func failed(s *web.Sweep, what string, err error) {
	if s.Err == "" {
		s.Err = what + ": " + err.Error()
	}
}

// lastSweep is what the collector's last pass did, and a zero Sweep before
// the first.
func (a *App) lastSweep() web.Sweep {
	if s := a.swept.Load(); s != nil {
		return *s
	}
	return web.Sweep{}
}
