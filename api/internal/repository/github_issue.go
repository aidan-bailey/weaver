package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// GitHubIssueRepository reads the copy of GitHub issues that the issue sync
// (GitHubIssueSyncRepository) writes.
type GitHubIssueRepository struct {
	db *sql.DB
}

// NewGitHubIssueRepository creates a GitHubIssueRepository.
func NewGitHubIssueRepository(db *sql.DB) *GitHubIssueRepository {
	return &GitHubIssueRepository{db: db}
}

// githubIssueListColumns are the columns List reads: all but the body, which
// the list response never sends. githubIssueColumns adds the body last;
// scanGitHubIssue reads either.
const githubIssueListColumns = `gi.id, gi.source_repository_id, gi.github_id, gi.number, gi.title,
	gi.state, gi.state_reason, gi.author_login, gi.author_avatar_url, gi.labels, gi.assignees,
	gi.milestone_title, gi.comment_count, gi.html_url, gi.github_created_at, gi.github_updated_at, gi.closed_at`

const githubIssueColumns = githubIssueListColumns + `, gi.body`

// getIssueByNumberQuery reads one issue by repository ($1) and number ($2).
const getIssueByNumberQuery = `SELECT ` + githubIssueColumns + `
	FROM github_issues gi WHERE gi.source_repository_id = $1 AND gi.number = $2`

// listIssueCommentsQuery reads an issue's ($1) thread, oldest first.
const listIssueCommentsQuery = `SELECT c.id, c.issue_id, c.github_id, c.author_login, c.author_avatar_url,
	c.body, c.html_url, c.github_created_at, c.github_updated_at
	FROM github_issue_comments c WHERE c.issue_id = $1
	ORDER BY c.github_created_at, c.id`

// issueLabelOptionsQuery and issueAssigneeOptionsQuery read the labels and
// assignees ($1: repository IDs) the filter dropdowns offer, one row per name,
// the most used first so the cap ($2) drops the rarest. max() picks one colour
// or avatar when copies of a name disagree.
const issueLabelOptionsQuery = `SELECT l->>'name', max(l->>'color')
	FROM github_issues gi CROSS JOIN LATERAL jsonb_array_elements(gi.labels) AS l
	WHERE gi.source_repository_id = ANY($1) AND coalesce(l->>'name', '') <> ''
	GROUP BY l->>'name'
	ORDER BY count(*) DESC, l->>'name'
	LIMIT $2`

const issueAssigneeOptionsQuery = `SELECT a->>'login', max(a->>'avatar_url')
	FROM github_issues gi CROSS JOIN LATERAL jsonb_array_elements(gi.assignees) AS a
	WHERE gi.source_repository_id = ANY($1) AND coalesce(a->>'login', '') <> ''
	GROUP BY a->>'login'
	ORDER BY count(*) DESC, a->>'login'
	LIMIT $2`

