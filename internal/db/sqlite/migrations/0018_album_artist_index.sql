-- What albumArtistSpelling asks on every PutMedia of a track (#664): the
-- spellings one folded album artist already has. No index served it, so each
-- call read every audio row and a first pass over a library grew with its
-- square. Equality on the first two columns and the GROUP BY on the third, so
-- the answer is read off the index.
-- Measured on fifty thousand tracks: a PutMedia went from 68 ms to 1.9, which
-- is what it costs without the query, and a first pass from 27m50s to 2m10s.
CREATE INDEX media_kind_search_album_artist ON media (kind, search_album_artist, album_artist);
