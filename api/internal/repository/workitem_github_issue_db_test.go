package repository

// The tests in this file need Postgres: they are TestDB_* tests, which
// `go test` skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// issueLinkWorld is a labelWorld with two GitHub repositories of N1 assigned
// to P1: "beta" with issues 1 and 2, and "Alpha" with issue 5.
type issueLinkWorld struct {
	labelWorld
	Beta, Alpha          uuid.UUID
	Beta1, Beta2, Alpha5 uuid.UUID
	r                    *WorkItemGitHubIssueRepository
}

func seedIssueLinkWorld(t *testing.T) (*sql.DB, issueLinkWorld) {
	t.Helper()
	db := dbtest.Migrated(t)
	w := issueLinkWorld{labelWorld: seedLabelWorld(t, db), r: NewWorkItemGitHubIssueRepository(db)}
	insert := func(query string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := db.QueryRow(query, args...).Scan(&id); err != nil {
			t.Fatalf("seeding (%s): %v", query, err)
		}
		return id
	}
	repo := func(name string) uuid.UUID {
		id := insert(`INSERT INTO source_repositories (namespace_id, name, full_name, url, provider, created_by)
			VALUES ($1, $2, 'acme/' || $2, 'https://github.com/acme/' || $2, 'github', $3) RETURNING id`,
			w.N1, name, w.User)
		if _, err := db.Exec(`INSERT INTO project_source_repositories (project_id, source_repository_id) VALUES ($1, $2)`, w.P1, id); err != nil {
			t.Fatalf("assigning repository: %v", err)
		}
		return id
	}
	issue := func(repoID uuid.UUID, number int) uuid.UUID {
		return insert(`INSERT INTO github_issues (source_repository_id, github_id, number, title, body, state, state_reason,
				labels, html_url, github_created_at, github_updated_at)
			VALUES ($1, $2::int, $2::int, $3, 'the body', 'closed', 'completed', '[{"name":"bug","color":"#ff0000"}]',
				'https://github.com/acme/x/issues/1', now(), now()) RETURNING id`,
			repoID, number, fmt.Sprintf("Title %d", number))
	}
	w.Beta, w.Alpha = repo("beta"), repo("Alpha")
	w.Beta1, w.Beta2, w.Alpha5 = issue(w.Beta, 1), issue(w.Beta, 2), issue(w.Alpha, 5)
	return db, w
}

func (w issueLinkWorld) list(t *testing.T) []model.WorkItemGitHubIssue {
	t.Helper()
	links, err := w.r.ListByWorkItem(context.Background(), w.I1, w.P1)
	if err != nil {
		t.Fatalf("ListByWorkItem: %v", err)
	}
	return links
}

func issueLinkNames(links []model.WorkItemGitHubIssue) []string {
	out := make([]string, len(links))
	for i, l := range links {
		out[i] = fmt.Sprintf("%s#%d", l.RepoName, l.Issue.Number)
	}
	return out
}

