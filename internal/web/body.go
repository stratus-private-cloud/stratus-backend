package web

import (
	"bytes"
	"errors"
	"io"
	"net/http"
)

// maxForm is what a form may weigh (#662). The largest there is names five
// hundred rows to delete, about a tenth of it.
const maxForm = 1 << 20

// unbounded are the two forms that carry a file, which is streamed into the
// blob store rather than held. A route is bounded unless it is named here, so
// a new one cannot forget.
var unbounded = map[string]bool{
	"POST /files/{path...}":   true,
	"POST " + shareTargetPath: true,
}

// boundedForms caps the body of every POST next is handed but those, and
// answers 413 past the cap.
//
// It reads the body itself, there and then, because that is the only place
// the refusal can be said once: half the handlers read with PostFormValue,
// which swallows the error, and an oversized login would otherwise be
// answered as a wrong password. With nothing in the way Go holds 32 MB of a
// multipart body in memory and spills the rest to disk without limit, and
// the login is read before there is a session to ask for.
func boundedForms(mux *http.ServeMux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		if _, pattern := mux.Handler(r); unbounded[pattern] {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxForm))
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			http.Error(w, "that form is larger than this server reads", http.StatusRequestEntityTooLarge)
			return
		}
		// Anything else that went wrong reading it is the handler's to
		// phrase, over what did arrive.
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r)
	})
}
