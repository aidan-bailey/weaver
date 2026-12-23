package repository

// TestDB_* tests: they need Postgres, so `go test` skips them without
// WEAVER_TEST_DATABASE_URL and `make test-db` runs them.

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

func homeOf(t *testing.T, db *sql.DB, projectID uuid.UUID) *uuid.UUID {
	t.Helper()
	var id uuid.NullUUID
	if err := db.QueryRow(`SELECT home_source_repository_id FROM projects WHERE id = $1`, projectID).Scan(&id); err != nil {
		t.Fatalf("reading the home repository column: %v", err)
	}
	if !id.Valid {
		return nil
	}
	return &id.UUID
}

func TestDB_HomeRepo_ClearedWithItsAssignment(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	ctx := context.Background()
	repos := NewProjectSourceRepoRepository(db)
	labels := NewLabelRepository(db)

	setHome := func(projectID, repoID uuid.UUID) {
		t.Helper()
		if err := repos.SetHome(ctx, projectID, &repoID); err != nil {
			t.Fatalf("SetHome: %v", err)
		}
		if got := homeOf(t, db, projectID); got == nil || *got != repoID {
			t.Fatalf("home column = %v after SetHome, want %v", got, repoID)
		}
	}
	wantCleared := func(what string) {
		t.Helper()
		if got := homeOf(t, db, w.P1); got != nil {
			t.Errorf("%s left the home column at %v", what, *got)
		}
		if _, err := repos.HomeRepo(ctx, w.P1); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("HomeRepo after %s = %v, want ErrNotFound", what, err)
		}
	}

	// Setting and reading.
	if _, err := repos.HomeRepo(ctx, w.P1); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("HomeRepo with none set = %v, want ErrNotFound", err)
	}
	setHome(w.P1, w.R1)
	got, err := repos.HomeRepo(ctx, w.P1)
	if err != nil || got.ID != w.R1 {
		t.Fatalf("HomeRepo = %v, %v; want R1", got, err)
	}

	// A repository the project does not use is refused.
	if err := repos.SetHome(ctx, w.P1, &w.R2); !errors.Is(err, model.ErrUnprocessable) {
		t.Errorf("SetHome(unassigned) = %v, want ErrUnprocessable", err)
	}
	if got := homeOf(t, db, w.P1); got == nil || *got != w.R1 {
		t.Errorf("a refused SetHome changed the column to %v", got)
	}
	// An unknown or deleted project is not found.
	if err := repos.SetHome(ctx, uuid.New(), &w.R1); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("SetHome(unknown project) = %v, want ErrNotFound", err)
	}
	if err := repos.SetHome(ctx, w.P5, nil); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("SetHome(deleted project) = %v, want ErrNotFound", err)
	}
	// nil clears.
	if err := repos.SetHome(ctx, w.P1, nil); err != nil {
		t.Fatalf("SetHome(nil): %v", err)
	}
	wantCleared("SetHome(nil)")

	// Unassigning the repository clears it.
	setHome(w.P1, w.R1)
	if _, err := labels.UnassignRepo(ctx, w.P1, w.R1); err != nil {
		t.Fatalf("UnassignRepo: %v", err)
	}
	wantCleared("UnassignRepo")

	// Moving the project to another namespace clears it.
	assignRepo(t, db, w.P1, w.R1)
	setHome(w.P1, w.R1)
	if clash, _, err := labels.MoveProject(ctx, w.P1, w.N2); err != nil || len(clash) != 0 {
		t.Fatalf("MoveProject = %v, %v", clash, err)
	}
	wantCleared("MoveProject")
	if _, err := db.Exec(`UPDATE projects SET namespace_id = $2 WHERE id = $1`, w.P1, w.N1); err != nil {
		t.Fatalf("moving the project back: %v", err)
	}

	// Deleting the repository clears it, though its assignment stays.
	assignRepo(t, db, w.P1, w.R1)
	setHome(w.P1, w.R1)
	if _, err := labels.DeleteRepo(ctx, w.R1); err != nil {
		t.Fatalf("DeleteRepo: %v", err)
	}
	wantCleared("DeleteRepo")

	// A repository soft-deleted behind the repository layer's back is not
	// returned, though the column still names it.
	assignRepo(t, db, w.P1, w.R2)
	setHome(w.P1, w.R2)
	if _, err := db.Exec(`UPDATE source_repositories SET deleted_at = now() WHERE id = $1`, w.R2); err != nil {
		t.Fatalf("soft-deleting the repository: %v", err)
	}
	if _, err := repos.HomeRepo(ctx, w.P1); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("HomeRepo of a soft-deleted repository = %v, want ErrNotFound", err)
	}
	if _, err := db.Exec(`UPDATE source_repositories SET deleted_at = NULL WHERE id = $1`, w.R2); err != nil {
		t.Fatalf("restoring the repository: %v", err)
	}

	// ProjectRepository reads the column and its Update leaves it alone.
	projects := NewProjectRepository(db)
	p, err := projects.GetByID(ctx, w.P1)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if p.HomeSourceRepositoryID == nil || *p.HomeSourceRepositoryID != w.R2 {
		t.Fatalf("GetByID home = %v, want R2", p.HomeSourceRepositoryID)
	}
	p.HomeSourceRepositoryID = nil
	p.Name = "renamed"
	if err := projects.Update(ctx, p, nil); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got := homeOf(t, db, w.P1); got == nil || *got != w.R2 {
		t.Errorf("Update changed the home column to %v", got)
	}
	byKey, err := projects.GetByKeyAndNamespace(ctx, w.N1, "P1")
	if err != nil || byKey.HomeSourceRepositoryID == nil || *byKey.HomeSourceRepositoryID != w.R2 {
		t.Errorf("GetByKeyAndNamespace = %+v, %v; want the home repository", byKey, err)
	}
	all, err := projects.ListAll(ctx)
	if err != nil {
		t.Fatalf("ListAll: %v", err)
	}
	for _, q := range all {
		if q.ID == w.P1 && (q.HomeSourceRepositoryID == nil || *q.HomeSourceRepositoryID != w.R2) {
			t.Errorf("ListAll home of P1 = %v, want R2", q.HomeSourceRepositoryID)
		}
	}
}

