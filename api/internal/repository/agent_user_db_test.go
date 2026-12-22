package repository

// The test in this file needs Postgres: `go test` skips it without
// WEAVER_TEST_DATABASE_URL and `make test-db` runs it.

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// Every read of a user carries its kind and its agent.
func TestDB_UserKind_ReadBack(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	repo := NewUserRepository(db)

	agentID, projectID := uuid.New(), uuid.New()
	runSQL(t, db, `INSERT INTO assistant_agents (id, key, name, description, icon, instructions, tool_set, place)
		VALUES ($1, 'builder', 'Builder', 'Builds', 'hammer', 'Build.', 'agent', 'session')`, agentID)
	runSQL(t, db, `INSERT INTO projects (id, name, key) VALUES ($1, 'P', 'P')`, projectID)

	create := func(u *model.User) *model.User {
		t.Helper()
		u.ID, u.GlobalRole, u.IsActive = uuid.New(), model.RoleUser, true
		if err := repo.Create(ctx, u); err != nil {
			t.Fatalf("creating %s: %v", u.Email, err)
		}
		runSQL(t, db, `INSERT INTO project_members (project_id, user_id, role) VALUES ($1, $2, 'member')`, projectID, u.ID)
		return u
	}
	caller := create(&model.User{Email: "caller@example.com", DisplayName: "Caller"})
	// No Kind: stored as a person.
	person := create(&model.User{Email: "person@example.com", DisplayName: "Person"})
	agent := create(&model.User{Email: model.AgentUserEmail(agentID), DisplayName: "Builder",
		Kind: model.UserKindAgent, AgentID: &agentID})

	check := func(read string, got model.User) {
		t.Helper()
		switch got.ID {
		case agent.ID:
			if got.Kind != model.UserKindAgent || got.AgentID == nil || *got.AgentID != agentID {
				t.Errorf("%s: agent user has kind %q and agent %v", read, got.Kind, got.AgentID)
			}
		default:
			if got.Kind != model.UserKindPerson || got.AgentID != nil {
				t.Errorf("%s: person has kind %q and agent %v", read, got.Kind, got.AgentID)
			}
		}
	}

	for _, want := range []*model.User{person, agent} {
		byID, err := repo.GetByID(ctx, want.ID)
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		check("GetByID", *byID)
		byEmail, err := repo.GetByEmail(ctx, want.Email)
		if err != nil {
			t.Fatalf("GetByEmail: %v", err)
		}
		check("GetByEmail", *byEmail)
	}

	all, err := repo.ListAll(ctx)
	if err != nil {
		t.Fatalf("ListAll: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("ListAll returned %d users, want 3", len(all))
	}
	for _, u := range all {
		check("ListAll", u)
	}

	found, err := repo.Search(ctx, caller.ID, "")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(found) != 2 {
		t.Fatalf("Search returned %d users, want 2", len(found))
	}
	for _, u := range found {
		check("Search", u.User)
	}
}
