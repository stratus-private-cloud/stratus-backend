package sftp_test

import (
	"errors"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/music"
)

// put writes body at p through the file layer and files it as kind, as the
// indexer would have.
func (f fixture) put(t *testing.T, p, body string, m db.Media) db.File {
	t.Helper()
	if i := strings.LastIndex(p, "/"); i > 0 {
		if _, err := f.files.Mkdir(t.Context(), owner, p[:i]); err != nil && !errors.Is(err, db.ErrConflict) {
			t.Fatal(err)
		}
	}
	file, err := f.files.Write(t.Context(), owner, p, strings.NewReader(body), int64(len(body)), "")
	if err != nil {
		t.Fatal(err)
	}
	m.FileID, m.IndexedAt, m.Version = file.ID, time.Now(), 1
	if err = f.meta.PutMedia(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	return file
}

func readAll(t *testing.T, f fixture, p string) string {
	t.Helper()
	c := f.client(t)
	r, err := c.Open(p)
	if err != nil {
		t.Fatalf("Open %s: %v", p, err)
	}
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func names(t *testing.T, f fixture, p string) string {
	t.Helper()
	entries, err := f.client(t).ReadDir(p)
	if err != nil {
		t.Fatalf("ReadDir %s: %v", p, err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return strings.Join(out, " ")
}

func TestThePhotographsAreFoldersByDate(t *testing.T) {
	t.Parallel()
	f := serve(t)
	june := time.Date(2024, 6, 15, 10, 0, 0, 0, time.UTC)
	f.put(t, "camera/IMG_1.jpg", "a photograph", db.Media{Kind: db.KindImage, TakenAt: june})
	f.put(t, "camera/clip.mp4", "a film", db.Media{Kind: db.KindVideo, TakenAt: june})

	if got := names(t, f, "/photos"); got != "2024" {
		t.Errorf("/photos = %q", got)
	}
	if got := names(t, f, "/photos/2024/06"); got != "IMG_1.jpg" {
		t.Errorf("/photos/2024/06 = %q", got)
	}
	if got := names(t, f, "/videos/2024/06"); got != "clip.mp4" {
		t.Errorf("/videos/2024/06 = %q", got)
	}
	if got := readAll(t, f, "/photos/2024/06/IMG_1.jpg"); got != "a photograph" {
		t.Errorf("read %q", got)
	}
	st, err := f.client(t).Stat("/photos/2024/06/IMG_1.jpg")
	if err != nil || st.Size() != int64(len("a photograph")) || st.IsDir() {
		t.Errorf("Stat = %v, %v", st, err)
	}
	if _, err = f.client(t).Stat("/photos/1999"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Stat of a year with nothing = %v, want not exist", err)
	}
}

func TestTheMusicIsFoldersByTagAndThePlaylistsAreFiles(t *testing.T) {
	t.Parallel()
	f := serve(t)
	track := f.put(t, "music/one.flac", "the bytes", db.Media{
		Kind: db.KindAudio, Artist: "AC/DC", AlbumArtist: "AC/DC", Album: "Live", Title: "One",
	})
	if _, err := music.New(f.meta).Create(t.Context(), owner, "Mix", []int64{track.ID}); err != nil {
		t.Fatal(err)
	}

	if got := names(t, f, "/music"); got != "AC_DC" {
		t.Errorf("/music = %q", got)
	}
	if got := readAll(t, f, "/music/AC_DC/Live/"+names(t, f, "/music/AC_DC/Live")); got != "the bytes" {
		t.Errorf("track read %q", got)
	}
	if got := names(t, f, "/playlists"); got != "Mix.m3u8" {
		t.Errorf("/playlists = %q", got)
	}
	body := readAll(t, f, "/playlists/Mix.m3u8")
	if !strings.Contains(body, "/files/music/one.flac") {
		t.Errorf("playlist = %q, want an entry under /files", body)
	}
	st, err := f.client(t).Stat("/playlists/Mix.m3u8")
	if err != nil || st.Size() != int64(len(body)) {
		t.Errorf("Stat = %v, %v, want the size the read returns", st, err)
	}
	if _, err = f.client(t).Open("/playlists/Nothing.m3u8"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Open of no playlist = %v", err)
	}
	if _, err = f.client(t).ReadDir("/playlists/Mix.m3u8"); err == nil {
		t.Error("a playlist was listed as a directory")
	}
}

func TestTheGeneratedCollectionsAreReadOnly(t *testing.T) {
	t.Parallel()
	f := serve(t)
	c := f.client(t)
	if _, err := c.Create("/photos/new.jpg"); err == nil {
		t.Error("a file was written into /photos")
	}
	if err := c.Mkdir("/music/Someone"); err == nil {
		t.Error("a folder was made in /music")
	}
	if err := c.Remove("/playlists/Mix.m3u8"); err == nil {
		t.Error("a playlist was removed")
	}
	if _, err := c.Open("/photos"); err == nil {
		t.Error("a collection was opened as a file")
	}
	if got := names(t, f, "/people"); got != "" {
		t.Errorf("/people with faces off = %q", got)
	}
}

func TestADeletionIsCopiedOutRestoredOrDestroyed(t *testing.T) {
	t.Parallel()
	// The trash lists newest first, and two deletions in one millisecond are
	// in no order at all (#650).
	start := time.Now()
	var ticks atomic.Int64
	f := serve(t, files.WithClock(func() time.Time {
		return start.Add(time.Duration(ticks.Add(1)) * time.Second)
	}))
	f.put(t, "holiday/sunset.jpg", "orange", db.Media{Kind: db.KindImage})
	f.put(t, "notes.txt", "remember", db.Media{Kind: db.KindOther})
	for _, p := range []string{"holiday", "notes.txt"} {
		if err := f.files.Remove(t.Context(), owner, p); err != nil {
			t.Fatal(err)
		}
	}
	c := f.client(t)

	if got := names(t, f, "/trash"); got != "notes.txt holiday" {
		t.Fatalf("/trash = %q", got)
	}
	if got := readAll(t, f, "/trash/holiday/sunset.jpg"); got != "orange" {
		t.Errorf("copied out %q", got)
	}
	if err := c.Rename("/trash/holiday/sunset.jpg", "/files/sunset.jpg"); err == nil {
		t.Error("a file inside a deletion was put back on its own")
	}
	if err := c.Rename("/trash/holiday", "/photos/holiday"); err == nil {
		t.Error("a deletion was put back outside /files")
	}

	if err := c.Rename("/trash/holiday", "/files/back"); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := readAll(t, f, "/files/back/sunset.jpg"); got != "orange" {
		t.Errorf("restored %q", got)
	}
	if err := c.Remove("/trash/notes.txt"); err != nil {
		t.Fatalf("destroy: %v", err)
	}
	if got := names(t, f, "/trash"); got != "" {
		t.Errorf("/trash after both = %q", got)
	}
	if err := c.Remove("/trash/notes.txt"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("destroying it again = %v, want not exist", err)
	}
}
