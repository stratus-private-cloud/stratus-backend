package dav_test

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stratus-private-cloud/stratus-backend/internal/calendar"
	"github.com/stratus-private-cloud/stratus-backend/internal/contacts"
	"github.com/stratus-private-cloud/stratus-backend/internal/dav"
	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/files/filestest"
)

// countingObjects counts the reads of one object or one contact, body and all.
type countingObjects struct {
	db.Store
	reads *atomic.Int64
}

func (c countingObjects) CalendarObject(ctx context.Context, id int64, name string) (db.CalendarObject, error) {
	c.reads.Add(1)
	return c.Store.CalendarObject(ctx, id, name)
}

func (c countingObjects) Contact(ctx context.Context, id int64, name string) (db.Contact, error) {
	c.reads.Add(1)
	return c.Store.Contact(ctx, id, name)
}

// TestASyncForETagsReadsNoObject is #667: a client syncing asks which members
// changed and fetches them with a multiget, and each used to be read here
// first, photograph and all, to answer with its ETag.
func TestASyncForETagsReadsNoObject(t *testing.T) {
	t.Parallel()
	_, meta := filestest.Backends(t)
	var reads atomic.Int64
	counted := countingObjects{Store: meta, reads: &reads}
	cal, book := calendar.New(counted), contacts.New(counted)
	ctx := t.Context()
	for _, name := range []string{"a", "b", "c"} {
		if _, err := cal.Put(ctx, "edu", calendar.DefaultName, name+".ics", icsEvent(t, name, "20240102T090000Z", ""), nil); err != nil {
			t.Fatal(err)
		}
		if _, err := book.Put(ctx, "edu", contacts.DefaultName, name+".vcf", person(name, "Somebody "+name), nil); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := cal.Object(ctx, "edu", calendar.DefaultName, "a.ics")
	if err != nil {
		t.Fatal(err)
	}

	sync := func(props string) string {
		return `<?xml version="1.0" encoding="utf-8"?><D:sync-collection xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" ` +
			`xmlns:A="urn:ietf:params:xml:ns:carddav"><D:sync-token/><D:sync-level>1</D:sync-level><D:prop>` + props + `</D:prop></D:sync-collection>`
	}
	for path, h := range map[string]http.Handler{
		"/calendars/edu/default/": withUser(dav.CalDAV("/calendars/", cal), "edu"),
		"/contacts/edu/contacts/": withUser(dav.CardDAV("/contacts/", book), "edu"),
	} {
		reads.Store(0)
		rec := do(t, h, "REPORT", path, sync("<D:getetag/><D:getlastmodified/><D:getcontenttype/>"), "Content-Type", "application/xml")
		body := rec.Body.String()
		wellFormed(t, body)
		if rec.Code != http.StatusMultiStatus || strings.Count(body, "<getetag") != 3 || strings.Count(body, "GMT</getlastmodified>") != 3 {
			t.Fatalf("%s: a sync for ETags = %d\n%s", path, rec.Code, body)
		}
		if n := reads.Load(); n != 0 {
			t.Errorf("%s: a sync for ETags read %d objects, want none", path, n)
		}
		if strings.HasPrefix(path, "/calendars/") && !strings.Contains(body, "&#34;"+stored.ETag+"&#34;") {
			t.Errorf("the ETag a sync answers is not the object's %q:\n%s", stored.ETag, body)
		}

		// The text is still there for whoever asks for it, or for its length.
		for _, props := range []string{"<C:calendar-data/><A:address-data/>", "<D:getcontentlength/>"} {
			reads.Store(0)
			rec = do(t, h, "REPORT", path, sync(props), "Content-Type", "application/xml")
			if n := reads.Load(); n != 3 || strings.Contains(rec.Body.String(), ">0</getcontentlength>") {
				t.Errorf("%s: a sync for %s read %d objects, want 3:\n%s", path, props, n, rec.Body.String())
			}
		}
		if !strings.Contains(do(t, h, "REPORT", path, sync("<C:calendar-data/><A:address-data/>"), "Content-Type", "application/xml").Body.String(), "BEGIN:V") {
			t.Errorf("%s: a sync asked for the text answers none", path)
		}
	}
}
