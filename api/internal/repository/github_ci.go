package repository

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ciRunColumns lists the github_ci_runs columns, aliased r, that scanCIRun
// reads, then the names of the run's failed or timed-out jobs in start order
// (a job of the latest attempt only: the table keeps no other). It must run
// over a relation already cut to the rows wanted (a subquery with its LIMIT or
// DISTINCT ON), so the subselect runs once per returned run and not per
// candidate row.
const ciRunColumns = `r.id, r.source_repository_id, r.run_id, r.workflow_id, r.name, r.title, r.path,
	r.run_number, r.run_attempt, r.event, r.status, r.conclusion, r.head_branch, r.head_sha, r.from_fork,
	r.actor_login, r.actor_avatar_url, r.html_url, r.github_created_at, r.github_updated_at,
	r.run_started_at, r.jobs_read_at, r.jobs_wanted, r.jobs_final,
	COALESCE((SELECT array_agg(j.name ORDER BY j.started_at, j.id) FROM github_ci_jobs j
	          WHERE j.ci_run_id = r.id AND j.conclusion IN ('failure', 'timed_out')), '{}')`

// ciStateSQL is model.CIState as SQL over a run aliased r: not completed is
// running, a completed run is succeeded, failed or cancelled by its conclusion,
// and any other conclusion, or none (NULL matches no WHEN), is other. Change
// it together with model.CIState; TestDB_CIList compares the two over every
// status and conclusion.
const ciStateSQL = `(CASE
	WHEN r.status <> 'completed' THEN 'running'
	WHEN r.conclusion = 'success' THEN 'succeeded'
	WHEN r.conclusion IN ('failure', 'timed_out', 'startup_failure') THEN 'failed'
	WHEN r.conclusion = 'cancelled' THEN 'cancelled'
	ELSE 'other' END)`

// ciScopeRepoColumns is sourceRepoColumns with the access token's column
// replaced by NULL: the pages show a repository and never use its token, so it
// is not read, and scanSourceRepo still finds every column in its place.
var ciScopeRepoColumns = strings.Replace(sourceRepoColumns, "sr.token_enc", "NULL::text", 1)

// ciScopeReposQuery lists the GitHub repositories one of the projects ($1) uses
// in the project's own namespace, as a project reads a repository (see
// userProjectAccessQuery), each once, by name then ID.
var ciScopeReposQuery = `SELECT ` + ciScopeRepoColumns + `, ns.slug, ns.display_name
FROM source_repositories sr
JOIN namespaces ns ON ns.id = sr.namespace_id
WHERE sr.provider = 'github' AND sr.deleted_at IS NULL
  AND EXISTS (SELECT 1 FROM project_source_repositories psr
              JOIN projects p ON p.id = psr.project_id
              WHERE psr.source_repository_id = sr.id AND psr.project_id = ANY($1::uuid[])
                AND p.deleted_at IS NULL AND p.namespace_id = sr.namespace_id)
ORDER BY lower(sr.name), sr.id`

// ciGateQuery returns the newest run of each workflow among the runs on a
// repository's branch, for the repositories and branches in the parallel
// arrays $1 and $2 (newest by creation time, then ID, as the list orders),
// leaving out runs from a fork: a fork's pull request reports its own branch
// name as head_branch, so one named like the default branch would otherwise
// set the gate.
// DISTINCT ON runs in a subquery so the failed-jobs subselect of
// ciRunColumns runs only for the rows it keeps. The order matches
// idx_github_ci_runs_gate.
const ciGateQuery = `SELECT ` + ciRunColumns + ` FROM (
	SELECT DISTINCT ON (r.source_repository_id, r.workflow_id) r.*
	FROM unnest($1::uuid[], $2::text[]) AS g(repo_id, branch)
	JOIN github_ci_runs r ON r.source_repository_id = g.repo_id AND r.head_branch = g.branch
	WHERE NOT r.from_fork
	ORDER BY r.source_repository_id, r.workflow_id, r.github_created_at DESC, r.id DESC
) r`

const ciActiveWorkflowsQuery = `SELECT source_repository_id, active_workflow_ids FROM github_ci_syncs
WHERE source_repository_id = ANY($1::uuid[]) AND active_workflow_ids IS NOT NULL`

const ciGetQuery = `SELECT ` + ciRunColumns + ` FROM github_ci_runs r
WHERE r.source_repository_id = $1 AND r.run_id = $2`

