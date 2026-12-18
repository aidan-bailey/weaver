package repository

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// The pull request queries run only against Postgres (see
// pull_request_db_test.go and scripts/pg-scratch.sh), so these pin the text
// the guarantees rest on: filter values reach the SQL only as bind arguments,
// the order and cursor are the keyset the pager walks, and the joins that
// carry the author and the repository.

func fullPullRequestFilter() (model.PullRequestFilter, uuid.UUID) {
	project, repo, item, cursor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	return model.PullRequestFilter{
		ProjectID:    project,
		State:        model.PullRequestClosed,
		RepositoryID: &repo,
		WorkItemID:   &item,
		Cursor:       &cursor,
		Limit:        20,
	}, project
}

func TestListPullRequestsQuery_Shape(t *testing.T) {
	f, project := fullPullRequestFilter()
	sql, args := listPullRequestsQuery(f)
	for _, want := range []string{
		"pr.project_id = $1",
		"pr.state = ",
		"pr.source_repository_id = ",
		"FROM pull_request_work_items l WHERE l.pull_request_id = pr.id AND l.work_item_id = ",
		"pr.id < ",
		"ORDER BY pr.id DESC",
		"deleted_at IS NULL",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("query lacks %q:\n%s", want, sql)
		}
	}
	wantArgs := []any{project, f.State, *f.RepositoryID, *f.WorkItemID, *f.Cursor, 21}
	if len(args) != len(wantArgs) {
		t.Fatalf("args = %v; want %v", args, wantArgs)
	}
	for i, w := range wantArgs {
		if args[i] != w {
			t.Errorf("args[%d] = %v; want %v", i, args[i], w)
		}
	}
	// The state is checked quoted: bare, "closed" is a substring of pr.closed_at.
	for _, v := range []string{project.String(), "'" + f.State + "'", f.RepositoryID.String(), f.WorkItemID.String(), f.Cursor.String()} {
		if strings.Contains(sql, v) {
			t.Errorf("filter value %q is in the SQL text", v)
		}
	}
}

func TestListPullRequestsQuery_NoFilters(t *testing.T) {
	sql, args := listPullRequestsQuery(model.PullRequestFilter{ProjectID: uuid.New()})
	for _, absent := range []string{"pr.state = ", "source_repository_id = ", "l.work_item_id", "pr.id <"} {
		if strings.Contains(sql, absent) {
			t.Errorf("an empty filter leaves %q in the query:\n%s", absent, sql)
		}
	}
	if len(args) != 2 || args[1] != model.DefaultPullRequestPageLimit+1 {
		t.Errorf("args = %v; want the project and the default limit + 1", args)
	}
}

func TestListPullRequestsQuery_LimitIsCapped(t *testing.T) {
	_, args := listPullRequestsQuery(model.PullRequestFilter{ProjectID: uuid.New(), Limit: 5000})
	if got := args[len(args)-1]; got != model.MaxPullRequestPageLimit+1 {
		t.Errorf("limit arg = %v; want %d", got, model.MaxPullRequestPageLimit+1)
	}
}

func TestPullRequestQueries_JoinAuthorAndRepo(t *testing.T) {
	f, _ := fullPullRequestFilter()
	list, _ := listPullRequestsQuery(f)
	for name, q := range map[string]string{"get": getPullRequestByNumberQuery, "open for session": openPullRequestForSessionQuery, "list": list} {
		for _, want := range []string{"LEFT JOIN users", "JOIN source_repositories"} {
			if !strings.Contains(q, want) {
				t.Errorf("%s query lacks %q", name, want)
			}
		}
	}
}

func TestPullRequestQueries_SelectGitHubColumns(t *testing.T) {
	requireAll(t, "pullRequestColumns", pullRequestColumns,
		"sr.provider",
		"pr.github_number", "pr.github_url", "pr.github_head", "pr.github_mergeable", "pr.github_mergeable_state",
		"pr.github_checked_base", "pr.github_updated_at", "pr.github_synced_at", "pr.github_error_key",
		"pr.github_error_detail", "pr.github_error_head", "pr.github_attempts", "pr.github_next_attempt_at")
}

