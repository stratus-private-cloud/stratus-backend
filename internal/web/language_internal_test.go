package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stratus-private-cloud/stratus-backend/internal/config"
	"github.com/stratus-private-cloud/stratus-backend/internal/web/i18n"
)

var (
	// A sentence in a template: the first string after t, th or tn.
	inTemplate = regexp.MustCompile(`\b(?:t|th|tn) ("(?:[^"\\]|\\.)*")`)
	// And in Go: the first string after the request in tr and trn.
	inGo = regexp.MustCompile(`\btrn?\(r, ("(?:[^"\\]|\\.)*")`)
	// What a setting refuses a value with, which the settings page translates
	// as it shows it.
	refusal = regexp.MustCompile(`(?:errors\.New\(|interval\(raw, )("(?:[a-z][^"\\]|\\.)(?:[^"\\]|\\.)*")\)`)
	verb    = regexp.MustCompile(`%(?:\[\d+\])?[a-zA-Z]`)
)

func read(t *testing.T, from func() ([]byte, error)) []byte {
	t.Helper()
	src, err := from()
	if err != nil {
		t.Fatal(err)
	}
	return src
}

// sentences reads every sentence the pages can show out of the source: the
// templates, this package's Go, and the settings' own words, which are
// config's and are translated where they are shown.
func sentences(t *testing.T) map[string]string {
	t.Helper()
	found := map[string]string{}
	collect := func(where string, src []byte, re *regexp.Regexp) {
		for _, m := range re.FindAllSubmatch(src, -1) {
			text, err := strconv.Unquote(string(m[1]))
			if err != nil {
				t.Fatalf("%s: %s is not a string", where, m[1])
			}
			found[text] = where
		}
	}
	templates, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range templates {
		collect(name, read(t, func() ([]byte, error) { return templateFS.ReadFile(name) }), inTemplate)
	}
	sources, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range sources {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		collect(f.Name(), read(t, func() ([]byte, error) { return os.ReadFile(f.Name()) }), inGo)
	}
	for _, s := range config.Settings {
		found[s.Help] = s.Key
		found[s.Section] = s.Key
	}
	for _, name := range []string{"../config/settings.go", "../config/config.go"} {
		collect(name, read(t, func() ([]byte, error) { return os.ReadFile(name) }), refusal)
	}
	return found
}

// A sentence with no words in a language shows in English, which is the
// design and also how a page ends up half translated without anybody
// noticing. So every one the source can show has to be in every catalogue,
// and a catalogue holds nothing the source no longer says.
func TestEverySentenceIsInEveryLanguage(t *testing.T) {
	source := sentences(t)
	if len(source) < 50 {
		t.Fatalf("only %d sentences found: the reading is broken", len(source))
	}
	for _, code := range i18n.Codes()[1:] {
		l := i18n.For(code)
		own := l.Sentences()
		for text, where := range source {
			if !l.Has(text) {
				t.Errorf("%s has no words for %q (%s)", code, text, where)
			}
		}
		for text, words := range own {
			if _, ok := source[text]; !ok {
				// A layout of the time package's is a sentence nothing
				// wraps: it is looked up as the date is written.
				if strings.Contains(text, "2006") || strings.Contains(text, "January") || strings.Contains(text, "15:04") {
					continue
				}
				t.Errorf("%s translates %q, which no page says any more", code, text)
			}
			want, got := verb.FindAllString(text, -1), verb.FindAllString(words, -1)
			for i := range got {
				got[i] = "%" + got[i][strings.LastIndexAny(got[i], "%]")+1:]
			}
			slices.Sort(want)
			slices.Sort(got)
			if !slices.Equal(want, got) {
				t.Errorf("%s: %q takes %v and its translation %q takes %v", code, text, want, words, got)
			}
		}
	}
}

func TestTheSettingOffersTheLanguagesThereAre(t *testing.T) {
	if got := i18n.Codes(); !slices.Equal(got, config.Languages) {
		t.Errorf("config offers %v and there are words for %v", config.Languages, got)
	}
}

// The language is the setting's when it names one and the browser's when it
// does not, and a page whose language the browser chose says so to whatever
// might keep it.
func TestAPageIsInTheLanguageAsked(t *testing.T) {
	for _, c := range []struct {
		setting, accept, lang, vary string
	}{
		{config.LanguageAuto, "es-ES,es;q=0.9,en;q=0.8", "es", "Accept-Language"},
		{config.LanguageAuto, "fr", "en", "Accept-Language"},
		{config.LanguageAuto, "", "en", "Accept-Language"},
		{"es", "en", "es", ""},
		{"en", "es", "en", ""},
	} {
		h := &handler{settings: func() config.Values { return config.Values{Language: c.setting} }}
		served := h.localized(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h.render(w, r, http.StatusOK, pageOffline, view{Title: tr(r, "Offline")})
		}))
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/offline", nil)
		if c.accept != "" {
			r.Header.Set("Accept-Language", c.accept)
		}
		w := httptest.NewRecorder()
		served.ServeHTTP(w, r)
		if want := `<html lang="` + c.lang + `"`; !strings.Contains(w.Body.String(), want) {
			t.Errorf("setting %q, browser %q: the page does not say %s", c.setting, c.accept, want)
		}
		if got := w.Header().Get("Vary"); got != c.vary {
			t.Errorf("setting %q: Vary is %q, want %q", c.setting, got, c.vary)
		}
		if c.lang == "es" && !strings.Contains(w.Body.String(), "No se puede llegar a este servidor") {
			t.Errorf("setting %q, browser %q: the page is not in Spanish:\n%s", c.setting, c.accept, w.Body.String())
		}
	}
}

// The worker keeps the offline page from when it was installed, so its bytes
// have to change when the language does or that page stays in the old one.
func TestTheWorkerIsInstalledAgainWhenTheLanguageChanges(t *testing.T) {
	bodies := map[string]string{}
	for _, code := range i18n.Codes() {
		h := &handler{version: "v1", settings: func() config.Values { return config.Values{Language: code} }}
		w := httptest.NewRecorder()
		h.localized(http.HandlerFunc(h.worker)).ServeHTTP(w,
			httptest.NewRequestWithContext(t.Context(), http.MethodGet, workerPath, nil))
		bodies[w.Body.String()] = code
	}
	if len(bodies) != len(i18n.Codes()) {
		t.Errorf("%d languages are served %d different workers", len(i18n.Codes()), len(bodies))
	}
}

// What internal/embed says about a model in words of its own is said in the
// page's language, and an error's text is shown as it came.
func TestAModelsStateIsInThePagesLanguage(t *testing.T) {
	h := &handler{settings: func() config.Values { return config.Values{Language: "es"} }}
	for state, want := range map[string]string{
		"fetching the model":                "descargando el modelo",
		"the model has not been needed yet": "el modelo aún no ha hecho falta",
		"dial tcp: connection refused":      "dial tcp: connection refused",
		"":                                  "",
	} {
		var got string
		h.localized(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			got = modelState(r, state)
		})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
		if got != want {
			t.Errorf("modelState(%q) = %q, want %q", state, got, want)
		}
	}
}
