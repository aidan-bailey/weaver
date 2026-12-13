package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ServerLogRepository persists the server activity log (server_logs).
type ServerLogRepository struct {
	db *sql.DB
}

// NewServerLogRepository creates a ServerLogRepository.
func NewServerLogRepository(db *sql.DB) *ServerLogRepository {
	return &ServerLogRepository{db: db}
}

// serverLogWriteQuery takes the whole batch as one JSON array, so the
// nullable UUIDs never go through pq.Array. The columns omitempty drops
// arrive as NULL and are stored as their defaults.
const serverLogWriteQuery = `
INSERT INTO server_logs (id, logged_at, kind, source, name, trigger, outcome, error_key, duration_ms, request_id,
	method, path, status, remote_addr, user_agent, attempt, actor_type, user_id, user_email, key_type, key_id,
	key_name, namespace_id, namespace_slug, project_id, work_item_id, item_display_id, session_id,
	conversation_id, metadata, size_bytes)
SELECT x.id, x."time", x.kind, x.source, x.name, COALESCE(x.trigger, ''), x.outcome, COALESCE(x.error_key, ''),
	COALESCE(x.duration_ms, 0), COALESCE(x.request_id, ''), COALESCE(x.method, ''), COALESCE(x.path, ''),
	COALESCE(x.status, 0), COALESCE(x.remote_addr, ''), COALESCE(x.user_agent, ''), COALESCE(x.attempt, 0),
	COALESCE(x.actor_type, ''), x.user_id, COALESCE(x.user_email, ''), COALESCE(x.key_type, ''), x.key_id,
	COALESCE(x.key_name, ''), x.namespace_id, COALESCE(x.namespace_slug, ''), x.project_id, x.work_item_id,
	COALESCE(x.item_display_id, ''), x.session_id, x.conversation_id, x.metadata, x.size_bytes
FROM jsonb_to_recordset($1::jsonb) AS x(id uuid, "time" timestamptz, kind text, source text, name text,
	trigger text, outcome text, error_key text, duration_ms bigint, request_id text, method text, path text,
	status int, remote_addr text, user_agent text, attempt int, actor_type text, user_id uuid, user_email text,
	key_type text, key_id uuid, key_name text, namespace_id uuid, namespace_slug text, project_id uuid,
	work_item_id uuid, item_display_id text, session_id uuid, conversation_id uuid, metadata jsonb,
	size_bytes int)
ON CONFLICT (id) DO NOTHING`

// Write inserts a batch in one statement. An entry whose ID is already
// stored is skipped. It sets each entry's SizeBytes to the length of its
// JSON encoding without the size.
func (r *ServerLogRepository) Write(ctx context.Context, entries []model.ServerLogEntry) error {
	if len(entries) == 0 {
		return nil
	}
	for i := range entries {
		entries[i].SizeBytes = 0
		raw, err := json.Marshal(entries[i])
		if err != nil {
			return fmt.Errorf("encoding server log entry %s: %w", entries[i].ID, err)
		}
		entries[i].SizeBytes = len(raw)
	}
	batch, err := json.Marshal(entries)
	if err != nil {
		return fmt.Errorf("encoding server log batch: %w", err)
	}
	if _, err := r.db.ExecContext(ctx, serverLogWriteQuery, string(batch)); err != nil {
		return fmt.Errorf("writing server log batch: %w", err)
	}
	return nil
}

// TotalBytes returns the summed size of every stored entry.
func (r *ServerLogRepository) TotalBytes(ctx context.Context) (int64, error) {
	var n int64
	if err := r.db.QueryRowContext(ctx, `SELECT COALESCE(sum(size_bytes), 0)::bigint FROM server_logs`).Scan(&n); err != nil {
		return 0, fmt.Errorf("summing server log size: %w", err)
	}
	return n, nil
}

// serverLogDeleteOlderThanQuery looks at the oldest $2 entries only, so a
// table with nothing old costs one bounded scan of the primary key.
const serverLogDeleteOlderThanQuery = `
DELETE FROM server_logs WHERE id IN (
	SELECT o.id FROM (SELECT id, logged_at FROM server_logs ORDER BY id LIMIT $2) o
	WHERE o.logged_at < $1)`

// DeleteOlderThan looks only at the oldest limit entries and deletes those
// logged before cutoff.
func (r *ServerLogRepository) DeleteOlderThan(ctx context.Context, cutoff time.Time, limit int) (deleted int, err error) {
	res, err := r.db.ExecContext(ctx, serverLogDeleteOlderThanQuery, cutoff.UTC(), limit)
	if err != nil {
		return 0, fmt.Errorf("deleting old server log entries: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("counting deleted server log entries: %w", err)
	}
	return int(n), nil
}

// serverLogDeleteOldestQuery looks at the oldest $1 entries and deletes those
// whose removal is still needed to free $2 bytes: each entry's "before" is the
// size of the entries ahead of it, so the one that brings the total to $2 is
// the last to go and none after it is touched. A $2 of zero or less deletes
// nothing.
const serverLogDeleteOldestQuery = `
WITH oldest AS (
	SELECT id, sum(size_bytes) OVER (ORDER BY id) - size_bytes AS before
	FROM (SELECT id, size_bytes FROM server_logs ORDER BY id LIMIT $1::int) o
), gone AS (
	DELETE FROM server_logs WHERE id IN (SELECT id FROM oldest WHERE before < $2::bigint) RETURNING size_bytes
) SELECT count(*), COALESCE(sum(size_bytes), 0)::bigint FROM gone`

// DeleteOldest deletes the oldest entries, at most limit of them, stopping
// with the entry whose removal brings the freed size to minBytes or more, and
// returns how many it deleted and their size. A minBytes of zero or less
// deletes nothing.
func (r *ServerLogRepository) DeleteOldest(ctx context.Context, limit int, minBytes int64) (deleted int, freedBytes int64, err error) {
	if err := r.db.QueryRowContext(ctx, serverLogDeleteOldestQuery, limit, minBytes).Scan(&deleted, &freedBytes); err != nil {
		return 0, 0, fmt.Errorf("deleting the oldest server log entries: %w", err)
	}
	return deleted, freedBytes, nil
}
