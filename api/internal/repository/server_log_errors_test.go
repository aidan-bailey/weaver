package repository

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// closedDB returns a handle whose every call fails with "sql: database is
// closed" without touching a network, so the repositories' error returns run
// in the plain `make test` and not only against Postgres.
//
// Not covered, with the reason: the rows.Scan and rows.Err failures of the
// lookup and list queries. Postgres has to send a row or break the stream
// mid-result for them to fire, which needs a fake driver or a killed backend,
// machinery out of proportion to a branch that only wraps the error.
func closedDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("postgres", "postgres://u:p@127.0.0.1:1/none?sslmode=disable")
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("db.Close: %v", err)
	}
	return db
}

func TestServerLogRepository_DatabaseFailuresAreWrapped(t *testing.T) {
	ctx := context.Background()
	r := NewServerLogRepository(closedDB(t))
	id := uuid.New()
	entry := model.ServerLogEntry{ID: uuid.Must(uuid.NewV7()), Time: time.Now().UTC(), Kind: model.ServerLogKindAPI, Name: "x"}

	calls := map[string]func() error{
		"Write":           func() error { return r.Write(ctx, []model.ServerLogEntry{entry}) },
		"TotalBytes":      func() error { _, err := r.TotalBytes(ctx); return err },
		"DeleteOlderThan": func() error { _, err := r.DeleteOlderThan(ctx, time.Now(), 10); return err },
		"DeleteOldest":    func() error { _, _, err := r.DeleteOldest(ctx, 10, 1); return err },
		"List":            func() error { _, err := r.List(ctx, model.ServerLogFilter{}); return err },
		"Get":             func() error { _, err := r.Get(ctx, id); return err },
		"Stats":           func() error { _, err := r.Stats(ctx); return err },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			err := call()
			if err == nil || !strings.Contains(err.Error(), "database is closed") {
				t.Fatalf("%s error = %v, want the driver's error wrapped", name, err)
			}
			if errors.Is(err, model.ErrNotFound) {
				t.Errorf("%s turned a database failure into ErrNotFound", name)
			}
		})
	}
}

func TestServerLogRepository_WriteRefusesAnEntryItCannotEncode(t *testing.T) {
	r := NewServerLogRepository(closedDB(t))
	e := model.ServerLogEntry{ID: uuid.Must(uuid.NewV7()), Metadata: map[string]any{"bad": make(chan int)}}

	err := r.Write(context.Background(), []model.ServerLogEntry{e})
	if err == nil || !strings.Contains(err.Error(), "encoding server log entry "+e.ID.String()) {
		t.Fatalf("Write error = %v, want an encoding error naming the entry (not the closed database)", err)
	}
}

func TestServerLogLookupRepository_DatabaseFailuresAreWrapped(t *testing.T) {
	ctx := context.Background()
	r := NewServerLogLookupRepository(closedDB(t))
	ids := []uuid.UUID{uuid.New()}

	calls := map[string]func() error{
		"KeyOwners":         func() error { _, err := r.KeyOwners(ctx, ids); return err },
		"Items":             func() error { _, err := r.Items(ctx, ids); return err },
		"ProjectNamespaces": func() error { _, err := r.ProjectNamespaces(ctx, ids); return err },
		"NamespacesBySlug":  func() error { _, err := r.NamespacesBySlug(ctx, []string{"acme"}); return err },
		"UserEmails":        func() error { _, err := r.UserEmails(ctx, ids); return err },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			if err := call(); err == nil || !strings.Contains(err.Error(), "database is closed") {
				t.Fatalf("%s error = %v, want the driver's error wrapped", name, err)
			}
		})
	}
}

func TestServerLogLookupRepository_EmptyInputAsksNothing(t *testing.T) {
	ctx := context.Background()
	r := NewServerLogLookupRepository(closedDB(t)) // a query would fail

	if m, err := r.KeyOwners(ctx, nil); err != nil || len(m) != 0 {
		t.Errorf("KeyOwners(nil) = %v, %v", m, err)
	}
	if m, err := r.Items(ctx, nil); err != nil || len(m) != 0 {
		t.Errorf("Items(nil) = %v, %v", m, err)
	}
	if m, err := r.ProjectNamespaces(ctx, nil); err != nil || len(m) != 0 {
		t.Errorf("ProjectNamespaces(nil) = %v, %v", m, err)
	}
	if m, err := r.NamespacesBySlug(ctx, nil); err != nil || len(m) != 0 {
		t.Errorf("NamespacesBySlug(nil) = %v, %v", m, err)
	}
	if m, err := r.UserEmails(ctx, nil); err != nil || len(m) != 0 {
		t.Errorf("UserEmails(nil) = %v, %v", m, err)
	}
	if err := NewServerLogRepository(closedDB(t)).Write(ctx, nil); err != nil {
		t.Errorf("Write(nil) = %v", err)
	}
}
