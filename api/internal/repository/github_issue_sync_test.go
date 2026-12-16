package repository

import (
	"strings"
	"testing"
)

// The issue sync queries run only against Postgres, which no Go test here
// reaches (see loom_session_test.go), and every method body is a query plus a
// scan, so these pin the clauses the guarantees rest on: the wanted
// predicate, the lease and its token, the cursors a failure must keep, and
// the keys an upsert must not rewrite. The methods themselves are covered by
// the E2E suite, whose stack runs a real database.

func TestIssueQueries_UseWantedPredicate(t *testing.T) {
	for name, q := range map[string]string{
		"issueClaimDueQuery":    issueClaimDueQuery,
		"issueRequestSyncQuery": issueRequestSyncQuery,
	} {
		for _, want := range []string{wantedJoin, "sr.deleted_at IS NULL", "sr.provider = 'github'"} {
			if !strings.Contains(q, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
	}
}

func TestIssueClaimDueQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"github_issue_syncs.lease_until IS NULL OR github_issue_syncs.lease_until < now()",
		"s.lease_until IS NULL OR s.lease_until < now()",
		"s.sync_requested_at > s.last_attempt_at",
		"NOT s.caught_up AND s.status <> 'error'",
		"CASE WHEN s.anonymous THEN $2 ELSE $1 END",
		"NULLS FIRST",
		"LIMIT 1\n\tFOR NO KEY UPDATE OF sr SKIP LOCKED",
		"last_attempt_at = now()",
		// Requested syncs first.
		"ORDER BY (s.sync_requested_at IS NOT NULL AND (s.last_attempt_at IS NULL OR s.sync_requested_at > s.last_attempt_at)) DESC",
	} {
		if !strings.Contains(issueClaimDueQuery, want) {
			t.Errorf("issueClaimDueQuery lacks %q", want)
		}
	}
}

func TestIssueClaimDueQuery_AnonymousGate(t *testing.T) {
	if want := "($3 OR NOT COALESCE(s.anonymous, false))"; !strings.Contains(issueClaimDueQuery, want) {
		t.Errorf("issueClaimDueQuery lacks %q", want)
	}
}

func TestIssueWriteQueries_CheckToken(t *testing.T) {
	for name, q := range map[string]string{
		"issueSaveProgressQuery": issueSaveProgressQuery,
		"issueRecordOKQuery":     issueRecordOKQuery,
		"issueRecordErrorQuery":  issueRecordErrorQuery,
	} {
		if !strings.Contains(q, "lease_token = $2") {
			t.Errorf("%s does not check the lease token", name)
		}
	}
	for name, q := range map[string]string{"issueRecordOKQuery": issueRecordOKQuery, "issueRecordErrorQuery": issueRecordErrorQuery} {
		if !strings.Contains(q, "lease_token = NULL") || !strings.Contains(q, "lease_until = NULL") {
			t.Errorf("%s does not clear the lease", name)
		}
	}
}

func TestIssueSaveProgressQuery_StoresEmptyETagsAsNull(t *testing.T) {
	for _, want := range []string{"issues_etag = NULLIF($5, '')", "comments_etag = NULLIF($6, '')"} {
		if !strings.Contains(issueSaveProgressQuery, want) {
			t.Errorf("issueSaveProgressQuery lacks %q", want)
		}
	}
}

func TestIssueRecordErrorQuery_KeepsProgress(t *testing.T) {
	for _, kept := range []string{"issues_cursor", "comments_cursor", "last_synced_at"} {
		if strings.Contains(issueRecordErrorQuery, kept) {
			t.Errorf("issueRecordErrorQuery overwrites %s; a failure must keep the progress", kept)
		}
	}
}

func TestUpsertIssueQuery_KeepsIdentity(t *testing.T) {
	const conflict = "ON CONFLICT (source_repository_id, number)"
	_, update, ok := strings.Cut(upsertIssueQuery, conflict)
	if !ok {
		t.Fatalf("upsertIssueQuery lacks %q", conflict)
	}
	for _, rewritten := range []string{"id = EXCLUDED.id", "thread_synced_at"} {
		if strings.Contains(update, rewritten) {
			t.Errorf("upsertIssueQuery's DO UPDATE rewrites %q", rewritten)
		}
	}
	if !strings.Contains(update, "updated_at = now()") {
		t.Error("upsertIssueQuery does not touch updated_at, which has no trigger")
	}
}