// issueNumberQuery reports the issue number q asks for ("214" or "#214"), if
// it is one. The number must fit the INTEGER column it is compared with, so an
// overflowing "number" is not one: it stays a text search.
func issueNumberQuery(q string) (int, bool) {
	digits := strings.TrimPrefix(q, "#")
	if digits == "" {
		return 0, false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(digits)
	if err != nil || n <= 0 || n > math.MaxInt32 {
		return 0, false
	}
	return n, true
}

// issueSearchNumber splits "214", "#214", "weaver#214" or "acme/weaver#214" at
// the last '#' into the repository part ("" is any) and the number.
func issueSearchNumber(q string) (repo string, number int, ok bool) {
	if i := strings.LastIndex(q, "#"); i >= 0 {
		repo, q = q[:i], q[i+1:]
	}
	if number, ok = issueNumberQuery(q); !ok {
		return "", 0, false
	}
	return repo, number, true
}

// searchIssuesQuery searches the issues of the GitHub repositories of the
// projects ($1) for the text ($2), and for the number ($3, NULL when the text
// names none) in the repository of that name or full name ($4, "" for any).
// A repository is one of a project's while it is assigned to it and in its
// namespace. One that several of the projects use answers once, for the first
// by key. Number matches come first; the COALESCE keeps a repository with no
// full name from sorting as a NULL match, ahead of them.
const searchIssuesQuery = `WITH repos AS (
		SELECT DISTINCT ON (sr.id) sr.id, sr.name, sr.full_name, p.id AS project_id, p.key AS project_key, n.slug
		FROM projects p
		JOIN namespaces n ON n.id = p.namespace_id
		JOIN project_source_repositories ps ON ps.project_id = p.id
		JOIN source_repositories sr ON sr.id = ps.source_repository_id AND sr.namespace_id = p.namespace_id
			AND sr.deleted_at IS NULL AND sr.provider = 'github'
		WHERE p.id = ANY($1) AND p.deleted_at IS NULL
		ORDER BY sr.id, p.key, n.slug
	)
	SELECT gi.id, r.project_id, r.project_key, r.slug, r.id, r.name, r.full_name, gi.number, gi.title, gi.state,
		COALESCE(gi.number = $3::int
			AND ($4::text = '' OR lower(r.name) = lower($4::text) OR lower(r.full_name) = lower($4::text)), false) AS by_number,
		ts_rank(gi.search_vector, plainto_tsquery('english', $2)) +
		ts_rank(gi.search_vector, plainto_tsquery('simple', $2)) AS rank
	FROM repos r
	JOIN github_issues gi ON gi.source_repository_id = r.id
	WHERE gi.search_vector @@ plainto_tsquery('english', $2)
		OR gi.search_vector @@ plainto_tsquery('simple', $2)
		OR (gi.number = $3::int
			AND ($4::text = '' OR lower(r.name) = lower($4::text) OR lower(r.full_name) = lower($4::text)))
	ORDER BY by_number DESC, rank DESC, gi.github_updated_at DESC, gi.id DESC
	LIMIT $5`

// SearchFTS searches the issues of the projects' GitHub repositories, open and
// closed, by title, body and number. Each result's Content is the issue's
// title and its Status the issue's state.
func (r *GitHubIssueRepository) SearchFTS(ctx context.Context, query string, fullProjectIDs []uuid.UUID, limit int) ([]model.SearchResult, error) {
	if len(fullProjectIDs) == 0 {
		return nil, nil
	}
	var wanted sql.NullInt64
	repo, number, ok := issueSearchNumber(query)
	if ok {
		wanted = sql.NullInt64{Int64: int64(number), Valid: true}
	}
	rows, err := r.db.QueryContext(ctx, searchIssuesQuery, pq.Array(fullProjectIDs), query, wanted, repo, limit)
	if err != nil {
		return nil, fmt.Errorf("fts search github issues: %w", err)
	}
	defer rows.Close()

	var results []model.SearchResult
	for rows.Next() {
		var (
			res               = model.SearchResult{EntityType: model.EntityTypeGitHubIssue}
			projectID, repoID uuid.UUID
			fullName          sql.NullString
			issueNumber       int
			byNumber          bool
			rank              float64
		)
		if err := rows.Scan(&res.EntityID, &projectID, &res.ProjectKey, &res.NamespaceSlug, &repoID,
			&res.RepositoryName, &fullName, &issueNumber, &res.Content, &res.Status, &byNumber, &rank); err != nil {
			return nil, fmt.Errorf("scanning github issue fts result: %w", err)
		}
		res.ProjectID, res.RepositoryID, res.IssueNumber = &projectID, &repoID, &issueNumber
		res.RepositoryFullName = fullName.String
		results = append(results, res)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("fts search github issues: %w", err)
	}
	return results, nil
}

// issueWorkJoin joins, as w, how far the linked items of the project bound at
// placeholder p are. An issue with no counting item has no row: its work is 'none'.
func issueWorkJoin(p string) string {
	return ` LEFT JOIN (
		SELECT l.github_issue_id, CASE
			WHEN bool_or(c.category IN ('todo', '')) THEN 'todo'
			WHEN bool_or(c.category = 'in_progress') THEN 'in_progress'
			ELSE 'done' END AS work
		FROM work_item_github_issues l
		JOIN work_item_categories c ON c.work_item_id = l.work_item_id
		WHERE c.project_id = ` + p + ` AND c.category <> 'cancelled'
		GROUP BY l.github_issue_id) w ON w.github_issue_id = gi.id`
}

// issueWorkValue is an issue's work in a query that holds issueWorkJoin.
const issueWorkValue = `COALESCE(w.work, 'none')`

// issueItemsQuery reads the items of a project ($1) linked to each of the
// issues ($2). The view leaves out deleted items and projects; cancelled
// items are in it.
const issueItemsQuery = `SELECT l.github_issue_id, wi.item_number, p.key || '-' || wi.item_number::text,
		wi.title, wi.status, c.category
	FROM work_item_github_issues l
	JOIN work_item_categories c ON c.work_item_id = l.work_item_id
	JOIN work_items wi ON wi.id = l.work_item_id AND wi.deleted_at IS NULL
	JOIN projects p ON p.id = wi.project_id AND p.deleted_at IS NULL
	WHERE c.project_id = $1 AND l.github_issue_id = ANY($2)
	ORDER BY wi.item_number`

// issueWorkByIssuesQuery reads the work of each of the issues ($2) for a
// project ($1).
var issueWorkByIssuesQuery = `SELECT gi.id, ` + issueWorkValue + ` FROM github_issues gi` +
	issueWorkJoin("$1") + ` WHERE gi.id = ANY($2)`

// issueFilterClauses builds the join and the WHERE conditions that List,
// Counts and WorkCounts share, and the bind arguments they number. Filter
// values reach the SQL only as arguments; the text holds placeholders.
type issueFilterClauses struct {
	join  string
	conds []string
	args  []any
}

// bind adds an argument and returns its placeholder.
func (c *issueFilterClauses) bind(v any) string {
	c.args = append(c.args, v)
	return "$" + strconv.Itoa(len(c.args))
}

func (c *issueFilterClauses) add(cond string) { c.conds = append(c.conds, cond) }

// joinWork joins the work of the project's linked items, for a condition or a
// total on issueWorkValue.
func (c *issueFilterClauses) joinWork(projectID uuid.UUID) { c.join = issueWorkJoin(c.bind(projectID)) }

// from is the FROM clause of a query over the issues, aliased gi.
func (c *issueFilterClauses) from() string { return `FROM github_issues gi` + c.join }

// addState narrows to the state: open when empty, no clause for "all".
func (c *issueFilterClauses) addState(state string) {
	if state == "" {
		state = model.GitHubIssueStateOpen
	}
	if state != model.GitHubIssueStateAll {
		c.add("gi.state = " + c.bind(state))
	}
}

// issueFilterClausesFor starts a clause set with the repository scope ($1)
// and adds the repository, label, assignee, query and work filters.
func issueFilterClausesFor(scope model.GitHubIssueScope, f model.GitHubIssueFilter, beforeFilters func(*issueFilterClauses)) *issueFilterClauses {
	c := &issueFilterClauses{}
	c.add("gi.source_repository_id = ANY(" + c.bind(pq.Array(scope.RepoIDs)) + ")")
	if beforeFilters != nil {
		beforeFilters(c)
	}
	if f.RepositoryID != nil {
		c.add("gi.source_repository_id = " + c.bind(*f.RepositoryID))
	}
	// The ::text casts give the parameters a type: jsonb_build_object takes
	// "any", and Postgres cannot infer a bare parameter there.
	if f.Label != "" {
		c.add("gi.labels @> jsonb_build_array(jsonb_build_object('name', " + c.bind(f.Label) + "::text))")
	}
	if f.Assignee != "" {
		c.add("gi.assignees @> jsonb_build_array(jsonb_build_object('login', " + c.bind(f.Assignee) + "::text))")
	}
	if f.Query != "" {
		p := c.bind(f.Query)
		fts := "(gi.search_vector @@ plainto_tsquery('english', " + p + ") OR gi.search_vector @@ plainto_tsquery('simple', " + p + "))"
		if n, ok := issueNumberQuery(f.Query); ok {
			c.add("(gi.number = " + c.bind(n) + " OR " + fts + ")")
		} else {
			c.add(fts)
		}
	}
	if f.Work != "" {
		c.joinWork(scope.ProjectID)
		c.add(issueWorkValue + " = " + c.bind(f.Work))
	}
	return c
}

func (c *issueFilterClauses) where() string { return strings.Join(c.conds, " AND ") }

// issuePageLimit is the page size a filter asks for: the default when unset,
// at most the maximum.
func issuePageLimit(f model.GitHubIssueFilter) int {
	if f.Limit <= 0 {
		return model.DefaultGitHubIssuePageLimit
	}
	return min(f.Limit, model.MaxGitHubIssuePageLimit)
}

// listIssuesQuery builds the List statement and its arguments: the state
// ($2, "open" when empty, no clause for "all"), then the filters, the cursor
// and, last, the row limit (one more than the page, to tell whether more
// follow).
func listIssuesQuery(scope model.GitHubIssueScope, f model.GitHubIssueFilter) (string, []any) {
	c := issueFilterClausesFor(scope, f, func(c *issueFilterClauses) { c.addState(f.State) })
	if f.Cursor != nil {
		c.add("(gi.github_updated_at, gi.id) < (SELECT c.github_updated_at, c.id FROM github_issues c WHERE c.id = " + c.bind(*f.Cursor) + ")")
	}
	limit := issuePageLimit(f)
	sqlText := `SELECT ` + githubIssueListColumns + ` ` + c.from() + ` WHERE ` + c.where() +
		` ORDER BY gi.github_updated_at DESC, gi.id DESC LIMIT ` + c.bind(limit+1)
	return sqlText, c.args
}

// countIssuesQuery builds the Counts statement: the open and closed totals for
// the repository, label, assignee, query and work filters.
func countIssuesQuery(scope model.GitHubIssueScope, f model.GitHubIssueFilter) (string, []any) {
	c := issueFilterClausesFor(scope, f, nil)
	sqlText := `SELECT count(*) FILTER (WHERE gi.state = 'open'), count(*) FILTER (WHERE gi.state = 'closed')
	` + c.from() + ` WHERE ` + c.where()
	return sqlText, c.args
}

// workCountsIssuesQuery builds the WorkCounts statement: the totals by work
// for the state ("open" when empty), repository, label, assignee and query
// filters.
func workCountsIssuesQuery(scope model.GitHubIssueScope, f model.GitHubIssueFilter) (string, []any) {
	f.Work = ""
	c := issueFilterClausesFor(scope, f, func(c *issueFilterClauses) { c.addState(f.State) })
	c.joinWork(scope.ProjectID)
	total := func(value string) string {
		return "count(*) FILTER (WHERE " + issueWorkValue + " = '" + value + "')"
	}
	sqlText := `SELECT ` + total(model.GitHubIssueWorkNone) + `, ` + total(model.GitHubIssueWorkTodo) + `, ` +
		total(model.GitHubIssueWorkInProgress) + `, ` + total(model.GitHubIssueWorkDone) + `
	` + c.from() + ` WHERE ` + c.where()
	return sqlText, c.args
}

// List returns a page ordered by (github_updated_at DESC, id DESC) and whether more rows follow.
func (r *GitHubIssueRepository) List(ctx context.Context, scope model.GitHubIssueScope, f model.GitHubIssueFilter) ([]model.GitHubIssue, bool, error) {
	if len(scope.RepoIDs) == 0 {
		return nil, false, nil
	}
	query, args := listIssuesQuery(scope, f)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, fmt.Errorf("listing github issues: %w", err)
	}
	defer rows.Close()

	var issues []model.GitHubIssue
	for rows.Next() {
		issue, err := scanGitHubIssue(rows, false)
		if err != nil {
			return nil, false, err
		}
		issues = append(issues, *issue)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("listing github issues: %w", err)
	}
	limit := issuePageLimit(f)
	hasMore := len(issues) > limit
	if hasMore {
		issues = issues[:limit]
	}
	return issues, hasMore, nil
}

