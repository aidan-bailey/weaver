package repository

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// latestForProjectQuery runs only against Postgres, which no Go test here
// reaches. This pins the shape that keeps it in step with LatestForItem: one
// row per item, the active session first, then the newest, and deleted items
// left out.
func TestLatestForProjectQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"DISTINCT ON (work_item_id)",
		"ORDER BY work_item_id, (ended_at IS NULL) DESC, created_at DESC",
		"project_id = $1 AND deleted_at IS NULL",
	} {
		if !strings.Contains(latestForProjectQuery, want) {
			t.Errorf("latestForProjectQuery lacks %q", want)
		}
	}
}

// TestActiveByAPIKeyQuery_Shape pins what the agent pull request route relies
// on: the key's own session, still running, in a live item and project.
func TestActiveByAPIKeyQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"api_key_id = $1",
		"ended_at IS NULL",
		"deleted_at IS NULL",
	} {
		if !strings.Contains(activeByAPIKeyQuery, want) {
			t.Errorf("activeByAPIKeyQuery lacks %q", want)
		}
	}
}

// TestActiveForProjectQuery_Shape pins what the Agents page relies on: active
// sessions only, the project's undeleted items, sessions whose repository was
// deleted kept (LEFT JOIN), and newest first.
func TestActiveForProjectQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"ls.ended_at IS NULL",
		"w.project_id = $1",
		"w.deleted_at IS NULL",
		"LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL",
		"ORDER BY ls.created_at DESC",
	} {
		if !strings.Contains(activeForProjectQuery, want) {
			t.Errorf("activeForProjectQuery lacks %q", want)
		}
	}
}

// TestActiveAcrossQuery_Shape pins the cross-project Agents list: active
// sessions only, on undeleted items of the scoped projects, sessions whose
// repository was deleted kept (LEFT JOIN), newest first with a keyset cursor
// read from the cursor session's own row, and the project selected so each
// row maps back to its namespace.
func TestActiveAcrossQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"ls.ended_at IS NULL",
		"w.project_id = ANY($1)",
		"w.deleted_at IS NULL",
		"LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL",
		"ORDER BY ls.created_at DESC, ls.id DESC",
		"w.project_id,",
		"(ls.created_at, ls.id) < (",
		"LIMIT $3",
	} {
		if !strings.Contains(activeAcrossQuery, want) {
			t.Errorf("activeAcrossQuery lacks %q", want)
		}
	}
}

// TestLatestAcrossQuery_Shape pins the All-level graph's list: one latest
// session per undeleted item (the active one, else the newest, as
// latestForProjectQuery picks it), ended ones kept, so the outer WHERE must
// not filter on ended_at.
func TestLatestAcrossQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"DISTINCT ON (s.work_item_id)",
		"(s.ended_at IS NULL) DESC",
		"wi.deleted_at IS NULL",
		"wi.project_id = ANY($1)",
		"LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL",
		"ORDER BY ls.created_at DESC, ls.id DESC",
		"(ls.created_at, ls.id) < (",
		"LIMIT $3",
	} {
		if !strings.Contains(latestAcrossQuery, want) {
			t.Errorf("latestAcrossQuery lacks %q", want)
		}
	}
	if strings.Contains(latestAcrossQuery, "ls.ended_at IS NULL AND") {
		t.Error("latestAcrossQuery filters on ls.ended_at, which would drop ended sessions")
	}
}

// TestNeedsYouForUserQuery_Shape pins what the Feed's Need yous rely on: active
// sessions only, on the user's assigned, undeleted items in undeleted projects
// they are a member of (any role that can read), only the sessions waiting on
// them (needs-you, or done and awaiting review), the namespace joined in, the
// repository kept when deleted (LEFT JOIN), and needs-you first, newest first.
// Go tests never reach Postgres, so the Feed's E2E runs this SQL for real.
func TestNeedsYouForUserQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"ls.ended_at IS NULL",
		"w.assignee_id = $1",
		"JOIN project_members pm ON pm.project_id = p.id AND pm.user_id = $1",
		"pm.role IN ('owner', 'admin', 'member', 'viewer')",
		"w.deleted_at IS NULL",
		"p.deleted_at IS NULL",
		"JOIN namespaces ns ON ns.id = p.namespace_id",
		"LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL",
		"(ls.session_group = 'needs_you' OR (ls.session_group = 'your_turn' AND ls.verdict = 'done'))",
		"ORDER BY (ls.session_group = 'needs_you' OR ls.close_requested_at IS NOT NULL) DESC, ls.created_at DESC",
	} {
		if !strings.Contains(needsYouForUserQuery, want) {
			t.Errorf("needsYouForUserQuery lacks %q", want)
		}
	}
}

