// Package app is the composition root: it wires configuration into an HTTP
// server and owns the process lifecycle. Nothing else imports it.
package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/auth"
	"github.com/stratus-private-cloud/stratus-backend/internal/calendar"
	"github.com/stratus-private-cloud/stratus-backend/internal/config"
	"github.com/stratus-private-cloud/stratus-backend/internal/contacts"
	"github.com/stratus-private-cloud/stratus-backend/internal/dav"
	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/embed"
	"github.com/stratus-private-cloud/stratus-backend/internal/faces"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/incoming"
	"github.com/stratus-private-cloud/stratus-backend/internal/lookup"
	"github.com/stratus-private-cloud/stratus-backend/internal/media"
	"github.com/stratus-private-cloud/stratus-backend/internal/media/stream"
	"github.com/stratus-private-cloud/stratus-backend/internal/media/thumb"
	"github.com/stratus-private-cloud/stratus-backend/internal/music"
	"github.com/stratus-private-cloud/stratus-backend/internal/semantic"
	"github.com/stratus-private-cloud/stratus-backend/internal/settings"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage"
	"github.com/stratus-private-cloud/stratus-backend/internal/subsonic"
	"github.com/stratus-private-cloud/stratus-backend/internal/timeline"
	"github.com/stratus-private-cloud/stratus-backend/internal/tus"
	"github.com/stratus-private-cloud/stratus-backend/internal/web"
)

// shutdownTimeout bounds how long in-flight requests get to finish.
const shutdownTimeout = 15 * time.Second

// filesPrefix is where the file surface lives, and it is **one prefix for two
// protocols** (#279): the same URL the web UI has always served a directory
// and a file at now answers WebDAV as well. What tells the two apart is the
// method and nothing else -- a browser never sends PROPFIND, and a WebDAV
// client never asks for a listing with GET -- so there is no negotiation here
// and no header to sniff.
const filesPrefix = "/files/"

// tusPrefix is where resumable uploads live. A prefix of its own rather than a
// corner of davPrefix: every upload in progress has a URL there, and those are
// ids rather than paths in the tree.
const tusPrefix = "/tus/"

// subsonicPrefix is where the music surface lives. Unlike davPrefix this is not
// ours to choose: every Subsonic client appends /rest/<method> to whatever base
// URL it is given.
const subsonicPrefix = "/rest/"

// photosPrefix is where photos are served by year and month, a mount of its
// own for the reason playlistsPrefix is one (#213) -- and one address for both
// protocols since #279: the pages and the collection are the same URLs, split
// by method below.
const photosPrefix = "/photos/"

// videosPrefix is where the videos are served by date, the photographs'
// sibling (#215): same tree, same split by method, a different kind in it.
const videosPrefix = "/videos/"

// musicPrefix is where the library is served by tag, a mount of its own for
// the reason playlistsPrefix is one, and one address for both protocols
// (#279): the music pages and the collection are the same URLs.
const musicPrefix = "/music/"

// playlistsPrefix is where playlists are served as .m3u8 files. A mount of its
// own and not a folder under filesPrefix: that tree is the user's, and a
// generated file there could collide with a real one (#203). Both protocols
// here too since #279: the file for a player, the page for a person.
const playlistsPrefix = "/playlists/"

// trashPrefix is what has been deleted, as collections (#323), and one address
// for both protocols like the rest: the list of deletions to a browser, a
// collection per deletion to a client that mounts the server.
const trashPrefix = "/trash/"

// peoplePrefix is the people the faces are grouped into (#519): their pages
// to a browser, a folder of photographs each to a client.
const peoplePrefix = "/people/"

// calendarsPrefix is where calendars are served over CalDAV (#75), and where a
// browser gets a month of one (#111): one address and two protocols, split by
// collectionOrBrowser.
const calendarsPrefix = "/calendars/"

// wellKnownCalDAV is where a client starts when it was given only the origin
// (RFC 6764), which is what DAVx5 is given.
const wellKnownCalDAV = "/.well-known/caldav"

// contactsPrefix is where address books are served over CardDAV (#423), and
// where a browser gets the list of one: split like the calendars.
const contactsPrefix = "/contacts/"

// wellKnownCardDAV is wellKnownCalDAV for contacts.
const wellKnownCardDAV = "/.well-known/carddav"

