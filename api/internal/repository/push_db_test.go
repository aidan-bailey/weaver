package repository

// The tests in this file need Postgres: they are TestDB_* tests, which
// `go test` skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs.
// They cover every method of push.go.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// runSQL runs one statement the test needs and fails the test when it errors.
func runSQL(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatalf("running %q: %v", query, err)
	}
}

func insertPushUser(t *testing.T, db *sql.DB, email string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := db.QueryRow(`INSERT INTO users (email, display_name) VALUES ($1, $1) RETURNING id`, email).Scan(&id); err != nil {
		t.Fatalf("inserting user: %v", err)
	}
	return id
}

func pushSub(userID uuid.UUID, endpoint, p256dh string) *model.PushSubscription {
	return &model.PushSubscription{UserID: userID, Endpoint: endpoint, P256dh: p256dh, Auth: "auth-" + p256dh, UserAgent: "ua-" + p256dh}
}

func TestDB_PushSubscriptions_UpsertMovesDevice(t *testing.T) {
	db := dbtest.Migrated(t)
	ctx := context.Background()
	repo := NewPushRepository(db)
	a := insertPushUser(t, db, "a@example.com")
	b := insertPushUser(t, db, "b@example.com")

	first := pushSub(a, "https://push.example/e", "k1")
	if err := repo.UpsertSubscription(ctx, first); err != nil {
		t.Fatalf("A stores E: %v", err)
	}
	if first.ID == uuid.Nil || first.CreatedAt.IsZero() {
		t.Fatalf("upsert left ID/CreatedAt unset: %+v", first)
	}

	moved := pushSub(b, "https://push.example/e", "k2")
	if err := repo.UpsertSubscription(ctx, moved); err != nil {
		t.Fatalf("B stores E: %v", err)
	}
	if moved.ID != first.ID {
		t.Errorf("a moved device keeps its id: got %s, want %s", moved.ID, first.ID)
	}
	if !moved.CreatedAt.Equal(first.CreatedAt) {
		t.Errorf("a moved device keeps its created_at: got %s, want %s", moved.CreatedAt, first.CreatedAt)
	}

	var rows int
	if err := db.QueryRow(`SELECT count(*) FROM push_subscriptions`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("rows = %d, err = %v; want 1", rows, err)
	}
	got, err := repo.GetSubscription(ctx, b, "https://push.example/e")
	if err != nil {
		t.Fatalf("GetSubscription(B): %v", err)
	}
	if got.UserID != b || got.P256dh != "k2" || got.Auth != "auth-k2" || got.UserAgent != "ua-k2" {
		t.Errorf("row not B's with B's keys: %+v", got)
	}
	if got.CreatedAt.Location() != time.UTC {
		t.Errorf("CreatedAt is not UTC: %s", got.CreatedAt.Location())
	}
	if _, err := repo.GetSubscription(ctx, a, "https://push.example/e"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("GetSubscription(A, E) = %v, want ErrNotFound", err)
	}
}

func TestDB_PushSubscriptions_MovedDeviceSurvivesPrune(t *testing.T) {
	db := dbtest.Migrated(t)
	ctx := context.Background()
	repo := NewPushRepository(db)
	a := insertPushUser(t, db, "a@example.com")
	b := insertPushUser(t, db, "b@example.com")

	const moved = "https://push.example/moved"
	if err := repo.UpsertSubscription(ctx, pushSub(a, moved, "old")); err != nil {
		t.Fatalf("A stores E: %v", err)
	}
	runSQL(t, db, `UPDATE push_subscriptions SET created_at = now() - interval '1 day', updated_at = now() - interval '1 day' WHERE endpoint = $1`, moved)

	// B's 20 rows were stored 1..20 hours ago, so b-20 is the least recently stored.
	for i := 1; i <= 20; i++ {
		endpoint := fmt.Sprintf("https://push.example/b-%02d", i)
		if err := repo.UpsertSubscription(ctx, pushSub(b, endpoint, "kb")); err != nil {
			t.Fatalf("B stores %s: %v", endpoint, err)
		}
		runSQL(t, db, `UPDATE push_subscriptions SET updated_at = now() - make_interval(hours => $2) WHERE endpoint = $1`, endpoint, i)
	}

	if err := repo.UpsertSubscription(ctx, pushSub(b, moved, "new")); err != nil {
		t.Fatalf("B stores E: %v", err)
	}
	if err := repo.PruneSubscriptions(ctx, b, 20); err != nil {
		t.Fatalf("Prune: %v", err)
	}

	list, err := repo.ListSubscriptions(ctx, b)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 20 {
		t.Fatalf("B holds %d rows, want 20", len(list))
	}
	have := map[string]bool{}
	for _, s := range list {
		have[s.Endpoint] = true
	}
	if !have[moved] {
		t.Errorf("the moved device was pruned")
	}
	if have["https://push.example/b-20"] {
		t.Errorf("b-20, B's least recently stored, survived")
	}
}

