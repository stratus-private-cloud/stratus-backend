package app

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/auth"
	"github.com/stratus-private-cloud/stratus-backend/internal/config"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/files/filestest"
)

// TestTheShareSecretIsMadeOnceAndKept: the links a server gave out have to
// open after a restart, and after a restore from a backup, so the secret is a
// row and the second start reads the first one's (#661).
func TestTheShareSecretIsMadeOnceAndKept(t *testing.T) {
	t.Parallel()
	_, meta := filestest.Backends(t)

	first, err := shareSecret(t.Context(), meta, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != auth.ShareSecretSize {
		t.Fatalf("the secret is %d bytes, want %d", len(first), auth.ShareSecretSize)
	}
	second, err := shareSecret(t.Context(), meta, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Error("a second start made a second secret: every link the first gave out is dead")
	}

	// A row that is not a secret is replaced rather than signed with.
	if err = meta.PutSetting(t.Context(), shareSecretSetting, "short", time.Now()); err != nil {
		t.Fatal(err)
	}
	replaced, err := shareSecret(t.Context(), meta, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(replaced) != auth.ShareSecretSize {
		t.Errorf("a malformed row was used as it was: %d bytes", len(replaced))
	}
}

// TestAClientReadsTheKeyItSignsWith is the whole of #661 from outside: the
// key is a property of the origin for whoever has the password, a link signed
// with it opens the file, and one signed the old way -- with a key anybody
// holding the password could work out, and so could test a password against
// -- does not.
func TestAClientReadsTheKeyItSignsWith(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)
	service := files.New(blobs, meta)
	if _, err := service.Write(t.Context(), "edu", "notes.txt", strings.NewReader("hello"), 5, "text/plain"); err != nil {
		t.Fatal(err)
	}
	secret, err := shareSecret(t.Context(), meta, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	const password = "an example password"
	cfg := config.Config{Username: "edu", Password: config.Secret(password)}
	h := New(cfg, "test", "2026-01-01T09:30:00Z").Handler(Deps{
		Storage: blobs, Database: meta, Files: service, ShareSecret: secret,
	})
	const ask = `<?xml version="1.0"?><D:propfind xmlns:D="DAV:" xmlns:S="https://github.com/C0piIot/stratus"><D:prop><S:share-key/></D:prop></D:propfind>`
	propfind := func(authed bool) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), "PROPFIND", "/", strings.NewReader(ask))
		req.Header.Set("Depth", "0")
		if authed {
			req.SetBasicAuth("edu", password)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := propfind(false); rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), "share-key") {
		t.Fatalf("PROPFIND with no credentials = %d %s, want 401 and no key", rec.Code, rec.Body.String())
	}
	rec := propfind(true)
	found := regexp.MustCompile(`<share-key[^>]*>([^<]+)</share-key>`).FindStringSubmatch(rec.Body.String())
	if found == nil {
		t.Fatalf("PROPFIND = %d %s, want the key", rec.Code, rec.Body.String())
	}
	shares := auth.NewShares(auth.Credentials{Username: "edu", Password: password}, secret)
	if found[1] != shares.Key() {
		t.Errorf("the key handed out is %q, want the one the server signs with", found[1])
	}

	get := func(token string) int {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/files/notes.txt?k="+token, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := get(shares.Issue("edu", "notes.txt", false, time.Time{})); code != http.StatusOK {
		t.Errorf("a link signed with the key = %d, want 200", code)
	}
	noSecret := auth.NewShares(auth.Credentials{Username: "edu", Password: password}, nil)
	if code := get(noSecret.Issue("edu", "notes.txt", false, time.Time{})); code != http.StatusForbidden {
		t.Errorf("a link signed from the credentials alone = %d, want 403", code)
	}
}
