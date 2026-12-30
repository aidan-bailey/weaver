package repository

// TestDB_* tests: they need Postgres, so `go test` skips them without
// WEAVER_TEST_DATABASE_URL and `make test-db` runs them.

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// TestDB_Inbox_ListNamesEachRowsProject pins the project ID on each inbox row.
// Two namespaces can use one project key, so the key alone can't say whose SLA
// targets a row takes.
func TestDB_Inbox_ListNamesEachRowsProject(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	ctx := context.Background()
	if _, err := db.Exec(`UPDATE projects SET key = 'SAME' WHERE id IN ($1, $2)`, w.P1, w.P3); err != nil {
		t.Fatalf("giving two namespaces' projects one key: %v", err)
	}

	inbox := NewInboxRepository(db)
	want := []struct{ item, project uuid.UUID }{{w.I1, w.P1}, {w.I3, w.P3}}
	for i, row := range want {
		item := &model.InboxItem{ID: uuid.New(), UserID: w.User, WorkItemID: row.item, Position: (i + 1) * model.InboxPositionGap}
		if err := inbox.Add(ctx, item); err != nil {
			t.Fatalf("adding item %d: %v", i, err)
		}
	}

	list, err := inbox.List(ctx, w.User, true, "", nil, nil, nil, 50)
	if err != nil {
		t.Fatalf("listing: %v", err)
	}
	if len(list.Items) != len(want) {
		t.Fatalf("got %d rows, want %d", len(list.Items), len(want))
	}
	for i, row := range want {
		got := list.Items[i]
		if got.WorkItemID != row.item || got.ProjectID != row.project || got.ProjectKey != "SAME" {
			t.Errorf("row %d = item %s of project %s (%s), want item %s of project %s (SAME)",
				i, got.WorkItemID, got.ProjectID, got.ProjectKey, row.item, row.project)
		}
	}
}
