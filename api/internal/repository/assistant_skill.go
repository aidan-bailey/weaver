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

// AssistantSkillRepository persists assistant skills (assistant_skills) and
// their append-only versions (assistant_skill_versions).
type AssistantSkillRepository struct {
	db *sql.DB
}

// NewAssistantSkillRepository creates an AssistantSkillRepository.
func NewAssistantSkillRepository(db *sql.DB) *AssistantSkillRepository {
	return &AssistantSkillRepository{db: db}
}

// skillColumns selects a skill with its current version's editor.
const skillColumns = `s.id, s.scope, s.scope_id, s.name, s.description, s.body, s.current_version,
	s.created_by, s.created_at, s.updated_at, s.deleted_at, cv.edited_by, u.display_name`

// skillFrom joins a skill to its current version and that version's editor.
// The joins are LEFT: the editor is NULL for the built-in skill, or once the
// user is deleted.
const skillFrom = ` FROM assistant_skills s
	LEFT JOIN assistant_skill_versions cv ON cv.skill_id = s.id AND cv.version = s.current_version
	LEFT JOIN users u ON u.id = cv.edited_by`

// skillVersionColumns selects a version with its editor's name; body is the
// body expression (v.body, or an empty string literal for lists).
func skillVersionColumns(body string) string {
	return `v.id, v.skill_id, v.version, v.name, v.description, ` + body + `,
	v.restored_from, v.edited_by, u.display_name, v.edited_at`
}

const skillVersionFrom = ` FROM assistant_skill_versions v
	LEFT JOIN users u ON u.id = v.edited_by`

var (
	listSkillsByScopeQuery = `SELECT ` + skillColumns + skillFrom + `
	WHERE s.deleted_at IS NULL AND s.scope = $1 AND s.scope_id IS NOT DISTINCT FROM $2
	ORDER BY s.name`

	// listSkillsForContextQuery takes the namespace, project and user IDs; a
	// NULL one matches nothing, so a missing context level is skipped.
	listSkillsForContextQuery = `SELECT ` + skillColumns + skillFrom + `
	WHERE s.deleted_at IS NULL AND (
		s.scope = 'global'
		OR (s.scope = 'namespace' AND s.scope_id = $1)
		OR (s.scope = 'project' AND s.scope_id = $2)
		OR (s.scope = 'user' AND s.scope_id = $3))
	ORDER BY s.name`

	// getSkillQuery reads one skill; $2 admits a deleted one.
	getSkillQuery = `SELECT ` + skillColumns + skillFrom + `
	WHERE s.id = $1 AND ($2 OR s.deleted_at IS NULL)`

	listSkillVersionsQuery = `SELECT ` + skillVersionColumns("''") + skillVersionFrom + `
	WHERE v.skill_id = $1
	ORDER BY v.version DESC`

	// getSkillVersionQuery has no deleted_at filter: a deleted skill's
	// versions stay readable.
	getSkillVersionQuery = `SELECT ` + skillVersionColumns("v.body") + skillVersionFrom + `
	WHERE v.skill_id = $1 AND v.version = $2`
)

const (
	insertSkillQuery = `INSERT INTO assistant_skills
	(id, scope, scope_id, name, description, body, current_version, created_by)
	VALUES ($1, $2, $3, $4, $5, $6, 1, $7)
	RETURNING created_at, updated_at`

	// lockSkillQuery serializes writers to one skill. It reads nothing but the
	// skill row: a locking statement that waited re-checks only the locked
	// row, so a version joined here would be the one from before the wait.
	lockSkillQuery = `SELECT id, scope, scope_id, name, description, body, current_version,
	created_by, created_at, updated_at
	FROM assistant_skills
	WHERE id = $1 AND deleted_at IS NULL
	FOR UPDATE`

	updateSkillQuery = `UPDATE assistant_skills
	SET name = $2, description = $3, body = $4, current_version = current_version + 1, updated_at = now()
	WHERE id = $1
	RETURNING current_version`

	insertSkillVersionQuery = `INSERT INTO assistant_skill_versions
	(skill_id, version, name, description, body, restored_from, edited_by)
	VALUES ($1, $2, $3, $4, $5, $6, $7)`

	softDeleteSkillQuery = `UPDATE assistant_skills
	SET deleted_at = now(), deleted_by = $2
	WHERE id = $1 AND deleted_at IS NULL`
)

type skillScanner interface {
	Scan(dest ...any) error
}

