# internal/files

The feature that owns what a file is: **a database row plus a blob**, the
same from every protocol. The two writes cannot be atomic across two seams,
so the mitigation is the order.

## Writing

- **Blob first, row second.** A failure leaves an orphan blob the sweep
  collects, never a row over nothing.
- **A write takes a fresh key, and the commit drops what lost** (#272):
  `replace` reads the row it displaces inside the transaction, and the caller
  drops that blob and everything derived from it afterwards. `Write`,
  `CompleteUpload`, `Copy` and `Remove` all do. A reader that seeks after the
  commit fails loudly; accepted.
- **The error from that tidy-up is swallowed, and it is the only one this
  package swallows**: the write happened.
- **The parent check holds a lock** (#673): `requireParent` is a read, so a
  rename could commit between it and the insert. A read-write lock around the
  transaction, never around the bytes: `adding` for what puts rows in,
  `moving` for `Move` and `Remove`. `FOR UPDATE` does not work here.
  `filestest.NoRowUnderAFolderThatLeft` races them per engine.
- **A write asks WebDAV's lock table first** (#674, `Locks`, `ErrLocked`):
  `Write`, `Move`, `MoveOver`, `Remove`, `Copy`'s destination, and an upload
  when it begins and when it completes. Zero depth, so a folder is removed
  over a locked file inside it, as WebDAV's own `DELETE` is. `Mkdir` does not
  ask: parallel uploads make the same folder. Nil outside the server.
- **`MoveOver` replaces a file in one transaction** (#688), for SFTP's
  `posix-rename`; the replaced blob is dropped, not trashed.
- `Adopt` writes rows for keys it did not choose and touches no blob (#24).
  Such rows have no ETag.
- A watcher is told which file was written; `internal/app` points it at the
  indexer. It takes no context, because the work outlives the request.

## Copying

- **A tree copy writes every blob, then every row in one transaction**
  (#43). A failure leaves the destination untouched and orphans for the sweep.
- **The blob is not shared between the two rows**: `Remove` deletes blobs as
  it commits. The store's `Copy` makes the second one (#670); a row with no
  validator is still read here so it gets hashed.
- **Room is asked for first, as if every copy took some** (`roomFor`,
  `ErrNoSpace`, `507` on the wire).

## Resumable uploads

- The row carries the offset and the running SHA-256, marshalled between
  requests, so completing does not read the object back. If the store kept
  less than was read, the hash is dropped and the read-back happens.
- **A completion that failed can be asked again, and a `HEAD` asks** (#656).
  Completing runs under a context the request cannot cancel.
- `CollectUploads` runs on the collector's tick; nothing else can see an
  abandoned upload.

## Trash

- **A delete moves rows into `trash` and touches no bytes** (#274). It frees
  nothing; `EmptyTrash` does, after `STRATUS_TRASH_RETENTION` (thirty days;
  `never` skips that pass only).
- **`DestroyTrashed` finishes what it started** (#658): rows in one
  transaction, then the blobs under a context that outlives the caller.
- Restore is one transaction; a taken name lands beside it and folders are
  rebuilt. `RestoreTo` is WebDAV's `MOVE` out of the trash and never replaces.
- What the move costs is the cascades: media rows, stars and playlist entries
  go with the file, so a restore is re-indexed.

## The sweep: `Collect`

The net, not the routine collector: what reaches it is what nobody announced.

- **The database is read first and the store second**, or a row written in
  between has its blob listed as unreferenced. Trashed keys count as
  referenced.
- **An original nobody claims is moved to the trash, not destroyed** (#276):
  it is as likely a database that went wrong as a file that rotted. Asked
  again in the transaction that files it (#553, `HeldKeys`).
- **An empty index against a non-empty store is refused** (`ErrEmptyIndex`).
- **A derived object is garbage when its parent is gone, or its leaf does not
  name `DerivedGeneration`** (#161); a `cache-` object a week after it was
  written. One with no parseable parent is left alone. Decided at the end of
  the listing, so a failed listing deletes nothing.
- **A file whose blob is missing is reported** (#685): each key is crossed
  off as it is listed, and what is left is asked of `FilesHolding` and of
  `Stat`. `Collected.Missing`, twenty paths in the log at error level, a
  line on `/status`. Nothing is repaired; the trash is not looked at.
- `dropBlob` lists `derived/<key>/` and takes it with the blob.
- **The clock is the last pass's, written down** (#657, `STRATUS_GC_LAST`
  beside the settings), asked about at start and hourly. An install with none
  starts counting instead of sweeping.

## Backups

**The database is backed up into the blob store** (#398), every
`STRATUS_BACKUP_INTERVAL`, as a SQLite file whatever the engine (`VACUUM
INTO`; PostgreSQL and MySQL do not have it yet, #425). The blob is written
under `BackupPrefix` + its time and filed as a row in `STRATUS_BACKUP_DIR`.
The sweep skips the prefix, `AdoptBackups` files unclaimed ones at start, and
rotation destroys rather than trashes.

## Keys

`newBlobKey` and `DerivedKey` own the shape of a key; see `internal/storage`.
Derived objects are `derived/<blobkey>/<generation><leaf>` and have no row.
