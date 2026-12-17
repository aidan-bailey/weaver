package repository

// The test in this file needs Postgres: it is a TestDB_* test, which `go test`
// skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs. It runs every
// query AssistantAgentRepository has and every conversation query the agents
// changed, against the real partial unique indexes.

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

func TestDB_AssistantAgents_ChatsPerAgent(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	agents := NewAssistantAgentRepository(db)
	chats := NewAssistantRepository(db)
	ctx := context.Background()

	builtin, err := agents.GetByKey(ctx, "assistant")
	if err != nil {
		t.Fatalf("GetByKey(assistant): %v", err)
	}
	if !builtin.Builtin || builtin.Name != "Assistant" || builtin.Instructions != nil {
		t.Fatalf("GetByKey(assistant) = %+v, want the built-in with no stored instructions", builtin)
	}
	if got, err := agents.GetByID(ctx, builtin.ID); err != nil || got.Key != "assistant" {
		t.Fatalf("GetByID(the built-in) = %+v, %v", got, err)
	}

	text := "Read and summarise."
	custom := &model.AssistantAgent{Key: "reader", Name: "Reader", Description: "Reads things", Icon: "book-open",
		Instructions: &text, ToolSet: "reader", UnattendedRule: "off"}
	if err := agents.Create(ctx, custom); err != nil {
		t.Fatalf("Create(reader): %v", err)
	}
	if custom.ID == uuid.Nil || custom.CreatedAt.IsZero() || custom.UpdatedAt.IsZero() || custom.Builtin {
		t.Fatalf("Create left %+v, want an id, timestamps and builtin false", custom)
	}
	dup := &model.AssistantAgent{Key: "reader", Name: "Other", Description: "d", Icon: "search", Instructions: &text, ToolSet: "reader", UnattendedRule: "off"}
	if err := agents.Create(ctx, dup); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("Create of a taken key: err = %v, want ErrConflict", err)
	}

	list, err := agents.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	designer, err := agents.GetByKey(ctx, "designer")
	if err != nil {
		t.Fatalf("GetByKey(designer): %v", err)
	}
	planner, err := agents.GetByKey(ctx, "planner")
	if err != nil {
		t.Fatalf("GetByKey(planner): %v", err)
	}
	// The Epic Runner is the session agent migration 000122 seeds: a migrated
	// database has it, in the list by name with the rest.
	runner, err := agents.GetByKey(ctx, "epic-runner")
	if err != nil {
		t.Fatalf("GetByKey(epic-runner): %v", err)
	}
	if len(list) != 5 || list[0].ID != builtin.ID || list[1].ID != designer.ID || list[2].ID != runner.ID || list[3].ID != planner.ID || list[4].ID != custom.ID {
		t.Fatalf("List = %+v, want [Assistant, Designer, Epic Runner, Planner, Reader]", list)
	}

	edited, modelName, effort := "Read carefully.", "sonnet", "high"
	custom.Name, custom.Description, custom.Icon = "Careful Reader", "Reads with care", "search"
	custom.Instructions, custom.ToolSet, custom.UnattendedRule = &edited, "assistant", "read_only"
	custom.Model, custom.Effort = &modelName, &effort
	before := custom.UpdatedAt
	if err := agents.Update(ctx, custom); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if custom.UpdatedAt.Before(before) {
		t.Errorf("Update left UpdatedAt %v before %v", custom.UpdatedAt, before)
	}
	got, err := agents.GetByID(ctx, custom.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Careful Reader" || got.Description != "Reads with care" || got.Icon != "search" ||
		got.Instructions == nil || *got.Instructions != edited || got.ToolSet != "assistant" || got.UnattendedRule != "read_only" ||
		got.Model == nil || *got.Model != "sonnet" || got.Effort == nil || *got.Effort != "high" {
		t.Fatalf("after Update, GetByID = %+v", got)
	}
	if err := agents.Update(ctx, &model.AssistantAgent{ID: uuid.New(), Name: "x", Description: "x", Icon: "x", ToolSet: "reader", UnattendedRule: "off"}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("Update of a missing agent: err = %v, want ErrNotFound", err)
	}

	general, err := chats.EnsureGeneral(ctx, w.User)
	if err != nil {
		t.Fatalf("EnsureGeneral: %v", err)
	}
	temp, err := chats.CreateTemp(ctx, w.User)
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	if general.AgentID != builtin.ID || temp.AgentID != builtin.ID {
		t.Fatalf("General's agent %s, temp's %s, want the Assistant's %s", general.AgentID, temp.AgentID, builtin.ID)
	}

	ensure := func(agent uuid.UUID) *model.AssistantConversation {
		t.Helper()
		c, err := chats.EnsureItemConversation(ctx, w.User, w.I1, agent)
		if err != nil {
			t.Fatalf("EnsureItemConversation(%s): %v", agent, err)
		}
		if c.AgentID != agent {
			t.Fatalf("EnsureItemConversation(%s) gave agent %s", agent, c.AgentID)
		}
		return c
	}
	asstChat, readerChat := ensure(builtin.ID), ensure(custom.ID)
	if asstChat.ID == readerChat.ID {
		t.Fatal("the Assistant and the custom agent share one item chat")
	}
	if err := chats.SetClosed(ctx, readerChat.ID, true); err != nil {
		t.Fatal(err)
	}
	if again := ensure(custom.ID); again.ID != readerChat.ID || again.ClosedAt != nil {
		t.Fatalf("EnsureItemConversation again = %s closed %v, want %s reopened", again.ID, again.ClosedAt, readerChat.ID)
	}
	if again := ensure(builtin.ID); again.ID != asstChat.ID {
		t.Fatalf("EnsureItemConversation(Assistant) again = %s, want %s", again.ID, asstChat.ID)
	}
	for agent, want := range map[uuid.UUID]uuid.UUID{builtin.ID: asstChat.ID, custom.ID: readerChat.ID} {
		c, err := chats.GetItemConversation(ctx, w.User, w.I1, agent)
		if err != nil || c.ID != want {
			t.Fatalf("GetItemConversation(%s) = %+v, %v; want %s", agent, c, err, want)
		}
	}

	open, err := chats.ListOpenItemConversations(ctx, w.User)
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 2 || open[0].Conversation.ID != asstChat.ID || open[1].Conversation.ID != readerChat.ID {
		t.Fatalf("ListOpenItemConversations = %+v, want the Assistant's chat then the reader's", open)
	}
	if a := open[0].Agent; a.ID != builtin.ID || a.Key != "assistant" || a.Name != "Assistant" || a.Icon != "sparkles" {
		t.Errorf("first tab's agent = %+v, want the Assistant", a)
	}
	if a := open[1].Agent; a.ID != custom.ID || a.Key != "reader" || a.Name != "Careful Reader" || a.Icon != "search" {
		t.Errorf("second tab's agent = %+v, want the custom agent", a)
	}
	if open[0].Item.WorkItemID != w.I1 || open[0].Item.ProjectKey != "P1" {
		t.Errorf("first tab's item = %+v, want P1's item", open[0].Item)
	}

	byAgent, err := chats.ListOpenByAgent(ctx, custom.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(byAgent) != 1 || byAgent[0].ID != readerChat.ID {
		t.Fatalf("ListOpenByAgent(custom) = %+v, want only its chat", byAgent)
	}
	if err := chats.SetClosed(ctx, readerChat.ID, true); err != nil {
		t.Fatal(err)
	}
	if byAgent, err := chats.ListOpenByAgent(ctx, custom.ID); err != nil || len(byAgent) != 0 {
		t.Fatalf("ListOpenByAgent(custom) once closed = %+v, %v; want none", byAgent, err)
	}
	ensure(custom.ID) // reopen it for the delete below

	if err := agents.SoftDelete(ctx, builtin.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("SoftDelete(the built-in): err = %v, want ErrNotFound", err)
	}
	if err := agents.SoftDelete(ctx, custom.ID); err != nil {
		t.Fatalf("SoftDelete(custom): %v", err)
	}
	if err := agents.SoftDelete(ctx, custom.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("SoftDelete(custom) twice: err = %v, want ErrNotFound", err)
	}
	if _, err := agents.GetByKey(ctx, "reader"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("GetByKey(a deleted agent): err = %v, want ErrNotFound", err)
	}
	if _, err := agents.GetByID(ctx, custom.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("GetByID(a deleted agent): err = %v, want ErrNotFound", err)
	}
	open, err = chats.ListOpenItemConversations(ctx, w.User)
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 1 || open[0].Conversation.ID != asstChat.ID {
		t.Fatalf("ListOpenItemConversations after the delete = %+v, want only the Assistant's chat", open)
	}

	reborn := &model.AssistantAgent{Key: "reader", Name: "Reader", Description: "Reads things", Icon: "book-open",
		Instructions: &text, ToolSet: "reader", UnattendedRule: "off"}
	if err := agents.Create(ctx, reborn); err != nil {
		t.Fatalf("Create with a deleted agent's key: %v", err)
	}
	if reborn.ID == custom.ID {
		t.Fatal("the new agent took the deleted one's id")
	}
	if c := ensure(reborn.ID); c.ID == readerChat.ID || c.ID == asstChat.ID {
		t.Fatalf("the new agent's item chat %s reuses an old chat", c.ID)
	}
}

// TestDB_AssistantAgent_Place runs the place, account and permission mode
// columns (000118) through every query: the built-in reads back as a chat
// agent, a session agent round-trips and keeps its place through an update,
// a chat agent cannot hold a session's fields, and no other place exists.
func TestDB_AssistantAgent_Place(t *testing.T) {
	db := dbtest.Migrated(t)
	agents := NewAssistantAgentRepository(db)
	ctx := context.Background()

	builtin, err := agents.GetByKey(ctx, "assistant")
	if err != nil {
		t.Fatalf("GetByKey(assistant): %v", err)
	}
	if builtin.Place != "chat" || builtin.Account != nil || builtin.PermissionMode != nil {
		t.Fatalf("the built-in = place %q, account %v, permission mode %v; want a chat agent with neither", builtin.Place, builtin.Account, builtin.PermissionMode)
	}

	text := "Work in a session."
	account, mode := "work", "acceptEdits"
	session := &model.AssistantAgent{Key: "sessioner", Name: "Sessioner", Description: "Runs a session", Icon: "terminal",
		Instructions: &text, ToolSet: "assistant", UnattendedRule: "off", Place: "session", Account: &account, PermissionMode: &mode}
	if err := agents.Create(ctx, session); err != nil {
		t.Fatalf("Create(session agent): %v", err)
	}
	got, err := agents.GetByID(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Place != "session" || got.Account == nil || *got.Account != "work" || got.PermissionMode == nil || *got.PermissionMode != "acceptEdits" {
		t.Fatalf("the session agent read back as place %q, account %v, permission mode %v", got.Place, got.Account, got.PermissionMode)
	}

	// An update writes the account and permission mode, and never the place.
	other := "personal"
	session.Account, session.PermissionMode, session.Place = &other, nil, "chat"
	if err := agents.Update(ctx, session); err != nil {
		t.Fatalf("Update(session agent): %v", err)
	}
	got, err = agents.GetByKey(ctx, "sessioner")
	if err != nil {
		t.Fatal(err)
	}
	if got.Place != "session" || got.Account == nil || *got.Account != "personal" || got.PermissionMode != nil {
		t.Fatalf("after Update the session agent = place %q, account %v, permission mode %v; want session, personal, none", got.Place, got.Account, got.PermissionMode)
	}

	// An agent with no place is a chat agent, and List reads the columns too.
	plain := &model.AssistantAgent{Key: "plain", Name: "Plain", Description: "Chats", Icon: "book-open",
		Instructions: &text, ToolSet: "assistant", UnattendedRule: "off"}
	if err := agents.Create(ctx, plain); err != nil {
		t.Fatalf("Create(no place): %v", err)
	}
	if plain.Place != "chat" {
		t.Errorf("Create left Place %q on an agent with none, want chat", plain.Place)
	}
	list, err := agents.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	places := map[string]string{}
	for _, a := range list {
		places[a.Key] = a.Place
	}
	if places["assistant"] != "chat" || places["plain"] != "chat" || places["sessioner"] != "session" {
		t.Errorf("List places = %v", places)
	}

	// The database refuses what the service must not send.
	chatWithAccount := &model.AssistantAgent{Key: "mixed", Name: "Mixed", Description: "d", Icon: "x",
		Instructions: &text, ToolSet: "assistant", UnattendedRule: "off", Account: &account}
	if err := agents.Create(ctx, chatWithAccount); !isCheckViolation(err) {
		t.Errorf("Create(a chat agent with an account): err = %v, want a check violation", err)
	}
	bogus := &model.AssistantAgent{Key: "bogus", Name: "Bogus", Description: "d", Icon: "x",
		Instructions: &text, ToolSet: "assistant", UnattendedRule: "off", Place: "bogus"}
	if err := agents.Create(ctx, bogus); !isCheckViolation(err) {
		t.Errorf("Create(place bogus): err = %v, want a check violation", err)
	}
	if _, err := db.Exec(`INSERT INTO assistant_agents (key, name, description, icon, instructions, tool_set, place)
		VALUES ('raw', 'Raw', 'd', 'x', 'i', 'assistant', 'bogus')`); !isCheckViolation(err) {
		t.Errorf("INSERT place = 'bogus': err = %v, want a check violation", err)
	}
}

// TestDB_AssistantAgents_RefsByID reads the key, name and icon of a live agent
// and of a soft-deleted one, and finds nothing for an id no agent has: the one
// read that sees a deleted agent, so a session it ran still names it.
func TestDB_AssistantAgents_RefsByID(t *testing.T) {
	db := dbtest.Migrated(t)
	agents := NewAssistantAgentRepository(db)
	ctx := context.Background()

	text := "Read and summarise."
	live := &model.AssistantAgent{Key: "live", Name: "Live", Description: "d", Icon: "book-open", Instructions: &text, ToolSet: "reader", UnattendedRule: "off"}
	gone := &model.AssistantAgent{Key: "gone", Name: "Gone", Description: "d", Icon: "search", Instructions: &text, ToolSet: "reader", UnattendedRule: "off"}
	for _, a := range []*model.AssistantAgent{live, gone} {
		if err := agents.Create(ctx, a); err != nil {
			t.Fatalf("Create(%s): %v", a.Key, err)
		}
	}
	if err := agents.SoftDelete(ctx, gone.ID); err != nil {
		t.Fatalf("SoftDelete(gone): %v", err)
	}
	unknown := uuid.New()

	got, err := agents.RefsByID(ctx, []uuid.UUID{live.ID, gone.ID, unknown})
	if err != nil {
		t.Fatalf("RefsByID: %v", err)
	}
	want := map[uuid.UUID]model.AssistantAgentRef{
		live.ID: {ID: live.ID, Key: "live", Name: "Live", Icon: "book-open"},
		gone.ID: {ID: gone.ID, Key: "gone", Name: "Gone", Icon: "search"},
	}
	if len(got) != len(want) || got[live.ID] != want[live.ID] || got[gone.ID] != want[gone.ID] {
		t.Fatalf("RefsByID = %+v, want the live and the deleted agent and not the unknown id", got)
	}
	if _, ok := got[unknown]; ok {
		t.Fatalf("RefsByID holds the unknown id: %+v", got)
	}
}

func isCheckViolation(err error) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == "23514"
}
