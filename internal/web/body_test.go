package web_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// counted says how much of it was read, so a test can tell a body refused
// from one swallowed and then refused.
type counted struct {
	r    io.Reader
	read int
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += n
	return n, err
}

// TestAFormHasACeiling is #662: nothing capped a form, and the login reads
// one before there is a session -- as multipart, 32 MB of it held in memory
// and the rest spilled to disk, for anybody who asked.
func TestAFormHasACeiling(t *testing.T) {
	t.Parallel()
	h := newHandler(t, nil)
	const boundary = "x"
	huge := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"username\"\r\n\r\n" +
		strings.Repeat("a", 8<<20) + "\r\n--" + boundary + "--\r\n"

	for name, sized := range map[string]bool{"a length that says so": true, "no length at all": false} {
		body := &counted{r: strings.NewReader(huge)}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/login", body)
		req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		if !sized {
			req.ContentLength = -1
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("%s: POST /login with 8 MiB = %d, want 413", name, rec.Code)
		}
		if body.read > 2<<20 {
			t.Errorf("%s: read %d bytes of a form that was too large", name, body.read)
		}
	}
}

// TestAnUploadHasNoCeiling: the two forms that carry a file are streamed into
// the store, and the ceiling is not theirs.
func TestAnUploadHasNoCeiling(t *testing.T) {
	t.Parallel()
	h := newHandler(t, nil)
	cookie := signIn(t, h)
	film := strings.Repeat("f", 3<<20)

	if rec := upload(t, h, "/files/", cookie, "film.bin", film); rec.Code != http.StatusSeeOther {
		t.Fatalf("uploading 3 MiB = %d, want it taken: %s", rec.Code, rec.Body)
	}
	if rec := upload(t, h, "/share-target", cookie, "shared.bin", film); rec.Code != http.StatusSeeOther {
		t.Fatalf("sharing 3 MiB = %d, want it taken: %s", rec.Code, rec.Body)
	}
}
