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

// AssistantAgentRepository persists assistant agents (assistant_agents). It
// reads and writes only live rows: a soft-deleted agent is never found, and
// its key is free for a new agent.
type AssistantAgentRepository struct {
	db *sql.DB
}

// NewAssistantAgentRepository creates an AssistantAgentRepository.
func NewAssistantAgentRepository(db *sql.DB) *AssistantAgentRepository {
	return &AssistantAgentRepository{db: db}
}

const assistantAgentColumns = `id, key, name, description, icon, instructions, tool_set, unattended_rule,
	model, effort, builtin, place, account, permission_mode, created_at, updated_at, deleted_at`

const (
	listAssistantAgentsQuery = `SELECT ` + assistantAgentColumns + ` FROM assistant_agents
	WHERE deleted_at IS NULL
	ORDER BY lower(name), id`

	getAssistantAgentByKeyQuery = `SELECT ` + assistantAgentColumns + ` FROM assistant_agents
	WHERE key = $1 AND deleted_at IS NULL`

	getAssistantAgentByIDQuery = `SELECT ` + assistantAgentColumns + ` FROM assistant_agents
	WHERE id = $1 AND deleted_at IS NULL`

	// insertAssistantAgentQuery never inserts a built-in agent: those ship in
	// migrations.
	insertAssistantAgentQuery = `INSERT INTO assistant_agents
	(key, name, description, icon, instructions, tool_set, unattended_rule, model, effort, place, account, permission_mode, builtin)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, false)
	RETURNING id, created_at, updated_at`

	updateAssistantAgentQuery = `UPDATE assistant_agents
	SET name = $2, description = $3, icon = $4, instructions = $5, tool_set = $6, unattended_rule = $7,
	    model = $8, effort = $9, account = $10, permission_mode = $11, updated_at = now()
	WHERE id = $1 AND deleted_at IS NULL
	RETURNING updated_at`

	// softDeleteAssistantAgentQuery never deletes a built-in agent (the
	// assistant_agents_builtin_kept check would refuse it too).
	softDeleteAssistantAgentQuery = `UPDATE assistant_agents
	SET deleted_at = now(), updated_at = now()
	WHERE id = $1 AND deleted_at IS NULL AND NOT builtin`
)

// refsByIDQuery reads agents by id with no deleted_at filter: a session that
// ran as an agent later deleted still names it.
const refsByIDQuery = `SELECT id, key, name, icon FROM assistant_agents WHERE id = ANY($1)`

func scanAssistantAgent(s interface{ Scan(dest ...any) error }) (*model.AssistantAgent, error) {
	var a model.AssistantAgent
	var instructions, modelName, effort, account, permissionMode sql.NullString
	var deletedAt sql.NullTime
	if err := s.Scan(&a.ID, &a.Key, &a.Name, &a.Description, &a.Icon, &instructions, &a.ToolSet, &a.UnattendedRule,
		&modelName, &effort, &a.Builtin, &a.Place, &account, &permissionMode, &a.CreatedAt, &a.UpdatedAt, &deletedAt); err != nil {
		return nil, err
	}
	a.Instructions = sourceRepoNullString(instructions)
	a.Model = sourceRepoNullString(modelName)
	a.Effort = sourceRepoNullString(effort)
	a.Account = sourceRepoNullString(account)
	a.PermissionMode = sourceRepoNullString(permissionMode)
	a.CreatedAt = a.CreatedAt.UTC()
	a.UpdatedAt = a.UpdatedAt.UTC()
	if deletedAt.Valid {
		t := deletedAt.Time.UTC()
		a.DeletedAt = &t
	}
	return &a, nil
}

