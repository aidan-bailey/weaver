package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// LoomSessionRepository persists loom agent sessions (loom_sessions).
type LoomSessionRepository struct {
	db *sql.DB
}

// NewLoomSessionRepository creates a LoomSessionRepository.
func NewLoomSessionRepository(db *sql.DB) *LoomSessionRepository {
	return &LoomSessionRepository{db: db}
}

const loomSessionColumns = `id, work_item_id, source_repository_id, loom_workspace, loom_session_id, title,
	started_by, api_key_id, status, session_group, verdict, wait_reason, synced_at, sync_error, ended_at,
	created_at, updated_at`

type loomSessionScanner interface {
	Scan(dest ...any) error
}

func scanLoomSession(s loomSessionScanner, r *model.LoomSession) error {
	var srcRepo, startedBy, keyID uuid.NullUUID
	var loomID sql.NullInt64
	var group, verdict, wait, syncErr sql.NullString
	var synced, ended sql.NullTime
	if err := s.Scan(&r.ID, &r.WorkItemID, &srcRepo, &r.LoomWorkspace, &loomID, &r.Title,
		&startedBy, &keyID, &r.Status, &group, &verdict, &wait, &synced, &syncErr, &ended,
		&r.CreatedAt, &r.UpdatedAt); err != nil {
		return err
	}
	if srcRepo.Valid {
		r.SourceRepositoryID = &srcRepo.UUID
	}
	if startedBy.Valid {
		r.StartedBy = &startedBy.UUID
	}
	if keyID.Valid {
		r.APIKeyID = &keyID.UUID
	}
	if loomID.Valid {
		r.LoomSessionID = &loomID.Int64
	}
	r.SessionGroup = sourceRepoNullString(group)
	r.Verdict = sourceRepoNullString(verdict)
	r.WaitReason = sourceRepoNullString(wait)
	r.SyncError = sourceRepoNullString(syncErr)
	if synced.Valid {
		t := synced.Time.UTC()
		r.SyncedAt = &t
	}
	if ended.Valid {
		t := ended.Time.UTC()
		r.EndedAt = &t
	}
	r.CreatedAt = r.CreatedAt.UTC()
	r.UpdatedAt = r.UpdatedAt.UTC()
	return nil
}

// Create inserts s. It returns model.ErrConflict when the work item already
// has an active session (the loom_sessions_active index).
func (r *LoomSessionRepository) Create(ctx context.Context, s *model.LoomSession) error {
	err := r.db.QueryRowContext(ctx,
		`INSERT INTO loom_sessions (id, work_item_id, source_repository_id, loom_workspace, title, started_by, status)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)
		 RETURNING created_at, updated_at`,
		s.ID, s.WorkItemID, s.SourceRepositoryID, s.LoomWorkspace, s.Title, s.StartedBy, s.Status,
	).Scan(&s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" && pqErr.Constraint == "loom_sessions_active" {
			return model.ErrConflict
		}
		return fmt.Errorf("inserting loom session: %w", err)
	}
	s.CreatedAt = s.CreatedAt.UTC()
	s.UpdatedAt = s.UpdatedAt.UTC()
	return nil
}

