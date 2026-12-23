package repository

// The tests in this file need Postgres: they are TestDB_* tests, which
// `go test` skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs.

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// issueWorkWorld is an issueLinkWorld whose repository beta is assigned to P1
// and P2 and holds no issues yet, with a workflow on both projects: "open"
// (todo), "doing" (in_progress), "done" (done) and "dropped" (cancelled).
type issueWorkWorld struct {
	issueLinkWorld
	db     *sql.DB
	issues *GitHubIssueRepository
	number int // the last item number used
}

func seedIssueWorkWorld(t *testing.T) *issueWorkWorld {
	t.Helper()
	db, links := seedIssueLinkWorld(t)
	w := &issueWorkWorld{issueLinkWorld: links, db: db, issues: NewGitHubIssueRepository(db), number: 100}
	runSQL(t, db, `INSERT INTO project_source_repositories (project_id, source_repository_id) VALUES ($1, $2)`, w.P2, w.Beta)
	runSQL(t, db, `DELETE FROM github_issues WHERE source_repository_id = $1`, w.Beta)
	var workflow uuid.UUID
	if err := db.QueryRow(`INSERT INTO workflows (name) VALUES ('issue work') RETURNING id`).Scan(&workflow); err != nil {
		t.Fatalf("seeding a workflow: %v", err)
	}
	for i, s := range [][2]string{{"open", "todo"}, {"doing", "in_progress"}, {"done", "done"}, {"dropped", "cancelled"}} {
		runSQL(t, db, `INSERT INTO workflow_statuses (workflow_id, name, display_name, category, position) VALUES ($1, $2, $2, $3, $4)`,
			workflow, s[0], s[1], i)
	}
	runSQL(t, db, `UPDATE projects SET default_workflow_id = $1 WHERE id IN ($2, $3)`, workflow, w.P1, w.P2)
	return w
}

// issue adds an issue to beta.
func (w *issueWorkWorld) issue(t *testing.T, number int, state string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := w.db.QueryRow(`INSERT INTO github_issues (source_repository_id, github_id, number, title, state, html_url,
			github_created_at, github_updated_at)
		VALUES ($1, $2::int, $2::int, 'an issue', $3, 'https://github.com/acme/beta/issues/1', now(), now()) RETURNING id`,
		w.Beta, number, state).Scan(&id); err != nil {
		t.Fatalf("seeding issue %d: %v", number, err)
	}
	return id
}

// item adds an item of the project in the status and links it to the issue.
func (w *issueWorkWorld) item(t *testing.T, projectID uuid.UUID, status string, issueID uuid.UUID) (uuid.UUID, int) {
	t.Helper()
	w.number++
	var id uuid.UUID
	if err := w.db.QueryRow(`INSERT INTO work_items (project_id, item_number, display_id, type, title, status, reporter_id)
		VALUES ($1, $2::int, 'X-' || $2::text, 'task', 'item ' || $2::text, $3, $4) RETURNING id`,
		projectID, w.number, status, w.User).Scan(&id); err != nil {
		t.Fatalf("seeding an item: %v", err)
	}
	if _, err := w.r.Link(context.Background(), id, issueID, w.User); err != nil {
		t.Fatalf("Link: %v", err)
	}
	return id, w.number
}

func (w *issueWorkWorld) deleteItem(t *testing.T, id uuid.UUID) {
	t.Helper()
	runSQL(t, w.db, `UPDATE work_items SET deleted_at = now() WHERE id = $1`, id)
}