// Counts ignores f.State, f.Cursor and f.Limit.
func (r *GitHubIssueRepository) Counts(ctx context.Context, scope model.GitHubIssueScope, f model.GitHubIssueFilter) (model.GitHubIssueCounts, error) {
	var counts model.GitHubIssueCounts
	if len(scope.RepoIDs) == 0 {
		return counts, nil
	}
	query, args := countIssuesQuery(scope, f)
	if err := r.db.QueryRowContext(ctx, query, args...).Scan(&counts.Open, &counts.Closed); err != nil {
		return model.GitHubIssueCounts{}, fmt.Errorf("counting github issues: %w", err)
	}
	return counts, nil
}

// WorkCounts ignores f.Work, f.Cursor and f.Limit.
func (r *GitHubIssueRepository) WorkCounts(ctx context.Context, scope model.GitHubIssueScope, f model.GitHubIssueFilter) (model.GitHubIssueWorkCounts, error) {
	var counts model.GitHubIssueWorkCounts
	if len(scope.RepoIDs) == 0 {
		return counts, nil
	}
	query, args := workCountsIssuesQuery(scope, f)
	if err := r.db.QueryRowContext(ctx, query, args...).Scan(&counts.None, &counts.Todo, &counts.InProgress, &counts.Done); err != nil {
		return model.GitHubIssueWorkCounts{}, fmt.Errorf("counting github issues by work: %w", err)
	}
	return counts, nil
}