// App holds the wired application. Construction is pure: no I/O happens until
// Run, so Handler can be exercised from tests without touching the filesystem.
type App struct {
	cfg       config.Config
	version   string
	buildDate string
	// lookupPause is the breath between two lookup passes that both filled
	// a batch: a field set from the constant, so a test can watch the loop
	// come back without standing there for it.
	lookupPause time.Duration
	// level is what the log handler reads its level from, and nil when the
	// caller gave it none: then the setting in force cannot move it.
	level *slog.LevelVar
	// started is when New was called, which is when the process started.
	started time.Time
	// listener is what Run serves on when the caller bound one, and nil when
	// Run binds cfg.Addr itself.
	listener net.Listener
	// swept is what the collector's last pass did, for the status page.
	swept atomic.Pointer[web.Sweep]
	// backedUp is the newest backup and what became of the last attempt, and
	// nil until the backup loop has looked.
	backedUp atomic.Pointer[web.Backup]
	// byDate is the trees by date's memo, built with the handler and told by
	// the indexer when the index has changed (#561).
	byDate atomic.Pointer[timeline.Memo]
	// verifier is the one throttled check of the credentials, shared by the
	// HTTP surfaces and SFTP so that every way in spends the same budget of
	// guesses.
	verifier *auth.Throttle
	// sftpKey is the SFTP host key's fingerprint, and nil until one is known.
	sftpKey atomic.Pointer[string]
}

// Deps are the backends the protocol surfaces are built on.
//
// They are opened by Run and passed down rather than stored on App, which keeps
// New free of I/O and makes what each surface actually needs visible at its
// signature. /healthz needs nothing, so the tests for it pass a zero Deps and
// say so out loud.
type Deps struct {
	Storage  storage.Storage
	Database db.Store
	// ShareSecret keys the share links (#661): read from the database, made
	// there the first time.
	ShareSecret []byte
	// Files is the one file layer this process has, shared by every surface,
	// the sweep and the indexer. One rather than one each because it carries
	// the watcher that tells the indexer a file has just landed: a second
	// instance would be a second half of the system whose writes nobody hears.
	Files *files.Service
	// Locks is WebDAV's lock table, which Files asks before a write (#674).
	// Nil is a table of its own for the WebDAV surface, as in most tests.
	Locks *dav.Locks
	// Scratch is the directory the spools go in, which a backup is written to
	// on its way into the blob store.
	Scratch string
	// Thumbs makes the pictures every surface offers, and is built here rather
	// than per surface because it holds the path to ffmpeg and the directory a
	// blob is put down in for it.
	Thumbs *thumb.Service
	// Transcoder turns a track into what a client asked for (#50), reading it
	// through Loopback, which is the listener on 127.0.0.1 that hands a blob to
	// ffmpeg without copying it first.
	Transcoder *stream.Transcoder
	Loopback   *stream.Loopback
	// Encoder re-encodes films to H.264. Whether it is offered is the setting
	// in force, asked per request: see videoEncoding.
	Encoder *stream.Encoder
	// Indexer is nil when there is nothing to index into, which today means no
	// credentials and therefore no files. Whether it runs is the setting.
	Indexer *media.Indexer
	// Incoming sweeps the import folder, and is nil when none is configured --
	// which is the default, and also what no credentials means, since an
	// import needs somebody to file things under.
	Incoming *incoming.Watcher
	// Lookup asks outside sources about the music library (#217), and is nil
	// with no credentials. Whether it asks is STRATUS_MUSIC_LOOKUP, read on
	// every pass: nothing leaves the machine by default.
	Lookup *lookup.Service
	// Semantic reads photographs and searches them by content (#505), and is
	// nil without stratus-embed, without its model or without credentials.
	// Whether the pass runs is STRATUS_SEMANTIC_SEARCH; Model is what it runs
	// on, held here to stop its processes on the way out.
	Semantic *semantic.Service
	Model    *embed.Lazy
	// Faces finds faces in photographs and groups them into people (#519),
	// and is nil without stratus-embed or without credentials. Whether the
	// pass runs is STRATUS_FACES; FaceModels is what it runs on.
	Faces      *faces.Service
	FaceModels *embed.LazyFaces
	// Settings are the settings in force (#397), and nil for Deps a test
	// built by hand, which then run on the configuration.
	Settings *settings.Service
}

