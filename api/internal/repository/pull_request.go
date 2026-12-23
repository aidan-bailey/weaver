package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// pullRequestOnePerSessionIndex is the partial unique index that keeps a
// session to one open pull request; a violation of it is model.ErrAlreadyExists.
const pullRequestOnePerSessionIndex = "pull_requests_one_open_per_session"

// pullRequestGitHubNumberIndex is the partial unique index that keeps a GitHub
// pull request's number to one pull request of a repository; a violation of it
// is model.ErrAlreadyExists.
const pullRequestGitHubNumberIndex = "pull_requests_github_number"

// PullRequestRepository handles pull request persistence: the row, its linked
// work items and its event timeline. Events arrive with their IDs from the
// caller, and each write that records one does so in its own transaction.
type PullRequestRepository struct {
	db *sql.DB
}

// NewPullRequestRepository creates a PullRequestRepository.
func NewPullRequestRepository(db *sql.DB) *PullRequestRepository {
	return &PullRequestRepository{db: db}
}

// pullRequestColumns is the column list scanPullRequest reads. It needs the
// aliases pr (pull_requests), sr (source_repositories), u (users, LEFT JOINed
// on the author) and a (agentJoin); comment_count excludes deleted comments.
const pullRequestColumns = `pr.id, pr.source_repository_id, sr.name, sr.full_name, pr.number, pr.project_id, pr.session_id,
	pr.head_branch, pr.base_branch, pr.title, pr.description, pr.author_id, u.display_name, u.avatar_url,
	COALESCE(u.kind, 'person'), COALESCE(a.icon, ''),
	pr.state, pr.opened_commit, pr.head_commit, pr.merge_base, pr.landed_commit,
	pr.branch_deleted_at, pr.closed_at, pr.closed_by, pr.merged_at,
	(SELECT count(*) FROM pull_request_comments c WHERE c.pull_request_id = pr.id AND c.deleted_at IS NULL),
	pr.created_at, pr.updated_at,
	sr.provider, pr.github_number, pr.github_url, pr.github_head, pr.github_mergeable, pr.github_mergeable_state,
	pr.github_checked_base, pr.github_updated_at, pr.github_synced_at, pr.github_error_key, pr.github_error_detail,
	pr.github_error_head, pr.github_attempts, pr.github_next_attempt_at`

const pullRequestFrom = `FROM pull_requests pr
	JOIN source_repositories sr ON sr.id = pr.source_repository_id
	LEFT JOIN users u ON u.id = pr.author_id
	` + agentJoin

// getPullRequestByNumberQuery reads one pull request by repository ($1) and number ($2).
const getPullRequestByNumberQuery = `SELECT ` + pullRequestColumns + ` ` + pullRequestFrom + `
	WHERE pr.source_repository_id = $1 AND pr.number = $2`

// openPullRequestForSessionQuery reads the open pull request of a session ($1).
const openPullRequestForSessionQuery = `SELECT ` + pullRequestColumns + ` ` + pullRequestFrom + `
	WHERE pr.session_id = $1 AND pr.state = 'open'`

// latestPullRequestForSessionQuery reads the pull request the session ($1)
// shows: its open one, else its newest.
const latestPullRequestForSessionQuery = `SELECT ` + pullRequestColumns + ` ` + pullRequestFrom + `
	WHERE pr.session_id = $1
	ORDER BY (pr.state = 'open') DESC, pr.created_at DESC, pr.id DESC
	LIMIT 1`

// listPullRequestsForBranchQuery reads the pull requests of a repository ($1)
// whose head is a branch ($2), in every state, newest first.
const listPullRequestsForBranchQuery = `SELECT ` + pullRequestColumns + ` ` + pullRequestFrom + `
	WHERE pr.source_repository_id = $1 AND pr.head_branch = $2
	ORDER BY pr.created_at DESC, pr.id DESC`

// movePullRequestSessionQuery hands an open pull request ($1) to a session ($2).
// It leaves updated_at alone: the move is not a change to the pull request.
const movePullRequestSessionQuery = `UPDATE pull_requests SET session_id = $2
	WHERE id = $1 AND state = 'open'`

// pullRequestItemsQuery reads a pull request's ($1) linked items. A deleted
// item is filtered in the ON clause, so it drops out of the list.
const pullRequestItemsQuery = `SELECT l.work_item_id, wi.item_number, wi.display_id, wi.title, wi.status, l.session_item, l.created_at
	FROM pull_request_work_items l
	JOIN work_items wi ON wi.id = l.work_item_id AND wi.deleted_at IS NULL
	WHERE l.pull_request_id = $1
	ORDER BY wi.item_number`

// pullRequestEventsQuery reads a pull request's ($1) timeline, oldest first
// (event IDs are UUIDv7).
const pullRequestEventsQuery = `SELECT e.id, e.pull_request_id, e.actor_id, u.display_name, u.avatar_url,
		COALESCE(u.kind, 'person'), COALESCE(a.icon, ''), e.event_type, e.metadata, e.created_at
	FROM pull_request_events e
	LEFT JOIN users u ON u.id = e.actor_id
	` + agentJoin + `
	WHERE e.pull_request_id = $1
	ORDER BY e.id`

