package dav

import (
	"errors"
	"net/http"
)

// What a request may make this server hold in memory (#631). Both libraries
// and the handlers in front of them read an XML body whole before answering,
// and so do CalDAV and CardDAV a PUT, since an object is parsed rather than
// streamed; with nothing in the way one request could ask a 512 MB machine
// for more than it has.
const (
	// MaxRequestBody caps every method but PUT. A calendar-multiget naming a
	// few thousand objects is well under it.
	MaxRequestBody = 1 << 20
	// MaxObject caps the PUT of an iCalendar object or a vCard, which may
	// carry an attachment or a photograph inside it.
	MaxObject = 16 << 20
)

// Bounded caps the body of every request h is handed: put for a PUT, where 0
// leaves it alone for a file streamed into the blob store, and MaxRequestBody
// for anything else.
func Bounded(put int64, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method != http.MethodPut:
			r.Body = http.MaxBytesReader(w, r.Body, MaxRequestBody)
		case put > 0:
			r.Body = http.MaxBytesReader(w, r.Body, put)
		}
		h.ServeHTTP(w, r)
	})
}

// unreadable is the status for a body that could not be read: 413 when it
// was cut off by Bounded, so a client is told why rather than that it sent
// nonsense.
func unreadable(err error) int {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}
