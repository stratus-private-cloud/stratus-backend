# internal/storage

The blob port: `Put`, `Get` (ranged), `Copy`, `Delete`, `Stat`, `List`,
`FreeSpace`, and the upload half. Adapters: `disk` and `s3` (minio-go; the
conformance suite runs against Silo, #116). Both pass `storagetest`.

## Keys

- **A blob key is an opaque string the database owns**, never derived from
  the path or a hash. That is what lets a Nextcloud bucket be adopted without
  moving a byte (#24).
- `newBlobKey` files under `<kind>/<year>/<month>/<day>/<id>[.<ext>]` (#123),
  for somebody reading a data directory with no database. **Nothing parses it
  back.**
- **No key Stratus writes is a prefix of another, and no two differ only in
  case**: a filesystem cannot hold `a` and `a/b`, and a case-insensitive one
  would collapse a pair. The constructors own the shape (`newBlobKey`,
  `DerivedKey`); `ValidateKey` only owns what one key may contain, so an
  adopted key is not rejected.

## Uploads in several calls

`StartUpload`, `AppendUpload`, `UploadOffset`, `CompleteUpload`,
`AbortUpload` are required, not optional (#122).

- **The offset is a precondition, not a seek**: a retried chunk is a conflict
  rather than duplicated bytes.
- **The chunk size is the backend's problem** (S3 refuses a part under 5 MB).
- **What is read is kept** unless the store refuses it, even when the request
  has gone. `internal/files` depends on it for its running hash.
- Nothing an upload accepted is visible to `Get`, `Stat` or `List` until it
  completes.

## s3

- **Nothing on the local disk** (#28): 16 MiB parts from memory, and what is
  left is a *tail* object under `.stratus-uploads/` named for the part it
  will become. Ceiling: ten thousand parts, 156 GiB.
- **A `Put` of unknown length names its part** (#348): told nothing, minio
  allocates 528 MiB per request. The suite measures it: 24 MiB of unknown
  length inside 64 MiB (#416).
- **A body under a part is buffered whole so a 5xx can be retried** (#390).
- **A `503` or `SlowDown` minio-go gave up on is `storage.ErrUnavailable`**
  (#609): every adapter answers `503` with `Retry-After: 30`, logged at warn.
- `FreeSpace` is `storage.Unlimited`, a named constant so no UI prints nine
  exabytes.

## disk

- Writes go to `.tmp` and are renamed in; uploads live in `.uploads`. Neither
  is ever listed. `.tmp` is emptied when the store opens, `.uploads` is not.
- **`List` starts at the directory the prefix names** (#663), not the root:
  one blob's derived objects went from 3.8/43/135 ms (1k/10k/30k blobs that
  day) to 0.1 ms. Each step down is `Lstat`ed, so a symlink is nobody's
  second name.
- `FreeSpace` is `Statfs`' blocks available to a non-root process.

## Copy

**The store makes the copy, as well as it can** (#670): `CopyObject` on S3, a
hard link on disk, `storage.CopyThrough` (a `Get` into a `Put`) where that is
refused. 256 MiB on disk: 3.8 s to under a millisecond.

## List

A plain string prefix (`a/b` matches `a/bc`), order unspecified, an iterator.
**Rule for every query method: bounded by the caller is a slice, bounded by
what is stored is an iterator.**
