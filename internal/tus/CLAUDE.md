# internal/tus

Resumable uploads over the storage port's upload half (#122): `POST`
creates, `HEAD` reports, `PATCH` appends. Hand-written, since tusd brings a
storage abstraction of its own.

- **`Upload-Metadata: filename` is a path from the origin** (#285): it begins
  with `files/`, the collection name comes from the composition root, and
  anything else is a `400` naming the collection.
- Deferred length is neither implemented nor advertised.
- A `HEAD` on an upload holding every byte finishes it (#656).
- A store outage is `503` with `Retry-After` (#609).
