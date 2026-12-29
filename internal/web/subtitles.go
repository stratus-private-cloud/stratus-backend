package web

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
)

// A film's subtitles (#689): the .vtt or .srt called what the film is called,
// in the film's folder, served as WebVTT at the film's own address -- the one
// path a signature for the film names, so a share link and a cast both reach
// it. Subtitles inside the container are not read, and a name with a language
// in it (film.es.srt) is not found: the lookup is by exact name.

const (
	// posterSize is the largest picture on the thumbnail ladder.
	posterSize = 1200
	// subtitleLimit is past any real subtitle file -- a three-hour film is a
	// couple of hundred kilobytes -- and it is read whole to be converted.
	subtitleLimit = 1 << 20
)

// subtitleOf finds the file beside f that holds its subtitles, WebVTT first.
func (h *handler) subtitleOf(ctx context.Context, f db.File) (db.File, bool) {
	name := strings.ToLower(path.Base(f.Path))
	stem := strings.TrimSuffix(name, path.Ext(name))
	beside, err := h.files.Named(ctx, f.OwnerID, db.ParentOf(f.Path), []string{stem + ".vtt", stem + ".srt"})
	if err != nil {
		// Subtitles are an extra: the film still plays.
		slog.WarnContext(ctx, "look for a film's subtitles", "path", f.Path, "err", err)
		return db.File{}, false
	}
	var found db.File
	for _, c := range beside {
		if c.IsDir || c.Size > subtitleLimit {
			continue
		}
		if found.Path == "" || isVTT(c) {
			found = c
		}
	}
	return found, found.Path != ""
}

func isVTT(f db.File) bool {
	return strings.EqualFold(path.Ext(f.Path), ".vtt")
}

// subtitles answers ?subs.
func (h *handler) subtitles(w http.ResponseWriter, r *http.Request, user string, f db.File) {
	sub, ok := h.subtitleOf(r.Context(), f)
	if !ok {
		http.NotFound(w, r)
		return
	}
	body, err := h.files.OpenFile(r.Context(), sub)
	if err != nil {
		h.fail(w, r, user, err)
		return
	}
	defer func() { _ = body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(body, subtitleLimit))
	if err != nil {
		h.fail(w, r, user, err)
		return
	}

	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", revalidated)
	_, _ = w.Write(webVTT(raw, !isVTT(sub)))
}

// webVTT is a subtitle file as a browser takes one: UTF-8, and SubRip turned
// into WebVTT, which is a header and a full stop where SubRip's times have a
// comma. The cue numbers stay, since WebVTT reads them as identifiers.
//
// What is not UTF-8 is read as Windows-1252: a browser refuses anything else
// outright, and that is what an old subtitle file in a western language is.
func webVTT(raw []byte, srt bool) []byte {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(raw) {
		raw = fromWindows1252(raw)
	}
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	if !srt {
		return raw
	}

	out := bytes.NewBufferString("WEBVTT\n\n")
	for line := range bytes.Lines(raw) {
		if bytes.Contains(line, []byte("-->")) {
			line = bytes.ReplaceAll(line, []byte(","), []byte("."))
		}
		out.Write(line)
	}
	return out.Bytes()
}

// windows1252 is the one row of that code page that is not Latin-1, 0x80 to
// 0x9F. The stdlib has no table and a dependency for thirty-two runes is not
// worth its line in deps.allow.
var windows1252 = [32]rune{
	'€', 0x81, '‚', 'ƒ', '„', '…', '†', '‡', 'ˆ', '‰', 'Š', '‹', 'Œ', 0x8d, 'Ž', 0x8f,
	0x90, '‘', '’', '“', '”', '•', '–', '—', '˜', '™', 'š', '›', 'œ', 0x9d, 'ž', 'Ÿ',
}

func fromWindows1252(raw []byte) []byte {
	out := make([]byte, 0, len(raw)+len(raw)/8)
	for _, b := range raw {
		r := rune(b)
		if b >= 0x80 && b <= 0x9f {
			r = windows1252[b-0x80]
		}
		out = utf8.AppendRune(out, r)
	}
	return out
}
