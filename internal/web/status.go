package web

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/emersion/go-ical"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/embed"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/incoming"
	"github.com/stratus-private-cloud/stratus-backend/internal/media"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage"
)

// countsFragment is the part of that page htmx refreshes on its own: the
// numbers, without the page around them.
const countsFragment = "counts"

// Indexing is what the status page reports on. Interval is zero when the
// operator turned indexing off, which is a decision rather than a fault and is
// therefore said out loud rather than shown as a library that never finishes.
type Indexing struct {
	Index    MediaReads
	Interval time.Duration
	// Ahead is whether pictures are also made before anything asks (#341).
	// Off is a decision too, and one this page has to say out loud: the
	// number of pictures then only moves when somebody browses, which looks
	// like a pass that is stuck.
	Ahead bool
	// Lookups is what outside sources said about the music library (#217),
	// and Lookup whether the pass that asks them is on. The rows are read
	// either way: what was fetched is still here with the setting off, and
	// the page says which of the two it is looking at.
	Lookups db.Lookups
	Lookup  bool
	// Contents is the search by content (#505), nil when the helper or its
	// model is missing, and Semantic whether its pass is on.
	Contents Contents
	Semantic bool
	// People is the faces (#519), nil when the helper is missing, and Faces
	// whether their pass is on.
	People People
	Faces  bool
}

// Contents is the search by content as a page uses it: how far the pass has
// got, and the photographs closest to a query.
type Contents interface {
	Counts(ctx context.Context) (db.EmbeddingCounts, error)
	// State is why the model is not ready -- being fetched, say -- and empty
	// once it is.
	State() string
	Search(ctx context.Context, query string, limit int) ([]embed.Hit, error)
	// Similar is the photographs closest to one, itself left out (#514).
	Similar(ctx context.Context, fileID int64, limit int) ([]embed.Hit, error)
}

// contentView is the status page's line about it. Missing is the setting on
// with nothing to run it, which is the one state somebody has to be told.
type contentView struct {
	On      bool
	Missing bool
	State   string
	db.EmbeddingCounts
}

// facesView is the status page's line about faces.
type facesView struct {
	Missing bool
	State   string
	// Found and Grouped are the faces and the people again, as the numbers a
	// sentence about so many of them takes.
	Found, Grouped int
	db.FaceCounts
}

// MediaReads is the half of the media index a page reads (#365): what is
// known about a file, how much of the library is done, and the state of a
// page of rows. Not db.MediaIndex whole, for the reason internal/dav gives
// for the same narrowing -- an inbound adapter that could write a media row
// is one that one day will.
type MediaReads interface {
	MediaByFile(ctx context.Context, fileID int64) (db.Media, error)
	MediaCounts(ctx context.Context, version, generation int) (db.MediaCounts, error)
	MediaStates(ctx context.Context, fileIDs []int64) (map[int64]db.MediaState, error)
}

// lookupView is the music half of the status page: how much of the library
// has been identified outside, and whether anything is still asking.
type lookupView struct {
	On bool
	db.LookupCounts
}

// Imports is the import folder, and nil when none is configured -- which is the
// default, so the page says nothing about it rather than saying it is empty.
//
// Read, never driven, like the indexer: there is no button here that sweeps the
// folder, for the same reason there is none that reindexes.
type Imports interface {
	Dir() string
	State() incoming.State
}

// status is the page that answers "is it done yet". A library is indexed in the
// background, on a first run over an adopted bucket that can take hours, and
// before this there was nothing to look at but a log line.
func (h *handler) status(w http.ResponseWriter, r *http.Request, user string) {
	counts, err := h.indexing.Index.MediaCounts(r.Context(), media.Version, files.DerivedGeneration)
	if err != nil {
		h.fail(w, r, user, err)
		return
	}

	v := view{
		Title:     tr(r, "Status"),
		User:      user,
		Counts:    counts,
		Percent:   percent(counts),
		FreeSpace: h.freeSpace(r),
		TrashSize: h.trashSize(r, user),
		Unclaimed: h.trashSize(r, ""),
		TrashHeld: h.retention() == 0,
		Incoming:  h.incomingOf(),
		// The version is on the page because it is what a re-index moves: an
		// operator who raised it wants to see the numbers fall and climb again.
		IndexVersion: media.Version,
		IndexingOff:  h.indexingNow().Interval == 0,
		PicturesOff:  !h.indexingNow().Ahead,
		Lookup:       h.lookupOf(r),
		Content:      h.contentOf(r),
		Faces:        h.facesOf(r),
		Running:      h.runningOf(),
		Sweep:        h.sweepOf(),
		System:       h.systemOf(r),
		Backup:       h.backupOf(),
	}
	if r.Header.Get("HX-Request") != "true" {
		v.Collections = h.collectionsOf(r, user)
	}
	if v.System != nil && v.System.SharedDisk {
		v.FreeSpace = ""
	}

	if r.Header.Get("HX-Request") == "true" {
		h.renderTemplate(w, r, http.StatusOK, pageStatus, countsFragment, v)
		return
	}
	h.render(w, r, http.StatusOK, pageStatus, v)
}

