package web

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/emersion/go-ical"

	"github.com/stratus-private-cloud/stratus-backend/internal/calendar"
	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/faces"
)

// Events and contacts in the search box: matched here, in Go, over every
// object the services list, rather than by an index in each engine. A
// personal calendar and address book are hundreds of objects, which is what
// the CalDAV query by date already loads whole for the same reason, and an
// index would be three migrations and three engines' tokenisers for a few
// milliseconds.
//
// **The promise is db.Finder's, and one more**: whole words, several as a
// phrase, case ignored -- and accents too, since nothing but Go is doing the
// comparing and a contact called Amélie is typed as "amelie".

// searchCollectionLimit is how many events or contacts the page shows beside
// the other buckets; the page narrowed to one shows all of them, since every
// one of them was read to find the first.
const searchCollectionLimit = 20

type foundEvent struct {
	Href, Summary, When, Calendar string
	Repeats                       bool
	start                         time.Time
}

type foundContact struct {
	Href, Name, Detail string
}

// words is text as a search compares it: folded as a name is -- lower case,
// so é is e -- and split wherever a letter or a digit is not.
func words(text string) []string {
	return strings.FieldsFunc(db.FoldName(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
}

// matches is whether any of texts holds the term's words, in order and
// side by side.
func matches(term []string, texts ...string) bool {
	if len(term) == 0 {
		return false
	}
	for _, text := range texts {
		w := words(text)
		for i := 0; i+len(term) <= len(w); i++ {
			if slices.Equal(w[i:i+len(term)], term) {
				return true
			}
		}
	}
	return false
}

// findEvents is every event of every calendar whose title, place or
// description holds the term, newest first: a repeating event once, by the
// event its instances come from.
func (h *handler) findEvents(r *http.Request, user, term string) []foundEvent {
	ctx := r.Context()
	if h.calendars == nil {
		return nil
	}
	want := words(term)
	all, err := h.calendars.Calendars(ctx, user)
	if err != nil {
		slog.WarnContext(ctx, "listing calendars for a search", "err", err)
		return nil
	}
	zone := h.zone()
	var out []foundEvent
	for _, c := range all {
		events, err := h.eventsOf(ctx, user, c)
		if err != nil {
			slog.WarnContext(ctx, "reading a calendar for a search", "calendar", c.Name, "err", err)
			continue
		}
		for _, o := range events {
			ev := o.event
			if ev == nil {
				continue
			}
			text := func(k string) string { v, _ := ev.Props.Text(k); return v }
			if !matches(want, text(ical.PropSummary), text(ical.PropLocation), text(ical.PropDescription)) {
				continue
			}
			row := foundEvent{
				Href: eventHref(eventEditPrefix, c.Name, o.name), Summary: text(ical.PropSummary),
				Calendar: displayName(c), Repeats: repeats(ev) != "",
			}
			if row.Summary == "" {
				row.Summary = tr(r, "(no title)")
			}
			if ev.Props.Get(ical.PropDateTimeStart) != nil {
				if occ, err := calendar.When(ev, zone); err == nil {
					row.start = occ.Start
					row.When = dated(r, occ.Start, "Mon 2 Jan 2006")
					if !occ.AllDay {
						row.When += ", " + occ.Start.Format("15:04")
					}
				}
			}
			out = append(out, row)
		}
	}
	slices.SortStableFunc(out, func(a, b foundEvent) int { return b.start.Compare(a.start) })
	return out
}

// findPeople is everybody named at /people/ whose name holds the term, by
// name (#526): nothing with faces off, and nobody unnamed, since "Person 3"
// is a placeholder and not something anybody types.
func (h *handler) findPeople(ctx context.Context, term string) []personTile {
	ix := h.indexingNow()
	if !ix.Faces || ix.People == nil {
		return nil
	}
	all, err := ix.People.People(ctx)
	if err != nil {
		slog.WarnContext(ctx, "listing people for a search", "err", err)
		return nil
	}
	want := words(term)
	names := faces.Names(all)
	var out []personTile
	for _, p := range all {
		if p.Name == "" || !matches(want, p.Name) {
			continue
		}
		name := names[p.ID]
		out = append(out, personTile{Name: name, Href: personHref(name), Thumb: personCoverURL(name, p.Cover), Faces: int(p.Faces)})
	}
	slices.SortStableFunc(out, func(a, b personTile) int { return db.CompareNames(a.Name, b.Name) })
	return out
}

// findContacts is every contact whose name, company, email or note holds
// the term, by name.
func (h *handler) findContacts(ctx context.Context, user, term string) []foundContact {
	if h.contacts == nil {
		return nil
	}
	want := words(term)
	books, err := h.contacts.AddressBooks(ctx, user)
	if err != nil {
		slog.WarnContext(ctx, "listing address books for a search", "err", err)
		return nil
	}
	var out []foundContact
	for _, b := range books {
		list, err := h.contactsOf(ctx, user, b)
		if err != nil {
			slog.WarnContext(ctx, "reading an address book for a search", "book", b.Name, "err", err)
			continue
		}
		for _, c := range list {
			if c.err != nil {
				continue
			}
			texts := append([]string{c.row.Name, c.company, c.row.Note}, c.row.Emails...)
			if !matches(want, texts...) {
				continue
			}
			detail := c.company
			if c.email != "" {
				detail = strings.TrimPrefix(strings.Join([]string{c.company, c.email}, " · "), " · ")
			}
			out = append(out, foundContact{Href: contactHref(contactEditPrefix, b.Name, c.name), Name: c.row.Name, Detail: detail})
		}
	}
	slices.SortStableFunc(out, func(a, b foundContact) int {
		return db.CompareNames(a.Name, b.Name)
	})
	return out
}
