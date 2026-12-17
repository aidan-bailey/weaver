package repository

// The tests in this file need Postgres: they are TestDB_* tests, which
// `go test` skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// logEntries returns n minimal entries with UUIDv7 IDs created in order, so
// the first is the oldest, logged one minute apart ending at end. The times
// are cut to the microsecond, the precision of a Postgres timestamp, which
// rounds (not truncates) a finer time: a test that wrote nanoseconds and
// compared with a truncated read-back failed whenever they were 500 or more.
func logEntries(n int, end time.Time) []model.ServerLogEntry {
	end = end.Truncate(time.Microsecond)
	out := make([]model.ServerLogEntry, n)
	for i := range out {
		out[i] = model.ServerLogEntry{
			Time:      end.Add(-time.Duration(n-1-i) * time.Minute),
			Kind:      model.ServerLogKindAPI,
			Source:    model.ServerLogSourceAPI,
			Name:      "GET /things",
			Outcome:   model.ServerLogOutcomeOK,
			ActorType: model.ServerLogActorAnonymous,
		}
		// An ID is stamped with its entry's time, as Pipeline.Record mints it:
		// a list's time range narrows by ID.
		out[i].ID = model.NewServerLogID(out[i].Time)
	}
	return out
}

func countServerLogs(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM server_logs`).Scan(&n); err != nil {
		t.Fatalf("counting server_logs: %v", err)
	}
	return n
}

// One fully populated entry; read the row back column by column.
func TestDB_ServerLog_WriteStoresEveryField(t *testing.T) {
	db := dbtest.Migrated(t)
	r := NewServerLogRepository(db)
	ctx := context.Background()

	ptr := func() *uuid.UUID { id := uuid.New(); return &id }
	at := time.Date(2026, 12, 13, 9, 30, 15, 123456000, time.UTC)
	e := model.ServerLogEntry{
		ID: model.NewServerLogID(at), Time: at, Kind: model.ServerLogKindAction, Source: model.ServerLogSourceWorker,
		Name: "start_session", Trigger: model.ServerLogTriggerTransition, Outcome: model.ServerLogOutcomeError,
		ErrorKey: "no_loom", DurationMS: 1234, RequestID: "req-1", Method: "POST", Path: "/api/v1/things/{id}",
		Status: 502, RemoteAddr: "203.0.113.7", UserAgent: "weaver-test/1.0", Attempt: 3,
		ActorType: model.ServerLogActorAPIKey, UserID: ptr(), UserEmail: "a@example.com", KeyType: "user",
		KeyID: ptr(), KeyName: "ci", NamespaceID: ptr(), NamespaceSlug: "acme", ProjectID: ptr(), WorkItemID: ptr(),
		ItemDisplayID: "ACME-7", SessionID: ptr(), ConversationID: ptr(),
		Metadata: map[string]any{"from": "todo", "n": float64(2)},
	}
	if err := r.Write(ctx, []model.ServerLogEntry{e}); err != nil {
		t.Fatalf("Write: %v", err)
	}

	var (
		id                                                                        uuid.UUID
		loggedAt                                                                  time.Time
		kind, source, name, trigger, outcome, errorKey, requestID, method, path   string
		remoteAddr, userAgent, actorType, userEmail, keyType, keyName, nsSlug, di string
		durationMS                                                                int64
		status, attempt, size                                                     int
		userID, keyID, nsID, projectID, itemID, sessionID, convID                 uuid.NullUUID
		metadata                                                                  []byte
	)
	err := db.QueryRow(`SELECT id, logged_at, kind, source, name, trigger, outcome, error_key, duration_ms, request_id,
		method, path, status, remote_addr, user_agent, attempt, actor_type, user_id, user_email, key_type, key_id,
		key_name, namespace_id, namespace_slug, project_id, work_item_id, item_display_id, session_id,
		conversation_id, metadata, size_bytes FROM server_logs`).Scan(
		&id, &loggedAt, &kind, &source, &name, &trigger, &outcome, &errorKey, &durationMS, &requestID,
		&method, &path, &status, &remoteAddr, &userAgent, &attempt, &actorType, &userID, &userEmail, &keyType, &keyID,
		&keyName, &nsID, &nsSlug, &projectID, &itemID, &di, &sessionID, &convID, &metadata, &size)
	if err != nil {
		t.Fatalf("reading the row back: %v", err)
	}

	strs := []struct{ col, got, want string }{
		{"kind", kind, e.Kind}, {"source", source, e.Source}, {"name", name, e.Name}, {"trigger", trigger, e.Trigger},
		{"outcome", outcome, e.Outcome}, {"error_key", errorKey, e.ErrorKey}, {"request_id", requestID, e.RequestID},
		{"method", method, e.Method}, {"path", path, e.Path}, {"remote_addr", remoteAddr, e.RemoteAddr},
		{"user_agent", userAgent, e.UserAgent}, {"actor_type", actorType, e.ActorType}, {"user_email", userEmail, e.UserEmail},
		{"key_type", keyType, e.KeyType}, {"key_name", keyName, e.KeyName}, {"namespace_slug", nsSlug, e.NamespaceSlug},
		{"item_display_id", di, e.ItemDisplayID},
	}
	for _, c := range strs {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.col, c.got, c.want)
		}
	}
	if id != e.ID {
		t.Errorf("id = %s, want %s", id, e.ID)
	}
	if !loggedAt.Equal(at) {
		t.Errorf("logged_at = %s, want %s", loggedAt, at)
	}
	if durationMS != 1234 || status != 502 || attempt != 3 {
		t.Errorf("duration_ms, status, attempt = %d, %d, %d, want 1234, 502, 3", durationMS, status, attempt)
	}
	uuids := []struct {
		col  string
		got  uuid.NullUUID
		want *uuid.UUID
	}{
		{"user_id", userID, e.UserID}, {"key_id", keyID, e.KeyID}, {"namespace_id", nsID, e.NamespaceID},
		{"project_id", projectID, e.ProjectID}, {"work_item_id", itemID, e.WorkItemID},
		{"session_id", sessionID, e.SessionID}, {"conversation_id", convID, e.ConversationID},
	}
	for _, c := range uuids {
		if !c.got.Valid || c.got.UUID != *c.want {
			t.Errorf("%s = %+v, want %s", c.col, c.got, *c.want)
		}
	}
	var md map[string]any
	if err := json.Unmarshal(metadata, &md); err != nil || md["from"] != "todo" || md["n"] != float64(2) || len(md) != 2 {
		t.Errorf("metadata = %s (%v), want %v", metadata, err, e.Metadata)
	}
	if size <= 0 {
		t.Errorf("size_bytes = %d, want > 0", size)
	}
}

// Write the same 3 entries twice: count(*) == 3, no error.
func TestDB_ServerLog_WriteTwiceStoresOnce(t *testing.T) {
	db := dbtest.Migrated(t)
	r := NewServerLogRepository(db)
	ctx := context.Background()

	entries := logEntries(3, time.Now())
	for i := 0; i < 2; i++ {
		if err := r.Write(ctx, entries); err != nil {
			t.Fatalf("Write #%d: %v", i+1, err)
		}
	}
	if n := countServerLogs(t, db); n != 3 {
		t.Errorf("rows = %d, want 3", n)
	}
}

// An entry built from Normalize() of a path with \x00 and \xff, beside two
// plain ones: all 3 stored.
func TestDB_ServerLog_WriteOddStrings(t *testing.T) {
	db := dbtest.Migrated(t)
	r := NewServerLogRepository(db)
	ctx := context.Background()

	entries := logEntries(3, time.Now())
	entries[1].Path = "/api/v1/a\x00b\xffc"
	entries[1].Metadata = map[string]any{"k\x00": "v\xff"}
	entries[1].Normalize()
	if err := r.Write(ctx, entries); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if n := countServerLogs(t, db); n != 3 {
		t.Errorf("rows = %d, want 3", n)
	}
	var path string
	if err := db.QueryRow(`SELECT path FROM server_logs WHERE id = $1`, entries[1].ID).Scan(&path); err != nil {
		t.Fatal(err)
	}
	if path != entries[1].Path {
		t.Errorf("path = %q, want %q", path, entries[1].Path)
	}
}

// size_bytes == len(json.Marshal(entry with SizeBytes 0)) for each row;
// TotalBytes == their sum.
func TestDB_ServerLog_WriteSetsSizeBytes(t *testing.T) {
	db := dbtest.Migrated(t)
	r := NewServerLogRepository(db)
	ctx := context.Background()

	entries := logEntries(3, time.Now())
	entries[1].Path = "/api/v1/projects/{key}/items"
	entries[2].Metadata = map[string]any{"detail": "some longer metadata value"}
	want := map[uuid.UUID]int{}
	var sum int64
	for _, e := range entries {
		raw, err := json.Marshal(e) // SizeBytes is 0 here: the size Write must store
		if err != nil {
			t.Fatal(err)
		}
		want[e.ID] = len(raw)
		sum += int64(len(raw))
	}
	// Wrong sizes on the way in: Write stores the length it computes, never
	// the one it is given.
	entries[0].SizeBytes = 1
	entries[1].SizeBytes = 999999
	if err := r.Write(ctx, entries); err != nil {
		t.Fatalf("Write: %v", err)
	}

	rows, err := db.Query(`SELECT id, size_bytes FROM server_logs`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var id uuid.UUID
		var size int
		if err := rows.Scan(&id, &size); err != nil {
			t.Fatal(err)
		}
		if size != want[id] {
			t.Errorf("size_bytes of %s = %d, want %d", id, size, want[id])
		}
		seen++
	}
	if seen != 3 {
		t.Fatalf("rows = %d, want 3", seen)
	}
	total, err := r.TotalBytes(ctx)
	if err != nil {
		t.Fatalf("TotalBytes: %v", err)
	}
	if total != sum {
		t.Errorf("TotalBytes = %d, want %d", total, sum)
	}
}

// 10 entries, 4 logged before cutoff: limit 100 deletes 4; limit 2 deletes 2
// (only the oldest 2 are looked at).
func TestDB_ServerLog_DeleteOlderThan(t *testing.T) {
	db := dbtest.Migrated(t)
	r := NewServerLogRepository(db)
	ctx := context.Background()

	// Entries are one minute apart; the first 4 precede the cutoff.
	entries := logEntries(10, time.Now().UTC())
	cutoff := entries[4].Time
	if err := r.Write(ctx, entries); err != nil {
		t.Fatalf("Write: %v", err)
	}

	deleted, err := r.DeleteOlderThan(ctx, cutoff, 2)
	if err != nil {
		t.Fatalf("DeleteOlderThan limit 2: %v", err)
	}
	if deleted != 2 || countServerLogs(t, db) != 8 {
		t.Fatalf("limit 2: deleted %d, left %d, want 2 and 8", deleted, countServerLogs(t, db))
	}
	deleted, err = r.DeleteOlderThan(ctx, cutoff, 100)
	if err != nil {
		t.Fatalf("DeleteOlderThan limit 100: %v", err)
	}
	if deleted != 2 || countServerLogs(t, db) != 6 {
		t.Fatalf("limit 100: deleted %d, left %d, want 2 and 6", deleted, countServerLogs(t, db))
	}
	var oldest uuid.UUID
	if err := db.QueryRow(`SELECT id FROM server_logs ORDER BY id LIMIT 1`).Scan(&oldest); err != nil || oldest != entries[4].ID {
		t.Errorf("oldest left = %s (%v), want %s", oldest, err, entries[4].ID)
	}
}

// 10 entries of growing size: asked to free a number of bytes that falls
// inside the third-oldest, exactly the 3 oldest go and their summed size is
// freed; 0 deletes nothing; limit caps the rows even when minBytes asks for more.
func TestDB_ServerLog_DeleteOldest(t *testing.T) {
	db := dbtest.Migrated(t)
	r := NewServerLogRepository(db)
	ctx := context.Background()

	entries := logEntries(10, time.Now().UTC())
	sizes := make([]int64, len(entries))
	for i := range entries {
		entries[i].Path = "/p/" + strings.Repeat("x", i+1) // sizes differ per entry
		raw, err := json.Marshal(entries[i])
		if err != nil {
			t.Fatal(err)
		}
		sizes[i] = int64(len(raw))
	}
	if err := r.Write(ctx, entries); err != nil {
		t.Fatalf("Write: %v", err)
	}
	oldestLeft := func() uuid.UUID {
		var id uuid.UUID
		if err := db.QueryRow(`SELECT id FROM server_logs ORDER BY id LIMIT 1`).Scan(&id); err != nil {
			t.Fatalf("oldest left: %v", err)
		}
		return id
	}

	for _, minBytes := range []int64{0, -5} {
		deleted, freed, err := r.DeleteOldest(ctx, 100, minBytes)
		if err != nil || deleted != 0 || freed != 0 || countServerLogs(t, db) != 10 {
			t.Fatalf("minBytes %d: deleted %d, freed %d, err %v, left %d; want nothing deleted", minBytes, deleted, freed, err, countServerLogs(t, db))
		}
	}

	// Inside the third entry: the first two do not cover it, the third does.
	inside := sizes[0] + sizes[1] + sizes[2]/2
	deleted, freed, err := r.DeleteOldest(ctx, 100, inside)
	if err != nil {
		t.Fatalf("DeleteOldest: %v", err)
	}
	if deleted != 3 || freed != sizes[0]+sizes[1]+sizes[2] {
		t.Errorf("deleted, freed = %d, %d, want 3, %d", deleted, freed, sizes[0]+sizes[1]+sizes[2])
	}
	if n := countServerLogs(t, db); n != 7 || oldestLeft() != entries[3].ID {
		t.Errorf("rows left = %d, oldest %s; want 7, starting at entry 3", n, oldestLeft())
	}

	// Exactly the fourth entry's size: it alone covers it, the fifth stays.
	deleted, freed, err = r.DeleteOldest(ctx, 100, sizes[3])
	if err != nil || deleted != 1 || freed != sizes[3] || oldestLeft() != entries[4].ID {
		t.Errorf("exact size: deleted %d, freed %d, err %v; want 1, %d", deleted, freed, err, sizes[3])
	}

	// limit caps the rows although far more bytes are asked for.
	deleted, freed, err = r.DeleteOldest(ctx, 2, 1<<40)
	if err != nil || deleted != 2 || freed != sizes[4]+sizes[5] || countServerLogs(t, db) != 4 {
		t.Errorf("limit 2: deleted %d, freed %d, err %v, left %d; want 2, %d, 4", deleted, freed, err, countServerLogs(t, db), sizes[4]+sizes[5])
	}
}

// writeNewestFirst writes entries in reverse, so insertion order is the
// opposite of ID order and a list that happened to follow it would fail.
func writeNewestFirst(t *testing.T, r *ServerLogRepository, entries []model.ServerLogEntry) {
	t.Helper()
	rev := make([]model.ServerLogEntry, len(entries))
	for i, e := range entries {
		rev[len(entries)-1-i] = e
	}
	for _, e := range rev {
		if err := r.Write(context.Background(), []model.ServerLogEntry{e}); err != nil {
			t.Fatalf("Write: %v", err)
		}
	}
}

func entryIDs(entries []model.ServerLogEntry) []uuid.UUID {
	out := make([]uuid.UUID, len(entries))
	for i, e := range entries {
		out[i] = e.ID
	}
	return out
}

func sameIDs(got []model.ServerLogEntry, want ...uuid.UUID) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i].ID != want[i] {
			return false
		}
	}
	return true
}

// Entries are written oldest last: the list is still newest ID first.
func TestDB_ServerLog_ListOrdersByID(t *testing.T) {
	db := dbtest.Migrated(t)
	r := NewServerLogRepository(db)
	entries := logEntries(4, time.Now().UTC())
	writeNewestFirst(t, r, entries)

	page, err := r.List(context.Background(), model.ServerLogFilter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if !sameIDs(page.Entries, entries[3].ID, entries[2].ID, entries[1].ID, entries[0].ID) || page.HasMore {
		t.Errorf("ids = %v, has_more = %v; want the 4 newest first, no more", entryIDs(page.Entries), page.HasMore)
	}
}

// 5 entries, limit 2: pages of 2, 2, 1; no entry twice.
func TestDB_ServerLog_ListCursorPages(t *testing.T) {
	db := dbtest.Migrated(t)
	r := NewServerLogRepository(db)
	entries := logEntries(5, time.Now().UTC())
	if err := r.Write(context.Background(), entries); err != nil {
		t.Fatalf("Write: %v", err)
	}

	var cursor *uuid.UUID
	var seen []uuid.UUID
	wantLens, wantMore := []int{2, 2, 1}, []bool{true, true, false}
	for i := range wantLens {
		page, err := r.List(context.Background(), model.ServerLogFilter{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("page %d: %v", i+1, err)
		}
		if len(page.Entries) != wantLens[i] || page.HasMore != wantMore[i] {
			t.Fatalf("page %d: %d entries, has_more %v; want %d, %v", i+1, len(page.Entries), page.HasMore, wantLens[i], wantMore[i])
		}
		seen = append(seen, entryIDs(page.Entries)...)
		last := page.Entries[len(page.Entries)-1].ID
		cursor = &last
	}
	for i, id := range seen {
		if want := entries[len(entries)-1-i].ID; id != want {
			t.Errorf("entry %d of the paged walk = %s, want %s", i, id, want)
		}
	}
}

// A limit of zero is the default and one above the maximum is the maximum.
func TestDB_ServerLog_ListLimitBounds(t *testing.T) {
	db := dbtest.Migrated(t)
	r := NewServerLogRepository(db)
	n := model.MaxServerLogPageLimit + 5
	if err := r.Write(context.Background(), logEntries(n, time.Now().UTC())); err != nil {
		t.Fatalf("Write: %v", err)
	}
	for _, c := range []struct{ limit, want int }{
		{0, model.DefaultServerLogPageLimit}, {-3, model.DefaultServerLogPageLimit},
		{7, 7}, {model.MaxServerLogPageLimit * 10, model.MaxServerLogPageLimit},
	} {
		page, err := r.List(context.Background(), model.ServerLogFilter{Limit: c.limit})
		if err != nil || len(page.Entries) != c.want || !page.HasMore {
			t.Errorf("limit %d: %d entries (err %v, has_more %v), want %d and more", c.limit, len(page.Entries), err, page.HasMore, c.want)
		}
	}
}

// A list leaves Metadata nil; Get returns it.
func TestDB_ServerLog_ListOmitsMetadata(t *testing.T) {
	db := dbtest.Migrated(t)
	r := NewServerLogRepository(db)
	entries := logEntries(1, time.Now().UTC())
	entries[0].Metadata = map[string]any{"from": "todo"}
	if err := r.Write(context.Background(), entries); err != nil {
		t.Fatalf("Write: %v", err)
	}
	page, err := r.List(context.Background(), model.ServerLogFilter{})
	if err != nil || len(page.Entries) != 1 {
		t.Fatalf("List: %v, %d entries", err, len(page.Entries))
	}
	if page.Entries[0].Metadata != nil {
		t.Errorf("list metadata = %v, want nil", page.Entries[0].Metadata)
	}
}

// One case per filter field, each selecting a known subset of 12 seeded
// entries. Entry i is older than entry i+1; a list is newest first.
func TestDB_ServerLog_ListFilters(t *testing.T) {
	db := dbtest.Migrated(t)
	r := NewServerLogRepository(db)
	end := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	e := logEntries(12, end)
	u1, u2, k1, s1, s2 := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	set := func(i int, f func(*model.ServerLogEntry)) { f(&e[i]) }

	set(0, func(x *model.ServerLogEntry) { x.Kind, x.Status, x.Method, x.UserID = "api", 200, "GET", &u1 })
	set(1, func(x *model.ServerLogEntry) { x.Kind, x.Status, x.Method, x.UserID = "api", 201, "POST", &u1 })
	set(2, func(x *model.ServerLogEntry) { x.Kind, x.Status, x.Method, x.UserID = "api", 301, "GET", &u2 })
	set(3, func(x *model.ServerLogEntry) { x.Kind, x.Status, x.Method, x.UserID = "api", 404, "GET", &u2 })
	set(4, func(x *model.ServerLogEntry) {
		x.Kind, x.Status, x.Method, x.Outcome = "api", 500, "DELETE", model.ServerLogOutcomeError
	})
	set(5, func(x *model.ServerLogEntry) {
		x.Kind, x.Name, x.Source, x.ActorType, x.Outcome = "action", "start_session", "worker", "agent_session", model.ServerLogOutcomeError
		x.SessionID = &s1
	})
	set(6, func(x *model.ServerLogEntry) {
		x.Kind, x.Name, x.ActorType, x.ConversationID = "action", "send_message", "assistant", &s1
	})
	set(7, func(x *model.ServerLogEntry) {
		x.Kind, x.Name, x.Source, x.ActorType, x.SessionID = "task", "retention", "worker", "system", &s2
	})
	set(8, func(x *model.ServerLogEntry) {
		x.ActorType, x.KeyID, x.KeyType, x.Path = "api_key", &k1, "user", "/api/v1/items"
	})
	set(9, func(x *model.ServerLogEntry) { x.RequestID, x.Path = "req-9", "/api/v1/things/100%" })
	set(10, func(x *model.ServerLogEntry) { x.ItemDisplayID, x.Path = "ACME-7", "/api/v1/things/1000" })
	set(11, func(x *model.ServerLogEntry) { x.Name, x.Path = "GET /Search_Me", "/api/v1/a_b\\c" })
	writeNewestFirst(t, r, e)

	ids := func(idx ...int) []uuid.UUID { // newest first, whatever order idx is given in
		var out []uuid.UUID
		for i := len(e) - 1; i >= 0; i-- {
			for _, j := range idx {
				if i == j {
					out = append(out, e[i].ID)
				}
			}
		}
		return out
	}
	at := func(i int) *time.Time { return &e[i].Time }

	cases := []struct {
		name string
		f    model.ServerLogFilter
		want []int
	}{
		{"from", model.ServerLogFilter{From: at(9)}, []int{9, 10, 11}},
		{"to", model.ServerLogFilter{To: at(1)}, []int{0, 1}},
		{"from and to", model.ServerLogFilter{From: at(3), To: at(5)}, []int{3, 4, 5}},
		{"kind", model.ServerLogFilter{Kinds: []string{"action"}}, []int{5, 6}},
		{"kinds", model.ServerLogFilter{Kinds: []string{"action", "task"}}, []int{5, 6, 7}},
		{"actor type", model.ServerLogFilter{ActorTypes: []string{"agent_session", "system"}}, []int{5, 7}},
		{"user", model.ServerLogFilter{UserID: &u2}, []int{2, 3}},
		{"key", model.ServerLogFilter{KeyID: &k1}, []int{8}},
		{"method", model.ServerLogFilter{Method: "GET"}, []int{0, 2, 3}},
		{"status class 2xx", model.ServerLogFilter{StatusClasses: []int{2}}, []int{0, 1}},
		{"status class 4xx and 5xx", model.ServerLogFilter{StatusClasses: []int{4, 5}}, []int{3, 4}},
		{"request id", model.ServerLogFilter{RequestID: "req-9"}, []int{9}},
		{"item", model.ServerLogFilter{Item: "ACME-7"}, []int{10}},
		{"session matches the session", model.ServerLogFilter{SessionID: &s1}, []int{5, 6}},
		{"session matches the conversation", model.ServerLogFilter{SessionID: &s2}, []int{7}},
		{"outcome error", model.ServerLogFilter{Outcome: "error"}, []int{4, 5}},
		{"q on name, case-insensitive", model.ServerLogFilter{Q: "start_SESSION"}, []int{5}},
		{"q on path", model.ServerLogFilter{Q: "/things/1000"}, []int{10}},
		{"q underscore is literal", model.ServerLogFilter{Q: "search_me"}, []int{11}},
		{"q backslash is literal", model.ServerLogFilter{Q: `a_b\c`}, []int{11}},
		{"kind and outcome", model.ServerLogFilter{Kinds: []string{"api"}, Outcome: "error"}, []int{4}},
		{"filters that match nothing together", model.ServerLogFilter{Kinds: []string{"task"}, Method: "GET"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.f.Limit = 100
			page, err := r.List(context.Background(), c.f)
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if !sameIDs(page.Entries, ids(c.want...)...) {
				t.Errorf("got %d entries %v, want entries %v", len(page.Entries), indexesOf(e, page.Entries), c.want)
			}
		})
	}
}

// A time range that holds nothing returns nothing, whatever the table holds on
// either side of it; an entry whose ID is a moment older than its Time (the
// pipeline reads the two apart) is still found.
func TestDB_ServerLog_ListTimeRange(t *testing.T) {
	db := dbtest.Migrated(t)
	r := NewServerLogRepository(db)
	e := logEntries(6, time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)) // a minute apart, e[5] at 12:00
	// e[2]'s ID was minted 800 ms before its Time.
	e[2].ID = model.NewServerLogID(e[2].Time.Add(-800 * time.Millisecond))
	writeNewestFirst(t, r, e)

	list := func(from, to *time.Time) []int {
		t.Helper()
		page, err := r.List(context.Background(), model.ServerLogFilter{From: from, To: to, Limit: 100})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		return indexesOf(e, page.Entries)
	}
	between := func(a, b time.Time) []int { return list(&a, &b) }

	if got := between(e[2].Time.Add(10*time.Second), e[3].Time.Add(-10*time.Second)); len(got) != 0 {
		t.Errorf("a range between two entries returned %v, want none", got)
	}
	if got := between(e[5].Time.Add(time.Hour), e[5].Time.Add(2*time.Hour)); len(got) != 0 {
		t.Errorf("a range after every entry returned %v, want none", got)
	}
	if got := between(e[0].Time.Add(-2*time.Hour), e[0].Time.Add(-time.Hour)); len(got) != 0 {
		t.Errorf("a range before every entry returned %v, want none", got)
	}
	if got := between(e[3].Time, e[1].Time); len(got) != 0 {
		t.Errorf("a range that ends before it starts returned %v, want none", got)
	}
	if got := between(e[2].Time, e[2].Time); len(got) != 1 || got[0] != 2 {
		t.Errorf("a range of exactly e[2]'s time (its ID is older) returned %v, want [2]", got)
	}
	if got := list(&e[1].Time, nil); len(got) != 5 {
		t.Errorf("from alone returned %v, want entries 5 down to 1", got)
	}
	if got := list(nil, &e[4].Time); len(got) != 5 {
		t.Errorf("to alone returned %v, want entries 4 down to 0", got)
	}
}

// indexesOf names the seeded entries a result holds, for failure messages.
func indexesOf(seeded, got []model.ServerLogEntry) []int {
	var out []int
	for _, g := range got {
		for i, s := range seeded {
			if s.ID == g.ID {
				out = append(out, i)
			}
		}
	}
	return out
}

// NamespaceID A returns only A's; NoNamespace only the entries with none; both
// at once match nothing.
func TestDB_ServerLog_ListNamespaceAndNone(t *testing.T) {
	db := dbtest.Migrated(t)
	r := NewServerLogRepository(db)
	a, b := uuid.New(), uuid.New()
	e := logEntries(5, time.Now().UTC())
	e[0].NamespaceID, e[0].NamespaceSlug = &a, "acme"
	e[1].NamespaceID, e[1].NamespaceSlug = &b, "acme" // a reused slug: the ID decides
	e[2].NamespaceID, e[2].NamespaceSlug = &a, "renamed"
	if err := r.Write(context.Background(), e); err != nil {
		t.Fatalf("Write: %v", err)
	}

	list := func(f model.ServerLogFilter) []model.ServerLogEntry {
		page, err := r.List(context.Background(), f)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		return page.Entries
	}
	if got := list(model.ServerLogFilter{NamespaceID: &a}); !sameIDs(got, e[2].ID, e[0].ID) {
		t.Errorf("namespace A: %v, want entries 2 and 0", indexesOf(e, got))
	}
	if got := list(model.ServerLogFilter{NoNamespace: true}); !sameIDs(got, e[4].ID, e[3].ID) {
		t.Errorf("no namespace: %v, want entries 4 and 3", indexesOf(e, got))
	}
	if got := list(model.ServerLogFilter{NamespaceID: &a, NoNamespace: true}); len(got) != 0 {
		t.Errorf("both: %v, want nothing", indexesOf(e, got))
	}
}

// q "100%" matches only the path holding "100%", not every path.
func TestDB_ServerLog_ListQEscapesWildcards(t *testing.T) {
	db := dbtest.Migrated(t)
	r := NewServerLogRepository(db)
	e := logEntries(3, time.Now().UTC())
	e[0].Path = "/api/v1/things/100%"
	e[1].Path = "/api/v1/things/1000"
	e[2].Path = "/api/v1/things/x"
	if err := r.Write(context.Background(), e); err != nil {
		t.Fatalf("Write: %v", err)
	}
	for _, c := range []struct {
		q    string
		want []uuid.UUID
	}{
		{"100%", []uuid.UUID{e[0].ID}},
		{"%", []uuid.UUID{e[0].ID}},
		{"things/1_00", nil},
	} {
		page, err := r.List(context.Background(), model.ServerLogFilter{Q: c.q})
		if err != nil || !sameIDs(page.Entries, c.want...) {
			t.Errorf("q %q: %d entries (err %v), want %d", c.q, len(page.Entries), err, len(c.want))
		}
	}
}

// Get returns the metadata; an unknown ID is model.ErrNotFound.
func TestDB_ServerLog_GetAndNotFound(t *testing.T) {
	db := dbtest.Migrated(t)
	r := NewServerLogRepository(db)
	ctx := context.Background()
	e := logEntries(1, time.Now().UTC())
	nsID, userID := uuid.New(), uuid.New()
	e[0].NamespaceID, e[0].NamespaceSlug, e[0].UserID = &nsID, "acme", &userID
	e[0].Status, e[0].Metadata = 418, map[string]any{"from": "todo"}
	if err := r.Write(ctx, e); err != nil {
		t.Fatalf("Write: %v", err)
	}

	got, err := r.Get(ctx, e[0].ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ID != e[0].ID || got.Status != 418 || got.NamespaceID == nil || *got.NamespaceID != nsID ||
		got.NamespaceSlug != "acme" || got.UserID == nil || *got.UserID != userID || got.Metadata["from"] != "todo" ||
		got.SizeBytes <= 0 || !got.Time.Equal(e[0].Time) || got.Time.Location() != time.UTC {
		t.Errorf("Get = %+v", got)
	}
	if _, err := r.Get(ctx, uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Get of an unknown ID: %v, want model.ErrNotFound", err)
	}
}

// Total bytes, count and oldest time; an empty table gives zeros and no time.
func TestDB_ServerLog_Stats(t *testing.T) {
	db := dbtest.Migrated(t)
	r := NewServerLogRepository(db)
	ctx := context.Background()

	empty, err := r.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats of an empty table: %v", err)
	}
	if empty.TotalBytes != 0 || empty.Entries != 0 || empty.OldestAt != nil || empty.Pending != nil {
		t.Errorf("empty Stats = %+v, want zeros and nils", empty)
	}

	e := logEntries(3, time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC))
	if err := r.Write(ctx, e); err != nil {
		t.Fatalf("Write: %v", err)
	}
	total, err := r.TotalBytes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if got.TotalBytes != total || got.Entries != 3 || got.OldestAt == nil || !got.OldestAt.Equal(e[0].Time) || got.Pending != nil {
		t.Errorf("Stats = %+v, want %d bytes, 3 entries, oldest %s, no pending", got, total, e[0].Time)
	}
}
