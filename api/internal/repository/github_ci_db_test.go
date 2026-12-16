package repository

// TestDB_* tests of the CI read queries (github_ci.go): they need Postgres, so
// `go test` skips them without WEAVER_TEST_DATABASE_URL and `make test-db`
// runs them. They reuse the seeding helpers of github_ci_sync_db_test.go.

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// ciSeedRuns upserts runs into a repository.
func ciSeedRuns(t *testing.T, db *sql.DB, repoID uuid.UUID, runs ...model.GitHubCIRun) {
	t.Helper()
	if _, err := NewGitHubCISyncRepository(db).UpsertRuns(context.Background(), repoID, runs); err != nil {
		t.Fatalf("seeding runs: %v", err)
	}
}

// ciSeedJobs stores jobs of a stored run.
func ciSeedJobs(t *testing.T, db *sql.DB, repoID uuid.UUID, runID int64, jobs ...model.GitHubCIJob) {
	t.Helper()
	if _, err := NewGitHubCISyncRepository(db).ReplaceJobs(context.Background(), repoID, runID, jobs, "", true); err != nil {
		t.Fatalf("seeding jobs: %v", err)
	}
}

func ciRunIDs(runs []model.GitHubCIRun) []int64 {
	ids := make([]int64, len(runs))
	for i, r := range runs {
		ids[i] = r.RunID
	}
	return ids
}

func ciSetDefaultBranch(t *testing.T, db *sql.DB, repoID uuid.UUID, branch *string) {
	t.Helper()
	if _, err := db.Exec(`UPDATE source_repositories SET default_branch = $2 WHERE id = $1`, repoID, branch); err != nil {
		t.Fatalf("setting default branch: %v", err)
	}
}

func ciProject(t *testing.T, db *sql.DB, nsID uuid.UUID, key string, deleted bool) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := db.QueryRow(`INSERT INTO projects (name, key, namespace_id, deleted_at)
		VALUES ($1, $1, $2, CASE WHEN $3::bool THEN now() END) RETURNING id`, key, nsID, deleted).Scan(&id); err != nil {
		t.Fatalf("seeding project %s: %v", key, err)
	}
	return id
}

