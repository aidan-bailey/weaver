package repository

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ItemCheckRepository persists the item-check queue (item_check_queue) and
// reads what a check shows the model: the nearest items by stored embedding
// and each item's fields, relations and comments.
type ItemCheckRepository struct {
	db *sql.DB
}

// NewItemCheckRepository creates an ItemCheckRepository.
func NewItemCheckRepository(db *sql.DB) *ItemCheckRepository {
	return &ItemCheckRepository{db: db}
}

// The queries are package-level so the tests can pin the clauses their
// guarantees rest on; they run only against Postgres. The casts are the ones
// scripts/pg-scratch.sh needed to PREPARE them.
const (
	// itemCheckMarkDueQuery queues the open items among $1 for a check due at
	// $3, or sooner when the row's first unhandled change ($2 for a new row) is
	// older: never later than first_change_at + $4 seconds. A repeat mark bumps
	// seq, so a check that read the old seq cannot clear the new due time, and
	// resets the retry backoff.
	itemCheckMarkDueQuery = `INSERT INTO item_check_queue (work_item_id, seq, due_at, first_change_at)
	SELECT c.work_item_id, 1, $3::timestamptz, $2::timestamptz
	FROM work_item_categories c
	WHERE c.work_item_id = ANY($1::uuid[]) AND c.category IN ('todo', 'in_progress')
	ON CONFLICT (work_item_id) DO UPDATE SET
		seq = item_check_queue.seq + 1,
		first_change_at = COALESCE(item_check_queue.first_change_at, EXCLUDED.first_change_at),
		due_at = LEAST(EXCLUDED.due_at, COALESCE(item_check_queue.first_change_at, EXCLUDED.first_change_at) + make_interval(secs => $4::float8)),
		attempts = 0,
		next_attempt_at = NULL`

	// itemCheckClaimQuery leases up to $3 due rows until $2 in one statement;
	// SKIP LOCKED keeps two claimers off the same row.
	itemCheckClaimQuery = `UPDATE item_check_queue SET leased_until = $2::timestamptz
	WHERE work_item_id IN (
		SELECT work_item_id FROM item_check_queue
		WHERE due_at <= $1::timestamptz
		AND (leased_until IS NULL OR leased_until < $1::timestamptz)
		AND (next_attempt_at IS NULL OR next_attempt_at <= $1::timestamptz)
		ORDER BY due_at, work_item_id
		LIMIT $3::int
		FOR UPDATE SKIP LOCKED)
	RETURNING work_item_id, seq, attempts, COALESCE(input_hash, '')`

	itemCheckReleaseQuery = `UPDATE item_check_queue SET leased_until = NULL WHERE work_item_id = $1::uuid`

	itemCheckDeferQuery = `UPDATE item_check_queue SET leased_until = NULL, next_attempt_at = $2::timestamptz
	WHERE work_item_id = $1::uuid`

	// itemCheckRetryQuery releases the lease and records the error; the attempt
	// count and the next attempt move only while seq is still the claimed $2. A
	// mark since then reset them, and the changed item is tried again without
	// waiting out the old backoff.
	itemCheckRetryQuery = `UPDATE item_check_queue
	SET leased_until = NULL, last_error = $5::text,
		attempts = CASE WHEN seq = $2::bigint THEN $3::int ELSE attempts END,
		next_attempt_at = CASE WHEN seq = $2::bigint THEN $4::timestamptz ELSE next_attempt_at END
	WHERE work_item_id = $1::uuid`

	// itemCheckGiveUpQuery releases the lease and records the error; the attempt
	// count, the due time and the first-change time that caps it change only
	// while seq is still the claimed $2. A mark since then keeps the row queued
	// with the attempts it reset.
	itemCheckGiveUpQuery = `UPDATE item_check_queue
	SET leased_until = NULL, last_error = $4::text,
		attempts = CASE WHEN seq = $2::bigint THEN $3::int ELSE attempts END,
		due_at = CASE WHEN seq = $2::bigint THEN NULL ELSE due_at END,
		first_change_at = CASE WHEN seq = $2::bigint THEN NULL ELSE first_change_at END
	WHERE work_item_id = $1::uuid`

	itemCheckCountWaitingQuery = `SELECT count(*) FROM item_check_queue q
	JOIN work_item_categories c ON c.work_item_id = q.work_item_id
	WHERE q.due_at IS NOT NULL AND c.category IN ('todo', 'in_progress')`

	// itemCheckStateQuery has no row for a deleted item or an item of a deleted
	// project: work_item_categories holds only live ones.
	itemCheckStateQuery = `SELECT category FROM work_item_categories WHERE work_item_id = $1::uuid`

	// itemCheckCommentItemQuery reads the item of a comment whether or not the
	// comment is deleted: a check of the item it was on is still owed.
	itemCheckCommentItemQuery = `SELECT work_item_id FROM comments WHERE id = $1::uuid`

	itemCheckSubjectEmbeddingQuery = `SELECT e.project_id, e.embedding::text FROM embeddings e
	WHERE e.entity_type = 'work_item' AND e.entity_id = $1::uuid`

	// The nearest-items queries order by cosine distance to the subject's
	// vector ($3) among the work items of its project ($2), with no similarity
	// floor: the model decides what is related. The project's rows are selected
	// first, in a MATERIALIZED CTE, and sorted by distance after: an hnsw index
	// scan would return its nearest rows over every project and filter by
	// project afterwards, and on a table of many projects would return too few.
	itemCheckNearestAnyQuery = `WITH c AS MATERIALIZED (
		SELECT e.entity_id, e.embedding FROM embeddings e
		JOIN work_items wi ON wi.id = e.entity_id AND wi.deleted_at IS NULL
		WHERE e.entity_type = 'work_item' AND e.project_id = $2::uuid AND e.entity_id <> $1::uuid)
	SELECT entity_id FROM c ORDER BY embedding <=> $3::vector, entity_id LIMIT $4::int`

	itemCheckNearestOpenQuery = `WITH c AS MATERIALIZED (
		SELECT e.entity_id, e.embedding FROM embeddings e
		JOIN work_items wi ON wi.id = e.entity_id AND wi.deleted_at IS NULL
		JOIN work_item_categories cat ON cat.work_item_id = wi.id AND cat.category IN ('todo', 'in_progress')
		WHERE e.entity_type = 'work_item' AND e.project_id = $2::uuid AND e.entity_id <> $1::uuid)
	SELECT entity_id FROM c ORDER BY embedding <=> $3::vector, entity_id LIMIT $4::int`

	// itemCheckItemsQuery reads the live items among $1. The parent joins in
	// the ON clause, so a deleted parent leaves the item and blanks the parent
	// display ID; so does a parent whose project is deleted, which a parent in
	// another project can be.
	itemCheckItemsQuery = `SELECT wi.id, wi.project_id, p.key || '-' || wi.item_number::text, wi.item_number,
	wi.type, wi.title, COALESCE(wi.description, ''), wi.status, c.category,
	wi.created_at, wi.resolved_at, wi.parent_id, COALESCE(pp.key || '-' || par.item_number::text, '')
	FROM work_items wi
	JOIN projects p ON p.id = wi.project_id AND p.deleted_at IS NULL
	JOIN work_item_categories c ON c.work_item_id = wi.id
	LEFT JOIN work_items par ON par.id = wi.parent_id AND par.deleted_at IS NULL
	LEFT JOIN projects pp ON pp.id = par.project_id AND pp.deleted_at IS NULL
	WHERE wi.id = ANY($1::uuid[]) AND wi.deleted_at IS NULL`

	// itemCheckRelationsQuery reads the relations that touch an item among $1
	// and have both ends live, with each end's display ID.
	itemCheckRelationsQuery = `SELECT r.source_id, r.target_id, sp.key || '-' || s.item_number::text,
	tp.key || '-' || t.item_number::text, r.relation_type
	FROM work_item_relations r
	JOIN work_items s ON s.id = r.source_id AND s.deleted_at IS NULL
	JOIN projects sp ON sp.id = s.project_id AND sp.deleted_at IS NULL
	JOIN work_items t ON t.id = r.target_id AND t.deleted_at IS NULL
	JOIN projects tp ON tp.id = t.project_id AND tp.deleted_at IS NULL
	WHERE r.source_id = ANY($1::uuid[]) OR r.target_id = ANY($1::uuid[])
	ORDER BY r.created_at, r.id`

	// itemCheckCommentsQuery reads every live comment, internal ones too: the
	// check shows the model the item's whole discussion, and findings are shown
	// only to people who can see the item.
	itemCheckCommentsQuery = `SELECT c.work_item_id, COALESCE(u.display_name, 'Customer'), c.created_at, c.body
	FROM comments c
	LEFT JOIN users u ON u.id = c.author_id
	WHERE c.work_item_id = ANY($1::uuid[]) AND c.deleted_at IS NULL
	ORDER BY c.created_at, c.id`
)

