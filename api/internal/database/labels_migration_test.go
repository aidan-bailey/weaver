package database_test

// Coverage: this package's migration path is exercised only by TestDB_* tests
// such as this one, which `make test-api` skips without a database; run them
// with `make test-db`, which CI does not.

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

var labelPresets = []string{
	"#64748b", "#dc2626", "#ea580c", "#d97706", "#16a34a",
	"#0d9488", "#2563eb", "#4f46e5", "#9333ea", "#db2777",
}

type labelRow struct{ name, scope, description, color string }

func projectLabels(t *testing.T, db *sql.DB, projectID string) []labelRow {
	t.Helper()
	rows, err := db.Query(`SELECT name, scope, description, color FROM labels WHERE project_id = $1 ORDER BY name COLLATE "C"`, projectID)
	if err != nil {
		t.Fatalf("querying labels: %v", err)
	}
	defer rows.Close()
	var out []labelRow
	for rows.Next() {
		var r labelRow
		if err := rows.Scan(&r.name, &r.scope, &r.description, &r.color); err != nil {
			t.Fatalf("scanning label: %v", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterating labels: %v", err)
	}
	return out
}

func names(rows []labelRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.name
	}
	return out
}

func itemLabelNames(t *testing.T, db *sql.DB, itemID string) []string {
	t.Helper()
	rows, err := db.Query(`SELECT l.name FROM work_item_labels wil JOIN labels l ON l.id = wil.label_id
		WHERE wil.work_item_id = $1 ORDER BY l.name COLLATE "C"`, itemID)
	if err != nil {
		t.Fatalf("querying attachments: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatalf("scanning attachment: %v", err)
		}
		out = append(out, n)
	}
	return out
}

func equal(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %q, want %q", what, got, want)
	}
}

