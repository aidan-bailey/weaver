package repository

// The tests in this file need Postgres: `go test` skips them without
// WEAVER_TEST_DATABASE_URL and `make test-db` runs them.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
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

// agentUsers returns the users that stand for the agent.
func agentUsers(t *testing.T, db *sql.DB, agentID uuid.UUID) []model.User {
	t.Helper()
	all, err := NewUserRepository(db).ListAll(context.Background())
	if err != nil {
		t.Fatalf("listing users: %v", err)
	}
	var out []model.User
	for _, u := range all {
		if u.AgentID != nil && *u.AgentID == agentID {
			out = append(out, u)
		}
	}
	return out
}

// oneAgentUser returns the agent's user and fails the test unless there is
// exactly one.
func oneAgentUser(t *testing.T, db *sql.DB, agentID uuid.UUID) model.User {
	t.Helper()
	users := agentUsers(t, db, agentID)
	if len(users) != 1 {
		t.Fatalf("agent %s has %d users, want 1", agentID, len(users))
	}
	return users[0]
}

// checkNewAgentUser checks every field a session agent's new user is made with.
func checkNewAgentUser(t *testing.T, db *sql.DB, agentID uuid.UUID, name string) {
	t.Helper()
	u := oneAgentUser(t, db, agentID)
	if u.Kind != model.UserKindAgent || u.DisplayName != name || u.Email != model.AgentUserEmail(agentID) ||
		u.GlobalRole != model.RoleUser || !u.IsActive {
		t.Errorf("the agent's user = %+v, want an active agent named %q with the role user and the agent's address", u, name)
	}
	var hasPassword bool
	if err := db.QueryRow(`SELECT password_hash IS NOT NULL FROM users WHERE id = $1`, u.ID).Scan(&hasPassword); err != nil {
		t.Fatalf("reading the password hash: %v", err)
	}
	if hasPassword {
		t.Error("the agent's user has a password hash")
	}
}

func newAgent(key, name, place string) *model.AssistantAgent {
	text := "Do the work."
	return &model.AssistantAgent{Key: key, Name: name, Description: "d", Icon: "hammer", Instructions: &text,
		ToolSet: "assistant", UnattendedRule: "off", Place: place}
}

// insertRawSessionAgent adds a live session agent the way a seeding migration
// does: with plain SQL and no user.
func insertRawSessionAgent(t *testing.T, db *sql.DB, key, name string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	runSQL(t, db, `INSERT INTO assistant_agents (id, key, name, description, icon, instructions, tool_set, place)
		VALUES ($1, $2, $3, 'd', 'hammer', 'Do the work.', 'assistant', 'session')`, id, key, name)
	return id
}

// A session agent's user is made, renamed and deactivated with it. A chat
// agent has none.
func TestDB_AgentUser_FollowsItsAgent(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	agents := NewAssistantAgentRepository(db)

	bystander := newAgent("bystander", "Bystander", "session")
	agent := newAgent("implementer", "Implementer", "session")
	for _, a := range []*model.AssistantAgent{bystander, agent} {
		if err := agents.Create(ctx, a); err != nil {
			t.Fatalf("Create(%s): %v", a.Key, err)
		}
	}
	checkNewAgentUser(t, db, agent.ID, "Implementer")
	made := oneAgentUser(t, db, agent.ID)

	agent.Name = "Builder"
	if err := agents.Update(ctx, agent); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if u := oneAgentUser(t, db, agent.ID); u.ID != made.ID || u.DisplayName != "Builder" || !u.IsActive {
		t.Errorf("after the rename the user = %+v, want the same active user named Builder", u)
	}

	if err := agents.SoftDelete(ctx, agent.ID); err != nil {
		t.Fatalf("SoftDelete: %v", err)
	}
	if u := oneAgentUser(t, db, agent.ID); u.ID != made.ID || u.DisplayName != "Builder" || u.IsActive {
		t.Errorf("after the delete the user = %+v, want the same user, inactive", u)
	}
	checkNewAgentUser(t, db, bystander.ID, "Bystander")

	chat := newAgent("chatter", "Chatter", "chat")
	if err := agents.Create(ctx, chat); err != nil {
		t.Fatalf("Create(chat agent): %v", err)
	}
	chat.Name = "Talker"
	if err := agents.Update(ctx, chat); err != nil {
		t.Fatalf("Update(chat agent): %v", err)
	}
	if users := agentUsers(t, db, chat.ID); len(users) != 0 {
		t.Errorf("a chat agent has users %+v, want none", users)
	}
	if err := agents.SoftDelete(ctx, chat.ID); err != nil {
		t.Fatalf("SoftDelete(chat agent): %v", err)
	}
}