// activeForUserQuery runs only against Postgres. This pins what the Agents
// dock's strip relies on: the user's active sessions on items assigned to
// them, closing ones kept, in projects they can read, waiting-on-you first,
// then oldest first.
func TestActiveForUserQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"ls.ended_at IS NULL",
		"w.assignee_id = $1",
		"JOIN project_members pm ON pm.project_id = p.id AND pm.user_id = $1",
		"pm.role IN ('owner', 'admin', 'member', 'viewer')",
		"w.deleted_at IS NULL",
		"p.deleted_at IS NULL",
		"JOIN namespaces ns ON ns.id = p.namespace_id",
		"LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL",
		"ORDER BY COALESCE(ls.session_group = 'needs_you', false) DESC, " +
			"COALESCE(ls.session_group = 'your_turn' AND ls.verdict = 'done', false) DESC, ls.created_at ASC, ls.id ASC",
	} {
		if !strings.Contains(activeForUserQuery, want) {
			t.Errorf("activeForUserQuery lacks %q", want)
		}
	}
	for _, unwanted := range []string{"close_requested_at IS NULL", "ls.session_group = 'needs_you' OR"} {
		if strings.Contains(activeForUserQuery, unwanted) {
			t.Errorf("activeForUserQuery has %q", unwanted)
		}
	}
}

// listArchivedForItemQuery runs only against Postgres. This pins what the
// archive list relies on: the item's ended sessions, only those that stored a
// zip or at least one chat, newest first.
func TestListArchivedForItemQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"work_item_id = $1",
		"ended_at IS NOT NULL",
		"archived_at IS NOT NULL OR EXISTS (SELECT 1 FROM loom_session_chats c WHERE c.loom_session_row_id = loom_sessions.id)",
		"ORDER BY created_at DESC",
	} {
		if !strings.Contains(listArchivedForItemQuery, want) {
			t.Errorf("listArchivedForItemQuery lacks %q", want)
		}
	}
}

// Open refuses a session whose branch is empty, so the Open dialog's list
// leaves one out as it does a session with no branch.
func TestListBranchedForItemQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"work_item_id = $1",
		"branch IS NOT NULL AND branch <> ''",
		"source_repository_id IS NOT NULL",
		"ORDER BY created_at DESC",
	} {
		if !strings.Contains(listBranchedForItemQuery, want) {
			t.Errorf("listBranchedForItemQuery lacks %q", want)
		}
	}
}

// A session being closed is already on its way out, so the Feed leaves it out, but for the one
// close that waits on a person: at wrapping_up, not skipped, its wrap-up sent by this close, and
// loom's status Prompting. This pins both branches of the exclusion and the order.
func TestNeedsYouQuery_ClosingTakenOnlyWhenWaitingOnAQuestion(t *testing.T) {
	for _, want := range []string{
		"(ls.close_requested_at IS NULL AND (ls.session_group = 'needs_you' OR (ls.session_group = 'your_turn' AND ls.verdict = 'done')))",
		"(ls.close_requested_at IS NOT NULL AND ls.close_step = 'wrapping_up' AND NOT ls.close_skip_wrap_up",
		"ls.close_wrap_up_sent_at >= ls.close_requested_at AND ls.status = 'Prompting')",
		"ORDER BY (ls.session_group = 'needs_you' OR ls.close_requested_at IS NOT NULL) DESC, ls.created_at DESC",
	} {
		if !strings.Contains(needsYouForUserQuery, want) {
			t.Errorf("needsYouForUserQuery lacks %q", want)
		}
	}
}