func TestDB_IssueWork(t *testing.T) {
	w := seedIssueWorkWorld(t)
	ctx := context.Background()
	p1 := model.GitHubIssueScope{ProjectID: w.P1, RepoIDs: []uuid.UUID{w.Beta}}

	type row struct {
		name  string
		state string
		p1    []string // statuses of P1's linked items
		p2    []string // statuses of P2's linked items
		gone  []string // statuses of P1's linked items that are then deleted
		want  string
		id    uuid.UUID
	}
	rows := []*row{
		{name: "no link", state: "open", want: "none"},
		{name: "P1 cancelled only", state: "open", p1: []string{"dropped"}, want: "none"},
		{name: "P1 item soft-deleted", state: "open", gone: []string{"open"}, want: "none"},
		{name: "P2 in_progress only", state: "open", p2: []string{"doing"}, want: "none"},
		{name: "P1 todo + done", state: "closed", p1: []string{"open", "done"}, want: "todo"},
		{name: "P1 in_progress + done", state: "open", p1: []string{"doing", "done"}, want: "in_progress"},
		{name: "P1 done", state: "closed", p1: []string{"done"}, want: "done"},
		{name: "P1 done + cancelled", state: "open", p1: []string{"done", "dropped"}, want: "done"},
		{name: "P1 status in no workflow", state: "open", p1: []string{"mystery"}, want: "todo"},
		{name: "P1 done + P2 todo", state: "open", p1: []string{"done"}, p2: []string{"open"}, want: "done"},
	}
	var all []uuid.UUID
	for i, r := range rows {
		r.id = w.issue(t, i+1, r.state)
		all = append(all, r.id)
		for _, s := range r.p1 {
			w.item(t, w.P1, s, r.id)
		}
		for _, s := range r.p2 {
			w.item(t, w.P2, s, r.id)
		}
		for _, s := range r.gone {
			id, _ := w.item(t, w.P1, s, r.id)
			w.deleteItem(t, id)
		}
	}

	work, err := w.issues.WorkByIssues(ctx, w.P1, all)
	if err != nil {
		t.Fatalf("WorkByIssues: %v", err)
	}
	for _, r := range rows {
		if got := work[r.id]; got != r.want {
			t.Errorf("%s: work = %q, want %q", r.name, got, r.want)
		}
	}
	other, err := w.issues.WorkByIssues(ctx, w.P2, []uuid.UUID{rows[3].id})
	if err != nil || other[rows[3].id] != "in_progress" {
		t.Errorf("for P2: work = %q, err %v; want in_progress", other[rows[3].id], err)
	}

	listed := func(value string) []string {
		t.Helper()
		issues, _, err := w.issues.List(ctx, p1, model.GitHubIssueFilter{State: model.GitHubIssueStateAll, Work: value})
		if err != nil {
			t.Fatalf("List work %q: %v", value, err)
		}
		ids := make([]uuid.UUID, len(issues))
		for i, issue := range issues {
			ids[i] = issue.ID
		}
		return sortedIDs(ids)
	}
	for _, value := range []string{"", "none", "todo", "in_progress", "done"} {
		var want []uuid.UUID
		for _, r := range rows {
			if value == "" || r.want == value {
				want = append(want, r.id)
			}
		}
		if got := listed(value); !slices.Equal(got, sortedIDs(want)) {
			t.Errorf("List work %q = %v, want %v", value, got, sortedIDs(want))
		}
	}

	for state, want := range map[string]model.GitHubIssueWorkCounts{
		"":                           {None: 4, Todo: 1, InProgress: 1, Done: 2},
		model.GitHubIssueStateOpen:   {None: 4, Todo: 1, InProgress: 1, Done: 2},
		model.GitHubIssueStateClosed: {Todo: 1, Done: 1},
		model.GitHubIssueStateAll:    {None: 4, Todo: 2, InProgress: 1, Done: 3},
	} {
		// The work filter must not narrow its own totals.
		got, err := w.issues.WorkCounts(ctx, p1, model.GitHubIssueFilter{State: state, Work: "done"})
		if err != nil {
			t.Fatalf("WorkCounts: %v", err)
		}
		if got != want {
			t.Errorf("WorkCounts state %q = %+v, want %+v", state, got, want)
		}
	}

	for value, want := range map[string]model.GitHubIssueCounts{
		"":     {Open: 8, Closed: 2},
		"todo": {Open: 1, Closed: 1},
		"none": {Open: 4},
	} {
		got, err := w.issues.Counts(ctx, p1, model.GitHubIssueFilter{Work: value, State: "closed"})
		if err != nil {
			t.Fatalf("Counts: %v", err)
		}
		if got != want {
			t.Errorf("Counts work %q = %+v, want %+v", value, got, want)
		}
	}
}

