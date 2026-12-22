package repository

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// The issue read queries run only against Postgres, which no Go test here
// reaches (see loom_session_test.go), and List, Counts, GetByRepoAndNumber and
// ListComments are each a query plus a scan. So these pin the text of the
// queries the guarantees rest on: user text reaches the SQL only as a bind
// parameter, the order and cursor are the keyset the pager walks, and the
// state default. The methods themselves are covered by the E2E suite, whose
// stack runs a real database.

func TestIssueNumberQuery(t *testing.T) {
	for q, want := range map[string]int{"214": 214, "#214": 214, "2147483647": 2147483647} {
		if n, ok := issueNumberQuery(q); !ok || n != want {
			t.Errorf("issueNumberQuery(%q) = %d, %v; want %d, true", q, n, ok, want)
		}
	}
	// 2147483648 overflows the INTEGER column a bound number is compared with.
	for _, q := range []string{"#99999999999999999999", "2147483648", "0", "#0", "-3", "+5", "#", "12a", "", "#1 2", "##4", "a & b | !c:*"} {
		if n, ok := issueNumberQuery(q); ok {
			t.Errorf("issueNumberQuery(%q) = %d, true; want false", q, n)
		}
	}
}

func issueScope(repoIDs ...uuid.UUID) model.GitHubIssueScope {
	if len(repoIDs) == 0 {
		repoIDs = []uuid.UUID{uuid.New()}
	}
	return model.GitHubIssueScope{ProjectID: uuid.New(), RepoIDs: repoIDs}
}

func fullIssueFilter() (model.GitHubIssueFilter, model.GitHubIssueScope) {
	repoID, cursor := uuid.New(), uuid.New()
	f := model.GitHubIssueFilter{
		State:        model.GitHubIssueStateClosed,
		RepositoryID: &repoID,
		Label:        "bug'; DROP TABLE x;--",
		Assignee:     "octo-cat",
		Query:        "#214",
		Cursor:       &cursor,
		Limit:        20,
	}
	return f, issueScope(repoID, uuid.New())
}

func TestListIssuesQuery_Shape(t *testing.T) {
	f, scope := fullIssueFilter()
	sql, args := listIssuesQuery(scope, f)
	for _, want := range []string{
		"gi.source_repository_id = ANY(",
		"ORDER BY gi.github_updated_at DESC, gi.id DESC",
		"jsonb_build_object('name'",
		"jsonb_build_object('login'",
		"plainto_tsquery('simple'",
		"plainto_tsquery('english'",
		"gi.number = $",
		"(gi.github_updated_at, gi.id) < (SELECT c.github_updated_at, c.id FROM github_issues c WHERE c.id = $",
		"gi.state = $",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("list query lacks %q:\n%s", want, sql)
		}
	}
	for _, leak := range []string{f.Label, f.Assignee, f.Query, "DROP TABLE", "'closed'", f.RepositoryID.String(), f.Cursor.String()} {
		if strings.Contains(sql, leak) {
			t.Errorf("list query holds the value %q in its text:\n%s", leak, sql)
		}
	}
	for _, want := range []any{f.Label, f.Assignee, f.Query, "closed", *f.RepositoryID, *f.Cursor, 21, 214} {
		found := false
		for _, a := range args {
			if a == want {
				found = true
			}
		}
		if !found {
			t.Errorf("list args %v lack %v", args, want)
		}
	}
}

