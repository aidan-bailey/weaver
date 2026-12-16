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

// ciClaimDueQuery leases the wanted GitHub repository whose CI sync is most
// overdue, in one statement shaped like issueClaimDueQuery: the ON CONFLICT ...
// WHERE re-checks the lease, so two workers racing for the same row cannot both
// win, and FOR NO KEY UPDATE OF sr SKIP LOCKED makes the second worker take the
// next due repository instead of the one the first is claiming (sr, because the
// outer join's side cannot be locked). NO KEY UPDATE, not UPDATE, so the claim
// does not conflict with the key-share lock that an insert of a child row (a
// run, an issue, a link) takes on the repository. A repository is due when it
// has no sync row, was never attempted, had a sync requested since its last
// attempt, last synced with a credential and has not caught up (a failing
// repository waits out its interval), last synced with a credential, is active
// and was last attempted before the active cutoff, or was last attempted before
// the cutoff for its kind (the anonymous one when it last synced anonymously).
// A row that last synced anonymously is a candidate only when the caller allows
// it. $1 = stale-before time, $2 = stale-before time while active, $3 =
// stale-before time for an anonymous row, $4 = allowAnonymous, $5 = lease
// token, $6 = lease length in seconds. The CASE result is cast because
// Postgres types two bare parameters in a CASE as text. A new row takes the
// table defaults; a conflicting row keeps its progress.
const ciClaimDueQuery = `WITH candidate AS (
	SELECT sr.id FROM source_repositories sr
	LEFT JOIN github_ci_syncs s ON s.source_repository_id = sr.id
	WHERE ` + mirrorWantedSQL + `
	  AND sr.provider = 'github'
	  AND (s.lease_until IS NULL OR s.lease_until < now())
	  AND ($4::bool OR NOT COALESCE(s.anonymous, false))
	  AND (s.source_repository_id IS NULL OR s.last_attempt_at IS NULL
	       OR s.sync_requested_at > s.last_attempt_at
	       OR (NOT s.anonymous AND NOT s.caught_up AND s.status <> 'error')
	       OR (NOT s.anonymous AND s.active AND s.last_attempt_at < $2::timestamptz)
	       OR s.last_attempt_at < CASE WHEN s.anonymous THEN $3::timestamptz ELSE $1::timestamptz END)
	ORDER BY (s.sync_requested_at IS NOT NULL AND (s.last_attempt_at IS NULL OR s.sync_requested_at > s.last_attempt_at)) DESC, s.last_attempt_at NULLS FIRST
	LIMIT 1
	FOR NO KEY UPDATE OF sr SKIP LOCKED
), claimed AS (
	INSERT INTO github_ci_syncs (source_repository_id, lease_token, lease_until, last_attempt_at)
	SELECT id, $5, now() + make_interval(secs => $6), now() FROM candidate
	ON CONFLICT (source_repository_id) DO UPDATE
	SET lease_token = EXCLUDED.lease_token, lease_until = EXCLUDED.lease_until,
	    last_attempt_at = now(), updated_at = now()
	WHERE github_ci_syncs.lease_until IS NULL OR github_ci_syncs.lease_until < now()
	RETURNING source_repository_id, lease_token, runs_etag, list_floor_at, active_workflow_ids,
	          workflows_read_at, seeded_branch, caught_up, active, anonymous
)
SELECT ` + sourceRepoColumns + `, claimed.lease_token, claimed.runs_etag, claimed.list_floor_at,
	claimed.active_workflow_ids, claimed.workflows_read_at, claimed.seeded_branch, claimed.caught_up,
	claimed.active, claimed.anonymous
FROM claimed JOIN source_repositories sr ON sr.id = claimed.source_repository_id AND sr.deleted_at IS NULL`

