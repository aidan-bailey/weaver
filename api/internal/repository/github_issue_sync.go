package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// issueClaimDueQuery leases the wanted GitHub repository whose issue sync is
// most overdue, in one statement: the ON CONFLICT ... WHERE re-checks the lease,
// so two workers racing for the same row cannot both win, and FOR NO KEY UPDATE
// OF sr SKIP LOCKED makes the second worker take the next due repository
// instead of the one the first is claiming (sr, because the outer join's side
// cannot be locked). NO KEY UPDATE, not UPDATE, so the claim does not conflict
// with the key-share lock that an insert of a child row (an issue, a run, a
// link) takes on the repository. A repository is due when it has no sync row,
// was never attempted, had a sync requested since its last attempt, has an
// unfinished first pass that has not failed (a failing repository waits out its
// interval), or was last attempted before the cutoff for its kind. A row that
// last synced anonymously is a candidate only when the caller allows it. $1 =
// stale-before time, $2 = stale-before time for an anonymous row, $3 =
// allowAnonymous, $4 = lease token, $5 = lease length in seconds. The CASE
// result is cast because Postgres types two bare parameters in a CASE as text,
// which timestamptz cannot be compared with. A new row takes the table
// defaults; a conflicting row keeps its cursors, ETags, status, caught_up and
// anonymous.
const issueClaimDueQuery = `WITH candidate AS (
	SELECT sr.id FROM source_repositories sr
	LEFT JOIN github_issue_syncs s ON s.source_repository_id = sr.id
	WHERE ` + mirrorWantedSQL + `
	  AND sr.provider = 'github'
	  AND (s.lease_until IS NULL OR s.lease_until < now())
	  AND ($3 OR NOT COALESCE(s.anonymous, false))
	  AND (s.source_repository_id IS NULL OR s.last_attempt_at IS NULL
	       OR s.sync_requested_at > s.last_attempt_at
	       OR (NOT s.caught_up AND s.status <> 'error')
	       OR s.last_attempt_at < (CASE WHEN s.anonymous THEN $2 ELSE $1 END)::timestamptz)
	ORDER BY (s.sync_requested_at IS NOT NULL AND (s.last_attempt_at IS NULL OR s.sync_requested_at > s.last_attempt_at)) DESC, s.last_attempt_at NULLS FIRST
	LIMIT 1
	FOR NO KEY UPDATE OF sr SKIP LOCKED
), claimed AS (
	INSERT INTO github_issue_syncs (source_repository_id, lease_token, lease_until, last_attempt_at)
	SELECT id, $4, now() + make_interval(secs => $5), now() FROM candidate
	ON CONFLICT (source_repository_id) DO UPDATE
	SET lease_token = EXCLUDED.lease_token, lease_until = EXCLUDED.lease_until,
	    last_attempt_at = now(), updated_at = now()
	WHERE github_issue_syncs.lease_until IS NULL OR github_issue_syncs.lease_until < now()
	RETURNING source_repository_id, lease_token, issues_cursor, comments_cursor,
	          issues_etag, comments_etag, caught_up, anonymous
)
SELECT ` + sourceRepoColumns + `, claimed.lease_token, claimed.issues_cursor, claimed.comments_cursor,
	claimed.issues_etag, claimed.comments_etag, claimed.caught_up, claimed.anonymous
FROM claimed JOIN source_repositories sr ON sr.id = claimed.source_repository_id AND sr.deleted_at IS NULL`

// issueSaveProgressQuery stores where the sync resumes, only while the caller
// still holds the lease ($2). An empty ETag is stored as NULL.
const issueSaveProgressQuery = `UPDATE github_issue_syncs
	SET issues_cursor = $3, comments_cursor = $4,
	    issues_etag = NULLIF($5, ''), comments_etag = NULLIF($6, ''),
	    caught_up = $7, anonymous = $8, updated_at = now()
	WHERE source_repository_id = $1 AND lease_token = $2`

// issueRecordOKQuery and issueRecordErrorQuery store a result only while the
// caller still holds the lease ($2); a failure keeps the cursors and the last
// good sync time.
const issueRecordOKQuery = `UPDATE github_issue_syncs
	SET status = 'ok', error_key = NULL, last_synced_at = now(),
	    lease_token = NULL, lease_until = NULL, updated_at = now()
	WHERE source_repository_id = $1 AND lease_token = $2`