func ciLink(t *testing.T, db *sql.DB, projectID, repoID uuid.UUID) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO project_source_repositories (project_id, source_repository_id) VALUES ($1, $2)`, projectID, repoID); err != nil {
		t.Fatalf("linking repository: %v", err)
	}
}

func TestDB_CIScopeRepos(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db) // namespace "ci", project CI, repository "main" linked to it
	ctx := context.Background()
	repo := NewGitHubCIRepository(db)

	second := ciProject(t, db, w.NS, "TWO", false)
	ciLink(t, db, second, w.Repo) // the same repository through a second listed project
	alpha := w.newRepo(t, db, "Alpha", "github", true, false)
	w.newRepo(t, db, "generic", "generic", true, false)
	w.newRepo(t, db, "deleted", "github", true, true)
	outside := ciProject(t, db, w.NS, "OUT", false)
	onlyOutside := w.newRepo(t, db, "only-outside", "github", false, false)
	ciLink(t, db, outside, onlyOutside)
	gone := ciProject(t, db, w.NS, "GONE", true)
	ofGoneProject := w.newRepo(t, db, "of-gone-project", "github", false, false)
	ciLink(t, db, gone, ofGoneProject)

	// A repository of another namespace, linked to a project here: a project
	// reads only the repositories of its own namespace.
	var otherNS, foreign uuid.UUID
	if err := db.QueryRow(`INSERT INTO namespaces (slug, display_name, created_by) VALUES ('other', 'Other', $1) RETURNING id`, w.User).Scan(&otherNS); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`INSERT INTO source_repositories (namespace_id, name, url, provider, created_by)
		VALUES ($1, 'foreign', 'https://example.com/foreign', 'github', $2) RETURNING id`, otherNS, w.User).Scan(&foreign); err != nil {
		t.Fatal(err)
	}
	ciLink(t, db, w.Project, foreign)

	// A repository's access token is never read for the CI pages.
	if _, err := db.Exec(`UPDATE source_repositories SET token_enc = 'enc-token-do-not-leak' WHERE id = $1`, w.Repo); err != nil {
		t.Fatalf("setting a token: %v", err)
	}

	got, err := repo.ScopeRepos(ctx, []uuid.UUID{w.Project, second, gone})
	if err != nil {
		t.Fatalf("ScopeRepos: %v", err)
	}
	var ids []uuid.UUID
	for _, c := range got {
		ids = append(ids, c.Repo.ID)
	}
	if want := []uuid.UUID{alpha, w.Repo}; !slices.Equal(ids, want) {
		t.Fatalf("scope repositories = %v, want %v (by name, each once)", ids, want)
	}
	if got[0].NamespaceSlug != "ci" || got[0].NamespaceName != "ci" || got[0].Repo.Name != "Alpha" || got[0].Repo.Provider != "github" {
		t.Errorf("first repository = %+v, want name Alpha with its namespace", got[0])
	}

	for _, c := range got {
		if c.Repo.TokenEnc != nil {
			t.Errorf("repository %s came with its access token", c.Repo.Name)
		}
	}

	none, err := repo.ScopeRepos(ctx, nil)
	if err != nil || len(none) != 0 {
		t.Errorf("ScopeRepos(nil) = %v, %v; want nothing", none, err)
	}
}

func TestDB_CIList(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubCIRepository(db)
	other := w.newRepo(t, db, "second", "github", true, false)
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	list := func(repoIDs []uuid.UUID, f model.GitHubCIRunFilter) ([]model.GitHubCIRun, string) {
		t.Helper()
		runs, next, err := repo.List(ctx, repoIDs, f)
		if err != nil {
			t.Fatalf("List(%+v): %v", f, err)
		}
		return runs, next
	}
	both := []uuid.UUID{w.Repo, other}

	t.Run("newest created first across repositories, paged with no repeat and no gap", func(t *testing.T) {
		ciSeedRuns(t, db, w.Repo,
			ciRun(1, "completed", ciPtr("success"), base.Add(1*time.Hour)),
			ciRun(2, "completed", ciPtr("success"), base.Add(3*time.Hour)),
			ciRun(3, "completed", ciPtr("success"), base.Add(5*time.Hour)))
		ciSeedRuns(t, db, other,
			ciRun(4, "completed", ciPtr("success"), base.Add(3*time.Hour)), // shares run 2's creation time
			ciRun(5, "completed", ciPtr("success"), base.Add(2*time.Hour)))

		// The expected order, read from the table: created, then ID, descending.
		rows, err := db.Query(`SELECT run_id FROM github_ci_runs ORDER BY github_created_at DESC, id DESC`)
		if err != nil {
			t.Fatal(err)
		}
		var want []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			want = append(want, id)
		}
		_ = rows.Close()
		if len(want) != 5 || want[0] != 3 || want[4] != 1 {
			t.Fatalf("seeded order = %v, want run 3 first and run 1 last", want)
		}

		all, next := list(both, model.GitHubCIRunFilter{})
		if !slices.Equal(ciRunIDs(all), want) || next != "" {
			t.Errorf("unpaged = %v next %q, want %v and no cursor", ciRunIDs(all), next, want)
		}
		if all[0].RepositoryID != w.Repo || all[0].ID == uuid.Nil || all[0].HeadSHA != "abc" {
			t.Errorf("run fields not filled: %+v", all[0])
		}

		var paged []int64
		cursor := ""
		for i := 0; ; i++ {
			if i > 5 {
				t.Fatal("paging does not end")
			}
			page, nxt := list(both, model.GitHubCIRunFilter{Limit: 2, Cursor: cursor})
			if len(page) > 2 {
				t.Fatalf("page %d holds %d runs, want at most 2", i, len(page))
			}
			paged = append(paged, ciRunIDs(page)...)
			if nxt == "" {
				break
			}
			cursor = nxt
		}
		if !slices.Equal(paged, want) {
			t.Errorf("paged = %v, want %v", paged, want)
		}

		// A page that ends exactly on the last run has no next cursor.
		last, nxt := list(both, model.GitHubCIRunFilter{Limit: 5})
		if len(last) != 5 || nxt != "" {
			t.Errorf("Limit 5 of 5 = %d runs, next %q; want 5 and no cursor", len(last), nxt)
		}
		if one, _ := list(both, model.GitHubCIRunFilter{Limit: -3}); len(one) != 5 {
			t.Errorf("a negative Limit returned %d runs, want the default page (all 5)", len(one))
		}
	})

	t.Run("the runs of the repositories passed, and none for no repositories", func(t *testing.T) {
		only, _ := list([]uuid.UUID{other}, model.GitHubCIRunFilter{})
		if !slices.Equal(ciRunIDs(only), []int64{4, 5}) {
			t.Errorf("runs of one repository = %v, want its runs 4 then 5 (newest created first)", ciRunIDs(only))
		}
		for _, r := range only {
			if r.RepositoryID != other {
				t.Errorf("run %d is of repository %v, want %v", r.RunID, r.RepositoryID, other)
			}
		}
		if got, next := list(nil, model.GitHubCIRunFilter{}); len(got) != 0 || next != "" {
			t.Errorf("no repositories = %v %q, want nothing", got, next)
		}
		if got, _ := list([]uuid.UUID{}, model.GitHubCIRunFilter{}); len(got) != 0 {
			t.Errorf("empty repositories = %v, want nothing", got)
		}
	})

	t.Run("RepositoryID narrows to one repository of the set", func(t *testing.T) {
		got, _ := list(both, model.GitHubCIRunFilter{RepositoryID: &w.Repo})
		if !slices.Equal(ciRunIDs(got), []int64{3, 2, 1}) {
			t.Errorf("RepositoryID filter = %v, want 3 2 1", ciRunIDs(got))
		}
		outside := uuid.New()
		if got, _ := list(both, model.GitHubCIRunFilter{RepositoryID: &outside}); len(got) != 0 {
			t.Errorf("a repository outside the set returned %v, want nothing", ciRunIDs(got))
		}
		if got, _ := list([]uuid.UUID{other}, model.GitHubCIRunFilter{RepositoryID: &w.Repo}); len(got) != 0 {
			t.Errorf("a filter repository outside the scope returned %v, want nothing", ciRunIDs(got))
		}
	})

	t.Run("RunIDs narrows to the listed GitHub run IDs", func(t *testing.T) {
		got, _ := list(both, model.GitHubCIRunFilter{RunIDs: []int64{1, 4, 99}})
		if !slices.Equal(ciRunIDs(got), []int64{4, 1}) {
			t.Errorf("RunIDs filter = %v, want 4 1", ciRunIDs(got))
		}
	})

	t.Run("Branch is an exact match", func(t *testing.T) {
		repoID := w.newRepo(t, db, "branches", "github", true, false)
		on := func(runID int64, branch *string) model.GitHubCIRun {
			r := ciRun(runID, "completed", ciPtr("success"), base.Add(time.Duration(runID)*time.Minute))
			r.HeadBranch = branch
			return r
		}
		ciSeedRuns(t, db, repoID, on(101, ciPtr("main")), on(102, ciPtr("maintenance")), on(103, ciPtr("Main")), on(104, nil), on(105, ciPtr("feature/x")))
		for branch, want := range map[string][]int64{"main": {101}, "maintenance": {102}, "Main": {103}, "feature/x": {105}, "mai": nil} {
			got, _ := list([]uuid.UUID{repoID}, model.GitHubCIRunFilter{Branch: branch})
			if !slices.Equal(ciRunIDs(got), want) && (len(got) != 0 || len(want) != 0) {
				t.Errorf("Branch %q = %v, want %v", branch, ciRunIDs(got), want)
			}
		}
		all, _ := list([]uuid.UUID{repoID}, model.GitHubCIRunFilter{})
		if len(all) != 5 {
			t.Errorf("no branch filter returned %d runs, want all 5, the one without a branch included", len(all))
		}
	})

	t.Run("State agrees with model.CIState for every status and conclusion", func(t *testing.T) {
		repoID := w.newRepo(t, db, "states", "github", true, false)
		conclusions := []*string{nil, ciPtr("success"), ciPtr("failure"), ciPtr("timed_out"), ciPtr("startup_failure"),
			ciPtr("cancelled"), ciPtr("skipped"), ciPtr("neutral"), ciPtr("action_required"), ciPtr("stale")}
		type combo struct {
			status     string
			conclusion *string
		}
		var combos []combo
		for _, s := range []string{"queued", "in_progress", "waiting", "requested", "pending"} {
			combos = append(combos, combo{s, nil})
		}
		// A run that is not completed may still carry a conclusion; it stays running.
		combos = append(combos, combo{"in_progress", ciPtr("failure")})
		for _, c := range conclusions {
			combos = append(combos, combo{"completed", c})
		}
		wantByState := map[string][]int64{}
		var runs []model.GitHubCIRun
		for i, c := range combos {
			runID := int64(1000 + i)
			runs = append(runs, ciRun(runID, c.status, c.conclusion, base.Add(time.Duration(i)*time.Minute)))
			state := model.CIState(c.status, c.conclusion)
			wantByState[state] = append(wantByState[state], runID)
		}
		ciSeedRuns(t, db, repoID, runs...)
		for _, state := range []string{model.CIStateRunning, model.CIStateSucceeded, model.CIStateFailed, model.CIStateCancelled, model.CIStateOther} {
			if len(wantByState[state]) == 0 {
				t.Fatalf("test data has no run in state %s", state)
			}
			got, _ := list([]uuid.UUID{repoID}, model.GitHubCIRunFilter{State: state})
			g := ciRunIDs(got)
			slices.Sort(g)
			if !slices.Equal(g, wantByState[state]) {
				t.Errorf("State %q = %v, want %v", state, g, wantByState[state])
			}
		}
		if got, _ := list([]uuid.UUID{repoID}, model.GitHubCIRunFilter{State: "bogus"}); len(got) != 0 {
			t.Errorf("an unknown state returned %v, want nothing", ciRunIDs(got))
		}
	})

	t.Run("FailedJobs names the failed and timed-out jobs in start order", func(t *testing.T) {
		repoID := w.newRepo(t, db, "failed-jobs", "github", true, false)
		ciSeedRuns(t, db, repoID,
			ciRun(2001, "completed", ciPtr("failure"), base.Add(2*time.Minute)),
			ciRun(2002, "completed", ciPtr("success"), base.Add(1*time.Minute)))
		job := func(id int64, name string, conclusion *string, start time.Time) model.GitHubCIJob {
			j := ciJob(id, "completed", conclusion)
			j.Name = name
			j.StartedAt = &start
			return j
		}
		ciSeedJobs(t, db, repoID, 2001,
			job(1, "deploy", ciPtr("failure"), base.Add(3*time.Minute)),
			job(2, "build", ciPtr("timed_out"), base.Add(1*time.Minute)),
			job(3, "lint", ciPtr("success"), base.Add(2*time.Minute)),
			job(4, "e2e", ciPtr("cancelled"), base.Add(4*time.Minute)),
			job(5, "startup", ciPtr("startup_failure"), base.Add(5*time.Minute)),
			func() model.GitHubCIJob { j := ciJob(6, "in_progress", nil); j.Name = "running"; return j }())
		got, _ := list([]uuid.UUID{repoID}, model.GitHubCIRunFilter{})
		if len(got) != 2 {
			t.Fatalf("got %d runs, want 2", len(got))
		}
		if want := []string{"build", "deploy"}; !slices.Equal(got[0].FailedJobs, want) {
			t.Errorf("FailedJobs = %v, want %v", got[0].FailedJobs, want)
		}
		if got[1].FailedJobs == nil || len(got[1].FailedJobs) != 0 {
			t.Errorf("a run without jobs has FailedJobs %#v, want an empty non-nil slice", got[1].FailedJobs)
		}
		if got[0].JobsReadAt == nil {
			t.Error("JobsReadAt not filled for a run whose jobs were read")
		}
		if got[1].JobsReadAt != nil {
			t.Errorf("JobsReadAt = %v for a run whose jobs were never read, want nil", got[1].JobsReadAt)
		}
	})

	t.Run("a cursor that does not decode is a validation error", func(t *testing.T) {
		enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
		for _, cursor := range []string{"!!!", enc("not-a-cursor"), enc("2026-12-01T12:00:00Z|not-a-uuid"), enc("not-a-time|" + uuid.NewString())} {
			_, _, err := repo.List(ctx, both, model.GitHubCIRunFilter{Cursor: cursor})
			if !errors.Is(err, model.ErrValidation) {
				t.Errorf("cursor %q: err = %v, want ErrValidation", cursor, err)
			}
		}
	})

	t.Run("a Limit above the maximum is held to it", func(t *testing.T) {
		repoID := w.newRepo(t, db, "many", "github", true, false)
		runs := make([]model.GitHubCIRun, model.MaxCIRunPageLimit+1)
		for i := range runs {
			runs[i] = ciRun(int64(5000+i), "completed", ciPtr("success"), base.Add(time.Duration(i)*time.Second))
		}
		ciSeedRuns(t, db, repoID, runs...)
		got, next := list([]uuid.UUID{repoID}, model.GitHubCIRunFilter{Limit: 10 * model.MaxCIRunPageLimit})
		if len(got) != model.MaxCIRunPageLimit || next == "" {
			t.Errorf("an oversized Limit returned %d runs, next %q; want %d and a cursor", len(got), next, model.MaxCIRunPageLimit)
		}
		def, _ := list([]uuid.UUID{repoID}, model.GitHubCIRunFilter{})
		if len(def) != model.DefaultCIRunPageLimit {
			t.Errorf("the default page held %d runs, want %d", len(def), model.DefaultCIRunPageLimit)
		}
	})

	t.Run("filters combine", func(t *testing.T) {
		got, _ := list(both, model.GitHubCIRunFilter{RepositoryID: &w.Repo, State: model.CIStateSucceeded, Branch: "main", RunIDs: []int64{1, 2, 4}})
		if !slices.Equal(ciRunIDs(got), []int64{2, 1}) {
			t.Errorf("combined filter = %v, want 2 1", ciRunIDs(got))
		}
	})
}

func TestDB_CIGate(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubCIRepository(db)
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	trunk := w.newRepo(t, db, "trunk", "github", true, false)
	noBranch := w.newRepo(t, db, "no-branch", "github", true, false)
	empty := w.newRepo(t, db, "empty", "github", true, false)
	ciSetDefaultBranch(t, db, w.Repo, ciPtr("main"))
	ciSetDefaultBranch(t, db, trunk, ciPtr("trunk"))
	ciSetDefaultBranch(t, db, empty, ciPtr("main"))

	run := func(runID, workflowID int64, name, branch string, status string, conclusion *string, at time.Duration) model.GitHubCIRun {
		r := ciRun(runID, status, conclusion, base.Add(at))
		r.WorkflowID, r.Name, r.HeadBranch = workflowID, name, ciPtr(branch)
		return r
	}
	ciSeedRuns(t, db, w.Repo,
		run(1, 10, "Build", "main", "completed", ciPtr("failure"), 1*time.Hour),
		run(2, 10, "Build", "main", "completed", ciPtr("success"), 2*time.Hour), // newer: the gate's
		run(3, 10, "Build", "feature", "completed", ciPtr("failure"), 9*time.Hour),
		run(4, 20, "alpha", "main", "in_progress", nil, 3*time.Hour),
		run(5, 30, "Deploy", "main", "completed", ciPtr("success"), 1*time.Hour),
		run(6, 40, "Removed", "main", "completed", ciPtr("failure"), 4*time.Hour),
		run(7, 50, "Only on a branch", "feature", "completed", ciPtr("success"), 5*time.Hour))
	ciSeedRuns(t, db, trunk, run(8, 10, "Build", "trunk", "completed", ciPtr("failure"), 1*time.Hour), run(9, 10, "Build", "main", "completed", ciPtr("success"), 2*time.Hour))
	ciSeedRuns(t, db, noBranch, run(10, 10, "Build", "main", "completed", ciPtr("success"), 1*time.Hour))
	ciSeedJobs(t, db, w.Repo, 2, func() model.GitHubCIJob { j := ciJob(1, "completed", ciPtr("failure")); j.Name = "unit"; return j }())

	cis := []model.CIRepo{
		{Repo: model.SourceRepo{ID: w.Repo, DefaultBranch: ciPtr("main")}},
		{Repo: model.SourceRepo{ID: trunk, DefaultBranch: ciPtr("trunk")}},
		{Repo: model.SourceRepo{ID: noBranch}},
		{Repo: model.SourceRepo{ID: empty, DefaultBranch: ciPtr("main")}},
	}
	gate := func(active map[uuid.UUID][]int64) map[uuid.UUID][]model.GitHubCIRun {
		t.Helper()
		got, err := repo.Gate(ctx, cis, active)
		if err != nil {
			t.Fatalf("Gate: %v", err)
		}
		for _, c := range cis {
			if g, ok := got[c.Repo.ID]; !ok || g == nil {
				t.Errorf("repository %v has gate %#v, want an entry that is an empty or full non-nil slice", c.Repo.ID, g)
			}
		}
		return got
	}

	t.Run("the newest run of each workflow on the default branch, in workflow name order", func(t *testing.T) {
		got := gate(nil)
		// alpha, Build, Deploy, Removed: names compared without case.
		if ids := ciRunIDs(got[w.Repo]); !slices.Equal(ids, []int64{4, 2, 5, 6}) {
			t.Fatalf("gate = %v, want 4 2 5 6 (alpha, Build, Deploy, Removed)", ids)
		}
		g := got[w.Repo]
		if !slices.Equal(g[1].FailedJobs, []string{"unit"}) {
			t.Errorf("a gate run's FailedJobs = %v, want [unit]", g[1].FailedJobs)
		}
		if g[0].FailedJobs == nil {
			t.Error("a gate run without jobs has nil FailedJobs, want an empty slice")
		}
		if ids := ciRunIDs(got[trunk]); !slices.Equal(ids, []int64{8}) {
			t.Errorf("a repository with default branch trunk has gate %v, want run 8 only", ids)
		}
	})

	t.Run("a repository with no known default branch, or no runs, has an empty gate", func(t *testing.T) {
		got := gate(nil)
		if len(got[noBranch]) != 0 || len(got[empty]) != 0 {
			t.Errorf("gates = %v and %v, want both empty", ciRunIDs(got[noBranch]), ciRunIDs(got[empty]))
		}
	})

	t.Run("a workflow outside a non-nil active list is left out, and a nil list keeps all", func(t *testing.T) {
		got := gate(map[uuid.UUID][]int64{w.Repo: {10, 20, 30}})
		if ids := ciRunIDs(got[w.Repo]); !slices.Equal(ids, []int64{4, 2, 5}) {
			t.Errorf("gate with active 10 20 30 = %v, want 4 2 5", ids)
		}
		if ids := ciRunIDs(got[trunk]); !slices.Equal(ids, []int64{8}) {
			t.Errorf("a repository with no active entry has gate %v, want its run 8 (every workflow)", ids)
		}
		got = gate(map[uuid.UUID][]int64{w.Repo: nil})
		if len(got[w.Repo]) != 4 {
			t.Errorf("a nil active list left %d runs, want all 4", len(got[w.Repo]))
		}
		got = gate(map[uuid.UUID][]int64{w.Repo: {}})
		if len(got[w.Repo]) != 0 {
			t.Errorf("an empty (non-nil) active list left %v, want nothing: no workflow is active", ciRunIDs(got[w.Repo]))
		}
	})

	t.Run("two runs of one workflow created together: the larger ID is the gate's", func(t *testing.T) {
		ciSeedRuns(t, db, empty,
			run(20, 10, "Build", "main", "completed", ciPtr("failure"), time.Hour),
			run(21, 10, "Build", "main", "completed", ciPtr("success"), time.Hour))
		var want int64
		if err := db.QueryRow(`SELECT run_id FROM github_ci_runs WHERE source_repository_id = $1 ORDER BY id DESC LIMIT 1`, empty).Scan(&want); err != nil {
			t.Fatal(err)
		}
		if ids := ciRunIDs(gate(nil)[empty]); !slices.Equal(ids, []int64{want}) {
			t.Errorf("gate = %v, want [%d]", ids, want)
		}
	})

	t.Run("a run from a fork never sets the gate, and the list keeps it", func(t *testing.T) {
		// A fork's pull request whose branch is named main, newer than the
		// default branch's own run of Build (2), and one of a workflow only a
		// fork ran.
		fork := run(30, 10, "Build", "main", "completed", ciPtr("success"), 8*time.Hour)
		fork.Event, fork.FromFork = "pull_request", true
		forkOnly := run(31, 60, "Fork only", "main", "completed", ciPtr("failure"), 8*time.Hour)
		forkOnly.FromFork = true
		ciSeedRuns(t, db, w.Repo, fork, forkOnly)
		if ids := ciRunIDs(gate(nil)[w.Repo]); !slices.Equal(ids, []int64{4, 2, 5, 6}) {
			t.Errorf("gate with fork runs = %v, want 4 2 5 6 (the fork runs left out)", ids)
		}
		listed, _, err := repo.List(ctx, []uuid.UUID{w.Repo}, model.GitHubCIRunFilter{})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		forks := 0
		for _, r := range listed {
			if r.RunID == 30 || r.RunID == 31 {
				forks++
				if !r.FromFork {
					t.Errorf("listed fork run %d has FromFork false", r.RunID)
				}
			} else if r.FromFork {
				t.Errorf("run %d has FromFork true", r.RunID)
			}
		}
		if forks != 2 {
			t.Errorf("the list holds %d of the 2 fork runs: %v", forks, ciRunIDs(listed))
		}
	})

	t.Run("no repositories, no entries", func(t *testing.T) {
		got, err := repo.Gate(ctx, nil, nil)
		if err != nil || len(got) != 0 {
			t.Errorf("Gate(nil) = %v, %v; want an empty map", got, err)
		}
	})
}

func TestDB_CIActiveWorkflows(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubCIRepository(db)
	unread := w.Repo
	read := w.newRepo(t, db, "read", "github", true, false)
	none := w.newRepo(t, db, "none-active", "github", true, false)
	noRow := w.newRepo(t, db, "no-row", "github", true, false)
	for id, ids := range map[uuid.UUID]any{unread: nil, read: "{3,4}", none: "{}"} {
		if _, err := db.Exec(`INSERT INTO github_ci_syncs (source_repository_id, active_workflow_ids) VALUES ($1, $2::bigint[])`, id, ids); err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.ActiveWorkflows(ctx, []uuid.UUID{unread, read, none, noRow})
	if err != nil {
		t.Fatalf("ActiveWorkflows: %v", err)
	}
	if !slices.Equal(got[read], []int64{3, 4}) {
		t.Errorf("read repository = %v, want [3 4]", got[read])
	}
	if v, ok := got[none]; !ok || v == nil || len(v) != 0 {
		t.Errorf("repository with no active workflow = %#v (present %v), want an empty non-nil slice", v, ok)
	}
	for name, id := range map[string]uuid.UUID{"never read": unread, "no sync row": noRow} {
		if v, ok := got[id]; ok || v != nil {
			t.Errorf("%s: entry %#v present=%v, want none (every workflow counts)", name, v, ok)
		}
	}
	if m, err := repo.ActiveWorkflows(ctx, nil); err != nil || len(m) != 0 {
		t.Errorf("ActiveWorkflows(nil) = %v, %v; want an empty map", m, err)
	}
}

func TestDB_CIGetAndJobs(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubCIRepository(db)
	syncRepo := NewGitHubCISyncRepository(db)
	other := w.newRepo(t, db, "second", "github", true, false)
	created := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	started := created.Add(time.Minute)

	mine := ciRun(555, "completed", ciPtr("failure"), created)
	mine.Title, mine.Name, mine.WorkflowID, mine.RunNumber, mine.RunAttempt = "mine", "Build", 9, 42, 2
	mine.ActorLogin, mine.ActorAvatarURL, mine.RunStartedAt = ciPtr("octo"), ciPtr("https://avatars.example/o"), &started
	theirs := ciRun(555, "in_progress", nil, created.Add(time.Hour))
	theirs.Title = "theirs"
	ciSeedRuns(t, db, w.Repo, mine)
	ciSeedRuns(t, db, other, theirs)

	stepStart := started.Add(time.Second)
	failedJob := ciJob(1, "completed", ciPtr("failure"))
	failedJob.Name, failedJob.StartedAt, failedJob.CompletedAt = "unit", &stepStart, &started
	failedJob.Steps = []model.GitHubCIStep{{Number: 1, Name: "Set up", Status: "completed", Conclusion: ciPtr("success"), StartedAt: &stepStart, CompletedAt: &started},
		{Number: 2, Name: "Test", Status: "completed", Conclusion: ciPtr("failure")}}
	earlyJob := ciJob(2, "completed", ciPtr("success"))
	earlyJob.Name, earlyJob.StartedAt = "lint", &started
	queued := ciJob(3, "queued", nil)
	queued.Name = "deploy"
	ciSeedJobs(t, db, w.Repo, 555, failedJob, earlyJob, queued)
	if err := syncRepo.SaveLog(ctx, w.Repo, 1, model.CILogStored, ciPtr("--- FAIL: TestX"), true); err != nil {
		t.Fatal(err)
	}
	if _, err := syncRepo.NoteLogAttempt(ctx, w.Repo, 1); err != nil {
		t.Fatal(err)
	}

	t.Run("a run by repository and run ID", func(t *testing.T) {
		got, err := repo.Get(ctx, w.Repo, 555)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if got.RepositoryID != w.Repo || got.ID == uuid.Nil || got.RunID != 555 || got.Title != "mine" || got.Name != "Build" ||
			got.WorkflowID != 9 || got.RunNumber != 42 || got.RunAttempt != 2 || got.Status != "completed" ||
			got.Conclusion == nil || *got.Conclusion != "failure" || got.ActorLogin == nil || *got.ActorLogin != "octo" ||
			got.ActorAvatarURL == nil || got.HeadBranch == nil || *got.HeadBranch != "main" || got.HTMLURL == "" {
			t.Errorf("run = %+v", got)
		}
		if !got.GitHubCreatedAt.Equal(created) || got.GitHubCreatedAt.Location() != time.UTC ||
			got.RunStartedAt == nil || !got.RunStartedAt.Equal(started) || got.JobsReadAt == nil {
			t.Errorf("run times = created %v started %v jobs read %v", got.GitHubCreatedAt, got.RunStartedAt, got.JobsReadAt)
		}
		if !slices.Equal(got.FailedJobs, []string{"unit"}) {
			t.Errorf("FailedJobs = %v, want [unit]", got.FailedJobs)
		}
	})

	t.Run("another repository's run with the same run ID is not returned", func(t *testing.T) {
		got, err := repo.Get(ctx, other, 555)
		if err != nil || got.Title != "theirs" || got.RepositoryID != other {
			t.Fatalf("Get(other) = %+v, %v; want its own run", got, err)
		}
		if got.FailedJobs == nil || len(got.FailedJobs) != 0 {
			t.Errorf("a run without jobs has FailedJobs %#v, want an empty non-nil slice", got.FailedJobs)
		}
		if _, err := repo.Get(ctx, w.Repo, 556); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("an unknown run: err = %v, want ErrNotFound", err)
		}
		if _, err := repo.Get(ctx, uuid.New(), 555); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("an unknown repository: err = %v, want ErrNotFound", err)
		}
	})

	t.Run("jobs in start order with steps and log fields", func(t *testing.T) {
		run, err := repo.Get(ctx, w.Repo, 555)
		if err != nil {
			t.Fatal(err)
		}
		jobs, err := repo.ListJobs(ctx, run.ID)
		if err != nil {
			t.Fatalf("ListJobs: %v", err)
		}
		var names []string
		for _, j := range jobs {
			names = append(names, j.Name)
		}
		// lint started at `started`, unit one second later, deploy never started: last.
		if want := []string{"lint", "unit", "deploy"}; !slices.Equal(names, want) {
			t.Fatalf("job order = %v, want %v", names, want)
		}
		unit := jobs[1]
		if unit.JobID != 1 || unit.ID == uuid.Nil || unit.RunAttempt != 1 || unit.Status != "completed" || unit.Conclusion == nil || *unit.Conclusion != "failure" ||
			unit.StartedAt == nil || !unit.StartedAt.Equal(stepStart) || unit.CompletedAt == nil || unit.HTMLURL != "https://github.com/o/r/job" {
			t.Errorf("job fields = %+v", unit)
		}
		if unit.LogState != model.CILogStored || unit.LogExcerpt == nil || *unit.LogExcerpt != "--- FAIL: TestX" || !unit.LogTruncated || unit.LogAttempts != 1 {
			t.Errorf("job log fields = state %q excerpt %v truncated %v attempts %d", unit.LogState, unit.LogExcerpt, unit.LogTruncated, unit.LogAttempts)
		}
		if len(unit.Steps) != 2 || unit.Steps[0].Name != "Set up" || unit.Steps[0].Conclusion == nil || *unit.Steps[0].Conclusion != "success" ||
			unit.Steps[0].StartedAt == nil || !unit.Steps[0].StartedAt.Equal(stepStart) || unit.Steps[1].Number != 2 || unit.Steps[1].CompletedAt != nil {
			t.Errorf("steps = %+v", unit.Steps)
		}
		if jobs[0].LogState != model.CILogNone || jobs[0].LogExcerpt != nil || jobs[0].Steps == nil || len(jobs[0].Steps) != 0 {
			t.Errorf("a job with no log or steps = %+v, want log none and an empty non-nil Steps", jobs[0])
		}
		if jobs[2].StartedAt != nil {
			t.Errorf("a queued job has StartedAt %v, want nil", jobs[2].StartedAt)
		}
	})

	t.Run("a run with no jobs, or none stored, lists none", func(t *testing.T) {
		run, err := repo.Get(ctx, other, 555)
		if err != nil {
			t.Fatal(err)
		}
		jobs, err := repo.ListJobs(ctx, run.ID)
		if err != nil || jobs == nil || len(jobs) != 0 {
			t.Errorf("ListJobs = %#v, %v; want an empty non-nil slice", jobs, err)
		}
		if jobs, err := repo.ListJobs(ctx, uuid.New()); err != nil || len(jobs) != 0 {
			t.Errorf("ListJobs of an unknown run = %v, %v; want none", jobs, err)
		}
	})
}

// The cursor is opaque, but it must round-trip a creation time to the
// microsecond (Postgres' precision) and refuse anything else.
func TestCIRunCursor(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 123456000, time.UTC)
	id := uuid.New()
	gotAt, gotID, err := decodeCIRunCursor(encodeCIRunCursor(at, id))
	if err != nil || !gotAt.Equal(at) || gotID != id {
		t.Fatalf("round trip = %v %v %v, want %v %v", gotAt, gotID, err, at, id)
	}
	for _, bad := range []string{"", "!!!", "bm90LWEtY3Vyc29y"} {
		if _, _, err := decodeCIRunCursor(bad); !errors.Is(err, model.ErrValidation) {
			t.Errorf("decode %q: err = %v, want ErrValidation", bad, err)
		}
	}
}
