package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// repoLabelClashQuery returns the names of the repository's ($2) labels that
// share a name, without regard to case, with a label of the project ($1).
const repoLabelClashQuery = `SELECT rl.name FROM labels rl
	JOIN source_repositories rsr ON rsr.id = rl.repository_id AND rsr.deleted_at IS NULL
	JOIN labels pl ON lower(pl.name) = lower(rl.name) AND pl.project_id = $1
	JOIN projects pp ON pp.id = pl.project_id AND pp.deleted_at IS NULL
	WHERE rl.repository_id = $2
	GROUP BY rl.name
	ORDER BY lower(rl.name), rl.name`

const assignRepoQuery = `INSERT INTO project_source_repositories (project_id, source_repository_id)
	VALUES ($1, $2) ON CONFLICT DO NOTHING`

const unassignRepoQuery = `DELETE FROM project_source_repositories WHERE project_id = $1 AND source_repository_id = $2`

const unlinkRepoQuery = `DELETE FROM work_item_source_repositories WHERE work_item_id = $1 AND source_repository_id = $2`

// stripRepoLabelsQuery removes the repository's ($2) labels from the items the
// condition picks, which takes $1, and returns what it removed for the items
// that are not soft-deleted.
func stripRepoLabelsQuery(condition string) string {
	return `WITH gone AS (
		DELETE FROM work_item_labels wil USING labels l, work_items wi
		WHERE l.id = wil.label_id AND l.repository_id = $2 AND wi.id = wil.work_item_id AND ` + condition + `
		RETURNING wi.id AS item_id, wi.project_id, wi.deleted_at, wi.created_at,
			l.id AS label_id, l.name, l.color, l.description, l.scope
	)
	SELECT gone.item_id, gone.project_id, gone.label_id, gone.name, gone.color, gone.description, gone.scope,
		sr.id, sr.name
	FROM gone JOIN source_repositories sr ON sr.id = $2
	WHERE gone.deleted_at IS NULL
	ORDER BY gone.created_at, gone.item_id, lower(gone.name), gone.label_id`
}

var (
	stripProjectRepoLabelsQuery = stripRepoLabelsQuery(`wi.project_id = $1`)
	stripItemRepoLabelsQuery    = stripRepoLabelsQuery(`wi.id = $1`)
)

const repoLabelItemRefsQuery = `SELECT wi.id, wi.project_id FROM work_items wi
	WHERE wi.deleted_at IS NULL AND EXISTS (
		SELECT 1 FROM work_item_labels wil JOIN labels l ON l.id = wil.label_id
		WHERE wil.work_item_id = wi.id AND l.repository_id = $1)
	ORDER BY wi.created_at, wi.id`

const deleteRepoLabelsQuery = `DELETE FROM labels WHERE repository_id = $1`

func scanStrippedLabels(rows *sql.Rows) ([]model.StrippedLabel, error) {
	defer rows.Close()
	out := []model.StrippedLabel{}
	for rows.Next() {
		var s model.StrippedLabel
		var repoID uuid.UUID
		l := &s.Label
		if err := rows.Scan(&s.WorkItemID, &s.ProjectID, &l.ID, &l.Name, &l.Color, &l.Description, &l.Scope,
			&repoID, &l.RepositoryName); err != nil {
			return nil, fmt.Errorf("scanning stripped label: %w", err)
		}
		l.RepositoryID = &repoID
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating stripped labels: %w", err)
	}
	return out, nil
}

// stripRepoLabels runs a strip query inside tx.
func stripRepoLabels(ctx context.Context, tx *sql.Tx, query string, ownerID, repoID uuid.UUID) ([]model.StrippedLabel, error) {
	rows, err := tx.QueryContext(ctx, query, ownerID, repoID)
	if err != nil {
		return nil, fmt.Errorf("removing repository labels from items: %w", err)
	}
	return scanStrippedLabels(rows)
}

