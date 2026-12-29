-- Where playback was left (#687): one play queue, which another device picks
-- up, and a bookmark per track. No owner, as passkeys have none.
--
-- The queue's head is the row with id 1 and its entries are a table beside
-- it, so a deleted file leaves the queue by the cascade and takes its
-- bookmark with it. InnoDB makes the index a foreign key seeks on itself.
CREATE TABLE play_queue (
    id          INT          NOT NULL PRIMARY KEY,
    current_id  BIGINT       NULL,
    position_ms BIGINT       NOT NULL,
    changed_at  BIGINT       NOT NULL,
    changed_by  VARCHAR(255) NOT NULL,

    CONSTRAINT play_queue_current FOREIGN KEY (current_id) REFERENCES files (id) ON DELETE SET NULL
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_bin;

CREATE TABLE play_queue_entries (
    position INT    NOT NULL PRIMARY KEY,
    file_id  BIGINT NOT NULL,

    CONSTRAINT play_queue_entries_file FOREIGN KEY (file_id) REFERENCES files (id) ON DELETE CASCADE
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_bin;

CREATE TABLE bookmarks (
    file_id     BIGINT NOT NULL PRIMARY KEY,
    position_ms BIGINT NOT NULL,
    comment     TEXT   NOT NULL,
    created_at  BIGINT NOT NULL,
    changed_at  BIGINT NOT NULL,

    CONSTRAINT bookmarks_file FOREIGN KEY (file_id) REFERENCES files (id) ON DELETE CASCADE
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_bin;