// ciUpsertRunQuery writes one run by (repository, run ID). $1..$21 are the
// columns in the order below. The inserted jobs_wanted is true for a run whose
// status is not completed, or whose conclusion is failure, timed_out or
// startup_failure: it must equal model.CIState(status, conclusion) being
// CIStateRunning or CIStateFailed. The COALESCE keeps a completed run with no
// conclusion (NULL IN (...) is NULL) false instead of failing the NOT NULL
// column. An update sets jobs_wanted to its stored value OR that same
// expression on the new values (EXCLUDED.jobs_wanted), so it is never cleared:
// returning a completed run to an unfinished status sets it, and a re-run that
// only raises run_attempt on a successful run leaves it as it was. jobs_final
// survives only a poll that leaves the run completed in the same attempt, so a
// re-run or a return to an unfinished status clears it. The WHERE writes
// nothing when no stored column differs, so RowsAffected counts inserted or
// changed runs only. $11 and $12 are cast because the jobs_wanted expression
// reuses them.
const ciUpsertRunQuery = `INSERT INTO github_ci_runs (id, source_repository_id, run_id, workflow_id, name, title, path,
	run_number, run_attempt, event, status, conclusion, head_branch, head_sha, actor_login, actor_avatar_url,
	html_url, github_created_at, github_updated_at, run_started_at, from_fork, jobs_wanted)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::text, $12::text, $13, $14, $15, $16, $17, $18, $19, $20, $21,
	$11::text <> 'completed' OR COALESCE($12::text IN ('failure', 'timed_out', 'startup_failure'), false))
ON CONFLICT (source_repository_id, run_id) DO UPDATE
SET workflow_id = EXCLUDED.workflow_id, name = EXCLUDED.name, title = EXCLUDED.title, path = EXCLUDED.path,
    run_number = EXCLUDED.run_number, run_attempt = EXCLUDED.run_attempt, event = EXCLUDED.event,
    status = EXCLUDED.status, conclusion = EXCLUDED.conclusion, head_branch = EXCLUDED.head_branch,
    head_sha = EXCLUDED.head_sha, actor_login = EXCLUDED.actor_login, actor_avatar_url = EXCLUDED.actor_avatar_url,
    html_url = EXCLUDED.html_url, github_created_at = EXCLUDED.github_created_at,
    github_updated_at = EXCLUDED.github_updated_at, run_started_at = EXCLUDED.run_started_at,
    from_fork = EXCLUDED.from_fork,
    jobs_wanted = github_ci_runs.jobs_wanted OR EXCLUDED.jobs_wanted,
    jobs_final = github_ci_runs.jobs_final AND EXCLUDED.status = 'completed'
                 AND github_ci_runs.run_attempt = EXCLUDED.run_attempt,
    updated_at = now()
WHERE (github_ci_runs.workflow_id, github_ci_runs.name, github_ci_runs.title, github_ci_runs.path,
       github_ci_runs.run_number, github_ci_runs.run_attempt, github_ci_runs.event, github_ci_runs.status,
       github_ci_runs.conclusion, github_ci_runs.head_branch, github_ci_runs.head_sha,
       github_ci_runs.actor_login, github_ci_runs.actor_avatar_url, github_ci_runs.html_url,
       github_ci_runs.github_created_at, github_ci_runs.github_updated_at, github_ci_runs.run_started_at,
       github_ci_runs.from_fork)
  IS DISTINCT FROM
      (EXCLUDED.workflow_id, EXCLUDED.name, EXCLUDED.title, EXCLUDED.path,
       EXCLUDED.run_number, EXCLUDED.run_attempt, EXCLUDED.event, EXCLUDED.status,
       EXCLUDED.conclusion, EXCLUDED.head_branch, EXCLUDED.head_sha,
       EXCLUDED.actor_login, EXCLUDED.actor_avatar_url, EXCLUDED.html_url,
       EXCLUDED.github_created_at, EXCLUDED.github_updated_at, EXCLUDED.run_started_at,
       EXCLUDED.from_fork)`

// ciDeleteRunQuery removes one run; its jobs cascade. $1 = repository ID,
// $2 = GitHub run ID.
const ciDeleteRunQuery = `DELETE FROM github_ci_runs WHERE source_repository_id = $1 AND run_id = $2`

// ciUnfinishedBelowFloorQuery lists runs that are not completed, were
// created before the list page's floor and were never read alone or last
// read alone before $4, least recently read alone first, so a run stuck for
// days costs a request at most once per interval. $1 = repository ID,
// $2 = floor, $3 = limit, $4 = checked-before cutoff.
const ciUnfinishedBelowFloorQuery = `SELECT run_id FROM github_ci_runs
	WHERE source_repository_id = $1 AND status <> 'completed' AND github_created_at < $2
	  AND (checked_at IS NULL OR checked_at < $4::timestamptz)
	ORDER BY checked_at NULLS FIRST, github_created_at, id
	LIMIT $3`

const ciMarkCheckedQuery = `UPDATE github_ci_runs SET checked_at = now()
	WHERE source_repository_id = $1 AND run_id = $2`

