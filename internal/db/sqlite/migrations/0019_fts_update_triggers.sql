-- The two update triggers fired on every UPDATE of their table (#665), so a
-- thumbnail verdict, a retry time or a new mtime deleted and re-inserted index
-- entries that had not changed. They name their columns now -- path and
-- parent_path for files, since search_name is generated from them and a
-- generated column is never in a SET -- and compare old with new besides,
-- because PutMedia's upsert sets the folded columns whether they moved or not.
-- Measured, one transaction a call: two thousand verdicts went from 1.05 s to
-- 0.1 s, and two thousand PutMedia that change nothing from 2.6 s to 1.2 s.
DROP TRIGGER files_fts_update;

CREATE TRIGGER files_fts_update AFTER UPDATE OF path, parent_path ON files
WHEN old.search_name IS NOT new.search_name BEGIN
    INSERT INTO files_fts (files_fts, rowid, search_name)
        VALUES ('delete', old.id, old.search_name);
    INSERT INTO files_fts (rowid, search_name) VALUES (new.id, new.search_name);
END;

DROP TRIGGER media_fts_update;

CREATE TRIGGER media_fts_update
AFTER UPDATE OF search_title, search_artist, search_album, search_album_artist ON media
WHEN old.search_title IS NOT new.search_title OR old.search_artist IS NOT new.search_artist
    OR old.search_album IS NOT new.search_album
    OR old.search_album_artist IS NOT new.search_album_artist BEGIN
    INSERT INTO media_fts (media_fts, rowid, search_title, search_artist, search_album, search_album_artist)
        VALUES ('delete', old.file_id, old.search_title, old.search_artist, old.search_album, old.search_album_artist);
    INSERT INTO media_fts (rowid, search_title, search_artist, search_album, search_album_artist)
        VALUES (new.file_id, new.search_title, new.search_artist, new.search_album, new.search_album_artist);
END;
