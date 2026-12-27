package web

import (
	"archive/zip"
	"context"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
)

// zipParam asks for a folder as one file (#683): /files/<folder>?zip, behind
// the gate the folder itself is read through, so a link to a folder downloads
// it and a link to another does not.
const zipParam = "zip"

// zipPage is how many children are read at a time while the tree is walked.
const zipPage = 500

// zipped streams dir and everything under it as a zip.
//
// Stored and not deflated: what a folder here holds is photographs, films and
// music, which are compressed already, and deflating them is a core spent to
// save nothing. No Content-Length, because the size of the answer is known
// only by walking the tree first, so a download cannot be resumed.
//
// Once the first byte is out there is no status left to fail with, so a file
// that cannot be read aborts the connection: a download that broke, which a
// browser says, rather than an archive that opens and is short of a file.
func (h *handler) zipped(w http.ResponseWriter, r *http.Request, user, dir string) {
	name := "files"
	if dir != "" {
		name = path.Base(dir)
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".zip"}))
	w.Header().Set("Cache-Control", "no-store")

	zw := zip.NewWriter(w)
	err := h.zipDir(r.Context(), zw, user, dir, name)
	if err == nil {
		err = zw.Close()
	}
	if err != nil {
		if r.Context().Err() == nil {
			slog.ErrorContext(r.Context(), "zipping a folder", "path", dir, "err", err)
		}
		panic(http.ErrAbortHandler)
	}
}

// zipDir writes dir under the name it has in the archive, a page of children
// at a time and one file open at a time, so a folder of any size costs the
// memory of one page.
func (h *handler) zipDir(ctx context.Context, zw *zip.Writer, user, dir, as string) error {
	// An entry of its own, or a folder with nothing in it is not in the
	// archive at all.
	if _, err := zw.CreateHeader(&zip.FileHeader{Name: as + "/"}); err != nil {
		return err
	}
	var after db.Cursor
	for {
		children, more, err := h.files.ListPage(ctx, user, dir, db.FileOrder{}, after, zipPage)
		if err != nil {
			return err
		}
		for _, f := range children {
			entry := as + "/" + path.Base(f.Path)
			if f.IsDir {
				err = h.zipDir(ctx, zw, user, f.Path, entry)
			} else {
				err = h.zipFile(ctx, zw, f, entry)
			}
			if err != nil {
				return err
			}
		}
		if !more {
			return nil
		}
		after = db.After(children[len(children)-1])
	}
}

func (h *handler) zipFile(ctx context.Context, zw *zip.Writer, f db.File, as string) error {
	body, err := h.files.OpenFile(ctx, f)
	if err != nil {
		return err
	}
	defer body.Close() //nolint:errcheck // read-only: nothing to lose on close

	out, err := zw.CreateHeader(&zip.FileHeader{Name: as, Method: zip.Store, Modified: f.MTime})
	if err != nil {
		return err
	}
	_, err = io.Copy(out, body)
	return err
}
