package dav_test

import (
	"net/http"
	"testing"

	"github.com/stratus-private-cloud/stratus-backend/internal/dav"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/files/filestest"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage/storagetest"
)

// TestAStoreThatIsDownIsAWait (#609): a PUT into a store that answered 503 is
// a 503 that says when to come back, which every WebDAV client retries, and
// not the 500 that tells it the server is broken.
func TestAStoreThatIsDownIsAWait(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)
	down := storagetest.FailOn(t, blobs, "Put").As(storage.ErrUnavailable)
	h := withUser(dav.Handler(prefix, files.New(down, meta), meta), "edu")

	rec := do(t, h, http.MethodPut, "/files/notes.txt", "hello")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("PUT into a store that is down = %d, want 503: %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Retry-After") != storage.RetryAfter {
		t.Errorf("Retry-After = %q, want %q", rec.Header().Get("Retry-After"), storage.RetryAfter)
	}
}
