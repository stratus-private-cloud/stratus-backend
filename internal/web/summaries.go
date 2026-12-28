package web

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-vcard"

	"github.com/stratus-private-cloud/stratus-backend/internal/calendar"
	"github.com/stratus-private-cloud/stratus-backend/internal/contacts"
	"github.com/stratus-private-cloud/stratus-backend/internal/db"
)

// summaries is what the pages show of each calendar and address book, kept
// while the collection's sync token stands (#667).
//
// The search, the contacts list and /status each read every object of every
// collection and parsed it, on every request: a vCard carries its photograph,
// so a thousand contacts were tens of megabytes decoded to look for a
// filename. A collection's token moves on every write to it, so what was
// decoded at one is right until the next. In memory, so a restart pays once;
// a collection that was deleted stays until then, which is a few strings.
type summaries[T any] struct {
	mu   sync.Mutex
	kept map[int64]keptSummaries[T]
}

type keptSummaries[T any] struct {
	token int64
	list  []T
}

// of is the summaries of collection id at token, read when there are none
// for it. The lock is held over the read, so two requests arriving together
// decode once. A write landing between the token and the read is kept under
// the older token and read again at the next request: never stale.
func (s *summaries[T]) of(id, token int64, read func() ([]T, error)) ([]T, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if k, ok := s.kept[id]; ok && k.token == token {
		return k.list, nil
	}
	list, err := read()
	if err != nil {
		return nil, err
	}
	if s.kept == nil {
		s.kept = map[int64]keptSummaries[T]{}
	}
	s.kept[id] = keptSummaries[T]{token: token, list: list}
	return list, nil
}

// eventSummary is one calendar object as the pages need it.
type eventSummary struct {
	name, component string
	changed         time.Time
	// event is the component a search reads and a date is taken from: the
	// series rather than one of its overrides. Nil for a task, a journal
	// entry and an object that does not decode.
	event *ical.Component
}

func (h *handler) eventsOf(ctx context.Context, user string, c db.Calendar) ([]eventSummary, error) {
	return h.events.of(c.ID, c.SyncToken, func() ([]eventSummary, error) {
		objects, err := h.calendars.Objects(ctx, user, c.Name)
		if err != nil {
			return nil, err
		}
		out := make([]eventSummary, 0, len(objects))
		for _, o := range objects {
			s := eventSummary{name: o.Name, component: o.Component, changed: o.Changed}
			if o.Component == ical.CompEvent {
				if cal, err := calendar.Decode(o); err == nil {
					s.event = master(cal)
				}
			}
			out = append(out, s)
		}
		return out, nil
	})
}

// contactSummary is one contact as the pages need it, without its vCard --
// which is where the photograph is.
type contactSummary struct {
	name    string
	changed time.Time
	row     contactRow
	// company and email are the search's line under a name: the
	// organisation without its departments, and the preferred address.
	company, email string
	// err is why the vCard could not be read.
	err error
}

func (h *handler) contactsOf(ctx context.Context, user string, b db.AddressBook) ([]contactSummary, error) {
	return h.cards.of(b.ID, b.SyncToken, func() ([]contactSummary, error) {
		list, err := h.contacts.Contacts(ctx, user, b.Name)
		if err != nil {
			return nil, err
		}
		out := make([]contactSummary, 0, len(list))
		for _, c := range list {
			s := contactSummary{name: c.Name, changed: c.Changed}
			card, err := contacts.Decode(c)
			if err != nil {
				s.err = err
			} else {
				s.row = contactRowOf(card)
				s.company = strings.Split(card.PreferredValue(vcard.FieldOrganization), ";")[0]
				s.email = card.PreferredValue(vcard.FieldEmail)
			}
			out = append(out, s)
		}
		return out, nil
	})
}