func (r *LoomSessionRepository) exec(ctx context.Context, what, query string, args ...any) error {
	if _, err := r.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

// SetAPIKey records the minted agent key.
func (r *LoomSessionRepository) SetAPIKey(ctx context.Context, id, keyID uuid.UUID) error {
	return r.exec(ctx, "recording loom session key",
		`UPDATE loom_sessions SET api_key_id = $2, updated_at = now() WHERE id = $1`, id, keyID)
}

// SetLoomSessionID records loom's ID for the session.
func (r *LoomSessionRepository) SetLoomSessionID(ctx context.Context, id uuid.UUID, loomID int64) error {
	return r.exec(ctx, "recording loom session id",
		`UPDATE loom_sessions SET loom_session_id = $2, updated_at = now() WHERE id = $1`, id, loomID)
}

// UpdateState stores loom's state as read at `at` and clears sync_error.
// An ended row is left alone.
func (r *LoomSessionRepository) UpdateState(ctx context.Context, id uuid.UUID, st model.LoomSessionState, at time.Time) error {
	return r.exec(ctx, "updating loom session state",
		`UPDATE loom_sessions
		 SET status = $2, session_group = NULLIF($3, ''), verdict = NULLIF($4, ''), wait_reason = NULLIF($5, ''),
		     synced_at = $6, sync_error = NULL, updated_at = now()
		 WHERE id = $1 AND ended_at IS NULL`,
		id, st.Status, st.Group, st.Verdict, st.WaitReason, at.UTC())
}

// SetSyncError records why loom could not be read at `at`.
func (r *LoomSessionRepository) SetSyncError(ctx context.Context, id uuid.UUID, key string, at time.Time) error {
	return r.exec(ctx, "recording loom session sync error",
		`UPDATE loom_sessions SET sync_error = $2, synced_at = $3, updated_at = now()
		 WHERE id = $1 AND ended_at IS NULL`, id, key, at.UTC())
}

// End marks the session ended at `at` and forgets its key. Ending an ended
// row changes nothing.
func (r *LoomSessionRepository) End(ctx context.Context, id uuid.UUID, at time.Time) error {
	return r.exec(ctx, "ending loom session",
		`UPDATE loom_sessions SET ended_at = $2, api_key_id = NULL, updated_at = now()
		 WHERE id = $1 AND ended_at IS NULL`, id, at.UTC())
}

// Delete removes a row (an abandoned start).
func (r *LoomSessionRepository) Delete(ctx context.Context, id uuid.UUID) error {
	return r.exec(ctx, "deleting loom session", `DELETE FROM loom_sessions WHERE id = $1`, id)
}

// LatestForItem returns the work item's active session, else its most
// recently created one; model.ErrNotFound when it never had one.
func (r *LoomSessionRepository) LatestForItem(ctx context.Context, workItemID uuid.UUID) (*model.LoomSession, error) {
	var s model.LoomSession
	err := scanLoomSession(r.db.QueryRowContext(ctx,
		`SELECT `+loomSessionColumns+` FROM loom_sessions WHERE work_item_id = $1
		 ORDER BY (ended_at IS NULL) DESC, created_at DESC LIMIT 1`, workItemID), &s)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("loading loom session: %w", err)
	}
	return &s, nil
}

