package repository

// The tests in this file need Postgres: `go test` skips them without
// WEAVER_TEST_DATABASE_URL and `make test-db` runs them.

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// Every read of a project carries its four agent walls, all on for a new
// project, and Update writes only the ones its patch names, each to its own
// column.
func TestDB_ProjectAgentWalls_ReadAndUpdate(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	repo := NewProjectRepository(db)

	nsID, userID := uuid.New(), uuid.New()
	runSQL(t, db, `INSERT INTO users (id, email, display_name) VALUES ($1, 'owner@example.com', 'Owner')`, userID)
	runSQL(t, db, `INSERT INTO namespaces (id, slug, display_name, created_by) VALUES ($1, 'walls', 'Walls', $2)`, nsID, userID)
	project := &model.Project{ID: uuid.New(), Name: "Walls", Key: "WALL", NamespaceID: &nsID}
	if err := repo.Create(ctx, project); err != nil {
		t.Fatalf("Create: %v", err)
	}
	runSQL(t, db, `INSERT INTO project_members (project_id, user_id, role) VALUES ($1, $2, 'owner')`, project.ID, userID)

	one := func(read string, p *model.Project, err error) model.Project {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", read, err)
		}
		return *p
	}
	listed := func(read string, ps []model.Project, err error) model.Project {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", read, err)
		}
		for _, p := range ps {
			if p.ID == project.ID {
				return p
			}
		}
		t.Fatalf("%s lacks the project", read)
		return model.Project{}
	}
	check := func(want model.AgentWalls) {
		t.Helper()
		reads := map[string]model.Project{}
		p, err := repo.GetByKey(ctx, "WALL")
		reads["GetByKey"] = one("GetByKey", p, err)
		p, err = repo.GetByKey(model.ContextWithNamespaceID(ctx, nsID), "WALL")
		reads["GetByKey in a namespace"] = one("GetByKey in a namespace", p, err)
		p, err = repo.GetByID(ctx, project.ID)
		reads["GetByID"] = one("GetByID", p, err)
		ps, err := repo.ListByUser(ctx, userID)
		reads["ListByUser"] = listed("ListByUser", ps, err)
		ps, err = repo.ListAll(ctx)
		reads["ListAll"] = listed("ListAll", ps, err)
		for read, got := range reads {
			if !got.AgentWallsLoaded || got.AgentWalls != want {
				t.Errorf("%s: walls %+v (loaded %v), want %+v", read, got.AgentWalls, got.AgentWallsLoaded, want)
			}
		}
	}

	check(model.AgentWalls{Merge: true, Push: true, Done: true, Delete: true})
	on, off := true, false
	read := func() *model.Project {
		t.Helper()
		p, err := repo.GetByID(ctx, project.ID)
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		return p
	}
	update := func(p *model.Project, walls *model.AgentWallsPatch, want model.AgentWalls) {
		t.Helper()
		if err := repo.Update(ctx, p, walls); err != nil {
			t.Fatalf("Update with %+v: %v", walls, err)
		}
		check(want)
	}
	for _, tc := range []struct {
		to   func(v *bool) *model.AgentWallsPatch
		want model.AgentWalls // with that one off
	}{
		{func(v *bool) *model.AgentWallsPatch { return &model.AgentWallsPatch{Merge: v} }, model.AgentWalls{Push: true, Done: true, Delete: true}},
		{func(v *bool) *model.AgentWallsPatch { return &model.AgentWallsPatch{Push: v} }, model.AgentWalls{Merge: true, Done: true, Delete: true}},
		{func(v *bool) *model.AgentWallsPatch { return &model.AgentWallsPatch{Done: v} }, model.AgentWalls{Merge: true, Push: true, Delete: true}},
		{func(v *bool) *model.AgentWallsPatch { return &model.AgentWallsPatch{Delete: v} }, model.AgentWalls{Merge: true, Push: true, Done: true}},
	} {
		update(read(), tc.to(&off), tc.want)
		update(read(), tc.to(&on), model.AgentWalls{Merge: true, Push: true, Done: true, Delete: true})
	}

	// A rename from a read made while every wall was off must not turn off the
	// walls someone has turned on since.
	stale := read()
	stale.AgentWalls = model.AgentWalls{}
	stale.Name = "Renamed"
	update(stale, nil, model.AgentWalls{Merge: true, Push: true, Done: true, Delete: true})
	if got := read().Name; got != "Renamed" {
		t.Errorf("name after the rename = %q", got)
	}
	update(stale, &model.AgentWallsPatch{Push: &off}, model.AgentWalls{Merge: true, Done: true, Delete: true})
}
