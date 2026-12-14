package repository

// The test in this file needs Postgres: it is a TestDB_* test, which `go test`
// skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs. It runs the
// key-to-agent lookup and the comment queries that store and read the
// "via <agent>" mark (ADEVT-918) against the real schema.

import (
	"context"
	"testing"

	"github.com/google/uuid"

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
	designer := &model.AssistantAgent{Key: "designer", Name: "Designer", Description: "Designs", Icon: "pencil",
		Instructions: &text, ToolSet: "assistant", UnattendedRule: "off"}
	if err := agents.Create(ctx, designer); err != nil {
		t.Fatalf("Create(designer): %v", err)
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
	chat, err := chats.EnsureItemConversation(ctx, w.User, w.I1, designer.ID)
	if err != nil {
		t.Fatalf("EnsureItemConversation: %v", err)
	}
	if err := chats.SetAPIKey(ctx, chat.ID, &held); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}

	got, err := chats.AgentByAPIKey(ctx, held)
	if err != nil || got == nil || got.ID != designer.ID || got.Key != "designer" || got.Name != "Designer" {
		t.Fatalf("AgentByAPIKey(held) = %+v, %v; want the designer", got, err)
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
	marked := create("marked", &designer.ID, false)
	plain := create("plain", nil, false)
	create("marked inline", &designer.ID, true)

	wantVia := func(what string, c *model.Comment, name string) {
		t.Helper()
		if name == "" {
			if c.ViaAgent != nil || c.ViaAgentID != nil {
				t.Errorf("%s: ViaAgent = %+v, ViaAgentID = %v; want neither", what, c.ViaAgent, c.ViaAgentID)
			}
			return
		}
		if c.ViaAgentID == nil || *c.ViaAgentID != designer.ID || c.ViaAgent == nil ||
			c.ViaAgent.ID != designer.ID || c.ViaAgent.Key != "designer" || c.ViaAgent.Name != name || c.ViaAgent.Icon != "" {
			t.Errorf("%s: ViaAgentID = %v, ViaAgent = %+v; want the designer, %q, no icon", what, c.ViaAgentID, c.ViaAgent, name)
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
	check("Designer")

	designer.Name = "Planner"
	if err := agents.Update(ctx, designer); err != nil {
		t.Fatalf("Update(designer): %v", err)
	}
	check("Planner")

	if _, err := db.Exec(`UPDATE assistant_agents SET deleted_at = now() WHERE id = $1`, designer.ID); err != nil {
		t.Fatalf("soft-deleting the agent: %v", err)
	}
	check("Planner")
	if got, err := chats.AgentByAPIKey(ctx, held); err != nil || got == nil || got.Key != "designer" {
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
	if got2.Body != "edited" || got2.ViaAgentID == nil || *got2.ViaAgentID != designer.ID {
		t.Errorf("after Update, body %q ViaAgentID %v; want edited and the designer's id", got2.Body, got2.ViaAgentID)
	}
}