func TestListIssuesQuery_NumberOnlyWhenQueryIsOne(t *testing.T) {
	scope := issueScope()
	sql, args := listIssuesQuery(scope, model.GitHubIssueFilter{Query: "#99999999999999999999"})
	if strings.Contains(sql, "gi.number = $") {
		t.Errorf("an overflowing number must be a text search only:\n%s", sql)
	}
	if !strings.Contains(sql, "plainto_tsquery('simple'") {
		t.Errorf("no text search for the query:\n%s", sql)
	}
	if args[len(args)-2] != "#99999999999999999999" {
		t.Errorf("the query text is not bound: %v", args)
	}
	sql, _ = listIssuesQuery(scope, model.GitHubIssueFilter{Query: "a & b | !c:*"})
	if strings.Contains(sql, "gi.number = $") || strings.Contains(sql, "a & b") {
		t.Errorf("operators must be bound text only:\n%s", sql)
	}
	sql, _ = listIssuesQuery(scope, model.GitHubIssueFilter{Query: "214"})
	if !strings.Contains(sql, "(gi.number = $") || !strings.Contains(sql, " OR ") {
		t.Errorf("a number must match by number or text:\n%s", sql)
	}
}

func TestListIssuesQuery_DefaultsToOpenAndClampsLimit(t *testing.T) {
	scope := issueScope()
	sql, args := listIssuesQuery(scope, model.GitHubIssueFilter{})
	if !strings.Contains(sql, "gi.state = $") || args[1] != "open" {
		t.Errorf("an empty state must bind open: %s %v", sql, args)
	}
	if args[len(args)-1] != model.DefaultGitHubIssuePageLimit+1 {
		t.Errorf("limit 0 fetches %v rows, want %d", args[len(args)-1], model.DefaultGitHubIssuePageLimit+1)
	}

	sql, args = listIssuesQuery(scope, model.GitHubIssueFilter{State: model.GitHubIssueStateAll, Limit: 500})
	if strings.Contains(sql, "gi.state = ") {
		t.Errorf("state all adds no state clause: %s", sql)
	}
	if args[len(args)-1] != model.MaxGitHubIssuePageLimit+1 {
		t.Errorf("limit 500 fetches %v rows, want %d", args[len(args)-1], model.MaxGitHubIssuePageLimit+1)
	}
}

func TestCountsIssuesQuery_IgnoresStateCursorAndLimit(t *testing.T) {
	f, scope := fullIssueFilter()
	sql, args := countIssuesQuery(scope, f)
	for _, want := range []string{
		"gi.source_repository_id = ANY(",
		"count(*) FILTER (WHERE gi.state = 'open')",
		"count(*) FILTER (WHERE gi.state = 'closed')",
		"jsonb_build_object('name'",
		"jsonb_build_object('login'",
		"plainto_tsquery('simple'",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("count query lacks %q:\n%s", want, sql)
		}
	}
	for _, bad := range []string{"gi.state = $", "LIMIT", "ORDER BY", "SELECT c.github_updated_at"} {
		if strings.Contains(sql, bad) {
			t.Errorf("count query holds %q:\n%s", bad, sql)
		}
	}
	for _, a := range args {
		if a == "closed" || a == *f.Cursor || a == 21 {
			t.Errorf("count args hold %v, which only the list uses", a)
		}
	}
}

func TestIssueReadQueries_BindTheirKeys(t *testing.T) {
	if !strings.Contains(getIssueByNumberQuery, "gi.source_repository_id = $1 AND gi.number = $2") {
		t.Error("getIssueByNumberQuery does not key on repository and number")
	}
	if !strings.Contains(listIssueCommentsQuery, "WHERE c.issue_id = $1") ||
		!strings.Contains(listIssueCommentsQuery, "ORDER BY c.github_created_at, c.id") {
		t.Error("listIssueCommentsQuery is not the issue's comments, oldest first")
	}
}

func TestListIssuesQuery_OmitsBody(t *testing.T) {
	// The list response never sends the body, which can be 64K per issue.
	sql, _ := listIssuesQuery(issueScope(), model.GitHubIssueFilter{})
	cols, _, _ := strings.Cut(sql, " FROM ")
	if strings.Contains(cols, "body") {
		t.Errorf("the list query selects the body: %s", cols)
	}
	if !strings.Contains(getIssueByNumberQuery, "gi.body") {
		t.Error("the detail query lost the body")
	}
}

