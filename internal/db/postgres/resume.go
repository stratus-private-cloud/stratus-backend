package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
	"github.com/stratus-private-cloud/stratus-backend/internal/db/sqlutil"
)

// SetPlayQueue implements db.Resume.
func (r *repo) SetPlayQueue(ctx context.Context, q db.PlayQueue) error {
	q = q.Normalize()
	for _, clear := range []string{`DELETE FROM play_queue_entries`, `DELETE FROM play_queue`} {
		if _, err := r.q.ExecContext(ctx, clear); err != nil {
			return fmt.Errorf("empty the play queue: %w", mapErr(err))
		}
	}
	if len(q.FileIDs) == 0 {
		return nil
	}

	const head = `INSERT INTO play_queue (id, current_id, position_ms, changed_at, changed_by) VALUES (1, $1, $2, $3, $4)`
	_, err := r.q.ExecContext(ctx, head, sql.NullInt64{Int64: q.Current, Valid: q.Current != 0}, q.PositionMS, times.Arg(q.Changed), q.ChangedBy)
	if err != nil {
		return fmt.Errorf("save the play queue: %w", mapErr(err))
	}

	for start := 0; start < len(q.FileIDs); start += entryBatch {
		batch := q.FileIDs[start:min(start+entryBatch, len(q.FileIDs))]
		var values strings.Builder
		args := make([]any, 0, 2*len(batch))
		for i, fileID := range batch {
			if i > 0 {
				values.WriteString(", ")
			}
			fmt.Fprintf(&values, "($%d, $%d)", 2*i+1, 2*i+2)
			args = append(args, start+i, fileID)
		}
		query := `INSERT INTO play_queue_entries (position, file_id) VALUES ` + values.String()
		if _, err := r.q.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("fill the play queue: %w", mapErr(err))
		}
	}
	return nil
}

// PlayQueue implements db.Resume.
func (r *repo) PlayQueue(ctx context.Context) (db.PlayQueue, error) {
	const query = `SELECT COALESCE(current_id, 0), position_ms, changed_at, changed_by FROM play_queue WHERE id = 1`

	var q db.PlayQueue
	err := r.q.QueryRowContext(ctx, query).Scan(&q.Current, &q.PositionMS, times.Dest(&q.Changed), &q.ChangedBy)
	if err != nil {
		return db.PlayQueue{}, fmt.Errorf("read the play queue: %w", mapErr(err))
	}
	return q, nil
}

// PlayQueueTracks implements db.Resume.
func (r *repo) PlayQueueTracks(ctx context.Context) ([]db.Track, error) {
	query := `SELECT ` + joinedFileColumns + `, ` + joinedMediaColumns + `
		FROM play_queue_entries e
		JOIN files f ON f.id = e.file_id
		JOIN media m ON m.file_id = f.id
		WHERE m.kind = $1
		ORDER BY e.position`

	out, err := sqlutil.Collect(ctx, r.q, scanTrack, query, string(db.KindAudio))
	if err != nil {
		return nil, fmt.Errorf("list the play queue: %w", mapErr(err))
	}
	return out, nil
}

// PutBookmark implements db.Resume.
func (r *repo) PutBookmark(ctx context.Context, b db.Bookmark) error {
	b = b.Normalize()
	const query = `INSERT INTO bookmarks (file_id, position_ms, comment, created_at, changed_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (file_id) DO UPDATE SET position_ms = excluded.position_ms,
			comment = excluded.comment, changed_at = excluded.changed_at`

	_, err := r.q.ExecContext(ctx, query, b.FileID, b.PositionMS, b.Comment, times.Arg(b.Created), times.Arg(b.Changed))
	if err != nil {
		return fmt.Errorf("bookmark %d: %w", b.FileID, mapErr(err))
	}
	return nil
}

// DeleteBookmark implements db.Resume.
func (r *repo) DeleteBookmark(ctx context.Context, fileID int64) error {
	if _, err := r.q.ExecContext(ctx, `DELETE FROM bookmarks WHERE file_id = $1`, fileID); err != nil {
		return fmt.Errorf("delete the bookmark on %d: %w", fileID, mapErr(err))
	}
	return nil
}

// Bookmarks implements db.Resume.
func (r *repo) Bookmarks(ctx context.Context) ([]db.Bookmark, error) {
	const query = `SELECT file_id, position_ms, comment, created_at, changed_at
		FROM bookmarks ORDER BY changed_at DESC, file_id`

	out, err := sqlutil.Collect(ctx, r.q, func(rows *sql.Rows) (db.Bookmark, error) {
		var b db.Bookmark
		err := rows.Scan(&b.FileID, &b.PositionMS, &b.Comment, times.Dest(&b.Created), times.Dest(&b.Changed))
		return b, err
	}, query)
	if err != nil {
		return nil, fmt.Errorf("list bookmarks: %w", mapErr(err))
	}
	return out, nil
}
