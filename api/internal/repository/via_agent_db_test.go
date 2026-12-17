package repository

// The test in this file needs Postgres: it is a TestDB_* test, which `go test`
// skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs. It runs the
// key-to-agent lookup and the comment queries that store and read the
// "via <agent>" mark (ADEVT-918) against the real schema.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

func TestDB_ViaAgent_KeysAndComments(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	agents := NewAssistantAgentRepository(db)
	chats := NewAssistantRepository(db)
	comments := NewCommentRepository(db)
	ctx := context.Background()

	text := "Design things."
	drafter := &model.AssistantAgent{Key: "drafter", Name: "Drafter", Description: "Designs", Icon: "pencil",
		Instructions: &text, ToolSet: "assistant", UnattendedRule: "off"}
	if err := agents.Create(ctx, drafter); err != nil {
		t.Fatalf("Create(drafter): %v", err)
	}

	newKey := func(name string) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := db.QueryRow(`INSERT INTO api_keys (user_id, name, key_hash, key_prefix) VALUES ($1, $2, $2, 'wvk_test') RETURNING id`,
			w.User, name).Scan(&id); err != nil {
			t.Fatalf("inserting api key %s: %v", name, err)
		}
		return id
	}
	held, unheld := newKey("held"), newKey("unheld")
	chat, err := chats.EnsureItemConversation(ctx, w.User, w.I1, drafter.ID)
	if err != nil {
		t.Fatalf("EnsureItemConversation: %v", err)
	}
	if err := chats.SetAPIKey(ctx, chat.ID, &held); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}

	got, err := chats.AgentByAPIKey(ctx, held)
	if err != nil || got == nil || got.ID != drafter.ID || got.Key != "drafter" || got.Name != "Drafter" {
		t.Fatalf("AgentByAPIKey(held) = %+v, %v; want the drafter", got, err)
	}
	for what, id := range map[string]uuid.UUID{"a key no chat holds": unheld, "an unknown key": uuid.New()} {
		if got, err := chats.AgentByAPIKey(ctx, id); got != nil || err != nil {
			t.Errorf("AgentByAPIKey(%s) = %+v, %v; want nil, nil", what, got, err)
		}
	}

	// An inline comment needs a description revision to anchor to.
	revID := uuid.New()
	if _, err := db.Exec(`INSERT INTO work_item_description_revisions (id, work_item_id, revision_number, content, content_hash)
		VALUES ($1, $2, 1000, 'text', 'hash')`, revID, w.I1); err != nil {
		t.Fatalf("inserting a revision: %v", err)
	}
	create := func(body string, via *uuid.UUID, inline bool) *model.Comment {
		t.Helper()
		c := &model.Comment{ID: uuid.New(), WorkItemID: w.I1, AuthorID: &w.User, Body: body, Visibility: "internal", ViaAgentID: via}
		if inline {
			c.Anchor = &model.CommentAnchor{RevisionID: revID, StartLine: 1, EndLine: 1, Snippet: "text", SnippetHash: "hash"}
		}
		if err := comments.Create(ctx, c); err != nil {
			t.Fatalf("Create(%s): %v", body, err)
		}
		return c
	}
	marked := create("marked", &drafter.ID, false)
	plain := create("plain", nil, false)
	create("marked inline", &drafter.ID, true)

	wantVia := func(what string, c *model.Comment, name string) {
		t.Helper()
		if name == "" {
			if c.ViaAgent != nil || c.ViaAgentID != nil {
				t.Errorf("%s: ViaAgent = %+v, ViaAgentID = %v; want neither", what, c.ViaAgent, c.ViaAgentID)
			}
			return
		}
		if c.ViaAgentID == nil || *c.ViaAgentID != drafter.ID || c.ViaAgent == nil ||
			c.ViaAgent.ID != drafter.ID || c.ViaAgent.Key != "drafter" || c.ViaAgent.Name != name || c.ViaAgent.Icon != "" {
			t.Errorf("%s: ViaAgentID = %v, ViaAgent = %+v; want the drafter, %q, no icon", what, c.ViaAgentID, c.ViaAgent, name)
		}
	}
	byBody := func(what string, list []model.Comment, err error) map[string]*model.Comment {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		m := map[string]*model.Comment{}
		for i := range list {
			m[list[i].Body] = &list[i]
		}
		return m
	}
	check := func(name string) {
		t.Helper()
		for _, c := range []struct {
			want string
			id   uuid.UUID
		}{{name, marked.ID}, {"", plain.ID}} {
			got, err := comments.GetByID(ctx, c.id)
			if err != nil {
				t.Fatalf("GetByID: %v", err)
			}
			wantVia("GetByID "+got.Body, got, c.want)
		}
		for _, visibility := range []string{"", "internal"} {
			list, err := comments.ListByWorkItem(ctx, w.I1, visibility)
			m := byBody("ListByWorkItem "+visibility, list, err)
			if len(m) != 3 {
				t.Fatalf("ListByWorkItem(%q) = %d comments, want 3", visibility, len(m))
			}
			wantVia("ListByWorkItem "+visibility+" marked", m["marked"], name)
			wantVia("ListByWorkItem "+visibility+" plain", m["plain"], "")
			wantVia("ListByWorkItem "+visibility+" marked inline", m["marked inline"], name)
		}
		list, err := comments.ListInlineByWorkItem(ctx, w.I1)
		m := byBody("ListInlineByWorkItem", list, err)
		if len(m) != 1 || m["marked inline"] == nil || m["marked inline"].Anchor == nil {
			t.Fatalf("ListInlineByWorkItem = %+v, want the one inline comment", m)
		}
		wantVia("ListInlineByWorkItem", m["marked inline"], name)
	}
	check("Drafter")

	drafter.Name = "Planner"
	if err := agents.Update(ctx, drafter); err != nil {
		t.Fatalf("Update(drafter): %v", err)
	}
	check("Planner")

	if _, err := db.Exec(`UPDATE assistant_agents SET deleted_at = now() WHERE id = $1`, drafter.ID); err != nil {
		t.Fatalf("soft-deleting the agent: %v", err)
	}
	check("Planner")
	if got, err := chats.AgentByAPIKey(ctx, held); err != nil || got == nil || got.Key != "drafter" {
		t.Errorf("AgentByAPIKey(held) after the delete = %+v, %v; want the deleted agent, still", got, err)
	}

	// An edit never writes the mark: clear it on the struct, and the row keeps it.
	marked.Body = "edited"
	marked.ViaAgentID = nil
	if err := comments.Update(ctx, marked); err != nil {
		t.Fatalf("Update: %v", err)
	}
	got2, err := comments.GetByID(ctx, marked.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got2.Body != "edited" || got2.ViaAgentID == nil || *got2.ViaAgentID != drafter.ID {
		t.Errorf("after Update, body %q ViaAgentID %v; want edited and the drafter's id", got2.Body, got2.ViaAgentID)
	}
}