// contentOf is what the page says about reading photographs' content, and nil
// when there is nothing to say: off, and never run.
func (h *handler) contentOf(r *http.Request) *contentView {
	ix := h.indexingNow()
	if ix.Contents == nil {
		if ix.Semantic {
			return &contentView{On: true, Missing: true}
		}
		return nil
	}
	counts, err := ix.Contents.Counts(r.Context())
	if err != nil {
		slog.WarnContext(r.Context(), "counting photographs read", "err", err)
		return nil
	}
	if !ix.Semantic && counts.Made == 0 && counts.Refused == 0 {
		return nil
	}
	view := &contentView{On: ix.Semantic, EmbeddingCounts: counts}
	if ix.Semantic {
		view.State = modelState(r, ix.Contents.State())
	}
	return view
}

// facesOf is what the page says about faces, and nil while they are off.
func (h *handler) facesOf(r *http.Request) *facesView {
	ix := h.indexingNow()
	switch {
	case !ix.Faces:
		return nil
	case ix.People == nil:
		return &facesView{Missing: true}
	}
	counts, err := ix.People.Counts(r.Context())
	if err != nil {
		slog.WarnContext(r.Context(), "counting faces", "err", err)
		return nil
	}
	return &facesView{
		State:      modelState(r, ix.People.State()),
		Found:      int(counts.Faces),  //nolint:gosec // a count of faces
		Grouped:    int(counts.People), //nolint:gosec // a count of people
		FaceCounts: counts,
	}
}

// lookupOf is what the page says about music metadata from outside, and nil
// when there is nothing to say: the pass is off and nothing was ever fetched.
// Logged rather than failed like the other lines that are not the page's
// point.
func (h *handler) lookupOf(r *http.Request) *lookupView {
	if h.indexing.Lookups == nil {
		return nil
	}
	counts, err := h.indexing.Lookups.LookupCounts(r.Context())
	if err != nil {
		slog.WarnContext(r.Context(), "counting music lookups", "err", err)
		return nil
	}
	if !h.indexingNow().Lookup && counts.AlbumsTried == 0 && counts.TracksTried == 0 {
		return nil
	}
	return &lookupView{On: h.indexingNow().Lookup, LookupCounts: counts}
}

// runningView is since when this process has been up and what it runs on.
type runningView struct {
	Since, For        string
	Database, Storage string
}

// runningOf is nil for a handler a test built without a start time.
func (h *handler) runningOf() *runningView {
	if h.started.IsZero() {
		return nil
	}
	return &runningView{
		Since:    h.started.In(h.zone()).Format("2006-01-02 15:04"),
		For:      uptime(time.Since(h.started)),
		Database: h.database,
		Storage:  h.storage,
	}
}

// uptime is a duration the way somebody reads one: the largest unit and the
// next, since nobody cares about the seconds of a server up for a week.
func uptime(d time.Duration) string {
	days := int(d / (24 * time.Hour))
	hours := int(d/time.Hour) % 24
	minutes := int(d/time.Minute) % 60
	switch {
	case days > 0:
		return fmt.Sprintf("%d d %d h", days, hours)
	case hours > 0:
		return fmt.Sprintf("%d h %d min", hours, minutes)
	}
	return fmt.Sprintf("%d min", minutes)
}

