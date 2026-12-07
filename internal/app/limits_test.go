package app_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stratus-private-cloud/stratus-backend/internal/app"
	"github.com/stratus-private-cloud/stratus-backend/internal/dav"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/files/filestest"
)

// TestBodiesAreBounded is #631: what the server reads whole has a ceiling, and
// a file PUT, which is streamed, does not.
func TestBodiesAreBounded(t *testing.T) {
	t.Parallel()
	blobs, meta := filestest.Backends(t)
	const password = "an example password"
	cfg := runConfig(t, map[string]string{"STRATUS_USERNAME": "edu", "STRATUS_PASSWORD": password})
	h := app.New(cfg, "test", "2026-01-01T09:30:00Z").Handler(app.Deps{
		Storage: blobs, Database: meta, Files: files.New(blobs, meta),
	})
	send := func(method, target string, body []byte) int {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), method, target, bytes.NewReader(body))
		req.SetBasicAuth("edu", password)
		req.Header.Set("Depth", "1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	// Valid XML up to the end, so only its length can be what is refused.
	oversized := func(n int) []byte {
		return []byte(`<?xml version="1.0"?><!--` + strings.Repeat("x", n) + `-->`)
	}

	// The calendar is made on first look, and the REPORT has to reach it.
	if code := send("PROPFIND", "/calendars/edu/", nil); code != http.StatusMultiStatus {
		t.Fatalf("home set = %d", code)
	}
	if code := send("REPORT", "/calendars/edu/default/", oversized(dav.MaxRequestBody)); code != http.StatusRequestEntityTooLarge {
		t.Errorf("an oversized calendar REPORT = %d, want 413", code)
	}
	if code := send("REPORT", "/contacts/edu/contacts/", oversized(dav.MaxRequestBody)); code != http.StatusRequestEntityTooLarge {
		t.Errorf("an oversized address book REPORT = %d, want 413", code)
	}
	if code := send("PROPFIND", "/files/", oversized(dav.MaxRequestBody)); code < 400 || code >= 500 {
		t.Errorf("an oversized PROPFIND = %d, want a refusal", code)
	}
	if code := send(http.MethodPut, "/calendars/edu/default/big.ics", oversized(dav.MaxObject)); code < 400 || code >= 500 {
		t.Errorf("an oversized event = %d, want a refusal", code)
	}
	if code := send(http.MethodPut, "/files/big.bin", make([]byte, 2*dav.MaxRequestBody)); code != http.StatusCreated {
		t.Errorf("a file PUT past the XML ceiling = %d, want 201", code)
	}
}

// TestHSTS is the other half of #631: sent over HTTPS, as a proxy reports it
// too, never over plain HTTP, and not at all when it is turned off.
func TestHSTS(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, setting, proto string
		want                 bool
	}{
		{"https by default", "", "https", true},
		{"plain http", "", "", false},
		{"turned off", "off", "https", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cfg := runConfig(t, map[string]string{"STRATUS_HSTS": c.setting})
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil)
			if c.proto != "" {
				req.Header.Set("X-Forwarded-Proto", c.proto)
			}
			rec := httptest.NewRecorder()
			app.New(cfg, "test", "2026-01-01T09:30:00Z").Handler(app.Deps{}).ServeHTTP(rec, req)
			if got := rec.Header().Get("Strict-Transport-Security"); (got != "") != c.want {
				t.Errorf("Strict-Transport-Security = %q, want it sent: %v", got, c.want)
			}
		})
	}
}