const issueRecordErrorQuery = `UPDATE github_issue_syncs
	SET status = 'error', error_key = $3, lease_token = NULL, lease_until = NULL, updated_at = now()
	WHERE source_repository_id = $1 AND lease_token = $2`

// upsertIssueQuery writes one issue by (repository, number). It never touches
// id, which comments reference, or thread_synced_at, which only a full thread
// fetch sets. $1 = repository ID; $2.. follow the column order below.
const upsertIssueQuery = `INSERT INTO github_issues (source_repository_id, github_id, number, title, body,
	state, state_reason, author_login, author_avatar_url, labels, assignees, milestone_title,
	comment_count, html_url, github_created_at, github_updated_at, closed_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb, $11::jsonb, $12, $13, $14, $15, $16, $17)
ON CONFLICT (source_repository_id, number) DO UPDATE
SET github_id = EXCLUDED.github_id, title = EXCLUDED.title, body = EXCLUDED.body,
    state = EXCLUDED.state, state_reason = EXCLUDED.state_reason,
    author_login = EXCLUDED.author_login, author_avatar_url = EXCLUDED.author_avatar_url,
    labels = EXCLUDED.labels, assignees = EXCLUDED.assignees, milestone_title = EXCLUDED.milestone_title,
    comment_count = EXCLUDED.comment_count, html_url = EXCLUDED.html_url,
    github_created_at = EXCLUDED.github_created_at, github_updated_at = EXCLUDED.github_updated_at,
    closed_at = EXCLUDED.closed_at, updated_at = now()`

// upsertCommentQuery writes one comment under the issue numbered $2 of
// repository $1. Both the issue and the repository come from the same
// github_issues row, so they cannot disagree, and a comment whose issue is not
// stored inserts nothing.
const upsertCommentQuery = `INSERT INTO github_issue_comments (issue_id, source_repository_id, github_id,
	author_login, author_avatar_url, body, html_url, github_created_at, github_updated_at)
SELECT gi.id, gi.source_repository_id, $3, $4, $5, $6, $7, $8, $9
FROM github_issues gi WHERE gi.source_repository_id = $1 AND gi.number = $2
ON CONFLICT (source_repository_id, github_id) DO UPDATE
SET issue_id = EXCLUDED.issue_id, author_login = EXCLUDED.author_login,
    author_avatar_url = EXCLUDED.author_avatar_url, body = EXCLUDED.body, html_url = EXCLUDED.html_url,
    github_created_at = EXCLUDED.github_created_at, github_updated_at = EXCLUDED.github_updated_at,
    updated_at = now()`

// listDriftedIssuesQuery finds issues, with GitHub's comment count, whose
// stored thread differs in size from that count, at most once per version of
// the issue: a thread that was fetched whole since the issue last changed is
// not fetched again.
const listDriftedIssuesQuery = `SELECT gi.number, gi.comment_count FROM github_issues gi
	WHERE gi.source_repository_id = $1
	  AND gi.comment_count <> (SELECT count(*) FROM github_issue_comments c WHERE c.issue_id = gi.id)
	  AND (gi.thread_synced_at IS NULL OR gi.thread_synced_at < gi.github_updated_at)
	ORDER BY gi.github_updated_at DESC, gi.number DESC
	LIMIT $2`

// replaceThreadDeleteQuery and replaceThreadMarkQuery bracket the upserts of
// ReplaceThread ($1 = repository ID, $2 = issue number). The delete removes
// only the issue's comments whose GitHub ID is not in $3, the thread GitHub
// lists now, so a comment that still exists keeps its row and ID.
const replaceThreadDeleteQuery = `DELETE FROM github_issue_comments c USING github_issues gi
	WHERE gi.source_repository_id = $1 AND gi.number = $2 AND c.issue_id = gi.id
	  AND NOT (c.github_id = ANY($3))`

const replaceThreadMarkQuery = `UPDATE github_issues
	SET thread_synced_at = github_updated_at, updated_at = now()
	WHERE source_repository_id = $1 AND number = $2`

// issueMarkThreadSyncedQuery marks an issue's thread as checked at the issue's
// current version without touching its stored comments, for a thread GitHub no
// longer has ($1 = repository ID, $2 = issue number). It is the statement that
// ends ReplaceThread.
const issueMarkThreadSyncedQuery = replaceThreadMarkQuery

