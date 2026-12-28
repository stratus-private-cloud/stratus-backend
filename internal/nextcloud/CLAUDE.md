# internal/nextcloud

`stratus import nextcloud` (#24): adopting an instance on S3 is rows and
nothing else, because a blob key is opaque and Nextcloud's objects keep
their `urn:oid:<fileid>` names. A subcommand, not a second binary.

- **The survey is the default and `--write` writes**, running the survey
  again first. Server-side encryption and a bucket per user are refused.
- **It reads all three engines, read-only**: `mode=ro` on SQLite, a read-only
  transaction on the others. This package is the one exemption from the
  depguard driver rules.
- **The rows carry no ETag.** Nextcloud's is a change token, and an ETag here
  means SHA-256 of the bytes. `--etag` reads the library once to make real
  ones.
- **A taken path is skipped, never replaced**, so an interrupted import is
  finished by running it again.
- **The survey counts what will not be adopted**: the sweep trashes every
  object no row claims (previews, versions, another user) and thirty days
  frees it. On the one real instance: 1358 objects against 674 files.
