package app

import (
	"context"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/config"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/files/filestest"
)

// freePort is a port nothing was listening on a moment ago. The window before
// the loop binds it is the one WithListener exists to avoid for HTTP; here the
// loop binds by itself, which is what is under test.
func freePort(t *testing.T) int {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port
}

func answers(ctx context.Context, addr string) bool {
	d := net.Dialer{Timeout: 200 * time.Millisecond}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	defer func() { _ = c.Close() }()
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	banner := make([]byte, 7)
	n, _ := c.Read(banner)
	return string(banner[:n]) == "SSH-2.0"
}

// TestSFTPFollowsItsSetting is #642's switch: no port while it is off, a port
// as soon as it is on, gone again when it is off -- and the same host key the
// next time the server starts on the same database.
func TestSFTPFollowsItsSetting(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)
	s := liveSettings(t, meta)
	port := freePort(t)
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if err := s.Set(t.Context(), "STRATUS_SFTP_PORT", strconv.Itoa(port)); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Addr: "127.0.0.1:0", Username: "edu", Password: "secret"}
	a := New(cfg, "test", "2026-01-01T09:30:00Z")
	deps := Deps{Settings: s, Database: meta, Files: files.New(blobs, meta)}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		a.serveSFTP(ctx, deps)
		close(done)
	}()

	time.Sleep(50 * time.Millisecond)
	if answers(t.Context(), addr) {
		t.Fatal("SFTP answered while the setting was off")
	}
	if a.sftpFingerprint() != "" {
		t.Error("a host key was made while SFTP had never been on")
	}

	if err := s.Set(t.Context(), "STRATUS_SFTP", "on"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "SFTP answering once it was turned on", func() bool { return answers(t.Context(), addr) })
	fingerprint := a.sftpFingerprint()
	if fingerprint == "" {
		t.Fatal("no fingerprint for the page once a key was made")
	}

	if err := s.Set(t.Context(), "STRATUS_SFTP", "off"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "SFTP going away once it was turned off", func() bool { return !answers(t.Context(), addr) })

	cancel()
	<-done

	again := New(cfg, "test", "2026-01-01T09:30:00Z")
	again.loadSFTPFingerprint(t.Context(), deps)
	if got := again.sftpFingerprint(); got != fingerprint {
		t.Errorf("after a restart the fingerprint is %q, want %q", got, fingerprint)
	}
}

// TestSFTPOnATakenPortWaitsForTheNextChange: a port somebody else holds is
// logged and left, the server goes on, and the next change tries again.
func TestSFTPOnATakenPortWaitsForTheNextChange(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)
	s := liveSettings(t, meta)
	var lc net.ListenConfig
	taken, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	if err = s.Set(t.Context(), "STRATUS_SFTP_PORT", strconv.Itoa(taken.Addr().(*net.TCPAddr).Port)); err != nil {
		t.Fatal(err)
	}
	if err = s.Set(t.Context(), "STRATUS_SFTP", "on"); err != nil {
		t.Fatal(err)
	}
	a := New(config.Config{Addr: "127.0.0.1:0", Username: "edu", Password: "secret"}, "test", "2026-01-01T09:30:00Z")
	deps := Deps{Settings: s, Database: meta, Files: files.New(blobs, meta)}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		a.serveSFTP(ctx, deps)
		close(done)
	}()

	time.Sleep(50 * time.Millisecond)
	free := freePort(t)
	if err = s.Set(t.Context(), "STRATUS_SFTP_PORT", strconv.Itoa(free)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "SFTP answering on the port it moved to", func() bool {
		return answers(t.Context(), net.JoinHostPort("127.0.0.1", strconv.Itoa(free)))
	})
	cancel()
	<-done
}

// TestABadHostKeyKeepsSFTPShut: a configured key that does not parse opens no
// port and shows no fingerprint, and the server goes on without it.
func TestABadHostKeyKeepsSFTPShut(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)
	s := liveSettings(t, meta)
	port := freePort(t)
	if err := s.Set(t.Context(), "STRATUS_SFTP_PORT", strconv.Itoa(port)); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(t.Context(), "STRATUS_SFTP", "on"); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Addr: "no port here", Username: "edu", Password: "secret", SFTPHostKey: "not a key"}
	a := New(cfg, "test", "2026-01-01T09:30:00Z")
	deps := Deps{Settings: s, Database: meta, Files: files.New(blobs, meta)}

	a.loadSFTPFingerprint(t.Context(), deps)
	if _, ok := a.startSFTP(t.Context(), deps, "edu", port); ok {
		t.Error("SFTP started with a host key that does not parse")
	}
	if a.sftpFingerprint() != "" {
		t.Error("a fingerprint for a key that does not parse")
	}

	// And an address with no host in it listens on every interface.
	a = New(config.Config{Addr: "no port here", Username: "edu", Password: "secret"}, "test", "2026-01-01T09:30:00Z")
	run, ok := a.startSFTP(t.Context(), deps, "edu", port)
	if !ok {
		t.Fatal("SFTP did not start")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	run(ctx)
}