// issuePruneQuery removes the copy of every soft-deleted repository whose sync
// row holds no live lease, in one statement; comments cascade from issues. A
// repository that is merely unassigned keeps its copy. It returns the number of
// issues removed.
const issuePruneQuery = `WITH gone AS (
	SELECT sr.id FROM source_repositories sr
	LEFT JOIN github_issue_syncs s ON s.source_repository_id = sr.id
	WHERE sr.deleted_at IS NOT NULL
	  AND (s.lease_until IS NULL OR s.lease_until < now())
), pruned_issues AS (
	DELETE FROM github_issues WHERE source_repository_id IN (SELECT id FROM gone) RETURNING 1
), pruned_syncs AS (
	DELETE FROM github_issue_syncs WHERE source_repository_id IN (SELECT id FROM gone) RETURNING 1
)
SELECT (SELECT count(*) FROM pruned_issues)`

const issueSyncStatesQuery = `SELECT sr.id, s.source_repository_id IS NOT NULL,
	COALESCE(s.lease_until > now(), false), COALESCE(s.status, ''), s.error_key,
	s.last_synced_at, s.last_attempt_at, s.sync_requested_at, COALESCE(s.caught_up, false)
	FROM source_repositories sr LEFT JOIN github_issue_syncs s ON s.source_repository_id = sr.id
	WHERE sr.id = ANY($1) AND sr.deleted_at IS NULL`

// issueRequestSyncQuery marks the wanted GitHub repositories in $1 for the next
// run, unless one was attempted within $2 seconds.
const issueRequestSyncQuery = `INSERT INTO github_issue_syncs (source_repository_id, sync_requested_at)
	SELECT sr.id, now() FROM source_repositories sr
	WHERE ` + mirrorWantedSQL + ` AND sr.provider = 'github' AND sr.id = ANY($1)
	ON CONFLICT (source_repository_id) DO UPDATE SET sync_requested_at = now(), updated_at = now()
	WHERE github_issue_syncs.last_attempt_at IS NULL
	   OR github_issue_syncs.last_attempt_at < now() - make_interval(secs => $2)`

// GitHubIssueSyncRepository persists the GitHub issue copy and its sync state
// (github_issues, github_issue_comments, github_issue_syncs).
type GitHubIssueSyncRepository struct {
	db *sql.DB
}

// NewGitHubIssueSyncRepository creates a GitHubIssueSyncRepository.
func NewGitHubIssueSyncRepository(db *sql.DB) *GitHubIssueSyncRepository {
	return &GitHubIssueSyncRepository{db: db}
}

// ClaimDue leases the most overdue wanted GitHub repository, or returns
// (nil, nil) when nothing is due or another worker won the race. staleBefore
// is the cutoff for a repository that last synced with a credential,
// anonStaleBefore the later-reaching one for a repository that last synced
// anonymously, which is a candidate only when allowAnonymous is true.
func (r *GitHubIssueSyncRepository) ClaimDue(ctx context.Context, staleBefore, anonStaleBefore time.Time, allowAnonymous bool, lease time.Duration) (*model.IssueSyncClaim, error) {
	var claim model.IssueSyncClaim
	var issuesCursor, commentsCursor sql.NullTime
	var issuesETag, commentsETag sql.NullString
	row := r.db.QueryRowContext(ctx, issueClaimDueQuery,
		staleBefore.UTC(), anonStaleBefore.UTC(), allowAnonymous, uuid.New(), lease.Seconds())
	if err := scanSourceRepo(row, &claim.Repo, &claim.Token, &issuesCursor, &commentsCursor,
		&issuesETag, &commentsETag, &claim.Progress.CaughtUp, &claim.Progress.Anonymous); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("claiming due issue sync: %w", err)
	}
	claim.Progress.IssuesCursor = nullTimeUTC(issuesCursor)
	claim.Progress.CommentsCursor = nullTimeUTC(commentsCursor)
	claim.Progress.IssuesETag = issuesETag.String
	claim.Progress.CommentsETag = commentsETag.String
	return &claim, nil
}

// SaveProgress stores where the sync resumes. It returns model.ErrNotFound
// when the row is gone or token no longer holds the lease.
func (r *GitHubIssueSyncRepository) SaveProgress(ctx context.Context, repoID, token uuid.UUID, p model.IssueSyncProgress) error {
	res, err := r.db.ExecContext(ctx, issueSaveProgressQuery, repoID, token,
		timeArgUTC(p.IssuesCursor), timeArgUTC(p.CommentsCursor), p.IssuesETag, p.CommentsETag,
		p.CaughtUp, p.Anonymous)
	if err != nil {
		return fmt.Errorf("saving issue sync progress: %w", err)
	}
	return requireRowAffected(res)
}