// MarkDue marks the open items among ids due at now+delay, or sooner when
// their first unhandled change is older (never past first_change_at + maxWait).
// It bumps seq, clears attempts and next_attempt_at, and inserts missing rows.
func (r *ItemCheckRepository) MarkDue(ctx context.Context, ids []uuid.UUID, now time.Time, delay, maxWait time.Duration) error {
	if len(ids) == 0 {
		return nil
	}
	now = now.UTC()
	if _, err := r.db.ExecContext(ctx, itemCheckMarkDueQuery,
		pq.Array(ids), now, now.Add(delay), maxWait.Seconds()); err != nil {
		return fmt.Errorf("marking %d work items for an item check: %w", len(ids), err)
	}
	return nil
}

// Claim leases up to limit rows that are due and neither leased nor backing
// off, until the given time, and returns them ordered by work item ID.
func (r *ItemCheckRepository) Claim(ctx context.Context, now, until time.Time, limit int) ([]model.ItemCheckClaim, error) {
	rows, err := r.db.QueryContext(ctx, itemCheckClaimQuery, now.UTC(), until.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("claiming item checks: %w", err)
	}
	defer rows.Close()
	var claims []model.ItemCheckClaim
	for rows.Next() {
		var c model.ItemCheckClaim
		if err := rows.Scan(&c.WorkItemID, &c.Seq, &c.Attempts, &c.InputHash); err != nil {
			return nil, fmt.Errorf("scanning item check claim: %w", err)
		}
		claims = append(claims, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading item check claims: %w", err)
	}
	// RETURNING has no order.
	slices.SortFunc(claims, func(a, b model.ItemCheckClaim) int {
		return bytes.Compare(a.WorkItemID[:], b.WorkItemID[:])
	})
	return claims, nil
}

// Release drops the item's lease and leaves the row otherwise as it is.
func (r *ItemCheckRepository) Release(ctx context.Context, itemID uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx, itemCheckReleaseQuery, itemID); err != nil {
		return fmt.Errorf("releasing item check %s: %w", itemID, err)
	}
	return nil
}