const insertPullRequestQuery = `INSERT INTO pull_requests (
		id, source_repository_id, number, project_id, session_id, head_branch, base_branch, title, description,
		author_id, state, opened_commit, head_commit, merge_base)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
	RETURNING created_at, updated_at`

const insertPullRequestEventQuery = `INSERT INTO pull_request_events (id, pull_request_id, actor_id, event_type, metadata, created_at)
	VALUES ($1, $2, $3, $4, $5, COALESCE($6::timestamptz, now()))`

// setPullRequestStateQuery moves a pull request ($1) from one state ($2) to
// another ($3). Closing stamps closed_at and closed_by ($4); reopening clears
// both; any other target (merged) leaves them.
const setPullRequestStateQuery = `UPDATE pull_requests SET
		state = $3,
		closed_at = CASE WHEN $3::text = 'closed' THEN now() WHEN $3::text = 'open' THEN NULL ELSE closed_at END,
		closed_by = CASE WHEN $3::text = 'closed' THEN $4::uuid WHEN $3::text = 'open' THEN NULL ELSE closed_by END,
		updated_at = now()
	WHERE id = $1 AND state = $2`

// setPullRequestMergedQuery marks an open or closed pull request ($1) merged at
// the commit ($2) that holds it on the default branch, at the time $3 (NULL
// stamps now). A closed one is taken too, since GitHub can merge a pull request
// Weaver holds closed; its closed_at and closed_by are cleared.
const setPullRequestMergedQuery = `UPDATE pull_requests SET state = 'merged', landed_commit = $2,
		merged_at = COALESCE($3::timestamptz, now()), closed_at = NULL, closed_by = NULL, updated_at = now()
	WHERE id = $1 AND state IN ('open', 'closed')`

// setPullRequestGitHubOpenedQuery stores the GitHub pull request's number ($2),
// URL ($3) and head ($4) on an open pull request ($1) that has none yet, and
// clears the error of the step that made it.
const setPullRequestGitHubOpenedQuery = `UPDATE pull_requests SET
		github_number = $2, github_url = $3, github_head = $4::text,
		github_error_key = NULL, github_error_detail = '', github_error_head = NULL,
		github_attempts = 0, github_next_attempt_at = NULL,
		updated_at = now()
	WHERE id = $1 AND github_number IS NULL AND state = 'open'`

// pullRequestUnnumberedQuery finds a pull request ($1) with no GitHub number:
// after setPullRequestGitHubOpenedQuery changed nothing, such a row is one
// that is no longer open.
const pullRequestUnnumberedQuery = `SELECT EXISTS (SELECT 1 FROM pull_requests WHERE id = $1 AND github_number IS NULL)`

// setPullRequestGitHubErrorQuery records a failed step toward GitHub on a pull
// request ($1): the error key ($2) and detail ($3), the stored head when it
// failed ($4) and when to try again ($5); it counts the attempt.
const setPullRequestGitHubErrorQuery = `UPDATE pull_requests SET
		github_error_key = $2, github_error_detail = $3, github_error_head = $4::text,
		github_next_attempt_at = $5::timestamptz, github_attempts = github_attempts + 1
	WHERE id = $1`

// clearPullRequestGitHubErrorQuery forgets the failed step of a pull request ($1).
const clearPullRequestGitHubErrorQuery = `UPDATE pull_requests SET
		github_error_key = NULL, github_error_detail = '', github_error_head = NULL,
		github_next_attempt_at = NULL, github_attempts = 0
	WHERE id = $1`

// recordPullRequestGitHubStateQuery stores a read of the GitHub pull request on
// a pull request ($1): the head ($2) and GitHub's updated_at ($3) when not
// NULL, and the mergeability ($5 mergeable, $6 state, $7 base it was read at)
// only when $4 says it was read, a NULL then clearing it. It always stamps
// github_synced_at and leaves updated_at alone: a read is not a change to the
// pull request.
const recordPullRequestGitHubStateQuery = `UPDATE pull_requests SET
		github_head = COALESCE($2::text, github_head),
		github_updated_at = COALESCE($3::timestamptz, github_updated_at),
		github_mergeable = CASE WHEN $4::boolean THEN $5::boolean ELSE github_mergeable END,
		github_mergeable_state = CASE WHEN $4::boolean THEN $6::text ELSE github_mergeable_state END,
		github_checked_base = CASE WHEN $4::boolean THEN $7::text ELSE github_checked_base END,
		github_synced_at = now()
	WHERE id = $1`

// listPullRequestsForGitHubSyncQuery reads the pull requests of a repository
// ($1) the GitHub sync follows: every open one, and a closed one that has a
// GitHub number and was closed at or after $2. A merged one is settled.
const listPullRequestsForGitHubSyncQuery = `SELECT ` + pullRequestColumns + ` ` + pullRequestFrom + `
	WHERE pr.source_repository_id = $1
		AND (pr.state = 'open'
			OR (pr.state = 'closed' AND pr.github_number IS NOT NULL AND pr.closed_at >= $2::timestamptz))
	ORDER BY pr.id`