// WorkByIssues returns the work of the project's linked items on each issue.
func (r *GitHubIssueRepository) WorkByIssues(ctx context.Context, projectID uuid.UUID, issueIDs []uuid.UUID) (map[uuid.UUID]string, error) {
	out := make(map[uuid.UUID]string, len(issueIDs))
	if len(issueIDs) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, issueWorkByIssuesQuery, projectID, pq.Array(issueIDs))
	if err != nil {
		return nil, fmt.Errorf("reading github issue work: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var work string
		if err := rows.Scan(&id, &work); err != nil {
			return nil, fmt.Errorf("scanning github issue work: %w", err)
		}
		out[id] = work
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading github issue work: %w", err)
	}
	return out, nil
}

// ItemsByIssues returns the project's items linked to each issue, by item
// number, the cancelled ones included. An issue with none has no entry.
func (r *GitHubIssueRepository) ItemsByIssues(ctx context.Context, projectID uuid.UUID, issueIDs []uuid.UUID) (map[uuid.UUID][]model.GitHubIssueItem, error) {
	out := make(map[uuid.UUID][]model.GitHubIssueItem)
	if len(issueIDs) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, issueItemsQuery, projectID, pq.Array(issueIDs))
	if err != nil {
		return nil, fmt.Errorf("listing github issue items: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var i model.GitHubIssueItem
		if err := rows.Scan(&id, &i.ItemNumber, &i.DisplayID, &i.Title, &i.Status, &i.Category); err != nil {
			return nil, fmt.Errorf("scanning github issue item: %w", err)
		}
		out[id] = append(out[id], i)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing github issue items: %w", err)
	}
	return out, nil
}

