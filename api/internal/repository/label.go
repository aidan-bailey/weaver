package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// LabelRepository persists labels (labels) and their attachments to work items
// (work_item_labels).
type LabelRepository struct {
	db *sql.DB
}

// NewLabelRepository creates a LabelRepository.
func NewLabelRepository(db *sql.DB) *LabelRepository {
	return &LabelRepository{db: db}
}

// labelScanner is satisfied by *sql.Row and *sql.Rows.
type labelScanner interface {
	Scan(dest ...any) error
}

// scanLabel reads labelColumns into l, then any extra destinations.
func scanLabel(s labelScanner, l *model.Label, extra ...any) error {
	dest := []any{
		&l.ID, &l.Scope, &l.NamespaceID, &l.ProjectID, &l.RepositoryID, &l.Name, &l.Color, &l.Description,
		&l.CreatedBy, &l.CreatedAt, &l.UpdatedAt,
		&l.NamespaceSlug, &l.ProjectKey, &l.RepositoryName, &l.OwnerNamespaceID,
	}
	return s.Scan(append(dest, extra...)...)
}

func scanLabels(rows *sql.Rows) ([]model.Label, error) {
	defer rows.Close()
	out := []model.Label{}
	for rows.Next() {
		var l model.Label
		if err := scanLabel(rows, &l, &l.ItemCount); err != nil {
			return nil, fmt.Errorf("scanning label: %w", err)
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating labels: %w", err)
	}
	return out, nil
}

func scanItemRefs(rows *sql.Rows) ([]model.ItemRef, error) {
	defer rows.Close()
	out := []model.ItemRef{}
	for rows.Next() {
		var ref model.ItemRef
		if err := rows.Scan(&ref.ID, &ref.ProjectID); err != nil {
			return nil, fmt.Errorf("scanning item ref: %w", err)
		}
		out = append(out, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating item refs: %w", err)
	}
	return out, nil
}

// GetByID returns the label with its item count. It is model.ErrNotFound when
// the id is unknown or its project or repository is soft-deleted.
func (r *LabelRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.Label, error) {
	var l model.Label
	if err := scanLabel(r.db.QueryRowContext(ctx, getLabelQuery, id), &l, &l.ItemCount); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("getting label: %w", err)
	}
	return &l, nil
}

// ListByOwner returns the labels of one owner by name: scope global with a nil
// ownerID, otherwise the namespace, project or repository it names.
func (r *LabelRepository) ListByOwner(ctx context.Context, scope string, ownerID *uuid.UUID) ([]model.Label, error) {
	rows, err := r.db.QueryContext(ctx, listLabelsByOwnerQuery, scope, ownerID)
	if err != nil {
		return nil, fmt.Errorf("listing labels by owner: %w", err)
	}
	return scanLabels(rows)
}

// ListReachingProject returns every label an item of the project may carry:
// project, namespace and global labels, and the labels of repositories
// assigned to the project. Project labels come first, repository labels last.
func (r *LabelRepository) ListReachingProject(ctx context.Context, projectID uuid.UUID) ([]model.Label, error) {
	rows, err := r.db.QueryContext(ctx, listLabelsReachingProjectQuery, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing labels reaching project: %w", err)
	}
	return scanLabels(rows)
}

// WithRuleLock runs fn in a transaction that holds the label rule lock, so no
// other writer can create a clashing name between fn's peer check and its
// write. It commits when fn returns nil and rolls back otherwise; fn's error
// is returned as it is.
func (r *LabelRepository) WithRuleLock(ctx context.Context, fn func(tx model.LabelTx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning label transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	if _, err := tx.ExecContext(ctx, labelRuleLockSQL); err != nil {
		return fmt.Errorf("taking label rule lock: %w", err)
	}
	if err := fn(&labelTx{tx: tx}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing label transaction: %w", err)
	}
	return nil
}

// Delete removes the label (hard delete) with its attachments, and returns the
// live items that carried it. It is model.ErrNotFound when the id is unknown.
func (r *LabelRepository) Delete(ctx context.Context, id uuid.UUID) ([]model.ItemRef, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("beginning label delete: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	rows, err := tx.QueryContext(ctx, deleteLabelAttachmentsQuery, id)
	if err != nil {
		return nil, fmt.Errorf("removing label attachments: %w", err)
	}
	refs, err := scanItemRefs(rows)
	if err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, deleteLabelQuery, id)
	if err != nil {
		return nil, fmt.Errorf("deleting label: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, fmt.Errorf("deleting label: %w", err)
	} else if n == 0 {
		return nil, model.ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing label delete: %w", err)
	}
	return refs, nil
}

// ItemRefs returns the live items that carry the label.
func (r *LabelRepository) ItemRefs(ctx context.Context, labelID uuid.UUID) ([]model.ItemRef, error) {
	rows, err := r.db.QueryContext(ctx, labelItemRefsQuery, labelID)
	if err != nil {
		return nil, fmt.Errorf("listing label items: %w", err)
	}
	return scanItemRefs(rows)
}

// ChangeItemLabels removes the labels in remove and attaches the ones in add,
// in one transaction. Attaching a label the item already carries is a no-op.
// by is the user recorded on new attachments, nil for none. The caller
// resolved add against the item's reach before the transaction; reach is
// checked again here under share locks (see lockItemProjectQuery), so a move,
// unassign, unlink or delete that commits meanwhile is either seen here or
// strips what this adds. A label of add that no longer reaches the item fails
// the change whole with label_not_applicable.
func (r *LabelRepository) ChangeItemLabels(ctx context.Context, itemID uuid.UUID, add, remove []uuid.UUID, by *uuid.UUID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning item label change: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	if len(add) > 0 {
		if err := requireItemReach(ctx, tx, itemID, add); err != nil {
			return err
		}
	}
	if len(remove) > 0 {
		if _, err := tx.ExecContext(ctx, removeItemLabelsQuery, itemID, uuidArray(remove)); err != nil {
			return fmt.Errorf("removing item labels: %w", err)
		}
	}
	if len(add) > 0 {
		if _, err := tx.ExecContext(ctx, addItemLabelsQuery, itemID, uuidArray(add), by); err != nil {
			return fmt.Errorf("adding item labels: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing item label change: %w", err)
	}
	return nil
}

// requireItemReach takes the share locks that keep the reach of the item
// still, in their order, and fails with label_not_applicable, naming the
// first such label, when a label of add no longer reaches the item.
func requireItemReach(ctx context.Context, tx *sql.Tx, itemID uuid.UUID, add []uuid.UUID) error {
	ids := uuidArray(add)
	for _, lock := range []struct {
		query string
		arg   any
	}{
		{lockItemProjectQuery, itemID},
		{lockItemRepoLinksQuery, itemID},
		{lockItemProjectReposQuery, itemID},
		{lockLabelsQuery, ids},
	} {
		if _, err := tx.ExecContext(ctx, lock.query, lock.arg); err != nil {
			return fmt.Errorf("locking item label reach: %w", err)
		}
	}
	rows, err := tx.QueryContext(ctx, reachingItemLabelsQuery, itemID, ids)
	if err != nil {
		return fmt.Errorf("checking item label reach: %w", err)
	}
	defer rows.Close()
	reaching := map[uuid.UUID]bool{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("scanning reaching label: %w", err)
		}
		reaching[id] = true
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterating reaching labels: %w", err)
	}
	for _, id := range add {
		if !reaching[id] {
			return model.NewKeyedError(model.ErrValidation, "label_not_applicable",
				fmt.Sprintf("label %s does not apply to this item", id),
				map[string]string{"label": id.String()})
		}
	}
	return nil
}

// labelTx implements model.LabelTx on a transaction that already holds the
// rule lock.
type labelTx struct{ tx *sql.Tx }

var _ model.LabelTx = (*labelTx)(nil)

// Get returns the label as the transaction sees it, with its item count. It is
// model.ErrNotFound when the label is gone or its project or repository is
// soft-deleted.
func (t *labelTx) Get(ctx context.Context, id uuid.UUID) (*model.Label, error) {
	var l model.Label
	if err := scanLabel(t.tx.QueryRowContext(ctx, getLabelQuery, id), &l, &l.ItemCount); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("getting label: %w", err)
	}
	return &l, nil
}

// ProjectNamespace returns the project's namespace as the transaction sees it,
// nil for none. It is model.ErrNotFound when the project is gone or
// soft-deleted.
func (t *labelTx) ProjectNamespace(ctx context.Context, projectID uuid.UUID) (*uuid.UUID, error) {
	var ns *uuid.UUID
	if err := t.tx.QueryRowContext(ctx, projectNamespaceQuery, projectID).Scan(&ns); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("reading project namespace: %w", err)
	}
	return ns, nil
}

// Peers returns the live labels named name, in any case, except the one with
// id excludeID, each with the ids the duplicate rule compares.
func (t *labelTx) Peers(ctx context.Context, name string, excludeID *uuid.UUID) ([]model.LabelPeer, error) {
	rows, err := t.tx.QueryContext(ctx, labelPeersQuery, name, excludeID)
	if err != nil {
		return nil, fmt.Errorf("listing label peers: %w", err)
	}
	defer rows.Close()
	out := []model.LabelPeer{}
	for rows.Next() {
		var p model.LabelPeer
		var linked pq.StringArray
		if err := scanLabel(rows, &p.Label, &linked); err != nil {
			return nil, fmt.Errorf("scanning label peer: %w", err)
		}
		p.LinkedIDs = make([]uuid.UUID, 0, len(linked))
		for _, s := range linked {
			id, err := uuid.Parse(s)
			if err != nil {
				return nil, fmt.Errorf("parsing linked id %q: %w", s, err)
			}
			p.LinkedIDs = append(p.LinkedIDs, id)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating label peers: %w", err)
	}
	return out, nil
}

// Insert writes l and sets its ID, CreatedAt and UpdatedAt. A name the unique
// indexes already hold is model.ErrAlreadyExists.
func (t *labelTx) Insert(ctx context.Context, l *model.Label) error {
	l.ID = uuid.New()
	if err := t.tx.QueryRowContext(ctx, insertLabelQuery,
		l.ID, l.Scope, l.NamespaceID, l.ProjectID, l.RepositoryID, l.Name, l.Color, l.Description, l.CreatedBy,
	).Scan(&l.CreatedAt, &l.UpdatedAt); err != nil {
		return mapLabelWriteError(err, "inserting label")
	}
	return nil
}

// Update writes l's name, colour and description and sets its UpdatedAt. It is
// model.ErrNotFound when the label is gone and model.ErrAlreadyExists when the
// new name clashes in its scope.
func (t *labelTx) Update(ctx context.Context, l *model.Label) error {
	if err := t.tx.QueryRowContext(ctx, updateLabelQuery, l.ID, l.Name, l.Color, l.Description).Scan(&l.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.ErrNotFound
		}
		return mapLabelWriteError(err, "updating label")
	}
	return nil
}

// mapLabelWriteError turns a unique violation (the per-scope name indexes)
// into model.ErrAlreadyExists.
func mapLabelWriteError(err error, what string) error {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" {
		return model.ErrAlreadyExists
	}
	return fmt.Errorf("%s: %w", what, err)
}
