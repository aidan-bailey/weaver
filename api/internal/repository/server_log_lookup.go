package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/serverlog"
)

// ServerLogLookupRepository runs the batched reads serverlog.Resolver fills
// entries in with. It satisfies serverlog.Lookups.
type ServerLogLookupRepository struct {
	db *sql.DB
}

var _ serverlog.Lookups = (*ServerLogLookupRepository)(nil)

// NewServerLogLookupRepository creates a ServerLogLookupRepository.
func NewServerLogLookupRepository(db *sql.DB) *ServerLogLookupRepository {
	return &ServerLogLookupRepository{db: db}
}

// serverLogKeyOwnersQuery finds the session or conversation holding each key.
// A session holds its live key in api_key_id and keys it minted for a start
// loom has not confirmed in pending_key_ids; unnest returns the key that
// matched. An ended session has no key left, so it matches nothing. If two
// rows claim a key, the newest wins in the caller's map.
//
// The session arm scans loom_sessions: the partial idx_loom_sessions_api_key
// (WHERE ended_at IS NULL) does not cover this predicate, and pending_key_ids
// has no index, so the OR could not use an index even if it did. That is kept
// on purpose: the table holds one row per agent session, and serverlog.Resolver
// caches a key with no owner for missedKeyTTL, so a key is asked about at most
// that often. When loom_sessions grows large enough for the scan to show in
// the server log's write time, add a GIN index on pending_key_ids and
// "AND s.ended_at IS NULL" here (every end clears both key columns, so it drops
// no owner); one without the other still scans.
const serverLogKeyOwnersQuery = `
SELECT key_id, session_id, conversation_id, work_item_id FROM (
	SELECT k AS key_id, s.id AS session_id, NULL::uuid AS conversation_id, s.work_item_id, s.created_at
	FROM loom_sessions s
	CROSS JOIN LATERAL unnest(array_append(s.pending_key_ids, s.api_key_id)) AS k
	WHERE (s.api_key_id = ANY($1::uuid[]) OR s.pending_key_ids && $1::uuid[]) AND k = ANY($1::uuid[])
	UNION ALL
	SELECT c.api_key_id, NULL::uuid, c.id, c.work_item_id, c.created_at
	FROM assistant_conversations c
	WHERE c.api_key_id = ANY($1::uuid[])
) owners
ORDER BY created_at`

// KeyOwners returns the owner of each API key that has one.
func (r *ServerLogLookupRepository) KeyOwners(ctx context.Context, keyIDs []uuid.UUID) (map[uuid.UUID]serverlog.KeyOwner, error) {
	out := map[uuid.UUID]serverlog.KeyOwner{}
	if len(keyIDs) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, serverLogKeyOwnersQuery, pq.Array(keyIDs))
	if err != nil {
		return nil, fmt.Errorf("looking up key owners: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key uuid.UUID
		var session, conversation, item uuid.NullUUID
		if err := rows.Scan(&key, &session, &conversation, &item); err != nil {
			return nil, fmt.Errorf("scanning key owner: %w", err)
		}
		out[key] = serverlog.KeyOwner{SessionID: nullUUIDPtr(session), ConversationID: nullUUIDPtr(conversation), WorkItemID: nullUUIDPtr(item)}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading key owners: %w", err)
	}
	return out, nil
}

// serverLogItemsQuery builds the display ID from the project key and the item
// number, and does not filter on deleted_at: an entry may name a deleted item.
const serverLogItemsQuery = `
SELECT w.id, w.project_id, p.key || '-' || w.item_number::text, n.id, COALESCE(n.slug, '')
FROM work_items w
JOIN projects p ON p.id = w.project_id
LEFT JOIN namespaces n ON n.id = p.namespace_id
WHERE w.id = ANY($1::uuid[])`

