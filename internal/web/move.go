package web

import (
	"errors"
	"net/http"
	"path"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
)

// movePrefix is where the listing's checkboxes post to be moved (#684), the
// twin of selectedPrefix: the first post is the question -- where to -- and
// the second carries the answer. The folder is typed and has to exist: a
// field that made folders would turn a slip of the keyboard into a tree.
const movePrefix = "/move-selected/"

func (h *handler) moveSelected(w http.ResponseWriter, r *http.Request, user string) {
	dir, names, targets, ok := h.selection(w, r, user)
	if !ok {
		return
	}
	v := view{
		Title: tr(r, "Move"), User: user,
		Names: names, Action: link(movePrefix, dir), Back: href(dir),
		To: "/" + dir,
	}
	if !r.PostForm.Has("to") {
		h.render(w, r, http.StatusOK, pageMove, v)
		return
	}

	v.To = r.PostForm.Get("to")
	dest, err := toPath(v.To)
	if err == nil && dest != "" {
		var f db.File
		if f, err = h.files.Stat(r.Context(), user, dest); err == nil && !f.IsDir {
			err = db.ErrInvalidPath
		}
	}
	switch {
	case errors.Is(err, db.ErrNotFound), errors.Is(err, db.ErrInvalidPath):
		v.Error = tr(r, "There is no folder by that name.")
		h.render(w, r, http.StatusUnprocessableEntity, pageMove, v)
		return
	case err != nil:
		h.fail(w, r, user, err)
		return
	case dest == dir:
		redirectLocal(w, r, href(dir))
		return
	}

	// Each one is a move of its own, so a name that is taken over there stops
	// that one and not the rest: what stayed is said, and nothing is ever
	// moved over something else.
	var stayed []string
	for i, target := range targets {
		err = h.files.Move(r.Context(), user, target, path.Join(dest, names[i]))
		switch {
		case err == nil, errors.Is(err, db.ErrNotFound):
		case errors.Is(err, db.ErrConflict), errors.Is(err, db.ErrInvalidPath):
			stayed = append(stayed, names[i])
		default:
			h.fail(w, r, user, err)
			return
		}
	}
	if len(stayed) > 0 {
		v.Names = stayed
		v.Error = tr(r, "Not moved: the name is taken there already, or it is a folder being moved into itself.")
		h.render(w, r, http.StatusConflict, pageMove, v)
		return
	}
	redirectLocal(w, r, href(dest))
}
