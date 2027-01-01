package i18n

import (
	"html/template"
	"testing"
	"time"
)

func testLang(t *testing.T) *Lang {
	t.Helper()
	l, err := parse("xx", []byte(`{
		"months": ["enero","febrero","marzo","abril","mayo","junio","julio","agosto","septiembre","octubre","noviembre","diciembre"],
		"days": ["domingo","lunes","martes","miércoles","jueves","viernes","sábado"],
		"text": {
			"Hello": "Hola",
			"Delete %s?": "¿Borrar %s?",
			"%d file": {"one": "%d archivo", "other": "%d archivos"},
			"See %s for more.": "Mira %s para saber más.",
			"Monday 2 January": "Monday 2 de January",
			"Mon 2 Jan 2006": "Mon 2 Jan 2006"
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestASentenceIsItselfUntilItIsTranslated(t *testing.T) {
	l := testLang(t)
	for in, want := range map[string]string{"Hello": "Hola", "Goodbye": "Goodbye"} {
		if got := l.T(in); got != want {
			t.Errorf("T(%q) = %q, want %q", in, got, want)
		}
	}
	if got := l.T("Delete %s?", "a.txt"); got != "¿Borrar a.txt?" {
		t.Errorf("with an argument: %q", got)
	}
	if got := For(Default).T("100% of it"); got != "100% of it" {
		t.Errorf("a sentence with no arguments was formatted: %q", got)
	}
}

func TestAPluralPicksItsForm(t *testing.T) {
	l := testLang(t)
	for n, want := range map[int]string{0: "0 archivos", 1: "1 archivo", 2: "2 archivos"} {
		if got := l.N("%d file", "%d files", n); got != want {
			t.Errorf("N(%d) = %q, want %q", n, got, want)
		}
	}
	if got := For(Default).N("%d file", "%d files", 1); got != "1 file" {
		t.Errorf("the default's singular: %q", got)
	}
	if got := l.N("%d thing", "%d things", 3); got != "3 things" {
		t.Errorf("an untranslated plural: %q", got)
	}
}

func TestMarkupIsTheCallersAndNothingElses(t *testing.T) {
	l := testLang(t)
	got := l.HTML("See %s for more.", template.HTML(`<a href="/status">Status</a>`))
	if want := template.HTML(`Mira <a href="/status">Status</a> para saber más.`); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	got = l.HTML("See %s for more.", `<script>`)
	if want := template.HTML(`Mira &lt;script&gt; para saber más.`); got != want {
		t.Errorf("a plain argument was not escaped: %q", got)
	}
}

func TestADateIsWrittenInTheLanguage(t *testing.T) {
	l := testLang(t)
	when := time.Date(2027, time.March, 3, 9, 5, 0, 0, time.UTC)
	if got := l.Time(when, "Monday 2 January"); got != "Miércoles 3 de marzo" {
		t.Errorf("a layout of its own: %q", got)
	}
	if got := l.Time(when, "Mon 2 Jan 2006"); got != "Mié 3 mar 2027" {
		t.Errorf("short names: %q", got)
	}
	if got := For(Default).Time(when, "Monday 2 January"); got != "Wednesday 3 March" {
		t.Errorf("the default: %q", got)
	}
}

func TestAcceptLanguage(t *testing.T) {
	for header, want := range map[string]string{
		"":                        "en",
		"es":                      "es",
		"es-AR,es;q=0.9,en;q=0.8": "es",
		"en-GB,en;q=0.9,es;q=0.8": "en",
		"fr-FR,fr;q=0.9,es;q=0.5": "es",
		"fr,de;q=0.9":             "en",
		"es;q=0,en":               "en",
		"ES-es":                   "es",
		"fr;q=nonsense, es;q=0.3": "es",
	} {
		if got := Match(header).Code(); got != want {
			t.Errorf("Match(%q) = %q, want %q", header, got, want)
		}
	}
}

func TestTheDefaultComesFirst(t *testing.T) {
	codes := Codes()
	if len(codes) < 2 || codes[0] != Default {
		t.Fatalf("Codes() = %v", codes)
	}
	if For("zz").Code() != Default {
		t.Error("a language there is not was not the default")
	}
}
