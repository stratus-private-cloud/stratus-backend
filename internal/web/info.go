package web

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/media"
	"github.com/stratus-private-cloud/stratus-backend/internal/places"
)

// infoPrefix is where what is known about one file is asked for. Unlike the
// rename and delete forms, this page is also a fragment: the listing opens it
// under the row rather than navigating away, because looking at a file's
// details is something somebody does to several files in a row.
const infoPrefix = "/info/"

// infoFragment is what htmx asks for from a listing: the same facts in a row of
// the table they were opened from, without the document around them.
const infoFragment = "detail"

// infoView is one file and what is known about it: the facts the file row
// carries, the facts an extractor found, and the sentence that stands in for
// the second half when there is none.
type infoView struct {
	Name  string
	Href  string
	Back  string
	Facts []fact
	Media []fact
	Note  string
}

// info is what the index and the file row say about one thing.
func (h *handler) info(w http.ResponseWriter, r *http.Request, user string) {
	target, f, ok := h.targetOf(w, r, user)
	if !ok {
		return
	}

	iv := infoView{
		Name:  path.Base(target),
		Href:  href(target),
		Back:  href(db.ParentOf(target)),
		Facts: fileFacts(r, f),
	}
	if f.IsDir {
		iv.Note = tr(r, "A folder is a row and nothing else: there are no bytes here for the indexer to read.")
	} else {
		iv.Media, iv.Note = h.extracted(r, f)
	}

	v := view{Title: iv.Name, User: user, Info: &iv}
	if r.Header.Get("HX-Request") == "true" {
		h.renderTemplate(w, r, http.StatusOK, pageInfo, infoFragment, v)
		return
	}
	h.render(w, r, http.StatusOK, pageInfo, v)
}

// extracted is what the indexer made of f: the facts, and the sentence that
// says why there are none or why these are not the whole story.
//
// The two are not alternatives. A row written by an older extractor still
// describes the bytes that are there, so it is shown and said to be stale; a
// row written from bytes that have since been replaced describes a file that is
// gone, so it is not shown at all.
func (h *handler) extracted(r *http.Request, f db.File) ([]fact, string) {
	m, err := h.indexing.Index.MediaByFile(r.Context(), f.ID)
	switch {
	case errors.Is(err, db.ErrNotFound):
		return nil, tr(r, "Nothing has read this file yet. The indexer works in the background; /status says how far it has got.")
	case err != nil:
		// The judgement the listing's marks make, for the same reason: this is
		// half a page about a file, and refusing to render the half that came
		// out of the file row would be the worse page.
		slog.ErrorContext(r.Context(), "reading what was indexed", "path", f.Path, "err", err)
		return nil, tr(r, "What the indexer found could not be read just now.")
	case m.ETag != f.ETag:
		return nil, tr(r, "This file has been replaced since it was read, so what was extracted describes bytes that are gone. It is queued to be read again.")
	case !m.Indexed():
		return nil, unreadable(r, m)
	case m.Version < media.Version:
		return mediaFacts(r, m), tr(r, "Read by extractor %d, where this build has %d: it is queued to be read again, and may have more to say afterwards.",
			m.Version, media.Version)
	case m.Kind == db.KindOther:
		// After the version, deliberately: a file is filed by its first bytes
		// now, and the kind a better extractor gives it is exactly what #146
		// was about -- a camcorder's recording that had been "other" since the
		// day it arrived.
		return mediaFacts(r, m), tr(r, "There is nothing in a file of this kind for the indexer to extract.")
	}
	return mediaFacts(r, m), ""
}

// unreadable says what happened to a file nothing could parse, and whether
// anything will try again -- which is the difference between a verdict on the
// file and a verdict on our reach (#157).
func unreadable(r *http.Request, m db.Media) string {
	if m.RetryAt.IsZero() {
		return tr(r, "Nothing could be extracted from this file: %s", m.Error)
	}
	return tr(r, "Reading this file did not work: %s. It will be tried again after %s.", m.Error, when(r, m.RetryAt))
}

