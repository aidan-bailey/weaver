package repository

// The tests in this file need Postgres: they are TestDB_* tests, which
// `go test` skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs.

import (
	"context"
	"database/sql"
	"strconv"
	"testing"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/serverlog"
)

func seedAPIKey(t *testing.T, db *sql.DB, userID uuid.UUID, name string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := db.QueryRow(`INSERT INTO api_keys (user_id, name, key_hash, key_prefix) VALUES ($1, $2, $2, 'wvk_')
		RETURNING id`, userID, name).Scan(&id); err != nil {
		t.Fatalf("seeding api key: %v", err)
	}
	return id
}

// seedKeyedSession inserts a session of itemID holding apiKey (nil for none)
// and the pending keys.
func seedKeyedSession(t *testing.T, db *sql.DB, itemID uuid.UUID, apiKey *uuid.UUID, pending ...uuid.UUID) uuid.UUID {
	t.Helper()
	if pending == nil {
		pending = []uuid.UUID{}
	}
	var id uuid.UUID
	if err := db.QueryRow(`INSERT INTO loom_sessions (work_item_id, loom_workspace, title, status, api_key_id, pending_key_ids)
		VALUES ($1, 'ws', 'seed', 'running', $2, $3::uuid[]) RETURNING id`,
		itemID, apiKey, pq.Array(pending)).Scan(&id); err != nil {
		t.Fatalf("seeding loom session: %v", err)
	}
	return id
}

func seedConversation(t *testing.T, db *sql.DB, userID uuid.UUID, itemID *uuid.UUID, apiKey uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := db.Exec(`INSERT INTO assistant_conversations (id, user_id, work_item_id, api_key_id, agent_id)
		VALUES ($1, $2, $3, $4, (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin))`,
		id, userID, itemID, apiKey); err != nil {
		t.Fatalf("seeding assistant conversation: %v", err)
	}
	return id
}

// A key in loom_sessions.api_key_id; a key in pending_key_ids; a key on an
// assistant conversation with a work item; an unknown key is absent.
func TestDB_ServerLogLookup_KeyOwners(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewServerLogLookupRepository(db)

	active, pending, chat, general, unknown := seedAPIKey(t, db, w.User, "active"), seedAPIKey(t, db, w.User, "pending"),
		seedAPIKey(t, db, w.User, "chat"), seedAPIKey(t, db, w.User, "general"), uuid.New()
	other := seedAPIKey(t, db, w.User, "other-pending")
	session := seedKeyedSession(t, db, w.I1, &active, pending, other)
	chatConv := seedConversation(t, db, w.User, &w.I2, chat)
	generalConv := seedConversation(t, db, w.User, nil, general)

	got, err := r.KeyOwners(context.Background(), []uuid.UUID{active, pending, chat, general, unknown})
	if err != nil {
		t.Fatalf("KeyOwners: %v", err)
	}
	if len(got) != 4 {
		t.Errorf("KeyOwners returned %d keys, want 4: %+v", len(got), got)
	}
	if _, ok := got[unknown]; ok {
		t.Errorf("an unknown key has an owner")
	}
	for _, k := range []uuid.UUID{active, pending} {
		o := got[k]
		if o.SessionID == nil || *o.SessionID != session || o.WorkItemID == nil || *o.WorkItemID != w.I1 || o.ConversationID != nil {
			t.Errorf("owner of session key %s = %+v, want session %s of item %s", k, o, session, w.I1)
		}
	}
	if o := got[chat]; o.ConversationID == nil || *o.ConversationID != chatConv || o.WorkItemID == nil || *o.WorkItemID != w.I2 || o.SessionID != nil {
		t.Errorf("owner of the item chat's key = %+v, want conversation %s of item %s", o, chatConv, w.I2)
	}
	if o := got[general]; o.ConversationID == nil || *o.ConversationID != generalConv || o.WorkItemID != nil {
		t.Errorf("owner of the General chat's key = %+v, want conversation %s and no item", o, generalConv)
	}

	// Only the keys asked for come back.
	got, err = r.KeyOwners(context.Background(), []uuid.UUID{pending})
	if err != nil || len(got) != 1 {
		t.Errorf("KeyOwners(pending) = %+v, %v; want just the pending key (not its sibling %s)", got, err, other)
	}
	if got, err = r.KeyOwners(context.Background(), nil); err != nil || len(got) != 0 {
		t.Errorf("KeyOwners(nil) = %+v, %v; want nothing", got, err)
	}
}