// FilterOptions returns the labels and assignees the repositories' issues
// carry, each list capped at model.MaxGitHubIssueFilterOptions.
func (r *GitHubIssueRepository) FilterOptions(ctx context.Context, repoIDs []uuid.UUID) (model.GitHubIssueFilterOptions, error) {
	var opts model.GitHubIssueFilterOptions
	if len(repoIDs) == 0 {
		return opts, nil
	}
	err := scanOptionRows(ctx, r.db, issueLabelOptionsQuery, repoIDs, func(name string, extra sql.NullString) {
		opts.Labels = append(opts.Labels, model.GitHubLabel{Name: name, Color: extra.String})
	})
	if err != nil {
		return model.GitHubIssueFilterOptions{}, fmt.Errorf("listing github issue labels: %w", err)
	}
	err = scanOptionRows(ctx, r.db, issueAssigneeOptionsQuery, repoIDs, func(login string, extra sql.NullString) {
		opts.Assignees = append(opts.Assignees, model.GitHubIssueUser{Login: login, AvatarURL: extra.String})
	})
	if err != nil {
		return model.GitHubIssueFilterOptions{}, fmt.Errorf("listing github issue assignees: %w", err)
	}
	return opts, nil
}

// scanOptionRows runs a filter-option query and hands each (name, colour or
// avatar) row to add; a NULL second column arrives as an empty string.
func scanOptionRows(ctx context.Context, db *sql.DB, query string, repoIDs []uuid.UUID, add func(name string, extra sql.NullString)) error {
	rows, err := db.QueryContext(ctx, query, pq.Array(repoIDs), model.MaxGitHubIssueFilterOptions)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var extra sql.NullString
		if err := rows.Scan(&name, &extra); err != nil {
			return err
		}
		add(name, extra)
	}
	return rows.Err()
}