func TestDB_PushSubscriptions_DeleteIsPerUser(t *testing.T) {
	db := dbtest.Migrated(t)
	ctx := context.Background()
	repo := NewPushRepository(db)
	a := insertPushUser(t, db, "a@example.com")
	b := insertPushUser(t, db, "b@example.com")
	if err := repo.UpsertSubscription(ctx, pushSub(b, "https://push.example/b", "kb")); err != nil {
		t.Fatalf("B stores: %v", err)
	}

	if err := repo.DeleteSubscription(ctx, a, "https://push.example/b"); err != nil {
		t.Fatalf("Delete(A, B's endpoint) = %v, want nil", err)
	}
	if _, err := repo.GetSubscription(ctx, b, "https://push.example/b"); err != nil {
		t.Errorf("B's device is gone after A's delete: %v", err)
	}
	if err := repo.DeleteSubscription(ctx, b, "https://push.example/b"); err != nil {
		t.Fatalf("Delete(B, own) = %v", err)
	}
	if _, err := repo.GetSubscription(ctx, b, "https://push.example/b"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("after B's own delete, Get = %v, want ErrNotFound", err)
	}
	if err := repo.DeleteSubscription(ctx, b, "https://push.example/none"); err != nil {
		t.Errorf("Delete of a missing endpoint = %v, want nil", err)
	}
}

func TestDB_PushSubscriptions_DeleteByID(t *testing.T) {
	db := dbtest.Migrated(t)
	ctx := context.Background()
	repo := NewPushRepository(db)
	a := insertPushUser(t, db, "a@example.com")
	sub := pushSub(a, "https://push.example/a", "ka")
	if err := repo.UpsertSubscription(ctx, sub); err != nil {
		t.Fatalf("A stores: %v", err)
	}
	if err := repo.DeleteSubscriptionByID(ctx, sub.ID); err != nil {
		t.Fatalf("DeleteByID: %v", err)
	}
	if err := repo.DeleteSubscriptionByID(ctx, sub.ID); err != nil {
		t.Errorf("DeleteByID of a missing row = %v, want nil", err)
	}
	list, err := repo.ListSubscriptions(ctx, a)
	if err != nil || len(list) != 0 {
		t.Errorf("List = %v, %v; want none", list, err)
	}
}

func TestDB_PushSubscriptions_ListIsOldestFirst(t *testing.T) {
	db := dbtest.Migrated(t)
	ctx := context.Background()
	repo := NewPushRepository(db)
	a := insertPushUser(t, db, "a@example.com")
	b := insertPushUser(t, db, "b@example.com")
	for i, endpoint := range []string{"https://push.example/1", "https://push.example/2", "https://push.example/3"} {
		if err := repo.UpsertSubscription(ctx, pushSub(a, endpoint, "k")); err != nil {
			t.Fatalf("A stores %s: %v", endpoint, err)
		}
		runSQL(t, db, `UPDATE push_subscriptions SET created_at = now() - make_interval(hours => $2) WHERE endpoint = $1`, endpoint, 3-i)
	}
	if err := repo.UpsertSubscription(ctx, pushSub(b, "https://push.example/other", "k")); err != nil {
		t.Fatalf("B stores: %v", err)
	}
	list, err := repo.ListSubscriptions(ctx, a)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("A has %d devices, want 3", len(list))
	}
	for i, s := range list {
		if want := fmt.Sprintf("https://push.example/%d", i+1); s.Endpoint != want {
			t.Errorf("list[%d] = %s, want %s", i, s.Endpoint, want)
		}
	}
}

