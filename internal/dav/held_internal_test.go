package dav

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// An answer too big to keep goes out as the library wrote it, whole and once,
// rather than being held however large it is (#676).
func TestAnAnswerTooBigToKeepIsPassedThrough(t *testing.T) {
	t.Parallel()

	chunk := strings.Repeat("x", 10)
	for name, tc := range map[string]struct {
		limit  int
		passed bool
	}{
		"within the limit": {limit: 30, passed: false},
		"past the limit":   {limit: 25, passed: true},
	} {
		out := httptest.NewRecorder()
		h := &held{to: out, limit: tc.limit}
		h.Header().Set("Content-Type", "application/xml")
		h.WriteHeader(http.StatusMultiStatus)
		for range 3 {
			if _, err := h.Write([]byte(chunk)); err != nil {
				t.Fatal(err)
			}
		}

		if h.passed != tc.passed {
			t.Fatalf("%s: passed = %v", name, h.passed)
		}
		if !tc.passed {
			if out.Body.Len() != 0 || h.body.Len() != 30 {
				t.Errorf("%s: %d bytes sent and %d kept, want all 30 kept", name, out.Body.Len(), h.body.Len())
			}
			continue
		}
		if out.Code != http.StatusMultiStatus || out.Header().Get("Content-Type") != "application/xml" {
			t.Errorf("%s: sent %d %q", name, out.Code, out.Header().Get("Content-Type"))
		}
		if got := out.Body.String(); got != strings.Repeat(chunk, 3) {
			t.Errorf("%s: sent %q", name, got)
		}
	}
}

// And propfindExtras leaves such an answer alone instead of answering twice.
func TestPropfindExtrasLeavesAPassedAnswerAlone(t *testing.T) {
	t.Parallel()

	big := `<?xml version="1.0"?><multistatus xmlns="DAV:">` + strings.Repeat(" ", heldLimit) + `</multistatus>`
	library := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte(big))
	})
	body := `<propfind xmlns="DAV:"><prop><sync-token/></prop></propfind>`
	r := httptest.NewRequestWithContext(t.Context(), "PROPFIND", "/calendars/edu/default/", strings.NewReader(body))
	out := httptest.NewRecorder()

	propfindExtras(out, r, library, []xml.Name{propSyncToken},
		func(*http.Request, string) (map[xml.Name]string, error) {
			t.Error("values were asked for an answer that was already sent")
			return nil, nil
		})

	if out.Code != http.StatusMultiStatus || out.Body.Len() != len(big) {
		t.Errorf("sent %d with %d bytes, want 207 with %d", out.Code, out.Body.Len(), len(big))
	}
}
