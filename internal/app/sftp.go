package app

import (
	"context"
	"log/slog"
	"net"
	"strconv"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/music"
	"github.com/stratus-private-cloud/stratus-backend/internal/sftp"
	"github.com/stratus-private-cloud/stratus-backend/internal/timeline"
)

// serveSFTP follows STRATUS_SFTP and STRATUS_SFTP_PORT (#642): the listener
// opens when the setting is on, closes when it is off and moves when the port
// changes, with no restart. A port that cannot be bound is logged and left
// until the next change, since nothing else about the server depends on it.
func (a *App) serveSFTP(ctx context.Context, deps Deps) {
	creds := credentials(a.cfg)
	var (
		port int
		stop context.CancelFunc
		done chan struct{}
	)
	halt := func() {
		if stop != nil {
			stop()
			<-done
			stop, port = nil, 0
		}
	}
	defer halt()

	for {
		changed := changes(deps)
		v := a.values(deps)
		want := 0
		if v.SFTP {
			want = v.SFTPPort
		}
		if want != port {
			halt()
			if want != 0 {
				if run, ok := a.startSFTP(ctx, deps, creds.Username, want); ok {
					serveCtx, cancel := context.WithCancel(ctx)
					stop, done, port = cancel, make(chan struct{}), want
					go func(done chan struct{}) {
						defer close(done)
						run(serveCtx)
					}(done)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
	}
}

// startSFTP binds the port and returns what serves it, or false when either
// the key or the port could not be had.
func (a *App) startSFTP(ctx context.Context, deps Deps, owner string, port int) (func(context.Context), bool) {
	signer, err := sftp.HostKey(ctx, a.cfg.SFTPHostKey.Reveal(), deps.Database, time.Now())
	if err != nil {
		slog.ErrorContext(ctx, "sftp: no host key, so not listening", "err", err)
		return nil, false
	}
	fingerprint := sftp.Fingerprint(signer)
	a.sftpKey.Store(&fingerprint)

	host, _, err := net.SplitHostPort(a.cfg.Addr)
	if err != nil {
		host = ""
	}
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		slog.ErrorContext(ctx, "sftp: cannot listen", "port", port, "err", err)
		return nil, false
	}
	slog.InfoContext(ctx, "sftp listening", "addr", l.Addr().String(), "host_key", fingerprint)
	server := sftp.New(ctx, signer, a.verifier, owner, deps.Files, a.sftpSources(deps))
	return func(ctx context.Context) {
		if err := server.Serve(ctx, l); err != nil {
			slog.ErrorContext(ctx, "sftp: stopped serving", "err", err)
		}
		slog.InfoContext(context.WithoutCancel(ctx), "sftp stopped", "port", port)
	}, true
}

// sftpSources are the generated collections SFTP serves beside /files
// (#644), read from what their WebDAV twins read: the trees by date through
// the memo the indexer tells about new files when the handler has built one.
func (a *App) sftpSources(deps Deps) sftp.Sources {
	var dates timeline.Source = deps.Database
	if memo := a.byDate.Load(); memo != nil {
		dates = memo
	}
	return sftp.Sources{
		Dates:     dates,
		Music:     deps.Database,
		People:    deps.Database,
		Faces:     func() bool { return a.values(deps).Faces },
		Trash:     deps.Files,
		Playlists: music.New(deps.Database),
	}
}

// sftpFingerprint is the host key's fingerprint for the settings page: known
// once SFTP has been on, or at startup when a key was already stored, and
// empty before either.
func (a *App) sftpFingerprint() string {
	if f := a.sftpKey.Load(); f != nil {
		return *f
	}
	return ""
}

// loadSFTPFingerprint fills in the fingerprint at startup without making a
// key, so the page can show one a previous run made while SFTP is off now.
func (a *App) loadSFTPFingerprint(ctx context.Context, deps Deps) {
	signer, err := sftp.LoadHostKey(ctx, a.cfg.SFTPHostKey.Reveal(), deps.Database)
	if err != nil {
		slog.WarnContext(ctx, "sftp: the host key cannot be read", "err", err)
		return
	}
	if signer != nil {
		fingerprint := sftp.Fingerprint(signer)
		a.sftpKey.Store(&fingerprint)
	}
}
