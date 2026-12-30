package repository

// TestDB_* tests: they need Postgres, so `go test` skips them without
// WEAVER_TEST_DATABASE_URL and `make test-db` runs them.

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// TestDB_NameTaken_IsAlreadyExists pins, for each table whose name is unique in
// its scope, that a second row with the name and a rename to it are
// model.ErrAlreadyExists, that the same name in another scope is fine, and that
// saving a row under its own name still works.
func TestDB_NameTaken_IsAlreadyExists(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	ctx := context.Background()

	queues, teams := NewQueueRepository(db), NewTeamRepository(db)
	categories, lists := NewQueueCategoryRepository(db), NewEscalationRepository(db)
	queue := func(id, scope uuid.UUID, name string) *model.Queue {
		return &model.Queue{ID: id, ProjectID: scope, Name: name, QueueType: model.QueueTypeGeneral, DefaultPriority: model.PriorityMedium}
	}
	q1, q2 := uuid.New(), uuid.New()
	for id, name := range map[uuid.UUID]string{q1: "Holds categories 1", q2: "Holds categories 2"} {
		if err := queues.Create(ctx, queue(id, w.P1, name)); err != nil {
			t.Fatalf("creating the categories' queue: %v", err)
		}
	}

	tests := []struct {
		what          string
		scope, other  uuid.UUID
		create, write func(id, scope uuid.UUID, name string) error
	}{
		{"queue", w.P1, w.P2,
			func(id, scope uuid.UUID, name string) error { return queues.Create(ctx, queue(id, scope, name)) },
			func(id, scope uuid.UUID, name string) error { return queues.Update(ctx, queue(id, scope, name)) }},
		{"queue category", q1, q2,
			func(id, scope uuid.UUID, name string) error {
				return categories.Create(ctx, &model.QueueCategory{ID: id, QueueID: scope, Name: name})
			},
			func(id, scope uuid.UUID, name string) error {
				return categories.Update(ctx, &model.QueueCategory{ID: id, QueueID: scope, Name: name})
			}},
		{"team", w.P1, w.P2,
			func(id, scope uuid.UUID, name string) error {
				return teams.Create(ctx, &model.Team{ID: id, ProjectID: scope, Name: name})
			},
			func(id, scope uuid.UUID, name string) error {
				return teams.Update(ctx, &model.Team{ID: id, ProjectID: scope, Name: name})
			}},
		{"escalation list", w.P1, w.P2,
			func(id, scope uuid.UUID, name string) error {
				return lists.Create(ctx, &model.EscalationList{ID: id, ProjectID: scope, Name: name})
			},
			func(id, scope uuid.UUID, name string) error {
				return lists.Update(ctx, &model.EscalationList{ID: id, ProjectID: scope, Name: name})
			}},
	}
	for _, tt := range tests {
		t.Run(tt.what, func(t *testing.T) {
			second := uuid.New()
			for _, row := range []struct {
				id, scope uuid.UUID
				name      string
			}{{uuid.New(), tt.scope, "First"}, {second, tt.scope, "Second"}, {uuid.New(), tt.other, "First"}} {
				if err := tt.create(row.id, row.scope, row.name); err != nil {
					t.Fatalf("creating %q: %v", row.name, err)
				}
			}
			if err := tt.create(uuid.New(), tt.scope, "First"); !errors.Is(err, model.ErrAlreadyExists) {
				t.Errorf("creating a second First = %v, want ErrAlreadyExists", err)
			}
			if err := tt.write(second, tt.scope, "First"); !errors.Is(err, model.ErrAlreadyExists) {
				t.Errorf("renaming Second to First = %v, want ErrAlreadyExists", err)
			}
			if err := tt.write(second, tt.scope, "Second"); err != nil {
				t.Errorf("saving Second under its own name = %v, want nil", err)
			}
		})
	}
}