func TestDB_IssueItems(t *testing.T) {
	w := seedIssueWorkWorld(t)
	ctx := context.Background()
	linked, other, bare := w.issue(t, 1, "open"), w.issue(t, 2, "open"), w.issue(t, 3, "open")
	_, second := w.item(t, w.P1, "doing", other)
	_, first := w.item(t, w.P1, "dropped", linked)
	gone, _ := w.item(t, w.P1, "open", linked)
	w.item(t, w.P2, "open", linked)
	_, last := w.item(t, w.P1, "mystery", linked)
	w.deleteItem(t, gone)

	got, err := w.issues.ItemsByIssues(ctx, w.P1, []uuid.UUID{linked, other, bare})
	if err != nil {
		t.Fatalf("ItemsByIssues: %v", err)
	}
	item := func(n int, status, category string) model.GitHubIssueItem {
		return model.GitHubIssueItem{
			ItemNumber: n, DisplayID: fmt.Sprintf("P1-%d", n), Title: fmt.Sprintf("item %d", n),
			Status: status, Category: category,
		}
	}
	want := []model.GitHubIssueItem{item(first, "dropped", "cancelled"), item(last, "mystery", "")}
	if !slices.Equal(got[linked], want) {
		t.Errorf("items = %+v, want %+v", got[linked], want)
	}
	if want := []model.GitHubIssueItem{item(second, "doing", "in_progress")}; !slices.Equal(got[other], want) {
		t.Errorf("items of the other issue = %+v, want %+v", got[other], want)
	}
	if len(got[bare]) != 0 {
		t.Errorf("an issue with no item has %+v", got[bare])
	}
}