// TestPullRequestGitHubWrites_Shape pins the clauses the GitHub columns' writes
// rest on; TestDB_PullRequest_* run them against the real table.
func TestPullRequestGitHubWrites_Shape(t *testing.T) {
	requireAll(t, "setPullRequestMergedQuery", setPullRequestMergedQuery,
		"state IN ('open', 'closed')", "closed_at = NULL", "closed_by = NULL", "COALESCE($3::timestamptz, now())")
	requireAll(t, "setPullRequestGitHubOpenedQuery", setPullRequestGitHubOpenedQuery,
		"github_number IS NULL AND state = 'open'", "github_error_key = NULL", "github_error_head = NULL")
	requireAll(t, "pullRequestUnnumberedQuery", pullRequestUnnumberedQuery, "id = $1 AND github_number IS NULL")
	requireAll(t, "setPullRequestGitHubErrorQuery", setPullRequestGitHubErrorQuery,
		"github_attempts = github_attempts + 1")
	requireAll(t, "recordPullRequestGitHubStateQuery", recordPullRequestGitHubStateQuery,
		"CASE WHEN $4::boolean THEN $5::boolean ELSE github_mergeable END", "github_synced_at = now()")
	requireAll(t, "listPullRequestsForGitHubSyncQuery", listPullRequestsForGitHubSyncQuery,
		"pr.state = 'open'", "pr.state = 'closed' AND pr.github_number IS NOT NULL AND pr.closed_at >= $2")
}

func TestPullRequestItemsQuery_FiltersDeletedItemsInTheJoin(t *testing.T) {
	if !strings.Contains(pullRequestItemsQuery, "wi.deleted_at IS NULL") || strings.Contains(pullRequestItemsQuery, "WHERE wi.deleted_at") {
		t.Errorf("the items query must filter deleted items in the ON clause:\n%s", pullRequestItemsQuery)
	}
	if !strings.Contains(pullRequestItemsQuery, "ORDER BY wi.item_number") {
		t.Errorf("the items query must order by item number:\n%s", pullRequestItemsQuery)
	}
}

func TestPullRequestEventsQuery_OrdersByID(t *testing.T) {
	if !strings.Contains(pullRequestEventsQuery, "LEFT JOIN users") || !strings.Contains(pullRequestEventsQuery, "ORDER BY e.id") {
		t.Errorf("the events query must join the actor and order by id:\n%s", pullRequestEventsQuery)
	}
}

func TestLatestPullRequestForSessionQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"pr.session_id = $1",
		"ORDER BY (pr.state = 'open') DESC, pr.created_at DESC, pr.id DESC",
		"LIMIT 1",
	} {
		if !strings.Contains(latestPullRequestForSessionQuery, want) {
			t.Errorf("the latest-for-session query lacks %q:\n%s", want, latestPullRequestForSessionQuery)
		}
	}
}

func TestOpenPullRequestsForFollowQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"pr.state = 'open'",
		"sr.deleted_at IS NULL",
		"JOIN project_source_repositories",
		"p.deleted_at IS NULL",
		"ORDER BY pr.source_repository_id, pr.id",
	} {
		if !strings.Contains(openPullRequestsForFollowQuery, want) {
			t.Errorf("the follow query lacks %q:\n%s", want, openPullRequestsForFollowQuery)
		}
	}
}

func TestPullRequestHeadWrites_AreConditional(t *testing.T) {
	for _, want := range []string{"state = 'open'", "head_commit IS NOT DISTINCT FROM $2::text", "COALESCE($4::text, merge_base)", "COALESCE(opened_commit, $3::text)", "branch_deleted_at = NULL"} {
		if !strings.Contains(recordPullRequestHeadQuery, want) {
			t.Errorf("the head query lacks %q:\n%s", want, recordPullRequestHeadQuery)
		}
	}
	for _, want := range []string{"branch_deleted_at = NULL", "state = 'open'", "branch_deleted_at IS NOT NULL", "head_commit IS NOT DISTINCT FROM $2::text"} {
		if !strings.Contains(clearPullRequestBranchDeletedQuery, want) {
			t.Errorf("the clear query lacks %q:\n%s", want, clearPullRequestBranchDeletedQuery)
		}
	}
	for _, want := range []string{"merge_base = $3::text", "state = 'open'", "merge_base IS NULL", "head_commit IS NOT DISTINCT FROM $2::text"} {
		if !strings.Contains(recordPullRequestMergeBaseQuery, want) {
			t.Errorf("the merge-base query lacks %q:\n%s", want, recordPullRequestMergeBaseQuery)
		}
	}
	for _, want := range []string{"state = 'open'", "branch_deleted_at IS NULL"} {
		if !strings.Contains(recordPullRequestBranchDeletedQuery, want) {
			t.Errorf("the branch-deleted query lacks %q:\n%s", want, recordPullRequestBranchDeletedQuery)
		}
	}
}

func TestPullRequestQueries_Branch(t *testing.T) {
	requireAll(t, "listPullRequestsForBranchQuery", listPullRequestsForBranchQuery,
		"pr.source_repository_id = $1 AND pr.head_branch = $2", "ORDER BY pr.created_at DESC, pr.id DESC")
	requireAll(t, "movePullRequestSessionQuery", movePullRequestSessionQuery,
		"SET session_id = $2", "WHERE id = $1 AND state = 'open'")
	if strings.Contains(movePullRequestSessionQuery, "updated_at") {
		t.Errorf("moving a pull request to a session must leave updated_at alone:\n%s", movePullRequestSessionQuery)
	}
}
