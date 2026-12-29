# internal/lookup

Music metadata from outside, opt-in (#217): MusicBrainz for which record an
album is, the Cover Art Archive for its front cover, LRCLIB for a track's
words. Chosen because none needs a key.

- **Off by default**: on means artist, album and title tags leave the
  machine, and the README says what is sent to whom.
- **A pass in the indexer's shape**: what is pending is a query, nothing is
  enqueued.
- **What comes back is rows, never bytes in a file.** `album_lookups` is
  keyed by album artist and name; `lyrics` hangs off the file with the etag
  it was fetched against. Read by Subsonic (`getLyricsBySongId`, `getLyrics`,
  `getAlbumInfo2`) and the album page.
- **Refused, not deferred: correcting tags.** Also out: fingerprinting, keyed
  services, biographies.

## Politeness

- One request a second per service, a pacer each, and a `User-Agent` naming
  the project.
- **A 503 or 429 ends that service's half of the pass.** Refused: again in an
  hour. Nothing found: in a month. Found: never.
- **LRCLIB's 503 is about the track, not the client** (measured): it is
  fetching it. The pass goes on and the track is asked again in an hour plus
  up to half an hour of jitter (`0005_lyrics_busy.sql`). Its 429 is a refusal.
- **MusicBrainz limits per address and Fly's egress is shared**, so a 503 can
  arrive undeserved: the album waits an hour and the loop comes back for the
  rest a minute later.

## Identifying an album

- **A MusicBrainz id in the tags is the answer** and is not searched.
- A search result under a score of ninety is not believed: a wrong cover is
  worse than none.
- Four questions at most: the artist as tagged, then the first of several
  names ("A, B", "A feat. B"), then both with the **edition** taken off the
  title ("(Deluxe)", "[Remastered]"). "(Live)" and "(Remix)" stay. That
  found 20 of 73 unidentified albums; `SearchVersion` 2 asked them again.

## The cover

A derived object under one of the album's tracks, so the sweep takes it with
the track; the row says which. When it is gone the read path tells the row
and the next pass fetches it again. It is the second place `Thumbs.Cover`
looks: after the folder, before the tag.