// TestDB_ViaAgent_SessionKeys: a live loom session that runs as an agent marks
// what its key does, whether the key is the session's current one or one still
// pending for a start in flight. A plain session's key, and any key of an ended
// session, name no agent.
func TestDB_ViaAgent_SessionKeys(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	agents := NewAssistantAgentRepository(db)
	chats := NewAssistantRepository(db)
	comments := NewCommentRepository(db)
	ctx := context.Background()

	text := "Review things."
	reviewer := &model.AssistantAgent{Key: "reviewer", Name: "Reviewer", Description: "Reviews", Icon: "eye",
		Instructions: &text, ToolSet: "assistant", UnattendedRule: "off"}
	if err := agents.Create(ctx, reviewer); err != nil {
		t.Fatalf("Create(reviewer): %v", err)
	}

	newKey := func(name string) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := db.QueryRow(`INSERT INTO api_keys (user_id, name, key_hash, key_prefix) VALUES ($1, $2, $2, 'wvk_test') RETURNING id`,
			w.User, name).Scan(&id); err != nil {
			t.Fatalf("inserting api key %s: %v", name, err)
		}
		return id
	}
	// session inserts a live loom session on an item; agent is nil for a plain one.
	session := func(item uuid.UUID, agent *uuid.UUID, current *uuid.UUID, pending ...uuid.UUID) uuid.UUID {
		t.Helper()
		ids := make([]string, 0, len(pending))
		for _, k := range pending {
			ids = append(ids, k.String())
		}
		var id uuid.UUID
		if err := db.QueryRow(`INSERT INTO loom_sessions (work_item_id, loom_workspace, title, status, agent_id, api_key_id, pending_key_ids)
			VALUES ($1, 'ws', 'session', 'running', $2, $3, $4::uuid[]) RETURNING id`,
			item, agent, current, pq.Array(ids)).Scan(&id); err != nil {
			t.Fatalf("inserting a session: %v", err)
		}
		return id
	}
	wantAgent := func(what string, key uuid.UUID, want *model.AssistantAgent) {
		t.Helper()
		got, err := chats.AgentByAPIKey(ctx, key)
		if err != nil {
			t.Fatalf("AgentByAPIKey(%s): %v", what, err)
		}
		switch {
		case want == nil && got != nil:
			t.Errorf("AgentByAPIKey(%s) = %+v; want nil", what, got)
		case want != nil && (got == nil || got.ID != want.ID || got.Key != want.Key || got.Name != want.Name):
			t.Errorf("AgentByAPIKey(%s) = %+v; want the %s", what, got, want.Key)
		}
	}

	current, pending, plain, other := newKey("current"), newKey("pending"), newKey("plain"), newKey("other")
	live := session(w.I1, &reviewer.ID, &current, pending)
	session(w.I2, nil, &plain)
	wantAgent("a live session's current key", current, reviewer)
	wantAgent("a live session's pending key", pending, reviewer)
	wantAgent("a plain session's key", plain, nil)
	wantAgent("a key nothing holds", other, nil)

	// A comment written with the session's key reads back marked.
	c := &model.Comment{ID: uuid.New(), WorkItemID: w.I1, AuthorID: &w.User, Body: "from a session", Visibility: "internal", ViaAgentID: &reviewer.ID}
	if err := comments.Create(ctx, c); err != nil {
		t.Fatalf("Create(comment): %v", err)
	}
	got, err := comments.GetByID(ctx, c.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.ViaAgent == nil || got.ViaAgent.Key != "reviewer" || got.ViaAgent.Name != "Reviewer" {
		t.Errorf("comment ViaAgent = %+v; want the reviewer's key and name", got.ViaAgent)
	}

	// Ending a session clears its keys in production; the lookup also ignores an
	// ended row that still holds them, so a key can never outlive its session.
	if _, err := db.Exec(`UPDATE loom_sessions SET ended_at = now() WHERE id = $1`, live); err != nil {
		t.Fatalf("ending the session: %v", err)
	}
	wantAgent("an ended session's current key", current, nil)
	wantAgent("an ended session's pending key", pending, nil)
}
