-- Where playback was left (#687): one play queue, which another device picks
-- up, and a bookmark per track. No owner, as passkeys have none.
--
-- The queue's head is the row with id 1 and its entries are a table beside
-- it, so a deleted file leaves the queue by the cascade and takes its
-- bookmark with it.
CREATE TABLE play_queue (
    id          INTEGER     PRIMARY KEY,
    current_id  BIGINT      REFERENCES files (id) ON DELETE SET NULL,
    position_ms BIGINT      NOT NULL,
    changed_at  TIMESTAMPTZ NOT NULL,
    changed_by  TEXT        NOT NULL
);

CREATE TABLE play_queue_entries (
    position INTEGER PRIMARY KEY,
    file_id  BIGINT  NOT NULL REFERENCES files (id) ON DELETE CASCADE
);

-- What the cascades from files seek on.
CREATE INDEX play_queue_current ON play_queue (current_id);
CREATE INDEX play_queue_entries_file ON play_queue_entries (file_id);

CREATE TABLE bookmarks (
    file_id     BIGINT      PRIMARY KEY REFERENCES files (id) ON DELETE CASCADE,
    position_ms BIGINT      NOT NULL,
    comment     TEXT        NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL,
    changed_at  TIMESTAMPTZ NOT NULL
);