// An agent user's agent is live until it is deleted. A person has none, and
// neither has a user that does not exist.
func TestDB_AgentIsLive(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	agents := NewAssistantAgentRepository(db)
	users := NewUserRepository(db)

	agent := newAgent("implementer", "Implementer", "session")
	if err := agents.Create(ctx, agent); err != nil {
		t.Fatalf("Create: %v", err)
	}
	agentUser := oneAgentUser(t, db, agent.ID)
	person := &model.User{ID: uuid.New(), Email: "person@example.com", DisplayName: "Person",
		GlobalRole: model.RoleUser, IsActive: true}
	if err := users.Create(ctx, person); err != nil {
		t.Fatalf("creating a person: %v", err)
	}

	check := func(when string, id uuid.UUID, want bool) {
		t.Helper()
		got, err := users.AgentIsLive(ctx, id)
		if err != nil {
			t.Fatalf("AgentIsLive %s: %v", when, err)
		}
		if got != want {
			t.Errorf("AgentIsLive %s = %v, want %v", when, got, want)
		}
	}
	check("for a live agent's user", agentUser.ID, true)
	check("for a person", person.ID, false)
	check("for no user", uuid.New(), false)

	if err := agents.SoftDelete(ctx, agent.ID); err != nil {
		t.Fatalf("SoftDelete: %v", err)
	}
	check("after the agent was deleted", agentUser.ID, false)
}

// Every read of a whole user says whether its agent was deleted. A person and a
// live agent's user read false.
func TestDB_User_AgentDeleted(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	agents := NewAssistantAgentRepository(db)
	users := NewUserRepository(db)

	person := &model.User{ID: uuid.New(), Email: "person@example.com", DisplayName: "Person",
		GlobalRole: model.RoleUser, IsActive: true}
	if err := users.Create(ctx, person); err != nil {
		t.Fatalf("creating a person: %v", err)
	}
	live, gone := newAgent("live", "Live", "session"), newAgent("gone", "Gone", "session")
	for _, a := range []*model.AssistantAgent{live, gone} {
		if err := agents.Create(ctx, a); err != nil {
			t.Fatalf("Create(%s): %v", a.Key, err)
		}
	}
	goneUser := oneAgentUser(t, db, gone.ID)
	if goneUser.AgentDeleted {
		t.Error("the agent reads as deleted before it is")
	}
	if err := agents.SoftDelete(ctx, gone.ID); err != nil {
		t.Fatalf("SoftDelete: %v", err)
	}

	check := func(read string, u model.User) {
		t.Helper()
		if want := u.ID == goneUser.ID; u.AgentDeleted != want {
			t.Errorf("%s of %s: AgentDeleted = %v, want %v", read, u.DisplayName, u.AgentDeleted, want)
		}
	}
	all, err := users.ListAll(ctx)
	if err != nil {
		t.Fatalf("ListAll: %v", err)
	}
	seen := 0
	for _, u := range all {
		check("ListAll", u)
		byID, err := users.GetByID(ctx, u.ID)
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		check("GetByID", *byID)
		byEmail, err := users.GetByEmail(ctx, u.Email)
		if err != nil {
			t.Fatalf("GetByEmail: %v", err)
		}
		check("GetByEmail", *byEmail)
		if u.ID == person.ID || u.ID == goneUser.ID || (u.AgentID != nil && *u.AgentID == live.ID) {
			seen++
		}
	}
	if seen != 3 {
		t.Errorf("ListAll holds %d of the test's 3 users", seen)
	}

	// The search leaves an inactive user out, so make the deleted agent's active.
	if err := users.UpdateIsActive(ctx, goneUser.ID, true); err != nil {
		t.Fatalf("UpdateIsActive: %v", err)
	}
	found, err := users.Search(ctx, person.ID, "")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(found) != 2 {
		t.Fatalf("Search returned %d users, want both agents", len(found))
	}
	for _, u := range found {
		check("Search", u.User)
	}
}

