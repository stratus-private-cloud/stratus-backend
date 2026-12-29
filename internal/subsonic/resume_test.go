package subsonic_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
)

// post drives one call the formPost way: every parameter in the body.
func post(t *testing.T, l *library, method string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, prefix+method, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	rec := httptest.NewRecorder()
	l.ServeHTTP(rec, req)
	return rec
}

// TestFormPost is the extension of that name: credentials and parameters in
// the body, a repeated one included, and the answer in the format asked for
// there.
func TestFormPost(t *testing.T) {
	t.Parallel()
	l, hunter, rotar := starredLibrary(t)
	form := url.Values{"c": {"stratus-tests"}, "u": {username}, "p": {password}, "f": {"json"}}

	save := url.Values{"id": {rotar, hunter}, "current": {hunter}, "position": {"45000"}}
	for k, v := range form {
		save[k] = v
	}
	if env := response(t, post(t, l, "savePlayQueue.view", save)); env["status"] != "ok" {
		t.Fatalf("savePlayQueue by form = %v", env)
	}
	queue, _ := response(t, post(t, l, "getPlayQueue", form))["playQueue"].(map[string]any)
	if got := names(t, queue["entry"], "title"); !same(got, []string{"Rotar", "Hunter"}) {
		t.Errorf("the queue saved by form = %v", got)
	}

	// Without credentials in the form it is a request without credentials.
	if code := errorCode(t, post(t, l, "ping", url.Values{"c": {"stratus-tests"}, "f": {"json"}})); code != 10 {
		t.Errorf("a form with no credentials = %v, want 10", code)
	}
	// A body that is not a form, and one past the limit, are refusals inside
	// an envelope like any other.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, prefix+"ping?f=json", strings.NewReader("%zz"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	l.ServeHTTP(rec, req)
	if code := errorCode(t, rec); code != 0 {
		t.Errorf("a form that does not parse = %v, want 0", code)
	}
	big := url.Values{"f": {"json"}, "pad": {strings.Repeat("x", 1<<20)}}
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, prefix+"ping?f=json", strings.NewReader(big.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	l.ServeHTTP(rec, req)
	if code := errorCode(t, rec); code != 0 {
		t.Errorf("a form past the limit = %v, want 0", code)
	}
}

// TestThePlayQueueEndToEnd is #687 over the protocol: saved by one client,
// read by another, a deleted track dropped out of it, and cleared.
func TestThePlayQueueEndToEnd(t *testing.T) {
	t.Parallel()
	l, hunter, rotar := starredLibrary(t)

	if _, present := mustOK(t, l, "getPlayQueue")["playQueue"]; present {
		t.Error("getPlayQueue answered a queue before one was saved")
	}

	call(t, l, "savePlayQueue", url.Values{"id": {rotar, hunter, rotar}, "current": {hunter}, "position": {"45000"}})
	mustOK(t, l, "star", "id", hunter)
	queue, _ := mustOK(t, l, "getPlayQueue")["playQueue"].(map[string]any)
	if got := names(t, queue["entry"], "title"); !same(got, []string{"Rotar", "Hunter", "Rotar"}) {
		t.Errorf("entries = %v", got)
	}
	for key, want := range map[string]any{
		"current": hunter, "position": float64(45000), "username": username, "changedBy": "stratus-tests",
	} {
		if queue[key] != want {
			t.Errorf("playQueue %s = %#v, want %#v", key, queue[key], want)
		}
	}
	if s, _ := queue["changed"].(string); s == "" {
		t.Error("playQueue changed is missing")
	}
	entries, _ := queue["entry"].([]any)
	if second, _ := entries[1].(map[string]any); second["starred"] == nil {
		t.Errorf("a starred track in the queue carries no star: %v", second)
	}

	// The track that was playing is deleted: it leaves, and nothing is
	// current any more.
	if err := l.meta.DeleteFile(t.Context(), username, "music/Homogenic/01 Hunter.flac"); err != nil {
		t.Fatal(err)
	}
	queue, _ = mustOK(t, l, "getPlayQueue")["playQueue"].(map[string]any)
	if got := names(t, queue["entry"], "title"); !same(got, []string{"Rotar", "Rotar"}) {
		t.Errorf("entries after a delete = %v", got)
	}
	if _, present := queue["current"]; present {
		t.Errorf("current = %v after its track was deleted", queue["current"])
	}

	mustOK(t, l, "savePlayQueue")
	if _, present := mustOK(t, l, "getPlayQueue")["playQueue"]; present {
		t.Error("getPlayQueue answered a queue after it was saved empty")
	}
}

// TestBookmarksEndToEnd: made, moved, listed with the track and deleted.
func TestBookmarksEndToEnd(t *testing.T) {
	t.Parallel()
	l, hunter, rotar := starredLibrary(t)

	list, _ := mustOK(t, l, "getBookmarks")["bookmarks"].(map[string]any)
	if items, isArray := list["bookmark"].([]any); !isArray || len(items) != 0 {
		t.Errorf("getBookmarks of nothing = %#v, want an empty array", list)
	}

	mustOK(t, l, "createBookmark", "id", hunter, "position", "1000", "comment", "the drop")
	mustOK(t, l, "createBookmark", "id", rotar, "position", "2000")
	mustOK(t, l, "createBookmark", "id", hunter, "position", "9000")

	list, _ = mustOK(t, l, "getBookmarks")["bookmarks"].(map[string]any)
	items, _ := list["bookmark"].([]any)
	if len(items) != 2 {
		t.Fatalf("getBookmarks = %v, want two", list)
	}
	first, _ := items[0].(map[string]any)
	entry, _ := first["entry"].(map[string]any)
	if first["position"] != float64(9000) || first["username"] != username || entry["title"] != "Hunter" {
		t.Errorf("the bookmark moved last = %v, want Hunter at 9000 first", first)
	}
	if _, present := first["comment"]; present {
		t.Errorf("comment = %v, want the one sent last, which was none", first["comment"])
	}

	// One on a file that has stopped being audio is kept and not listed.
	loose := l.add(t, "loose.flac", song("Loose", "Singles", "Loose", 1))
	mustOK(t, l, "createBookmark", "id", songIDOf(loose.ID), "position", "1")
	picture := song("", "", "", 0)
	picture.Kind = db.KindImage
	l.index(t, loose, picture)
	list, _ = mustOK(t, l, "getBookmarks")["bookmarks"].(map[string]any)
	if items, _ = list["bookmark"].([]any); len(items) != 2 {
		t.Errorf("getBookmarks = %v, want the two that are still tracks", items)
	}

	// Deleting twice is one deletion, and a deleted track takes its own.
	mustOK(t, l, "deleteBookmark", "id", hunter)
	mustOK(t, l, "deleteBookmark", "id", hunter)
	if err := l.meta.DeleteFile(t.Context(), username, "music/Tri Repetae/01 Rotar.flac"); err != nil {
		t.Fatal(err)
	}
	list, _ = mustOK(t, l, "getBookmarks")["bookmarks"].(map[string]any)
	if items, _ = list["bookmark"].([]any); len(items) != 0 {
		t.Errorf("getBookmarks = %v, want none left", items)
	}
}

func TestResumeRefusals(t *testing.T) {
	t.Parallel()
	l, hunter, _ := starredLibrary(t)

	tests := []struct {
		name   string
		method string
		params url.Values
		want   float64
	}{
		{"a queue with a song that is not one", "savePlayQueue", url.Values{"id": {"nonsense"}}, 70},
		{"a queue with a song that is not there", "savePlayQueue", url.Values{"id": {songIDOf(424242)}}, 70},
		{"a current that is not a song", "savePlayQueue", url.Values{"id": {hunter}, "current": {"nonsense"}}, 70},
		{"a current that is not there", "savePlayQueue", url.Values{"id": {hunter}, "current": {songIDOf(424242)}}, 70},
		{"a position that is not a number", "savePlayQueue", url.Values{"id": {hunter}, "position": {"halfway"}}, 10},
		{"a bookmark with no id", "createBookmark", url.Values{"position": {"1"}}, 10},
		{"a bookmark on what is not a song", "createBookmark", url.Values{"id": {"nonsense"}, "position": {"1"}}, 70},
		{"a bookmark on a song that is not there", "createBookmark", url.Values{"id": {songIDOf(424242)}, "position": {"1"}}, 70},
		{"a bookmark with no position", "createBookmark", url.Values{"id": {hunter}}, 10},
		{"a bookmark before the start", "createBookmark", url.Values{"id": {hunter}, "position": {"-1"}}, 10},
		{"deleting a bookmark with no id", "deleteBookmark", url.Values{}, 10},
		{"deleting a bookmark on what is not a song", "deleteBookmark", url.Values{"id": {"nonsense"}}, 70},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := call(t, l, tt.method, tt.params)
			e, _ := env["error"].(map[string]any)
			if e["code"] != tt.want {
				t.Errorf("%s %v = %v, want code %v", tt.method, tt.params, env, tt.want)
			}
		})
	}
}
