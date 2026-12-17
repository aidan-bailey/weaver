package repository

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// The finding queries are package-level so the tests can pin the clauses
// their guarantees rest on; they run only against Postgres. The casts are the
// ones scripts/pg-scratch.sh needed to PREPARE them.
const (
	// itemCheckLockQuery locks the subject's queue row, so a check of an item, a
	// stop of its reporting and a forget of it (which deletes the row) run one
	// after the other; each starts its finding statements after the wait, so it
	// sees what the one before it committed. It selects only the row's own
	// columns: whatever is read from other tables comes in a second statement,
	// after the wait.
	itemCheckLockQuery = `SELECT seq FROM item_check_queue WHERE work_item_id = $1::uuid FOR UPDATE`

	// itemCheckSubjectQuery reads the subject's status category and project. It
	// has no row for a deleted item or an item of a deleted project.
	itemCheckSubjectQuery = `SELECT category, project_id FROM work_item_categories WHERE work_item_id = $1::uuid`

	// itemFindingUpsertQuery stores one reported finding. $3 and $4 are items a
	// and b, $5 and $6 their statements, $9 and $10 the sides that report it now
	// and $12 the subject's other item. A row is unique on (kind, item_a_id, item_b_id), so either side's
	// report of a both-ways finding lands on the same row. A report replaces the
	// text and adds the reporter's mark, and leaves the dismissal and the other
	// side's mark as they are. It inserts nothing when the other item is deleted
	// (a check that raced the deletion), so no finding names a deleted item
	// after the deletion's cleanup.
	itemFindingUpsertQuery = `INSERT INTO item_findings
		(project_id, kind, item_a_id, item_b_id, statement_a, statement_b, explanation, confidence,
		 reported_by_a, reported_by_b, created_at, updated_at)
	SELECT $1::uuid, $2::text, $3::uuid, $4::uuid, $5::text, $6::text, $7::text, $8::text,
		$9::bool, $10::bool, $11::timestamptz, $11::timestamptz
	WHERE EXISTS (SELECT 1 FROM work_items o WHERE o.id = $12::uuid AND o.deleted_at IS NULL)
	ON CONFLICT (kind, item_a_id, item_b_id) DO UPDATE SET
		statement_a = EXCLUDED.statement_a,
		statement_b = EXCLUDED.statement_b,
		explanation = EXCLUDED.explanation,
		confidence = EXCLUDED.confidence,
		reported_by_a = item_findings.reported_by_a OR EXCLUDED.reported_by_a,
		reported_by_b = item_findings.reported_by_b OR EXCLUDED.reported_by_b,
		updated_at = EXCLUDED.updated_at
	RETURNING id`

	// itemFindingUnmarkQuery clears the item's mark ($1) on every finding it
	// reported that is not among $2: its check no longer reports them.
	itemFindingUnmarkQuery = `UPDATE item_findings SET
		reported_by_a = reported_by_a AND item_a_id <> $1::uuid,
		reported_by_b = reported_by_b AND item_b_id <> $1::uuid
	WHERE NOT (id = ANY($2::uuid[]))
	AND ((item_a_id = $1::uuid AND reported_by_a) OR (item_b_id = $1::uuid AND reported_by_b))`

	// itemFindingOrphanDeleteQuery deletes the findings naming the item ($1)
	// that no item reports and no user dismissed. A dismissed one stays, so the
	// same report does not come back as a new finding.
	itemFindingOrphanDeleteQuery = `DELETE FROM item_findings
	WHERE (item_a_id = $1::uuid OR item_b_id = $1::uuid)
	AND NOT reported_by_a AND NOT reported_by_b AND dismissed_at IS NULL`

	// itemCheckFinishQuery records a finished check: the retry state is reset
	// and the lease dropped, and the due and first-change times are cleared only
	// while seq is still the claimed $4, so a change made during the check stays
	// queued. A NULL $2 keeps the stored input hash.
	itemCheckFinishQuery = `UPDATE item_check_queue SET
		input_hash = COALESCE($2::text, input_hash),
		checked_at = $3::timestamptz,
		attempts = 0, next_attempt_at = NULL, last_error = NULL, leased_until = NULL,
		due_at = CASE WHEN seq = $4::bigint THEN NULL ELSE due_at END,
		first_change_at = CASE WHEN seq = $4::bigint THEN NULL ELSE first_change_at END
	WHERE work_item_id = $1::uuid`

	// itemCheckStopQuery makes an item that is no longer open not due, and
	// forgets its input hash, so a reopened item is checked again even when its
	// text never changed. It clears the due time whatever seq says (nothing of
	// a closed item is owed a check) and the retry state, so a reopened item
	// does not start with the old backoff.
	itemCheckStopQuery = `UPDATE item_check_queue SET due_at = NULL, first_change_at = NULL,
		leased_until = NULL, input_hash = NULL, attempts = 0, next_attempt_at = NULL, last_error = NULL
	WHERE work_item_id = $1::uuid`

	// itemFindingLockQuery locks every finding naming the item ($1) in the
	// order of the rows' keys, the order ApplyCheck upserts in (kind compared
	// bytewise, as Go compares it). A check, a stop and a forget run it before
	// they change a finding, so the statements after it touch rows it already
	// holds (or rows the transaction inserts), and two transactions that share
	// rows lock them in one order and wait for each other instead of
	// deadlocking.
	itemFindingLockQuery = `SELECT id FROM item_findings WHERE item_a_id = $1::uuid OR item_b_id = $1::uuid
	ORDER BY item_a_id, item_b_id, kind COLLATE "C" FOR UPDATE`

	itemFindingForgetQuery = `DELETE FROM item_findings WHERE item_a_id = $1::uuid OR item_b_id = $1::uuid`

	itemCheckForgetQueueQuery = `DELETE FROM item_check_queue WHERE work_item_id = $1::uuid`

	// itemFindingPartnersQuery lists the open items on the other side of a
	// finding naming the item ($1), dismissed findings included: they are the
	// items whose findings a change to the item may have made untrue.
	itemFindingPartnersQuery = `SELECT p.id FROM (
		SELECT item_b_id AS id FROM item_findings WHERE item_a_id = $1::uuid
		UNION
		SELECT item_a_id FROM item_findings WHERE item_b_id = $1::uuid) p
	JOIN work_item_categories c ON c.work_item_id = p.id AND c.category IN ('todo', 'in_progress')
	WHERE p.id <> $1::uuid
	ORDER BY p.id`

	// itemCheckBackfillLockQuery is the backfill's first statement: it locks
	// every queue row, which the stop and the mark between them update, in
	// item order, before any finding row. A check locks its subject's queue row
	// before its findings too, so the two wait for each other in one order.
	itemCheckBackfillLockQuery = `SELECT work_item_id FROM item_check_queue ORDER BY work_item_id FOR UPDATE`

	// The backfill. Findings naming an item that is deleted, or in a deleted
	// project, are deleted; an item that is no longer open loses its marks, and
	// the findings nobody reports are deleted with them; its row stops being
	// due and forgets its input hash; and every open item is queued due at $1.
	itemFindingBackfillGoneQuery = `DELETE FROM item_findings f
	WHERE NOT EXISTS (SELECT 1 FROM work_item_categories c WHERE c.work_item_id = f.item_a_id)
	OR NOT EXISTS (SELECT 1 FROM work_item_categories c WHERE c.work_item_id = f.item_b_id)`

	itemFindingBackfillUnmarkQuery = `UPDATE item_findings f SET
		reported_by_a = f.reported_by_a AND EXISTS (SELECT 1 FROM work_item_categories c
			WHERE c.work_item_id = f.item_a_id AND c.category IN ('todo', 'in_progress')),
		reported_by_b = f.reported_by_b AND EXISTS (SELECT 1 FROM work_item_categories c
			WHERE c.work_item_id = f.item_b_id AND c.category IN ('todo', 'in_progress'))
	WHERE (f.reported_by_a AND NOT EXISTS (SELECT 1 FROM work_item_categories c
			WHERE c.work_item_id = f.item_a_id AND c.category IN ('todo', 'in_progress')))
	OR (f.reported_by_b AND NOT EXISTS (SELECT 1 FROM work_item_categories c
			WHERE c.work_item_id = f.item_b_id AND c.category IN ('todo', 'in_progress')))`

	itemFindingBackfillOrphansQuery = `DELETE FROM item_findings
	WHERE NOT reported_by_a AND NOT reported_by_b AND dismissed_at IS NULL`

	itemCheckBackfillStopQuery = `UPDATE item_check_queue q SET due_at = NULL, first_change_at = NULL,
		leased_until = NULL, input_hash = NULL, attempts = 0, next_attempt_at = NULL, last_error = NULL
	WHERE NOT EXISTS (SELECT 1 FROM work_item_categories c
		WHERE c.work_item_id = q.work_item_id AND c.category IN ('todo', 'in_progress'))`

	// itemCheckBackfillMarkQuery is itemCheckMarkDueQuery for every open item at
	// once: due now, or sooner when the row was already due earlier.
	itemCheckBackfillMarkQuery = `INSERT INTO item_check_queue (work_item_id, seq, due_at, first_change_at)
	SELECT c.work_item_id, 1, $1::timestamptz, $1::timestamptz
	FROM work_item_categories c
	WHERE c.category IN ('todo', 'in_progress')
	ON CONFLICT (work_item_id) DO UPDATE SET
		seq = item_check_queue.seq + 1,
		first_change_at = COALESCE(item_check_queue.first_change_at, EXCLUDED.first_change_at),
		due_at = LEAST(EXCLUDED.due_at, item_check_queue.due_at),
		attempts = 0,
		next_attempt_at = NULL`

	// itemFindingShownQuery is what the reads share: the items $1 (an array)
	// as s, and the findings each shows. An item shows a finding when it is
	// item a, or item b of a both-ways kind; it must be open; and the other
	// item (the item itself for self_stale) must not be deleted. A project's
	// work_item_categories row exists only for a live item in a live project.
	itemFindingShownQuery = ` FROM unnest($1::uuid[]) AS s(id)
	JOIN work_item_categories sc ON sc.work_item_id = s.id AND sc.category IN ('todo', 'in_progress')
	JOIN item_findings f ON f.item_a_id = s.id
		OR (f.item_b_id = s.id AND f.kind IN ('duplicate', 'overlap', 'conflict'))
	JOIN work_items o ON o.id = CASE WHEN f.item_a_id = s.id THEN f.item_b_id ELSE f.item_a_id END
		AND o.deleted_at IS NULL
	JOIN projects op ON op.id = o.project_id
	LEFT JOIN work_item_categories oc ON oc.work_item_id = o.id`

	itemFindingColumns = `SELECT f.id, f.kind, f.confidence, f.explanation,
		CASE WHEN f.item_a_id = s.id THEN f.statement_a ELSE f.statement_b END,
		CASE WHEN f.item_a_id = s.id THEN f.statement_b ELSE f.statement_a END,
		o.id, op.key || '-' || o.item_number::text, op.key, o.item_number, o.title, o.status, COALESCE(oc.category, ''),
		f.dismissed_at, f.dismissed_by, f.created_at, f.updated_at`

	// itemFindingListQuery lists open findings first, then dismissed ones; high
	// confidence before medium; oldest first.
	itemFindingListQuery = itemFindingColumns + itemFindingShownQuery + `
	WHERE ($2::bool OR f.dismissed_at IS NULL)
	ORDER BY (f.dismissed_at IS NOT NULL), (f.confidence <> 'high'), f.created_at, f.id`

	itemFindingGetQuery = itemFindingColumns + itemFindingShownQuery + `
	WHERE f.id = $2::uuid`

	itemFindingCountQuery = `SELECT s.id, count(*)` + itemFindingShownQuery + `
	WHERE f.dismissed_at IS NULL
	GROUP BY s.id`

	itemFindingDismissQuery = `UPDATE item_findings SET dismissed_at = $2::timestamptz, dismissed_by = $3::uuid
	WHERE id = $1::uuid AND dismissed_at IS NULL`

	// Restoring runs the next two statements in this order, in one transaction.
	// itemFindingRestoreQuery clears the dismissal of a finding some item still
	// reports. A finding nobody reports is left to itemFindingRestoreDeleteQuery,
	// so a check that reports it between the two statements is not undone: the
	// check's upsert locks the row, and the delete then re-reads it. When
	// neither changes a row, the un-dismiss runs again and finds the report.
	itemFindingRestoreQuery = `UPDATE item_findings SET dismissed_at = NULL, dismissed_by = NULL
	WHERE id = $1::uuid AND dismissed_at IS NOT NULL AND (reported_by_a OR reported_by_b)`

	// itemFindingRestoreDeleteQuery deletes a dismissed finding that no item
	// reports any more: restoring it would show a finding nobody stands behind.
	itemFindingRestoreDeleteQuery = `DELETE FROM item_findings
	WHERE id = $1::uuid AND dismissed_at IS NOT NULL AND NOT reported_by_a AND NOT reported_by_b`
)

