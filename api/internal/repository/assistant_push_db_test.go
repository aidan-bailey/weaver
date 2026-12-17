package repository

// The tests in this file need Postgres: they are TestDB_* tests, which
// `go test` skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs.
// They cover the chat verdicts the push check claims (ClaimDueAttention), the
// mark a new turn or verdict clears, and the migration's backfill.

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// chatWorld is an item chat whose last turn asked its owner something, the
// owner an admin, the verdict stored at `at` through SetAttention.
type chatWorld struct {
	labelWorld
	db   *sql.DB
	repo *AssistantRepository
	conv uuid.UUID
	at   time.Time
	turn int64
}

func seedChatWorld(t *testing.T, db *sql.DB, w labelWorld) chatWorld {
	t.Helper()
	runSQL(t, db, `UPDATE users SET global_role = 'admin' WHERE id = $1`, w.User)
	runSQL(t, db, `UPDATE work_items SET title = 'A title' WHERE id = $1`, w.I1)
	c := chatWorld{labelWorld: w, db: db, repo: NewAssistantRepository(db), conv: uuid.New(), at: waitAt(10, 0, 0)}
	runSQL(t, db, `INSERT INTO assistant_conversations (id, user_id, work_item_id, agent_id)
		VALUES ($1, $2, $3, (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin))`, c.conv, w.User, w.I1)
	c.ask(t, c.at)
	return c
}

// ask clears the chat's verdict, as a reply does, then stores a needs_you verdict at at.
func (c *chatWorld) ask(t *testing.T, at time.Time) {
	t.Helper()
	ctx := context.Background()
	turn, err := c.repo.ClearAttention(ctx, c.conv)
	if err != nil {
		t.Fatalf("ClearAttention: %v", err)
	}
	c.turn = turn
	c.store(t, "needs_you", at)
}

// store stores a verdict for the current turn.
func (c *chatWorld) store(t *testing.T, verdict string, at time.Time) {
	t.Helper()
	ok, err := c.repo.SetAttention(context.Background(), c.conv, c.turn, model.AssistantAttention{Verdict: verdict, Gist: "Which file?", At: at})
	if err != nil || !ok {
		t.Fatalf("SetAttention = %v, %v, want it stored", ok, err)
	}
}

func (c chatWorld) claim(t *testing.T, startedBy, now time.Time) []model.DueChatWait {
	t.Helper()
	got, err := c.repo.ClaimDueAttention(context.Background(), startedBy, now)
	if err != nil {
		t.Fatalf("ClaimDueAttention: %v", err)
	}
	return got
}

// notifiedAt reads attention_notified_at of the chat, in UTC; nil is null.
func (c chatWorld) notifiedAt(t *testing.T) *time.Time {
	t.Helper()
	var n sql.NullTime
	if err := c.db.QueryRow(`SELECT attention_notified_at FROM assistant_conversations WHERE id = $1`, c.conv).Scan(&n); err != nil {
		t.Fatalf("reading attention_notified_at: %v", err)
	}
	if !n.Valid {
		return nil
	}
	return waitPtr(n.Time.UTC())
}