// ciJobsTargetsQuery lists the runs whose jobs are to be read, wanted and not
// final, in two parts: up to $2 unfinished runs, the least recently read first
// (never read first, then by jobs_read_at; reading an unfinished run is
// polling, so a long queue is read in turns), then up to $3 finished runs with
// the failed first (a completed status with a failure, timed_out or
// startup_failure conclusion: model.CIState == CIStateFailed; the COALESCE
// keeps a completed run with no conclusion among the others instead of
// sorting it by NULL), newest first within each. part and n order the union,
// which SQL leaves unordered. $1 = repository ID.
const ciJobsTargetsQuery = `SELECT run_id, etag, finished FROM (
	(SELECT 0 AS part, row_number() OVER (ORDER BY jobs_read_at NULLS FIRST, id) AS n,
	        run_id, COALESCE(jobs_etag, '') AS etag, false AS finished
	 FROM github_ci_runs
	 WHERE source_repository_id = $1 AND jobs_wanted AND NOT jobs_final AND status <> 'completed'
	 ORDER BY n LIMIT $2)
	UNION ALL
	(SELECT 1, row_number() OVER (ORDER BY NOT COALESCE(conclusion IN ('failure', 'timed_out', 'startup_failure'), false),
	                                       github_created_at DESC, id DESC) AS n,
	        run_id, COALESCE(jobs_etag, ''), true
	 FROM github_ci_runs
	 WHERE source_repository_id = $1 AND jobs_wanted AND NOT jobs_final AND status = 'completed'
	 ORDER BY n LIMIT $3)
) targets ORDER BY part, n`

// ciMarkJobsReadQuery stamps a read of a run's jobs and sets jobs_final
// ($4); an empty ETag ($3) is stored as NULL. It runs first in ReplaceJobs,
// so the run row is locked for the rest of the transaction, and returns no row
// when the run is not stored. $1 = repository ID, $2 = GitHub run ID.
const ciMarkJobsReadQuery = `UPDATE github_ci_runs
	SET jobs_etag = NULLIF($3, ''), jobs_read_at = now(), jobs_final = $4
	WHERE source_repository_id = $1 AND run_id = $2`

// ciStampJobsReadQuery stamps a partial read of a run's jobs and clears its
// ETag, keeping jobs_final. A saved ETag covers a one-page read, and a run read
// in part has more pages than that, so a 304 on page 1 must not stand for
// pages no read covered. $1 = repository ID, $2 = GitHub run ID.
const ciStampJobsReadQuery = `UPDATE github_ci_runs SET jobs_read_at = now(), jobs_etag = NULL
	WHERE source_repository_id = $1 AND run_id = $2`

// ciTouchJobsQuery stamps a 304 (the jobs are as stored) and sets jobs_final
// ($3), keeping the ETag. $1 = repository ID, $2 = GitHub run ID.
const ciTouchJobsQuery = `UPDATE github_ci_runs SET jobs_read_at = now(), jobs_final = $3
	WHERE source_repository_id = $1 AND run_id = $2`

// ciDeleteGoneJobsQuery deletes the run's jobs that GitHub no longer lists
// ($3, the job IDs it lists now). $1 = repository ID, $2 = GitHub run ID.
const ciDeleteGoneJobsQuery = `DELETE FROM github_ci_jobs j USING github_ci_runs r
	WHERE r.source_repository_id = $1 AND r.run_id = $2 AND j.ci_run_id = r.id
	  AND NOT (j.job_id = ANY($3))`

// ciUpsertJobQuery writes one job under the run $3 of repository $2 by
// (repository, job ID); a run that is not stored inserts nothing. $1 = new job
// ID; $4.. follow the column order below. A new job starts log_state pending
// when its conclusion is failure or timed_out (model.CILogWanted), else none. A
// job that stays keeps its log_state, excerpt, truncated flag and attempts,
// except that a job still none whose conclusion has become one that wants a log
// turns pending. The WHERE writes nothing when nothing differs, so RowsAffected
// counts inserted or changed jobs only.
const ciUpsertJobQuery = `INSERT INTO github_ci_jobs (id, source_repository_id, ci_run_id, job_id, run_attempt, name,
	status, conclusion, started_at, completed_at, html_url, steps, log_state)
SELECT $1::uuid, $2::uuid, r.id, $4::bigint, $5::int, $6::text, $7::text, $8::text, $9::timestamptz,
	$10::timestamptz, NULLIF($11::text, ''), $12::jsonb,
	CASE WHEN $8::text IN ('failure', 'timed_out') THEN 'pending' ELSE 'none' END
FROM github_ci_runs r WHERE r.source_repository_id = $2::uuid AND r.run_id = $3::bigint
ON CONFLICT (source_repository_id, job_id) DO UPDATE
SET ci_run_id = EXCLUDED.ci_run_id, run_attempt = EXCLUDED.run_attempt, name = EXCLUDED.name,
    status = EXCLUDED.status, conclusion = EXCLUDED.conclusion, started_at = EXCLUDED.started_at,
    completed_at = EXCLUDED.completed_at, html_url = EXCLUDED.html_url, steps = EXCLUDED.steps,
    log_state = CASE WHEN github_ci_jobs.log_state = 'none' AND EXCLUDED.log_state = 'pending'
                     THEN 'pending' ELSE github_ci_jobs.log_state END,
    updated_at = now()
WHERE (github_ci_jobs.ci_run_id, github_ci_jobs.run_attempt, github_ci_jobs.name, github_ci_jobs.status,
       github_ci_jobs.conclusion, github_ci_jobs.started_at, github_ci_jobs.completed_at,
       github_ci_jobs.html_url, github_ci_jobs.steps)
  IS DISTINCT FROM
      (EXCLUDED.ci_run_id, EXCLUDED.run_attempt, EXCLUDED.name, EXCLUDED.status,
       EXCLUDED.conclusion, EXCLUDED.started_at, EXCLUDED.completed_at,
       EXCLUDED.html_url, EXCLUDED.steps)
   OR (github_ci_jobs.log_state = 'none' AND EXCLUDED.log_state = 'pending')`