// itemFindingExecer is what the statements shared by a stand-alone call and a
// transaction need: *sql.DB and *sql.Tx both satisfy it.
type itemFindingExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// ApplyCheck records one finished check of a subject in one transaction. The
// subject's queue row is locked first, so checks of one item (and a forget of
// it) apply one at a time. A subject that is no longer open stops reporting
// instead of storing the result.
func (r *ItemCheckRepository) ApplyCheck(ctx context.Context, a model.ItemCheckApply) error {
	now := a.Now.UTC()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning the apply of item check %s: %w", a.SubjectID, err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	category, projectID, err := lockItemCheck(ctx, tx, a.SubjectID)
	if err != nil {
		return err
	}
	if !itemCheckOpen(category) {
		if err := stopReporting(ctx, tx, a.SubjectID); err != nil {
			return err
		}
		return commitItemCheck(tx, a.SubjectID)
	}

	// Upsert in the order of the rows' keys: two checks that share rows lock
	// them in the same order, so they wait for each other instead of deadlocking.
	findings := slices.Clone(a.Findings)
	slices.SortStableFunc(findings, func(p, q model.ItemFindingUpsert) int {
		pa, pb, _ := model.FindingKey(p.Kind, a.SubjectID, p.OtherID)
		qa, qb, _ := model.FindingKey(q.Kind, a.SubjectID, q.OtherID)
		return cmp.Or(bytes.Compare(pa[:], qa[:]), bytes.Compare(pb[:], qb[:]), strings.Compare(p.Kind, q.Kind))
	})
	ids := make([]uuid.UUID, 0, len(findings))
	for _, f := range findings {
		x, y, subjectIsA := model.FindingKey(f.Kind, a.SubjectID, f.OtherID)
		stmtA, stmtB := f.SubjectStatement, f.OtherStatement
		if !subjectIsA {
			stmtA, stmtB = stmtB, stmtA
		}
		var id uuid.UUID
		err := tx.QueryRowContext(ctx, itemFindingUpsertQuery, projectID, f.Kind, x, y, stmtA, stmtB,
			f.Explanation, f.Confidence, subjectIsA, !subjectIsA, now, f.OtherID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			continue // the other item is gone
		}
		if err != nil {
			return fmt.Errorf("storing a %s finding of work item %s: %w", f.Kind, a.SubjectID, err)
		}
		ids = append(ids, id)
	}
	if err := unmarkAndSweep(ctx, tx, a.SubjectID, ids); err != nil {
		return err
	}
	if err := finishCheck(ctx, tx, a.SubjectID, sql.NullString{String: a.InputHash, Valid: true}, a.Seq, now); err != nil {
		return err
	}
	return commitItemCheck(tx, a.SubjectID)
}

