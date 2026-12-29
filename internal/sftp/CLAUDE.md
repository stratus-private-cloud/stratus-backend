# internal/sftp

The origin over SFTP, opt-in (#642, decided on #44): a fifth adapter over
`files.Service`, `golang.org/x/crypto/ssh` plus `github.com/pkg/sftp`'s
request server (736 KB together), on a listener `App.serveSFTP` opens, closes
and moves as `STRATUS_SFTP` and `STRATUS_SFTP_PORT` change.

- **The root is the origin's**: `files` and the generated collections beside
  it (#644), built from the same feature trees the WebDAV mounts use
  (`collections.go` is the twin of `internal/dav/generated.go`). Read-only,
  except a whole deletion in the trash: a rename into `/files/` restores it
  and a remove destroys it.
- **A write is a streamed `files.Write`**, committed when the client closes
  the handle and abandoned when it does not. Not the upload half of the
  port: that would be a transaction per 32 KB packet.
- **Writes are sequential**, since a blob store cannot fill a hole.
  `pkg/sftp` hands packets to eight workers, so up to 8 MiB ahead of the next
  byte is held and put in order; anything further, earlier or appended is
  `SSH_FX_OP_UNSUPPORTED`.
- **A read keeps the last MiB it went past**, because on S3 a step backwards
  is a new ranged GET. The buffer is trimmed at twice the window, not at
  every read (#671: 655 ms to 48 ms for 256 MiB).
- **`posix-rename` replaces a file** (#688): `PosixRenameFileCmder` calls
  `files.MoveOver`. A folder on either side of a taken name is refused.
- `statvfs` is `FreeSpace` as total and free alike, a pebibyte for a bucket.
- **The host key is a row in `settings`**, ed25519, made the first time and
  read back, so it travels with the backup and two overlapping processes
  serve the same one. `STRATUS_SFTP_HOST_KEY` wins. The settings page shows
  its fingerprint as `Derived`.
- **One throttle for every way in**: `App.verifier` is shared with HTTP.
  Password only. Mode, owner and times are accepted and ignored, because
  clients fail an upload when told no.
- A WebDAV lock is `files.ErrLocked` from the file layer and permission
  denied here (#674).