// List returns the live agents by name, case-insensitively, then id.
func (r *AssistantAgentRepository) List(ctx context.Context) ([]model.AssistantAgent, error) {
	rows, err := r.db.QueryContext(ctx, listAssistantAgentsQuery)
	if err != nil {
		return nil, fmt.Errorf("listing assistant agents: %w", err)
	}
	defer rows.Close()
	out := []model.AssistantAgent{}
	for rows.Next() {
		a, err := scanAssistantAgent(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning assistant agent: %w", err)
		}
		out = append(out, *a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing assistant agents: %w", err)
	}
	return out, nil
}

func (r *AssistantAgentRepository) getOne(ctx context.Context, query string, arg any) (*model.AssistantAgent, error) {
	a, err := scanAssistantAgent(r.db.QueryRowContext(ctx, query, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting assistant agent: %w", err)
	}
	return a, nil
}

// GetByKey returns the live agent with the key, or model.ErrNotFound.
func (r *AssistantAgentRepository) GetByKey(ctx context.Context, key string) (*model.AssistantAgent, error) {
	return r.getOne(ctx, getAssistantAgentByKeyQuery, key)
}

// GetByID returns the live agent with the id, or model.ErrNotFound.
func (r *AssistantAgentRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.AssistantAgent, error) {
	return r.getOne(ctx, getAssistantAgentByIDQuery, id)
}

// Create inserts a custom agent (never a built-in), setting a's ID, CreatedAt
// and UpdatedAt. An empty Place is stored, and set on a, as "chat". A key a
// live agent holds answers model.ErrConflict, and an account or permission
// mode on a chat agent is refused by the database's check.
func (r *AssistantAgentRepository) Create(ctx context.Context, a *model.AssistantAgent) error {
	if a.Place == "" {
		a.Place = "chat"
	}
	err := r.db.QueryRowContext(ctx, insertAssistantAgentQuery,
		a.Key, a.Name, a.Description, a.Icon, a.Instructions, a.ToolSet, a.UnattendedRule, a.Model, a.Effort,
		a.Place, a.Account, a.PermissionMode).
		Scan(&a.ID, &a.CreatedAt, &a.UpdatedAt)
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" {
		return fmt.Errorf("assistant agent key %q is taken: %w", a.Key, model.ErrConflict)
	}
	if err != nil {
		return fmt.Errorf("creating assistant agent: %w", err)
	}
	a.Builtin = false
	a.CreatedAt = a.CreatedAt.UTC()
	a.UpdatedAt = a.UpdatedAt.UTC()
	return nil
}

// Update writes a live agent's name, description, icon, instructions, tool
// set, unattended rule, model, effort, account and permission mode, and sets
// a.UpdatedAt. It never writes the place: an agent stays where it was made.
// A missing or deleted agent answers model.ErrNotFound.
func (r *AssistantAgentRepository) Update(ctx context.Context, a *model.AssistantAgent) error {
	err := r.db.QueryRowContext(ctx, updateAssistantAgentQuery,
		a.ID, a.Name, a.Description, a.Icon, a.Instructions, a.ToolSet, a.UnattendedRule, a.Model, a.Effort,
		a.Account, a.PermissionMode).
		Scan(&a.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return model.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("updating assistant agent: %w", err)
	}
	a.UpdatedAt = a.UpdatedAt.UTC()
	return nil
}

// SoftDelete deletes a live custom agent. A built-in, missing or already
// deleted agent answers model.ErrNotFound.
func (r *AssistantAgentRepository) SoftDelete(ctx context.Context, id uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, softDeleteAssistantAgentQuery, id)
	if err != nil {
		return fmt.Errorf("deleting assistant agent: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("deleting assistant agent: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// RefsByID returns the name and icon of each agent in ids that exists, deleted
// ones included, by id. An id with no agent is absent from the map, and an empty
// ids answers an empty map without a query.
func (r *AssistantAgentRepository) RefsByID(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]model.AssistantAgentRef, error) {
	out := map[uuid.UUID]model.AssistantAgentRef{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, refsByIDQuery, pq.Array(ids))
	if err != nil {
		return nil, fmt.Errorf("listing assistant agents by id: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var ref model.AssistantAgentRef
		if err := rows.Scan(&ref.ID, &ref.Key, &ref.Name, &ref.Icon); err != nil {
			return nil, fmt.Errorf("scanning assistant agent: %w", err)
		}
		out[ref.ID] = ref
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing assistant agents by id: %w", err)
	}
	return out, nil
}