// lockItemCheck takes the subject's queue-row lock, reads its status category
// and project ("" category when the item is gone), then locks every finding
// naming it in key order, before the caller upserts, unmarks or sweeps any of
// them. A subject without a queue row has no check in flight to wait for.
func lockItemCheck(ctx context.Context, tx *sql.Tx, itemID uuid.UUID) (category string, projectID uuid.UUID, err error) {
	var seq int64
	if err := tx.QueryRowContext(ctx, itemCheckLockQuery, itemID).Scan(&seq); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", uuid.Nil, fmt.Errorf("locking the queue row of work item %s: %w", itemID, err)
	}
	switch err := tx.QueryRowContext(ctx, itemCheckSubjectQuery, itemID).Scan(&category, &projectID); {
	case errors.Is(err, sql.ErrNoRows):
		category, projectID = "", uuid.Nil
	case err != nil:
		return "", uuid.Nil, fmt.Errorf("reading work item %s for its check: %w", itemID, err)
	}
	if err := lockItemFindings(ctx, tx, itemID); err != nil {
		return "", uuid.Nil, err
	}
	return category, projectID, nil
}

func itemCheckOpen(category string) bool {
	return category == model.CategoryTodo || category == model.CategoryInProgress
}

func commitItemCheck(tx *sql.Tx, subjectID uuid.UUID) error {
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing the apply of item check %s: %w", subjectID, err)
	}
	return nil
}