func TestDB_ClaimDueAttention_OnceEach(t *testing.T) {
	db := dbtest.Migrated(t)
	c := seedChatWorld(t, db, seedLabelWorld(t, db))
	now := c.at.Add(time.Minute + 5*time.Second)

	if got := c.claim(t, c.at.Add(-time.Second), now); len(got) != 0 {
		t.Fatalf("a verdict younger than the delay was claimed: %+v", got)
	}
	if n := c.notifiedAt(t); n != nil {
		t.Fatalf("an early claim marked the chat at %s", n)
	}

	got := c.claim(t, c.at, now)
	if len(got) != 1 {
		t.Fatalf("claimed %d chat verdicts, want 1: %+v", len(got), got)
	}
	want := model.DueChatWait{
		ConversationID: c.conv, UserID: c.User, Namespace: "n1", ProjectKey: "P1", ItemNumber: 1, ItemTitle: "A title",
		AgentKey: "assistant", AgentName: got[0].AgentName, Gist: "Which file?", AttentionAt: c.at,
	}
	if want.AgentName == "" {
		t.Errorf("the agent's name came back empty")
	}
	if !got[0].AttentionAt.Equal(want.AttentionAt) || got[0].AttentionAt.Location() != time.UTC {
		t.Errorf("AttentionAt = %s, want %s in UTC", got[0].AttentionAt, want.AttentionAt)
	}
	got[0].AttentionAt = want.AttentionAt
	if got[0] != want {
		t.Errorf("claimed %+v, want %+v", got[0], want)
	}
	if n := c.notifiedAt(t); n == nil || !n.Equal(now) {
		t.Errorf("attention_notified_at = %v, want %s", n, now)
	}

	if again := c.claim(t, c.at, now.Add(time.Minute)); len(again) != 0 {
		t.Errorf("the same verdict was claimed twice: %+v", again)
	}
}

func TestDB_ClaimDueAttention_OnlyWhatTheFeedShows(t *testing.T) {
	// Each case breaks the world with one statement, finds nothing due, then
	// mends it with another and finds the chat due: the claim failed for that
	// reason alone.
	cases := []struct{ name, breaks, mends string }{
		{"the verdict is done",
			`UPDATE assistant_conversations SET attention_verdict = 'done'`,
			`UPDATE assistant_conversations SET attention_verdict = 'needs_you'`},
		{"under a minute old",
			`UPDATE assistant_conversations SET attention_at = attention_at + interval '30 seconds'`,
			`UPDATE assistant_conversations SET attention_at = attention_at - interval '30 seconds'`},
		{"the chat is closed",
			`UPDATE assistant_conversations SET closed_at = now()`,
			`UPDATE assistant_conversations SET closed_at = NULL`},
		{"the item is deleted",
			`UPDATE work_items SET deleted_at = now()`,
			`UPDATE work_items SET deleted_at = NULL`},
		{"the project is deleted",
			`UPDATE projects SET deleted_at = now()`,
			`UPDATE projects SET deleted_at = NULL`},
		{"the agent is deleted",
			// A built-in agent can not be deleted, so the chat moves to a custom agent that is.
			`WITH a AS (INSERT INTO assistant_agents (key, name, description, icon, instructions, tool_set, deleted_at)
			     VALUES ('mine', 'Mine', 'd', 'i', 'x', 'assistant', now()) RETURNING id)
			 UPDATE assistant_conversations SET agent_id = (SELECT id FROM a)`,
			`UPDATE assistant_agents SET deleted_at = NULL WHERE key = 'mine'`},
		{"the owner is no longer an admin",
			`UPDATE users SET global_role = 'user'`,
			`UPDATE users SET global_role = 'admin'`},
		{"the owner is inactive",
			`UPDATE users SET is_active = false`,
			`UPDATE users SET is_active = true`},
		{"a General chat, with no item",
			`UPDATE assistant_conversations SET work_item_id = NULL`,
			`UPDATE assistant_conversations SET work_item_id = (SELECT id FROM work_items LIMIT 1)`},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			db := dbtest.Migrated(t)
			c := seedChatWorld(t, db, seedLabelWorld(t, db))
			// seedLabelWorld has five items; the chat's is the first, which the mend must name.
			mends := strings.Replace(tt.mends, "(SELECT id FROM work_items LIMIT 1)", "'"+c.I1.String()+"'", 1)
			now := c.at.Add(time.Minute)

			runSQL(t, db, tt.breaks)
			if got := c.claim(t, c.at, now); len(got) != 0 {
				t.Fatalf("claimed %+v with the world broken", got)
			}
			if n := c.notifiedAt(t); n != nil {
				t.Fatalf("a claim that found nothing marked the chat at %s", n)
			}
			runSQL(t, db, mends)
			if got := c.claim(t, c.at, now); len(got) != 1 {
				t.Fatalf("claimed %d with the world mended, want 1: the case broke something else", len(got))
			}
		})
	}
}