// api_key_id cleared on end: absent (the resolver's cache covers this case).
func TestDB_ServerLogLookup_KeyOwners_EndedSession(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewServerLogLookupRepository(db)

	key := seedAPIKey(t, db, w.User, "ended")
	session := seedKeyedSession(t, db, w.I1, &key)
	if _, err := db.Exec(`UPDATE loom_sessions SET api_key_id = NULL, ended_at = now() WHERE id = $1`, session); err != nil {
		t.Fatalf("ending the session: %v", err)
	}
	got, err := r.KeyOwners(context.Background(), []uuid.UUID{key})
	if err != nil {
		t.Fatalf("KeyOwners: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("KeyOwners = %+v, want the ended session's key absent", got)
	}
}

// DisplayID "<KEY>-<n>", project, namespace ID and slug; a project in no
// namespace has none; a deleted item and project are still found.
func TestDB_ServerLogLookup_Items(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewServerLogLookupRepository(db)

	var n1, n4, n5 int
	for id, dst := range map[uuid.UUID]*int{w.I1: &n1, w.I4: &n4, w.I5: &n5} {
		if err := db.QueryRow(`SELECT item_number FROM work_items WHERE id = $1`, id).Scan(dst); err != nil {
			t.Fatalf("reading item number: %v", err)
		}
	}
	got, err := r.Items(context.Background(), []uuid.UUID{w.I1, w.I4, w.I5, uuid.New()})
	if err != nil {
		t.Fatalf("Items: %v", err)
	}
	if len(got) != 3 {
		t.Errorf("Items returned %d items, want 3: %+v", len(got), got)
	}
	i1 := got[w.I1]
	if i1.DisplayID != "P1-"+strconv.Itoa(n1) || i1.ProjectID != w.P1 || i1.NamespaceID == nil || *i1.NamespaceID != w.N1 || i1.NamespaceSlug != "n1" {
		t.Errorf("item 1 = %+v, want P1-%d in project %s and namespace %s (n1)", i1, n1, w.P1, w.N1)
	}
	if i4 := got[w.I4]; i4.DisplayID != "P4-"+strconv.Itoa(n4) || i4.ProjectID != w.P4 || i4.NamespaceID != nil || i4.NamespaceSlug != "" {
		t.Errorf("item of the project in no namespace = %+v, want P4-%d and no namespace", i4, n4)
	}
	if i5, ok := got[w.I5]; !ok || i5.DisplayID != "P5-"+strconv.Itoa(n5) || i5.NamespaceID == nil || *i5.NamespaceID != w.N1 {
		t.Errorf("item of the deleted project = %+v (found %v), want it found in n1", i5, ok)
	}
}

func TestDB_ServerLogLookup_ProjectNamespaces(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewServerLogLookupRepository(db)

	got, err := r.ProjectNamespaces(context.Background(), []uuid.UUID{w.P1, w.P3, w.P4, w.P5, uuid.New()})
	if err != nil {
		t.Fatalf("ProjectNamespaces: %v", err)
	}
	if got[w.P1] != (serverlog.NamespaceRef{ID: w.N1, Slug: "n1"}) || got[w.P3] != (serverlog.NamespaceRef{ID: w.N2, Slug: "n2"}) {
		t.Errorf("P1, P3 = %+v, %+v, want n1 and n2", got[w.P1], got[w.P3])
	}
	if _, ok := got[w.P4]; ok {
		t.Errorf("the project in no namespace has one: %+v", got[w.P4])
	}
	if got[w.P5].ID != w.N1 {
		t.Errorf("the deleted project's namespace = %+v, want n1", got[w.P5])
	}
	if len(got) != 3 {
		t.Errorf("ProjectNamespaces returned %d projects, want 3: %+v", len(got), got)
	}
}

// A real slug; "default"; an unknown slug absent.
func TestDB_ServerLogLookup_NamespacesBySlug(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewServerLogLookupRepository(db)

	// The default namespace carries a slug of its own, which the entry gets.
	var def uuid.UUID
	if err := db.QueryRow(`INSERT INTO namespaces (slug, display_name, is_default, created_by) VALUES ('home', 'Home', true, $1)
		RETURNING id`, w.User).Scan(&def); err != nil {
		t.Fatalf("seeding the default namespace: %v", err)
	}
	got, err := r.NamespacesBySlug(context.Background(), []string{"n1", model.DefaultNamespaceSlug, "ghost"})
	if err != nil {
		t.Fatalf("NamespacesBySlug: %v", err)
	}
	if len(got) != 2 {
		t.Errorf("NamespacesBySlug returned %d, want 2: %+v", len(got), got)
	}
	if got["n1"].ID != w.N1 || got["n1"].Slug != "n1" {
		t.Errorf("n1 = %+v, want %s", got["n1"], w.N1)
	}
	if d := got[model.DefaultNamespaceSlug]; d.ID != def || d.Slug != "home" {
		t.Errorf("default = %+v, want %s (home)", d, def)
	}
	if _, ok := got["ghost"]; ok {
		t.Errorf("an unknown slug resolved: %+v", got["ghost"])
	}
	// Without the default in the request, a namespace with another slug
	// is not returned for "default", and "home" resolves as itself.
	got, err = r.NamespacesBySlug(context.Background(), []string{"home"})
	if err != nil || got["home"].ID != def || len(got) != 1 {
		t.Errorf("NamespacesBySlug(home) = %+v, %v; want the default namespace under its own slug", got, err)
	}
}

func TestDB_ServerLogLookup_UserEmails(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewServerLogLookupRepository(db)

	got, err := r.UserEmails(context.Background(), []uuid.UUID{w.User, uuid.New()})
	if err != nil {
		t.Fatalf("UserEmails: %v", err)
	}
	if len(got) != 1 || got[w.User] != "seed@example.com" {
		t.Errorf("UserEmails = %+v, want only seed@example.com for the seeded user", got)
	}
}