// updatePullRequestQuery sets the title ($2) and description ($3) that are
// not NULL on a pull request ($1).
const updatePullRequestQuery = `UPDATE pull_requests SET
		title = COALESCE($2::text, title),
		description = COALESCE($3::text, description),
		updated_at = now()
	WHERE id = $1`

const linkPullRequestItemQuery = `INSERT INTO pull_request_work_items (pull_request_id, work_item_id, created_by, session_item)
	VALUES ($1, $2, $3, $4)
	ON CONFLICT DO NOTHING`

// unlinkPullRequestItemQuery never deletes the session's item.
const unlinkPullRequestItemQuery = `DELETE FROM pull_request_work_items
	WHERE pull_request_id = $1 AND work_item_id = $2 AND NOT session_item`

// openPullRequestsForFollowQuery reads the open pull requests whose branch the
// heads worker follows, grouped by repository. A deleted repository, a
// repository no longer assigned to the pull request's project and a deleted
// project drop out; their pull requests keep their stored commits.
const openPullRequestsForFollowQuery = `SELECT pr.id, pr.source_repository_id, pr.head_branch, pr.base_branch,
		pr.head_commit, pr.merge_base, pr.branch_deleted_at
	FROM pull_requests pr
	JOIN source_repositories sr ON sr.id = pr.source_repository_id
	JOIN project_source_repositories psr ON psr.project_id = pr.project_id AND psr.source_repository_id = pr.source_repository_id
	JOIN projects p ON p.id = pr.project_id
	WHERE pr.state = 'open' AND sr.deleted_at IS NULL AND p.deleted_at IS NULL
	ORDER BY pr.source_repository_id, pr.id`

// recordPullRequestHeadQuery moves a pull request ($1) from the head it was
// read with ($2, NULL before any) to a new one ($3), keeping the stored merge
// base when $4 is NULL and the first commit ever seen as opened_commit. It
// matches only a pull request that is still open and still holds $2, so a
// close or a second worker in between wins; a head back on the branch clears
// the branch-deleted mark.
const recordPullRequestHeadQuery = `UPDATE pull_requests SET
		head_commit = $3::text,
		merge_base = COALESCE($4::text, merge_base),
		opened_commit = COALESCE(opened_commit, $3::text),
		branch_deleted_at = NULL,
		updated_at = now()
	WHERE id = $1 AND state = 'open' AND head_commit IS NOT DISTINCT FROM $2::text`

// recordPullRequestMergeBaseQuery fills the missing merge base ($3) of an open
// pull request ($1) that still holds head $2, for one whose base was missing
// when the head was stored.
const recordPullRequestMergeBaseQuery = `UPDATE pull_requests SET merge_base = $3::text, updated_at = now()
	WHERE id = $1 AND state = 'open' AND merge_base IS NULL AND head_commit IS NOT DISTINCT FROM $2::text`

// recordPullRequestBranchDeletedQuery marks an open pull request ($1) whose
// branch is gone, once.
const recordPullRequestBranchDeletedQuery = `UPDATE pull_requests SET branch_deleted_at = now(), updated_at = now()
	WHERE id = $1 AND state = 'open' AND branch_deleted_at IS NULL`

// clearPullRequestBranchDeletedQuery clears the branch-deleted mark of an open
// pull request ($1) that still holds the head it was read with ($2): the
// branch is back at that commit. It writes no event.
const clearPullRequestBranchDeletedQuery = `UPDATE pull_requests SET branch_deleted_at = NULL, updated_at = now()
	WHERE id = $1 AND state = 'open' AND branch_deleted_at IS NOT NULL AND head_commit IS NOT DISTINCT FROM $2::text`

// pullRequestPageLimit is the page size a filter asks for: the default when
// unset, at most the maximum.
func pullRequestPageLimit(f model.PullRequestFilter) int {
	if f.Limit <= 0 {
		return model.DefaultPullRequestPageLimit
	}
	return min(f.Limit, model.MaxPullRequestPageLimit)
}

// listPullRequestsQuery builds the List statement and its arguments: the
// project ($1), then the state, repository, item and cursor filters that are
// set, and last the row limit (one more than the page, to tell whether more
// follow). Filter values reach the SQL only as arguments.
func listPullRequestsQuery(f model.PullRequestFilter) (string, []any) {
	args := []any{f.ProjectID}
	bind := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	conds := []string{"pr.project_id = $1"}
	if f.State != "" {
		conds = append(conds, "pr.state = "+bind(f.State))
	}
	if f.RepositoryID != nil {
		conds = append(conds, "pr.source_repository_id = "+bind(*f.RepositoryID))
	}
	if f.WorkItemID != nil {
		conds = append(conds, "EXISTS (SELECT 1 FROM pull_request_work_items l WHERE l.pull_request_id = pr.id AND l.work_item_id = "+bind(*f.WorkItemID)+")")
	}
	if f.Cursor != nil {
		conds = append(conds, "pr.id < "+bind(*f.Cursor))
	}
	limit := pullRequestPageLimit(f)
	sqlText := `SELECT ` + pullRequestColumns + ` ` + pullRequestFrom + ` WHERE ` + strings.Join(conds, " AND ") +
		` ORDER BY pr.id DESC LIMIT ` + bind(limit+1)
	return sqlText, args
}