// Defer releases the lease and holds the row back until next, spending no attempt.
func (r *ItemCheckRepository) Defer(ctx context.Context, itemID uuid.UUID, next time.Time) error {
	if _, err := r.db.ExecContext(ctx, itemCheckDeferQuery, itemID, next.UTC()); err != nil {
		return fmt.Errorf("deferring item check %s: %w", itemID, err)
	}
	return nil
}

// Retry releases the lease after a failed attempt and records the error. While
// seq is still the claimed seq it also records the attempt count and the
// earliest next attempt; when a mark has landed since, it leaves the reset
// attempts and next attempt the mark set.
func (r *ItemCheckRepository) Retry(ctx context.Context, itemID uuid.UUID, seq int64, attempts int, next time.Time, lastErr string) error {
	if _, err := r.db.ExecContext(ctx, itemCheckRetryQuery, itemID, seq, attempts, next.UTC(), lastErr); err != nil {
		return fmt.Errorf("recording the retry of item check %s: %w", itemID, err)
	}
	return nil
}

// GiveUp releases the lease and records the last failure. While seq is still
// the claimed seq it also records the attempt count and clears due_at (and
// first_change_at); when a mark has landed since, the row stays queued as the
// mark left it.
func (r *ItemCheckRepository) GiveUp(ctx context.Context, itemID uuid.UUID, seq int64, attempts int, lastErr string) error {
	if _, err := r.db.ExecContext(ctx, itemCheckGiveUpQuery, itemID, seq, attempts, lastErr); err != nil {
		return fmt.Errorf("giving up item check %s: %w", itemID, err)
	}
	return nil
}