// An agent whose user can't be written isn't written either.
func TestDB_AgentUser_CreateIsOneTransaction(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	agents := NewAssistantAgentRepository(db)

	runSQL(t, db, `CREATE FUNCTION refuse_agent_user() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN RAISE EXCEPTION 'no agent users today'; END $$`)
	runSQL(t, db, `CREATE TRIGGER refuse_agent_user BEFORE INSERT ON users
		FOR EACH ROW WHEN (NEW.kind = 'agent') EXECUTE FUNCTION refuse_agent_user()`)
	t.Cleanup(func() {
		runSQL(t, db, `DROP TRIGGER refuse_agent_user ON users`)
		runSQL(t, db, `DROP FUNCTION refuse_agent_user()`)
	})

	err := agents.Create(ctx, newAgent("implementer", "Implementer", "session"))
	if err == nil {
		t.Fatal("Create succeeded though its user was refused")
	}
	if errors.Is(err, model.ErrConflict) {
		t.Errorf("Create reported a taken key: %v", err)
	}
	var rows int
	if err := db.QueryRow(`SELECT count(*) FROM assistant_agents WHERE key = 'implementer'`).Scan(&rows); err != nil {
		t.Fatalf("counting agents: %v", err)
	}
	if rows != 0 {
		t.Errorf("%d agents with the key were kept, want 0", rows)
	}
}

// Startup brings users into line with agents that changed outside the
// repository, and never makes a user active.
func TestDB_EnsureAgentUsers(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	agents := NewAssistantAgentRepository(db)
	ensure := func(when string, want int) {
		t.Helper()
		created, err := agents.EnsureAgentUsers(ctx)
		if err != nil {
			t.Fatalf("EnsureAgentUsers %s: %v", when, err)
		}
		if created != want {
			t.Errorf("EnsureAgentUsers %s created %d users, want %d", when, created, want)
		}
	}

	// A migrated database holds one live session agent, the Epic Runner that
	// migration 000122 seeds.
	ensure("on a migrated database", 1)
	runner, err := agents.GetByKey(ctx, "epic-runner")
	if err != nil {
		t.Fatalf("GetByKey(epic-runner): %v", err)
	}
	checkNewAgentUser(t, db, runner.ID, "Epic Runner")
	builtin, err := agents.GetByKey(ctx, "assistant")
	if err != nil {
		t.Fatalf("GetByKey(assistant): %v", err)
	}
	if users := agentUsers(t, db, builtin.ID); len(users) != 0 {
		t.Errorf("the chat agent has users %+v, want none", users)
	}

	id := insertRawSessionAgent(t, db, "seeded", "Seeded")
	ensure("with a seeded agent", 1)
	checkNewAgentUser(t, db, id, "Seeded")
	ensure("again", 0)

	runSQL(t, db, `UPDATE assistant_agents SET name = 'Renamed' WHERE id = $1`, id)
	ensure("after a rename", 0)
	if u := oneAgentUser(t, db, id); u.DisplayName != "Renamed" || !u.IsActive {
		t.Errorf("after the rename the user = %+v, want an active user named Renamed", u)
	}

	runSQL(t, db, `UPDATE assistant_agents SET deleted_at = now() WHERE id = $1`, id)
	ensure("after a delete", 0)
	if u := oneAgentUser(t, db, id); u.IsActive || u.DisplayName != "Renamed" {
		t.Errorf("after the delete the user = %+v, want the same user, inactive", u)
	}

	// A deleted agent that never had a user gets none.
	gone := insertRawSessionAgent(t, db, "gone", "Gone")
	runSQL(t, db, `UPDATE assistant_agents SET deleted_at = now() WHERE id = $1`, gone)
	ensure("with a deleted agent without a user", 0)
	if users := agentUsers(t, db, gone); len(users) != 0 {
		t.Errorf("a deleted agent was given users %+v", users)
	}

	runSQL(t, db, `UPDATE users SET is_active = false WHERE agent_id = $1`, runner.ID)
	ensure("after an admin deactivated a live agent's user", 0)
	if u := oneAgentUser(t, db, runner.ID); u.IsActive {
		t.Error("EnsureAgentUsers made a deactivated user active")
	}
}

