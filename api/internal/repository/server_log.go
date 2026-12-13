package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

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

// serverLogColumns are the columns of an entry. A list selects NULL for
// metadata, which it does not return, so a page does not carry every row's
// payload.
const (
	serverLogColumns = `id, logged_at, kind, source, name, trigger, outcome, error_key, duration_ms, request_id,
	method, path, status, remote_addr, user_agent, attempt, actor_type, user_id, user_email, key_type, key_id,
	key_name, namespace_id, namespace_slug, project_id, work_item_id, item_display_id, session_id,
	conversation_id, `
	serverLogListColumns = serverLogColumns + `NULL::jsonb AS metadata, size_bytes`
	serverLogGetQuery    = `SELECT ` + serverLogColumns + `metadata, size_bytes FROM server_logs WHERE id = $1::uuid`
)

// serverLogLikeEscaper makes a string literal inside an ILIKE pattern whose
// ESCAPE character is a backslash.
var serverLogLikeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// serverLogIDMargin is the slack an ID bound leaves around a time bound for an
// entry whose ID and Time were read a moment apart.
const serverLogIDMargin = time.Second

// serverLogPageLimit is the page size a filter's Limit asks for: the default
// for none, at most the maximum.
func serverLogPageLimit(limit int) int {
	if limit < 1 {
		return model.DefaultServerLogPageLimit
	}
	return min(limit, model.MaxServerLogPageLimit)
}

// buildServerLogListQuery builds the listing's statement from the filter. The
// text holds only fixed fragments and numbered placeholders; every value
// from the filter is returned as an argument. It asks for one row more than
// the limit so the caller can tell whether another page follows.
func buildServerLogListQuery(f model.ServerLogFilter) (string, []any) {
	var (
		where []string
		args  []any
	)
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	// logged_at has no index and the list reads the primary key backwards, so
	// the time range is also given as an ID range: an entry's ID is stamped
	// with its Time when Pipeline.Record mints both, a moment apart at most,
	// and the margin covers that moment. The logged_at predicates make the
	// range exact.
	if f.From != nil {
		where = append(where,
			"id >= "+arg(model.ServerLogIDFloor(f.From.Add(-serverLogIDMargin)))+"::uuid",
			"logged_at >= "+arg(f.From.UTC())+"::timestamptz")
	}
	if f.To != nil {
		where = append(where,
			"id < "+arg(model.ServerLogIDFloor(f.To.Add(serverLogIDMargin)))+"::uuid",
			"logged_at <= "+arg(f.To.UTC())+"::timestamptz")
	}
	if len(f.Kinds) > 0 {
		where = append(where, "kind = ANY("+arg(pq.Array(f.Kinds))+"::text[])")
	}
	if len(f.ActorTypes) > 0 {
		where = append(where, "actor_type = ANY("+arg(pq.Array(f.ActorTypes))+"::text[])")
	}
	if f.UserID != nil {
		where = append(where, "user_id = "+arg(*f.UserID)+"::uuid")
	}
	if f.KeyID != nil {
		where = append(where, "key_id = "+arg(*f.KeyID)+"::uuid")
	}
	if f.Method != "" {
		where = append(where, "method = "+arg(f.Method)+"::text")
	}
	if len(f.StatusClasses) > 0 {
		classes := make([]int64, len(f.StatusClasses))
		for i, c := range f.StatusClasses {
			classes[i] = int64(c)
		}
		where = append(where, "status / 100 = ANY("+arg(pq.Array(classes))+"::int[])")
	}
	if f.Q != "" {
		p := arg("%" + serverLogLikeEscaper.Replace(f.Q) + "%")
		where = append(where, `(name ILIKE `+p+`::text ESCAPE '\' OR path ILIKE `+p+`::text ESCAPE '\')`)
	}
	if f.RequestID != "" {
		where = append(where, "request_id = "+arg(f.RequestID)+"::text")
	}
	if f.Item != "" {
		where = append(where, "item_display_id = "+arg(f.Item)+"::text")
	}
	if f.SessionID != nil {
		p := arg(*f.SessionID)
		where = append(where, "(session_id = "+p+"::uuid OR conversation_id = "+p+"::uuid)")
	}
	if f.Outcome != "" {
		where = append(where, "outcome = "+arg(f.Outcome)+"::text")
	}
	if f.NamespaceID != nil {
		where = append(where, "namespace_id = "+arg(*f.NamespaceID)+"::uuid")
	}
	if f.NoNamespace {
		where = append(where, "namespace_id IS NULL")
	}
	if f.Cursor != nil {
		where = append(where, "id < "+arg(*f.Cursor)+"::uuid")
	}
	var b strings.Builder
	b.WriteString("SELECT " + serverLogListColumns + " FROM server_logs")
	if len(where) > 0 {
		b.WriteString(" WHERE " + strings.Join(where, " AND "))
	}
	b.WriteString(" ORDER BY id DESC LIMIT " + arg(serverLogPageLimit(f.Limit)+1) + "::int")
	return b.String(), args
}

