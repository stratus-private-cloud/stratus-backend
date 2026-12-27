package web_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage/storagetest"
)

// unzipped reads an answer as a zip: every entry by its name, with its bytes,
// a folder's being empty.
func unzipped(t *testing.T, rec *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("answer = %d %q, want a zip", rec.Code, rec.Header().Get("Content-Type"))
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatalf("the answer is not a zip: %v", err)
	}
	got := map[string]string{}
	for _, f := range zr.File {
		body, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(body)
		if err != nil {
			t.Fatalf("reading %s: %v", f.Name, err)
		}
		got[f.Name] = string(raw)
	}
	return got
}

func TestAFolderDownloadsAsAZip(t *testing.T) {
	t.Parallel()
	h, s := browser(t)
	mkdir(t, s, "album")
	mkdir(t, s, "album/raw")
	mkdir(t, s, "album/empty")
	write(t, s, "album/one.txt", "one")
	write(t, s, "album/raw/two.txt", "two")
	write(t, s, "album/Édith & co.txt", "three")
	write(t, s, "top.txt", "top")
	cookie := signIn(t, h)

	has(t, get(t, h, "/files/album", cookie).Body.String(), `href="/files/album?zip"`)

	rec := get(t, h, "/files/album?zip", cookie)
	want := map[string]string{
		"album/": "", "album/empty/": "", "album/raw/": "",
		"album/one.txt": "one", "album/raw/two.txt": "two", "album/Édith & co.txt": "three",
	}
	if got := unzipped(t, rec); !maps.Equal(got, want) {
		t.Errorf("the zip holds %v, want %v", got, want)
	}
	if got := rec.Header().Get("Content-Disposition"); got != `attachment; filename=album.zip` {
		t.Errorf("Content-Disposition = %q", got)
	}

	// The top has no name of its own, and holds everything.
	if got := unzipped(t, get(t, h, "/files/?zip", cookie)); got["files/top.txt"] != "top" || got["files/album/one.txt"] != "one" {
		t.Errorf("the whole tree zipped as %v", got)
	}
	// A file is a file whatever is asked of it.
	if got := get(t, h, "/files/top.txt?zip", cookie).Body.String(); got != "top" {
		t.Errorf("a file asked for as a zip = %q", got)
	}
	if rec := get(t, h, "/files/album?zip"); rec.Code == http.StatusOK {
		t.Error("a folder was zipped for nobody")
	}
}

func TestASharedFolderDownloadsAsAZipAndNoOtherDoes(t *testing.T) {
	t.Parallel()
	h, s, _ := browserOver(t)
	mkdir(t, s, "album")
	mkdir(t, s, "album/raw")
	write(t, s, "album/raw/two.txt", "two")
	mkdir(t, s, "album2")
	write(t, s, "album2/other.txt", "not shared")

	link := linkTo(t, h, "album", "never")
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	k := url.Values{"k": {u.Query().Get("k")}}.Encode()

	has(t, get(t, h, link).Body.String(), `href="/files/album?zip&amp;`+k[:2])
	if got := unzipped(t, get(t, h, "/files/album?zip&"+k)); got["album/raw/two.txt"] != "two" {
		t.Errorf("the shared folder zipped as %v", got)
	}
	if got := unzipped(t, get(t, h, "/files/album/raw?zip&"+k)); got["raw/two.txt"] != "two" {
		t.Errorf("a folder under the share zipped as %v", got)
	}
	for _, refused := range []string{"/files/?zip&", "/files/album2?zip&"} {
		if rec := get(t, h, refused+k); rec.Code != http.StatusForbidden {
			t.Errorf("%s = %d, want 403", refused, rec.Code)
		}
	}
}

// TestAZipWalksPastOnePage: the tree is read a page of children at a time, and
// a folder bigger than one is whole in the archive.
func TestAZipWalksPastOnePage(t *testing.T) {
	t.Parallel()
	h, s := browser(t)
	mkdir(t, s, "roll")
	const photos = 501
	for i := range photos {
		write(t, s, fmt.Sprintf("roll/%04d.txt", i), "x")
	}
	if got := unzipped(t, get(t, h, "/files/roll?zip", signIn(t, h))); len(got) != photos+1 {
		t.Errorf("the zip holds %d entries, want %d and the folder", len(got), photos)
	}
}

// TestAZipThatCannotBeFinishedIsCutShort: with the answer already going out
// there is no status to fail with, so the connection is what says it.
func TestAZipThatCannotBeFinishedIsCutShort(t *testing.T) {
	t.Parallel()
	blobs, meta := backends(t)
	working := files.New(blobs, meta)
	mkdir(t, working, "album")
	write(t, working, "album/one.txt", "one")

	h := handlerOver(t, files.New(storagetest.FailOn(t, blobs, "Get"), meta), blobs, meta)
	cookie := signIn(t, h)
	defer func() {
		if err, _ := recover().(error); !errors.Is(err, http.ErrAbortHandler) {
			t.Errorf("the handler ended with %v, want the connection aborted", err)
		}
	}()
	rec := get(t, h, "/files/album?zip", cookie)
	t.Errorf("the handler returned %d and a zip of %d bytes", rec.Code, rec.Body.Len())
}