// ciListJobsQuery reads a run's jobs by start, a job not started last,
// then ID, on idx_github_ci_jobs_run.
const ciListJobsQuery = `SELECT id, job_id, run_attempt, name, status, conclusion, started_at, completed_at,
	COALESCE(html_url, ''), steps, log_state, log_excerpt, log_truncated, log_attempts
FROM github_ci_jobs WHERE ci_run_id = $1 ORDER BY started_at, id`

// GitHubCIRepository holds the read queries of the CI pages: the scope's
// repositories, the run list, the gate and one run with its jobs. The write
// side is GitHubCISyncRepository.
type GitHubCIRepository struct {
	db *sql.DB
}

// NewGitHubCIRepository creates a GitHubCIRepository.
func NewGitHubCIRepository(db *sql.DB) *GitHubCIRepository {
	return &GitHubCIRepository{db: db}
}

// ScopeRepos returns the GitHub repositories, not deleted, that one of the
// projects uses in its own namespace, each once, by name then ID, with their
// namespaces. The repositories carry no access token (TokenEnc is nil).
func (r *GitHubCIRepository) ScopeRepos(ctx context.Context, projectIDs []uuid.UUID) ([]model.CIRepo, error) {
	repos := []model.CIRepo{}
	if len(projectIDs) == 0 {
		return repos, nil
	}
	rows, err := r.db.QueryContext(ctx, ciScopeReposQuery, pq.Array(projectIDs))
	if err != nil {
		return nil, fmt.Errorf("listing CI scope repositories: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var c model.CIRepo
		if err := scanSourceRepo(rows, &c.Repo, &c.NamespaceSlug, &c.NamespaceName); err != nil {
			return nil, fmt.Errorf("scanning CI scope repository: %w", err)
		}
		repos = append(repos, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing CI scope repositories: %w", err)
	}
	return repos, nil
}

// scanCIRun reads ciRunColumns into a run: its failed-jobs names, an empty
// non-nil slice for none, and its times in UTC.
func scanCIRun(s sourceRepoScanner) (model.GitHubCIRun, error) {
	var run model.GitHubCIRun
	var conclusion, headBranch, actor, avatar sql.NullString
	var started, jobsRead sql.NullTime
	var failed pq.StringArray
	if err := s.Scan(&run.ID, &run.RepositoryID, &run.RunID, &run.WorkflowID, &run.Name, &run.Title, &run.Path,
		&run.RunNumber, &run.RunAttempt, &run.Event, &run.Status, &conclusion, &headBranch, &run.HeadSHA, &run.FromFork,
		&actor, &avatar, &run.HTMLURL, &run.GitHubCreatedAt, &run.GitHubUpdatedAt,
		&started, &jobsRead, &run.JobsWanted, &run.JobsFinal, &failed); err != nil {
		return model.GitHubCIRun{}, err
	}
	run.Conclusion = sourceRepoNullString(conclusion)
	run.HeadBranch = sourceRepoNullString(headBranch)
	run.ActorLogin = sourceRepoNullString(actor)
	run.ActorAvatarURL = sourceRepoNullString(avatar)
	run.GitHubCreatedAt = run.GitHubCreatedAt.UTC()
	run.GitHubUpdatedAt = run.GitHubUpdatedAt.UTC()
	run.RunStartedAt = nullTimeUTC(started)
	run.JobsReadAt = nullTimeUTC(jobsRead)
	run.FailedJobs = append([]string{}, failed...)
	return run, nil
}

// encodeCIRunCursor encodes the list position of a run, its creation time and
// ID, as unpadded URL-safe base64 of "<RFC 3339 time>|<id>".
func encodeCIRunCursor(createdAt time.Time, id uuid.UUID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(createdAt.UTC().Format(time.RFC3339Nano) + "|" + id.String()))
}

// decodeCIRunCursor reverses encodeCIRunCursor; a cursor that does not decode
// is model.ErrValidation.
func decodeCIRunCursor(cursor string) (time.Time, uuid.UUID, error) {
	invalid := fmt.Errorf("%w: invalid cursor", model.ErrValidation)
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, uuid.Nil, invalid
	}
	at, id, ok := strings.Cut(string(raw), "|")
	if !ok {
		return time.Time{}, uuid.Nil, invalid
	}
	createdAt, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return time.Time{}, uuid.Nil, invalid
	}
	runID, err := uuid.Parse(id)
	if err != nil {
		return time.Time{}, uuid.Nil, invalid
	}
	return createdAt.UTC(), runID, nil
}

