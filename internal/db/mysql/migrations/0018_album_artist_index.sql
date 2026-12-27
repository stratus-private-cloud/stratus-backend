-- What albumArtistSpelling asks on every PutMedia of a track (#664): the
-- spellings one folded album artist already has. No index served it, so each
-- call read every audio row and a first pass over a library grew with its
-- square. Prefixes, as media_kind_artist_album has, because a TEXT column is
-- not indexed whole -- so the index finds the rows and does not cover them.
-- Measured on fifty thousand tracks: a PutMedia went from 112 ms to 5, which
-- is what it costs without the query, and a first pass from 50m39s to 5m40s.
ALTER TABLE media ADD KEY media_kind_search_album_artist (kind, search_album_artist(191), album_artist(191));