func TestDB_WorkItemGitHubIssueLinks(t *testing.T) {
	db, w := seedIssueLinkWorld(t)
	ctx := context.Background()

	if created, err := w.r.Link(ctx, w.I1, w.Beta1, w.User); err != nil || !created {
		t.Fatalf("first Link = %v, %v; want true", created, err)
	}
	if created, err := w.r.Link(ctx, w.I1, w.Beta1, w.User); err != nil || created {
		t.Fatalf("second Link = %v, %v; want false", created, err)
	}
	if got := w.list(t); len(got) != 1 {
		t.Fatalf("links = %v, want one", issueLinkNames(got))
	}
	if err := w.r.LinkMany(ctx, w.I1, []uuid.UUID{w.Beta2, w.Beta1, w.Alpha5}, w.User); err != nil {
		t.Fatalf("LinkMany: %v", err)
	}
	if err := w.r.LinkMany(ctx, w.I1, nil, w.User); err != nil {
		t.Fatalf("LinkMany of nothing: %v", err)
	}

	links := w.list(t)
	want := []string{"Alpha#5", "beta#1", "beta#2"}
	if got := issueLinkNames(links); !slices.Equal(got, want) {
		t.Fatalf("links = %v, want %v", got, want)
	}
	for _, l := range links {
		if !l.Assigned || l.Issue.Body != "" || l.LinkedBy == nil || *l.LinkedBy != w.User || l.LinkedAt.IsZero() {
			t.Errorf("link = %+v; want assigned, no body, linked by the user", l)
		}
		if l.Issue.Title == "" || l.Issue.State != "closed" || l.Issue.StateReason == nil || l.Issue.HTMLURL == "" ||
			len(l.Issue.Labels) != 1 || l.Issue.GitHubUpdatedAt.IsZero() {
			t.Errorf("assigned link lacks the issue's fields: %+v", l.Issue)
		}
		if l.RepoFullName == nil || *l.RepoFullName != "acme/"+l.RepoName {
			t.Errorf("full name = %v for %q", l.RepoFullName, l.RepoName)
		}
	}

	blank := func(what string, l model.WorkItemGitHubIssue) {
		t.Helper()
		i := l.Issue
		if l.Assigned {
			t.Errorf("%s: %s still assigned", what, l.RepoName)
		}
		if i.Title != "" || i.State != "" || i.StateReason != nil || i.HTMLURL != "" || i.Labels != nil ||
			!i.GitHubUpdatedAt.IsZero() || i.Author.Login != "" {
			t.Errorf("%s: unassigned link carries issue text: %+v", what, i)
		}
		if i.ID == uuid.Nil || i.SourceRepositoryID == uuid.Nil || i.Number == 0 || l.RepoName == "" || l.RepoFullName == nil {
			t.Errorf("%s: unassigned link lacks its address: %+v", what, l)
		}
	}

	runSQL(t, db, `DELETE FROM project_source_repositories WHERE project_id = $1 AND source_repository_id = $2`, w.P1, w.Beta)
	links = w.list(t)
	if got := issueLinkNames(links); !slices.Equal(got, want) {
		t.Fatalf("links after unassign = %v, want %v", got, want)
	}
	if !links[0].Assigned || links[0].Issue.Title == "" {
		t.Errorf("Alpha lost its assignment: %+v", links[0])
	}
	blank("unassigned", links[1])
	blank("unassigned", links[2])

	// The assignment row is there, but the repository left the project's namespace.
	runSQL(t, db, `INSERT INTO project_source_repositories (project_id, source_repository_id) VALUES ($1, $2)`, w.P1, w.Beta)
	runSQL(t, db, `UPDATE source_repositories SET namespace_id = $1 WHERE id = $2`, w.N2, w.Beta)
	links = w.list(t)
	blank("other namespace", links[1])

	runSQL(t, db, `UPDATE source_repositories SET deleted_at = now() WHERE id = $1`, w.Alpha)
	if got := issueLinkNames(w.list(t)); !slices.Equal(got, []string{"beta#1", "beta#2"}) {
		t.Fatalf("links after deleting Alpha = %v", got)
	}

	if err := w.r.Unlink(ctx, w.I1, w.Beta1); err != nil {
		t.Fatalf("Unlink: %v", err)
	}
	if err := w.r.Unlink(ctx, w.I1, w.Beta1); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("second Unlink = %v, want ErrNotFound", err)
	}
}

func TestDB_WorkItemGitHubIssueLinks_Deletes(t *testing.T) {
	db, w := seedIssueLinkWorld(t)
	ctx := context.Background()
	var linker uuid.UUID
	if err := db.QueryRow(`INSERT INTO users (email, display_name) VALUES ('linker@example.com', 'L') RETURNING id`).Scan(&linker); err != nil {
		t.Fatalf("seeding a user: %v", err)
	}
	for _, issue := range []uuid.UUID{w.Beta1, w.Beta2} {
		if _, err := w.r.Link(ctx, w.I1, issue, linker); err != nil {
			t.Fatalf("Link: %v", err)
		}
	}
	rowCount := func() int {
		t.Helper()
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM work_item_github_issues`).Scan(&n); err != nil {
			t.Fatalf("counting: %v", err)
		}
		return n
	}

	runSQL(t, db, `DELETE FROM users WHERE id = $1`, linker)
	links := w.list(t)
	if len(links) != 2 || links[0].LinkedBy != nil {
		t.Fatalf("links after deleting the user = %+v", links)
	}

	runSQL(t, db, `DELETE FROM github_issues WHERE id = $1`, w.Beta1)
	if n := rowCount(); n != 1 {
		t.Fatalf("rows after deleting the issue = %d, want 1", n)
	}

	runSQL(t, db, `DELETE FROM work_items WHERE id = $1`, w.I1)
	if n := rowCount(); n != 0 {
		t.Fatalf("rows after deleting the item = %d, want 0", n)
	}

	// A namespace delete takes its repositories, their issues and so the links.
	if _, err := w.r.Link(ctx, w.I2, w.Alpha5, w.User); err != nil {
		t.Fatalf("Link: %v", err)
	}
	runSQL(t, db, `UPDATE projects SET deleted_at = now() WHERE namespace_id = $1 AND deleted_at IS NULL`, w.N1)
	namespaces := NewNamespaceRepository(db)
	if err := namespaces.DetachDeletedProjects(ctx, w.N1); err != nil {
		t.Fatalf("DetachDeletedProjects: %v", err)
	}
	runSQL(t, db, `DELETE FROM namespace_members WHERE namespace_id = $1`, w.N1)
	if err := namespaces.Delete(ctx, w.N1); err != nil {
		t.Fatalf("Delete of a namespace holding an issue link: %v", err)
	}
	if n := rowCount(); n != 0 {
		t.Fatalf("rows after the namespace delete = %d, want 0", n)
	}
}