// Close releases whatever is open, and tolerates a partly built Deps because
// that is exactly what a failed startup leaves behind.
func (d Deps) Close() error {
	var errs []error
	// Not every blob backend holds a handle; the disk one holds its root.
	if closer, ok := d.Storage.(io.Closer); ok {
		errs = append(errs, closer.Close())
	}
	if d.Database != nil {
		errs = append(errs, d.Database.Close())
	}
	if d.Loopback != nil {
		errs = append(errs, d.Loopback.Close())
	}
	if d.Model != nil {
		d.Model.Close()
	}
	if d.FaceModels != nil {
		d.FaceModels.Close()
	}
	return errors.Join(errs...)
}

// New wires an App. It performs no I/O.
func New(cfg config.Config, version, buildDate string) *App {
	return &App{
		cfg: cfg, version: version, buildDate: buildDate, lookupPause: lookupPause, started: time.Now(),
		verifier: auth.NewThrottle(credentials(cfg), auth.DefaultThrottle),
	}
}

// WithLogLevel hands the App the level the log handler reads, so that the
// setting in force can move it while the server runs (#397).
func (a *App) WithLogLevel(level *slog.LevelVar) *App {
	a.level = level
	return a
}

// WithListener hands Run a socket that is already bound, which Run then owns
// and closes. A test needs it: picking a free port and releasing it for Run to
// bind is a window in which any other process can take it (#472).
func (a *App) WithListener(l net.Listener) *App {
	a.listener = l
	return a
}