func TestIssueQueries_WorkUnsetAreUnchanged(t *testing.T) {
	scope := issueScope()
	list, args := listIssuesQuery(scope, model.GitHubIssueFilter{})
	want := `SELECT ` + githubIssueListColumns + ` FROM github_issues gi WHERE gi.source_repository_id = ANY($1) AND gi.state = $2` +
		` ORDER BY gi.github_updated_at DESC, gi.id DESC LIMIT $3`
	if list != want || len(args) != 3 {
		t.Errorf("list query with %d args:\n%s\nwant\n%s", len(args), list, want)
	}
	count, args := countIssuesQuery(scope, model.GitHubIssueFilter{})
	want = `SELECT count(*) FILTER (WHERE gi.state = 'open'), count(*) FILTER (WHERE gi.state = 'closed')
	FROM github_issues gi WHERE gi.source_repository_id = ANY($1)`
	if count != want || len(args) != 1 {
		t.Errorf("count query with %d args:\n%s\nwant\n%s", len(args), count, want)
	}
}

func TestIssueQueries_WorkBindsTheProjectAndTheValue(t *testing.T) {
	scope := issueScope()
	f := model.GitHubIssueFilter{Work: model.GitHubIssueWorkInProgress}
	list, listArgs := listIssuesQuery(scope, f)
	count, countArgs := countIssuesQuery(scope, f)
	for name, q := range map[string]struct {
		sql  string
		args []any
	}{"list": {list, listArgs}, "count": {count, countArgs}} {
		for _, want := range []string{"work_item_github_issues", "work_item_categories", "COALESCE(w.work, 'none') = $"} {
			if !strings.Contains(q.sql, want) {
				t.Errorf("%s query lacks %q:\n%s", name, want, q.sql)
			}
		}
		if strings.Contains(q.sql, scope.ProjectID.String()) {
			t.Errorf("%s query holds the project ID in its text:\n%s", name, q.sql)
		}
		if !slices.Contains(q.args, any(scope.ProjectID)) || !slices.Contains(q.args, any(model.GitHubIssueWorkInProgress)) {
			t.Errorf("%s args %v lack the project ID or the value", name, q.args)
		}
	}
}

func TestWorkCountsIssuesQuery_HonoursStateAndIgnoresWork(t *testing.T) {
	scope := issueScope()
	sql, args := workCountsIssuesQuery(scope, model.GitHubIssueFilter{Work: model.GitHubIssueWorkDone})
	if strings.Contains(sql, "COALESCE(w.work, 'none') = $") || slices.Contains(args, any(model.GitHubIssueWorkDone)) {
		t.Errorf("the work filter narrows its own totals: %s %v", sql, args)
	}
	if !strings.Contains(sql, "gi.state = $") || !slices.Contains(args, any(model.GitHubIssueStateOpen)) {
		t.Errorf("an empty state must bind open: %s %v", sql, args)
	}
	for _, value := range []string{"none", "todo", "in_progress", "done"} {
		if !strings.Contains(sql, "count(*) FILTER (WHERE COALESCE(w.work, 'none') = '"+value+"')") {
			t.Errorf("no total for %s:\n%s", value, sql)
		}
	}
	for _, bad := range []string{"LIMIT", "ORDER BY"} {
		if strings.Contains(sql, bad) {
			t.Errorf("work count query holds %q:\n%s", bad, sql)
		}
	}
	sql, _ = workCountsIssuesQuery(scope, model.GitHubIssueFilter{State: model.GitHubIssueStateAll})
	if strings.Contains(sql, "gi.state = ") {
		t.Errorf("state all adds no state clause: %s", sql)
	}
}

