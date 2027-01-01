package web

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/media"
	"github.com/stratus-private-cloud/stratus-backend/internal/media/thumb"
)

// listPrefs is where a reader's last choice of ordering is kept.
//
// A cookie rather than a row: it is a preference and not an authority, so it
// needs no signature, no storage and no migration, and the worst a forged one
// can do is order somebody's own folder by size. It is read only when the URL
// says nothing, so a link somebody was sent always opens the way it was meant
// to and never the way the receiver last left a different folder.
const listPrefs = "stratus_list"

// listPrefsTTL is a year. There is nothing in here that goes stale, and a
// preference that forgot itself every week would be worse than none.
const listPrefsTTL = 365 * 24 * time.Hour

// The three orderings a listing can be asked for, by the name the URL uses.
// Three and not one per column of the table: a column with nothing to sort by
// -- the thumbnail, the actions -- is not an ordering.
var listKeys = map[string]db.FileSortKey{
	"name":     db.SortName,
	"size":     db.SortSize,
	"modified": db.SortMTime,
}

// listing is what a browser asked of a folder. It is a value rather than two
// parameters because everything this page emits -- the column headers, the link
// to the next page -- has to say it again.
type listing struct {
	// Key is the URL's name for the ordering, and Desc its direction.
	Key  string
	Desc bool
}

// defaultListing is a folder nobody has expressed an opinion about.
var defaultListing = listing{Key: "name"}

// order is what the port is asked for.
func (l listing) order() db.FileOrder {
	return db.FileOrder{By: listKeys[l.Key], Desc: l.Desc}
}

// query renders the listing back into a URL, with pairs appended -- the cursor,
// in the one place that has one. Always both, even when they are the
// defaults: a link that dropped them would silently hand the next page back to
// whatever the cookie said.
func (l listing) query(pairs ...string) string {
	q := url.Values{}
	q.Set("sort", l.Key)
	if l.Desc {
		q.Set("order", "desc")
	} else {
		q.Set("order", "asc")
	}
	for i := 0; i+1 < len(pairs); i += 2 {
		q.Set(pairs[i], pairs[i+1])
	}
	return q.Encode()
}

// parseListing reads a listing out of query values, falling back to from for
// whatever they do not name.
//
// Every value is checked against the set that exists. rows is not among them
// any more and is passed over rather than refused: the page size was the
// reader's until a folder became one long scroll, and a link or a cookie from
// then should open the folder rather than answer 400.
func parseListing(q url.Values, from listing) (listing, error) {
	out := from
	if v := q.Get("sort"); v != "" {
		if _, ok := listKeys[v]; !ok {
			return listing{}, fmt.Errorf("no listing is ordered by %q", v)
		}
		out.Key = v
	}
	switch v := q.Get("order"); v {
	case "":
	case "asc":
		out.Desc = false
	case "desc":
		out.Desc = true
	default:
		return listing{}, fmt.Errorf("a listing runs asc or desc, not %q", v)
	}
	return out, nil
}

// listingOf is the listing this request is to be answered in: what the URL
// says, then what the reader last chose, then the default.
func listingOf(r *http.Request) (listing, error) {
	from := defaultListing
	if c, err := r.Cookie(listPrefs); err == nil {
		// A cookie that does not parse is one somebody wrote by hand or one
		// this build no longer understands. Neither is worth a 400 on a folder:
		// it is a preference, so a bad one is simply not one.
		if saved, err := url.ParseQuery(c.Value); err == nil {
			if kept, err := parseListing(saved, defaultListing); err == nil {
				from = kept
			}
		}
	}
	return parseListing(r.URL.Query(), from)
}

// rememberListing writes the choice back, and only when the URL made one: a
// folder opened with no opinion must not overwrite the opinion somebody
// expressed on the last one.
func rememberListing(w http.ResponseWriter, r *http.Request, l listing) {
	q := r.URL.Query()
	if q.Get("sort") == "" && q.Get("order") == "" {
		return
	}
	//nolint:gosec // G124: Secure follows the request, for the reason overTLS gives.
	http.SetCookie(w, &http.Cookie{
		Name:  listPrefs,
		Value: l.query(),
		Path:  "/",
		// No HttpOnly, and nothing to protect with it: there is no credential
		// in here. Lax for the reason the session cookie has it.
		MaxAge:   int(listPrefsTTL.Seconds()),
		SameSite: http.SameSiteLaxMode,
		Secure:   overTLS(r),
	})
}