func TestUpsertCommentQuery_NeedsIssueRow(t *testing.T) {
	for _, want := range []string{"FROM github_issues gi", "ON CONFLICT (source_repository_id, github_id)", "gi.source_repository_id = $1", "gi.number = $2"} {
		if !strings.Contains(upsertCommentQuery, want) {
			t.Errorf("upsertCommentQuery lacks %q", want)
		}
	}
}

func TestListDriftedIssuesQuery_ChecksOncePerVersion(t *testing.T) {
	if want := "gi.thread_synced_at IS NULL OR gi.thread_synced_at < gi.github_updated_at"; !strings.Contains(listDriftedIssuesQuery, want) {
		t.Errorf("listDriftedIssuesQuery lacks %q", want)
	}
}

func TestListDriftedIssuesQuery_ReturnsTheCommentCount(t *testing.T) {
	// The worker sizes each thread from GitHub's count before fetching it.
	if want := "SELECT gi.number, gi.comment_count FROM"; !strings.Contains(listDriftedIssuesQuery, want) {
		t.Errorf("listDriftedIssuesQuery lacks %q", want)
	}
}

func TestReplaceThreadQueries_KeepSyncMarkInStep(t *testing.T) {
	if !strings.Contains(replaceThreadMarkQuery, "thread_synced_at = github_updated_at") {
		t.Error("replaceThreadMarkQuery does not stamp thread_synced_at from github_updated_at")
	}
}

func TestReplaceThreadQueries_KeepSurvivingComments(t *testing.T) {
	// Comment IDs are in the API: the replace deletes only the comments GitHub
	// no longer lists and upserts the rest, which keeps their rows and IDs.
	for _, want := range []string{
		"gi.source_repository_id = $1 AND gi.number = $2 AND c.issue_id = gi.id",
		"NOT (c.github_id = ANY($3))",
	} {
		if !strings.Contains(replaceThreadDeleteQuery, want) {
			t.Errorf("replaceThreadDeleteQuery lacks %q", want)
		}
	}
	if !strings.Contains(upsertCommentQuery, "ON CONFLICT (source_repository_id, github_id) DO UPDATE") {
		t.Error("upsertCommentQuery does not update a stored comment in place")
	}
}

func TestIssueMarkThreadSyncedQuery_KeepsComments(t *testing.T) {
	if want := "thread_synced_at = github_updated_at"; !strings.Contains(issueMarkThreadSyncedQuery, want) {
		t.Errorf("issueMarkThreadSyncedQuery lacks %q", want)
	}
	if strings.Contains(strings.ToUpper(issueMarkThreadSyncedQuery), "DELETE") {
		t.Error("issueMarkThreadSyncedQuery deletes: it must keep the stored comments")
	}
}

func TestIssuePruneQuery_OnlyDeletedRepositories(t *testing.T) {
	if !strings.Contains(issuePruneQuery, "sr.deleted_at IS NOT NULL") {
		t.Error("issuePruneQuery does not require a deleted repository")
	}
	if !strings.Contains(issuePruneQuery, "s.lease_until IS NULL OR s.lease_until < now()") {
		t.Error("issuePruneQuery does not skip a leased repository")
	}
	if strings.Contains(issuePruneQuery, "project_source_repositories") {
		t.Error("issuePruneQuery looks at project assignments; an unassigned repository keeps its copy")
	}
}

func TestIssueRequestSyncQuery_RespectsMinAge(t *testing.T) {
	if want := "make_interval(secs => $2)"; !strings.Contains(issueRequestSyncQuery, want) {
		t.Errorf("issueRequestSyncQuery lacks %q", want)
	}
}

func TestIssueSyncStatesQuery_FiltersDeleted(t *testing.T) {
	if !strings.Contains(issueSyncStatesQuery, "sr.deleted_at IS NULL") {
		t.Error("issueSyncStatesQuery does not filter deleted repositories")
	}
}