// unmarkAndSweep clears the item's mark on every finding not among kept, then
// deletes the findings nobody reports. The caller holds the item's findings
// already (lockItemCheck): every row it changes names the item and existed
// when they were locked, or the transaction inserted it.
func unmarkAndSweep(ctx context.Context, db itemFindingExecer, itemID uuid.UUID, kept []uuid.UUID) error {
	if kept == nil {
		kept = []uuid.UUID{} // pq.Array sends a nil slice as NULL, and NOT (id = ANY(NULL)) matches nothing
	}
	if _, err := db.ExecContext(ctx, itemFindingUnmarkQuery, itemID, pq.Array(kept)); err != nil {
		return fmt.Errorf("clearing the marks of work item %s on its findings: %w", itemID, err)
	}
	if _, err := db.ExecContext(ctx, itemFindingOrphanDeleteQuery, itemID); err != nil {
		return fmt.Errorf("deleting the unreported findings of work item %s: %w", itemID, err)
	}
	return nil
}

func lockItemFindings(ctx context.Context, db itemFindingExecer, itemID uuid.UUID) error {
	if _, err := db.ExecContext(ctx, itemFindingLockQuery, itemID); err != nil {
		return fmt.Errorf("locking the findings of work item %s: %w", itemID, err)
	}
	return nil
}