func TestDB_Attention_ANewTurnOrVerdictClearsTheMark(t *testing.T) {
	db := dbtest.Migrated(t)
	c := seedChatWorld(t, db, seedLabelWorld(t, db))
	now := c.at.Add(time.Minute)

	if got := c.claim(t, c.at, now); len(got) != 1 {
		t.Fatalf("claimed %d, want 1", len(got))
	}
	if c.notifiedAt(t) == nil {
		t.Fatal("the claim left no mark")
	}

	// The user replies: the verdict is gone and so is the mark.
	if _, err := c.repo.ClearAttention(context.Background(), c.conv); err != nil {
		t.Fatalf("ClearAttention: %v", err)
	}
	if n := c.notifiedAt(t); n != nil {
		t.Errorf("after a reply the mark is %s, want null", n)
	}

	// The next turn asks again: no mark, and due a minute after its time.
	c.ask(t, c.at.Add(5*time.Minute))
	if n := c.notifiedAt(t); n != nil {
		t.Errorf("a new verdict came with the mark %s, want null", n)
	}
	askedAt := c.at.Add(5 * time.Minute)
	if got := c.claim(t, askedAt.Add(-time.Second), askedAt.Add(time.Minute)); len(got) != 0 {
		t.Errorf("claimed a verdict that is under a minute old: %+v", got)
	}
	if got := c.claim(t, askedAt, askedAt.Add(time.Minute)); len(got) != 1 {
		t.Errorf("claimed %d a minute after the new verdict, want 1", len(got))
	}

	// A fresh verdict for the same turn (the judgement run again) is a new wait too.
	if c.notifiedAt(t) == nil {
		t.Fatal("the second claim left no mark")
	}
	c.store(t, "needs_you", askedAt.Add(10*time.Minute))
	if n := c.notifiedAt(t); n != nil {
		t.Errorf("a verdict stored again kept the mark %s, want null", n)
	}
}

func TestDB_FeedPushBackfill_LeavesNothingDue(t *testing.T) {
	// The migration's backfill must leave what already waits at deploy time marked as told.
	// Both of its UPDATE statements are run as the migration wrote them, on rows in the state
	// before it: new columns null.
	raw, err := os.ReadFile("../database/migrations/000123_feed_push.up.sql")
	if err != nil {
		t.Fatalf("reading the migration: %v", err)
	}
	var kept []string
	var body strings.Builder
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "--") {
			body.WriteString(line + "\n")
		}
	}
	for _, stmt := range strings.Split(body.String(), ";") {
		if stmt = strings.TrimSpace(stmt); strings.HasPrefix(stmt, "UPDATE") {
			kept = append(kept, stmt)
		}
	}
	if len(kept) != 2 {
		t.Fatalf("found %d UPDATE statements in the migration, want exactly 2 (one per kind of wait): %q", len(kept), kept)
	}

	s := seedClaimWorld(t) // a session waiting on an assignee who is a member
	runSQL(t, s.db, `UPDATE users SET global_role = 'admin' WHERE id = $1`, s.User)
	c := chatWorld{labelWorld: s.labelWorld, db: s.db, repo: NewAssistantRepository(s.db), conv: uuid.New(), at: waitAt(10, 0, 0)}
	runSQL(t, s.db, `INSERT INTO assistant_conversations (id, user_id, work_item_id, agent_id)
		VALUES ($1, $2, $3, (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin))`, c.conv, s.User, s.I1)
	c.ask(t, c.at)

	// Before the migration there were no new columns: null them.
	runSQL(t, s.db, `UPDATE loom_sessions SET wait_since = NULL, wait_notified_at = NULL`)
	runSQL(t, s.db, `UPDATE assistant_conversations SET attention_notified_at = NULL`)
	for _, stmt := range kept {
		runSQL(t, s.db, stmt)
	}

	if _, notified := waitColumns(t, s.db, s.session); notified == nil {
		t.Error("the backfill left the waiting session unmarked")
	}
	if c.notifiedAt(t) == nil {
		t.Error("the backfill left the chat with a verdict unmarked")
	}
	startedBy := time.Now().UTC().Add(time.Hour)
	if got := s.claim(t, startedBy, startedBy); len(got) != 0 {
		t.Errorf("a session wait was due after the backfill: %+v", got)
	}
	if got := c.claim(t, startedBy, startedBy); len(got) != 0 {
		t.Errorf("a chat verdict was due after the backfill: %+v", got)
	}
}