// column is one sortable heading of the table, already carrying where it goes
// and how it sits -- no formatting logic in the markup, the same rule entry
// follows.
type column struct {
	Label string
	Href  string
	Class string
	// Arrow is the glyph beside the label, empty on the columns this listing is
	// not ordered by, and Sorted is what aria-sort is told.
	Arrow  string
	Sorted string
}

// columns is the header: one link per ordering, each saying where clicking it
// goes.
//
// A column that is already the one in use flips its direction. A column that is
// not starts in the direction somebody means by it -- names from A, sizes from
// the largest, dates from the most recent -- because "sort by modified" is
// never a request to see 2019 first.
func columns(r *http.Request, here string, l listing, token string) []column {
	labels := []struct{ key, label, class string }{
		{"name", tr(r, "Name"), ""},
		{"size", tr(r, "Size"), "text-end"},
		// The modified column is the one a narrow screen drops, so its heading
		// goes with it.
		{"modified", tr(r, "Modified"), "text-end d-none d-sm-table-cell"},
	}
	out := make([]column, 0, len(labels))
	for _, c := range labels {
		next := listing{Key: c.key, Desc: c.key != "name"}
		col := column{Label: c.label, Class: c.class, Sorted: "none"}
		if c.key == l.Key {
			next.Desc = !l.Desc
			col.Arrow, col.Sorted = "↑", "ascending"
			if l.Desc {
				col.Arrow, col.Sorted = "↓", "descending"
			}
		}
		// No cursor: a listing reordered starts again at its first page, since
		// a position in one ordering is not a position in another.
		col.Href = shared(here+"?"+next.query(), token)
		out = append(out, col)
	}
	return out
}

// rowState is what one query about a page of files tells the page: whether the
// indexer has been there, and whether to offer a picture at all.
type rowState struct {
	// Indexing is the badge a listing draws, and empty for a file that has
	// been read.
	Indexing string
	// NoPicture says this build has already tried and could not, so the page
	// draws the mark alone rather than asking for a thumbnail that will
	// answer 404 (#341).
	NoPicture bool
}

// statesOf marks the rows of a page: the ones the indexer has not dealt with
// yet, and the ones nothing here can draw.
//
// The states are one query for the page being rendered, and a failure here is
// not a failure of the page: both marks are decoration, and a folder that will
// not open because the decoration could not be fetched would be a worse page
// than one without it. So it is logged and the page goes out plain -- which
// for the picture means offering one that may not arrive, exactly as it did
// before this was read at all.
//
// where is what the log line names, since this is called from pages that are
// not listings.
func (h *handler) statesOf(ctx context.Context, where string, children []db.File) map[int64]rowState {
	ids := make([]int64, 0, len(children))
	for _, c := range children {
		if !c.IsDir {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}

	states, err := h.indexing.Index.MediaStates(ctx, ids)
	if err != nil {
		slog.ErrorContext(ctx, "reading what is indexed", "path", where, "err", err)
		return nil
	}

	marks := make(map[int64]rowState, len(ids))
	for _, c := range children {
		if c.IsDir {
			continue
		}
		state, known := states[c.ID]
		var row rowState
		switch {
		case !known, state.Version < media.Version, state.ETag != c.ETag:
			// The same three conditions the queue asks about, which is what
			// keeps the page from saying "waiting" about a file nothing will
			// come back to, or "done" about one that is about to be read again.
			row.Indexing = "waiting"
		case state.Failed:
			row.Indexing = "unreadable"
		}
		// Whether this build has already tried and could not, which is the
		// rule thumb.Refused owns because three surfaces read it now.
		row.NoPicture = thumb.Refused(state, time.Now())
		if row != (rowState{}) {
			marks[c.ID] = row
		}
	}
	return marks
}