// ciSetLogStateQuery moves every job of repository $1 from log state $2 to $3
// and touches no other state.
const ciSetLogStateQuery = `UPDATE github_ci_jobs SET log_state = $3, updated_at = now()
	WHERE source_repository_id = $1 AND log_state = $2`

// ciLogTargetsQuery lists the jobs whose log is pending, newest job first.
// $1 = repository ID, $2 = limit.
const ciLogTargetsQuery = `SELECT job_id, steps, log_attempts FROM github_ci_jobs
	WHERE source_repository_id = $1 AND log_state = 'pending'
	ORDER BY COALESCE(completed_at, started_at) DESC NULLS LAST, id DESC
	LIMIT $2`

const ciSaveLogQuery = `UPDATE github_ci_jobs SET log_state = $3, log_excerpt = $4, log_truncated = $5, updated_at = now()
	WHERE source_repository_id = $1 AND job_id = $2`

const ciNoteLogAttemptQuery = `UPDATE github_ci_jobs SET log_attempts = log_attempts + 1, updated_at = now()
	WHERE source_repository_id = $1 AND job_id = $2
	RETURNING log_attempts`

// ciBacklogQuery answers what repository $1 still owes: a finished, wanted
// run whose jobs were not read whole; a job whose log is pending; an
// unfinished run GitHub created or updated after $2 (the repository is active).
const ciBacklogQuery = `SELECT
	EXISTS (SELECT 1 FROM github_ci_runs WHERE source_repository_id = $1
	        AND status = 'completed' AND jobs_wanted AND NOT jobs_final),
	EXISTS (SELECT 1 FROM github_ci_jobs WHERE source_repository_id = $1 AND log_state = 'pending'),
	EXISTS (SELECT 1 FROM github_ci_runs WHERE source_repository_id = $1
	        AND status <> 'completed' AND (github_updated_at > $2::timestamptz OR github_created_at > $2::timestamptz))`

// ciRecordResultQuery stores a sync outcome and its progress, and releases the
// lease, only while the caller holds it ($2). A nil workflow list ($7) is
// stored as NULL, an empty one as {}; $13 is when the workflows were last read. last_synced_at moves only for status ok
// ($3) and changed_at only when the sync changed something ($12). An empty
// ETag is stored as NULL.
const ciRecordResultQuery = `UPDATE github_ci_syncs
	SET status = $3::text, error_key = $4, runs_etag = NULLIF($5, ''), list_floor_at = $6,
	    active_workflow_ids = $7::bigint[], workflows_read_at = $13::timestamptz, seeded_branch = $8, caught_up = $9, active = $10,
	    anonymous = $11,
	    last_synced_at = CASE WHEN $3::text = 'ok' THEN now() ELSE last_synced_at END,
	    changed_at = CASE WHEN $12::bool THEN now() ELSE changed_at END,
	    lease_token = NULL, lease_until = NULL, updated_at = now()
	WHERE source_repository_id = $1 AND lease_token = $2`

// ciPruneQuery deletes runs GitHub last updated before $1, and the runs and
// sync row of every soft-deleted repository whose sync row holds no live lease,
// in one statement; jobs cascade from runs. A repository that is merely
// unassigned keeps its copy. It returns the number of runs removed. One DELETE
// carries both conditions, so a run matching both is removed (and counted) once.
//
// The age condition scans github_ci_runs: no index covers github_updated_at,
// by choice. Every update of a run rewrites github_updated_at, so an index on
// it would end heap-only-tuple updates for the table's hottest write, and the
// OR with the deleted repositories' runs would still need a second index path
// beside it (a bitmap OR of the two). The prune runs at most every 10 minutes
// per worker, so a scan costs less than the slower writes an index would bring.
const ciPruneQuery = `WITH gone AS (
	SELECT sr.id FROM source_repositories sr
	LEFT JOIN github_ci_syncs s ON s.source_repository_id = sr.id
	WHERE sr.deleted_at IS NOT NULL
	  AND (s.lease_until IS NULL OR s.lease_until < now())
), pruned_runs AS (
	DELETE FROM github_ci_runs
	WHERE github_updated_at < $1::timestamptz OR source_repository_id IN (SELECT id FROM gone)
	RETURNING 1
), pruned_syncs AS (
	DELETE FROM github_ci_syncs WHERE source_repository_id IN (SELECT id FROM gone) RETURNING 1
)
SELECT (SELECT count(*) FROM pruned_runs)`

