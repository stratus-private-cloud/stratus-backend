package tus_test

import (
	"net/http"
	"testing"

	"github.com/stratus-private-cloud/stratus-backend/internal/auth"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/files/filestest"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage/storagetest"
	"github.com/stratus-private-cloud/stratus-backend/internal/tus"
)

// TestAStoreThatIsDownIsAWait (#609): B2 answering 503 is somebody else's
// outage, so a PATCH is told to come back rather than that it failed, and a
// client that honours Retry-After resumes where it was.
func TestAStoreThatIsDownIsAWait(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)
	down := storagetest.FailOn(t, blobs, "AppendUpload").As(storage.ErrUnavailable)
	service := files.New(down, meta)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tus.Handler(prefix, filesPrefix, service).ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), owner)))
	})
	location := create(t, h, "files/notes.txt", 5)

	rec := do(t, h, http.MethodPatch, location, "hello",
		"Upload-Offset", "0", "Content-Type", "application/offset+octet-stream")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("PATCH into a store that is down = %d, want 503: %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("the 503 does not say when to come back")
	}
}
