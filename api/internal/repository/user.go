package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

// agentJoin joins the users row aliased u to its agent, aliased a, for the
// agent's icon. It deliberately does not filter a.deleted_at, unlike other
// reads of a soft-deletable table: a deleted agent keeps its icon wherever its
// user is still named.
const agentJoin = `LEFT JOIN assistant_agents a ON a.id = u.agent_id`

// userColumns is the column list every read of a whole user selects, from the
// aliases u (users) and a (agentJoin).
const userColumns = `u.id, u.email, u.display_name, u.password_hash, u.global_role, u.avatar_url,
	u.is_active, u.force_password_change, u.max_projects, u.max_namespaces, u.last_login_at, u.created_at, u.updated_at,
	u.kind, u.agent_id, COALESCE(a.icon, ''), a.deleted_at IS NOT NULL`

const getUserByEmailQuery = `SELECT ` + userColumns + ` FROM users u ` + agentJoin + ` WHERE u.email = $1`

const getUserByIDQuery = `SELECT ` + userColumns + ` FROM users u ` + agentJoin + ` WHERE u.id = $1`

const listUsersQuery = `SELECT ` + userColumns + ` FROM users u ` + agentJoin + ` ORDER BY u.display_name ASC`

// searchUsersQuery finds the people who share a project with the caller ($1),
// 20 at most, and then 20 active agents at most, wherever they are members. $2
// is the ILIKE pattern, '%%' for everyone: a person matches by part of the email
// or name, an agent by part of the name or by its whole address. Part of an
// address would match every agent, since they all share a domain and a prefix.
//
// namespace_slugs are the namespaces a user belongs to, as in
// NamespaceRepository.ListByUser: the ones they are a member of, and the ones
// they work on a project in. The latter are named only where the caller can see
// the namespace, so that sharing one project with someone doesn't tell which
// other namespaces their projects are in.
const searchUsersQuery = `WITH found AS (
		(SELECT u.id
		 FROM users u
		 JOIN project_members pm1 ON pm1.user_id = u.id
		 JOIN project_members pm2 ON pm2.project_id = pm1.project_id
		 WHERE pm2.user_id = $1
		   AND u.id != $1
		   AND u.kind = 'person'
		   AND u.is_active = true
		   AND ($2 = '%%' OR u.email ILIKE $2 OR u.display_name ILIKE $2)
		 GROUP BY u.id
		 ORDER BY u.display_name ASC
		 LIMIT 20)
		UNION ALL
		(SELECT u.id
		 FROM users u
		 WHERE u.id != $1
		   AND u.kind = 'agent'
		   AND u.is_active = true
		   AND ($2 = '%%' OR u.display_name ILIKE $2 OR lower($2::text) = lower('%' || u.email || '%'))
		 ORDER BY u.display_name ASC
		 LIMIT 20)
	), caller_namespaces AS (
		SELECT ns.id FROM namespaces ns
		WHERE EXISTS (SELECT 1 FROM users c WHERE c.id = $1 AND c.global_role = 'admin')
		   OR EXISTS (SELECT 1 FROM namespace_members nm WHERE nm.namespace_id = ns.id AND nm.user_id = $1)
		   OR EXISTS (SELECT 1 FROM projects p JOIN project_members pm ON pm.project_id = p.id
		              WHERE p.namespace_id = ns.id AND p.deleted_at IS NULL AND pm.user_id = $1)
	)
	SELECT ` + userColumns + `,
	       ARRAY(
	         SELECT ns.slug FROM namespaces ns
	         WHERE EXISTS (SELECT 1 FROM namespace_members nm WHERE nm.namespace_id = ns.id AND nm.user_id = u.id)
	            OR (ns.id IN (SELECT id FROM caller_namespaces)
	                AND EXISTS (SELECT 1 FROM projects p JOIN project_members pm ON pm.project_id = p.id
	                            WHERE p.namespace_id = ns.id AND p.deleted_at IS NULL AND pm.user_id = u.id))
	         ORDER BY ns.slug
	       ) AS namespace_slugs
	FROM found f
	JOIN users u ON u.id = f.id
	` + agentJoin + `
	ORDER BY (u.kind = 'agent'), u.display_name ASC`

// UserRepository handles user persistence.
type UserRepository struct {
	db *sql.DB
}

// NewUserRepository creates a new UserRepository.
func NewUserRepository(db *sql.DB) *UserRepository {
	return &UserRepository{db: db}
}