const ciSyncStatesQuery = `SELECT sr.id, s.source_repository_id IS NOT NULL,
	COALESCE(s.lease_until > now(), false), COALESCE(s.status, ''), s.error_key,
	s.last_synced_at, s.last_attempt_at, s.sync_requested_at, s.changed_at,
	COALESCE(s.caught_up, false), COALESCE(s.anonymous, false), COALESCE(s.active, false)
	FROM source_repositories sr LEFT JOIN github_ci_syncs s ON s.source_repository_id = sr.id
	WHERE sr.id = ANY($1) AND sr.deleted_at IS NULL`

// ciRequestSyncQuery marks the wanted GitHub repositories in $1 for the next
// run, unless one was attempted within $2 seconds.
const ciRequestSyncQuery = `INSERT INTO github_ci_syncs (source_repository_id, sync_requested_at)
	SELECT sr.id, now() FROM source_repositories sr
	WHERE ` + mirrorWantedSQL + ` AND sr.provider = 'github' AND sr.id = ANY($1)
	ON CONFLICT (source_repository_id) DO UPDATE SET sync_requested_at = now(), updated_at = now()
	WHERE github_ci_syncs.last_attempt_at IS NULL
	   OR github_ci_syncs.last_attempt_at < now() - make_interval(secs => $2)`

// GitHubCISyncRepository persists the GitHub Actions copy and its sync state
// (github_ci_runs, github_ci_jobs, github_ci_syncs).
type GitHubCISyncRepository struct {
	db *sql.DB
}

// NewGitHubCISyncRepository creates a GitHubCISyncRepository.
func NewGitHubCISyncRepository(db *sql.DB) *GitHubCISyncRepository {
	return &GitHubCISyncRepository{db: db}
}

// ClaimDue leases the most overdue wanted GitHub repository, or returns
// (nil, nil) when nothing is due or another worker won the race. staleBefore
// is the cutoff for a repository that last synced with a credential,
// activeStaleBefore the later one for such a repository that has an active
// run, anonStaleBefore the earlier one for a repository that last synced
// anonymously, which is a candidate only when allowAnonymous is true.
func (r *GitHubCISyncRepository) ClaimDue(ctx context.Context, staleBefore, activeStaleBefore, anonStaleBefore time.Time, allowAnonymous bool, lease time.Duration) (*model.CISyncClaim, error) {
	var claim model.CISyncClaim
	var floor, workflowsRead sql.NullTime
	var etag, branch sql.NullString
	var workflows pq.Int64Array
	row := r.db.QueryRowContext(ctx, ciClaimDueQuery, staleBefore.UTC(), activeStaleBefore.UTC(), anonStaleBefore.UTC(),
		allowAnonymous, uuid.New(), lease.Seconds())
	if err := scanSourceRepo(row, &claim.Repo, &claim.Token, &etag, &floor, &workflows, &workflowsRead, &branch,
		&claim.Progress.CaughtUp, &claim.Progress.Active, &claim.Progress.Anonymous); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("claiming due CI sync: %w", err)
	}
	claim.Progress.RunsETag = etag.String
	claim.Progress.ListFloorAt = nullTimeUTC(floor)
	claim.Progress.ActiveWorkflowIDs = []int64(workflows)
	claim.Progress.WorkflowsReadAt = nullTimeUTC(workflowsRead)
	claim.Progress.SeededBranch = sourceRepoNullString(branch)
	return &claim, nil
}

