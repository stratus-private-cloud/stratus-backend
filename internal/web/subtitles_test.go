package web_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/auth"
	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
)

// TestTheFilmHasAPoster is half of #689: the picture a listing already draws
// of a film is what the player opens on, signed like the film, and left out
// once the thumbnailer has refused it.
func TestTheFilmHasAPoster(t *testing.T) {
	t.Parallel()
	c := newCinema(t)
	f := c.film(t, "film.mkv", "gop.mkv", ac3Film)
	cookie := signIn(t, c)

	page := get(t, c, "/files/film.mkv?play", cookie).Body.String()
	if !regexp.MustCompile(` poster="/thumb/film\.mkv\?size=1200&amp;v=[^"]+&amp;k=[^"]+"`).MatchString(page) {
		t.Errorf("the player has no signed poster:\n%s", excerpt(page, "<video"))
	}

	if err := c.meta.PutThumbVerdict(t.Context(), db.ThumbVerdict{
		FileID: f.ID, State: db.ThumbRefused, BlobKey: f.BlobKey,
		Generation: files.DerivedGeneration, At: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if page = get(t, c, "/files/film.mkv?play", cookie).Body.String(); strings.Contains(page, "poster=") {
		t.Errorf("a film with no picture is offered one:\n%s", excerpt(page, "<video"))
	}
}

// TestSubtitlesBesideAFilmAreServedAsWebVTT is the other half: the .srt called
// what the film is called becomes a track at the film's own address, for the
// owner and for whoever was sent a link to the film alone.
func TestSubtitlesBesideAFilmAreServedAsWebVTT(t *testing.T) {
	t.Parallel()
	c := newCinema(t)
	c.film(t, "Film.mkv", "gop.mkv", ac3Film)
	c.film(t, "silent.mkv", "gop.mkv", ac3Film)
	write(t, c.files, "notes.txt", "hello")
	cookie := signIn(t, c)

	if page := get(t, c, "/files/Film.mkv?play", cookie).Body.String(); strings.Contains(page, "<track") {
		t.Errorf("a film with nothing beside it has a track:\n%s", excerpt(page, "<video"))
	}
	if rec := get(t, c, "/files/Film.mkv?subs", cookie); rec.Code != http.StatusNotFound {
		t.Errorf("subtitles that are not there = %d, want 404", rec.Code)
	}

	// Latin-1, CRLF and a comma in the times: an old .srt as they come.
	write(t, c.files, "film.srt", "1\r\n00:00:01,000 --> 00:00:02,500\r\nS\xed, se\xf1or \x93ya\x94\r\n")
	page := get(t, c, "/files/Film.mkv?play", cookie).Body.String()
	if !strings.Contains(page, `<track kind="subtitles" label="Subtitles" src="/files/Film.mkv?subs&amp;k=`) {
		t.Fatalf("the player has no track:\n%s", excerpt(page, "<video"))
	}
	// A folder with the right name is not subtitles, and neither is a file
	// too large to be any.
	if _, err := c.files.Mkdir(t.Context(), username, "silent.vtt"); err != nil {
		t.Fatal(err)
	}
	write(t, c.files, "silent.srt", strings.Repeat("x", 1<<20+1))
	if other := get(t, c, "/files/silent.mkv?play", cookie).Body.String(); strings.Contains(other, "<track") {
		t.Error("a film was given subtitles that are not any")
	}

	rec := get(t, c, "/files/Film.mkv?subs", cookie)
	want := "WEBVTT\n\n1\n00:00:01.000 --> 00:00:02.500\nSí, señor “ya”\n"
	if rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Errorf("the subtitles = %d, %q, want %q", rec.Code, rec.Body.String(), want)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/vtt; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}

	// A link to the film opens its subtitles and not the file they are in.
	token := auth.NewShares(credentials(), []byte("a secret for the tests")).Issue(username, "Film.mkv", false, time.Time{})
	if rec = get(t, c, "/files/Film.mkv?subs&k="+token); rec.Code != http.StatusOK {
		t.Errorf("the subtitles over a share link = %d, want 200", rec.Code)
	}
	if rec = get(t, c, "/files/film.srt?k="+token); rec.Code == http.StatusOK {
		t.Error("a link to the film opened the file beside it")
	}

	// WebVTT wins over SubRip and goes out as it is, less its byte order mark.
	write(t, c.files, "film.vtt", "\xef\xbb\xbfWEBVTT\n\n00:01.000 --> 00:02.000\nYes, sir\n")
	if got := get(t, c, "/files/Film.mkv?subs", cookie).Body.String(); got != "WEBVTT\n\n00:01.000 --> 00:02.000\nYes, sir\n" {
		t.Errorf("the .vtt = %q", got)
	}
}