// GetByEmail returns a user by email address.
func (r *UserRepository) GetByEmail(ctx context.Context, email string) (*model.User, error) {
	return scanUser(r.db.QueryRowContext(ctx, getUserByEmailQuery, email))
}

// GetByID returns a user by ID.
func (r *UserRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.User, error) {
	return scanUser(r.db.QueryRowContext(ctx, getUserByIDQuery, id))
}

// Create inserts a new user. A user with no Kind is a person, and Create sets
// it on user.
func (r *UserRepository) Create(ctx context.Context, user *model.User) error {
	if user.Kind == "" {
		user.Kind = model.UserKindPerson
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO users (id, email, display_name, password_hash, global_role, avatar_url, is_active, force_password_change, kind, agent_id)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		user.ID, user.Email, user.DisplayName, sql.NullString{String: user.PasswordHash, Valid: user.PasswordHash != ""},
		user.GlobalRole, user.AvatarURL, user.IsActive, user.ForcePasswordChange, user.Kind, user.AgentID)
	if err != nil {
		return fmt.Errorf("inserting user: %w", err)
	}
	return nil
}

// UpdateLastLogin sets the last_login_at timestamp to now.
func (r *UserRepository) UpdateLastLogin(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE users SET last_login_at = now(), updated_at = now() WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("updating last login: %w", err)
	}
	return nil
}

