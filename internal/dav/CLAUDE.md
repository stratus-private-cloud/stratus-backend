# internal/dav

WebDAV, CalDAV and CardDAV. The whole origin is one collection (#279): a
read-only root listing `files/` and the generated mounts. Which half answers
a URL -- this package or `internal/web` -- is the method, decided in
`internal/app`.

## Two libraries, split by method

**`golang.org/x/net/webdav` answers `PROPFIND`; `emersion/go-webdav` answers
the rest. The one that can express a property answers `PROPFIND`.** emersion
has a fixed property set and no hook; x/net's `DeadPropsHolder` has one, and
its weak spots (a `PUT` through `OpenFile`, no `If-Match`) are about writing.

- `propfind.go` is **built per request**, with a cache of what the listing
  returned: x/net reopens every resource. 204 lookups to 4 for fifty children
  (`TestPropfindDoesNotAskOncePerChild`).
- **`ETager` and `ContentTyper` are not optional here.** Without the first, a
  listing's validator disagrees with a `GET`'s; without the second x/net
  reads 512 bytes, which this read-only filesystem refuses -- a `Depth: 1`
  of a camera roll died with a 500. Lesson kept: an assertion that only
  checks the first thing written cannot tell a listing from a failure.
- A collection's href ends in a slash.
- **`Depth: infinity` (and an absent header) is refused** with `403` and
  `DAV:propfind-finite-depth` (#160), read in `depth.go`. 100k files were
  44 MB of XML in 310 MB of heap.
- **A `PUT`'s `Content-Length` is read before the library drops it** (#348),
  so the store sizes its buffer exactly.
- A store outage is `503` with `Retry-After` through a wrapper on the writer
  (#609), since go-webdav has nowhere to put a header on an error.

## Properties of our own

One namespace, each on the same terms: **a client that does not read it
works**, which is what keeps this inside principle 2.

- **`has-preview`** (#136, #341): what this build can read
  (`thumb.CanThumbnail`) and not what it already tried and refused, from one
  `MediaStates` per listing. `/thumb/` takes Basic so the client can follow it.
- **`source`** (#431): on a file under `/photos/`, `/videos/` or `/music/`,
  its address under `/files/` -- the only path a share link, `/thumb/` and
  HLS answer at. Not in the trash.
- **`taken`, `width`, `height`, `camera`, `location`, `duration`, `place`**:
  answered **only to a `PROPFIND` that names one** (`asksForInfo`), because
  under `/files/` each is a `MediaByFile` per row.
- **`share-key`** on `/` (#661), only when named: it is a credential.
- **`deleted-from`** on a deletion in the trash.

The adapter takes `dav.Index` (`db.Finder` plus `MediaStates`), not the
repository: an adapter that could write a media row eventually will.

## SEARCH

`SEARCH` with `DAV:basicsearch`, RFC 5323 (#327), advertised as `DASL` on
`OPTIONS` of `/files/` and of `/`. It added one field to `db.Finder`
(`FindFilter.Under`, #329) and no schema.

- **`DAV:contains` matches the name, not the content** (5.16 leaves it to the
  server). `DAV:like` would promise substrings the port refuses.
- The scope is the tree or a folder in it; anything else is
  `DAV:search-scope-valid`. A narrow scope is a smaller answer, never a
  faster search (PostgreSQL: 2.5 ms whole, 38 ms scoped, on 100k files).
- **No cursor**: capped at 200, and a cut answer says so with `507` inside
  the `207`.

No client in the README's table speaks it; `stratus-app` does.

## Generated mounts

`/photos/`, `/videos/`, `/music/`, `/playlists/`, `/people/`, `/trash/`:
read-only, class 1, **outside the user's tree so nothing generated can
collide with a real file**. Names come from the feature packages
(`timeline`, `music`, `faces`, `trash`) so the pages and SFTP agree.

- **A file's bytes are opened on its first Read or Seek**: x/net opens every
  resource a `PROPFIND` lists (twenty photos were forty-two reads). A `GET`
  resolves the file before the library sees it, so a broken store is a 500
  and not x/net's 404.
- **Playlists are `.m3u8` generated per request** (#203); the ETag is a
  digest of the body. Names are unique in id order, case-insensitively.
  **Importing an `.m3u8` will not be built**: that is a sync engine.
- **The trash takes two writes** (stratus-app#179): `MOVE` of a whole
  deletion to `/files/` is `files.RestoreTo` and never replaces (`412`);
  `DELETE` is `DestroyTrashed`.

## Locks

Class 2 is advertised because Finder will not mount read-write without it,
and the locks are real (#174): `locks.go` enforces in front of the library.

- **In memory** (#192): a lock is a claim of minutes, and one instance is
  the design. The rows of #243 and their two thousand lines are gone.
- **The lock a write takes for itself has no timeout** (#677,
  `ForTheRequest`); a client's `LOCK` with none is refused.
- **`ifheader.go` is x/net's unexported parser copied byte for byte**, with
  its tests, excluded from lint. A parser bug here is a silent authorisation
  failure.
- Three differences from x/net, each found by litmus or its source: a tagged
  list must name what is written or a collection above it; a destination
  nobody locked is not an error; `Not` and `ETag` conditions are evaluated.
- Tokens are `opaquelocktoken:<n>`, guessable on purpose. A shared lock is
  `501`.
- **The table is the file layer's too** (#674): `app` makes one `Locks` and
  hands it to `files.WithLocks` and `HandlerWithLocks`, so a lock refuses a
  write from any door. `Hold` is the claim a `PUT` with no `If` takes; the
  gate marks its request `files.LocksSettled` so the layer does not ask again
  and meet that claim. `TestALockBindsEveryDoor`.

## CalDAV

`/calendars/`, `/calendars/<owner>/`, `.../<calendar>/`, `.../<name>`:
emersion's handler tells them apart by depth (#75).

- **A collection gets its trailing slash before the library sees it**; it
  compares with `==`. `/.well-known/caldav` is a `308`.
- **What is stored is the iCalendar encoded again**, so a `GET` and its ETag
  are the same bytes. `If-Match` is compared inside
  `internal/calendar`'s transaction.
- **A time range is `calendar.Overlaps`, not the library's matcher**, which
  ignores `RDATE` and anything but an event (#78, #79). `expand` is the same
  instances written out, applied after the filter. An unreadable date or rule
  is refused at `PUT`.
- **`MKCALENDAR`, `PROPPATCH`, `DELETE` of a calendar and `sync-collection`
  are answered in front of the library** (#399). `sync-token`, `getctag` and
  `supported-report-set` are spliced into its `PROPFIND` answer, held in a
  recorder up to 16 MiB (#676). A property `MKCALENDAR` cannot keep is
  dropped, not refused (DAVx5 sends `calendar-timezone`).
- **A sync answer comes from the changes query alone** (#667): a thousand
  contacts went from 184 ms to 23 on SQLite, 650 to 3 on PostgreSQL.
- Tombstones live thirty days; an older token is `valid-sync-token`.
- `default` is made on first look and cannot be deleted.

## CardDAV

`/contacts/`, the calendars' twin (#423): same depths, same slash, same sync
code (`writeSyncFeed`, `propfindExtras`), tables of its own.

- Only `PROPPATCH` is answered in front of the library.
- An address book advertises vCard 3.0 and 4.0; `addressbook-query` is asked
  of folded copies (RFC 6352's default collation ignores case).
- **`contacts.Encode` sorts a field's parameters** (#442): go-vcard writes
  them in map order, so one card had two ETags. A `GET` is answered from the
  stored bytes.

## litmus

**The only test here that did not come from our own reading of WebDAV**
(#173); its first run found a `SQLITE_BUSY` every test had missed. Built in
`build/litmus`, never shipped. **Each suite is held to the number it passes
today**: `basic`, `copymove`, `http` whole, `props` 10 of 14, `locks` 29 of
33. Fewer fails the build; more is a number to raise with a reason.