// scanPullRequest reads one pullRequestColumns row. sql.ErrNoRows comes back
// unwrapped for QueryRow callers to test.
func scanPullRequest(row interface{ Scan(dest ...any) error }) (*model.PullRequest, error) {
	var (
		p                                                 model.PullRequest
		fullName, authorName, avatar                      sql.NullString
		openedCommit, headCommit, mergeBase, landedCommit sql.NullString
		sessionID, authorID, closedBy                     uuid.NullUUID
		branchDeletedAt, closedAt, mergedAt               sql.NullTime
		ghNumber                                          sql.NullInt32
		ghMergeable                                       sql.NullBool
		ghURL, ghHead, ghState, ghBase, ghErrKey, ghErrHd sql.NullString
		ghUpdatedAt, ghSyncedAt, ghNextAttempt            sql.NullTime
	)
	if err := row.Scan(&p.ID, &p.RepositoryID, &p.RepositoryName, &fullName, &p.Number, &p.ProjectID, &sessionID,
		&p.HeadBranch, &p.BaseBranch, &p.Title, &p.Description, &authorID, &authorName, &avatar,
		&p.AuthorKind, &p.AuthorAgentIcon,
		&p.State, &openedCommit, &headCommit, &mergeBase, &landedCommit,
		&branchDeletedAt, &closedAt, &closedBy, &mergedAt, &p.CommentCount,
		&p.CreatedAt, &p.UpdatedAt,
		&p.RepositoryProvider, &ghNumber, &ghURL, &ghHead, &ghMergeable, &ghState,
		&ghBase, &ghUpdatedAt, &ghSyncedAt, &ghErrKey, &p.GitHubErrorDetail,
		&ghErrHd, &p.GitHubAttempts, &ghNextAttempt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return nil, fmt.Errorf("scanning pull request: %w", err)
	}
	p.RepositoryFullName = nullStringToPtr(fullName)
	p.SessionID = nullUUIDPtr(sessionID)
	p.AuthorID = nullUUIDPtr(authorID)
	p.AuthorName = nullStringToPtr(authorName)
	p.AuthorAvatarURL = nullStringToPtr(avatar)
	p.OpenedCommit = nullStringToPtr(openedCommit)
	p.HeadCommit = nullStringToPtr(headCommit)
	p.MergeBase = nullStringToPtr(mergeBase)
	p.LandedCommit = nullStringToPtr(landedCommit)
	p.BranchDeletedAt = nullTimeUTC(branchDeletedAt)
	p.ClosedAt = nullTimeUTC(closedAt)
	p.ClosedBy = nullUUIDPtr(closedBy)
	p.MergedAt = nullTimeUTC(mergedAt)
	p.CreatedAt = p.CreatedAt.UTC()
	p.UpdatedAt = p.UpdatedAt.UTC()
	if ghNumber.Valid {
		n := int(ghNumber.Int32)
		p.GitHubNumber = &n
	}
	p.GitHubURL = nullStringToPtr(ghURL)
	p.GitHubHead = nullStringToPtr(ghHead)
	if ghMergeable.Valid {
		m := ghMergeable.Bool
		p.GitHubMergeable = &m
	}
	p.GitHubMergeableState = nullStringToPtr(ghState)
	p.GitHubCheckedBase = nullStringToPtr(ghBase)
	p.GitHubUpdatedAt = nullTimeUTC(ghUpdatedAt)
	p.GitHubSyncedAt = nullTimeUTC(ghSyncedAt)
	p.GitHubErrorKey = nullStringToPtr(ghErrKey)
	p.GitHubErrorHead = nullStringToPtr(ghErrHd)
	p.GitHubNextAttemptAt = nullTimeUTC(ghNextAttempt)
	return &p, nil
}

// isOnePerSessionViolation reports whether err is the unique violation of
// pull_requests_one_open_per_session.
func isOnePerSessionViolation(err error) bool {
	return isPullRequestUniqueViolation(err, pullRequestOnePerSessionIndex)
}

// isPullRequestUniqueViolation reports whether err is a unique violation of
// the index called index.
func isPullRequestUniqueViolation(err error, index string) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == "23505" && pqErr.Constraint == index
}

// insertPullRequestEvent records ev on a pull request in tx. A nil ev records
// nothing; a zero CreatedAt is the database's now().
func insertPullRequestEvent(ctx context.Context, tx *sql.Tx, prID uuid.UUID, ev *model.PullRequestEvent) error {
	if ev == nil {
		return nil
	}
	meta := ev.Metadata
	if meta == nil {
		meta = map[string]any{}
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("encoding pull request event metadata: %w", err)
	}
	var at *time.Time
	if !ev.CreatedAt.IsZero() {
		t := ev.CreatedAt.UTC()
		at = &t
	}
	if _, err := tx.ExecContext(ctx, insertPullRequestEventQuery, ev.ID, prID, ev.ActorID, ev.EventType, metaJSON, at); err != nil {
		return fmt.Errorf("inserting pull request event: %w", err)
	}
	return nil
}