// Items returns each work item that exists, with its project and namespace.
func (r *ServerLogLookupRepository) Items(ctx context.Context, itemIDs []uuid.UUID) (map[uuid.UUID]serverlog.ItemRef, error) {
	out := map[uuid.UUID]serverlog.ItemRef{}
	if len(itemIDs) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, serverLogItemsQuery, pq.Array(itemIDs))
	if err != nil {
		return nil, fmt.Errorf("looking up work items: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var ref serverlog.ItemRef
		var ns uuid.NullUUID
		if err := rows.Scan(&id, &ref.ProjectID, &ref.DisplayID, &ns, &ref.NamespaceSlug); err != nil {
			return nil, fmt.Errorf("scanning work item: %w", err)
		}
		ref.NamespaceID = nullUUIDPtr(ns)
		out[id] = ref
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading work items: %w", err)
	}
	return out, nil
}

// serverLogProjectNamespacesQuery joins inside, so a project in no namespace
// is absent. It does not filter on deleted_at.
const serverLogProjectNamespacesQuery = `
SELECT p.id, n.id, n.slug
FROM projects p
JOIN namespaces n ON n.id = p.namespace_id
WHERE p.id = ANY($1::uuid[])`

// ProjectNamespaces returns the namespace of each project that is in one.
func (r *ServerLogLookupRepository) ProjectNamespaces(ctx context.Context, projectIDs []uuid.UUID) (map[uuid.UUID]serverlog.NamespaceRef, error) {
	out := map[uuid.UUID]serverlog.NamespaceRef{}
	if len(projectIDs) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, serverLogProjectNamespacesQuery, pq.Array(projectIDs))
	if err != nil {
		return nil, fmt.Errorf("looking up project namespaces: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var project uuid.UUID
		var ref serverlog.NamespaceRef
		if err := rows.Scan(&project, &ref.ID, &ref.Slug); err != nil {
			return nil, fmt.Errorf("scanning project namespace: %w", err)
		}
		out[project] = ref
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading project namespaces: %w", err)
	}
	return out, nil
}

// serverLogNamespacesBySlugQuery returns each row under the slug that was
// asked for. $2 is model.DefaultNamespaceSlug, which names the namespace
// flagged is_default whatever its own slug is; no other namespace answers to it.
const serverLogNamespacesBySlugQuery = `
SELECT n.slug AS asked, n.id, n.slug
FROM namespaces n
WHERE n.slug = ANY($1::text[]) AND (n.slug <> $2::text OR n.is_default)
UNION ALL
SELECT $2::text, n.id, n.slug
FROM namespaces n
WHERE n.is_default AND $2::text = ANY($1::text[])`

// NamespacesBySlug returns the namespace of each slug that names one.
// model.DefaultNamespaceSlug names the default namespace, returned with its
// real slug.
func (r *ServerLogLookupRepository) NamespacesBySlug(ctx context.Context, slugs []string) (map[string]serverlog.NamespaceRef, error) {
	out := map[string]serverlog.NamespaceRef{}
	if len(slugs) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, serverLogNamespacesBySlugQuery, pq.Array(slugs), model.DefaultNamespaceSlug)
	if err != nil {
		return nil, fmt.Errorf("looking up namespaces by slug: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var asked string
		var ref serverlog.NamespaceRef
		if err := rows.Scan(&asked, &ref.ID, &ref.Slug); err != nil {
			return nil, fmt.Errorf("scanning namespace: %w", err)
		}
		out[asked] = ref
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading namespaces: %w", err)
	}
	return out, nil
}

const serverLogUserEmailsQuery = `SELECT id, email FROM users WHERE id = ANY($1::uuid[])`

// UserEmails returns the email of each user that exists.
func (r *ServerLogLookupRepository) UserEmails(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]string, error) {
	out := map[uuid.UUID]string{}
	if len(userIDs) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, serverLogUserEmailsQuery, pq.Array(userIDs))
	if err != nil {
		return nil, fmt.Errorf("looking up user emails: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var email string
		if err := rows.Scan(&id, &email); err != nil {
			return nil, fmt.Errorf("scanning user email: %w", err)
		}
		out[id] = email
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading user emails: %w", err)
	}
	return out, nil
}

// nullUUIDPtr returns a pointer to the UUID, or nil for NULL.
func nullUUIDPtr(n uuid.NullUUID) *uuid.UUID {
	if !n.Valid {
		return nil
	}
	id := n.UUID
	return &id
}
