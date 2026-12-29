# internal/incoming

The import folder (#257): `STRATUS_INCOMING_DIR` is swept into the library
through `files.Service.Write`. Scheduled from `internal/app`.

- **A file is finished when two passes agree about its size.** No fsnotify.
- **A taken name is renamed, never replaced** (` (2)` before the extension).
- **A failure leaves the file on disk** and the pass goes on; `/status`
  counts what is waiting and shows the last failure.
- The folder may not be inside `STRATUS_DATA_DIR`: refused at startup.