// Handler builds the HTTP routes. Separate from Run so every protocol surface
// can be tested through httptest without binding a port.
func (a *App) Handler(deps Deps) http.Handler {
	mux := http.NewServeMux()

	// Liveness. It touches nothing on purpose -- see readiness in health.go for
	// the endpoint that does, and why they are two.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		// Nothing useful to do if the client hung up mid-write.
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("GET /readyz", readiness(deps))

	// No credentials, no file surface. Refusing to mount it is clearer than
	// mounting something that answers 401 to everyone, and it means an install
	// that has not been configured yet cannot be a WebDAV server by accident.
	if creds := credentials(a.cfg); creds.Configured() && deps.Files != nil {
		service := deps.Files
		verifier := a.verifier
		// A share link is the other way in, and only for a plain read: the app
		// needs a URL a Chromecast can fetch, and this is the surface it
		// already speaks. See internal/dav/signed.go.
		// Deps built by hand carry no secret, and a key from no secret would
		// be the password's alone again: one for this process instead, whose
		// links end with it.
		secret := deps.ShareSecret
		if len(secret) == 0 {
			secret = newShareSecret()
		}
		shares := auth.NewShares(creds, secret)
		// The web UI's session opens every surface, so a page can use the
		// protocols rather than grow an API of its own: see auth.Session, and
		// why the cookie counts only on a request the browser calls its own.
		sessions := auth.NewSessions(creds, auth.DefaultSessionTTL)
		playlists := music.New(deps.Database)
		calendarService := calendar.New(deps.Database)
		contactsService := contacts.New(deps.Database)
		// The library by date, read by the pages and the WebDAV mount alike
		// and kept a few seconds for both (#561).
		byDate := timeline.Memoize(deps.Database)
		a.byDate.Store(byDate)
		browser := web.Handler(web.Deps{
			Version: a.version, BuildDate: a.buildDate, Verifier: verifier, Sessions: sessions, Shares: shares,
			Passkeys: deps.Database, Owner: creds.Username,
			Files: service, Thumbs: deps.Thumbs, Index: deps.Database, Playlists: playlists, ByDate: byDate,
			Indexing: web.Indexing{
				Index: deps.Database, Interval: a.cfg.IndexInterval, Ahead: a.cfg.ThumbsAhead,
				Lookups: deps.Database, Lookup: a.cfg.MusicLookup,
				Contents: contents(deps), Semantic: a.cfg.SemanticSearch,
				People: people(deps), Faces: a.cfg.Faces,
			},
			Imports: imports(deps), Playback: a.playback(deps), TrashRetention: a.cfg.TrashRetention,
			Settings:  func() config.Values { return a.values(deps) },
			Editor:    editor(deps),
			Zones:     config.Zones(),
			Calendars: calendarService,
			Contacts:  contactsService,
			Started:   a.started,
			Database:  a.cfg.Database.Scheme,
			Storage:   a.cfg.Storage.Scheme,
			Sweep:     a.lastSweep,
			System:    a.system,
			Backup:    a.lastBackup,
			SFTPKey:   a.sftpFingerprint,
		})

		// Every protocol surface is behind the same realm and the same
		// throttle -- it is the same credentials, and a second budget of
		// guesses would be a second way in -- and the session opens each of
		// them for the UI's own pages (#234).
		guard := func(h http.Handler) http.Handler {
			return auth.Session(sessions, auth.Basic(auth.Realm, verifier, h))
		}
		// One URL, two protocols, split by method (#279): a WebDAV method is
		// the collection's, everything else the browser's. The browser half is
		// the handler mounted at "/" below -- it already routes every prefix
		// and is handed the whole path. A signed link needs no wrapper here:
		// it authorises GET and HEAD, which are the browser's side of the
		// split, and the page that verifies it is the one that serves them.
		collection := func(h http.Handler) http.Handler { return davOrBrowser(dav.Bounded(0, guard(h)), browser) }

		locks := deps.Locks
		if locks == nil {
			locks = dav.NewLocks()
		}
		mux.Handle(filesPrefix, collection(dav.HandlerWithLocks(filesPrefix, service, deps.Database, locks)))
		// tus is the one surface with no browser half.
		mux.Handle(tusPrefix, guard(tus.Handler(tusPrefix, filesPrefix, service)))
		// The same verifier, deliberately. Subsonic authenticates per request
		// from the query string rather than through auth.Basic, and a second
		// NewThrottle here would give an attacker a second budget of guesses at
		// the one password this server has.
		// Thumbnails are made from the blob store and kept in it, so the
		// generator takes the store directly: a derived object has no database
		// row and never will.
		thumbs := deps.Thumbs
		// Subsonic authenticates per request from the query string rather
		// than through auth.Basic, so it takes the session alone and the
		// verifier itself.
		mux.Handle(subsonicPrefix, auth.Session(sessions,
			subsonic.Handler(subsonicPrefix, a.version, verifier, deps.Database, service, playlists, thumbs, transcoder(deps))))
		// The generated collections, each one address and two protocols: the
		// .m3u8 and the page it describes (#203), the library by tag whose
		// browser half is the music pages (#279), what has been deleted beside
		// the collections it was deleted from (#323), and what a camera made
		// by date -- the same handler over the same tree with a different kind
		// in it (#213, #215). Every one's byte-serving half is the browser's.
		mux.Handle(playlistsPrefix, collection(dav.Playlists(playlistsPrefix, filesPrefix, playlists)))
		mux.Handle(musicPrefix, collection(dav.Music(musicPrefix, filesPrefix, deps.Database)))
		mux.Handle(trashPrefix, collection(dav.Trash(trashPrefix, filesPrefix, service)))
		mux.Handle(photosPrefix, collection(dav.ByDate(photosPrefix, filesPrefix, byDate, db.KindImage)))
		mux.Handle(videosPrefix, collection(dav.ByDate(videosPrefix, filesPrefix, byDate, db.KindVideo)))
		// The people the faces are grouped into (#519), empty while faces are
		// off; the pages at the same addresses are the browser half.
		mux.Handle(peoplePrefix, collection(dav.People(peoplePrefix, filesPrefix, deps.Database,
			func() bool { return a.values(deps).Faces })))
		// Calendars have no browser half, so nothing splits them by method.
		// The redirect asks for no credentials: it says where to look and
		// nothing about what is there, and it keeps the method, which is a
		// PROPFIND when a client is discovering.
		// Both spellings, or the mux answers the bare one with a redirect that a
		// client follows as a GET rather than the PROPFIND it was.
		// One address and two protocols like the collections above, with one
		// difference: GET of an object stays CalDAV's, since a client fetches
		// an .ics that way and the browser half has no page for one event.
		calendars := collectionOrBrowser(calendarsPrefix, dav.Bounded(dav.MaxObject, guard(dav.CalDAV(calendarsPrefix, calendarService))), browser)
		mux.Handle(calendarsPrefix, calendars)
		mux.Handle(strings.TrimSuffix(calendarsPrefix, "/"), calendars)
		mux.Handle(wellKnownCalDAV, http.RedirectHandler(calendarsPrefix, http.StatusPermanentRedirect))
		// Address books are calendars' twin, and so is their browser half:
		// an address book is a page, and a contact stays the vCard (#423).
		addressBooks := collectionOrBrowser(contactsPrefix, dav.Bounded(dav.MaxObject, guard(dav.CardDAV(contactsPrefix, contactsService))), browser)
		mux.Handle(contactsPrefix, addressBooks)
		mux.Handle(strings.TrimSuffix(contactsPrefix, "/"), addressBooks)
		mux.Handle(wellKnownCardDAV, http.RedirectHandler(contactsPrefix, http.StatusPermanentRedirect))

		// The browser surface, at the root, so everything the prefixes above did
		// not claim is a page rather than a bare 404 -- and in front of it, the
		// collection the whole server is (#279): a WebDAV method at the origin
		// is answered by a synthetic listing of the mounts below it, which is
		// also what the Windows redirector probes before it will mount anything
		// at all (#281).
		mux.Handle("/", collection(dav.Root("/", dav.Searchable("/", filesPrefix, deps.Database), shares.Key(),
			"calendars", "contacts", "files", "music", "people", "photos", "playlists", "trash", "videos")))
	}
	// The log is outside the compression so that the bytes it counts are the
	// bytes that went out rather than the ones the handler wrote, and the
	// recover outside both so that a panic in either is caught too.
	hsts := func() bool { return a.values(deps).HSTS }
	return recoverPanics(logRequests(compress(identify(a.version, privateByDefault(strictTransport(hsts, mux))))))
}

