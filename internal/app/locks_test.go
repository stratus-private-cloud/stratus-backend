package app_test

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
)

// TestAWebDAVLockIsSeenByTus is #674 through the whole application: the lock
// one surface takes is the table the other's write asks, which only the
// wiring can get wrong.
func TestAWebDAVLockIsSeenByTus(t *testing.T) {
	t.Parallel()
	const password = "example correct horse battery staple"
	base, stop := liveServer(t, map[string]string{
		"STRATUS_USERNAME": "edu",
		"STRATUS_PASSWORD": password,
	})
	defer stop()
	upload(t, base, password, "notes.txt", []byte("hello"))

	send := func(method, target, body string, headers ...string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, base+target, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.SetBasicAuth("edu", password)
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode, resp.Header.Get("Lock-Token")
	}
	begin := func() int {
		t.Helper()
		name := base64.StdEncoding.EncodeToString([]byte("files/notes.txt"))
		status, _ := send(http.MethodPost, "/tus/", "",
			"Tus-Resumable", "1.0.0", "Upload-Length", "5", "Upload-Metadata", "filename "+name)
		return status
	}

	locked, token := send("LOCK", "/files/notes.txt", `<?xml version="1.0" encoding="utf-8"?>
<D:lockinfo xmlns:D="DAV:"><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype></D:lockinfo>`)
	if locked != http.StatusOK {
		t.Fatalf("LOCK = %d, want 200", locked)
	}
	if got := begin(); got != http.StatusLocked {
		t.Errorf("an upload onto a locked file = %d, want 423", got)
	}

	if status, _ := send("UNLOCK", "/files/notes.txt", "", "Lock-Token", token); status != http.StatusNoContent {
		t.Fatalf("UNLOCK = %d, want 204", status)
	}
	if got := begin(); got != http.StatusCreated {
		t.Errorf("an upload once the lock is given back = %d, want 201", got)
	}
}
