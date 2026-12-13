package repository

// The tests in this file need Postgres: they are TestDB_* tests, which
// `go test` skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs.

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// logEntries returns n minimal entries with UUIDv7 IDs created in order, so
// the first is the oldest, logged one minute apart ending at end.
func logEntries(n int, end time.Time) []model.ServerLogEntry {
	out := make([]model.ServerLogEntry, n)
	for i := range out {
		out[i] = model.ServerLogEntry{
			ID:        uuid.Must(uuid.NewV7()),
			Time:      end.Add(-time.Duration(n-1-i) * time.Minute),
			Kind:      model.ServerLogKindAPI,
			Source:    model.ServerLogSourceAPI,
			Name:      "GET /things",
			Outcome:   model.ServerLogOutcomeOK,
			ActorType: model.ServerLogActorAnonymous,
		}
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
		ID: uuid.Must(uuid.NewV7()), Time: at, Kind: model.ServerLogKindAction, Source: model.ServerLogSourceWorker,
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
		raw, err := json.Marshal(e) // SizeBytes is 0 here
		if err != nil {
			t.Fatal(err)
		}
		want[e.ID] = len(raw)
		sum += int64(len(raw))
	}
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
