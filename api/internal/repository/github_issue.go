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

// issueFilterClauses builds the WHERE conditions that List and Counts share,
// and the bind arguments they number. Filter values reach the SQL only as
// arguments; the text holds placeholders.
type issueFilterClauses struct {
	conds []string
	args  []any
}

// bind adds an argument and returns its placeholder.
func (c *issueFilterClauses) bind(v any) string {
	c.args = append(c.args, v)
	return "$" + strconv.Itoa(len(c.args))
}

func (c *issueFilterClauses) add(cond string) { c.conds = append(c.conds, cond) }

// issueFilterClausesFor starts a clause set with the repository scope ($1)
// and adds the repository, label, assignee and query filters.
func issueFilterClausesFor(repoIDs []uuid.UUID, f model.GitHubIssueFilter, beforeFilters func(*issueFilterClauses)) *issueFilterClauses {
	c := &issueFilterClauses{}
	c.add("gi.source_repository_id = ANY(" + c.bind(pq.Array(repoIDs)) + ")")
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
func listIssuesQuery(repoIDs []uuid.UUID, f model.GitHubIssueFilter) (string, []any) {
	state := f.State
	if state == "" {
		state = model.GitHubIssueStateOpen
	}
	c := issueFilterClausesFor(repoIDs, f, func(c *issueFilterClauses) {
		if state != model.GitHubIssueStateAll {
			c.add("gi.state = " + c.bind(state))
		}
	})
	if f.Cursor != nil {
		c.add("(gi.github_updated_at, gi.id) < (SELECT c.github_updated_at, c.id FROM github_issues c WHERE c.id = " + c.bind(*f.Cursor) + ")")
	}
	limit := issuePageLimit(f)
	sqlText := `SELECT ` + githubIssueListColumns + ` FROM github_issues gi WHERE ` + c.where() +
		` ORDER BY gi.github_updated_at DESC, gi.id DESC LIMIT ` + c.bind(limit+1)
	return sqlText, c.args
}

// countIssuesQuery builds the Counts statement: the open and closed totals for
// the repository, label, assignee and query filters.
func countIssuesQuery(repoIDs []uuid.UUID, f model.GitHubIssueFilter) (string, []any) {
	c := issueFilterClausesFor(repoIDs, f, nil)
	sqlText := `SELECT count(*) FILTER (WHERE gi.state = 'open'), count(*) FILTER (WHERE gi.state = 'closed')
	FROM github_issues gi WHERE ` + c.where()
	return sqlText, c.args
}

// List returns a page ordered by (github_updated_at DESC, id DESC) and whether more rows follow.
func (r *GitHubIssueRepository) List(ctx context.Context, repoIDs []uuid.UUID, f model.GitHubIssueFilter) ([]model.GitHubIssue, bool, error) {
	if len(repoIDs) == 0 {
		return nil, false, nil
	}
	query, args := listIssuesQuery(repoIDs, f)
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
func (r *GitHubIssueRepository) Counts(ctx context.Context, repoIDs []uuid.UUID, f model.GitHubIssueFilter) (model.GitHubIssueCounts, error) {
	var counts model.GitHubIssueCounts
	if len(repoIDs) == 0 {
		return counts, nil
	}
	query, args := countIssuesQuery(repoIDs, f)
	if err := r.db.QueryRowContext(ctx, query, args...).Scan(&counts.Open, &counts.Closed); err != nil {
		return model.GitHubIssueCounts{}, fmt.Errorf("counting github issues: %w", err)
	}
	return counts, nil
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