// AssignRepo assigns the repository to the project unless one of the
// repository's labels has the name of one of the project's own labels; then it
// writes nothing and returns the names. created is false when the assignment
// already existed.
func (r *LabelRepository) AssignRepo(ctx context.Context, projectID, repoID uuid.UUID) (created bool, clashNames []string, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, nil, fmt.Errorf("beginning repository assignment: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	if _, err := tx.ExecContext(ctx, labelRuleLockSQL); err != nil {
		return false, nil, fmt.Errorf("taking label rule lock: %w", err)
	}

	rows, err := tx.QueryContext(ctx, repoLabelClashQuery, projectID, repoID)
	if err != nil {
		return false, nil, fmt.Errorf("checking repository label names: %w", err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return false, nil, fmt.Errorf("scanning clashing label name: %w", err)
		}
		clashNames = append(clashNames, name)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, nil, fmt.Errorf("iterating clashing label names: %w", err)
	}
	rows.Close()
	if len(clashNames) > 0 {
		return false, clashNames, nil
	}

	res, err := tx.ExecContext(ctx, assignRepoQuery, projectID, repoID)
	if err != nil {
		return false, nil, fmt.Errorf("assigning source repository to project: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, nil, fmt.Errorf("checking rows affected: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, nil, fmt.Errorf("committing repository assignment: %w", err)
	}
	return n > 0, nil, nil
}

// UnassignRepo removes the assignment and the repository's labels from every
// item of the project; item-to-repository links stay. It returns the labels it
// took off live items, and model.ErrNotFound when the repository is not
// assigned.
func (r *LabelRepository) UnassignRepo(ctx context.Context, projectID, repoID uuid.UUID) ([]model.StrippedLabel, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("beginning repository unassignment: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	if err := execExactlyOne(ctx, tx, unassignRepoQuery, projectID, repoID); err != nil {
		return nil, fmt.Errorf("unassigning source repository from project: %w", err)
	}
	stripped, err := stripRepoLabels(ctx, tx, stripProjectRepoLabelsQuery, projectID, repoID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing repository unassignment: %w", err)
	}
	return stripped, nil
}

// UnlinkRepo removes the item's link to the repository and the repository's
// labels from the item. It returns the labels it took off, and
// model.ErrNotFound when the item is not linked.
func (r *LabelRepository) UnlinkRepo(ctx context.Context, itemID, repoID uuid.UUID) ([]model.StrippedLabel, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("beginning repository unlink: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	if err := execExactlyOne(ctx, tx, unlinkRepoQuery, itemID, repoID); err != nil {
		return nil, fmt.Errorf("unlinking source repository: %w", err)
	}
	stripped, err := stripRepoLabels(ctx, tx, stripItemRepoLabelsQuery, itemID, repoID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing repository unlink: %w", err)
	}
	return stripped, nil
}

// DeleteRepo soft-deletes the repository and hard-deletes its labels, with
// their attachments, in one transaction. It returns the live items that
// carried one of the labels, and model.ErrNotFound when the repository is
// unknown or already deleted (its labels are then kept).
func (r *LabelRepository) DeleteRepo(ctx context.Context, repoID uuid.UUID) ([]model.ItemRef, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("beginning repository delete: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	rows, err := tx.QueryContext(ctx, repoLabelItemRefsQuery, repoID)
	if err != nil {
		return nil, fmt.Errorf("listing items with repository labels: %w", err)
	}
	refs, err := scanItemRefs(rows)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, deleteRepoLabelsQuery, repoID); err != nil {
		return nil, fmt.Errorf("deleting repository labels: %w", err)
	}
	if err := execExactlyOne(ctx, tx, softDeleteSourceRepoQuery, repoID); err != nil {
		return nil, fmt.Errorf("deleting source repository: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing repository delete: %w", err)
	}
	return refs, nil
}

// execExactlyOne runs a statement that must change a row, and is
// model.ErrNotFound when it changes none.
func execExactlyOne(ctx context.Context, tx *sql.Tx, query string, args ...any) error {
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}