func finishCheck(ctx context.Context, db itemFindingExecer, itemID uuid.UUID, hash sql.NullString, seq int64, now time.Time) error {
	if _, err := db.ExecContext(ctx, itemCheckFinishQuery, itemID, hash, now, seq); err != nil {
		return fmt.Errorf("recording the check of work item %s: %w", itemID, err)
	}
	return nil
}

func stopReporting(ctx context.Context, db itemFindingExecer, itemID uuid.UUID) error {
	if err := unmarkAndSweep(ctx, db, itemID, nil); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, itemCheckStopQuery, itemID); err != nil {
		return fmt.Errorf("stopping the item check of work item %s: %w", itemID, err)
	}
	return nil
}

// MarkChecked records a check that made no model call because its input was
// unchanged: the queue update of ApplyCheck, leaving input_hash and every
// finding as they are.
func (r *ItemCheckRepository) MarkChecked(ctx context.Context, itemID uuid.UUID, seq int64, now time.Time) error {
	return finishCheck(ctx, r.db, itemID, sql.NullString{}, seq, now.UTC())
}

// StopReporting is what an item that is no longer open does: it loses its mark
// on every finding, open findings nobody reports are deleted, its row is no
// longer due, and its input_hash is cleared, so a reopened item is asked again
// even when its text never changed. It waits for a check of the item that is
// running, and does nothing when the item is open by then: a close that
// arrives after a reopen must not clear an open item.
func (r *ItemCheckRepository) StopReporting(ctx context.Context, itemID uuid.UUID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning the stop of item check %s: %w", itemID, err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	category, _, err := lockItemCheck(ctx, tx, itemID)
	if err != nil {
		return err
	}
	if !itemCheckOpen(category) {
		if err := stopReporting(ctx, tx, itemID); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing the stop of item check %s: %w", itemID, err)
	}
	return nil
}