// A project holding a home repository can still be deleted: its assignments
// cascade away and the foreign key's SET NULL must not trip over the row that
// is going.
func TestDB_HomeRepo_ProjectDeleteSucceeds(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	if _, err := db.Exec(`DELETE FROM work_items WHERE project_id = $1`, w.P1); err != nil {
		t.Fatalf("clearing items: %v", err)
	}
	if err := NewProjectSourceRepoRepository(db).SetHome(context.Background(), w.P1, &w.R1); err != nil {
		t.Fatalf("SetHome: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM projects WHERE id = $1`, w.P1); err != nil {
		t.Fatalf("DELETE FROM projects with a home repository: %v", err)
	}
}

func TestDB_AllowHomeRepo_OnlyStartSession(t *testing.T) {
	db := dbtest.Migrated(t)
	ctx := context.Background()
	var transitionID uuid.UUID
	if err := db.QueryRow(`WITH w AS (INSERT INTO workflows (name) VALUES ('wf') RETURNING id)
		INSERT INTO workflow_transitions (workflow_id, from_status, to_status)
		SELECT id, 'open', 'done' FROM w RETURNING id`).Scan(&transitionID); err != nil {
		t.Fatalf("seeding a transition: %v", err)
	}
	prompt := "go"
	actions := NewTransitionActionRepository(db)

	// A start_session action round-trips the switch through create, read and update.
	start := &model.TransitionAction{
		ID: uuid.New(), TransitionID: transitionID, ActionType: "start_session", Prompt: &prompt,
		ContextFields: []string{}, SessionPolicy: "new", AllowHomeRepo: true, Enabled: true,
	}
	if err := actions.Create(ctx, start); err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := actions.GetByID(ctx, transitionID, start.ID)
	if err != nil || !got.AllowHomeRepo {
		t.Fatalf("GetByID = %+v, %v; want AllowHomeRepo true", got, err)
	}
	start.AllowHomeRepo = false
	if err := actions.Update(ctx, start); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got, err = actions.GetByID(ctx, transitionID, start.ID); err != nil || got.AllowHomeRepo {
		t.Fatalf("GetByID after Update = %+v, %v; want AllowHomeRepo false", got, err)
	}

	// Any other type with the switch on fails the check.
	_, err = db.Exec(`INSERT INTO workflow_transition_actions (transition_id, action_type, prompt, session_policy, allow_home_repo)
		VALUES ($1, 'prompt_session', 'go', 'reuse', true)`, transitionID)
	var pqErr *pq.Error
	if !errors.As(err, &pqErr) || pqErr.Code != "23514" {
		t.Errorf("a prompt_session action with allow_home_repo = %v, want a check violation", err)
	}
}