func TestDB_SearchFTS_GitHubIssues(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	ctx := context.Background()
	issues := NewGitHubIssueRepository(db)
	// P2 is made the project that sorts first by key, so "the first key" is
	// not also the first project made.
	a, b := w.P2, w.P1
	runSQL(t, db, `UPDATE projects SET key = 'AAA' WHERE id = $1`, a)
	runSQL(t, db, `UPDATE projects SET key = 'BBB' WHERE id = $1`, b)

	insert := func(query string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := db.QueryRow(query, args...).Scan(&id); err != nil {
			t.Fatalf("seeding (%s): %v", query, err)
		}
		return id
	}
	// repo adds a repository and assigns it to the projects; "" is no full name.
	repo := func(namespaceID uuid.UUID, name, fullName, provider string, projects ...uuid.UUID) uuid.UUID {
		t.Helper()
		id := insert(`INSERT INTO source_repositories (namespace_id, name, full_name, url, provider, created_by)
			VALUES ($1, $2, NULLIF($3, ''), 'https://github.com/' || $4, $5, $6) RETURNING id`,
			namespaceID, name, fullName, uuid.NewString(), provider, w.User)
		for _, p := range projects {
			runSQL(t, db, `INSERT INTO project_source_repositories (project_id, source_repository_id) VALUES ($1, $2)`, p, id)
		}
		return id
	}
	names := map[uuid.UUID]string{}
	// issue adds an issue last updated that many minutes into the year.
	issue := func(name string, repoID uuid.UUID, number, minute int, title, body string) uuid.UUID {
		t.Helper()
		id := insert(`INSERT INTO github_issues (source_repository_id, github_id, number, title, body, state, html_url,
				github_created_at, github_updated_at)
			VALUES ($1, $2::int, $2::int, $3, $4, 'closed', 'https://github.com/acme/x/issues/1',
				now(), timestamptz '2026-01-01' + $5::int * interval '1 minute') RETURNING id`,
			repoID, number, title, body, minute)
		names[id] = name
		return id
	}

	acme := repo(w.N1, "api", "acme/api", "github", b)
	other := repo(w.N1, "api", "other/api", "github", b)
	// A repository never synced has no full name.
	bare := repo(w.N1, "bare", "", "github", b)
	shared := repo(w.N1, "shared", "acme/shared", "github", b, a)
	acme214 := issue("acme214", acme, 214, 1, "Token refresh", "")
	issue("other214", other, 214, 2, "Cache eviction", "")
	issue("bare214", bare, 214, 3, "Flaky build", "see api#214")
	issue("text7", acme, 7, 9, "Timeout after 214 uploads", "214 of them, 214 again")
	issue("words", acme, 8, 4, "Zeppelin crashes", "the stacktrace names a quasar")
	issue("shared", shared, 3, 5, "Walrus sighting", "")

	// None of these may be found: every one is number 214 and about a marmoset.
	hidden := func(name string, repoID uuid.UUID) { issue(name, repoID, 214, 8, "Marmoset 214", "marmoset") }
	hidden("project not in the list", repo(w.N2, "api", "acme/api", "github", w.P3))
	hidden("deleted project", repo(w.N1, "api", "acme/api", "github", w.P5))
	deleted := repo(w.N1, "api", "acme/api", "github", b)
	hidden("deleted repository", deleted)
	runSQL(t, db, `UPDATE source_repositories SET deleted_at = now() WHERE id = $1`, deleted)
	hidden("unassigned", repo(w.N1, "api", "acme/api", "github"))
	hidden("other namespace", repo(w.N2, "api", "acme/api", "github", b))
	hidden("not GitHub", repo(w.N1, "api", "acme/api", "generic", b))

	reach := []uuid.UUID{b, a, w.P5}
	search := func(query string, projects []uuid.UUID, limit int) []model.SearchResult {
		t.Helper()
		results, err := issues.SearchFTS(ctx, query, projects, limit)
		if err != nil {
			t.Fatalf("SearchFTS %q: %v", query, err)
		}
		return results
	}
	found := func(results []model.SearchResult) []string {
		out := make([]string, len(results))
		for i, r := range results {
			out[i] = names[r.EntityID]
		}
		return out
	}

	for query, want := range map[string][]string{
		"zeppelin": {"words"},
		"quasar":   {"words"},
		"marmoset": {},
		// Number matches, the one that also matches the text first, then the
		// newest; the text match for the same digits comes after them all.
		"214":          {"bare214", "other214", "acme214", "text7"},
		"#214":         {"bare214", "other214", "acme214", "text7"},
		"API#214":      {"other214", "acme214", "bare214"},
		"acme/api#214": {"acme214"},
		"nowhere#214":  {},
	} {
		if got := found(search(query, reach, 20)); !slices.Equal(got, want) {
			t.Errorf("search %q = %v, want %v", query, got, want)
		}
	}
	if got := found(search("214", reach, 1)); !slices.Equal(got, []string{"bare214"}) {
		t.Errorf("limit 1 = %v, want the best row", got)
	}
	if got := search("214", []uuid.UUID{a}, 20); len(got) != 0 {
		t.Errorf("a project without the repositories found %v", found(got))
	}

	for _, c := range []struct {
		reach []uuid.UUID
		id    uuid.UUID
		key   string
	}{{[]uuid.UUID{b, a}, a, "AAA"}, {[]uuid.UUID{b}, b, "BBB"}} {
		got := search("walrus", c.reach, 20)
		if len(got) != 1 || got[0].ProjectID == nil || *got[0].ProjectID != c.id || got[0].ProjectKey != c.key {
			t.Errorf("shared repository with %d projects in reach = %+v, want one row of %s", len(c.reach), got, c.key)
		}
	}

	got := search("acme/api#214", reach, 20)
	if len(got) != 1 {
		t.Fatalf("results = %v, want one", found(got))
	}
	r := got[0]
	if r.EntityType != model.EntityTypeGitHubIssue || r.EntityID != acme214 || r.Content != "Token refresh" ||
		r.Status != "closed" || r.ProjectKey != "BBB" || r.NamespaceSlug != "n1" || r.ItemNumber != nil {
		t.Errorf("result = %+v", r)
	}
	if r.RepositoryID == nil || *r.RepositoryID != acme || r.RepositoryName != "api" ||
		r.RepositoryFullName != "acme/api" || r.IssueNumber == nil || *r.IssueNumber != 214 {
		t.Errorf("repository fields of %+v", r)
	}
	if got := search("flaky", reach, 20); len(got) != 1 || got[0].RepositoryFullName != "" || got[0].RepositoryName != "bare" {
		t.Errorf("a repository without a full name = %+v", got)
	}
}