func TestDB_PushSubscriptions_GoWithTheirUser(t *testing.T) {
	db := dbtest.Migrated(t)
	ctx := context.Background()
	repo := NewPushRepository(db)
	a := insertPushUser(t, db, "a@example.com")
	if err := repo.UpsertSubscription(ctx, pushSub(a, "https://push.example/a", "ka")); err != nil {
		t.Fatalf("A stores: %v", err)
	}
	runSQL(t, db, `DELETE FROM users WHERE id = $1`, a)
	var rows int
	if err := db.QueryRow(`SELECT count(*) FROM push_subscriptions`).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("rows after the user's delete = %d, err = %v; want 0", rows, err)
	}
}

func TestDB_PushSubscriptions_MarkSuccess(t *testing.T) {
	db := dbtest.Migrated(t)
	ctx := context.Background()
	repo := NewPushRepository(db)
	a := insertPushUser(t, db, "a@example.com")
	sub := pushSub(a, "https://push.example/a", "ka")
	if err := repo.UpsertSubscription(ctx, sub); err != nil {
		t.Fatalf("A stores: %v", err)
	}
	got, err := repo.GetSubscription(ctx, a, sub.Endpoint)
	if err != nil || got.LastSuccessAt != nil {
		t.Fatalf("before: LastSuccessAt = %v, err = %v; want nil", got, err)
	}

	at := time.Date(2026, 12, 16, 10, 30, 0, 0, time.FixedZone("x", 2*3600))
	if err := repo.MarkSubscriptionSuccess(ctx, sub.ID, at); err != nil {
		t.Fatalf("MarkSuccess: %v", err)
	}
	got, err = repo.GetSubscription(ctx, a, sub.Endpoint)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.LastSuccessAt == nil || !got.LastSuccessAt.Equal(at) {
		t.Fatalf("LastSuccessAt = %v, want %s", got.LastSuccessAt, at)
	}
	if got.LastSuccessAt.Location() != time.UTC {
		t.Errorf("LastSuccessAt is not UTC: %s", got.LastSuccessAt.Location())
	}
	list, err := repo.ListSubscriptions(ctx, a)
	if err != nil || len(list) != 1 || list[0].LastSuccessAt == nil || !list[0].LastSuccessAt.Equal(at) {
		t.Errorf("List = %+v, %v; want LastSuccessAt %s", list, err, at)
	}
}

func TestDB_PushKeys_FirstPairWins(t *testing.T) {
	db := dbtest.Migrated(t)
	ctx := context.Background()
	repo := NewPushRepository(db)

	if _, _, err := repo.GetKeys(ctx); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("GetKeys on an empty table = %v, want ErrNotFound", err)
	}
	pub, enc, err := repo.EnsureKeys(ctx, "pub1", "enc1")
	if err != nil || pub != "pub1" || enc != "enc1" {
		t.Fatalf("EnsureKeys(1) = %q, %q, %v", pub, enc, err)
	}
	pub, enc, err = repo.EnsureKeys(ctx, "pub2", "enc2")
	if err != nil || pub != "pub1" || enc != "enc1" {
		t.Fatalf("EnsureKeys(2) = %q, %q, %v; want the first pair", pub, enc, err)
	}
	pub, enc, err = repo.GetKeys(ctx)
	if err != nil || pub != "pub1" || enc != "enc1" {
		t.Fatalf("GetKeys = %q, %q, %v", pub, enc, err)
	}
}