func TestLoomSessionColumns_IncludeModelEffort(t *testing.T) {
	for _, want := range []string{"model", "effort"} {
		if !strings.Contains(loomSessionColumns, ", "+want+",") {
			t.Errorf("loomSessionColumns lacks %q", want)
		}
	}
}

// Create runs only against Postgres; this pins that the insert writes the
// start's model, effort and env names beside the row's other fields.
func TestCreateLoomSessionQuery_WritesModelEffort(t *testing.T) {
	for _, want := range []string{"model, effort, env_names,", "queued_start_id, agent_id)", "$10, $11, $12)"} {
		if !strings.Contains(createLoomSessionQuery, want) {
			t.Errorf("createLoomSessionQuery lacks %q", want)
		}
	}
}

// status_since sits directly after wait_reason, where scanLoomSession reads it.
func TestLoomSessionColumns_IncludeStatusSince(t *testing.T) {
	if !strings.Contains(loomSessionColumns, "wait_reason, status_since, status_label") {
		t.Errorf("loomSessionColumns lacks status_since directly after wait_reason: %s", loomSessionColumns)
	}
}

// status_label sits directly after status_since, where scanLoomSession reads it, in the
// plain and the alias-qualified list alike.
func TestLoomSessionColumns_IncludeStatusLabel(t *testing.T) {
	if !strings.Contains(loomSessionColumns, "status_since, status_label, synced_at") {
		t.Errorf("loomSessionColumns lacks status_label directly after status_since: %s", loomSessionColumns)
	}
	if !strings.Contains(qualifiedLoomSessionColumns, "ls.status_since, ls.status_label, ls.synced_at") {
		t.Errorf("qualifiedLoomSessionColumns lacks ls.status_label directly after ls.status_since: %s", qualifiedLoomSessionColumns)
	}
}

// UpdateState writes loom's label in its one statement, empty as NULL, so a loom that sends
// none leaves nothing stale. The statement runs only against Postgres, so this pins its shape:
// the label is the statement's ninth parameter and UpdateState's last argument.
func TestUpdateState_WritesStatusLabel(t *testing.T) {
	if want := "status_label = NULLIF($9, '')"; !strings.Contains(updateLoomSessionStateQuery, want) {
		t.Errorf("updateLoomSessionStateQuery lacks %q:\n%s", want, updateLoomSessionStateQuery)
	}
	src, err := os.ReadFile("loom_session.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	start := strings.Index(text, "func (r *LoomSessionRepository) UpdateState(")
	if start < 0 {
		t.Fatal("UpdateState not found in loom_session.go")
	}
	body := text[start:]
	if end := strings.Index(body, "\n}\n"); end >= 0 {
		body = body[:end]
	}
	if want := "at.UTC(), since, st.Label)"; !strings.Contains(body, want) {
		t.Errorf("UpdateState lacks %q:\n%s", want, body)
	}
}

func TestLoomSessionColumns_IncludeClose(t *testing.T) {
	for _, want := range []string{
		"close_requested_at", "close_requested_by", "close_step", "close_error",
		"close_skip_jobs", "close_wrap_up_sent_at", "close_wrap_up_since", "close_skip_wrap_up",
		"close_prompt", "close_prompt_sent_at", "close_prompt_since", "archive_zip_key", "archive_zip_bytes", "archived_at",
		"queued_start_id", "pending_key_ids",
	} {
		if !strings.Contains(loomSessionColumns, want) {
			t.Errorf("loomSessionColumns lacks %q", want)
		}
	}
}

// The close-state writers run only against Postgres. This pins their guards:
// none touches an ended row, and all but FailClose need the close still
// requested, so a stale caller cannot revive or rewind a finished close.
func TestCloseWriters_GuardEndedAndRequested(t *testing.T) {
	src, err := os.ReadFile("loom_session.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	for _, fn := range []string{"SetCloseStep", "SetCloseError", "SetCloseSkipJobs", "SetWrapUpSent", "SetClosePromptSent", "SetCloseSkipWrapUp", "FailClose", "SetArchived"} {
		start := strings.Index(text, "func (r *LoomSessionRepository) "+fn+"(")
		if start < 0 {
			t.Fatalf("%s not found", fn)
		}
		body := text[start:]
		if end := strings.Index(body[1:], "\n}\n"); end >= 0 {
			body = body[:end+1]
		}
		if fn == "FailClose" {
			body += failCloseQuery // the statement lives in a constant
		}
		if !strings.Contains(body, "ended_at IS NULL") {
			t.Errorf("%s does not guard on ended_at IS NULL", fn)
		}
		if fn != "FailClose" && !strings.Contains(body, "close_requested_at IS NOT NULL") {
			t.Errorf("%s does not guard on close_requested_at IS NOT NULL", fn)
		}
	}
}

// EndGone decides the final step in SQL from the stored archived_at.
func TestEndGoneQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"close_step = CASE WHEN archived_at IS NOT NULL THEN 'closed' ELSE 'failed' END",
		"close_error = CASE WHEN archived_at IS NOT NULL THEN NULL ELSE 'agent_session_gone' END",
		"api_key_id = NULL",
		"pending_key_ids = '{}'",
		"WHERE id = $1 AND ended_at IS NULL",
	} {
		if !strings.Contains(endGoneQuery, want) {
			t.Errorf("endGoneQuery lacks %q", want)
		}
	}
}

