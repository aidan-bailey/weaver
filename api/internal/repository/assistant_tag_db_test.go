package repository

// The test in this file needs Postgres: it is a TestDB_* test, which `go test`
// skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs. The actor's
// fallbacks are a COALESCE over a join that only the database evaluates.

import (
	"context"
	"testing"
	"time"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

func TestDB_TagActivity_ActorOfEachKindOfEvent(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAssistantTagRepository(db)

	base := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	events := []struct {
		offset    time.Duration
		actorID   any
		actorType string
		metadata  string
	}{
		{1 * time.Minute, nil, "system_key", `{"key_name":"Deploy key"}`},
		{2 * time.Minute, nil, "system_key", `{}`}, // migration 000110's complexity_cleared shape
		{3 * time.Minute, w.User, "user", `{}`},
		{4 * time.Minute, nil, "user", `{}`}, // an event whose user is gone has no name to show
	}
	for _, e := range events {
		if _, err := db.Exec(`INSERT INTO work_item_events (work_item_id, actor_id, actor_type, event_type, metadata, created_at)
			VALUES ($1, $2, $3, 'updated', $4::jsonb, $5)`, w.I1, e.actorID, e.actorType, e.metadata, base.Add(e.offset)); err != nil {
			t.Fatalf("seeding an event: %v", err)
		}
	}

	got, err := r.ProjectActivity(context.Background(), w.P1, base, 10)
	if err != nil {
		t.Fatal(err)
	}
	// Newest first.
	want := []string{"", "Seed", "System", "Deploy key"}
	if len(got) != len(want) {
		t.Fatalf("ProjectActivity returned %d events, want %d: %+v", len(got), len(want), got)
	}
	for i, a := range got {
		if a.Actor != want[i] {
			t.Errorf("event %d: actor %q, want %q", i, a.Actor, want[i])
		}
	}
}
