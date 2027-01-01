package web

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage"
)

// How a page answers when it cannot: the one place a sentinel becomes a
// status and a page, so that two handlers cannot disagree about what a
// missing file looks like (#365).

// fail turns what the layers below return into the page a browser should see.
func (h *handler) fail(w http.ResponseWriter, r *http.Request, user string, err error) {
	switch {
	// Whoever asked has gone, so there is nobody to show a page to and nothing
	// that went wrong here.
	case r.Context().Err() != nil && errors.Is(err, r.Context().Err()):
		return
	case errors.Is(err, db.ErrNotFound), errors.Is(err, storage.ErrNotFound):
		h.render(w, r, http.StatusNotFound, pageError, view{
			Title: tr(r, "Not found"), User: user,
			Message: tr(r, "There is nothing at %s.", r.URL.Path),
		})
	case errors.Is(err, db.ErrInvalidPath), errors.Is(err, storage.ErrInvalidKey):
		h.render(w, r, http.StatusBadRequest, pageError, view{
			Title: tr(r, "Bad request"), User: user,
			Message: tr(r, "That is not a path this server can answer."),
		})
	// 409 rather than 400, for the reason WebDAV gives it: the request is
	// inconsistent with the tree rather than malformed.
	case errors.Is(err, db.ErrConflict):
		h.render(w, r, http.StatusConflict, pageError, view{
			Title: tr(r, "Not possible here"), User: user,
			Message: tr(r, "Something is already in the way of that."),
		})
	case errors.Is(err, files.ErrLocked):
		h.render(w, r, http.StatusLocked, pageError, view{
			Title: tr(r, "Locked"), User: user,
			Message: tr(r, "Another program has that open and has asked that nothing else change it. Try again once it is closed."),
		})
	// The store's outage rather than this server's fault (#609).
	case errors.Is(err, storage.ErrUnavailable):
		slog.WarnContext(r.Context(), "serving a page", "path", r.URL.Path, "err", err)
		w.Header().Set("Retry-After", storage.RetryAfter)
		h.render(w, r, http.StatusServiceUnavailable, pageError, view{
			Title: tr(r, "Storage unavailable"), User: user,
			Message: tr(r, "The storage behind this server is not answering. Try again in a moment."),
		})
	default:
		// Anything else is this server's fault, so it is logged here and
		// described in no detail there.
		slog.ErrorContext(r.Context(), "serving a page", "path", r.URL.Path, "err", err)
		h.render(w, r, http.StatusInternalServerError, pageError, view{
			Title: tr(r, "Something went wrong"), User: user,
			Message: tr(r, "The server could not answer that. The log has the detail."),
		})
	}
}

// redirectLocal sends the browser somewhere else on this server.
//
// One function so there is one line to audit: gosec's taint analysis cannot see
// through safeNext or href -- both of which build a path under this server --
// and seven identical nolint comments scattered about would be seven places for
// a real open redirect to hide.
func redirectLocal(w http.ResponseWriter, r *http.Request, target string) {
	//nolint:gosec // G710: every caller passes href's or safeNext's output.
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// badRequest is the answer to a form that was never going to work. It is the
// client's mistake, so it says what it can and no more.
func (h *handler) badRequest(w http.ResponseWriter, r *http.Request, user, message string) {
	h.render(w, r, http.StatusBadRequest, pageError, view{
		Title: tr(r, "Bad request"), User: user, Message: message,
	})
}

// forbidden is the answer to a link that is not good any more. No User on the
// view, because whoever is reading this has no account here.
func (h *handler) forbidden(w http.ResponseWriter, r *http.Request, message string) {
	h.render(w, r, http.StatusForbidden, pageError, view{
		Title: tr(r, "Not available"), Message: message,
	})
}