// inTx runs fn in a transaction, committing when it returns nil.
func (r *PullRequestRepository) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing transaction: %w", err)
	}
	return nil
}

// Create opens a pull request in one transaction: it takes the next number of
// the repository (set on pr.Number, with pr.CreatedAt and pr.UpdatedAt), inserts
// the row, links the session's item (session_item, created by the author) and
// records the opened event. A second open pull request for the session is
// model.ErrAlreadyExists.
func (r *PullRequestRepository) Create(ctx context.Context, pr *model.PullRequest, sessionItemID uuid.UUID, opened *model.PullRequestEvent) error {
	return r.inTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx,
			`UPDATE source_repositories SET pull_request_counter = pull_request_counter + 1 WHERE id = $1 RETURNING pull_request_counter`,
			pr.RepositoryID).Scan(&pr.Number)
		if err != nil {
			return fmt.Errorf("incrementing pull request counter: %w", err)
		}
		err = tx.QueryRowContext(ctx, insertPullRequestQuery,
			pr.ID, pr.RepositoryID, pr.Number, pr.ProjectID, pr.SessionID, pr.HeadBranch, pr.BaseBranch, pr.Title, pr.Description,
			pr.AuthorID, pr.State, pr.OpenedCommit, pr.HeadCommit, pr.MergeBase).Scan(&pr.CreatedAt, &pr.UpdatedAt)
		if err != nil {
			if isOnePerSessionViolation(err) {
				return model.ErrAlreadyExists
			}
			return fmt.Errorf("inserting pull request: %w", err)
		}
		pr.CreatedAt, pr.UpdatedAt = pr.CreatedAt.UTC(), pr.UpdatedAt.UTC()
		if _, err := tx.ExecContext(ctx, linkPullRequestItemQuery, pr.ID, sessionItemID, pr.AuthorID, true); err != nil {
			return fmt.Errorf("linking the session's item: %w", err)
		}
		return insertPullRequestEvent(ctx, tx, pr.ID, opened)
	})
}

// GetByNumber returns a repository's pull request by number, or model.ErrNotFound.
func (r *PullRequestRepository) GetByNumber(ctx context.Context, repoID uuid.UUID, number int) (*model.PullRequest, error) {
	pr, err := scanPullRequest(r.db.QueryRowContext(ctx, getPullRequestByNumberQuery, repoID, number))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("getting pull request: %w", err)
	}
	return pr, nil
}

// OpenForSession returns the session's open pull request, or model.ErrNotFound.
func (r *PullRequestRepository) OpenForSession(ctx context.Context, sessionID uuid.UUID) (*model.PullRequest, error) {
	pr, err := scanPullRequest(r.db.QueryRowContext(ctx, openPullRequestForSessionQuery, sessionID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("getting the session's open pull request: %w", err)
	}
	return pr, nil
}

// LatestForSession returns the session's open pull request, else its newest
// one, or model.ErrNotFound when it has none.
func (r *PullRequestRepository) LatestForSession(ctx context.Context, sessionID uuid.UUID) (*model.PullRequest, error) {
	pr, err := scanPullRequest(r.db.QueryRowContext(ctx, latestPullRequestForSessionQuery, sessionID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("getting the session's latest pull request: %w", err)
	}
	return pr, nil
}

// ListForBranch returns the repository's pull requests whose head is branch, in
// every state, newest first; none gives an empty slice.
func (r *PullRequestRepository) ListForBranch(ctx context.Context, repoID uuid.UUID, branch string) ([]model.PullRequest, error) {
	rows, err := r.db.QueryContext(ctx, listPullRequestsForBranchQuery, repoID, branch)
	if err != nil {
		return nil, fmt.Errorf("listing the branch's pull requests: %w", err)
	}
	defer rows.Close()

	prs := []model.PullRequest{}
	for rows.Next() {
		pr, err := scanPullRequest(rows)
		if err != nil {
			return nil, err
		}
		prs = append(prs, *pr)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing the branch's pull requests: %w", err)
	}
	return prs, nil
}

// MoveToSession makes sessionID the session of an open pull request. It records
// no event and leaves updated_at alone. It returns model.ErrNotFound when the
// pull request is missing or not open, and model.ErrAlreadyExists when the
// session already has an open pull request.
func (r *PullRequestRepository) MoveToSession(ctx context.Context, prID, sessionID uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, movePullRequestSessionQuery, prID, sessionID)
	if err != nil {
		if isOnePerSessionViolation(err) {
			return model.ErrAlreadyExists
		}
		return fmt.Errorf("moving the pull request to a session: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("moving the pull request to a session: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// List returns a page of a project's pull requests, newest first, and whether
// more follow.
func (r *PullRequestRepository) List(ctx context.Context, f model.PullRequestFilter) ([]model.PullRequest, bool, error) {
	query, args := listPullRequestsQuery(f)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, fmt.Errorf("listing pull requests: %w", err)
	}
	defer rows.Close()

	var prs []model.PullRequest
	for rows.Next() {
		pr, err := scanPullRequest(rows)
		if err != nil {
			return nil, false, err
		}
		prs = append(prs, *pr)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("listing pull requests: %w", err)
	}
	limit := pullRequestPageLimit(f)
	hasMore := len(prs) > limit
	if hasMore {
		prs = prs[:limit]
	}
	return prs, hasMore, nil
}

// Update sets the title and description that are not nil, and records ev in
// the same transaction. A missing pull request is model.ErrNotFound.
func (r *PullRequestRepository) Update(ctx context.Context, id uuid.UUID, title, description *string, ev *model.PullRequestEvent) error {
	return r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, updatePullRequestQuery, id, title, description)
		if err != nil {
			return fmt.Errorf("updating pull request: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("checking rows affected: %w", err)
		}
		if n == 0 {
			return model.ErrNotFound
		}
		return insertPullRequestEvent(ctx, tx, id, ev)
	})
}

// SetState moves a pull request from one state to another and records ev, in
// one transaction. It reports false, recording nothing, when the pull request
// is not in the from state. Closing stamps closed_at and closed_by; reopening
// clears both. Reopening while the session has another open pull request is
// model.ErrAlreadyExists.
func (r *PullRequestRepository) SetState(ctx context.Context, id uuid.UUID, from, to string, by *uuid.UUID, ev *model.PullRequestEvent) (bool, error) {
	moved := false
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, setPullRequestStateQuery, id, from, to, by)
		if err != nil {
			if isOnePerSessionViolation(err) {
				return model.ErrAlreadyExists
			}
			return fmt.Errorf("setting pull request state: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("checking rows affected: %w", err)
		}
		if n == 0 {
			return nil
		}
		moved = true
		return insertPullRequestEvent(ctx, tx, id, ev)
	})
	if err != nil {
		return false, err
	}
	return moved, nil
}