// ListActive returns every session not yet ended, oldest first.
func (r *LoomSessionRepository) ListActive(ctx context.Context) ([]model.LoomSession, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+loomSessionColumns+` FROM loom_sessions WHERE ended_at IS NULL ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("listing active loom sessions: %w", err)
	}
	defer rows.Close()
	var out []model.LoomSession
	for rows.Next() {
		var s model.LoomSession
		if err := scanLoomSession(rows, &s); err != nil {
			return nil, fmt.Errorf("scanning loom session: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing active loom sessions: %w", err)
	}
	return out, nil
}

// latestForProjectQuery picks, per work item in the project that is not
// deleted, the row LatestForItem would: the active session, else the most
// recently created one.
const latestForProjectQuery = `SELECT DISTINCT ON (work_item_id) ` + loomSessionColumns + `
	FROM loom_sessions
	WHERE work_item_id IN (SELECT id FROM work_items WHERE project_id = $1 AND deleted_at IS NULL)
	ORDER BY work_item_id, (ended_at IS NULL) DESC, created_at DESC`

// LatestForProject returns each of the project's work items' latest session
// (as LatestForItem picks it); items that never had one are absent.
func (r *LoomSessionRepository) LatestForProject(ctx context.Context, projectID uuid.UUID) ([]model.LoomSession, error) {
	rows, err := r.db.QueryContext(ctx, latestForProjectQuery, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing the project's loom sessions: %w", err)
	}
	defer rows.Close()
	var out []model.LoomSession
	for rows.Next() {
		var s model.LoomSession
		if err := scanLoomSession(rows, &s); err != nil {
			return nil, fmt.Errorf("scanning loom session: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing the project's loom sessions: %w", err)
	}
	return out, nil
}

// qualifiedLoomSessionColumns is loomSessionColumns with each column prefixed
// "ls.", for queries that join loom_sessions to tables sharing column names.
var qualifiedLoomSessionColumns = func() string {
	cols := strings.Split(loomSessionColumns, ",")
	for i, c := range cols {
		cols[i] = "ls." + strings.TrimSpace(c)
	}
	return strings.Join(cols, ", ")
}()

// activeForProjectQuery lists the project's active sessions on items that are
// not deleted, newest first, with each one's item number and title and its
// repository's names (NULL when the repository is gone). Repositories are
// soft-deleted, so the deleted_at filter sits in the join, keeping the row.
var activeForProjectQuery = `SELECT ` + qualifiedLoomSessionColumns + `, w.item_number, w.title, sr.name, sr.full_name
	FROM loom_sessions ls
	JOIN work_items w ON w.id = ls.work_item_id
	LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL
	WHERE ls.ended_at IS NULL AND w.project_id = $1 AND w.deleted_at IS NULL
	ORDER BY ls.created_at DESC`

// activeLoomSessionScanner feeds scanLoomSession the session's columns and
// keeps the four joined columns that follow them.
type activeLoomSessionScanner struct {
	rows *sql.Rows
	r    *model.ActiveLoomSession
	repo *sql.NullString
	full *sql.NullString
}

func (a activeLoomSessionScanner) Scan(dest ...any) error {
	return a.rows.Scan(append(dest, &a.r.ItemNumber, &a.r.ItemTitle, a.repo, a.full)...)
}

// ActiveForProject returns the project's active sessions (see
// activeForProjectQuery), newest first.
func (r *LoomSessionRepository) ActiveForProject(ctx context.Context, projectID uuid.UUID) ([]model.ActiveLoomSession, error) {
	rows, err := r.db.QueryContext(ctx, activeForProjectQuery, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing the project's active loom sessions: %w", err)
	}
	defer rows.Close()
	var out []model.ActiveLoomSession
	for rows.Next() {
		var s model.ActiveLoomSession
		var repo, full sql.NullString
		if err := scanLoomSession(activeLoomSessionScanner{rows: rows, r: &s, repo: &repo, full: &full}, &s.LoomSession); err != nil {
			return nil, fmt.Errorf("scanning loom session: %w", err)
		}
		s.RepoName = sourceRepoNullString(repo)
		s.RepoFullName = sourceRepoNullString(full)
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing the project's active loom sessions: %w", err)
	}
	return out, nil
}

// needsYouForUserQuery lists the active sessions waiting on the user across
// their projects: the session is needs-you, or done and awaiting review, and
// its item is assigned to the user. Items and projects that are deleted are
// left out, and so are projects the user is not a member of (a role that can
// read is required, as the Agents page requires). The repository join keeps
// the row when the repository was soft-deleted. Needs-you sessions come
// first, then newest first.
var needsYouForUserQuery = `SELECT ` + qualifiedLoomSessionColumns + `, w.item_number, w.title, sr.name, sr.full_name,
	p.key, p.name, ns.slug, ns.display_name, pm.role
	FROM loom_sessions ls
	JOIN work_items w ON w.id = ls.work_item_id
	JOIN projects p ON p.id = w.project_id
	JOIN namespaces ns ON ns.id = p.namespace_id
	JOIN project_members pm ON pm.project_id = p.id AND pm.user_id = $1
	LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL
	WHERE ls.ended_at IS NULL AND w.assignee_id = $1
	  AND w.deleted_at IS NULL AND p.deleted_at IS NULL
	  AND pm.role IN ('owner', 'admin', 'member', 'viewer')
	  AND (ls.session_group = 'needs_you' OR (ls.session_group = 'your_turn' AND ls.verdict = 'done'))
	ORDER BY (ls.session_group = 'needs_you') DESC, ls.created_at DESC`

// needsYouLoomSessionScanner feeds scanLoomSession the session's columns and
// keeps the nine joined columns that follow them.
type needsYouLoomSessionScanner struct {
	rows *sql.Rows
	r    *model.NeedsYouLoomSession
	repo *sql.NullString
	full *sql.NullString
}

func (n needsYouLoomSessionScanner) Scan(dest ...any) error {
	return n.rows.Scan(append(dest, &n.r.ItemNumber, &n.r.ItemTitle, n.repo, n.full,
		&n.r.ProjectKey, &n.r.ProjectName, &n.r.NamespaceSlug, &n.r.NamespaceName, &n.r.Role)...)
}

// NeedsYouForUser returns the active sessions waiting on the user (see
// needsYouForUserQuery), needs-you first, then newest first.
func (r *LoomSessionRepository) NeedsYouForUser(ctx context.Context, userID uuid.UUID) ([]model.NeedsYouLoomSession, error) {
	rows, err := r.db.QueryContext(ctx, needsYouForUserQuery, userID)
	if err != nil {
		return nil, fmt.Errorf("listing the user's waiting loom sessions: %w", err)
	}
	defer rows.Close()
	var out []model.NeedsYouLoomSession
	for rows.Next() {
		var s model.NeedsYouLoomSession
		var repo, full sql.NullString
		if err := scanLoomSession(needsYouLoomSessionScanner{rows: rows, r: &s, repo: &repo, full: &full}, &s.LoomSession); err != nil {
			return nil, fmt.Errorf("scanning loom session: %w", err)
		}
		s.RepoName = sourceRepoNullString(repo)
		s.RepoFullName = sourceRepoNullString(full)
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing the user's waiting loom sessions: %w", err)
	}
	return out, nil
}
