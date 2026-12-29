package subsonic

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
)

// Where playback was left (#687): the play queue, which is how a client goes
// on from where another stopped, and bookmarks.

// maxForm bounds a formPost body. A queue of ten thousand tracks is a fifth
// of it.
const maxForm = 1 << 20

// formPost is the extension of that name: the parameters in the body of a
// POST, so that credentials stay out of URLs and logs. The request goes on as
// a copy carrying them on its query string, which is where every handler
// here reads, and the copy is what keeps them out of the request log.
func (h *handler) formPost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if r.Method != http.MethodPost || kind != "application/x-www-form-urlencoded" {
			next.ServeHTTP(w, r)
			return
		}

		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxForm))
		if err != nil {
			h.fail(w, r, apiError{errGeneric, "the form is too large or could not be read"})
			return
		}
		form, err := url.ParseQuery(string(body))
		if err != nil {
			h.fail(w, r, apiError{errGeneric, "the form could not be parsed"})
			return
		}
		q := r.URL.Query()
		for name, values := range form {
			q[name] = values
		}

		r = r.Clone(r.Context())
		r.Method, r.Body = http.MethodGet, http.NoBody
		r.URL.RawQuery = q.Encode()
		next.ServeHTTP(w, r)
	})
}

// playQueue is getPlayQueue. current is a string in OpenSubsonic, like every
// other id, where the old schema had a number.
type playQueue struct {
	Current   string  `xml:"current,attr,omitempty" json:"current,omitempty"`
	Position  int64   `xml:"position,attr,omitempty" json:"position,omitempty"`
	Username  string  `xml:"username,attr" json:"username"`
	Changed   string  `xml:"changed,attr" json:"changed"`
	ChangedBy string  `xml:"changedBy,attr" json:"changedBy"`
	Entries   []child `xml:"entry" json:"entry"`
}

type bookmarkList struct {
	Bookmarks []bookmark `xml:"bookmark" json:"bookmark"`
}

type bookmark struct {
	Position int64  `xml:"position,attr" json:"position"`
	Username string `xml:"username,attr" json:"username"`
	Comment  string `xml:"comment,attr,omitempty" json:"comment,omitempty"`
	Created  string `xml:"created,attr" json:"created"`
	Changed  string `xml:"changed,attr" json:"changed"`
	Entry    child  `xml:"entry" json:"entry"`
}

// savePlayQueue replaces the queue, and with no id leaves none, which is how
// OpenSubsonic has a client clear it.
func (h *handler) savePlayQueue(w http.ResponseWriter, r *http.Request, _ string) {
	q := r.URL.Query()
	fileIDs, apiErr := songIDs(q["id"])
	if apiErr != nil {
		h.fail(w, r, *apiErr)
		return
	}
	save := db.PlayQueue{FileIDs: fileIDs, ChangedBy: q.Get("c")}
	if raw := q.Get("current"); raw != "" {
		current, ok := parseSongID(raw)
		if !ok {
			h.fail(w, r, notFound("song"))
			return
		}
		save.Current = current
	}
	if save.PositionMS, apiErr = positionParam(q, false); apiErr != nil {
		h.fail(w, r, *apiErr)
		return
	}

	if err := h.lists.SaveQueue(r.Context(), save); err != nil {
		h.fail(w, r, h.playlistError(r, "save the play queue", err))
		return
	}
	h.write(w, r, h.ok())
}

// getPlayQueue answers the queue, and an envelope with nothing in it when
// none was saved: that is not an error a client should show.
func (h *handler) getPlayQueue(w http.ResponseWriter, r *http.Request, username string) {
	saved, err := h.lib.PlayQueue(r.Context())
	if errors.Is(err, db.ErrNotFound) {
		h.write(w, r, h.ok())
		return
	}
	if err != nil {
		h.fail(w, r, h.internal(r, "read the play queue", err))
		return
	}
	tracks, err := h.lib.PlayQueueTracks(r.Context())
	if err != nil {
		h.fail(w, r, h.internal(r, "list the play queue", err))
		return
	}

	answer := playQueue{
		Username:  username,
		Changed:   stamp(saved.Changed),
		ChangedBy: saved.ChangedBy,
		Entries:   make([]child, 0, len(tracks)),
	}
	for _, t := range tracks {
		answer.Entries = append(answer.Entries, songOf(t))
		// Named only while it is in the list: a position in a track the
		// client was not given is one it cannot use.
		if t.File.ID == saved.Current {
			answer.Current, answer.Position = songID(saved.Current), saved.PositionMS
		}
	}
	if apiErr := h.annotate(r, username, each(answer.Entries)); apiErr != nil {
		h.fail(w, r, *apiErr)
		return
	}

	env := h.ok()
	env.PlayQueue = &answer
	h.write(w, r, env)
}

