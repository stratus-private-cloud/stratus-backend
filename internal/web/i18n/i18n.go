// Package i18n is the web UI in more than one language (#738).
//
// The English text is the key, as gettext has it: a template says
// {{t "Settings saved."}} and a language's catalogue maps that sentence to
// its own. So English needs no catalogue, a sentence nobody has translated
// yet shows in English rather than as a name, and the templates still read
// as the page they draw. What it costs is that rewording an English sentence
// orphans its translations, which the web package's own test catches by
// reading every sentence out of the source.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Default is the language the sources are written in and the one a request
// gets when nothing else is asked for or offered.
const Default = "en"

//go:embed *.json
var catalogues embed.FS

// Lang is one language: its sentences, and how it writes a date.
type Lang struct {
	code   string
	text   map[string]string
	plural map[string][2]string
	names  *strings.Replacer
}

var langs = load()

func load() map[string]*Lang {
	out := map[string]*Lang{Default: {code: Default}}
	files, err := catalogues.ReadDir(".")
	if err != nil {
		panic(err)
	}
	for _, f := range files {
		raw, err := catalogues.ReadFile(f.Name())
		if err != nil {
			panic(err)
		}
		l, err := parse(strings.TrimSuffix(f.Name(), ".json"), raw)
		if err != nil {
			panic(fmt.Sprintf("i18n: %s: %v", f.Name(), err))
		}
		out[l.code] = l
	}
	return out
}

// catalogue is a language's file. Plurals are keyed by the English singular.
type catalogue struct {
	// Months and Days are the twelve and the seven, January and Sunday
	// first, as they are written inside a sentence.
	Months []string                   `json:"months"`
	Days   []string                   `json:"days"`
	Text   map[string]json.RawMessage `json:"text"`
}

func parse(code string, raw []byte) (*Lang, error) {
	var c catalogue
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	if len(c.Months) != 12 || len(c.Days) != 7 {
		return nil, fmt.Errorf("wants 12 months and 7 days, has %d and %d", len(c.Months), len(c.Days))
	}
	l := &Lang{code: code, text: map[string]string{}, plural: map[string][2]string{}}
	for key, v := range c.Text {
		var one string
		if err := json.Unmarshal(v, &one); err == nil {
			l.text[key] = one
			continue
		}
		var forms struct{ One, Other string }
		if err := json.Unmarshal(v, &forms); err != nil || forms.One == "" || forms.Other == "" {
			return nil, fmt.Errorf("%q is neither a sentence nor a one and an other", key)
		}
		l.plural[key] = [2]string{forms.One, forms.Other}
	}
	// Whole names before their abbreviations, or "January" would come out as
	// the short month with "uary" after it.
	var pairs []string
	for i, m := range c.Months {
		pairs = append(pairs, time.Month(i+1).String(), m)
	}
	for i, d := range c.Days {
		pairs = append(pairs, time.Weekday(i).String(), d)
	}
	for i, m := range c.Months {
		pairs = append(pairs, time.Month(i + 1).String()[:3], short(m))
	}
	for i, d := range c.Days {
		pairs = append(pairs, time.Weekday(i).String()[:3], short(d))
	}
	l.names = strings.NewReplacer(pairs...)
	return l, nil
}

func short(name string) string {
	r := []rune(name)
	if len(r) > 3 {
		r = r[:3]
	}
	return string(r)
}

// Codes are the languages there are, the default first.
func Codes() []string {
	out := make([]string, 0, len(langs))
	for code := range langs {
		if code != Default {
			out = append(out, code)
		}
	}
	sort.Strings(out)
	return append([]string{Default}, out...)
}

// For is the language a code names, and the default for one there is not.
func For(code string) *Lang {
	if l, ok := langs[code]; ok {
		return l
	}
	return langs[Default]
}

// Match reads an Accept-Language header and answers the language it prefers
// among the ones there are, or the default. Only the primary subtag counts:
// es-AR is Spanish here.
func Match(header string) *Lang {
	best, bestQ := Default, -1.0
	for part := range strings.SplitSeq(header, ",") {
		tag, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		q := 1.0
		if v, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			parsed, err := strconv.ParseFloat(v, 64)
			if err != nil {
				continue
			}
			q = parsed
		}
		primary, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(tag)), "-")
		if _, ok := langs[primary]; ok && q > 0 && q > bestQ {
			best, bestQ = primary, q
		}
	}
	return langs[best]
}

// Code is the language's tag, which is what a page's lang attribute says.
func (l *Lang) Code() string { return l.code }

// Has reports whether the language has its own words for a sentence. The
// default has them all, being what the sentences are written in.
func (l *Lang) Has(text string) bool {
	if l.code == Default {
		return true
	}
	_, ok := l.text[text]
	if !ok {
		_, ok = l.plural[text]
	}
	return ok
}

func (l *Lang) lookup(text string) string {
	if own, ok := l.text[text]; ok {
		return own
	}
	return text
}

// T is a sentence in this language, with args put into it as fmt does when
// there are any.
func (l *Lang) T(text string, args ...any) string {
	own := l.lookup(text)
	if len(args) == 0 {
		return own
	}
	return fmt.Sprintf(own, args...)
}

// N is a sentence about n things, one and other being its English forms and
// n the first of its arguments.
func (l *Lang) N(one, other string, n int, args ...any) string {
	form := other
	if n == 1 {
		form = one
	}
	if forms, ok := l.plural[one]; ok {
		form = forms[1]
		if n == 1 {
			form = forms[0]
		}
	}
	return fmt.Sprintf(form, append([]any{n}, args...)...)
}

// HTML is T for a sentence with markup inside it: the sentence and its
// arguments are escaped, and an argument that is already template.HTML goes
// in as it is. The markup is therefore the caller's and never a catalogue's.
func (l *Lang) HTML(text string, args ...any) template.HTML {
	safe := make([]any, len(args))
	for i, a := range args {
		switch v := a.(type) {
		case template.HTML:
			safe[i] = string(v)
		case int, int64, float64:
			safe[i] = v
		default:
			safe[i] = template.HTMLEscapeString(fmt.Sprint(v))
		}
	}
	//nolint:gosec // escaped above, argument by argument
	return template.HTML(fmt.Sprintf(template.HTMLEscapeString(l.lookup(text)), safe...))
}

// Time writes t in a layout of the time package's, in this language: the
// layout is a sentence like any other, so a language can order a date its
// own way, and the names of months and days are then put in its words.
func (l *Lang) Time(t time.Time, layout string) string {
	s := t.Format(l.lookup(layout))
	if l.names == nil {
		return s
	}
	// A date that begins with a name is a heading or stands alone wherever
	// one is written here, and a language that writes its months small still
	// begins those with a capital.
	s = l.names.Replace(s)
	first, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(first)) + s[size:]
}

// Sentences are the English sentences this language has words for, and its
// words for the first form of each: what a test needs to hold a catalogue
// against the source it translates.
func (l *Lang) Sentences() map[string]string {
	out := make(map[string]string, len(l.text)+len(l.plural))
	for k, v := range l.text {
		out[k] = v
	}
	for k, v := range l.plural {
		out[k] = v[0]
	}
	return out
}