// SetMerged marks an open or closed pull request merged at landedCommit and
// records ev, in one transaction: a closed one merges too, since GitHub can
// merge a pull request Weaver holds closed, and loses its closed_at and
// closed_by. mergedAt is the merge time to store (written in UTC); the zero
// time stamps now. It reports false, recording nothing, when the pull request
// is already merged or missing.
func (r *PullRequestRepository) SetMerged(ctx context.Context, id uuid.UUID, landedCommit string, mergedAt time.Time, ev *model.PullRequestEvent) (bool, error) {
	var at *time.Time
	if !mergedAt.IsZero() {
		t := mergedAt.UTC()
		at = &t
	}
	moved := false
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, setPullRequestMergedQuery, id, landedCommit, at)
		if err != nil {
			return fmt.Errorf("marking pull request merged: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("checking rows affected: %w", err)
		}
		if n == 0 {
			return nil
		}
		moved = true
		return insertPullRequestEvent(ctx, tx, id, ev)
	})
	if err != nil {
		return false, err
	}
	return moved, nil
}

// Items returns a pull request's linked items that are not deleted, by item number.
func (r *PullRequestRepository) Items(ctx context.Context, prID uuid.UUID) ([]model.PullRequestItem, error) {
	rows, err := r.db.QueryContext(ctx, pullRequestItemsQuery, prID)
	if err != nil {
		return nil, fmt.Errorf("listing pull request items: %w", err)
	}
	defer rows.Close()

	var items []model.PullRequestItem
	for rows.Next() {
		var it model.PullRequestItem
		if err := rows.Scan(&it.WorkItemID, &it.ItemNumber, &it.DisplayID, &it.Title, &it.Status, &it.SessionItem, &it.LinkedAt); err != nil {
			return nil, fmt.Errorf("scanning pull request item: %w", err)
		}
		it.LinkedAt = it.LinkedAt.UTC()
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing pull request items: %w", err)
	}
	return items, nil
}

// LinkItem links a work item to a pull request. It reports true, recording ev
// in the same transaction, only when the link is new; an existing link is left
// as it is.
func (r *PullRequestRepository) LinkItem(ctx context.Context, prID, workItemID uuid.UUID, by *uuid.UUID, ev *model.PullRequestEvent) (bool, error) {
	inserted := false
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, linkPullRequestItemQuery, prID, workItemID, by, false)
		if err != nil {
			return fmt.Errorf("linking pull request item: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("checking rows affected: %w", err)
		}
		if n == 0 {
			return nil
		}
		inserted = true
		return insertPullRequestEvent(ctx, tx, prID, ev)
	})
	if err != nil {
		return false, err
	}
	return inserted, nil
}

// UnlinkItem removes a work item's link, recording ev in the same transaction.
// It reports false when there was no link to remove or the link is the
// session's item, which stays.
func (r *PullRequestRepository) UnlinkItem(ctx context.Context, prID, workItemID uuid.UUID, ev *model.PullRequestEvent) (bool, error) {
	deleted := false
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, unlinkPullRequestItemQuery, prID, workItemID)
		if err != nil {
			return fmt.Errorf("unlinking pull request item: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("checking rows affected: %w", err)
		}
		if n == 0 {
			return nil
		}
		deleted = true
		return insertPullRequestEvent(ctx, tx, prID, ev)
	})
	if err != nil {
		return false, err
	}
	return deleted, nil
}