// CountWaiting returns how many open items have a check due.
func (r *ItemCheckRepository) CountWaiting(ctx context.Context) (int, error) {
	var n int
	if err := r.db.QueryRowContext(ctx, itemCheckCountWaitingQuery).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting waiting item checks: %w", err)
	}
	return n, nil
}

// ItemState returns model.ItemCheckStateOpen, ItemCheckStateClosed or
// ItemCheckStateGone (a deleted or unknown item, or an item of a deleted project).
func (r *ItemCheckRepository) ItemState(ctx context.Context, itemID uuid.UUID) (string, error) {
	var category string
	err := r.db.QueryRowContext(ctx, itemCheckStateQuery, itemID).Scan(&category)
	if errors.Is(err, sql.ErrNoRows) {
		return model.ItemCheckStateGone, nil
	}
	if err != nil {
		return "", fmt.Errorf("reading the state of work item %s: %w", itemID, err)
	}
	if category == model.CategoryTodo || category == model.CategoryInProgress {
		return model.ItemCheckStateOpen, nil
	}
	return model.ItemCheckStateClosed, nil
}

// CommentItem returns the comment's work item, deleted comment or not; model.ErrNotFound when there is no such comment.
func (r *ItemCheckRepository) CommentItem(ctx context.Context, commentID uuid.UUID) (uuid.UUID, error) {
	var itemID uuid.UUID
	err := r.db.QueryRowContext(ctx, itemCheckCommentItemQuery, commentID).Scan(&itemID)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, model.ErrNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("reading the work item of comment %s: %w", commentID, err)
	}
	return itemID, nil
}