// bookmarks is getBookmarks. A track is read per bookmark, which is a query
// each for a list a person made by hand.
func (h *handler) bookmarks(w http.ResponseWriter, r *http.Request, username string) {
	saved, err := h.lib.Bookmarks(r.Context())
	if err != nil {
		h.fail(w, r, h.internal(r, "list bookmarks", err))
		return
	}

	answer := bookmarkList{Bookmarks: make([]bookmark, 0, len(saved))}
	for _, b := range saved {
		t, err := h.lib.TrackByFile(r.Context(), username, b.FileID)
		if errors.Is(err, db.ErrNotFound) || (err == nil && t.Media.Kind != db.KindAudio) {
			continue
		}
		if err != nil {
			h.fail(w, r, h.internal(r, "get a bookmarked track", err))
			return
		}
		answer.Bookmarks = append(answer.Bookmarks, bookmark{
			Position: b.PositionMS,
			Username: username,
			Comment:  b.Comment,
			Created:  stamp(b.Created),
			Changed:  stamp(b.Changed),
			Entry:    songOf(t),
		})
	}
	entries := make([]annotatable, len(answer.Bookmarks))
	for i := range answer.Bookmarks {
		entries[i] = &answer.Bookmarks[i].Entry
	}
	if apiErr := h.annotate(r, username, entries); apiErr != nil {
		h.fail(w, r, *apiErr)
		return
	}

	env := h.ok()
	env.Bookmarks = &answer
	h.write(w, r, env)
}

// createBookmark makes one, or moves the one the track already has.
func (h *handler) createBookmark(w http.ResponseWriter, r *http.Request, username string) {
	id, apiErr := requiredID(r)
	if apiErr != nil {
		h.fail(w, r, *apiErr)
		return
	}
	t, apiErr := h.audioTrack(r, username, id)
	if apiErr != nil {
		h.fail(w, r, *apiErr)
		return
	}
	q := r.URL.Query()
	position, apiErr := positionParam(q, true)
	if apiErr != nil {
		h.fail(w, r, *apiErr)
		return
	}

	now := time.Now()
	// Not found here is the track deleted since the line above found it.
	err := h.lib.PutBookmark(r.Context(), db.Bookmark{
		FileID: t.File.ID, PositionMS: position, Comment: q.Get("comment"), Created: now, Changed: now,
	})
	if err != nil {
		h.fail(w, r, h.playlistError(r, "bookmark a track", err))
		return
	}
	h.write(w, r, h.ok())
}

// deleteBookmark removes the one on a track, and answers ok when there was
// none: a client retries.
func (h *handler) deleteBookmark(w http.ResponseWriter, r *http.Request, _ string) {
	id, apiErr := requiredID(r)
	if apiErr != nil {
		h.fail(w, r, *apiErr)
		return
	}
	fileID, ok := parseSongID(id)
	if !ok {
		h.fail(w, r, notFound("song"))
		return
	}
	if err := h.lib.DeleteBookmark(r.Context(), fileID); err != nil {
		h.fail(w, r, h.internal(r, "delete a bookmark", err))
		return
	}
	h.write(w, r, h.ok())
}

// positionParam reads position, in milliseconds.
func positionParam(q url.Values, required bool) (int64, *apiError) {
	raw := q.Get("position")
	if raw == "" && !required {
		return 0, nil
	}
	ms, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || ms < 0 {
		return 0, &apiError{errMissingParam, "position is a number of milliseconds"}
	}
	return ms, nil
}