func TestDB_LabelsMigration(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Open(t)

	if err := database.MigrateTo(ctx, db, 85); err != nil {
		t.Fatalf("migrating to 85: %v", err)
	}

	scan := func(query string, args ...any) string {
		t.Helper()
		var s string
		if err := db.QueryRow(query, args...).Scan(&s); err != nil {
			t.Fatalf("querying (%s): %v", query, err)
		}
		return s
	}

	userID := scan(`INSERT INTO users (email, display_name) VALUES ('seed@example.com', 'Seed') RETURNING id`)
	project := func(key string, deleted bool) string {
		return scan(`INSERT INTO projects (name, key, deleted_at) VALUES ($1, $1, CASE WHEN $2 THEN now() END) RETURNING id`, key, deleted)
	}
	p1, p2, p3, p4 := project("P1", false), project("P2", true), project("P3", false), project("P4", false)

	number := 0
	item := func(projectID string, deleted bool, labels []string) string {
		number++
		return scan(`INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id, deleted_at, labels)
			VALUES ($1, $2, $3, 'task', 'seed', $4, CASE WHEN $5 THEN now() END, $6) RETURNING id`,
			projectID, number, fmt.Sprintf("SEED-%d", number), userID, deleted, pq.Array(labels))
	}
	i1 := item(p1, false, []string{"bug", "Padded ", "a,b", ""})
	i2 := item(p1, false, []string{"Bug", "bug"})
	i3 := item(p1, true, []string{"BUG", "ghost"})
	i4 := item(p2, false, []string{"Bug"})
	i5 := item(p3, false, []string{"Zed", "zed"})
	// P4: legacy names from before any length limit. A 120-character name is
	// cut to 100; two names that share their first 100 characters (the 100th a
	// space, trimmed after the cut) become one label. \v and \f trim like
	// Go's strings.TrimSpace (written \x0b in SQL: "\v" there is a literal
	// v, which would cut "dev"), and a NULL element drops out.
	long120 := strings.Repeat("x", 120)
	shared := strings.Repeat("y", 99) + " "
	i6 := item(p4, false, []string{long120, "\vfeed\f", "dev"})
	i7 := item(p4, false, []string{shared + "alpha"})
	i8 := item(p4, false, []string{shared + "alpha", shared + "BETA"})
	if _, err := db.Exec(`UPDATE work_items SET labels = array_append(labels, NULL) WHERE id = $1`, i6); err != nil {
		t.Fatalf("appending a NULL label: %v", err)
	}

	if err := database.MigrateTo(ctx, db, 86); err != nil {
		t.Fatalf("migrating to 86: %v", err)
	}

	// Names are compared in C (byte) order, so an uppercase name sorts first.
	// P1: case variants merge, commas become spaces, padding and empties go.
	got1 := projectLabels(t, db, p1)
	equal(t, "P1 label names", names(got1), []string{"Padded", "a b", "bug", "ghost"})
	for _, l := range got1 {
		if l.scope != "project" || l.description != "" || !slices.Contains(labelPresets, l.color) {
			t.Errorf("P1 label %+v: want scope project, empty description, a preset colour", l)
		}
	}

	// P2 (soft-deleted) keeps its label, and the colour follows the name.
	got2 := projectLabels(t, db, p2)
	equal(t, "P2 label names", names(got2), []string{"Bug"})
	for _, l := range got1 {
		if l.name == "bug" && l.color != got2[0].color {
			t.Errorf("colour of bug = %s in P1 but %s in P2, want the same", l.color, got2[0].color)
		}
	}

	// P3: a tie between Zed and zed goes to the first in C order.
	equal(t, "P3 label names", names(projectLabels(t, db, p3)), []string{"Zed"})

	equal(t, "i1 labels", itemLabelNames(t, db, i1), []string{"Padded", "a b", "bug"})
	equal(t, "i2 labels", itemLabelNames(t, db, i2), []string{"bug"})
	equal(t, "i3 labels", itemLabelNames(t, db, i3), []string{"bug", "ghost"})
	equal(t, "i4 labels", itemLabelNames(t, db, i4), []string{"Bug"})
	equal(t, "i5 labels", itemLabelNames(t, db, i5), []string{"Zed"})

	x100, y99 := strings.Repeat("x", 100), strings.Repeat("y", 99)
	equal(t, "P4 label names", names(projectLabels(t, db, p4)), []string{"dev", "feed", x100, y99})
	equal(t, "i6 labels", itemLabelNames(t, db, i6), []string{"dev", "feed", x100})
	equal(t, "i7 labels", itemLabelNames(t, db, i7), []string{y99})
	equal(t, "i8 labels", itemLabelNames(t, db, i8), []string{y99})

	if n := scan(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'work_items' AND column_name = 'labels'`); n != "0" {
		t.Errorf("work_items.labels still exists after the migration")
	}
	if n := scan(`SELECT count(*) FROM work_item_events WHERE event_type IN ('labeled', 'unlabeled')`); n != "0" {
		t.Errorf("backfill wrote %s label events, want 0", n)
	}

	// Down: labels flatten back to names.
	if err := database.MigrateTo(ctx, db, 85); err != nil {
		t.Fatalf("migrating back to 85: %v", err)
	}
	downLabels := func(id string) []string {
		var l []string
		if err := db.QueryRow(`SELECT labels FROM work_items WHERE id = $1`, id).Scan(pq.Array(&l)); err != nil {
			t.Fatalf("reading labels: %v", err)
		}
		slices.Sort(l)
		return l
	}
	equal(t, "i1 labels after down", downLabels(i1), []string{"Padded", "a b", "bug"})
	equal(t, "i2 labels after down", downLabels(i2), []string{"bug"})
	equal(t, "i6 labels after down", downLabels(i6), []string{"dev", "feed", x100})
	equal(t, "i8 labels after down", downLabels(i8), []string{y99})
	if reg := scan(`SELECT coalesce(to_regclass('labels')::text, 'null')`); reg != "null" {
		t.Errorf("labels table still exists after the down migration: %s", reg)
	}
}