// With nothing to look in there is nothing to ask: these pass a nil database.
func TestIssueRepository_EmptyScopeAndIDsAnswerWithoutAQuery(t *testing.T) {
	r, ctx, f := NewGitHubIssueRepository(nil), context.Background(), model.GitHubIssueFilter{}
	empty := model.GitHubIssueScope{ProjectID: uuid.New()}
	if issues, more, err := r.List(ctx, empty, f); err != nil || more || len(issues) != 0 {
		t.Errorf("List = %v, %v, %v", issues, more, err)
	}
	if c, err := r.Counts(ctx, empty, f); err != nil || c != (model.GitHubIssueCounts{}) {
		t.Errorf("Counts = %+v, %v", c, err)
	}
	if c, err := r.WorkCounts(ctx, empty, f); err != nil || c != (model.GitHubIssueWorkCounts{}) {
		t.Errorf("WorkCounts = %+v, %v", c, err)
	}
	if work, err := r.WorkByIssues(ctx, uuid.New(), nil); err != nil || len(work) != 0 {
		t.Errorf("WorkByIssues = %v, %v", work, err)
	}
	if items, err := r.ItemsByIssues(ctx, uuid.New(), nil); err != nil || len(items) != 0 {
		t.Errorf("ItemsByIssues = %v, %v", items, err)
	}
}

// columnCounter is a row whose Scan records how many destinations it got.
type columnCounter struct{ n int }

func (c *columnCounter) Scan(dest ...any) error {
	c.n = len(dest)
	return errors.New("counted")
}

func TestIssueColumns_MatchTheScan(t *testing.T) {
	for name, tt := range map[string]struct {
		cols     string
		withBody bool
	}{
		"list":   {githubIssueListColumns, false},
		"detail": {githubIssueColumns, true},
	} {
		var row columnCounter
		_, _ = scanGitHubIssue(&row, tt.withBody)
		if want := strings.Count(tt.cols, ",") + 1; row.n != want {
			t.Errorf("%s: the scan reads %d columns, the query selects %d", name, row.n, want)
		}
	}
}

func TestIssueFilterOptionQueries_Shape(t *testing.T) {
	for name, q := range map[string]string{"labels": issueLabelOptionsQuery, "assignees": issueAssigneeOptionsQuery} {
		for _, want := range []string{
			"gi.source_repository_id = ANY($1)", // only the caller's repositories
			"GROUP BY",                          // one row per name
			"ORDER BY count(*) DESC",            // the most used first, so the cap drops the rarest
			"LIMIT $2",
		} {
			if !strings.Contains(q, want) {
				t.Errorf("%s query lacks %q:\n%s", name, want, q)
			}
		}
	}
	if !strings.Contains(issueLabelOptionsQuery, "jsonb_array_elements(gi.labels)") ||
		!strings.Contains(issueAssigneeOptionsQuery, "jsonb_array_elements(gi.assignees)") {
		t.Error("each query must expand its own column")
	}
}

func TestIssueSearchNumber(t *testing.T) {
	for q, want := range map[string]struct {
		repo   string
		number int
	}{
		"214":             {"", 214},
		"#214":            {"", 214},
		"weaver#214":      {"weaver", 214},
		"acme/weaver#214": {"acme/weaver", 214},
	} {
		repo, number, ok := issueSearchNumber(q)
		if !ok || repo != want.repo || number != want.number {
			t.Errorf("issueSearchNumber(%q) = %q, %d, %v; want %q, %d, true", q, repo, number, ok, want.repo, want.number)
		}
	}
	for _, q := range []string{"", "#", "weaver#", "weaver#0", "weaver#2147483648", "weaver#x", "login 500"} {
		if repo, number, ok := issueSearchNumber(q); ok || repo != "" || number != 0 {
			t.Errorf("issueSearchNumber(%q) = %q, %d, %v; want \"\", 0, false", q, repo, number, ok)
		}
	}
}

// With no project in reach there is nothing to ask the database.
func TestGitHubIssueRepository_SearchFTS_NoProjects(t *testing.T) {
	results, err := NewGitHubIssueRepository(nil).SearchFTS(context.Background(), "214", nil, 20)
	if err != nil || results != nil {
		t.Fatalf("SearchFTS = %v, %v; want nothing", results, err)
	}
}