// List returns one page of the runs of the repositories in repoIDs, newest
// created first (then by ID), narrowed by f, with FailedJobs filled, and the
// cursor of the next page, "" when there is none. A Limit of 0 or less is
// model.DefaultCIRunPageLimit and one above model.MaxCIRunPageLimit is held to
// it; the caller validates what it takes from a client. A cursor that does not
// decode is model.ErrValidation.
//
// The inner query's plan depends on the filters. With no state filter it walks
// idx_github_ci_runs_recent in list order, taking the repository IDs as a
// filter and stopping at the page's end (with a cursor, the row comparison is
// the index condition). With a state filter (ciStateSQL, an expression no index
// holds) the planner reads the repositories' runs through the unique
// (source_repository_id, run_id) index and sorts them, which is bounded by the
// runs of the scope's repositories, so idx_github_ci_runs_recent does not apply.
func (r *GitHubCIRepository) List(ctx context.Context, repoIDs []uuid.UUID, f model.GitHubCIRunFilter) ([]model.GitHubCIRun, string, error) {
	var cursorAt time.Time
	var cursorID uuid.UUID
	if f.Cursor != "" {
		var err error
		if cursorAt, cursorID, err = decodeCIRunCursor(f.Cursor); err != nil {
			return nil, "", err
		}
	}
	runs := []model.GitHubCIRun{}
	if len(repoIDs) == 0 {
		return runs, "", nil
	}
	limit := f.Limit
	if limit <= 0 {
		limit = model.DefaultCIRunPageLimit
	}
	limit = min(limit, model.MaxCIRunPageLimit)

	args := []any{pq.Array(repoIDs)}
	conds := []string{"r.source_repository_id = ANY($1::uuid[])"}
	add := func(cond string, arg any) {
		args = append(args, arg)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	if f.RepositoryID != nil {
		add("r.source_repository_id = $%d::uuid", *f.RepositoryID)
	}
	if f.Branch != "" {
		add("r.head_branch = $%d::text", f.Branch)
	}
	if f.State != "" {
		add(ciStateSQL+" = $%d::text", f.State)
	}
	if len(f.RunIDs) > 0 {
		add("r.run_id = ANY($%d::bigint[])", pq.Array(f.RunIDs))
	}
	if f.Cursor != "" {
		args = append(args, cursorAt, cursorID)
		conds = append(conds, fmt.Sprintf("(r.github_created_at, r.id) < ($%d::timestamptz, $%d::uuid)", len(args)-1, len(args)))
	}
	args = append(args, limit+1)
	// The inner query takes the page (one row over, to know whether another
	// follows); the outer one adds the failed jobs of those rows only.
	query := `SELECT ` + ciRunColumns + ` FROM (
	SELECT r.* FROM github_ci_runs r WHERE ` + strings.Join(conds, " AND ") + `
	ORDER BY r.github_created_at DESC, r.id DESC LIMIT $` + fmt.Sprint(len(args)) + `
) r ORDER BY r.github_created_at DESC, r.id DESC`

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, "", fmt.Errorf("listing CI runs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		run, err := scanCIRun(rows)
		if err != nil {
			return nil, "", fmt.Errorf("scanning CI run: %w", err)
		}
		runs = append(runs, run)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("listing CI runs: %w", err)
	}
	next := ""
	if len(runs) > limit {
		runs = runs[:limit]
		last := runs[limit-1]
		next = encodeCIRunCursor(last.GitHubCreatedAt, last.ID)
	}
	return runs, next, nil
}

// Gate returns, for every repository in repos, its gate: the newest run of
// each workflow among the runs on its default branch, in workflow name order
// (then workflow ID), with FailedJobs filled. A workflow outside active[id]
// is left out when that list is non-nil, an absent or nil list keeps every
// workflow, and an empty one none. A repository with no default branch, or no
// runs on it, has an empty non-nil gate.
func (r *GitHubCIRepository) Gate(ctx context.Context, repos []model.CIRepo, active map[uuid.UUID][]int64) (map[uuid.UUID][]model.GitHubCIRun, error) {
	out := make(map[uuid.UUID][]model.GitHubCIRun, len(repos))
	var ids []uuid.UUID
	var branches []string
	for _, c := range repos {
		out[c.Repo.ID] = []model.GitHubCIRun{}
		if c.Repo.DefaultBranch != nil && *c.Repo.DefaultBranch != "" {
			ids = append(ids, c.Repo.ID)
			branches = append(branches, *c.Repo.DefaultBranch)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, ciGateQuery, pq.Array(ids), pq.Array(branches))
	if err != nil {
		return nil, fmt.Errorf("reading CI gate: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		run, err := scanCIRun(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning CI gate run: %w", err)
		}
		if list := active[run.RepositoryID]; list != nil && !slices.Contains(list, run.WorkflowID) {
			continue
		}
		out[run.RepositoryID] = append(out[run.RepositoryID], run)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading CI gate: %w", err)
	}
	for _, runs := range out {
		slices.SortStableFunc(runs, func(a, b model.GitHubCIRun) int {
			return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
				cmp.Compare(a.Name, b.Name), cmp.Compare(a.WorkflowID, b.WorkflowID))
		})
	}
	return out, nil
}