// backupView is the database's newest backup, already rendered. Exactly one
// of Unsupported, Off, None and At says what there is.
type backupView struct {
	At, Size         string
	Err              string
	Unsupported, Off bool
	None             bool
	// Folder is where they can be fetched, and empty before the loop has
	// looked.
	Folder, FolderHref string
}

// backupOf is nil when nothing reports backups.
func (h *handler) backupOf() *backupView {
	if h.backup == nil {
		return nil
	}
	b := h.backup()
	v := backupView{Err: b.Err}
	if b.Dir != "" {
		v.Folder, v.FolderHref = filesPrefix+b.Dir+"/", href(b.Dir)+"/"
	}
	switch {
	case b.Unsupported:
		v.Unsupported = true
	case h.settings != nil && h.settings().BackupInterval == 0:
		v.Off = true
	case b.At.IsZero():
		v.None = true
	default:
		v.At = b.At.In(h.zone()).Format("2006-01-02 15:04")
		v.Size = humanBytes(b.Size)
	}
	return &v
}

// systemView is the machine, already rendered; an empty field could not be
// read.
type systemView struct {
	Disk, Memory, Load   string
	Platform, Kernel, Go string
	CPUs                 int
	SharedDisk           bool
}

// systemOf is nil when nothing reports the machine.
func (h *handler) systemOf(r *http.Request) *systemView {
	if h.system == nil {
		return nil
	}
	s := h.system()
	v := systemView{
		CPUs: s.CPUs, Load: s.Load, SharedDisk: s.SharedDisk,
		Platform: s.Platform, Kernel: s.Kernel, Go: s.Go,
	}
	if s.DiskFree >= 0 {
		v.Disk = humanBytes(s.DiskFree)
	}
	if s.MemTotal > 0 {
		v.Memory = tr(r, "%s of %s", humanBytes(s.MemFree), humanBytes(s.MemTotal))
	}
	return &v
}

// sweepView is the collector's last pass, already rendered.
type sweepView struct {
	At, Freed                              string
	Emptied, Deleted, Unaccounted, Uploads int
	Missing                                int
	Err                                    string
	// Pending is an install that has not swept yet, which is its first day:
	// said, rather than a row that is simply missing.
	Pending bool
}

// sweepOf is nil when nothing reports the collector.
func (h *handler) sweepOf() *sweepView {
	if h.sweep == nil {
		return nil
	}
	s := h.sweep()
	if s.At.IsZero() {
		return &sweepView{Pending: true}
	}
	return &sweepView{
		At:          s.At.In(h.zone()).Format("2006-01-02 15:04"),
		Freed:       humanBytes(s.Freed),
		Emptied:     s.Emptied,
		Deleted:     s.Deleted,
		Unaccounted: s.Unaccounted,
		Uploads:     s.Uploads,
		Missing:     s.Missing,
		Err:         s.Err,
	}
}

// incomingOf is what the page says about the import folder, and nil when there
// is none to say anything about.
func (h *handler) incomingOf() *importsView {
	if h.imports == nil {
		return nil
	}
	state := h.imports.State()
	v := importsView{
		Dir:      h.imports.Dir(),
		Waiting:  state.Waiting,
		Stuck:    state.Stuck,
		Imported: state.Imported,
		Error:    state.LastError,
	}
	if !state.LastRun.IsZero() {
		v.LastRun = state.LastRun.Format("15:04:05")
	}
	return &v
}

// importsView is that, already rendered.
type importsView struct {
	Dir      string
	Waiting  int
	Stuck    int
	Imported int64
	LastRun  string
	// Error is why the last pass did not empty the folder. The page shows it
	// because a file that will not import is otherwise a file that sits there
	// silently for ever.
	Error string
}

// trashSize is how much room the trash is still holding, rendered, and empty
// when it holds none. Like freeSpace it logs rather than failing the page:
// this is one line on a page about something else.
//
// The owner is the filter, and "" is what nobody owns: the blobs the sweep
// could not account for. Two numbers rather than one, because they mean
// different things -- what you deleted is a decision, and what the server
// cannot explain is a symptom (#276).
func (h *handler) trashSize(r *http.Request, user string) string {
	totals, err := h.files.TrashTotals(r.Context(), user)
	switch {
	case err != nil:
		slog.WarnContext(r.Context(), "measuring the trash", "err", err)
		return ""
	case totals.Files == 0:
		return ""
	}
	return humanBytes(totals.Bytes)
}