// Two API processes that start together make one user, and neither fails. Each
// round is a new agent, so that one lucky ordering doesn't pass the test.
func TestDB_EnsureAgentUsers_ConcurrentRunsMakeOneUser(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	agents := NewAssistantAgentRepository(db)
	if _, err := agents.EnsureAgentUsers(ctx); err != nil { // the Epic Runner's
		t.Fatalf("EnsureAgentUsers: %v", err)
	}

	for round := range 30 {
		id := insertRawSessionAgent(t, db, fmt.Sprintf("seeded-%d", round), "Seeded")
		var created [2]int
		var errs [2]error
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				created[i], errs[i] = agents.EnsureAgentUsers(ctx)
			}()
		}
		close(start)
		wg.Wait()
		if errs[0] != nil || errs[1] != nil {
			t.Fatalf("round %d: errors %v and %v, want none", round, errs[0], errs[1])
		}
		if created[0]+created[1] != 1 {
			t.Errorf("round %d: created %d and %d users, want 1 in all", round, created[0], created[1])
		}
		oneAgentUser(t, db, id)
	}
}

// searchNames returns the display names a search answers, in order.
func searchNames(t *testing.T, repo *UserRepository, callerID uuid.UUID, query string) []string {
	t.Helper()
	found, err := repo.Search(context.Background(), callerID, query)
	if err != nil {
		t.Fatalf("Search(%q): %v", query, err)
	}
	names := make([]string, len(found))
	for i, u := range found {
		names[i] = u.DisplayName
	}
	return names
}

// The search answers the people it can see, 20 at most, then up to 20 active
// agents, whether or not they share a project with the caller.
func TestDB_UserSearch_ListsAgentsBesidePeople(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	repo := NewUserRepository(db)
	agents := NewAssistantAgentRepository(db)

	projectID := uuid.New()
	runSQL(t, db, `INSERT INTO projects (id, name, key) VALUES ($1, 'P', 'P')`, projectID)
	join := func(userID uuid.UUID) {
		t.Helper()
		runSQL(t, db, `INSERT INTO project_members (project_id, user_id, role) VALUES ($1, $2, 'member')`, projectID, userID)
	}
	person := func(name, email string) uuid.UUID {
		t.Helper()
		u := &model.User{ID: uuid.New(), Email: email, DisplayName: name, GlobalRole: model.RoleUser, IsActive: true}
		if err := repo.Create(ctx, u); err != nil {
			t.Fatalf("creating %s: %v", name, err)
		}
		join(u.ID)
		return u.ID
	}
	caller := person("Caller", "caller@example.com")
	var people []string
	for i := range 25 {
		name := fmt.Sprintf("Person %02d", i)
		person(name, fmt.Sprintf("person%02d@example.com", i))
		people = append(people, name)
	}
	made := map[string]*model.AssistantAgent{}
	for i, name := range []string{"Gamma Bot", "Alpha Bot", "Beta Bot", "Delta Bot"} {
		a := newAgent(fmt.Sprintf("bot-%d", i), name, "session")
		if err := agents.Create(ctx, a); err != nil {
			t.Fatalf("Create(%s): %v", name, err)
		}
		made[name] = a
	}
	// A deleted agent's user is inactive.
	if err := agents.SoftDelete(ctx, made["Delta Bot"].ID); err != nil {
		t.Fatalf("SoftDelete: %v", err)
	}

	want := append(append([]string{}, people[:20]...), "Alpha Bot", "Beta Bot", "Gamma Bot")
	if got := searchNames(t, repo, caller, ""); !slices.Equal(got, want) {
		t.Errorf("Search(\"\") = %v, want %v", got, want)
	}
	if got := searchNames(t, repo, caller, "beta"); !slices.Equal(got, []string{"Beta Bot"}) {
		t.Errorf("Search(beta) = %v, want Beta Bot alone", got)
	}
	if got := searchNames(t, repo, caller, "delta"); len(got) != 0 {
		t.Errorf("Search(delta) = %v, want no inactive agent", got)
	}
	// An agent is found by its whole address in any case, not by a part of it,
	// which every agent's has.
	beta := model.AgentUserEmail(made["Beta Bot"].ID)
	for _, address := range []string{beta, strings.ToUpper(beta)} {
		if got := searchNames(t, repo, caller, address); !slices.Equal(got, []string{"Beta Bot"}) {
			t.Errorf("Search(%q) = %v, want Beta Bot alone", address, got)
		}
	}
	for _, part := range []string{"agents.weaver", model.AgentEmailDomain, "agent-", beta[:len(beta)-1], beta[1:]} {
		if got := searchNames(t, repo, caller, part); len(got) != 0 {
			t.Errorf("Search(%q) = %v, want nothing for a part of an address", part, got)
		}
	}
	if got := searchNames(t, repo, caller, model.AgentUserEmail(made["Delta Bot"].ID)); len(got) != 0 {
		t.Errorf("Search by a deleted agent's address = %v, want nothing", got)
	}

	// An agent in the caller's project is listed once, with the agents.
	join(oneAgentUser(t, db, made["Beta Bot"].ID).ID)
	if got := searchNames(t, repo, caller, ""); !slices.Equal(got, want) {
		t.Errorf("Search(\"\") with an agent member = %v, want %v", got, want)
	}

	found, err := repo.Search(ctx, caller, "bot")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	for _, u := range found {
		if u.Kind != model.UserKindAgent || u.AgentIcon != "hammer" {
			t.Errorf("%s has kind %q and icon %q, want an agent with a hammer", u.DisplayName, u.Kind, u.AgentIcon)
		}
	}
}