// rowScanner is what both *sql.Row and *sql.Rows offer.
type rowScanner interface{ Scan(dest ...any) error }

func scanServerLog(row rowScanner) (model.ServerLogEntry, error) {
	var (
		e                                                                 model.ServerLogEntry
		userID, keyID, nsID, projectID, itemID, sessionID, conversationID uuid.NullUUID
		metadata                                                          []byte
	)
	err := row.Scan(&e.ID, &e.Time, &e.Kind, &e.Source, &e.Name, &e.Trigger, &e.Outcome, &e.ErrorKey, &e.DurationMS,
		&e.RequestID, &e.Method, &e.Path, &e.Status, &e.RemoteAddr, &e.UserAgent, &e.Attempt, &e.ActorType, &userID,
		&e.UserEmail, &e.KeyType, &keyID, &e.KeyName, &nsID, &e.NamespaceSlug, &projectID, &itemID, &e.ItemDisplayID,
		&sessionID, &conversationID, &metadata, &e.SizeBytes)
	if err != nil {
		return model.ServerLogEntry{}, err
	}
	e.Time = e.Time.UTC()
	for _, c := range []struct {
		from uuid.NullUUID
		to   **uuid.UUID
	}{
		{userID, &e.UserID}, {keyID, &e.KeyID}, {nsID, &e.NamespaceID}, {projectID, &e.ProjectID},
		{itemID, &e.WorkItemID}, {sessionID, &e.SessionID}, {conversationID, &e.ConversationID},
	} {
		if c.from.Valid {
			id := c.from.UUID
			*c.to = &id
		}
	}
	if len(metadata) > 0 {
		if err := json.Unmarshal(metadata, &e.Metadata); err != nil {
			return model.ServerLogEntry{}, fmt.Errorf("decoding metadata of entry %s: %w", e.ID, err)
		}
	}
	return e, nil
}

// List returns one page of entries, newest ID first. Its entries carry no
// Metadata; Get returns it.
func (r *ServerLogRepository) List(ctx context.Context, f model.ServerLogFilter) (*model.ServerLogPage, error) {
	query, args := buildServerLogListQuery(f)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing server log entries: %w", err)
	}
	defer rows.Close()

	limit := serverLogPageLimit(f.Limit)
	page := &model.ServerLogPage{Entries: []model.ServerLogEntry{}}
	for rows.Next() {
		e, err := scanServerLog(rows)
		if err != nil {
			return nil, fmt.Errorf("reading a server log entry: %w", err)
		}
		if len(page.Entries) == limit {
			page.HasMore = true
			break
		}
		page.Entries = append(page.Entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing server log entries: %w", err)
	}
	return page, nil
}

// Get returns one entry with its metadata, or model.ErrNotFound.
func (r *ServerLogRepository) Get(ctx context.Context, id uuid.UUID) (*model.ServerLogEntry, error) {
	e, err := scanServerLog(r.db.QueryRowContext(ctx, serverLogGetQuery, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting server log entry %s: %w", id, err)
	}
	return &e, nil
}

const serverLogStatsQuery = `
SELECT COALESCE(sum(size_bytes), 0)::bigint, count(*), min(logged_at) FROM server_logs`

// Stats returns what the log holds. It leaves Pending nil: the queue is not
// the table's to know.
func (r *ServerLogRepository) Stats(ctx context.Context) (model.ServerLogStats, error) {
	var (
		s      model.ServerLogStats
		oldest sql.NullTime
	)
	if err := r.db.QueryRowContext(ctx, serverLogStatsQuery).Scan(&s.TotalBytes, &s.Entries, &oldest); err != nil {
		return model.ServerLogStats{}, fmt.Errorf("reading server log stats: %w", err)
	}
	if oldest.Valid {
		t := oldest.Time.UTC()
		s.OldestAt = &t
	}
	return s, nil
}
