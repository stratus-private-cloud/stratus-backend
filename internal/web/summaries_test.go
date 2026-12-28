package web_test

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stratus-private-cloud/stratus-backend/internal/auth"
	"github.com/stratus-private-cloud/stratus-backend/internal/calendar"
	"github.com/stratus-private-cloud/stratus-backend/internal/contacts"
	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/web"
)

type countedCalendars struct {
	*calendar.Service
	reads *atomic.Int64
}

func (c countedCalendars) Objects(ctx context.Context, owner, name string) ([]db.CalendarObject, error) {
	c.reads.Add(1)
	return c.Service.Objects(ctx, owner, name)
}

type countedContacts struct {
	*contacts.Service
	reads *atomic.Int64
}

func (c countedContacts) Contacts(ctx context.Context, owner, book string) ([]db.Contact, error) {
	c.reads.Add(1)
	return c.Service.Contacts(ctx, owner, book)
}

// TestACollectionIsDecodedOncePerToken is #667: the search, the contacts list
// and /status each read and parsed every event and every vCard on every
// request, and a vCard carries its photograph.
func TestACollectionIsDecodedOncePerToken(t *testing.T) {
	t.Parallel()
	s, thumbs, meta := pieces(t)
	creds := credentials()
	var events, cards atomic.Int64
	h := web.Handler(web.Deps{
		Version: version, BuildDate: buildDate, Verifier: creds,
		Sessions: auth.NewSessions(creds, auth.DefaultSessionTTL), Shares: auth.NewShares(creds, []byte("a secret for the tests")),
		Files: s, Thumbs: thumbs, Index: meta, Indexing: indexing(meta), Playback: web.Playback{},
		Calendars: countedCalendars{Service: calendar.New(meta), reads: &events},
		Contacts:  countedContacts{Service: contacts.New(meta), reads: &cards},
	})
	cookie := signIn(t, h)
	putEvent(t, meta, calendar.DefaultName, "lunch", "DTSTART:20240305T120000Z", "SUMMARY:Lunch with Doc Brown")
	putContact(t, meta, contacts.DefaultName, "doc", "FN:Emmett Brown", "EMAIL:doc@example.com")

	page := func(path string) string {
		t.Helper()
		rec := get(t, h, path, cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d", path, rec.Code)
		}
		return rec.Body.String()
	}
	for _, path := range []string{"/search?q=brown", "/search?q=holiday.jpg", "/status", "/contacts/" + username + "/contacts/", "/search?q=brown"} {
		page(path)
	}
	if e, c := events.Load(), cards.Load(); e != 1 || c != 1 {
		t.Errorf("five pages read the calendar %d times and the address book %d, want once each", e, c)
	}

	// A write moves the collection's token, and the next page reads again.
	putContact(t, meta, contacts.DefaultName, "marty", "FN:Marty McFly")
	putEvent(t, meta, calendar.DefaultName, "dance", "DTSTART:20240306T120000Z", "SUMMARY:Enchantment under the sea")
	if body := page("/search?q=marty"); !strings.Contains(body, "Marty McFly") {
		t.Error("a contact written after the first search is not found")
	}
	if body := page("/search?q=enchantment"); !strings.Contains(body, "Enchantment under the sea") {
		t.Error("an event written after the first search is not found")
	}
	if body := page("/contacts/" + username + "/contacts/"); !strings.Contains(body, "Marty McFly") || !strings.Contains(body, "Emmett Brown") {
		t.Error("the contacts list lacks one of the two")
	}
	if e, c := events.Load(), cards.Load(); e != 2 || c != 2 {
		t.Errorf("after a write to each, the calendar was read %d times and the address book %d, want twice each", e, c)
	}
}