// GetByRepoAndNumber returns one issue, or model.ErrNotFound.
func (r *GitHubIssueRepository) GetByRepoAndNumber(ctx context.Context, repoID uuid.UUID, number int) (*model.GitHubIssue, error) {
	issue, err := scanGitHubIssue(r.db.QueryRowContext(ctx, getIssueByNumberQuery, repoID, number), true)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("getting github issue: %w", err)
	}
	return issue, nil
}

// ListComments returns an issue's comments, oldest first.
func (r *GitHubIssueRepository) ListComments(ctx context.Context, issueID uuid.UUID) ([]model.GitHubIssueComment, error) {
	rows, err := r.db.QueryContext(ctx, listIssueCommentsQuery, issueID)
	if err != nil {
		return nil, fmt.Errorf("listing github issue comments: %w", err)
	}
	defer rows.Close()

	var comments []model.GitHubIssueComment
	for rows.Next() {
		var c model.GitHubIssueComment
		if err := rows.Scan(&c.ID, &c.IssueID, &c.GitHubID, &c.Author.Login, &c.Author.AvatarURL,
			&c.Body, &c.HTMLURL, &c.GitHubCreatedAt, &c.GitHubUpdatedAt); err != nil {
			return nil, fmt.Errorf("scanning github issue comment: %w", err)
		}
		c.GitHubCreatedAt = c.GitHubCreatedAt.UTC()
		c.GitHubUpdatedAt = c.GitHubUpdatedAt.UTC()
		comments = append(comments, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing github issue comments: %w", err)
	}
	return comments, nil
}

// scanGitHubIssue reads one githubIssueColumns row, or a githubIssueListColumns
// row (no body) when withBody is false, with any columns after them into extra.
// sql.ErrNoRows comes back unwrapped for QueryRow callers to test.
func scanGitHubIssue(row interface{ Scan(dest ...any) error }, withBody bool, extra ...any) (*model.GitHubIssue, error) {
	var (
		i                  model.GitHubIssue
		stateReason, miles sql.NullString
		labels, assignees  []byte
		closedAt           sql.NullTime
	)
	dest := []any{&i.ID, &i.SourceRepositoryID, &i.GitHubID, &i.Number, &i.Title,
		&i.State, &stateReason, &i.Author.Login, &i.Author.AvatarURL, &labels, &assignees,
		&miles, &i.CommentCount, &i.HTMLURL, &i.GitHubCreatedAt, &i.GitHubUpdatedAt, &closedAt}
	if withBody {
		dest = append(dest, &i.Body)
	}
	dest = append(dest, extra...)
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return nil, fmt.Errorf("scanning github issue: %w", err)
	}
	if err := json.Unmarshal(labels, &i.Labels); err != nil {
		return nil, fmt.Errorf("decoding github issue labels: %w", err)
	}
	if err := json.Unmarshal(assignees, &i.Assignees); err != nil {
		return nil, fmt.Errorf("decoding github issue assignees: %w", err)
	}
	i.StateReason = nullStringToPtr(stateReason)
	i.MilestoneTitle = nullStringToPtr(miles)
	i.GitHubCreatedAt = i.GitHubCreatedAt.UTC()
	i.GitHubUpdatedAt = i.GitHubUpdatedAt.UTC()
	i.ClosedAt = nullTimeUTC(closedAt)
	return &i, nil
}