// UpsertRuns stores runs under repoID, one statement per run in one
// transaction, and returns how many were inserted or changed: a poll that
// changes nothing writes nothing. An existing run keeps its ID.
func (r *GitHubCISyncRepository) UpsertRuns(ctx context.Context, repoID uuid.UUID, runs []model.GitHubCIRun) (int, error) {
	if len(runs) == 0 {
		return 0, nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("beginning CI run upsert: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	changed := 0
	for _, run := range runs {
		id, err := uuid.NewV7()
		if err != nil {
			return 0, fmt.Errorf("generating CI run ID: %w", err)
		}
		res, err := tx.ExecContext(ctx, ciUpsertRunQuery, id, repoID, run.RunID, run.WorkflowID, run.Name, run.Title,
			run.Path, run.RunNumber, run.RunAttempt, run.Event, run.Status, run.Conclusion, run.HeadBranch, run.HeadSHA,
			run.ActorLogin, run.ActorAvatarURL, run.HTMLURL, run.GitHubCreatedAt.UTC(), run.GitHubUpdatedAt.UTC(),
			timeArgUTC(run.RunStartedAt), run.FromFork)
		if err != nil {
			return 0, fmt.Errorf("upserting CI run %d: %w", run.RunID, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, fmt.Errorf("checking rows affected: %w", err)
		}
		changed += int(n)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("committing CI run upsert: %w", err)
	}
	return changed, nil
}

// DeleteRun removes a stored run and its jobs. A run that is not stored is
// not an error.
func (r *GitHubCISyncRepository) DeleteRun(ctx context.Context, repoID uuid.UUID, runID int64) error {
	if _, err := r.db.ExecContext(ctx, ciDeleteRunQuery, repoID, runID); err != nil {
		return fmt.Errorf("deleting CI run %d: %w", runID, err)
	}
	return nil
}

// ListUnfinishedBelowFloor returns the GitHub IDs of up to limit stored runs
// that are not completed, were created before floor and were not read alone
// since checkedBefore, least recently read alone first. It marks nothing:
// MarkChecked does.
func (r *GitHubCISyncRepository) ListUnfinishedBelowFloor(ctx context.Context, repoID uuid.UUID, floor, checkedBefore time.Time, limit int) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, ciUnfinishedBelowFloorQuery, repoID, floor.UTC(), limit, checkedBefore.UTC())
	if err != nil {
		return nil, fmt.Errorf("listing unfinished CI runs below the floor: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning CI run ID: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing unfinished CI runs below the floor: %w", err)
	}
	return ids, nil
}

// MarkChecked records that a run was read alone just now.
func (r *GitHubCISyncRepository) MarkChecked(ctx context.Context, repoID uuid.UUID, runID int64) error {
	if _, err := r.db.ExecContext(ctx, ciMarkCheckedQuery, repoID, runID); err != nil {
		return fmt.Errorf("marking CI run %d checked: %w", runID, err)
	}
	return nil
}

// ListJobsTargets returns the runs whose jobs are to be read, wanted and not
// final: up to unfinishedLimit unfinished runs, the least recently read first,
// then up to finishedLimit finished runs, the failed first, newest first
// within each.
func (r *GitHubCISyncRepository) ListJobsTargets(ctx context.Context, repoID uuid.UUID, unfinishedLimit, finishedLimit int) ([]model.CIJobsTarget, error) {
	rows, err := r.db.QueryContext(ctx, ciJobsTargetsQuery, repoID, unfinishedLimit, finishedLimit)
	if err != nil {
		return nil, fmt.Errorf("listing CI jobs targets: %w", err)
	}
	defer rows.Close()
	var targets []model.CIJobsTarget
	for rows.Next() {
		var t model.CIJobsTarget
		if err := rows.Scan(&t.RunID, &t.ETag, &t.Finished); err != nil {
			return nil, fmt.Errorf("scanning CI jobs target: %w", err)
		}
		targets = append(targets, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing CI jobs targets: %w", err)
	}
	return targets, nil
}

// upsertJobs runs ciUpsertJobQuery for each job on tx and reports whether any
// job was inserted or changed.
func upsertJobs(ctx context.Context, tx *sql.Tx, repoID uuid.UUID, runID int64, jobs []model.GitHubCIJob) (bool, error) {
	changed := false
	for _, j := range jobs {
		id, err := uuid.NewV7()
		if err != nil {
			return false, fmt.Errorf("generating CI job ID: %w", err)
		}
		steps, err := jsonArg(j.Steps)
		if err != nil {
			return false, fmt.Errorf("encoding steps of CI job %d: %w", j.JobID, err)
		}
		res, err := tx.ExecContext(ctx, ciUpsertJobQuery, id, repoID, runID, j.JobID, j.RunAttempt, j.Name, j.Status,
			j.Conclusion, timeArgUTC(j.StartedAt), timeArgUTC(j.CompletedAt), j.HTMLURL, steps)
		if err != nil {
			return false, fmt.Errorf("upserting CI job %d: %w", j.JobID, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return false, fmt.Errorf("checking rows affected: %w", err)
		}
		if n > 0 {
			changed = true
		}
	}
	return changed, nil
}

// ReplaceJobs makes the stored jobs of a run match jobs, a whole read of them,
// in one transaction: jobs GitHub no longer lists are deleted and the rest
// upserted by job ID, keeping a stored job's log. It saves etag (an empty one
// as none), stamps jobs_read_at and sets jobs_final to final. It reports
// whether any job was deleted, inserted or changed, and returns
// model.ErrNotFound when the run is not stored.
func (r *GitHubCISyncRepository) ReplaceJobs(ctx context.Context, repoID uuid.UUID, runID int64, jobs []model.GitHubCIJob, etag string, final bool) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("beginning CI jobs replace: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, ciMarkJobsReadQuery, repoID, runID, etag, final)
	if err != nil {
		return false, fmt.Errorf("marking CI jobs read: %w", err)
	}
	if err := requireRowAffected(res); err != nil {
		return false, err
	}
	ids := make([]int64, len(jobs))
	for i, j := range jobs {
		ids[i] = j.JobID
	}
	res, err = tx.ExecContext(ctx, ciDeleteGoneJobsQuery, repoID, runID, pq.Array(ids))
	if err != nil {
		return false, fmt.Errorf("deleting CI jobs gone from the run: %w", err)
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("checking rows affected: %w", err)
	}
	changed, err := upsertJobs(ctx, tx, repoID, runID, jobs)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("committing CI jobs replace: %w", err)
	}
	return changed || deleted > 0, nil
}

// UpsertJobs stores jobs of a run from a partial read: it deletes nothing and
// leaves jobs_final, but stamps jobs_read_at, so an unfinished run read in part
// moves back in the rotation of unfinished runs' reads, and clears the ETag, so
// the next read asks for every page. A run that is not stored stores nothing.
func (r *GitHubCISyncRepository) UpsertJobs(ctx context.Context, repoID uuid.UUID, runID int64, jobs []model.GitHubCIJob) error {
	if len(jobs) == 0 {
		return nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning CI jobs upsert: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := upsertJobs(ctx, tx, repoID, runID, jobs); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, ciStampJobsReadQuery, repoID, runID); err != nil {
		return fmt.Errorf("stamping CI jobs read: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing CI jobs upsert: %w", err)
	}
	return nil
}

// TouchJobs records a 304 on a run's jobs: they are as stored, so it stamps
// jobs_read_at and sets jobs_final to final. It returns model.ErrNotFound when
// the run is not stored.
func (r *GitHubCISyncRepository) TouchJobs(ctx context.Context, repoID uuid.UUID, runID int64, final bool) error {
	res, err := r.db.ExecContext(ctx, ciTouchJobsQuery, repoID, runID, final)
	if err != nil {
		return fmt.Errorf("touching CI jobs: %w", err)
	}
	return requireRowAffected(res)
}

// ResetLogsForCredential sets every needs_credential log of the repository
// back to pending.
func (r *GitHubCISyncRepository) ResetLogsForCredential(ctx context.Context, repoID uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx, ciSetLogStateQuery, repoID, model.CILogNeedsCredential, model.CILogPending); err != nil {
		return fmt.Errorf("resetting CI logs for a credential: %w", err)
	}
	return nil
}

// MarkLogsNeedCredential sets every pending log of the repository to
// needs_credential.
func (r *GitHubCISyncRepository) MarkLogsNeedCredential(ctx context.Context, repoID uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx, ciSetLogStateQuery, repoID, model.CILogPending, model.CILogNeedsCredential); err != nil {
		return fmt.Errorf("marking CI logs as needing a credential: %w", err)
	}
	return nil
}