// ForgetItem deletes every finding naming the item, and its queue row. It
// deletes the row first, which waits for a check of the item that is running,
// so the findings that check stored are deleted too; it then locks the
// findings in key order before it deletes them.
func (r *ItemCheckRepository) ForgetItem(ctx context.Context, itemID uuid.UUID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning the forget of work item %s: %w", itemID, err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	if _, err := tx.ExecContext(ctx, itemCheckForgetQueueQuery, itemID); err != nil {
		return fmt.Errorf("deleting the queue row of work item %s: %w", itemID, err)
	}
	if err := lockItemFindings(ctx, tx, itemID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, itemFindingForgetQuery, itemID); err != nil {
		return fmt.Errorf("deleting the findings of work item %s: %w", itemID, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing the forget of work item %s: %w", itemID, err)
	}
	return nil
}

// FindingPartners lists the open items that share a finding with the item,
// ordered by ID.
func (r *ItemCheckRepository) FindingPartners(ctx context.Context, itemID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := r.db.QueryContext(ctx, itemFindingPartnersQuery, itemID)
	if err != nil {
		return nil, fmt.Errorf("listing the finding partners of work item %s: %w", itemID, err)
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning a finding partner: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the finding partners of work item %s: %w", itemID, err)
	}
	return ids, nil
}

