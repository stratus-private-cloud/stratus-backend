# internal/db

The metadata port: repository interfaces, hand-written SQL per driver, **no
ORM**. Drivers: `sqlite` (modernc), `postgres` (pgx), `mysql`
(go-sql-driver), all pure Go, all passing `dbtest`. `sqlutil` holds what the
three share and not one line of SQL.

**Hard rule: no driver-specific SQL or type leaks outside its package.** The
schema shape is each driver's own business; nothing compares the three.

## Migrations

- **Added, never edited.** `0001_schema.sql` was rewritten in place once,
  before anything was deployed (#269); the paragraphs beside each column are
  in that file. The three drivers carry the same list of numbers, so an
  engine with nothing to do carries an empty file.
- **A database newer than the build is refused at startup.** Rolling an image
  back past a migration is a container that will not start, which is why a
  release is taken on the demo first.
- **Migrating takes the engine's own lock** (#242), before the first
  statement. `MigrationLocker` is optional: PostgreSQL holds
  `pg_advisory_xact_lock` in a transaction for the run; MySQL holds
  `GET_LOCK` on one connection, named with the schema hashed in because the
  name is server-wide, and hands the connection `driver.ErrBadConn` if the
  release fails. Kept although there is one instance (#192): a rolling deploy
  overlaps two for seconds.

## What each engine needed

- **SQLite's DSN takes no parameters.** WAL, `foreign_keys`, `busy_timeout`
  and `_txlock=immediate` are set by the adapter. Without the last, a
  transaction that reads before it writes fails the upgrade with
  `SQLITE_BUSY` at once: 22 of 60 concurrent writes failed.
- **MySQL** (#27) cannot index a `TEXT` path, so uniqueness rides on
  `path_hash`; it has no `RETURNING`; a subquery may not name the table being
  written, so the non-empty-directory guard goes through a derived table with
  a `LIMIT`. The schema pins `utf8mb4_0900_bin`, or `Photo.jpg` and
  `phóto.jpg` are one row.
- **SQLite's `LIKE` ignores ASCII case** (#655), so its subtree predicate is
  `db.SubtreeRange`; the other two use `sqlutil.Under`, a `LIKE`, because a
  range depends on what a collation does with a slash.
- **`dbtest.RunHostileNames`** (#672) takes one tree with an accent, another
  case, `%`, `_` and a backslash through size, find, `FilesNamed`, move,
  trash and restore. Three hand-written adapters mean the suite is the only
  thing that makes one fix reach all of them.

## The tree

- **A directory moves with everything under it in one statement**;
  `db.ValidateMove` refuses a directory into itself.
- **That a directory with anything in it cannot be deleted or moved is a
  `NOT EXISTS` in SQL; that a row's parent exists is Go**
  (`files.requireParent`). A foreign key was refused on price: it cannot see
  `is_dir`, the root has no row, and it would not simplify the drivers.
- `ListFiles` orders by `is_dir DESC, path`, which is the order
  `files_owner_parent` is built in: 58 ms to 0.3 ms on 100k files (#160).
- Listing by size or mtime has `files_owner_parent_size`/`_mtime` on SQLite
  and PostgreSQL, with a row comparison as cursor; MySQL gets neither index
  and the expanded form, since its `parent_path(500)` prefix cannot serve an
  `ORDER BY` (#251).
- `HeldKeys` and `FilesHolding` ask which of a list of keys a file row names
  now, for the sweep (#553, #685).

## Search: `db.Finder`

**The port says what a search means and not how** (#259): a whole word of a
name, a title, an album artist, an album or what a camera recorded; several
words are a phrase; ordered by path (or the group key) so a cursor resumes;
optionally under one folder (#329). **Ranking, partial words, substrings and
accents are promised by nobody**, and `dbtest` is written to that floor --
with words of four letters or more, because MySQL's FULLTEXT drops shorter
tokens and stopwords.

- The column is the **name** (what is left of the path after the parent),
  with separators flattened to spaces before the engine sees them.
- **PostgreSQL**: a generated `tsvector` (`'simple'`) under GIN,
  `phraseto_tsquery`. For one tag column it filters by the combined GIN and
  decides with `to_tsvector(col) @@ q`.
- **MySQL**: a stored flattened-name column under `FULLTEXT`, the one column
  not binary-collated, and a key per tag column since `MATCH` must name a
  key's exact columns. Boolean mode, term quoted, operators dropped.
- **SQLite**: FTS5 `unicode61` over the generated column, **maintained by
  triggers** (#261) so a subtree move stays one statement. The update
  triggers fire only when a word changed (#665, migration 0019). **The join
  is a `CROSS JOIN` driven from the index**: 3.9 s to 0.37 ms for a term that
  matches nothing.
- **Text for a photograph or a track is folded in Go** (`Media.Fold`, #85,
  #262): camera, year, town and country (#682, from `internal/places`),
  title, artist, album, album artist. Changing what is folded is a
  `media.Version` bump, never an SQL backfill; the place was the exception
  and went through `App.namePlaces` and `db.PlacesGeneration`.
- **An artist and an album are buckets of their own** and the track bucket
  matches the title alone. Their cursor is the group key (`db.TagCursor`);
  no collation is promised.
- **`Music.Search` is a different promise**: a substring, for OpenSubsonic's
  search-as-you-type. SQLite has a trigram FTS5 for it (310 ms to 1.5 ms);
  PostgreSQL and MySQL still scan, measured and left (#262).

## Music and media

- **An album is a `GROUP BY` over tags, not a row.** An album artist has one
  spelling: `PutMedia` gives a track the spelling most tracks carry, matched
  on the folded `search_album_artist`, which has its own index (#664,
  migration 0018; a first pass over 50k tracks went from 27m50s to 2m10s on
  SQLite).
- One artist's albums are a statement of their own (#666): behind
  `(? = '' OR ...)` SQLite did not use its index. A genre has an index on
  MySQL alone (migration 0020).
- **`media.sort_at` is a column**, the camera's date or the file's arrival,
  written by `PutMedia` in the same upsert: 677 ms to 1.7 ms a gallery page.
  Months are found by one seek each, not a `GROUP BY`.
- **`thumb_state`, `thumb_blob_key`, `thumb_generation`, `thumb_at`**
  (migration 0002, #341) say what became of a file's pictures. `PutMedia`
  does not write them. Read in batch by `MediaStates`, walked by
  `PendingThumbs`; a refusal is offered again after seven days, in the query.
- **A media row records the validator it was extracted from**, and a
  `retry_at` when the bytes could not be reached (#157).
- All three drivers map a foreign-key violation to `ErrNotFound`, for a
  notice naming a row deleted since.

## Other tables

- **`trash`** is a table of its own, not a `deleted_at` (#274): the unique
  index is `(owner_id, path)` and every read would have had to filter. A
  deletion is a batch id; its root is `MIN(path)`. A blob nobody can account
  for is a row with `owner_id = ''` and `path = ''` (#276).
- **`uploads`**: an upload in progress is a row with its offset and the
  marshalled running SHA-256.
- **`embeddings`** hangs off media's key, with the model and the blob key.
- **`settings`** also holds what is not a setting: the SFTP host key, the
  share secret, the last sweep, `PlacesGeneration`.
- Calendars and contacts keep a change counter and tombstones for
  `sync-collection`, in tables of their own each.
