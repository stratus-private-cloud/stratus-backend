package web

import (
	"context"
	"html/template"
	"net/http"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/config"
	"github.com/stratus-private-cloud/stratus-backend/internal/web/i18n"
)

type languageKey struct{}

// localized decides the language of a request once, in front of every
// handler (#738): the setting when it names one, and otherwise what the
// browser asks for, which is English when that is not a language there is.
func (h *handler) localized(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		set := config.LanguageAuto
		if h.settings != nil {
			set = h.settings().Language
		}
		var l *i18n.Lang
		if set == config.LanguageAuto || set == "" {
			l = i18n.Match(r.Header.Get("Accept-Language"))
			// The same URL is a different page to a different browser, which
			// anything that keeps one has to be told.
			w.Header().Add("Vary", "Accept-Language")
		} else {
			l = i18n.For(set)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), languageKey{}, l)))
	})
}

// language is the one localized decided on, and English for a request that
// never went through it: a handler a test calls directly.
func language(r *http.Request) *i18n.Lang {
	if l, ok := r.Context().Value(languageKey{}).(*i18n.Lang); ok {
		return l
	}
	return i18n.For(i18n.Default)
}

// tr is a sentence in the request's language, for the ones written in Go
// rather than in a template. The sentence is a literal wherever it can be:
// TestEverySentenceIsInEveryLanguage finds them by reading the source.
func tr(r *http.Request, text string, args ...any) string {
	return language(r).T(text, args...)
}

// trn is tr for a sentence about n things.
func trn(r *http.Request, one, other string, n int, args ...any) string {
	return language(r).N(one, other, n, args...)
}

// dated is a time in the request's language, in one of the time package's
// layouts.
func dated(r *http.Request, t time.Time, layout string) string {
	return language(r).Time(t, layout)
}

// wording is the functions a template has for its own text: t for a sentence,
// tn for one about a number of things, th for one with markup in it, and
// lang for the page's own attribute.
func wording(l *i18n.Lang) template.FuncMap {
	return template.FuncMap{
		"t":    l.T,
		"tn":   l.N,
		"th":   l.HTML,
		"lang": l.Code,
		// What th takes for the markup inside a sentence, since a template
		// has no other way to hand a function something already escaped.
		"a":    anchor,
		"code": func(text string) template.HTML { return wrap("code", text) },
		"b":    func(text string) template.HTML { return wrap("strong", text) },
	}
}

// anchor is a link for th to put inside a sentence, with a class when the
// page's own link had one.
func anchor(href, text string, class ...string) template.HTML {
	attr := ""
	if len(class) > 0 {
		attr = ` class="` + template.HTMLEscapeString(class[0]) + `"`
	}
	//nolint:gosec // every part escaped here
	return template.HTML(`<a` + attr + ` href="` + template.HTMLEscapeString(href) + `">` + template.HTMLEscapeString(text) + `</a>`)
}

func wrap(tag, text string) template.HTML {
	//nolint:gosec // the tag is a literal of this file's and the text is escaped
	return template.HTML("<" + tag + ">" + template.HTMLEscapeString(text) + "</" + tag + ">")
}