// fact is one line of the page: everything is already rendered, so the template
// prints and decides nothing.
type fact struct {
	Label string
	Value string
	// Href makes the value a link, which only a place has: to a map
	// somewhere else, opened only by whoever clicks it.
	Href string
}

// facts collects them. add drops what is not known, which is the whole of
// "empty fields are omitted rather than printed as a zero": an unknown bitrate
// and a bitrate of nothing are the same value in the row and must not be the
// same line on the page.
type facts []fact

func (f *facts) add(label, value string) {
	if value != "" {
		*f = append(*f, fact{Label: label, Value: value})
	}
}

// fileFacts is what the file row itself says, which is all there is for
// anything the indexer does not read.
func fileFacts(r *http.Request, f db.File) []fact {
	var out facts
	if f.IsDir {
		out.add(tr(r, "Modified"), when(r, f.MTime))
		return out
	}
	out.add(tr(r, "Type"), f.MIMEType)
	out.add(tr(r, "Size"), tr(r, "%s (%d bytes)", humanBytes(f.Size), f.Size))
	out.add(tr(r, "Modified"), when(r, f.MTime))
	out.add(tr(r, "ETag"), f.ETag)
	return out
}

// mediaFacts is the extracted half, by kind. A kind with no extractor of its
// own still says when it was looked at, which is what tells "there was nothing
// in it" from "nothing has been near it".
func mediaFacts(r *http.Request, m db.Media) []fact {
	var out facts
	switch m.Kind {
	case db.KindImage:
		out.add(tr(r, "Taken"), when(r, m.TakenAt))
		out.add(tr(r, "Dimensions"), dimensions(m.Width, m.Height))
		out.add(tr(r, "Camera"), m.Camera)
		if m.GPS != nil {
			if p, ok := places.Nearest(m.GPS.Latitude, m.GPS.Longitude); ok {
				out.add(tr(r, "Place"), p.String())
			}
			out = append(out, fact{Label: tr(r, "Location"), Value: coordinates(m.GPS), Href: mapOf(m.GPS)})
		}
	case db.KindAudio:
		out.add(tr(r, "Duration"), duration(m.DurationMS))
		out.add(tr(r, "Codec"), codec(m.Codec, m.CodecProfile, 0))
		out.add(tr(r, "Bitrate"), bitrate(m.Bitrate))
		out.add(tr(r, "Sample rate"), sampleRate(m.SampleRate))
		out.add(tr(r, "Channels"), channels(r, m.Channels))
		out.add(tr(r, "Bit depth"), bitDepth(m.BitDepth))
		out.add(tr(r, "Title"), m.Title)
		out.add(tr(r, "Artist"), m.Artist)
		out.add(tr(r, "Album"), m.Album)
		out.add(tr(r, "Album artist"), otherName(m.AlbumArtist, m.Artist))
		out.add(tr(r, "Genre"), m.Genre)
		out.add(tr(r, "Track"), count(m.TrackNo))
		out.add(tr(r, "Disc"), count(m.DiscNo))
		out.add(tr(r, "Year"), count(m.Year))
	case db.KindVideo:
		out.add(tr(r, "Duration"), duration(m.DurationMS))
		out.add(tr(r, "Dimensions"), dimensions(m.Width, m.Height))
		out.add(tr(r, "Recorded"), when(r, m.TakenAt))
		out.add(tr(r, "Picture"), codec(m.Codec, m.CodecProfile, m.Level))
		out.add(tr(r, "Frame rate"), frameRate(m.FrameRate))
		out.add(tr(r, "Bitrate"), bitrate(m.Bitrate))
		out.add(tr(r, "Bit depth"), bitDepth(m.BitDepth))
		out.add(tr(r, "Colour"), colour(m))
		out.add(tr(r, "Sound"), sound(r, m))
	}
	out.add(tr(r, "Read"), when(r, m.IndexedAt))
	return out
}

