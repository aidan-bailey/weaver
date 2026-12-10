// Package dbtest gives tests an empty scratch Postgres database. It needs a
// server named by WEAVER_TEST_DATABASE_URL (make test-db starts one in Docker)
// and skips the test when none is configured.
package dbtest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/database"
)

// EnvURL names the environment variable holding the admin connection URL of
// the Postgres server the tests may create databases on.
const EnvURL = "WEAVER_TEST_DATABASE_URL"

// Open creates a database named wtest_<12 hex> on the configured server,
// returns a connection to it and drops it when the test ends. Each call gets
// its own database, so packages can run in parallel against one server.
func Open(t *testing.T) *sql.DB {
	t.Helper()

	adminURL := os.Getenv(EnvURL)
	if adminURL == "" {
		t.Skip(EnvURL + " not set; run make test-db")
	}

	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("generating database name: %v", err)
	}
	name := "wtest_" + hex.EncodeToString(buf)

	ctx := context.Background()
	admin, err := sql.Open("postgres", adminURL)
	if err != nil {
		t.Fatalf("opening admin connection: %v", err)
	}
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close()
		t.Fatalf("creating database %s: %v", name, err)
	}

	u, err := url.Parse(adminURL)
	if err != nil {
		admin.Close()
		t.Fatalf("parsing %s: %v", EnvURL, err)
	}
	u.Path = "/" + name

	db, err := sql.Open("postgres", u.String())
	if err != nil {
		admin.Close()
		t.Fatalf("opening %s: %v", name, err)
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		admin.Close()
		t.Fatalf("connecting to %s: %v", name, err)
	}

	t.Cleanup(func() {
		db.Close()
		dropCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := admin.ExecContext(dropCtx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("dropping database %s: %v", name, err)
		}
		admin.Close()
	})

	return db
}

// Migrated is Open followed by every migration.
func Migrated(t *testing.T) *sql.DB {
	t.Helper()
	db := Open(t)
	if err := database.Migrate(context.Background(), db); err != nil {
		t.Fatalf("migrating: %v", err)
	}
	return db
}
