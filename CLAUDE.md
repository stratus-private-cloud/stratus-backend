# Stratus backend

The server: one Go binary, one container, no sidecars.

The principles, the protocol surface and the working agreements are one level
up, in the workspace repo's `CLAUDE.md`. This file is what binds the whole
backend. **Each package's decisions live in a `CLAUDE.md` beside its code**,
which Claude Code loads when it works there, so a change and the paragraph
describing it are the same diff:

| where | what |
|---|---|
| `internal/web/` | the UI: constraints, content policy, sessions, share links, every page |
| `internal/dav/` | WebDAV, the two libraries, properties, SEARCH, mounts, locks, CalDAV, CardDAV, litmus |
| `internal/storage/` | the blob port, keys, uploads, s3, disk |
| `internal/db/` | the metadata port, migrations, per-engine SQL, search |
| `internal/files/` | row plus blob, copy, trash, the sweep, backups |
| `internal/media/` (+ `thumb/`, `stream/`) | ffmpeg, readers, the indexer; thumbnails; transcoding and HLS |
| `internal/semantic/`, `embed/`, `faces/` | search by content, the model helper, people |
| `internal/lookup/` | music metadata from outside |
| `internal/sftp/`, `tus/`, `incoming/`, `sniff/`, `nextcloud/`, `subsonic/` | one file each |
| `deploy/` | the manifests |

Write a decision where its code is. Keep each to the decision, its why, the
issue, the number that was measured and the test that guards it.

## Configuration

Everything through environment variables, readable from a `.env` file. No
config file format, no flags beyond `-version` and `-healthcheck`.

Each pluggable seam is **one DSN**, where the scheme selects the driver:

```
STRATUS_DB_DSN       sqlite:///data/stratus.db
                     postgres://user:pass@host:5432/stratus?sslmode=require

STRATUS_STORAGE_DSN  file:///data/blobs
                     s3://KEY:SECRET@s3.eu-west-1.amazonaws.com/bucket?region=eu-west-1
```

- **A DSN may carry secrets, so it is never logged verbatim.**
- **The password is held as configured, in the clear, by choice**:
  OpenSubsonic token auth is `md5(password + salt)`, which a bcrypt hash
  cannot compute. It is also what lets a deploy button work.
- **Most settings can also be stored, and the environment wins** (#397).
  `config.Settings` lists the ones that can change while the server runs,
  each with its default and parser; `internal/settings` decides what is in
  force (variable, then row, then default) as one snapshot swapped on a
  change. Not on the list: what opens the database and the store, the
  credentials, the Sentry DSN, `STRATUS_INCOMING_DIR`.
- **Everything on that list is read where it is used, not at startup.** The
  loops are `App.every`: a ticker at the interval in force, remade when it
  moves, and a loop at zero sleeps on the change channel. **The channel is
  taken before the value is read**; the race test found the other order.

## Architecture

Ports and adapters at **two** boundaries, storage and db, and nowhere else.
Deliberately not hexagonal: the domain is thin and the adapters are fat, the
hot path moves `io.Reader`s so the storage port is honestly I/O-shaped, and
an inbound port per protocol would be fiction.

```
cmd/stratus/              main: flags and exit codes
internal/app/             composition root: wiring, router, lifecycle
internal/config/          env and DSN parsing, secret redaction
internal/settings/        which value each editable setting has

internal/storage/         PORT + disk/, s3/, storagetest/
internal/db/              PORT + sqlite/, postgres/, mysql/, sqlutil/, dbtest/

internal/files/           cross-protocol file invariants
internal/music/           playlist edits in one transaction; the library as folders by tag
internal/calendar/        collections, objects, recurrence
internal/contacts/        address books, the vCard encoding
internal/timeline/        the library as folders by date
internal/trash/           the deletions as folders
internal/faces/  semantic/  lookup/  incoming/  nextcloud/  places/
internal/media/           extraction; thumb/ pictures; stream/ playback
internal/embed/           the model helper's client
internal/sniff/           what a file is, from its head
internal/auth/            credential verification, per-protocol adapters
internal/report/          errors to Sentry, as a slog handler

internal/dav/  tus/  subsonic/  web/  sftp/     inbound adapters
```

- **Composition root** (`app`) wires everything and owns the lifecycle.
  Nothing imports it. Choosing which protocol answers a URL is wiring, so it
  is here: `davOrBrowser` and `collectionOrBrowser` split by **method and
  nothing else** (#279). A browser cannot send `PROPFIND`; a client does not
  list with `GET`.
- **Ports** declare interfaces, sentinels and shared validation. **Entities
  live beside the port.**
- **Features** own what must look identical from every protocol. A feature
  package is created the day it has a reason: `music` for an edit that is a
  read and a write in one transaction (#196), `timeline` and `trash` because
  two adapters must generate the same names and may not import each other.
  Browsing music is `db.Music` directly: an album is a `GROUP BY`, not a row.
- **Inbound adapters** are the only packages that know status codes, XML
  namespaces or templates.

### Rules, enforced by `depguard`

- Inbound adapters do not import each other.
- Ports, features, `media` and `auth` do not import inbound adapters or `app`.
- No driver import outside its adapter package, `internal/nextcloud` excepted.
- No call site knows Sentry.

### Not created until something needs it

`httpx` (`http.ServeContent` is RFC 7233 already, and error shapes differ per
protocol); any job framework (a background pass is a goroutine `app` starts).

## Cross-cutting decisions

- Go, stdlib `net/http`, **no web framework**. Config over convention.
- **A path with no prefix in front of it starts where every other path
  starts**: the origin (#285).
- **Text answers are gzipped by the composition root** (#178,
  `internal/app/compress.go`), inside the request log, since there is no
  reverse proxy. A 200-file `PROPFIND` is 138 KB to 3.2 KB. Gated by content
  type, not route. Three rules with a test each: a partial response is never
  compressed; an existing `Content-Encoding` is left alone; a strong `ETag`
  is weakened. `Vary: Accept-Encoding` goes on every answer to a client that
  asked.
- **Principle 5 is a gate**: `deps.allow` lists every module linked into the
  binary, without versions, and `scripts/smoke.sh` checks the shipped one.
  `depguard` forbids imports in our code; this counts what arrives anyway.
- **Errors reach Sentry by being logged at error level, and by no other
  route** (#222, `internal/report`). Off by default. Our own budget: the same
  message once an hour, thirty events an hour.
- **A panic is a logged line in two places**: `recoverPanics` around the
  handler and `keepRunning` around each background loop, which restarts it a
  minute later. A file that panics a reader is a verdict on the file (#659).
- **One throttle for every way in**: `App.verifier` is built once and handed
  to every surface.
- **Numbers held, not hoped for**: coverage floors per package
  (`scripts/coverage.sh`), litmus counts, `deps.allow`, the binary size
  budget in `scripts/smoke.sh`. One that improves is raised in a commit.
- `minio-go` for S3, the client only; the suite runs against Silo (#116).
