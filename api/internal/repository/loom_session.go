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

// activeSessionColumns is what the active-session queries select: the
// session's columns, then its item's project, number and title and its
// repository's names (NULL when the repository is gone).
var activeSessionColumns = qualifiedLoomSessionColumns + ", w.project_id, w.item_number, w.title, sr.name, sr.full_name"

// activeForProjectQuery lists the project's active sessions on items that are
// not deleted, newest first. Repositories are soft-deleted, so the deleted_at
// filter sits in the join, keeping the row.
var activeForProjectQuery = `SELECT ` + activeSessionColumns + `
	FROM loom_sessions ls
	JOIN work_items w ON w.id = ls.work_item_id
	LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL
	WHERE ls.ended_at IS NULL AND w.project_id = $1 AND w.deleted_at IS NULL
	ORDER BY ls.created_at DESC`

// activeAcrossQuery is activeForProjectQuery over the projects in $1, one
// keyset page: newest first with the session ID as tiebreak. The cursor
// session's own key is read by subquery, so a cursor that has since ended
// still pages correctly, and an unknown cursor matches no rows.
var activeAcrossQuery = `SELECT ` + activeSessionColumns + `
	FROM loom_sessions ls
	JOIN work_items w ON w.id = ls.work_item_id
	LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL
	WHERE ls.ended_at IS NULL AND w.project_id = ANY($1) AND w.deleted_at IS NULL
	  AND ($2::uuid IS NULL OR (ls.created_at, ls.id) < (
			SELECT c.created_at, c.id FROM loom_sessions c WHERE c.id = $2::uuid))
	ORDER BY ls.created_at DESC, ls.id DESC
	LIMIT $3`

// activeLoomSessionScanner feeds scanLoomSession the session's columns and
// keeps the five joined columns that follow them.
type activeLoomSessionScanner struct {
	rows *sql.Rows
	r    *model.ActiveLoomSession
	repo *sql.NullString
	full *sql.NullString
}

func (a activeLoomSessionScanner) Scan(dest ...any) error {
	return a.rows.Scan(append(dest, &a.r.ProjectID, &a.r.ItemNumber, &a.r.ItemTitle, a.repo, a.full)...)
}

// scanActiveLoomSessions reads every row of an active-session query.
func scanActiveLoomSessions(rows *sql.Rows) ([]model.ActiveLoomSession, error) {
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
		return nil, fmt.Errorf("iterating loom sessions: %w", err)
	}
	return out, nil
}

// ActiveForProject returns the project's active sessions (see
// activeForProjectQuery), newest first.
func (r *LoomSessionRepository) ActiveForProject(ctx context.Context, projectID uuid.UUID) ([]model.ActiveLoomSession, error) {
	rows, err := r.db.QueryContext(ctx, activeForProjectQuery, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing the project's active loom sessions: %w", err)
	}
	defer rows.Close()
	out, err := scanActiveLoomSessions(rows)
	if err != nil {
		return nil, fmt.Errorf("listing the project's active loom sessions: %w", err)
	}
	return out, nil
}

// ActiveAcross returns one keyset page of the active sessions on items in
// projectIDs (see activeAcrossQuery), newest first, and whether more follow.
// cursor is the last session of the previous page; a limit below 1 means the
// default and one above the maximum is clamped.
func (r *LoomSessionRepository) ActiveAcross(ctx context.Context, projectIDs []uuid.UUID, cursor *uuid.UUID, limit int) ([]model.ActiveLoomSession, bool, error) {
	if limit < 1 {
		limit = model.DefaultAgentSessionPageLimit
	}
	if limit > model.MaxAgentSessionPageLimit {
		limit = model.MaxAgentSessionPageLimit
	}
	var cursorArg interface{}
	if cursor != nil {
		cursorArg = *cursor
	}

	rows, err := r.db.QueryContext(ctx, activeAcrossQuery, pq.Array(projectIDs), cursorArg, limit+1)
	if err != nil {
		return nil, false, fmt.Errorf("listing active loom sessions across projects: %w", err)
	}
	defer rows.Close()
	out, err := scanActiveLoomSessions(rows)
	if err != nil {
		return nil, false, fmt.Errorf("listing active loom sessions across projects: %w", err)
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return out, hasMore, nil
}
