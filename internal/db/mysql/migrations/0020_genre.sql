-- The tracks of one genre (#666), which TrackList answers for getSongsByGenre
-- and a random mix. Nothing served the predicate, so it read every track:
-- measured on fifty thousand tracks in twenty genres, a page of fifty went
-- from 144 ms to 21. Only here -- the other two engines were at 30 ms without
-- it and at 15 with it. A prefix, because a TEXT column is not indexed whole.
-- Genres did not move: it counts every track whichever way it reads them.
ALTER TABLE media ADD KEY media_kind_genre (kind, genre(191));