// The ending writers empty pending_key_ids with the key, so a session that has
// ended never keeps a key a retry would try to revoke. They run only against
// Postgres; TestDB_LoomSession_MarkAndPendingKeys covers End.
func TestEndingWriters_ClearPendingKeys(t *testing.T) {
	for _, fn := range []string{"End", "EndClose"} {
		if body := funcBody(t, fn); !strings.Contains(body, "pending_key_ids = '{}'") {
			t.Errorf("%s does not empty pending_key_ids", fn)
		}
	}
}

func TestQueuedStartSessionQueries_Shape(t *testing.T) {
	for q, wants := range map[string][]string{
		getByQueuedStartQuery: {"WHERE queued_start_id = $1", "ORDER BY created_at DESC", "LIMIT 1"},
		listUnconfirmedQuery: {"queued_start_id IS NOT NULL", "loom_session_id IS NULL", "ended_at IS NULL",
			"ORDER BY created_at, id", "LIMIT $1"},
		addPendingKeyQuery:     {"WHERE id = $1 AND ended_at IS NULL", "NOT ($2::uuid = ANY(pending_key_ids))"},
		removePendingKeyQuery:  {"array_remove(pending_key_ids, $2::uuid)", "WHERE id = $1"},
		loomSessionIDHeldQuery: {"SELECT EXISTS", "loom_session_id = $1 AND id <> $2"},
	} {
		for _, w := range wants {
			if !strings.Contains(q, w) {
				t.Errorf("query lacks %q:\n%s", w, q)
			}
		}
	}
}