// Server applies the timeout policy. Separate from Run so the policy itself can
// be asserted -- see TestServerTimeouts.
func (a *App) Server(deps Deps) *http.Server {
	return &http.Server{
		Addr:              a.cfg.Addr,
		Handler:           a.Handler(deps),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// WriteTimeout is deliberately left at zero: media streaming responses
		// are long-lived and a blanket write deadline would cut them off
		// mid-file. Slowloris is covered by ReadHeaderTimeout instead.
	}
}

// Run serves until ctx is cancelled, then drains in-flight requests. Signal
// handling belongs to the caller, which keeps Run testable with a plain
// cancellable context.
func (a *App) Run(ctx context.Context) error {
	if a.listener != nil {
		defer func() { _ = a.listener.Close() }()
	}
	holdTheHeap(media.MemoryLimit(os.DirFS("/")))
	deps, err := a.open(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err := deps.Close(); err != nil {
			slog.Error("closing backends", "err", err)
		}
	}()

	// Background work is a goroutine in this process, not a queue somewhere
	// else. It stops with the context and is waited for before Run returns, so
	// a shutdown never leaves a half-finished sweep behind.
	var background sync.WaitGroup
	start := func(task string, loop func(context.Context, Deps)) {
		background.Add(1)
		go func() {
			defer background.Done()
			keepRunning(ctx, task, restartPause, func() { loop(ctx, deps) })
		}()
	}
	// Every loop starts whatever its setting says, and one that is off
	// waits for the setting to change rather than not being there (#397).
	start("collecting orphan blobs", a.collectPeriodically)
	start("naming where photographs were taken", a.namePlaces)
	if deps.Files != nil && deps.Scratch != "" {
		start("backing up the database", a.backupPeriodically)
	}
	if deps.Indexer != nil {
		start("indexing media", a.indexPeriodically)
	}
	if a.level != nil && deps.Settings != nil {
		start("following the log level", a.followLogLevel)
	}
	if deps.Incoming != nil {
		start("importing what arrived on disk", a.importPeriodically)
	}
	if deps.Lookup != nil {
		start("looking up music metadata", a.lookupPeriodically)
	}
	if credentials(a.cfg).Configured() && deps.Files != nil && deps.Database != nil {
		a.loadSFTPFingerprint(ctx, deps)
		start("serving SFTP", a.serveSFTP)
	}
	defer background.Wait()

	srv := a.Server(deps)
	if a.listener != nil {
		srv.Addr = a.listener.Addr().String()
	}
	errc := make(chan error, 1)
	go func() {
		// uid/gid are logged so the container smoke tests can assert the
		// *runtime* user: distroless has no shell to run `id` in.
		slog.Info("stratus listening",
			"version", a.version, "addr", srv.Addr, "data_dir", a.cfg.DataDir,
			"uid", os.Getuid(), "gid", os.Getgid())
		serve := srv.ListenAndServe
		if a.listener != nil {
			serve = func() error { return srv.Serve(a.listener) }
		}
		if err := serve(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		slog.Info("shutting down")
		// A fresh context on purpose, not an oversight: ctx is already cancelled
		// -- that is why we are here -- so deriving from it would abort every
		// in-flight request immediately and defeat the graceful drain.
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		return srv.Shutdown(shutdownCtx) //nolint:contextcheck // deliberately not the cancelled parent
	}
}

// transcoder is deps.Transcoder as the interface Subsonic takes, and a nil
// interface rather than a nil pointer inside one when there is none: the
// adapter checks for nil to decide whether to offer transcoding at all.
func transcoder(deps Deps) subsonic.Transcoder {
	if deps.Transcoder == nil {
		return nil
	}
	return deps.Transcoder
}

// imports is what the status page reports the import folder from, and nil when
// there is no folder. A nil interface rather than a nil pointer inside one, for
// the reason transcoder gives.
func imports(deps Deps) web.Imports {
	if deps.Incoming == nil {
		return nil
	}
	return deps.Incoming
}

// playback is what the web UI plays, streams as HLS and transcodes with: the
// media rows and the transcoder, or nothing at all when there is no
// transcoder.
func (a *App) playback(deps Deps) web.Playback {
	if deps.Transcoder == nil || deps.Database == nil {
		return web.Playback{}
	}
	v := web.Playback{Media: deps.Database, Segments: deps.Transcoder, Transcode: deps.Transcoder}
	// A nil interface rather than a nil pointer inside one, for the reason
	// transcoder gives.
	if deps.Encoder != nil {
		v.Encoded = deps.Encoder
		v.Encodes = func() bool {
			on, _ := videoEncoding(a.values(deps).VideoTranscode, runtime.GOMAXPROCS(0))
			return on
		}
	}
	return v
}

// davOrBrowser sends a request to the WebDAV handler or to the browser one,
// by method.
//
// The methods a browser can produce go to the pages; everything else is
// WebDAV's. PUT and DELETE are on the WebDAV side without ambiguity because
// the UI uploads and deletes with a form POST, and OPTIONS is there so that
// what a client is told about the resource comes from the half that speaks
// the protocol.
//
// It lives here because inbound adapters do not import each other, which is
// the same reason hlsOr does, and because deciding which protocol a request
// is in is wiring rather than either adapter's business.
// editor is the settings page's service, and a nil interface rather than a
// nil pointer inside one when there is none, for the reason transcoder gives.
func editor(deps Deps) web.SettingsEditor {
	if deps.Settings == nil {
		return nil
	}
	return deps.Settings
}

// collectionOrBrowser is davOrBrowser for /calendars/ and /contacts/ (#111,
// #423): a GET of a collection is the page, and a GET of a member -- the third
// segment below the prefix -- is the .ics or the .vcf a client asked for.
func collectionOrBrowser(prefix string, dav, browser http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest := strings.Trim(strings.TrimPrefix(r.URL.Path, strings.TrimSuffix(prefix, "/")), "/")
		member := strings.Count(rest, "/") >= 2
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !member {
			browser.ServeHTTP(w, r)
			return
		}
		dav.ServeHTTP(w, r)
	})
}

func davOrBrowser(dav, browser http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodPost:
			browser.ServeHTTP(w, r)
		default:
			dav.ServeHTTP(w, r)
		}
	})
}

// contents is the search by content as the web UI takes it, and a nil
// interface rather than a nil pointer in one when there is none.
func people(deps Deps) web.People {
	if deps.Faces == nil {
		return nil
	}
	return deps.Faces
}

func contents(deps Deps) web.Contents {
	if deps.Semantic == nil {
		return nil
	}
	return deps.Semantic
}