// Events returns a pull request's timeline, oldest first.
func (r *PullRequestRepository) Events(ctx context.Context, prID uuid.UUID) ([]model.PullRequestEvent, error) {
	rows, err := r.db.QueryContext(ctx, pullRequestEventsQuery, prID)
	if err != nil {
		return nil, fmt.Errorf("listing pull request events: %w", err)
	}
	defer rows.Close()

	var events []model.PullRequestEvent
	for rows.Next() {
		var (
			e            model.PullRequestEvent
			actorID      uuid.NullUUID
			name, avatar sql.NullString
			meta         []byte
		)
		if err := rows.Scan(&e.ID, &e.PullRequestID, &actorID, &name, &avatar, &e.ActorKind, &e.ActorAgentIcon,
			&e.EventType, &meta, &e.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning pull request event: %w", err)
		}
		if err := json.Unmarshal(meta, &e.Metadata); err != nil {
			return nil, fmt.Errorf("decoding pull request event metadata: %w", err)
		}
		e.ActorID = nullUUIDPtr(actorID)
		e.ActorName = nullStringToPtr(name)
		e.ActorAvatarURL = nullStringToPtr(avatar)
		e.CreatedAt = e.CreatedAt.UTC()
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing pull request events: %w", err)
	}
	return events, nil
}

// OpenForFollow returns the open pull requests the heads worker follows (see
// openPullRequestsForFollowQuery), ordered by repository.
func (r *PullRequestRepository) OpenForFollow(ctx context.Context) ([]model.PullRequestFollow, error) {
	rows, err := r.db.QueryContext(ctx, openPullRequestsForFollowQuery)
	if err != nil {
		return nil, fmt.Errorf("listing open pull requests to follow: %w", err)
	}
	defer rows.Close()
	var out []model.PullRequestFollow
	for rows.Next() {
		var f model.PullRequestFollow
		var head, mergeBase sql.NullString
		var deleted sql.NullTime
		if err := rows.Scan(&f.ID, &f.RepositoryID, &f.HeadBranch, &f.BaseBranch, &head, &mergeBase, &deleted); err != nil {
			return nil, fmt.Errorf("scanning pull request to follow: %w", err)
		}
		if head.Valid {
			f.HeadCommit = &head.String
		}
		if mergeBase.Valid {
			f.MergeBase = &mergeBase.String
		}
		f.BranchDeletedAt = nullTimeUTC(deleted)
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading pull requests to follow: %w", err)
	}
	return out, nil
}

// RecordHead stores a new head for a pull request and records ev (the pushed
// event) in one transaction. It reports false, writing nothing, when the pull
// request is no longer open or no longer holds u.From as its head.
func (r *PullRequestRepository) RecordHead(ctx context.Context, u model.PullRequestHeadUpdate, ev *model.PullRequestEvent) (bool, error) {
	return r.recordFollowWrite(ctx, u.ID, ev, recordPullRequestHeadQuery, u.ID, u.From, u.To, u.MergeBase)
}

// RecordBranchDeleted marks an open pull request's branch as gone and records
// ev in one transaction. It reports false, writing nothing, when the pull
// request is not open or is already marked.
func (r *PullRequestRepository) RecordBranchDeleted(ctx context.Context, id uuid.UUID, ev *model.PullRequestEvent) (bool, error) {
	return r.recordFollowWrite(ctx, id, ev, recordPullRequestBranchDeletedQuery, id)
}

// recordFollowWrite runs a conditional update and, only when a row moved,
// inserts ev in the same transaction.
func (r *PullRequestRepository) recordFollowWrite(ctx context.Context, id uuid.UUID, ev *model.PullRequestEvent, query string, args ...any) (bool, error) {
	moved := false
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("updating followed pull request: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("checking rows affected: %w", err)
		}
		if n == 0 {
			return nil
		}
		moved = true
		return insertPullRequestEvent(ctx, tx, id, ev)
	})
	if err != nil {
		return false, err
	}
	return moved, nil
}