func scanSkill(s skillScanner) (*model.AssistantSkill, error) {
	var k model.AssistantSkill
	var scopeID, createdBy, updatedBy uuid.NullUUID
	var deletedAt sql.NullTime
	var updatedByName sql.NullString
	if err := s.Scan(&k.ID, &k.Scope, &scopeID, &k.Name, &k.Description, &k.Body, &k.Version,
		&createdBy, &k.CreatedAt, &k.UpdatedAt, &deletedAt, &updatedBy, &updatedByName); err != nil {
		return nil, err
	}
	if scopeID.Valid {
		k.ScopeID = &scopeID.UUID
	}
	if createdBy.Valid {
		k.CreatedBy = &createdBy.UUID
	}
	if updatedBy.Valid {
		k.UpdatedBy = &updatedBy.UUID
	}
	if deletedAt.Valid {
		t := deletedAt.Time.UTC()
		k.DeletedAt = &t
	}
	k.UpdatedByName = sourceRepoNullString(updatedByName)
	k.CreatedAt = k.CreatedAt.UTC()
	k.UpdatedAt = k.UpdatedAt.UTC()
	return &k, nil
}

func scanSkills(rows *sql.Rows) ([]model.AssistantSkill, error) {
	defer rows.Close()
	out := []model.AssistantSkill{}
	for rows.Next() {
		k, err := scanSkill(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning assistant skill: %w", err)
		}
		out = append(out, *k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating assistant skills: %w", err)
	}
	return out, nil
}

func scanSkillVersion(s skillScanner) (*model.AssistantSkillVersion, error) {
	var v model.AssistantSkillVersion
	var restoredFrom sql.NullInt64
	var editedBy uuid.NullUUID
	var editedByName sql.NullString
	if err := s.Scan(&v.ID, &v.SkillID, &v.Version, &v.Name, &v.Description, &v.Body,
		&restoredFrom, &editedBy, &editedByName, &v.EditedAt); err != nil {
		return nil, err
	}
	if restoredFrom.Valid {
		n := int(restoredFrom.Int64)
		v.RestoredFrom = &n
	}
	if editedBy.Valid {
		v.EditedBy = &editedBy.UUID
	}
	v.EditedByName = sourceRepoNullString(editedByName)
	v.EditedAt = v.EditedAt.UTC()
	return &v, nil
}

// mapSkillWriteError turns a unique violation (the live (scope, scope_id,
// name) index) into model.ErrAlreadyExists.
func mapSkillWriteError(err error, what string) error {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" {
		return model.ErrAlreadyExists
	}
	return fmt.Errorf("%s: %w", what, err)
}

// ListByScope returns a scope's live skills, with bodies, by name. scopeID is
// nil for the global scope.
func (r *AssistantSkillRepository) ListByScope(ctx context.Context, scope string, scopeID *uuid.UUID) ([]model.AssistantSkill, error) {
	rows, err := r.db.QueryContext(ctx, listSkillsByScopeQuery, scope, scopeID)
	if err != nil {
		return nil, fmt.Errorf("listing assistant skills: %w", err)
	}
	return scanSkills(rows)
}

// ListForContext returns every live global skill plus the live namespace,
// project and user skills for the given IDs, with bodies. A nil namespaceID or
// projectID skips that level.
func (r *AssistantSkillRepository) ListForContext(ctx context.Context, namespaceID, projectID *uuid.UUID, userID uuid.UUID) ([]model.AssistantSkill, error) {
	rows, err := r.db.QueryContext(ctx, listSkillsForContextQuery, namespaceID, projectID, userID)
	if err != nil {
		return nil, fmt.Errorf("listing assistant skills for context: %w", err)
	}
	return scanSkills(rows)
}

type skillQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func getSkill(ctx context.Context, q skillQueryer, id uuid.UUID, includeDeleted bool) (*model.AssistantSkill, error) {
	k, err := scanSkill(q.QueryRowContext(ctx, getSkillQuery, id, includeDeleted))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting assistant skill: %w", err)
	}
	return k, nil
}

// GetByID returns a skill; a deleted one only when includeDeleted.
// model.ErrNotFound when it is missing.
func (r *AssistantSkillRepository) GetByID(ctx context.Context, id uuid.UUID, includeDeleted bool) (*model.AssistantSkill, error) {
	return getSkill(ctx, r.db, id, includeDeleted)
}

