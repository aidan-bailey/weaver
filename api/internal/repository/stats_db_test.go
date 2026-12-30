package repository

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// statsWorld is a project as Weaver sets one up: the Task Workflow is its default, and tickets follow the
// Ticket Workflow, which has none of the default's names for a status that is open.
type statsWorld struct {
	project, user uuid.UUID
	// The task is "in_progress" (assigned), the ticket "new" (assigned) and the feedback "investigating".
	task, ticket, feedback uuid.UUID
}

func seedStatsWorld(t *testing.T, db *sql.DB, created time.Time) statsWorld {
	t.Helper()
	insert := func(query string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := db.QueryRow(query, args...).Scan(&id); err != nil {
			t.Fatalf("seeding (%s): %v", query, err)
		}
		return id
	}
	workflow := func(name string, statuses [][2]string) uuid.UUID {
		id := insert(`INSERT INTO workflows (name) VALUES ($1) RETURNING id`, name)
		for i, s := range statuses {
			insert(`INSERT INTO workflow_statuses (workflow_id, name, display_name, category, position)
				VALUES ($1, $2, $2, $3, $4) RETURNING id`, id, s[0], s[1], i)
		}
		return id
	}
	tasks := workflow("stats tasks", [][2]string{{"open", "todo"}, {"in_progress", "in_progress"}, {"done", "done"}, {"cancelled", "cancelled"}})
	tickets := workflow("stats tickets", [][2]string{{"new", "todo"}, {"investigating", "in_progress"}, {"resolved", "done"}, {"cancelled", "cancelled"}})

	var w statsWorld
	w.user = insert(`INSERT INTO users (email, display_name) VALUES ('stats@example.com', 'Stats') RETURNING id`)
	w.project = insert(`INSERT INTO projects (name, key, default_workflow_id) VALUES ('Stats', 'STATS', $1) RETURNING id`, tasks)
	for _, itemType := range []string{"ticket", "feedback"} {
		insert(`INSERT INTO project_type_workflows (project_id, work_item_type, workflow_id) VALUES ($1, $2, $3) RETURNING id`,
			w.project, itemType, tickets)
	}
	n := 0
	item := func(itemType, status string, assignee *uuid.UUID) uuid.UUID {
		n++
		return insert(`INSERT INTO work_items (project_id, item_number, display_id, type, title, status, reporter_id, assignee_id, created_at)
			VALUES ($1, $2, 'STATS-' || $2::int, $3, 'seed', $4, $5, $6, $7) RETURNING id`,
			w.project, n, itemType, status, w.user, assignee, created)
	}
	w.task = item("task", "in_progress", &w.user)
	w.ticket = item("ticket", "new", &w.user)
	w.feedback = item("feedback", "investigating", nil)
	return w
}

type statsCounts struct{ todo, inProgress, done, cancelled int }

// snapshotCounts reads the project's one snapshot, or one user's with userID set.
func snapshotCounts(t *testing.T, db *sql.DB, projectID uuid.UUID, userID *uuid.UUID) statsCounts {
	t.Helper()
	var c statsCounts
	if err := db.QueryRow(`SELECT todo_count, in_progress_count, done_count, cancelled_count
		FROM project_stats_snapshots WHERE project_id = $1 AND user_id IS NOT DISTINCT FROM $2`, projectID, userID).
		Scan(&c.todo, &c.inProgress, &c.done, &c.cancelled); err != nil {
		t.Fatalf("reading the snapshot: %v", err)
	}
	return c
}

// The Activity chart counts what the overview's cards count (ADEVT-2035).
func TestDB_StatsSnapshotAll_CountsTypesOnTheirOwnWorkflow(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedStatsWorld(t, db, time.Now())

	if err := NewStatsRepository(db).SnapshotAll(context.Background()); err != nil {
		t.Fatalf("SnapshotAll: %v", err)
	}
	if got, want := snapshotCounts(t, db, w.project, nil), (statsCounts{todo: 1, inProgress: 2}); got != want {
		t.Errorf("project snapshot = %+v, want %+v", got, want)
	}
	if got, want := snapshotCounts(t, db, w.project, &w.user), (statsCounts{todo: 1, inProgress: 1}); got != want {
		t.Errorf("assignee snapshot = %+v, want %+v", got, want)
	}
}

// A backfilled hour holds each item in the status it had then: the one before its first later move, or,
// for an item that never moved, the one it is in.
func TestDB_StatsBackfill_CountsTypesOnTheirOwnWorkflow(t *testing.T) {
	db := dbtest.Migrated(t)
	now := time.Now()
	w := seedStatsWorld(t, db, now.Add(-3*time.Hour))
	move := func(item uuid.UUID, from, to string, at time.Time) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO work_item_events (work_item_id, actor_id, event_type, field_name, old_value, new_value, created_at)
			VALUES ($1, $2, 'status_changed', 'status', $3, $4, $5)`, item, w.user, from, to, at); err != nil {
			t.Fatalf("seeding a move: %v", err)
		}
	}
	// The feedback was taken up before the hour read below, the task after it, and the ticket never moved.
	move(w.feedback, "new", "investigating", now.Add(-150*time.Minute))
	move(w.task, "open", "in_progress", now.Add(-time.Hour))

	if _, err := NewStatsRepository(db).backfillAtTime(context.Background(), now.Add(-2*time.Hour)); err != nil {
		t.Fatalf("backfillAtTime: %v", err)
	}
	if got, want := snapshotCounts(t, db, w.project, nil), (statsCounts{todo: 2, inProgress: 1}); got != want {
		t.Errorf("project snapshot = %+v, want %+v", got, want)
	}
	if got, want := snapshotCounts(t, db, w.project, &w.user), (statsCounts{todo: 2}); got != want {
		t.Errorf("assignee snapshot = %+v, want %+v", got, want)
	}
}