// ActiveWorkflows returns the active workflow IDs of each repository in
// repoIDs whose workflows were read: an empty non-nil slice when none is
// active. A repository whose workflows were never read, or that has no sync
// row, is absent, and Gate then counts every workflow.
func (r *GitHubCIRepository) ActiveWorkflows(ctx context.Context, repoIDs []uuid.UUID) (map[uuid.UUID][]int64, error) {
	out := make(map[uuid.UUID][]int64, len(repoIDs))
	if len(repoIDs) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, ciActiveWorkflowsQuery, pq.Array(repoIDs))
	if err != nil {
		return nil, fmt.Errorf("reading CI active workflows: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var workflows pq.Int64Array
		if err := rows.Scan(&id, &workflows); err != nil {
			return nil, fmt.Errorf("scanning CI active workflows: %w", err)
		}
		out[id] = append([]int64{}, workflows...)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading CI active workflows: %w", err)
	}
	return out, nil
}

// Get returns the stored run with GitHub run ID runID of the repository, with
// FailedJobs filled, or model.ErrNotFound.
func (r *GitHubCIRepository) Get(ctx context.Context, repoID uuid.UUID, runID int64) (*model.GitHubCIRun, error) {
	run, err := scanCIRun(r.db.QueryRowContext(ctx, ciGetQuery, repoID, runID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting CI run: %w", err)
	}
	return &run, nil
}

// ListJobs returns the jobs of a stored run (its ID, not GitHub's) by start
// time, a job not yet started last, then ID, with their steps and log fields.
func (r *GitHubCIRepository) ListJobs(ctx context.Context, ciRunID uuid.UUID) ([]model.GitHubCIJob, error) {
	rows, err := r.db.QueryContext(ctx, ciListJobsQuery, ciRunID)
	if err != nil {
		return nil, fmt.Errorf("listing CI jobs: %w", err)
	}
	defer rows.Close()
	jobs := []model.GitHubCIJob{}
	for rows.Next() {
		var j model.GitHubCIJob
		var conclusion, excerpt sql.NullString
		var started, completed sql.NullTime
		var steps []byte
		if err := rows.Scan(&j.ID, &j.JobID, &j.RunAttempt, &j.Name, &j.Status, &conclusion, &started, &completed,
			&j.HTMLURL, &steps, &j.LogState, &excerpt, &j.LogTruncated, &j.LogAttempts); err != nil {
			return nil, fmt.Errorf("scanning CI job: %w", err)
		}
		j.Conclusion = sourceRepoNullString(conclusion)
		j.LogExcerpt = sourceRepoNullString(excerpt)
		j.StartedAt = nullTimeUTC(started)
		j.CompletedAt = nullTimeUTC(completed)
		j.Steps = []model.GitHubCIStep{}
		if err := json.Unmarshal(steps, &j.Steps); err != nil {
			return nil, fmt.Errorf("decoding steps of CI job %d: %w", j.JobID, err)
		}
		for i := range j.Steps {
			if j.Steps[i].StartedAt != nil {
				t := j.Steps[i].StartedAt.UTC()
				j.Steps[i].StartedAt = &t
			}
			if j.Steps[i].CompletedAt != nil {
				t := j.Steps[i].CompletedAt.UTC()
				j.Steps[i].CompletedAt = &t
			}
		}
		jobs = append(jobs, j)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing CI jobs: %w", err)
	}
	return jobs, nil
}
