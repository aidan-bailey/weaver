package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// AssistantAgentRepository persists assistant agents (assistant_agents). It
// reads and writes only live rows: a soft-deleted agent is never found, and
// its key is free for a new agent. Every session agent has a user of kind agent,
// which each write here keeps in step with it.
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

const (
	// insertAgentUserQuery makes a session agent's user: $1 is the address, $2
	// the name, $3 the agent. An agent that has a user keeps it.
	insertAgentUserQuery = `INSERT INTO users (email, display_name, global_role, is_active, kind, agent_id)
	VALUES ($1, $2, 'user', true, 'agent', $3)
	ON CONFLICT (agent_id) WHERE agent_id IS NOT NULL DO NOTHING`

	renameAgentUserQuery = `UPDATE users SET display_name = $2, updated_at = now()
	WHERE agent_id = $1 AND kind = 'agent' AND display_name <> $2`

	deactivateAgentUserQuery = `UPDATE users SET is_active = false, updated_at = now()
	WHERE agent_id = $1 AND kind = 'agent' AND is_active`

	// lockSessionAgentsQuery makes EnsureAgentUsers runs take turns and holds
	// off an agent's update or delete until the run commits. It locks deleted
	// agents too: their users are written as well.
	lockSessionAgentsQuery = `SELECT id FROM assistant_agents WHERE place = 'session' ORDER BY id FOR UPDATE`

	sessionAgentsWithoutUserQuery = `SELECT a.id, a.name FROM assistant_agents a
	WHERE a.place = 'session' AND a.deleted_at IS NULL
	  AND NOT EXISTS (SELECT 1 FROM users u WHERE u.agent_id = a.id)
	ORDER BY a.id`

	renameAgentUsersQuery = `UPDATE users u SET display_name = a.name, updated_at = now()
	FROM assistant_agents a
	WHERE a.id = u.agent_id AND a.deleted_at IS NULL AND u.kind = 'agent' AND u.display_name <> a.name`

	deactivateDeletedAgentUsersQuery = `UPDATE users u SET is_active = false, updated_at = now()
	FROM assistant_agents a
	WHERE a.id = u.agent_id AND a.deleted_at IS NOT NULL AND u.kind = 'agent' AND u.is_active`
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
	a.Instructions = nullStringToPtr(instructions)
	a.Model = nullStringToPtr(modelName)
	a.Effort = nullStringToPtr(effort)
	a.Account = nullStringToPtr(account)
	a.PermissionMode = nullStringToPtr(permissionMode)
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
// and UpdatedAt, and a session agent's user with it. An empty Place is stored,
// and set on a, as "chat". A key a live agent holds answers model.ErrConflict,
// and an account or permission mode on a chat agent is refused by the
// database's check.
func (r *AssistantAgentRepository) Create(ctx context.Context, a *model.AssistantAgent) error {
	if a.Place == "" {
		a.Place = "chat"
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning assistant agent create: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	var id uuid.UUID
	var createdAt, updatedAt time.Time
	err = tx.QueryRowContext(ctx, insertAssistantAgentQuery,
		a.Key, a.Name, a.Description, a.Icon, a.Instructions, a.ToolSet, a.UnattendedRule, a.Model, a.Effort,
		a.Place, a.Account, a.PermissionMode).
		Scan(&id, &createdAt, &updatedAt)
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" {
		return fmt.Errorf("assistant agent key %q is taken: %w", a.Key, model.ErrConflict)
	}
	if err != nil {
		return fmt.Errorf("creating assistant agent: %w", err)
	}
	if a.Place == "session" {
		if _, err := insertAgentUser(ctx, tx, id, a.Name); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing assistant agent create: %w", err)
	}
	a.ID = id
	a.Builtin = false
	a.CreatedAt = createdAt.UTC()
	a.UpdatedAt = updatedAt.UTC()
	return nil
}

// insertAgentUser makes the session agent's user and reports whether it did:
// an agent that already has one keeps it.
func insertAgentUser(ctx context.Context, tx *sql.Tx, agentID uuid.UUID, name string) (bool, error) {
	res, err := tx.ExecContext(ctx, insertAgentUserQuery, model.AgentUserEmail(agentID), name, agentID)
	if err != nil {
		return false, fmt.Errorf("inserting the user of agent %s: %w", agentID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("inserting the user of agent %s: %w", agentID, err)
	}
	return n > 0, nil
}

// Update writes a live agent's name, description, icon, instructions, tool
// set, unattended rule, model, effort, account and permission mode, sets
// a.UpdatedAt, and gives a session agent's user the agent's name. It never
// writes the place: an agent stays where it was made. A missing or deleted
// agent answers model.ErrNotFound.
func (r *AssistantAgentRepository) Update(ctx context.Context, a *model.AssistantAgent) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning assistant agent update: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	var updatedAt time.Time
	err = tx.QueryRowContext(ctx, updateAssistantAgentQuery,
		a.ID, a.Name, a.Description, a.Icon, a.Instructions, a.ToolSet, a.UnattendedRule, a.Model, a.Effort,
		a.Account, a.PermissionMode).
		Scan(&updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return model.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("updating assistant agent: %w", err)
	}
	// By the agent's id alone: a.Place may not be the stored place, and a chat
	// agent has no user to match.
	if _, err := tx.ExecContext(ctx, renameAgentUserQuery, a.ID, a.Name); err != nil {
		return fmt.Errorf("renaming the user of agent %s: %w", a.ID, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing assistant agent update: %w", err)
	}
	a.UpdatedAt = updatedAt.UTC()
	return nil
}

// SoftDelete deletes a live custom agent and deactivates a session agent's
// user, which stays so that its name still resolves. A built-in, missing or
// already deleted agent answers model.ErrNotFound.
func (r *AssistantAgentRepository) SoftDelete(ctx context.Context, id uuid.UUID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning assistant agent delete: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	res, err := tx.ExecContext(ctx, softDeleteAssistantAgentQuery, id)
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
	if _, err := tx.ExecContext(ctx, deactivateAgentUserQuery, id); err != nil {
		return fmt.Errorf("deactivating the user of agent %s: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing assistant agent delete: %w", err)
	}
	return nil
}

// EnsureAgentUsers brings the users of kind agent into line with the session
// agents, for agents that a migration wrote: a live agent with no user gets
// one, a user whose name differs from its live agent's is renamed, and a
// deleted agent's active user is deactivated. It never makes a user active: an
// admin may have deactivated a live agent's user on purpose. It returns how
// many users it made. Runs at the same time take turns, so the later one finds
// nothing to make.
func (r *AssistantAgentRepository) EnsureAgentUsers(ctx context.Context) (created int, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("beginning the agent users check: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	// The lock comes before the read. ON CONFLICT covers the agent's unique
	// index alone, so without it two overlapping inserts for one agent could
	// still meet on the email's.
	if _, err := tx.ExecContext(ctx, lockSessionAgentsQuery); err != nil {
		return 0, fmt.Errorf("locking the session agents: %w", err)
	}
	missing, err := sessionAgentsWithoutUser(ctx, tx)
	if err != nil {
		return 0, err
	}
	for _, a := range missing {
		made, err := insertAgentUser(ctx, tx, a.ID, a.Name)
		if err != nil {
			return 0, err
		}
		if made {
			created++
		}
	}
	if _, err := tx.ExecContext(ctx, renameAgentUsersQuery); err != nil {
		return 0, fmt.Errorf("renaming agent users: %w", err)
	}
	if _, err := tx.ExecContext(ctx, deactivateDeletedAgentUsersQuery); err != nil {
		return 0, fmt.Errorf("deactivating the users of deleted agents: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("committing the agent users check: %w", err)
	}
	return created, nil
}

// sessionAgentsWithoutUser returns the id and name of each live session agent
// that has no user.
func sessionAgentsWithoutUser(ctx context.Context, tx *sql.Tx) ([]model.AssistantAgentRef, error) {
	rows, err := tx.QueryContext(ctx, sessionAgentsWithoutUserQuery)
	if err != nil {
		return nil, fmt.Errorf("listing session agents without a user: %w", err)
	}
	defer rows.Close()
	var out []model.AssistantAgentRef
	for rows.Next() {
		var a model.AssistantAgentRef
		if err := rows.Scan(&a.ID, &a.Name); err != nil {
			return nil, fmt.Errorf("scanning a session agent without a user: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing session agents without a user: %w", err)
	}
	return out, nil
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