// MarkAllOpenDue is the backfill, in one transaction: it locks every queue
// row, forgets findings naming deleted items, stops the reporting of items no
// longer open (as StopReporting does, input_hash included), and marks every
// open item due at now. It returns the number of open items.
func (r *ItemCheckRepository) MarkAllOpenDue(ctx context.Context, now time.Time) (int64, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("beginning the item check backfill: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	for _, step := range []struct{ what, query string }{
		{"locking the queue rows", itemCheckBackfillLockQuery},
		{"deleting findings that name deleted items", itemFindingBackfillGoneQuery},
		{"clearing the marks of items that are not open", itemFindingBackfillUnmarkQuery},
		{"deleting the unreported findings", itemFindingBackfillOrphansQuery},
		{"stopping the checks of items that are not open", itemCheckBackfillStopQuery},
	} {
		if _, err := tx.ExecContext(ctx, step.query); err != nil {
			return 0, fmt.Errorf("item check backfill, %s: %w", step.what, err)
		}
	}
	res, err := tx.ExecContext(ctx, itemCheckBackfillMarkQuery, now.UTC())
	if err != nil {
		return 0, fmt.Errorf("item check backfill, marking the open items: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("item check backfill, counting the open items: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("committing the item check backfill: %w", err)
	}
	return n, nil
}

// ListForItem lists the findings the item shows: open ones first, high
// confidence before medium, oldest first; dismissed ones only with
// includeDismissed.
func (r *ItemCheckRepository) ListForItem(ctx context.Context, itemID uuid.UUID, includeDismissed bool) ([]model.ItemFinding, error) {
	rows, err := r.db.QueryContext(ctx, itemFindingListQuery, pq.Array([]uuid.UUID{itemID}), includeDismissed)
	if err != nil {
		return nil, fmt.Errorf("listing the findings of work item %s: %w", itemID, err)
	}
	defer rows.Close()
	var out []model.ItemFinding
	for rows.Next() {
		f, err := scanItemFinding(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the findings of work item %s: %w", itemID, err)
	}
	return out, nil
}

// GetForItem returns the finding as the item shows it; model.ErrNotFound when
// the item does not show it.
func (r *ItemCheckRepository) GetForItem(ctx context.Context, itemID, findingID uuid.UUID) (*model.ItemFinding, error) {
	f, err := scanItemFinding(r.db.QueryRowContext(ctx, itemFindingGetQuery, pq.Array([]uuid.UUID{itemID}), findingID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reading finding %s of work item %s: %w", findingID, itemID, err)
	}
	return f, nil
}

type itemFindingRowScanner interface{ Scan(dest ...any) error }

func scanItemFinding(row itemFindingRowScanner) (*model.ItemFinding, error) {
	var f model.ItemFinding
	var dismissedAt sql.NullTime
	var dismissedBy uuid.NullUUID
	if err := row.Scan(&f.ID, &f.Kind, &f.Confidence, &f.Explanation, &f.Statement, &f.OtherStatement,
		&f.Other.ID, &f.Other.DisplayID, &f.Other.ProjectKey, &f.Other.ItemNumber, &f.Other.Title,
		&f.Other.Status, &f.Other.StatusCategory, &dismissedAt, &dismissedBy, &f.CreatedAt, &f.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return nil, fmt.Errorf("scanning an item finding: %w", err)
	}
	if dismissedAt.Valid {
		t := dismissedAt.Time.UTC()
		f.DismissedAt = &t
	}
	if dismissedBy.Valid {
		f.DismissedBy = &dismissedBy.UUID
	}
	f.CreatedAt, f.UpdatedAt = f.CreatedAt.UTC(), f.UpdatedAt.UTC()
	return &f, nil
}

// CountOpen counts the undismissed findings each of the items shows; an item
// with none is absent from the map.
func (r *ItemCheckRepository) CountOpen(ctx context.Context, itemIDs []uuid.UUID) (map[uuid.UUID]int, error) {
	counts := map[uuid.UUID]int{}
	if len(itemIDs) == 0 {
		return counts, nil
	}
	rows, err := r.db.QueryContext(ctx, itemFindingCountQuery, pq.Array(itemIDs))
	if err != nil {
		return nil, fmt.Errorf("counting the open findings of %d work items: %w", len(itemIDs), err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("scanning an open finding count: %w", err)
		}
		counts[id] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the open finding counts: %w", err)
	}
	return counts, nil
}

// Dismiss marks the finding dismissed; changed is false when it already was
// (or there is no such finding).
func (r *ItemCheckRepository) Dismiss(ctx context.Context, findingID uuid.UUID, userID *uuid.UUID, now time.Time) (changed bool, err error) {
	by := uuid.NullUUID{}
	if userID != nil {
		by = uuid.NullUUID{UUID: *userID, Valid: true}
	}
	res, err := r.db.ExecContext(ctx, itemFindingDismissQuery, findingID, now.UTC(), by)
	if err != nil {
		return false, fmt.Errorf("dismissing finding %s: %w", findingID, err)
	}
	return rowsChanged(res, "dismissing finding")
}

// Restore clears the dismissal, and deletes the finding when no item reports
// it any more; it says which it did, or model.FindingRestoreUnchanged when the
// finding was not dismissed (or there is no such finding).
func (r *ItemCheckRepository) Restore(ctx context.Context, findingID uuid.UUID) (model.FindingRestoreResult, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("beginning the restore of finding %s: %w", findingID, err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	res, err := tx.ExecContext(ctx, itemFindingRestoreQuery, findingID)
	if err != nil {
		return "", fmt.Errorf("restoring finding %s: %w", findingID, err)
	}
	restored, err := rowsChanged(res, "restoring finding")
	if err != nil {
		return "", err
	}
	res, err = tx.ExecContext(ctx, itemFindingRestoreDeleteQuery, findingID)
	if err != nil {
		return "", fmt.Errorf("deleting the unreported finding %s: %w", findingID, err)
	}
	deleted, err := rowsChanged(res, "deleting an unreported finding")
	if err != nil {
		return "", err
	}
	if !restored && !deleted {
		// Either the finding was not dismissed (or is gone), and this changes
		// nothing again, or a check reported it between the two statements:
		// the delete waited for that report and found it reported, so the
		// finding can be restored now.
		res, err = tx.ExecContext(ctx, itemFindingRestoreQuery, findingID)
		if err != nil {
			return "", fmt.Errorf("restoring finding %s: %w", findingID, err)
		}
		if restored, err = rowsChanged(res, "restoring finding"); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("committing the restore of finding %s: %w", findingID, err)
	}
	switch {
	case restored:
		return model.FindingRestored, nil
	case deleted:
		return model.FindingRestoreRemoved, nil
	}
	return model.FindingRestoreUnchanged, nil
}

func rowsChanged(res sql.Result, what string) (bool, error) {
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("counting the rows changed by %s: %w", what, err)
	}
	return n > 0, nil
}
