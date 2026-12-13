package repository

// The test in this file needs Postgres: it is a TestDB_* test, which `go test`
// skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs. It runs the
// document upsert's ON CONFLICT and the item scoping joins, which only the real
// table's unique key and foreign keys decide.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

func TestDB_LoomSessionDocument_UpsertReplacesAndScopesToItem(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSessionDocumentRepository(db)
	ctx := context.Background()

	session := func(itemID uuid.UUID) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := db.QueryRow(`INSERT INTO loom_sessions (work_item_id, loom_workspace, title, status)
			VALUES ($1, 'ws', 'session', 'running') RETURNING id`, itemID).Scan(&id); err != nil {
			t.Fatalf("seeding a session: %v", err)
		}
		return id
	}
	s1, s2 := session(w.I1), session(w.I2)

	updated := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	doc := func(rowID uuid.UUID, kind, path, title string) *model.LoomSessionDocument {
		return &model.LoomSessionDocument{
			LoomSessionRowID: rowID, Kind: kind, Path: path, Title: title, FlowPlan: "plan-a",
			LoomUpdatedAt: &updated, Bytes: 12, StorageKey: "docs/" + path,
		}
	}

	// A plan is written before the design, so ordering is by kind, not insertion.
	plan := doc(s1, model.LoomDocumentPlan, "docs/plan.md", "Plan")
	design := doc(s1, model.LoomDocumentDesign, "docs/design.md", "Design")
	other := doc(s2, model.LoomDocumentDesign, "docs/design.md", "Other design")
	for _, d := range []*model.LoomSessionDocument{plan, design, other} {
		if err := r.Upsert(ctx, d); err != nil {
			t.Fatalf("Upsert(%s): %v", d.Path, err)
		}
		if d.ID == uuid.Nil || d.CreatedAt.IsZero() || d.UpdatedAt.IsZero() {
			t.Fatalf("Upsert(%s) left ID/CreatedAt/UpdatedAt unset: %+v", d.Path, d)
		}
	}

	// The same (session, kind, path) with a new title replaces the row.
	again := doc(s1, model.LoomDocumentDesign, "docs/design.md", "Design, revised")
	again.Cut = true
	if err := r.Upsert(ctx, again); err != nil {
		t.Fatalf("second Upsert: %v", err)
	}
	if again.ID != design.ID {
		t.Errorf("second Upsert ID = %v, want the first's %v", again.ID, design.ID)
	}
	if !again.CreatedAt.Equal(design.CreatedAt) {
		t.Errorf("second Upsert CreatedAt = %v, want the first's %v", again.CreatedAt, design.CreatedAt)
	}
	if !again.UpdatedAt.After(design.UpdatedAt) {
		t.Errorf("second Upsert UpdatedAt = %v, want after %v", again.UpdatedAt, design.UpdatedAt)
	}

	forItem, err := r.ListForItem(ctx, w.I1)
	if err != nil {
		t.Fatalf("ListForItem: %v", err)
	}
	if len(forItem) != 2 {
		t.Fatalf("ListForItem returned %d documents, want 2: %+v", len(forItem), forItem)
	}
	if forItem[0].Kind != model.LoomDocumentDesign || forItem[1].Kind != model.LoomDocumentPlan {
		t.Errorf("ListForItem kinds = %q, %q; want design before plan", forItem[0].Kind, forItem[1].Kind)
	}
	if forItem[0].ID != design.ID || forItem[0].Title != "Design, revised" || !forItem[0].Cut {
		t.Errorf("ListForItem[0] = %+v, want the replaced design", forItem[0])
	}
	if forItem[0].LoomUpdatedAt == nil || !forItem[0].LoomUpdatedAt.Equal(updated) || forItem[0].LoomUpdatedAt.Location() != time.UTC {
		t.Errorf("ListForItem[0].LoomUpdatedAt = %v, want %v in UTC", forItem[0].LoomUpdatedAt, updated)
	}

	bySession, err := r.ListBySession(ctx, s1)
	if err != nil {
		t.Fatalf("ListBySession: %v", err)
	}
	if len(bySession) != 2 || bySession[0].ID != design.ID || bySession[1].ID != plan.ID {
		t.Errorf("ListBySession = %+v, want the design then the plan of the session", bySession)
	}

	got, err := r.GetForItem(ctx, design.ID, w.I1)
	if err != nil {
		t.Fatalf("GetForItem(own item): %v", err)
	}
	if got.Title != "Design, revised" || got.StorageKey != "docs/docs/design.md" {
		t.Errorf("GetForItem = %+v", got)
	}
	if _, err := r.GetForItem(ctx, design.ID, w.I2); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("GetForItem(the other item): err = %v, want ErrNotFound", err)
	}
}
