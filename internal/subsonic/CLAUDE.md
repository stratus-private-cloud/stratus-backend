# internal/subsonic

OpenSubsonic at `/rest/`, written by hand against the specification. The
package comment says what shapes it: the status is inside the envelope,
credentials are parameters, and a declared field is a claim.

## Where playback was left (#687)

- **`formPost` is a rewrite at the door**: a form `POST` becomes a copy of
  the request with the form on its query string, where every handler reads,
  so no handler knows. The copy is what keeps a password out of the request
  log. 1 MiB.
- **One play queue, not one per client**: picking it up elsewhere is its
  purpose. Entries are a table with a foreign key, so a deleted file leaves
  by the cascade and `current` becomes none.
- **A save does not check each track** as a playlist edit does: a client
  saves at every change of track. A file that is not there refuses the whole
  save (the foreign key); one that is not audio is left out on read.
- **Saved through `internal/music`**, which has the transaction; read
  straight from the port.
- **`indexBasedQueue` is not answered and not advertised.**
- No owner on the tables, as passkeys have none.
