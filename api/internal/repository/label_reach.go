package repository

import (
	"context"
	"database/sql"
	"errors"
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

// assignRepoQuery assigns the repository ($2) to the project ($1) when, as the
// rule lock sees them, both are live and the repository is in the project's
// namespace; it returns how many pairs qualified (0 or 1) and how many rows it
// wrote (0 when the pair was already assigned). The repository row is share
// locked, so a DeleteRepo under way is waited for and re-checked; a project
// move takes the rule lock, so the namespace read is current.
const assignRepoQuery = `WITH eligible AS (
		SELECT p.id AS project_id, sr.id AS repo_id FROM projects p
		JOIN source_repositories sr ON sr.id = $2 AND sr.namespace_id = p.namespace_id AND sr.deleted_at IS NULL
		WHERE p.id = $1 AND p.deleted_at IS NULL
		FOR SHARE OF sr
	), inserted AS (
		INSERT INTO project_source_repositories (project_id, source_repository_id)
		SELECT project_id, repo_id FROM eligible
		ON CONFLICT DO NOTHING
		RETURNING 1
	)
	SELECT (SELECT count(*) FROM eligible), (SELECT count(*) FROM inserted)`

// clearHomeRepoQuery clears the home repository of every project that has the
// repository ($1) as its home. The foreign key clears it when an assignment
// goes; a soft delete leaves the assignment, so DeleteRepo clears it here.
const clearHomeRepoQuery = `UPDATE projects SET home_source_repository_id = NULL, updated_at = now()
	WHERE home_source_repository_id = $1`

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

// projectLabelClashQuery returns the names of the project's ($1) labels that
// share a name, without regard to case, with a label of the namespace ($2).
const projectLabelClashQuery = `SELECT pl.name FROM labels pl
	JOIN labels nl ON nl.scope = 'namespace' AND nl.namespace_id = $2 AND lower(nl.name) = lower(pl.name)
	WHERE pl.scope = 'project' AND pl.project_id = $1
	GROUP BY pl.name
	ORDER BY lower(pl.name), pl.name`

// lockProjectNamespaceQuery locks a live project and returns its namespace,
// which is NULL for a project in none.
const lockProjectNamespaceQuery = `SELECT namespace_id FROM projects WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`

const setProjectNamespaceQuery = `UPDATE projects SET namespace_id = $2, updated_at = now() WHERE id = $1 AND deleted_at IS NULL`

// carriedOldLabelsQuery lists the labels of the old namespace ($2) that the
// items of the project ($1), soft-deleted ones included, carry, each with the
// label of the target namespace ($3) that has its name, if any.
const carriedOldLabelsQuery = `SELECT ol.id, ol.name, ol.color, ol.description, tl.id
	FROM labels ol
	LEFT JOIN labels tl ON tl.scope = 'namespace' AND tl.namespace_id = $3 AND lower(tl.name) = lower(ol.name)
	WHERE ol.scope = 'namespace' AND ol.namespace_id = $2 AND EXISTS (
		SELECT 1 FROM work_item_labels wil JOIN work_items wi ON wi.id = wil.work_item_id
		WHERE wil.label_id = ol.id AND wi.project_id = $1)
	ORDER BY lower(ol.name), ol.id`

const insertProjectLabelCopyQuery = `INSERT INTO labels (scope, project_id, name, color, description)
	VALUES ('project', $1, $2, $3, $4) RETURNING id`

// repointItemLabelsQuery moves the project's ($1) items from the label $2 to $3.
const repointItemLabelsQuery = `UPDATE work_item_labels SET label_id = $3
	WHERE label_id = $2 AND work_item_id IN (SELECT id FROM work_items WHERE project_id = $1)`

// stripProjectLabelsOfRepositoriesQuery removes every repository label from
// the items of the project ($1) and returns what it removed from live items.
const stripProjectLabelsOfRepositoriesQuery = `WITH gone AS (
		DELETE FROM work_item_labels wil USING labels l, work_items wi
		WHERE l.id = wil.label_id AND l.scope = 'repository' AND wi.id = wil.work_item_id AND wi.project_id = $1
		RETURNING wi.id AS item_id, wi.project_id, wi.deleted_at, wi.created_at,
			l.id AS label_id, l.name, l.color, l.description, l.scope, l.repository_id
	)
	SELECT gone.item_id, gone.project_id, gone.label_id, gone.name, gone.color, gone.description, gone.scope,
		sr.id, sr.name
	FROM gone JOIN source_repositories sr ON sr.id = gone.repository_id
	WHERE gone.deleted_at IS NULL
	ORDER BY gone.created_at, gone.item_id, lower(gone.name), gone.label_id`

const clearProjectRepoAssignmentsQuery = `DELETE FROM project_source_repositories WHERE project_id = $1`

const deleteRepoLabelsQuery = `DELETE FROM labels WHERE repository_id = $1`

// The repository's environment variables and default names go with it, as its
// labels do: a soft-deleted repository keeps no secrets.
const deleteRepoEnvVarsQuery = `DELETE FROM agent_env_vars WHERE repository_id = $1`
const deleteRepoEnvDefaultsQuery = `DELETE FROM agent_env_defaults WHERE repository_id = $1`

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

// scanNames reads a result of one text column, the names of clashing labels.
func scanNames(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scanning clashing label name: %w", err)
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating clashing label names: %w", err)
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
// already existed. It is model.ErrNotFound, and writes nothing, when under the
// lock the project or repository is gone or the repository is not in the
// project's namespace.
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
	if clashNames, err = scanNames(rows); err != nil {
		return false, nil, err
	}
	if len(clashNames) > 0 {
		return false, clashNames, nil
	}

	var eligible, n int
	if err := tx.QueryRowContext(ctx, assignRepoQuery, projectID, repoID).Scan(&eligible, &n); err != nil {
		return false, nil, fmt.Errorf("assigning source repository to project: %w", err)
	}
	if eligible == 0 {
		return false, nil, model.ErrNotFound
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
// their attachments, and its agent environment variables and default names,
// in one transaction. It returns the live items that carried one of the
// labels, and model.ErrNotFound when the repository is unknown or already
// deleted (its labels are then kept).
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
	if _, err := tx.ExecContext(ctx, deleteRepoEnvVarsQuery, repoID); err != nil {
		return nil, fmt.Errorf("deleting repository environment variables: %w", err)
	}
	if _, err := tx.ExecContext(ctx, deleteRepoEnvDefaultsQuery, repoID); err != nil {
		return nil, fmt.Errorf("deleting repository environment defaults: %w", err)
	}
	if _, err := tx.ExecContext(ctx, clearHomeRepoQuery, repoID); err != nil {
		return nil, fmt.Errorf("clearing home repository: %w", err)
	}
	if err := execExactlyOne(ctx, tx, softDeleteSourceRepoQuery, repoID); err != nil {
		return nil, fmt.Errorf("deleting source repository: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing repository delete: %w", err)
	}
	return refs, nil
}

// oldLabel is a label of the namespace a project leaves, which items of the
// project carry, and the label of the target namespace with its name.
type oldLabel struct {
	id                       uuid.UUID
	name, color, description string
	target                   *uuid.UUID
}

func scanCarriedOldLabels(rows *sql.Rows) ([]oldLabel, error) {
	defer rows.Close()
	var out []oldLabel
	for rows.Next() {
		var l oldLabel
		var target uuid.NullUUID
		if err := rows.Scan(&l.id, &l.name, &l.color, &l.description, &target); err != nil {
			return nil, fmt.Errorf("scanning carried namespace label: %w", err)
		}
		if target.Valid {
			l.target = &target.UUID
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating carried namespace labels: %w", err)
	}
	return out, nil
}

// MoveProject moves the project to the namespace in one transaction. When one
// of the project's own labels has the name of a label of the target namespace
// it writes nothing and returns the names. Otherwise the namespace labels of
// the old namespace that the project's items carry (soft-deleted items
// included) become project labels with the same name, colour and description,
// or give way to the target's label of that name; repository labels leave the
// items (stripped lists them for the live ones) and the project's repository
// assignments are cleared. It is model.ErrNotFound when the project is
// unknown or soft-deleted.
func (r *LabelRepository) MoveProject(ctx context.Context, projectID, toNamespaceID uuid.UUID) (clashNames []string, stripped []model.StrippedLabel, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("beginning project move: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	if _, err := tx.ExecContext(ctx, labelRuleLockSQL); err != nil {
		return nil, nil, fmt.Errorf("taking label rule lock: %w", err)
	}

	var from uuid.NullUUID
	if err := tx.QueryRowContext(ctx, lockProjectNamespaceQuery, projectID).Scan(&from); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, model.ErrNotFound
		}
		return nil, nil, fmt.Errorf("locking project: %w", err)
	}

	rows, err := tx.QueryContext(ctx, projectLabelClashQuery, projectID, toNamespaceID)
	if err != nil {
		return nil, nil, fmt.Errorf("checking project label names: %w", err)
	}
	if clashNames, err = scanNames(rows); err != nil {
		return nil, nil, err
	}
	if len(clashNames) > 0 {
		return clashNames, nil, nil
	}

	if err := execExactlyOne(ctx, tx, setProjectNamespaceQuery, projectID, toNamespaceID); err != nil {
		return nil, nil, fmt.Errorf("setting project namespace: %w", err)
	}

	if from.Valid {
		rows, err := tx.QueryContext(ctx, carriedOldLabelsQuery, projectID, from.UUID, toNamespaceID)
		if err != nil {
			return nil, nil, fmt.Errorf("listing carried namespace labels: %w", err)
		}
		carried, err := scanCarriedOldLabels(rows)
		if err != nil {
			return nil, nil, err
		}
		for _, ol := range carried {
			replacement := ol.target
			if replacement == nil {
				var id uuid.UUID
				if err := tx.QueryRowContext(ctx, insertProjectLabelCopyQuery, projectID, ol.name, ol.color, ol.description).Scan(&id); err != nil {
					return nil, nil, fmt.Errorf("converting namespace label %q: %w", ol.name, err)
				}
				replacement = &id
			}
			if _, err := tx.ExecContext(ctx, repointItemLabelsQuery, projectID, ol.id, *replacement); err != nil {
				return nil, nil, fmt.Errorf("re-pointing items from namespace label %q: %w", ol.name, err)
			}
		}
	}

	rows, err = tx.QueryContext(ctx, stripProjectLabelsOfRepositoriesQuery, projectID)
	if err != nil {
		return nil, nil, fmt.Errorf("removing repository labels from items: %w", err)
	}
	stripped, err = scanStrippedLabels(rows)
	if err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, clearProjectRepoAssignmentsQuery, projectID); err != nil {
		return nil, nil, fmt.Errorf("clearing project source repositories: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("committing project move: %w", err)
	}
	return nil, stripped, nil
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