// Nearest returns up to limit work items of the subject's project, nearest
// first by cosine distance to the subject's stored embedding: not deleted, not
// the subject, and open only when openOnly. embedded is false when the subject
// has no work_item embedding.
func (r *ItemCheckRepository) Nearest(ctx context.Context, itemID uuid.UUID, limit int, openOnly bool) (ids []uuid.UUID, embedded bool, err error) {
	var projectID uuid.NullUUID
	var vector string
	err = r.db.QueryRowContext(ctx, itemCheckSubjectEmbeddingQuery, itemID).Scan(&projectID, &vector)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("reading the embedding of work item %s: %w", itemID, err)
	}
	query := itemCheckNearestAnyQuery
	if openOnly {
		query = itemCheckNearestOpenQuery
	}
	rows, err := r.db.QueryContext(ctx, query, itemID, projectID, vector, limit)
	if err != nil {
		return nil, true, fmt.Errorf("finding the items nearest to work item %s: %w", itemID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, true, fmt.Errorf("scanning a nearest item: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, true, fmt.Errorf("reading the nearest items: %w", err)
	}
	return ids, true, nil
}

// CheckItems loads what the model input shows of each item, in the order of
// ids; a deleted or unknown item is left out.
func (r *ItemCheckRepository) CheckItems(ctx context.Context, ids []uuid.UUID) ([]model.ItemCheckItem, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	byID, err := r.loadCheckItems(ctx, ids)
	if err != nil {
		return nil, err
	}
	if len(byID) == 0 {
		return nil, nil
	}
	if err := r.attachRelations(ctx, ids, byID); err != nil {
		return nil, err
	}
	if err := r.attachComments(ctx, ids, byID); err != nil {
		return nil, err
	}
	out := make([]model.ItemCheckItem, 0, len(byID))
	for _, id := range ids {
		if item, ok := byID[id]; ok {
			out = append(out, *item)
			delete(byID, id) // a repeated id yields its item once
		}
	}
	return out, nil
}

func (r *ItemCheckRepository) loadCheckItems(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]*model.ItemCheckItem, error) {
	rows, err := r.db.QueryContext(ctx, itemCheckItemsQuery, pq.Array(ids))
	if err != nil {
		return nil, fmt.Errorf("loading work items for an item check: %w", err)
	}
	defer rows.Close()
	byID := make(map[uuid.UUID]*model.ItemCheckItem, len(ids))
	for rows.Next() {
		var it model.ItemCheckItem
		var resolved sql.NullTime
		var parent uuid.NullUUID
		if err := rows.Scan(&it.ID, &it.ProjectID, &it.DisplayID, &it.Number, &it.Type, &it.Title,
			&it.Description, &it.Status, &it.Category, &it.CreatedAt, &resolved, &parent, &it.ParentDisplayID); err != nil {
			return nil, fmt.Errorf("scanning a work item for an item check: %w", err)
		}
		it.CreatedAt = it.CreatedAt.UTC()
		if resolved.Valid {
			t := resolved.Time.UTC()
			it.ResolvedAt = &t
		}
		if parent.Valid {
			it.ParentID = &parent.UUID
		}
		byID[it.ID] = &it
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading work items for an item check: %w", err)
	}
	return byID, nil
}

// attachRelations adds each relation to every loaded item it touches.
func (r *ItemCheckRepository) attachRelations(ctx context.Context, ids []uuid.UUID, byID map[uuid.UUID]*model.ItemCheckItem) error {
	rows, err := r.db.QueryContext(ctx, itemCheckRelationsQuery, pq.Array(ids))
	if err != nil {
		return fmt.Errorf("loading relations for an item check: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var rel model.ItemCheckRelation
		if err := rows.Scan(&rel.SourceID, &rel.TargetID, &rel.SourceDisplayID, &rel.TargetDisplayID, &rel.Type); err != nil {
			return fmt.Errorf("scanning a relation for an item check: %w", err)
		}
		if it, ok := byID[rel.SourceID]; ok {
			it.Relations = append(it.Relations, rel)
		}
		if it, ok := byID[rel.TargetID]; ok && rel.TargetID != rel.SourceID {
			it.Relations = append(it.Relations, rel)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("reading relations for an item check: %w", err)
	}
	return nil
}

func (r *ItemCheckRepository) attachComments(ctx context.Context, ids []uuid.UUID, byID map[uuid.UUID]*model.ItemCheckItem) error {
	rows, err := r.db.QueryContext(ctx, itemCheckCommentsQuery, pq.Array(ids))
	if err != nil {
		return fmt.Errorf("loading comments for an item check: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var itemID uuid.UUID
		var c model.ItemCheckComment
		if err := rows.Scan(&itemID, &c.Author, &c.CreatedAt, &c.Body); err != nil {
			return fmt.Errorf("scanning a comment for an item check: %w", err)
		}
		c.CreatedAt = c.CreatedAt.UTC()
		if it, ok := byID[itemID]; ok {
			it.Comments = append(it.Comments, c)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("reading comments for an item check: %w", err)
	}
	return nil
}