// UpdateDisplayName sets the display_name for a user.
func (r *UserRepository) UpdateDisplayName(ctx context.Context, id uuid.UUID, displayName string) error {
	result, err := r.db.ExecContext(ctx,
		`UPDATE users SET display_name = $1, updated_at = now() WHERE id = $2`,
		displayName, id)
	if err != nil {
		return fmt.Errorf("updating display name: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// UpdateAvatarURL sets the avatar_url for a user.
func (r *UserRepository) UpdateAvatarURL(ctx context.Context, id uuid.UUID, avatarURL string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE users SET avatar_url = $1, updated_at = now() WHERE id = $2`,
		sql.NullString{String: avatarURL, Valid: avatarURL != ""}, id)
	if err != nil {
		return fmt.Errorf("updating avatar url: %w", err)
	}
	return nil
}

// Search returns the active people visible to the caller (co-project members),
// 20 at most, followed by the active agents, 20 at most, each augmented with
// the slugs of the namespaces they belong to. Each group is ordered by name.
// When query is non-empty, people are filtered by email or display_name (ILIKE)
// and agents by display_name (ILIKE) or their whole email, in any case.
func (r *UserRepository) Search(ctx context.Context, callerID uuid.UUID, query string) ([]model.UserWithNamespaces, error) {
	rows, err := r.db.QueryContext(ctx, searchUsersQuery, callerID, "%"+query+"%")
	if err != nil {
		return nil, fmt.Errorf("searching users: %w", err)
	}
	defer rows.Close()

	var users []model.UserWithNamespaces
	for rows.Next() {
		var namespaceSlugs pq.StringArray
		u, err := scanUserRow(rows, &namespaceSlugs)
		if err != nil {
			return nil, fmt.Errorf("scanning user row: %w", err)
		}
		users = append(users, model.UserWithNamespaces{User: *u, NamespaceSlugs: []string(namespaceSlugs)})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("searching users: %w", err)
	}
	return users, nil
}

// ListAll returns all users (active and inactive), ordered by display_name.
func (r *UserRepository) ListAll(ctx context.Context) ([]model.User, error) {
	rows, err := r.db.QueryContext(ctx, listUsersQuery)
	if err != nil {
		return nil, fmt.Errorf("listing users: %w", err)
	}
	defer rows.Close()

	var users []model.User
	for rows.Next() {
		u, err := scanUserRow(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning user row: %w", err)
		}
		users = append(users, *u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing users: %w", err)
	}
	return users, nil
}

// UpdateGlobalRole changes a user's global role.
func (r *UserRepository) UpdateGlobalRole(ctx context.Context, id uuid.UUID, role string) error {
	result, err := r.db.ExecContext(ctx,
		`UPDATE users SET global_role = $1, updated_at = now() WHERE id = $2`,
		role, id)
	if err != nil {
		return fmt.Errorf("updating global role: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// UpdateIsActive changes a user's active status.
func (r *UserRepository) UpdateIsActive(ctx context.Context, id uuid.UUID, isActive bool) error {
	result, err := r.db.ExecContext(ctx,
		`UPDATE users SET is_active = $1, updated_at = now() WHERE id = $2`,
		isActive, id)
	if err != nil {
		return fmt.Errorf("updating is_active: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// UpdateMaxProjects sets or clears the per-user project limit.
func (r *UserRepository) UpdateMaxProjects(ctx context.Context, id uuid.UUID, maxProjects *int) error {
	var val sql.NullInt32
	if maxProjects != nil {
		val = sql.NullInt32{Int32: int32(*maxProjects), Valid: true}
	}
	result, err := r.db.ExecContext(ctx,
		`UPDATE users SET max_projects = $1, updated_at = now() WHERE id = $2`,
		val, id)
	if err != nil {
		return fmt.Errorf("updating max_projects: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// UpdateMaxNamespaces sets or clears the per-user namespace limit.
func (r *UserRepository) UpdateMaxNamespaces(ctx context.Context, id uuid.UUID, maxNamespaces *int) error {
	var val sql.NullInt32
	if maxNamespaces != nil {
		val = sql.NullInt32{Int32: int32(*maxNamespaces), Valid: true}
	}
	result, err := r.db.ExecContext(ctx,
		`UPDATE users SET max_namespaces = $1, updated_at = now() WHERE id = $2`,
		val, id)
	if err != nil {
		return fmt.Errorf("updating max_namespaces: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// CountByRole returns the number of users with a given global role.
func (r *UserRepository) CountByRole(ctx context.Context, role string) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM users WHERE global_role = $1 AND is_active = true`, role).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("counting users by role: %w", err)
	}
	return count, nil
}

// AgentIsLive reports whether the user's agent exists and is not deleted. It
// is false for a person.
func (r *UserRepository) AgentIsLive(ctx context.Context, userID uuid.UUID) (bool, error) {
	var live bool
	err := r.db.QueryRowContext(ctx,
		`SELECT EXISTS (
		     SELECT 1 FROM users u
		     JOIN assistant_agents a ON a.id = u.agent_id AND a.deleted_at IS NULL
		     WHERE u.id = $1)`, userID).Scan(&live)
	if err != nil {
		return false, fmt.Errorf("checking the user's agent: %w", err)
	}
	return live, nil
}

// UpdatePasswordHash sets a user's password hash and force_password_change flag.
func (r *UserRepository) UpdatePasswordHash(ctx context.Context, id uuid.UUID, hash string, forceChange bool) error {
	result, err := r.db.ExecContext(ctx,
		`UPDATE users SET password_hash = $1, force_password_change = $2, updated_at = now() WHERE id = $3`,
		hash, forceChange, id)
	if err != nil {
		return fmt.Errorf("updating password hash: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

func scanUser(row *sql.Row) (*model.User, error) {
	u, err := scanUserRow(row)
	if err == sql.ErrNoRows {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scanning user: %w", err)
	}
	return u, nil
}

// scanUserRow scans one userColumns row, and into extra any columns selected
// after them. The error is Scan's own.
func scanUserRow(row interface{ Scan(dest ...any) error }, extra ...any) (*model.User, error) {
	var u model.User
	var passwordHash sql.NullString
	var avatarURL sql.NullString
	var maxProjects sql.NullInt32
	var maxNamespaces sql.NullInt32
	var lastLoginAt sql.NullTime

	dest := append([]any{
		&u.ID, &u.Email, &u.DisplayName, &passwordHash, &u.GlobalRole,
		&avatarURL, &u.IsActive, &u.ForcePasswordChange, &maxProjects, &maxNamespaces, &lastLoginAt, &u.CreatedAt, &u.UpdatedAt,
		&u.Kind, &u.AgentID, &u.AgentIcon, &u.AgentDeleted,
	}, extra...)
	if err := row.Scan(dest...); err != nil {
		return nil, err
	}

	u.PasswordHash = passwordHash.String
	if avatarURL.Valid {
		u.AvatarURL = &avatarURL.String
	}
	if maxProjects.Valid {
		v := int(maxProjects.Int32)
		u.MaxProjects = &v
	}
	if maxNamespaces.Valid {
		v := int(maxNamespaces.Int32)
		u.MaxNamespaces = &v
	}
	if lastLoginAt.Valid {
		u.LastLoginAt = &lastLoginAt.Time
	}

	return &u, nil
}