// RecordMergeBase stores mergeBase on an open pull request that has none and
// still holds head. It records no event and reports false when a merge base is
// stored, the head has moved or the pull request is not open.
func (r *PullRequestRepository) RecordMergeBase(ctx context.Context, id uuid.UUID, head, mergeBase string) (bool, error) {
	res, err := r.db.ExecContext(ctx, recordPullRequestMergeBaseQuery, id, head, mergeBase)
	if err != nil {
		return false, fmt.Errorf("recording pull request merge base: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("checking rows affected: %w", err)
	}
	return n > 0, nil
}

// ClearBranchDeleted clears an open pull request's branch-deleted mark when it
// still holds head, for a branch pushed again at that commit. It records no
// event and reports false when nothing was marked or the head has moved.
func (r *PullRequestRepository) ClearBranchDeleted(ctx context.Context, id uuid.UUID, head string) (bool, error) {
	res, err := r.db.ExecContext(ctx, clearPullRequestBranchDeletedQuery, id, head)
	if err != nil {
		return false, fmt.Errorf("clearing pull request branch-deleted mark: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("checking rows affected: %w", err)
	}
	return n > 0, nil
}

// SetGitHubOpened stores the number, URL and head of the GitHub pull request on
// an open pull request that has no number yet, clears its GitHub error and
// records ev (the github_opened event), in one transaction. It reports false,
// recording nothing, when a number is already stored. A number another pull
// request of the repository holds is an error wrapping model.ErrAlreadyExists;
// a pull request with no number that is no longer open (closed in Weaver
// while the worker created its GitHub pull request) is
// model.ErrPullRequestNotOpen, and nothing is stored.
func (r *PullRequestRepository) SetGitHubOpened(ctx context.Context, id uuid.UUID, number int, url, head string, ev *model.PullRequestEvent) (bool, error) {
	moved := false
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, setPullRequestGitHubOpenedQuery, id, number, url, head)
		if isPullRequestUniqueViolation(err, pullRequestGitHubNumberIndex) {
			return fmt.Errorf("GitHub pull request #%d belongs to another pull request of the repository: %w", number, model.ErrAlreadyExists)
		}
		if err != nil {
			return fmt.Errorf("storing the GitHub pull request: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("checking rows affected: %w", err)
		}
		if n == 0 {
			var unnumbered bool
			if err := tx.QueryRowContext(ctx, pullRequestUnnumberedQuery, id).Scan(&unnumbered); err != nil {
				return fmt.Errorf("reading why the GitHub pull request was not stored: %w", err)
			}
			if unnumbered {
				return fmt.Errorf("storing GitHub pull request #%d: %w", number, model.ErrPullRequestNotOpen)
			}
			return nil
		}
		moved = true
		return insertPullRequestEvent(ctx, tx, id, ev)
	})
	if err != nil {
		return false, err
	}
	return moved, nil
}

// SetGitHubError records a failed step toward GitHub: the error key and detail,
// head (the stored head when it failed, nil for none) and when to try again
// (nil for never). It counts the attempt. A missing pull request is
// model.ErrNotFound.
func (r *PullRequestRepository) SetGitHubError(ctx context.Context, id uuid.UUID, key, detail string, head *string, nextAttempt *time.Time) error {
	if nextAttempt != nil {
		t := nextAttempt.UTC()
		nextAttempt = &t
	}
	return r.writeGitHub(ctx, "recording the GitHub error", setPullRequestGitHubErrorQuery, id, key, detail, head, nextAttempt)
}

// ClearGitHubError forgets a pull request's GitHub error, its next attempt and
// its attempt count, after a step that went well. A missing pull request is
// model.ErrNotFound.
func (r *PullRequestRepository) ClearGitHubError(ctx context.Context, id uuid.UUID) error {
	return r.writeGitHub(ctx, "clearing the GitHub error", clearPullRequestGitHubErrorQuery, id)
}

// RecordGitHubState stores a read of the GitHub pull request (see
// model.PullRequestGitHubUpdate) and stamps github_synced_at. A missing pull
// request is model.ErrNotFound.
func (r *PullRequestRepository) RecordGitHubState(ctx context.Context, id uuid.UUID, u model.PullRequestGitHubUpdate) error {
	if u.UpdatedAt != nil {
		t := u.UpdatedAt.UTC()
		u.UpdatedAt = &t
	}
	return r.writeGitHub(ctx, "recording the GitHub state", recordPullRequestGitHubStateQuery,
		id, u.Head, u.UpdatedAt, u.MergeableRead, u.Mergeable, u.MergeableState, u.CheckedBase)
}

// writeGitHub runs a one-row update of a pull request's GitHub columns; what
// names the step in the error, and a row that is not there is model.ErrNotFound.
func (r *PullRequestRepository) writeGitHub(ctx context.Context, what, query string, args ...any) error {
	res, err := r.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: checking rows affected: %w", what, err)
	}
	if n == 0 {
		return fmt.Errorf("%s: %w", what, model.ErrNotFound)
	}
	return nil
}

// ListForGitHubSync returns the repository's pull requests the GitHub sync
// follows: every open one, and each closed one that has a GitHub number and was
// closed at or after closedSince. A merged one is not read again.
func (r *PullRequestRepository) ListForGitHubSync(ctx context.Context, repoID uuid.UUID, closedSince time.Time) ([]model.PullRequest, error) {
	rows, err := r.db.QueryContext(ctx, listPullRequestsForGitHubSyncQuery, repoID, closedSince.UTC())
	if err != nil {
		return nil, fmt.Errorf("listing pull requests to sync with GitHub: %w", err)
	}
	defer rows.Close()

	prs := []model.PullRequest{}
	for rows.Next() {
		pr, err := scanPullRequest(rows)
		if err != nil {
			return nil, err
		}
		prs = append(prs, *pr)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing pull requests to sync with GitHub: %w", err)
	}
	return prs, nil
}