// ListLogTargets returns up to limit jobs whose log is pending, newest job
// first, with their stored steps.
func (r *GitHubCISyncRepository) ListLogTargets(ctx context.Context, repoID uuid.UUID, limit int) ([]model.CILogTarget, error) {
	rows, err := r.db.QueryContext(ctx, ciLogTargetsQuery, repoID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing CI log targets: %w", err)
	}
	defer rows.Close()
	var targets []model.CILogTarget
	for rows.Next() {
		var t model.CILogTarget
		var steps []byte
		if err := rows.Scan(&t.JobID, &steps, &t.Attempts); err != nil {
			return nil, fmt.Errorf("scanning CI log target: %w", err)
		}
		if err := json.Unmarshal(steps, &t.Steps); err != nil {
			return nil, fmt.Errorf("decoding steps of CI job %d: %w", t.JobID, err)
		}
		targets = append(targets, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing CI log targets: %w", err)
	}
	return targets, nil
}

// SaveLog stores a job's log outcome: its state, excerpt (nil for none) and
// whether the excerpt is cut. It returns model.ErrNotFound when the job is
// not stored.
func (r *GitHubCISyncRepository) SaveLog(ctx context.Context, repoID uuid.UUID, jobID int64, state string, excerpt *string, truncated bool) error {
	res, err := r.db.ExecContext(ctx, ciSaveLogQuery, repoID, jobID, state, excerpt, truncated)
	if err != nil {
		return fmt.Errorf("saving CI job log: %w", err)
	}
	return requireRowAffected(res)
}

// NoteLogAttempt counts one download attempt of a job's log and returns the
// count. It returns model.ErrNotFound when the job is not stored.
func (r *GitHubCISyncRepository) NoteLogAttempt(ctx context.Context, repoID uuid.UUID, jobID int64) (int, error) {
	var attempts int
	if err := r.db.QueryRowContext(ctx, ciNoteLogAttemptQuery, repoID, jobID).Scan(&attempts); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, model.ErrNotFound
		}
		return 0, fmt.Errorf("noting CI log attempt: %w", err)
	}
	return attempts, nil
}

