// Package sftp is the inbound adapter that serves the user's tree over SFTP
// (#642): `/files/` read and written by any SSH client, ChromeOS's Files app
// among them, with the same user name and password as every other surface.
//
// The paths are the origin's: the root is a read-only directory holding
// `files` and the generated collections beside it, so a path here is the one
// a URL is written in.
package sftp

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/stratus-private-cloud/stratus-backend/internal/auth"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
)

// idleTimeout is how long a connection may say nothing before it is closed.
// An SFTP client keeps its session open between transfers, and one left behind
// by a laptop that went to sleep would otherwise hold a goroutine for ever.
const idleTimeout = 15 * time.Minute

// Server answers SSH connections with the sftp subsystem and nothing else: no
// shell, no exec, no port forwarding.
type Server struct {
	config      *ssh.ServerConfig
	files       *files.Service
	owner       string
	collections map[string]opener
	trash       Trash
}

// New builds a server for owner's tree, authenticating against verifier --
// the same throttled one every surface shares, so a guess here counts against
// the same budget as a guess over WebDAV. ctx is what a verification runs
// under, since an SSH password callback is handed none of its own. sources
// are the generated collections served beside /files.
func New(ctx context.Context, signer ssh.Signer, verifier auth.Verifier, owner string, service *files.Service, sources Sources) *Server {
	config := &ssh.ServerConfig{
		MaxAuthTries: 3,
		PasswordCallback: func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if err := verifier.Verify(ctx, meta.User(), string(password)); err != nil {
				return nil, err
			}
			return nil, nil
		},
		ServerVersion: "SSH-2.0-Stratus",
	}
	config.AddHostKey(signer)
	return &Server{config: config, files: service, owner: owner, collections: openers(sources), trash: sources.Trash}
}

// Serve accepts on l until ctx is done, then closes l and every connection it
// accepted and returns once they have gone.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	var (
		mu    sync.Mutex
		conns = map[net.Conn]struct{}{}
		wg    sync.WaitGroup
	)
	stop := context.AfterFunc(ctx, func() {
		_ = l.Close()
		mu.Lock()
		defer mu.Unlock()
		for c := range conns {
			_ = c.Close()
		}
	})
	defer stop()
	defer wg.Wait()

	for {
		raw, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}
		c := &idleConn{Conn: raw}
		mu.Lock()
		conns[c] = struct{}{}
		mu.Unlock()
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				mu.Lock()
				delete(conns, c)
				mu.Unlock()
				_ = c.Close()
			}()
			s.serveConn(ctx, c)
		}()
	}
}

func (s *Server) serveConn(ctx context.Context, c net.Conn) {
	conn, channels, requests, err := ssh.NewServerConn(c, s.config)
	if err != nil {
		slog.DebugContext(ctx, "sftp: handshake failed", "remote", c.RemoteAddr().String(), "err", err)
		return
	}
	defer func() { _ = conn.Close() }()
	go ssh.DiscardRequests(requests)

	for ch := range channels {
		if ch.ChannelType() != "session" {
			_ = ch.Reject(ssh.UnknownChannelType, "only sessions are served here")
			continue
		}
		channel, reqs, err := ch.Accept()
		if err != nil {
			return
		}
		go s.session(ctx, channel, reqs)
	}
}

// session waits for the client to ask for the sftp subsystem, refusing
// everything else -- a shell, a command, an environment variable.
func (s *Server) session(ctx context.Context, channel ssh.Channel, reqs <-chan *ssh.Request) {
	defer func() { _ = channel.Close() }()
	for req := range reqs {
		if req.Type != "subsystem" || len(req.Payload) < 4 || string(req.Payload[4:]) != "sftp" {
			_ = req.Reply(false, nil)
			continue
		}
		_ = req.Reply(true, nil)
		go ssh.DiscardRequests(reqs)

		h := &handlers{ctx: ctx, files: s.files, owner: s.owner, collections: s.collections, trash: s.trash}
		server := sftp.NewRequestServer(channel, sftp.Handlers{FileGet: h, FilePut: h, FileCmd: h, FileList: h})
		if err := server.Serve(); err != nil && !errors.Is(err, io.EOF) {
			slog.DebugContext(ctx, "sftp: session ended", "err", err)
		}
		_ = server.Close()
		return
	}
}

// idleConn moves its read deadline forward on every read, so a connection is
// closed after idleTimeout of silence and not after idleTimeout of use.
type idleConn struct{ net.Conn }

func (c *idleConn) Read(p []byte) (int, error) {
	_ = c.SetReadDeadline(time.Now().Add(idleTimeout))
	return c.Conn.Read(p)
}