// when is a time somebody reads, and nothing at all for the zero one -- which
// is not a time but the absence of one.
func when(r *http.Request, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return dated(r, t, "2 January 2006, 15:04")
}

func dimensions(w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	return fmt.Sprintf("%d × %d", w, h)
}

// duration is minutes and seconds, with hours in front of them only when there
// are any: 3:07 for a song and 1:52:30 for a film.
func duration(ms int64) string {
	if ms <= 0 {
		return ""
	}
	total := time.Duration(ms) * time.Millisecond
	hours, minutes, seconds := int(total.Hours()), int(total.Minutes())%60, int(total.Seconds())%60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
	}
	return fmt.Sprintf("%d:%02d", minutes, seconds)
}

// codec is the stream in the words ffprobe used, with the level spelled the way
// the specification writes it: 41 is 4.1.
func codec(name, profile string, level int) string {
	if name == "" {
		return ""
	}
	out := name
	if profile != "" {
		out += " " + profile
	}
	if level > 0 {
		out += fmt.Sprintf(" level %d.%d", level/10, level%10)
	}
	return out
}

func bitrate(bps int) string {
	switch {
	case bps <= 0:
		return ""
	case bps >= 1_000_000:
		return strconv.FormatFloat(float64(bps)/1e6, 'f', 1, 64) + " Mbps"
	default:
		return strconv.Itoa(bps/1000) + " kbps"
	}
}

func sampleRate(hz int) string {
	if hz <= 0 {
		return ""
	}
	return strconv.FormatFloat(float64(hz)/1000, 'f', -1, 64) + " kHz"
}

// frameRate takes what the row holds, which is frames per thousand seconds so
// that 29.97 is an integer.
func frameRate(per1000s int) string {
	if per1000s <= 0 {
		return ""
	}
	return strconv.FormatFloat(float64(per1000s)/1000, 'f', -1, 64) + " fps"
}

func channels(r *http.Request, n int) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "mono"
	case 2:
		return "stereo"
	default:
		return tr(r, "%d channels", n)
	}
}

func bitDepth(bits int) string {
	if bits <= 0 {
		return ""
	}
	return strconv.Itoa(bits) + "-bit"
}

// colour is ffprobe's three names and the Dolby Vision profile: what tells HDR
// from SDR, and the reason the row carries them at all (#50).
func colour(m db.Media) string {
	parts := make([]string, 0, 4)
	for _, p := range []string{m.ColorPrimaries, m.ColorTransfer, m.ColorSpace} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if m.DoViProfile > 0 {
		parts = append(parts, "Dolby Vision profile "+strconv.Itoa(m.DoViProfile))
	}
	return strings.Join(parts, ", ")
}

// sound is a video's audio track, which is the half that most often needs a
// transcode while the picture does not.
func sound(r *http.Request, m db.Media) string {
	parts := make([]string, 0, 3)
	for _, p := range []string{m.AudioCodec, channels(r, m.Channels), sampleRate(m.SampleRate)} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, ", ")
}

func count(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// otherName is a tag worth a line only when it says something the line above it
// did not: an album artist equal to the track's artist is the common case and
// repeating it is noise.
func otherName(name, same string) string {
	if name == same {
		return ""
	}
	return name
}

// mapOf is the position on OpenStreetMap, with a pin, at a street's zoom.
func mapOf(g *db.GPS) string {
	lat, lon := fmt.Sprintf("%.5f", g.Latitude), fmt.Sprintf("%.5f", g.Longitude)
	return "https://www.openstreetmap.org/?mlat=" + lat + "&mlon=" + lon + "#map=16/" + lat + "/" + lon
}

// coordinates are five decimal places, which is about a metre -- enough to say
// where a photograph was taken and no more precision than EXIF deserves.
func coordinates(g *db.GPS) string {
	if g == nil {
		return ""
	}
	return fmt.Sprintf("%.5f, %.5f", g.Latitude, g.Longitude)
}