// RequestClose writes the wrap-up's skip flag from its argument, in the same
// statement that starts the close, and keeps what was sent, so a retried close
// does not ask the agent to wrap up twice.
func TestRequestClose_WritesSkipWrapUpKeepsSent(t *testing.T) {
	src, err := os.ReadFile("loom_session.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	start := strings.Index(text, "func (r *LoomSessionRepository) RequestClose(")
	if start < 0 {
		t.Fatal("RequestClose not found")
	}
	body := text[start:]
	if end := strings.Index(body[1:], "\n}\n"); end >= 0 {
		body = body[:end+1]
	}
	if !strings.Contains(body, "close_skip_wrap_up = $7") || !strings.Contains(body, "skipWrapUp") {
		t.Error("RequestClose must assign close_skip_wrap_up from its skipWrapUp parameter")
	}
	if strings.Contains(body, "close_skip_wrap_up = false") {
		t.Error("RequestClose must not hard-code close_skip_wrap_up")
	}
	if !strings.Contains(body, "model.LoomCloseStepWrappingUp") {
		t.Error("RequestClose must start the close at the wrapping_up step")
	}
	for _, not := range []string{"close_wrap_up_sent_at", "close_wrap_up_since"} {
		if strings.Contains(body, not) {
			t.Errorf("RequestClose must leave %s untouched", not)
		}
	}
}

// funcBody returns the source of the named LoomSessionRepository method.
func funcBody(t *testing.T, name string) string {
	t.Helper()
	src, err := os.ReadFile("loom_session.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	start := strings.Index(text, "func (r *LoomSessionRepository) "+name+"(")
	if start < 0 {
		t.Fatalf("%s not found", name)
	}
	body := text[start:]
	if end := strings.Index(body[1:], "\n}\n"); end >= 0 {
		body = body[:end+1]
	}
	return body
}

// RequestClose stores the close's final prompt. A new prompt clears what an earlier
// close sent, so it is always sent; no prompt (a person's Close) keeps it for 122.
func TestRequestClose_WritesClosePrompt(t *testing.T) {
	body := funcBody(t, "RequestClose")
	for _, want := range []string{
		"close_prompt = $5",
		"close_prompt_sent_at = CASE WHEN $6 THEN NULL ELSE close_prompt_sent_at END",
		"close_prompt_since = CASE WHEN $6 THEN NULL ELSE close_prompt_since END",
		"prompt != nil",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("RequestClose lacks %q", want)
		}
	}
}

func TestSetClosePromptSent_Query(t *testing.T) {
	body := funcBody(t, "SetClosePromptSent")
	if want := "close_prompt_sent_at = $2, close_prompt_since = NULLIF($3, '')"; !strings.Contains(body, want) {
		t.Errorf("SetClosePromptSent lacks %q", want)
	}
}

// loomSessionColumns is the list every session read selects and scanLoomSession
// scans in order. The test compares it with a copy kept here, so a column is
// added to the list, and at the same place in scanLoomSession's Scan, in one
// change that updates this copy too; it does not read the Scan itself.
func TestLoomSessionColumns_ListIsPinnedInOrder(t *testing.T) {
	want := []string{
		"id", "work_item_id", "source_repository_id", "loom_workspace", "loom_session_id", "title", "model", "effort",
		"started_by", "api_key_id", "status", "session_group", "verdict", "wait_reason", "status_since", "status_label", "synced_at", "sync_error", "ended_at",
		"close_requested_at", "close_requested_by", "close_step", "close_error", "close_skip_jobs",
		"close_wrap_up_sent_at", "close_wrap_up_since", "close_skip_wrap_up",
		"close_prompt", "close_prompt_sent_at", "close_prompt_since", "archive_zip_key", "archive_zip_bytes", "archived_at",
		"queued_start_id", "pending_key_ids", "usage", "branch", "merged_at", "merge_commit",
		"head_commit", "ahead", "ahead_head", "pr_number", "pr_url",
		"landed_base", "landed_head", "landed_at", "pushed_at", "pushed_head",
		"loom_push_head", "loom_push_at", "loom_push_error", "loom_push_error_at", "agent_id", "created_at", "updated_at",
	}
	var got []string
	for _, c := range strings.Split(loomSessionColumns, ",") {
		got = append(got, strings.TrimSpace(c))
	}
	if !slices.Equal(got, want) {
		t.Errorf("loomSessionColumns = %q, want %q", got, want)
	}
}

// SetBranch runs only against Postgres (TestDB_SetBranch_StoresOnce runs it); this pins that
// the write never replaces a stored branch.
func TestSetBranchQuery_Shape(t *testing.T) {
	for _, want := range []string{"SET branch = $2", "WHERE id = $1 AND branch IS NULL", "updated_at = now()"} {
		if !strings.Contains(setBranchQuery, want) {
			t.Errorf("setBranchQuery lacks %q", want)
		}
	}
	if !strings.Contains(loomSessionColumns, "branch, merged_at, merge_commit") {
		t.Errorf("loomSessionColumns lacks branch, merged_at, merge_commit: %s", loomSessionColumns)
	}
}

// PendingMerges and SetMerged run only against Postgres (TestDB_PendingMerges_AndSetMergedOnce
// runs them); these pin the filters that keep a merged, branchless or deleted-repository
// session out of the scan and keep the first merge in place.
func TestPendingMergesQuery_Shape(t *testing.T) {
	for _, want := range []string{"merged_at IS NULL", "branch IS NOT NULL", "ended_at > $1", "sr.deleted_at IS NULL"} {
		if !strings.Contains(pendingMergesQuery, want) {
			t.Errorf("pendingMergesQuery lacks %q", want)
		}
	}
}

func TestSetMergedQuery_Shape(t *testing.T) {
	if !strings.Contains(setMergedQuery, "merged_at IS NULL") {
		t.Errorf("setMergedQuery lacks %q", "merged_at IS NULL")
	}
}

// SetUsage runs only against Postgres; this pins that it writes JSONB to an
// active row and never touches an ended one.
func TestSetUsageQuery_Shape(t *testing.T) {
	for _, want := range []string{"SET usage = $2::jsonb", "WHERE id = $1 AND ended_at IS NULL", "updated_at = now()", "$3::timestamptz IS NULL", "<= $3::timestamptz",
		// A stored at of year 0, an offset past 15:59 or a day its month lacks
		// is replaced, never cast.
		`^(000[1-9]|00[1-9]\d|0[1-9]\d\d|[1-9]\d{3})-`, `(Z|[+-](0\d|1[0-5]):[0-5]\d)$`, "make_date("} {
		if !strings.Contains(setUsageQuery, want) {
			t.Errorf("setUsageQuery lacks %q", want)
		}
	}
}

// An at Postgres could fail to cast never reaches the query or the store: an
// at Go reads as a time of years 1 to 9999 in UTC is stored and compared in
// UTC, and any other is stored as "" and compared as none.
func TestUsageForStore(t *testing.T) {
	for _, tc := range []struct{ name, at, wantAt string }{
		{"Z", "2026-12-14T10:00:00Z", "2026-12-14T10:00:00Z"},
		{"zero offset", "2026-12-14T10:10:00+00:00", "2026-12-14T10:10:00Z"},
		{"fraction", "2026-12-14T10:00:00.5Z", "2026-12-14T10:00:00.5Z"},
		{"an offset past Postgres' 15:59", "2026-12-14T10:00:00+20:00", "2026-12-13T14:00:00Z"},
		{"year 0", "0000-01-01T00:00:00Z", ""},
		{"year 0 in UTC", "0001-01-01T00:00:00+01:00", ""},
		{"no such day", "2026-02-30T00:00:00Z", ""},
		{"not a time", "yesterday", ""},
		{"empty", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &model.LoomSessionUsage{USD: 1.5, At: tc.at}
			stored, at := usageForStore(u)
			if stored.At != tc.wantAt || stored.USD != 1.5 {
				t.Errorf("stored = %+v, want at %q and usd 1.5", stored, tc.wantAt)
			}
			if u.At != tc.at {
				t.Errorf("the block given was changed: at = %q", u.At)
			}
			switch {
			case tc.wantAt == "" && at != nil:
				t.Errorf("at = %v, want none", at)
			case tc.wantAt != "" && (at == nil || at.Location() != time.UTC || at.Format(time.RFC3339Nano) != tc.wantAt):
				t.Errorf("at = %v, want %s in UTC", at, tc.wantAt)
			}
		})
	}
}

// A nil usage must not reach the database (a nil db would panic if it ran a query).
func TestSetUsage_NilDoesNothing(t *testing.T) {
	if err := (&LoomSessionRepository{}).SetUsage(context.Background(), uuid.New(), nil); err != nil {
		t.Fatalf("SetUsage(nil) = %v, want nil", err)
	}
}

func TestDecodeUsage(t *testing.T) {
	for _, raw := range [][]byte{nil, []byte("null"), []byte(" null\n")} {
		if u, err := decodeUsage(raw); err != nil || u != nil {
			t.Errorf("decodeUsage(%q) = %v, %v; want nil, nil", raw, u, err)
		}
	}
	u, err := decodeUsage([]byte(`{"account":"work","usd":1.5}`))
	if err != nil || u == nil || u.Account != "work" || u.USD != 1.5 {
		t.Errorf("decodeUsage(object) = %+v, %v", u, err)
	}
	if _, err := decodeUsage([]byte(`{`)); err == nil {
		t.Error("decodeUsage(bad JSON) returned no error")
	}
}

func TestLoomSessionColumns_IncludeBranch(t *testing.T) {
	for _, want := range []string{"branch", "head_commit", "ahead", "ahead_head", "pr_number", "pr_url",
		"landed_base", "landed_head", "landed_at", "pushed_at", "pushed_head"} {
		if !strings.Contains(loomSessionColumns, want) {
			t.Errorf("loomSessionColumns lacks %q", want)
		}
	}
}

var loomPushColumns = []string{"loom_push_head", "loom_push_at", "loom_push_error", "loom_push_error_at"}

func TestLoomSessionColumns_IncludeLoomPush(t *testing.T) {
	for _, want := range loomPushColumns {
		if !strings.Contains(loomSessionColumns, want) {
			t.Errorf("loomSessionColumns lacks %q", want)
		}
	}
}

// SetWhereabouts returns loom's push block as stored, so the service can tell a new pushed head.
func TestSetWhereaboutsQuery_ReturnsLoomPush(t *testing.T) {
	_, returning, ok := strings.Cut(setWhereaboutsQuery, "RETURNING")
	if !ok {
		t.Fatalf("setWhereaboutsQuery has no RETURNING: %s", setWhereaboutsQuery)
	}
	for _, want := range loomPushColumns {
		if !strings.Contains(returning, want) {
			t.Errorf("setWhereaboutsQuery's RETURNING lacks %q: %s", want, returning)
		}
	}
}

// The whereabouts writers run only against Postgres; this pins that none
// touches an ended row.
func TestSetWhereaboutsQuery_GuardsEnded(t *testing.T) {
	if !strings.Contains(setWhereaboutsQuery, "ended_at IS NULL") {
		t.Errorf("setWhereaboutsQuery lacks the ended_at guard: %s", setWhereaboutsQuery)
	}
}

// The branch is main's write-once column: the whereabouts write never touches it.
func TestSetWhereaboutsQuery_LeavesBranch(t *testing.T) {
	if strings.Contains(setWhereaboutsQuery, "branch") {
		t.Errorf("setWhereaboutsQuery writes or returns branch: %s", setWhereaboutsQuery)
	}
}

func TestSetLandedQuery_GuardsEnded(t *testing.T) {
	if !strings.Contains(setLandedQuery, "ended_at IS NULL") {
		t.Errorf("setLandedQuery lacks the ended_at guard: %s", setLandedQuery)
	}
}

func TestSetPushedQuery_GuardsEnded(t *testing.T) {
	if !strings.Contains(setPushedQuery, "ended_at IS NULL") {
		t.Errorf("setPushedQuery lacks the ended_at guard: %s", setPushedQuery)
	}
}

// TestLoomSessionAgentColumn_Shape pins that the session's agent is read last
// among its own columns (the joined queries append theirs after them) and
// written by the insert. A read of the column anywhere else breaks every
// scanner that appends joined columns.
func TestLoomSessionAgentColumn_Shape(t *testing.T) {
	if !strings.HasSuffix(loomSessionColumns, "agent_id, created_at, updated_at") {
		t.Errorf("loomSessionColumns does not end with agent_id, created_at, updated_at: %s", loomSessionColumns)
	}
	if !strings.Contains(qualifiedLoomSessionColumns, "ls.agent_id, ls.created_at") {
		t.Errorf("qualifiedLoomSessionColumns lacks ls.agent_id before ls.created_at: %s", qualifiedLoomSessionColumns)
	}
	if !strings.Contains(createLoomSessionQuery, "queued_start_id, agent_id)") {
		t.Errorf("createLoomSessionQuery does not insert agent_id: %s", createLoomSessionQuery)
	}
}