// RecordResult stores a sync outcome and releases the lease. It returns
// model.ErrNotFound when the row is gone or token no longer holds the lease.
func (r *GitHubIssueSyncRepository) RecordResult(ctx context.Context, repoID, token uuid.UUID, res model.IssueSyncResult) error {
	var result sql.Result
	var err error
	if res.Status == model.IssueSyncOK {
		result, err = r.db.ExecContext(ctx, issueRecordOKQuery, repoID, token)
	} else {
		result, err = r.db.ExecContext(ctx, issueRecordErrorQuery, repoID, token, res.ErrorKey)
	}
	if err != nil {
		return fmt.Errorf("recording issue sync result: %w", err)
	}
	return requireRowAffected(result)
}

// requireRowAffected maps a write that matched no row to model.ErrNotFound.
func requireRowAffected(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// timeArgUTC is a nullable timestamp bind parameter, in UTC.
func timeArgUTC(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC()
}

// jsonArg encodes v as a JSON bind parameter, `[]` for a nil slice.
func jsonArg[T any](v []T) (string, error) {
	if v == nil {
		return "[]", nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// UpsertIssues stores issues under repoID, one statement per issue in one
// transaction. It keeps each stored issue's ID and thread_synced_at.
func (r *GitHubIssueSyncRepository) UpsertIssues(ctx context.Context, repoID uuid.UUID, issues []model.GitHubIssue) error {
	if len(issues) == 0 {
		return nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning issue upsert: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, is := range issues {
		labels, err := jsonArg(is.Labels)
		if err != nil {
			return fmt.Errorf("encoding labels of issue %d: %w", is.Number, err)
		}
		assignees, err := jsonArg(is.Assignees)
		if err != nil {
			return fmt.Errorf("encoding assignees of issue %d: %w", is.Number, err)
		}
		if _, err := tx.ExecContext(ctx, upsertIssueQuery, repoID, is.GitHubID, is.Number, is.Title, is.Body,
			is.State, is.StateReason, is.Author.Login, is.Author.AvatarURL, labels, assignees, is.MilestoneTitle,
			is.CommentCount, is.HTMLURL, is.GitHubCreatedAt.UTC(), is.GitHubUpdatedAt.UTC(), timeArgUTC(is.ClosedAt)); err != nil {
			return fmt.Errorf("upserting issue %d: %w", is.Number, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing issue upsert: %w", err)
	}
	return nil
}

// UpsertComments stores comments under their issues, one statement per comment
// in one transaction. It skips a comment whose IssueNumber has no issue row
// and returns how many it stored.
func (r *GitHubIssueSyncRepository) UpsertComments(ctx context.Context, repoID uuid.UUID, comments []model.GitHubIssueComment) (int, error) {
	if len(comments) == 0 {
		return 0, nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("beginning comment upsert: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	stored, err := execComments(ctx, tx, repoID, comments, func(c model.GitHubIssueComment) int { return c.IssueNumber })
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("committing comment upsert: %w", err)
	}
	return stored, nil
}

// execComments runs upsertCommentQuery for each comment on tx, taking the
// issue number from number, and counts the rows it stored.
func execComments(ctx context.Context, tx *sql.Tx, repoID uuid.UUID, comments []model.GitHubIssueComment, number func(model.GitHubIssueComment) int) (int, error) {
	stored := 0
	for _, c := range comments {
		res, err := tx.ExecContext(ctx, upsertCommentQuery, repoID, number(c), c.GitHubID,
			c.Author.Login, c.Author.AvatarURL, c.Body, c.HTMLURL, c.GitHubCreatedAt.UTC(), c.GitHubUpdatedAt.UTC())
		if err != nil {
			return 0, fmt.Errorf("upserting comment %d: %w", c.GitHubID, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, fmt.Errorf("checking rows affected: %w", err)
		}
		stored += int(n)
	}
	return stored, nil
}

// ListDriftedIssues returns up to limit issues, with GitHub's comment count,
// whose stored thread differs in size from that count, most recently updated
// first, skipping an issue whose thread was fetched whole since it last
// changed.
func (r *GitHubIssueSyncRepository) ListDriftedIssues(ctx context.Context, repoID uuid.UUID, limit int) ([]model.GitHubIssueDrift, error) {
	rows, err := r.db.QueryContext(ctx, listDriftedIssuesQuery, repoID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing drifted issues: %w", err)
	}
	defer rows.Close()
	var drifted []model.GitHubIssueDrift
	for rows.Next() {
		var d model.GitHubIssueDrift
		if err := rows.Scan(&d.Number, &d.CommentCount); err != nil {
			return nil, fmt.Errorf("scanning drifted issue: %w", err)
		}
		drifted = append(drifted, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing drifted issues: %w", err)
	}
	return drifted, nil
}

// ReplaceThread makes the stored comments of issue number match comments and
// marks the thread as fetched at the issue's current version, in one
// transaction: it deletes the stored comments missing from comments and
// upserts the rest, so a comment that is still there keeps its ID. It returns
// model.ErrNotFound when the issue is not stored.
func (r *GitHubIssueSyncRepository) ReplaceThread(ctx context.Context, repoID uuid.UUID, number int, comments []model.GitHubIssueComment) error {
	ids := make([]int64, len(comments))
	for i, c := range comments {
		ids[i] = c.GitHubID
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning thread replace: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, replaceThreadDeleteQuery, repoID, number, pq.Array(ids)); err != nil {
		return fmt.Errorf("deleting comments gone from the thread: %w", err)
	}
	if _, err := execComments(ctx, tx, repoID, comments, func(model.GitHubIssueComment) int { return number }); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, replaceThreadMarkQuery, repoID, number)
	if err != nil {
		return fmt.Errorf("marking thread fetched: %w", err)
	}
	if err := requireRowAffected(res); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing thread replace: %w", err)
	}
	return nil
}

// MarkThreadSynced marks an issue's thread as checked at the issue's current
// version and keeps its stored comments, so ListDriftedIssues skips the issue
// until it changes. It is for a thread GitHub no longer has. An issue that is
// not stored is not an error.
func (r *GitHubIssueSyncRepository) MarkThreadSynced(ctx context.Context, repoID uuid.UUID, number int) error {
	if _, err := r.db.ExecContext(ctx, issueMarkThreadSyncedQuery, repoID, number); err != nil {
		return fmt.Errorf("marking thread of issue %d checked: %w", number, err)
	}
	return nil
}

// PruneDeleted removes the copy of every soft-deleted repository with a free
// lease and returns how many issues it removed.
func (r *GitHubIssueSyncRepository) PruneDeleted(ctx context.Context) (int64, error) {
	var n int64
	if err := r.db.QueryRowContext(ctx, issuePruneQuery).Scan(&n); err != nil {
		return 0, fmt.Errorf("pruning deleted repositories' issues: %w", err)
	}
	return n, nil
}

// States returns the issue sync state of each existing repository in repoIDs.
func (r *GitHubIssueSyncRepository) States(ctx context.Context, repoIDs []uuid.UUID) (map[uuid.UUID]model.IssueSyncState, error) {
	out := make(map[uuid.UUID]model.IssueSyncState, len(repoIDs))
	if len(repoIDs) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, issueSyncStatesQuery, pq.Array(repoIDs))
	if err != nil {
		return nil, fmt.Errorf("listing issue sync states: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var row model.IssueSyncRow
		var errorKey sql.NullString
		var lastSynced, lastAttempt, requested sql.NullTime
		var st model.IssueSyncState
		if err := rows.Scan(&id, &row.HasRow, &row.LeaseActive, &row.RowStatus, &errorKey,
			&lastSynced, &lastAttempt, &requested, &st.CaughtUp); err != nil {
			return nil, fmt.Errorf("scanning issue sync state: %w", err)
		}
		row.LastAttemptAt = nullTimeUTC(lastAttempt)
		row.SyncRequestedAt = nullTimeUTC(requested)
		st.Status = model.DeriveIssueSyncStatus(row)
		st.ErrorKey = sourceRepoNullString(errorKey)
		st.LastSyncedAt = nullTimeUTC(lastSynced)
		out[id] = st
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing issue sync states: %w", err)
	}
	return out, nil
}

// RequestSync marks the wanted GitHub repositories in repoIDs for the next
// run, skipping one whose last attempt is newer than minAge, and returns how
// many it marked.
func (r *GitHubIssueSyncRepository) RequestSync(ctx context.Context, repoIDs []uuid.UUID, minAge time.Duration) (int64, error) {
	if len(repoIDs) == 0 {
		return 0, nil
	}
	res, err := r.db.ExecContext(ctx, issueRequestSyncQuery, pq.Array(repoIDs), minAge.Seconds())
	if err != nil {
		return 0, fmt.Errorf("requesting issue sync: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("checking rows affected: %w", err)
	}
	return n, nil
}