// Create inserts s as version 1 and fills its ID, Version, timestamps and
// editor, writing version 1 (edited by s.CreatedBy) in the same transaction. A
// name already live in the scope returns model.ErrAlreadyExists.
func (r *AssistantSkillRepository) Create(ctx context.Context, s *model.AssistantSkill) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning assistant skill create: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	id := uuid.New()
	if err := tx.QueryRowContext(ctx, insertSkillQuery,
		id, s.Scope, s.ScopeID, s.Name, s.Description, s.Body, s.CreatedBy,
	).Scan(&s.CreatedAt, &s.UpdatedAt); err != nil {
		return mapSkillWriteError(err, "inserting assistant skill")
	}
	if _, err := tx.ExecContext(ctx, insertSkillVersionQuery,
		id, 1, s.Name, s.Description, s.Body, nil, s.CreatedBy,
	); err != nil {
		return fmt.Errorf("inserting assistant skill version: %w", err)
	}
	created, err := getSkill(ctx, tx, id, false)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing assistant skill create: %w", err)
	}
	*s = *created
	return nil
}

// Update applies w to a live skill as its next version. Nothing changed
// returns the current skill and false, writing nothing. A missing or deleted
// skill is model.ErrNotFound; a name taken in the scope is
// model.ErrAlreadyExists.
func (r *AssistantSkillRepository) Update(ctx context.Context, w model.AssistantSkillWrite) (*model.AssistantSkill, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, fmt.Errorf("beginning assistant skill update: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	var cur model.AssistantSkill
	var scopeID, createdBy uuid.NullUUID
	if err := tx.QueryRowContext(ctx, lockSkillQuery, w.SkillID).Scan(
		&cur.ID, &cur.Scope, &scopeID, &cur.Name, &cur.Description, &cur.Body, &cur.Version,
		&createdBy, &cur.CreatedAt, &cur.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, model.ErrNotFound
		}
		return nil, false, fmt.Errorf("locking assistant skill: %w", err)
	}
	if scopeID.Valid {
		cur.ScopeID = &scopeID.UUID
	}
	if createdBy.Valid {
		cur.CreatedBy = &createdBy.UUID
	}
	next, changed := w.Apply(cur)
	if !changed {
		k, err := getSkill(ctx, tx, w.SkillID, false)
		return k, false, err
	}
	var version int
	if err := tx.QueryRowContext(ctx, updateSkillQuery,
		w.SkillID, next.Name, next.Description, next.Body,
	).Scan(&version); err != nil {
		return nil, false, mapSkillWriteError(err, "updating assistant skill")
	}
	if _, err := tx.ExecContext(ctx, insertSkillVersionQuery,
		w.SkillID, version, next.Name, next.Description, next.Body, w.RestoredFrom, w.EditedBy,
	); err != nil {
		return nil, false, fmt.Errorf("inserting assistant skill version: %w", err)
	}
	k, err := getSkill(ctx, tx, w.SkillID, false)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, fmt.Errorf("committing assistant skill update: %w", err)
	}
	return k, true, nil
}

// SoftDelete marks a skill deleted by a user, keeping its versions and
// freeing its name; model.ErrNotFound when it is missing or already deleted.
func (r *AssistantSkillRepository) SoftDelete(ctx context.Context, id, by uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, softDeleteSkillQuery, id, by)
	if err != nil {
		return fmt.Errorf("deleting assistant skill: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("deleting assistant skill: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// ListVersions returns a skill's versions newest first, without bodies. It
// reads a deleted skill's history too.
func (r *AssistantSkillRepository) ListVersions(ctx context.Context, skillID uuid.UUID) ([]model.AssistantSkillVersion, error) {
	rows, err := r.db.QueryContext(ctx, listSkillVersionsQuery, skillID)
	if err != nil {
		return nil, fmt.Errorf("listing assistant skill versions: %w", err)
	}
	defer rows.Close()
	out := []model.AssistantSkillVersion{}
	for rows.Next() {
		v, err := scanSkillVersion(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning assistant skill version: %w", err)
		}
		out = append(out, *v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating assistant skill versions: %w", err)
	}
	return out, nil
}

// GetVersion returns one version, with its body; model.ErrNotFound when the
// skill has no such version. A deleted skill's versions stay readable.
func (r *AssistantSkillRepository) GetVersion(ctx context.Context, skillID uuid.UUID, version int) (*model.AssistantSkillVersion, error) {
	v, err := scanSkillVersion(r.db.QueryRowContext(ctx, getSkillVersionQuery, skillID, version))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting assistant skill version: %w", err)
	}
	return v, nil
}