func TestDB_PushTarget(t *testing.T) {
	db := dbtest.Migrated(t)
	c := seedChatWorld(t, db, seedLabelWorld(t, db))
	ctx := context.Background()

	got, err := c.repo.PushTarget(ctx, c.conv)
	if err != nil {
		t.Fatalf("PushTarget: %v", err)
	}
	if got == nil || got.UserID != c.User || got.Namespace != "n1" || got.ProjectKey != "P1" || got.ItemNumber != 1 ||
		got.ItemTitle != "A title" || got.AgentKey != "assistant" || got.AgentName == "" {
		t.Errorf("PushTarget = %+v, want the owner, the item P1-1 and the Assistant agent", got)
	}

	// No verdict is needed, and nothing is marked: the lookup reads only.
	if n := c.notifiedAt(t); n != nil {
		t.Errorf("PushTarget marked the chat at %s", n)
	}

	// Each case breaks the world with one statement and finds no target; then mends it and finds one.
	cases := []struct{ name, breaks, mends string }{
		{"a General chat, with no item",
			`UPDATE assistant_conversations SET work_item_id = NULL`,
			`UPDATE assistant_conversations SET work_item_id = '` + c.I1.String() + `'`},
		{"a closed chat",
			`UPDATE assistant_conversations SET closed_at = now()`,
			`UPDATE assistant_conversations SET closed_at = NULL`},
		{"a deleted item",
			`UPDATE work_items SET deleted_at = now()`,
			`UPDATE work_items SET deleted_at = NULL`},
		{"a deleted project",
			`UPDATE projects SET deleted_at = now()`,
			`UPDATE projects SET deleted_at = NULL`},
		{"a deleted agent",
			// A built-in agent can not be deleted, so the chat moves to a custom agent that is.
			`WITH a AS (INSERT INTO assistant_agents (key, name, description, icon, instructions, tool_set, deleted_at)
			     VALUES ('mine', 'Mine', 'd', 'i', 'x', 'assistant', now()) RETURNING id)
			 UPDATE assistant_conversations SET agent_id = (SELECT id FROM a)`,
			`UPDATE assistant_agents SET deleted_at = NULL WHERE key = 'mine'`},
		{"an owner who is no longer an admin",
			`UPDATE users SET global_role = 'user'`,
			`UPDATE users SET global_role = 'admin'`},
		{"an inactive owner",
			`UPDATE users SET is_active = false`,
			`UPDATE users SET is_active = true`},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			runSQL(t, db, tt.breaks)
			if got, err := c.repo.PushTarget(ctx, c.conv); !errors.Is(err, model.ErrNotFound) || got != nil {
				t.Fatalf("PushTarget = %+v, %v with the world broken, want model.ErrNotFound", got, err)
			}
			runSQL(t, db, tt.mends)
			if got, err := c.repo.PushTarget(ctx, c.conv); err != nil || got == nil {
				t.Fatalf("PushTarget = %+v, %v with the world mended, want the target: the case broke something else", got, err)
			}
		})
	}

	if _, err := c.repo.PushTarget(ctx, uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("PushTarget of an unknown conversation = %v, want model.ErrNotFound", err)
	}
}
