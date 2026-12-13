package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// LoomSessionDocumentRepository persists Weaver's copies of the design
// documents and plans loom sessions wrote (loom_session_documents).
type LoomSessionDocumentRepository struct {
	db *sql.DB
}

// NewLoomSessionDocumentRepository creates a LoomSessionDocumentRepository.
func NewLoomSessionDocumentRepository(db *sql.DB) *LoomSessionDocumentRepository {
	return &LoomSessionDocumentRepository{db: db}
}

// loomSessionDocumentColumns lists the columns scanLoomSessionDocument reads,
// without a table alias.
const loomSessionDocumentColumns = `id, loom_session_row_id, kind, path, title, flow_plan, loom_updated_at, cut,
	bytes, storage_key, created_at, updated_at`

// loomSessionDocumentAliasedColumns is the same list for the queries that join
// loom_sessions as s, with the documents as d.
const loomSessionDocumentAliasedColumns = `d.id, d.loom_session_row_id, d.kind, d.path, d.title, d.flow_plan,
	d.loom_updated_at, d.cut, d.bytes, d.storage_key, d.created_at, d.updated_at`

func scanLoomSessionDocument(s loomSessionScanner, d *model.LoomSessionDocument) error {
	var updated sql.NullTime
	if err := s.Scan(&d.ID, &d.LoomSessionRowID, &d.Kind, &d.Path, &d.Title, &d.FlowPlan, &updated, &d.Cut,
		&d.Bytes, &d.StorageKey, &d.CreatedAt, &d.UpdatedAt); err != nil {
		return err
	}
	d.LoomUpdatedAt = nil
	if updated.Valid {
		t := updated.Time.UTC()
		d.LoomUpdatedAt = &t
	}
	d.CreatedAt = d.CreatedAt.UTC()
	d.UpdatedAt = d.UpdatedAt.UTC()
	return nil
}

// upsertDocumentQuery inserts a document, or on a re-copy of the same
// (session, kind, path) overwrites every column but its key, ID and creation
// time.
const upsertDocumentQuery = `INSERT INTO loom_session_documents (loom_session_row_id, kind, path, title, flow_plan,
		loom_updated_at, cut, bytes, storage_key)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	ON CONFLICT (loom_session_row_id, kind, path) DO UPDATE SET
		title = EXCLUDED.title, flow_plan = EXCLUDED.flow_plan, loom_updated_at = EXCLUDED.loom_updated_at,
		cut = EXCLUDED.cut, bytes = EXCLUDED.bytes, storage_key = EXCLUDED.storage_key, updated_at = now()
	RETURNING id, created_at, updated_at`

// Upsert stores d, keyed by (LoomSessionRowID, Kind, Path), and sets d.ID,
// d.CreatedAt and d.UpdatedAt from the stored row.
func (r *LoomSessionDocumentRepository) Upsert(ctx context.Context, d *model.LoomSessionDocument) error {
	err := r.db.QueryRowContext(ctx, upsertDocumentQuery,
		d.LoomSessionRowID, d.Kind, d.Path, d.Title, d.FlowPlan, d.LoomUpdatedAt, d.Cut, d.Bytes, d.StorageKey,
	).Scan(&d.ID, &d.CreatedAt, &d.UpdatedAt)
	if err != nil {
		return fmt.Errorf("upserting loom session document: %w", err)
	}
	d.CreatedAt = d.CreatedAt.UTC()
	d.UpdatedAt = d.UpdatedAt.UTC()
	return nil
}

// listDocumentsBySessionQuery lists a session's documents: designs before
// plans, the most recently updated first (unknown last), then by path.
const listDocumentsBySessionQuery = `SELECT ` + loomSessionDocumentColumns + `
	FROM loom_session_documents
	WHERE loom_session_row_id = $1
	ORDER BY kind, loom_updated_at DESC NULLS LAST, path`

// ListBySession returns the session's stored documents (see
// listDocumentsBySessionQuery).
func (r *LoomSessionDocumentRepository) ListBySession(ctx context.Context, rowID uuid.UUID) ([]model.LoomSessionDocument, error) {
	return r.list(ctx, listDocumentsBySessionQuery, rowID)
}

// listDocumentsForItemQuery lists every document of a work item's sessions:
// the newest session first (sessions made at the same instant by id, so a
// session's rows stay adjacent), then as listDocumentsBySessionQuery orders them.
const listDocumentsForItemQuery = `SELECT ` + loomSessionDocumentAliasedColumns + `
	FROM loom_session_documents d
	JOIN loom_sessions s ON s.id = d.loom_session_row_id
	WHERE s.work_item_id = $1
	ORDER BY s.created_at DESC, s.id, d.kind, d.loom_updated_at DESC NULLS LAST, d.path`

// ListForItem returns every stored document of the work item's sessions (see
// listDocumentsForItemQuery).
func (r *LoomSessionDocumentRepository) ListForItem(ctx context.Context, workItemID uuid.UUID) ([]model.LoomSessionDocument, error) {
	return r.list(ctx, listDocumentsForItemQuery, workItemID)
}

func (r *LoomSessionDocumentRepository) list(ctx context.Context, query string, arg uuid.UUID) ([]model.LoomSessionDocument, error) {
	rows, err := r.db.QueryContext(ctx, query, arg)
	if err != nil {
		return nil, fmt.Errorf("listing loom session documents: %w", err)
	}
	defer rows.Close()
	var out []model.LoomSessionDocument
	for rows.Next() {
		var d model.LoomSessionDocument
		if err := scanLoomSessionDocument(rows, &d); err != nil {
			return nil, fmt.Errorf("scanning loom session document: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing loom session documents: %w", err)
	}
	return out, nil
}

// getDocumentForItemQuery reads a document only when one of the work item's
// sessions owns it.
const getDocumentForItemQuery = `SELECT ` + loomSessionDocumentAliasedColumns + `
	FROM loom_session_documents d
	JOIN loom_sessions s ON s.id = d.loom_session_row_id
	WHERE d.id = $1 AND s.work_item_id = $2`

// GetForItem returns the document with the given ID; model.ErrNotFound when it
// is absent or belongs to another work item's session.
func (r *LoomSessionDocumentRepository) GetForItem(ctx context.Context, documentID, workItemID uuid.UUID) (*model.LoomSessionDocument, error) {
	var d model.LoomSessionDocument
	if err := scanLoomSessionDocument(r.db.QueryRowContext(ctx, getDocumentForItemQuery, documentID, workItemID), &d); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("loading loom session document: %w", err)
	}
	return &d, nil
}