// Every read that names a user says its kind and, for an agent, its icon. An
// agent keeps its icon after it is deleted.
func TestDB_UserMark_EveryReadCarriesIt(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	users := NewUserRepository(db)
	agents := NewAssistantAgentRepository(db)

	a := newAgent("implementer", "Implementer", "session")
	a.Icon = "wrench"
	if err := agents.Create(ctx, a); err != nil {
		t.Fatalf("Create: %v", err)
	}
	agent := oneAgentUser(t, db, a.ID).ID
	for _, id := range []uuid.UUID{w.User, agent} {
		runSQL(t, db, `INSERT INTO project_members (project_id, user_id, role) VALUES ($1, $2, 'member')`, w.P1, id)
	}

	check := func(read, kind, icon string, person bool) {
		t.Helper()
		wantKind, wantIcon := model.UserKindAgent, "wrench"
		if person {
			wantKind, wantIcon = model.UserKindPerson, ""
		}
		if kind != wantKind || icon != wantIcon {
			t.Errorf("%s: kind %q and icon %q, want %q and %q", read, kind, icon, wantKind, wantIcon)
		}
	}
	checkUser := func(read string, u model.User) {
		t.Helper()
		check(read, u.Kind, u.AgentIcon, u.ID != agent)
	}
	for _, id := range []uuid.UUID{w.User, agent} {
		byID, err := users.GetByID(ctx, id)
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		checkUser("GetByID", *byID)
		byEmail, err := users.GetByEmail(ctx, byID.Email)
		if err != nil {
			t.Fatalf("GetByEmail: %v", err)
		}
		checkUser("GetByEmail", *byEmail)
	}
	all, err := users.ListAll(ctx)
	if err != nil {
		t.Fatalf("ListAll: %v", err)
	}
	for _, u := range all {
		checkUser("ListAll", u)
	}

	// child is the agent's own item under I1; loose is a person's, assigned to nobody.
	item := func(number int, reporter uuid.UUID, assignee *uuid.UUID) uuid.UUID {
		t.Helper()
		id := uuid.New()
		runSQL(t, db, `INSERT INTO work_items (id, project_id, parent_id, item_number, display_id, type, title, reporter_id, assignee_id)
			VALUES ($1, $2, $3, $4, $5, 'task', 'sub', $6, $7)`,
			id, w.P1, w.I1, number, fmt.Sprintf("P1-%d", number), reporter, assignee)
		return id
	}
	child := item(101, agent, &agent)
	loose := item(102, w.User, nil)

	items := NewWorkItemRepository(db)
	for id, person := range map[uuid.UUID]bool{child: false, loose: true} {
		got, err := items.GetByID(ctx, id)
		if err != nil {
			t.Fatalf("GetByID(item): %v", err)
		}
		check("work item reporter", got.ReporterKind, got.ReporterAgentIcon, person)
	}
	subs, err := items.ListSubItems(ctx, w.I1)
	if err != nil {
		t.Fatalf("ListSubItems: %v", err)
	}
	if len(subs) != 2 {
		t.Fatalf("ListSubItems returned %d, want 2", len(subs))
	}
	for _, s := range subs {
		check("sub-item assignee", s.AssigneeKind, s.AssigneeAgentIcon, s.ID == loose)
	}

	inbox := NewInboxRepository(db)
	for i, id := range []uuid.UUID{child, loose} {
		if err := inbox.Add(ctx, &model.InboxItem{ID: uuid.New(), UserID: w.User, WorkItemID: id, Position: i}); err != nil {
			t.Fatalf("adding to the inbox: %v", err)
		}
	}
	list, err := inbox.List(ctx, w.User, false, "", nil, nil, nil, 10)
	if err != nil {
		t.Fatalf("inbox List: %v", err)
	}
	if len(list.Items) != 2 {
		t.Fatalf("the inbox holds %d items, want 2", len(list.Items))
	}
	for _, it := range list.Items {
		check("inbox assignee", it.AssigneeKind, it.AssigneeAgentIcon, it.WorkItemID == loose)
	}

	runSQL(t, db, `INSERT INTO work_item_events (work_item_id, actor_id, event_type) VALUES ($1, $2, 'created')`, child, agent)
	runSQL(t, db, `INSERT INTO work_item_events (work_item_id, actor_id, event_type) VALUES ($1, $2, 'updated')`, child, w.User)
	runSQL(t, db, `INSERT INTO work_item_events (work_item_id, actor_type, event_type) VALUES ($1, 'system_key', 'sla_breached')`, child)
	events, err := NewWorkItemEventRepository(db).ListByWorkItemFiltered(ctx, child, "")
	if err != nil {
		t.Fatalf("ListByWorkItemFiltered: %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("read %d events, want 3", len(events))
	}
	for _, e := range events {
		check("event actor of "+e.EventType, e.ActorKind, e.ActorAgentIcon, e.ActorID == nil || *e.ActorID != agent)
	}

	prs := NewPullRequestRepository(db)
	pr := newPullRequestFor(w, w.R1, w.P1, seedSessionOn(t, db, child))
	pr.AuthorID = &agent
	if err := prs.Create(ctx, pr, child, openedEvent(pr)); err != nil {
		t.Fatalf("creating the pull request: %v", err)
	}
	gotPR, err := prs.GetByNumber(ctx, w.R1, pr.Number)
	if err != nil {
		t.Fatalf("GetByNumber: %v", err)
	}
	check("pull request author", gotPR.AuthorKind, gotPR.AuthorAgentIcon, false)
	prEvents, err := prs.Events(ctx, pr.ID)
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if len(prEvents) != 1 {
		t.Fatalf("read %d pull request events, want 1", len(prEvents))
	}
	check("pull request event actor", prEvents[0].ActorKind, prEvents[0].ActorAgentIcon, false)
	comments := NewPullRequestCommentRepository(db)
	for _, author := range []uuid.UUID{agent, w.User} {
		c := &model.PullRequestComment{ID: uuid.Must(uuid.NewV7()), PullRequestID: pr.ID, AuthorID: &author, Body: "ok"}
		if err := comments.Create(ctx, c); err != nil {
			t.Fatalf("creating a comment: %v", err)
		}
		got, err := comments.Get(ctx, pr.ID, c.ID)
		if err != nil {
			t.Fatalf("Get(comment): %v", err)
		}
		check("pull request comment author", got.AuthorKind, got.AuthorAgentIcon, author == w.User)
	}

	if err := agents.SoftDelete(ctx, a.ID); err != nil {
		t.Fatalf("SoftDelete: %v", err)
	}
	members, err := NewProjectMemberRepository(db).ListByProject(ctx, w.P1)
	if err != nil {
		t.Fatalf("ListByProject: %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("read %d members, want 2", len(members))
	}
	for _, m := range members {
		check("member, agent deleted", m.Kind, m.AgentIcon, m.UserID == w.User)
	}
}
