package repository

// The test in this file needs Postgres: it is a TestDB_* test, which `go test`
// skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs. The turn
// guard on a stored verdict is a WHERE clause only the database evaluates.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/attention"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

func TestDB_AssistantAttention_LateAnswerDropped(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAssistantRepository(db)
	ctx := context.Background()

	conv := uuid.New()
	if _, err := db.Exec(`INSERT INTO assistant_conversations (id, user_id, work_item_id, agent_id)
		VALUES ($1, $2, $3, (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin))`,
		conv, w.User, w.I1); err != nil {
		t.Fatalf("seeding the chat: %v", err)
	}
	got, err := r.GetConversation(ctx, conv)
	if err != nil {
		t.Fatal(err)
	}
	if got.Attention != nil || got.AttentionTurn != 0 {
		t.Fatalf("a new chat: Attention = %+v, AttentionTurn = %d, want nil and 0", got.Attention, got.AttentionTurn)
	}

	clear := func(want int64) {
		t.Helper()
		turn, err := r.ClearAttention(ctx, conv)
		if err != nil || turn != want {
			t.Fatalf("ClearAttention = %d, %v, want %d", turn, err, want)
		}
	}
	set := func(turn int64, verdict string, want bool) {
		t.Helper()
		at := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
		ok, err := r.SetAttention(ctx, conv, turn, model.AssistantAttention{Verdict: verdict, Gist: "Which branch?", At: at})
		if err != nil || ok != want {
			t.Fatalf("SetAttention(turn %d) = %v, %v, want %v", turn, ok, err, want)
		}
	}
	verdict := func() *model.AssistantAttention {
		t.Helper()
		c, err := r.GetConversation(ctx, conv)
		if err != nil {
			t.Fatal(err)
		}
		return c.Attention
	}

	clear(1)
	set(1, attention.NeedsYou, true)
	a := verdict()
	if a == nil || a.Verdict != attention.NeedsYou || a.Gist != "Which branch?" || !a.At.Equal(time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)) || a.At.Location() != time.UTC {
		t.Fatalf("stored verdict = %+v, want needs_you, the gist and the time in UTC", a)
	}

	clear(2)
	if a := verdict(); a != nil {
		t.Fatalf("after the reply the verdict = %+v, want none", a)
	}
	set(1, attention.Done, false) // the answer for turn 1 arrives late
	if a := verdict(); a != nil {
		t.Fatalf("a late answer landed: %+v", a)
	}

	if err := r.SetClosed(ctx, conv, true); err != nil {
		t.Fatal(err)
	}
	set(2, attention.Done, false) // the current turn, but the tab is closed
	if a := verdict(); a != nil {
		t.Fatalf("a verdict landed on a closed chat: %+v", a)
	}
}