// freeSpace is how much room the blob store says is left, rendered.
//
// A failure is not a failure of the page: this is one line on a page about
// something else, and a server that would not say how much room it has is
// still able to say how much of the library it has read. It logs and renders
// nothing, the same way the listing's indexing marks do.
func (h *handler) freeSpace(r *http.Request) string {
	free, err := h.files.FreeSpace(r.Context())
	switch {
	case err != nil:
		slog.WarnContext(r.Context(), "reading the free space", "err", err)
		return ""
	case free == storage.Unlimited:
		// Not a number, and not an evasion either: a bucket has no size the
		// API will admit to, so this is the whole of what is known.
		return tr(r, "unlimited")
	}
	return humanBytes(free)
}

// humanBytes renders a byte count the way somebody reads one. Binary units and
// their real names, because what a filesystem reports is what you can write and
// rounding it to a marketing gigabyte would make the number wrong in the
// direction that matters.
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for rest := n / unit; rest >= unit; rest /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// percent is how much of the library has been looked at, rounded down so that
// it only says a hundred when there is nothing left. A library with no files in
// it is finished, not zero percent of the way there.
func percent(c db.MediaCounts) int {
	if c.Files == 0 {
		return 100
	}
	done := c.Indexed + c.Failed
	if done >= c.Files {
		return 100
	}
	return int(done * 100 / c.Files)
}

// collectionRow is one calendar or address book as the status page counts it.
type collectionRow struct {
	Name, Href string
	// What is how much it holds, "3 events · 1 task", and empty when nothing.
	What    string
	Changed string
}

// collectionsOf is every calendar and address book with what is in it and
// when that last changed: what a phone that stopped syncing would be compared
// with. On the full page and not in the fragment, since nothing here moves
// while somebody watches. Logged rather than failed, like the lookup line.
func (h *handler) collectionsOf(r *http.Request, user string) []collectionRow {
	ctx := r.Context()
	var rows []collectionRow
	changed := func(at time.Time) string {
		if at.IsZero() {
			return ""
		}
		return at.In(h.zone()).Format("2006-01-02 15:04")
	}
	if h.calendars != nil {
		all, err := h.calendars.Calendars(ctx, user)
		if err != nil {
			slog.WarnContext(ctx, "listing calendars for the status page", "err", err)
		}
		for _, c := range all {
			objects, err := h.eventsOf(ctx, user, c)
			if err != nil {
				slog.WarnContext(ctx, "counting a calendar for the status page", "calendar", c.Name, "err", err)
				continue
			}
			counts := map[string]int{}
			var last time.Time
			for _, o := range objects {
				counts[o.component]++
				if o.changed.After(last) {
					last = o.changed
				}
			}
			var what []string
			if n := counts[ical.CompEvent]; n > 0 {
				what = append(what, trn(r, "%d event", "%d events", n))
			}
			if n := counts[ical.CompToDo]; n > 0 {
				what = append(what, trn(r, "%d task", "%d tasks", n))
			}
			if n := counts[ical.CompJournal]; n > 0 {
				what = append(what, trn(r, "%d journal entry", "%d journal entries", n))
			}
			rows = append(rows, collectionRow{
				Name: displayName(c), Href: calendarHref(user, c.Name), What: strings.Join(what, " · "), Changed: changed(last),
			})
		}
	}
	if h.contacts != nil {
		books, err := h.contacts.AddressBooks(ctx, user)
		if err != nil {
			slog.WarnContext(ctx, "listing address books for the status page", "err", err)
		}
		for _, b := range books {
			list, err := h.contactsOf(ctx, user, b)
			if err != nil {
				slog.WarnContext(ctx, "counting an address book for the status page", "book", b.Name, "err", err)
				continue
			}
			var last time.Time
			for _, c := range list {
				if c.changed.After(last) {
					last = c.changed
				}
			}
			row := collectionRow{Name: bookName(b), Href: addressBookHref(user, b.Name), Changed: changed(last)}
			if len(list) > 0 {
				row.What = trn(r, "%d contact", "%d contacts", len(list))
			}
			rows = append(rows, row)
		}
	}
	return rows
}