// Backlog reports what the repository still owes; activeSince is the cutoff
// for an unfinished run to count as active.
func (r *GitHubCISyncRepository) Backlog(ctx context.Context, repoID uuid.UUID, activeSince time.Time) (model.CIBacklog, error) {
	var b model.CIBacklog
	if err := r.db.QueryRowContext(ctx, ciBacklogQuery, repoID, activeSince.UTC()).Scan(&b.JobsOwed, &b.LogsPending, &b.Active); err != nil {
		return model.CIBacklog{}, fmt.Errorf("reading CI backlog: %w", err)
	}
	return b, nil
}

// RecordResult stores a sync outcome with its progress and releases the lease.
// It returns model.ErrNotFound when the row is gone or token no longer holds
// the lease.
func (r *GitHubCISyncRepository) RecordResult(ctx context.Context, repoID, token uuid.UUID, res model.CISyncResult) error {
	p := res.Progress
	result, err := r.db.ExecContext(ctx, ciRecordResultQuery, repoID, token, res.Status, res.ErrorKey, p.RunsETag,
		timeArgUTC(p.ListFloorAt), pq.Int64Array(p.ActiveWorkflowIDs), p.SeededBranch, p.CaughtUp, p.Active, p.Anonymous, res.Changed,
		timeArgUTC(p.WorkflowsReadAt))
	if err != nil {
		return fmt.Errorf("recording CI sync result: %w", err)
	}
	return requireRowAffected(result)
}

// Prune removes runs GitHub last updated before updatedBefore, and the runs
// and sync row of every soft-deleted repository with a free lease. It returns
// how many runs it removed.
func (r *GitHubCISyncRepository) Prune(ctx context.Context, updatedBefore time.Time) (int64, error) {
	var n int64
	if err := r.db.QueryRowContext(ctx, ciPruneQuery, updatedBefore.UTC()).Scan(&n); err != nil {
		return 0, fmt.Errorf("pruning CI runs: %w", err)
	}
	return n, nil
}

// States returns the CI sync state of each existing repository in repoIDs; the
// status is derived with the rules of model.DeriveIssueSyncStatus.
func (r *GitHubCISyncRepository) States(ctx context.Context, repoIDs []uuid.UUID) (map[uuid.UUID]model.CISyncState, error) {
	out := make(map[uuid.UUID]model.CISyncState, len(repoIDs))
	if len(repoIDs) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, ciSyncStatesQuery, pq.Array(repoIDs))
	if err != nil {
		return nil, fmt.Errorf("listing CI sync states: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var row model.IssueSyncRow
		var errorKey sql.NullString
		var lastSynced, lastAttempt, requested, changed sql.NullTime
		var st model.CISyncState
		if err := rows.Scan(&id, &row.HasRow, &row.LeaseActive, &row.RowStatus, &errorKey,
			&lastSynced, &lastAttempt, &requested, &changed, &st.CaughtUp, &st.Anonymous, &st.Active); err != nil {
			return nil, fmt.Errorf("scanning CI sync state: %w", err)
		}
		row.LastAttemptAt = nullTimeUTC(lastAttempt)
		row.SyncRequestedAt = nullTimeUTC(requested)
		st.Status = model.DeriveIssueSyncStatus(row)
		st.ErrorKey = sourceRepoNullString(errorKey)
		st.LastSyncedAt = nullTimeUTC(lastSynced)
		st.ChangedAt = nullTimeUTC(changed)
		out[id] = st
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing CI sync states: %w", err)
	}
	return out, nil
}

// RequestSync marks the wanted GitHub repositories in repoIDs for the next
// run, skipping one whose last attempt is newer than minAge, and returns how
// many it marked.
func (r *GitHubCISyncRepository) RequestSync(ctx context.Context, repoIDs []uuid.UUID, minAge time.Duration) (int64, error) {
	if len(repoIDs) == 0 {
		return 0, nil
	}
	res, err := r.db.ExecContext(ctx, ciRequestSyncQuery, pq.Array(repoIDs), minAge.Seconds())
	if err != nil {
		return 0, fmt.Errorf("requesting CI sync: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("checking rows affected: %w", err)
	}
	return n, nil
}
