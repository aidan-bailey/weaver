package repository

// The tests in this file need Postgres: they are TestDB_* tests, which `go test`
// skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs. They run the
// counter, the one-open-pull-request-per-session index, the item links and the
// list filters, which only the real tables decide.

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// newPullRequestFor builds an open pull request on repo for session, opened by
// the world's user. The caller gives the ID; the repository assigns the number.
func newPullRequestFor(w labelWorld, repo, project uuid.UUID, session *uuid.UUID) *model.PullRequest {
	user := w.User
	return &model.PullRequest{
		ID: uuid.Must(uuid.NewV7()), RepositoryID: repo, ProjectID: project, SessionID: session,
		HeadBranch: "feature", BaseBranch: "main", Title: "A pull request", Description: "Why",
		AuthorID: &user, State: model.PullRequestOpen,
	}
}

func openedEvent(pr *model.PullRequest) *model.PullRequestEvent {
	return &model.PullRequestEvent{
		ID: uuid.Must(uuid.NewV7()), PullRequestID: pr.ID, ActorID: pr.AuthorID, EventType: model.PullRequestEventOpened,
	}
}

func eventOf(prID uuid.UUID, typ string, meta map[string]any) *model.PullRequestEvent {
	return &model.PullRequestEvent{ID: uuid.Must(uuid.NewV7()), PullRequestID: prID, EventType: typ, Metadata: meta}
}

// seedSessionOn seeds an ended session on item: loom allows one active session
// per item, and a pull request outlives its session.
func seedSessionOn(t *testing.T, db *sql.DB, item uuid.UUID) *uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := db.QueryRow(`INSERT INTO loom_sessions (id, work_item_id, loom_workspace, title, status, ended_at)
		VALUES (gen_random_uuid(), $1, 'ws', 't', 'ended', now()) RETURNING id`, item).Scan(&id); err != nil {
		t.Fatalf("seeding loom session: %v", err)
	}
	return &id
}

// createPR creates an open pull request for a fresh session on item I1.
func createPR(t *testing.T, ctx context.Context, db *sql.DB, r *PullRequestRepository, w labelWorld, repo uuid.UUID) *model.PullRequest {
	t.Helper()
	pr := newPullRequestFor(w, repo, w.P1, seedSessionOn(t, db, w.I1))
	if err := r.Create(ctx, pr, w.I1, openedEvent(pr)); err != nil {
		t.Fatalf("Create: %v", err)
	}
	return pr
}

func TestDB_PullRequest_NumbersPerRepository(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()

	a1 := createPR(t, ctx, db, r, w, w.R1)
	a2 := createPR(t, ctx, db, r, w, w.R1)
	b1 := createPR(t, ctx, db, r, w, w.R2)
	if a1.Number != 1 || a2.Number != 2 || b1.Number != 1 {
		t.Errorf("numbers = %d, %d on repository A and %d on B; want 1, 2 and 1", a1.Number, a2.Number, b1.Number)
	}

	got, err := r.GetByNumber(ctx, w.R1, 2)
	if err != nil {
		t.Fatalf("GetByNumber: %v", err)
	}
	if got.ID != a2.ID || got.RepositoryName != "r1" || got.AuthorName == nil || *got.AuthorName != "Seed" ||
		got.State != model.PullRequestOpen || got.CommentCount != 0 || got.CreatedAt.IsZero() || got.CreatedAt.Location().String() != "UTC" {
		t.Errorf("GetByNumber = %+v; want the second pull request of r1 with its joins", got)
	}
	if _, err := r.GetByNumber(ctx, w.R1, 3); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("GetByNumber of a missing number = %v; want ErrNotFound", err)
	}

	open, err := r.OpenForSession(ctx, *a2.SessionID)
	if err != nil || open.ID != a2.ID {
		t.Errorf("OpenForSession = %v, %v; want the second pull request", open, err)
	}
	if _, err := r.OpenForSession(ctx, uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("OpenForSession of an unknown session = %v; want ErrNotFound", err)
	}

	evs, err := r.Events(ctx, a2.ID)
	if err != nil || len(evs) != 1 || evs[0].EventType != model.PullRequestEventOpened || evs[0].ActorName == nil || *evs[0].ActorName != "Seed" {
		t.Errorf("Events = %+v, %v; want the opened event with its actor", evs, err)
	}
	items, err := r.Items(ctx, a2.ID)
	if err != nil || len(items) != 1 || items[0].WorkItemID != w.I1 || !items[0].SessionItem || items[0].DisplayID != "SEED-1" {
		t.Errorf("Items = %+v, %v; want the session's item", items, err)
	}
}

func TestDB_PullRequest_ConcurrentCreatesGetDistinctNumbers(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()

	const n = 8
	prs := make([]*model.PullRequest, n)
	for i := range prs {
		prs[i] = newPullRequestFor(w, w.R1, w.P1, seedSessionOn(t, db, w.I1))
	}
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range prs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = r.Create(ctx, prs[i], w.I1, openedEvent(prs[i]))
		}()
	}
	wg.Wait()

	var numbers []int
	for i, err := range errs {
		if err != nil {
			t.Fatalf("Create %d: %v", i, err)
		}
		numbers = append(numbers, prs[i].Number)
	}
	sort.Ints(numbers)
	for i, got := range numbers {
		if got != i+1 {
			t.Fatalf("numbers = %v; want exactly 1..%d", numbers, n)
		}
	}
}

func TestDB_PullRequest_OneOpenPerSession(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()

	session := seedSessionOn(t, db, w.I1)
	first := newPullRequestFor(w, w.R1, w.P1, session)
	if err := r.Create(ctx, first, w.I1, openedEvent(first)); err != nil {
		t.Fatalf("Create: %v", err)
	}
	second := newPullRequestFor(w, w.R1, w.P1, session)
	if err := r.Create(ctx, second, w.I1, openedEvent(second)); !errors.Is(err, model.ErrAlreadyExists) {
		t.Fatalf("a second open pull request for the session = %v; want ErrAlreadyExists", err)
	}
	// The failed create rolled back with its counter bump: no row, no event, no number gap.
	if _, err := r.GetByNumber(ctx, w.R1, 2); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("the rolled-back pull request exists: %v", err)
	}

	closedBy := w.User
	moved, err := r.SetState(ctx, first.ID, model.PullRequestOpen, model.PullRequestClosed, &closedBy, eventOf(first.ID, model.PullRequestEventClosed, nil))
	if err != nil || !moved {
		t.Fatalf("SetState open->closed = %v, %v; want true", moved, err)
	}
	closed, err := r.GetByNumber(ctx, w.R1, first.Number)
	if err != nil || closed.State != model.PullRequestClosed || closed.ClosedAt == nil || closed.ClosedBy == nil || *closed.ClosedBy != w.User {
		t.Fatalf("closed pull request = %+v, %v; want closed_at and closed_by set", closed, err)
	}
	if _, err := r.OpenForSession(ctx, *session); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("OpenForSession after closing = %v; want ErrNotFound", err)
	}

	// Closing again moves nothing and records no event.
	moved, err = r.SetState(ctx, first.ID, model.PullRequestOpen, model.PullRequestClosed, &closedBy, eventOf(first.ID, model.PullRequestEventClosed, nil))
	if err != nil || moved {
		t.Errorf("SetState open->closed on a closed one = %v, %v; want false", moved, err)
	}
	if evs, _ := r.Events(ctx, first.ID); len(evs) != 2 {
		t.Errorf("events = %d; want opened and one closed", len(evs))
	}

	third := newPullRequestFor(w, w.R1, w.P1, session)
	if err := r.Create(ctx, third, w.I1, openedEvent(third)); err != nil {
		t.Fatalf("Create after closing the first: %v", err)
	}
	moved, err = r.SetState(ctx, first.ID, model.PullRequestClosed, model.PullRequestOpen, &closedBy, eventOf(first.ID, model.PullRequestEventReopened, nil))
	if !errors.Is(err, model.ErrAlreadyExists) || moved {
		t.Errorf("reopening beside an open one = %v, %v; want false, ErrAlreadyExists", moved, err)
	}
	if evs, _ := r.Events(ctx, first.ID); len(evs) != 2 {
		t.Errorf("a failed reopen recorded an event: %d events", len(evs))
	}

	// Closing the third lets the first reopen, which clears closed_at and closed_by.
	if _, err := r.SetState(ctx, third.ID, model.PullRequestOpen, model.PullRequestClosed, &closedBy, nil); err != nil {
		t.Fatalf("closing the third: %v", err)
	}
	if moved, err := r.SetState(ctx, first.ID, model.PullRequestClosed, model.PullRequestOpen, &closedBy, eventOf(first.ID, model.PullRequestEventReopened, nil)); err != nil || !moved {
		t.Fatalf("reopening = %v, %v; want true", moved, err)
	}
	reopened, err := r.GetByNumber(ctx, w.R1, first.Number)
	if err != nil || reopened.State != model.PullRequestOpen || reopened.ClosedAt != nil || reopened.ClosedBy != nil {
		t.Errorf("reopened pull request = %+v, %v; want closed_at and closed_by cleared", reopened, err)
	}
}

// LatestForSession answers the session's open pull request ahead of a newer
// closed one, and the newest when none is open.
func TestDB_PullRequest_LatestForSessionPrefersTheOpenOne(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()

	session := seedSessionOn(t, db, w.I1)
	if _, err := r.LatestForSession(ctx, *session); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("LatestForSession with no pull request = %v; want ErrNotFound", err)
	}
	by := w.User
	closeIt := func(pr *model.PullRequest) {
		t.Helper()
		if moved, err := r.SetState(ctx, pr.ID, model.PullRequestOpen, model.PullRequestClosed, &by, nil); err != nil || !moved {
			t.Fatalf("closing #%d = %v, %v; want true", pr.Number, moved, err)
		}
	}
	latest := func() *model.PullRequest {
		t.Helper()
		pr, err := r.LatestForSession(ctx, *session)
		if err != nil {
			t.Fatalf("LatestForSession: %v", err)
		}
		return pr
	}

	older := newPullRequestFor(w, w.R1, w.P1, session)
	if err := r.Create(ctx, older, w.I1, openedEvent(older)); err != nil {
		t.Fatalf("Create: %v", err)
	}
	closeIt(older)
	newer := newPullRequestFor(w, w.R1, w.P1, session)
	if err := r.Create(ctx, newer, w.I1, openedEvent(newer)); err != nil {
		t.Fatalf("Create: %v", err)
	}
	closeIt(newer)
	if got := latest(); got.ID != newer.ID {
		t.Errorf("with both closed, latest = #%d; want the newer #%d", got.Number, newer.Number)
	}

	if moved, err := r.SetState(ctx, older.ID, model.PullRequestClosed, model.PullRequestOpen, &by, nil); err != nil || !moved {
		t.Fatalf("reopening #%d = %v, %v; want true", older.Number, moved, err)
	}
	if got := latest(); got.ID != older.ID || got.State != model.PullRequestOpen {
		t.Errorf("latest = #%d (%s); want the open #%d ahead of the newer closed one", got.Number, got.State, older.Number)
	}
}

func TestDB_PullRequest_SessionItemCannotBeUnlinked(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()
	pr := createPR(t, ctx, db, r, w, w.R1)

	// The session row is gone, as when loom forgets it: the item stays the session's.
	if _, err := db.Exec(`DELETE FROM loom_sessions WHERE id = $1`, *pr.SessionID); err != nil {
		t.Fatalf("deleting the session: %v", err)
	}
	if ok, err := r.UnlinkItem(ctx, pr.ID, w.I1, eventOf(pr.ID, model.PullRequestEventItemUnlinked, nil)); err != nil || ok {
		t.Errorf("UnlinkItem of the session's item = %v, %v; want false", ok, err)
	}

	by := w.User
	linked, err := r.LinkItem(ctx, pr.ID, w.I2, &by, eventOf(pr.ID, model.PullRequestEventItemLinked, map[string]any{"item_number": 1}))
	if err != nil || !linked {
		t.Fatalf("LinkItem = %v, %v; want true", linked, err)
	}
	again, err := r.LinkItem(ctx, pr.ID, w.I2, &by, eventOf(pr.ID, model.PullRequestEventItemLinked, nil))
	if err != nil || again {
		t.Errorf("LinkItem of a linked item = %v, %v; want false", again, err)
	}
	// Linking the session's item by hand does not make it removable or a second link.
	if again, err := r.LinkItem(ctx, pr.ID, w.I1, &by, nil); err != nil || again {
		t.Errorf("LinkItem of the session's item = %v, %v; want false", again, err)
	}
	items, err := r.Items(ctx, pr.ID)
	if err != nil || len(items) != 2 || items[0].WorkItemID != w.I1 || !items[0].SessionItem || items[1].WorkItemID != w.I2 || items[1].SessionItem {
		t.Fatalf("Items = %+v, %v; want the session's item then the hand-linked one", items, err)
	}

	// A deleted item drops out of the list.
	if _, err := db.Exec(`UPDATE work_items SET deleted_at = now() WHERE id = $1`, w.I2); err != nil {
		t.Fatalf("deleting the item: %v", err)
	}
	if items, _ := r.Items(ctx, pr.ID); len(items) != 1 {
		t.Errorf("Items after deleting a linked item = %d; want 1", len(items))
	}
	if _, err := db.Exec(`UPDATE work_items SET deleted_at = NULL WHERE id = $1`, w.I2); err != nil {
		t.Fatalf("restoring the item: %v", err)
	}

	if ok, err := r.UnlinkItem(ctx, pr.ID, w.I2, eventOf(pr.ID, model.PullRequestEventItemUnlinked, nil)); err != nil || !ok {
		t.Errorf("UnlinkItem of a hand-linked item = %v, %v; want true", ok, err)
	}
	if ok, err := r.UnlinkItem(ctx, pr.ID, w.I2, eventOf(pr.ID, model.PullRequestEventItemUnlinked, nil)); err != nil || ok {
		t.Errorf("UnlinkItem of an unlinked item = %v, %v; want false", ok, err)
	}
	evs, err := r.Events(ctx, pr.ID)
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	var types []string
	for _, e := range evs {
		types = append(types, e.EventType)
	}
	want := []string{model.PullRequestEventOpened, model.PullRequestEventItemLinked, model.PullRequestEventItemUnlinked}
	if len(types) != len(want) || types[0] != want[0] || types[1] != want[1] || types[2] != want[2] {
		t.Errorf("event types = %v; want %v (only real changes record one)", types, want)
	}
	if v, ok := evs[1].Metadata["item_number"].(float64); !ok || v != 1 {
		t.Errorf("item_linked metadata = %v; want it kept", evs[1].Metadata)
	}
}

func TestDB_PullRequest_UpdateKeepsUnsetFields(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()
	pr := createPR(t, ctx, db, r, w, w.R1)

	title := "Renamed"
	if err := r.Update(ctx, pr.ID, &title, nil, eventOf(pr.ID, model.PullRequestEventEdited, map[string]any{"fields": []string{"title"}})); err != nil {
		t.Fatalf("Update: %v", err)
	}
	got, err := r.GetByNumber(ctx, w.R1, pr.Number)
	if err != nil || got.Title != "Renamed" || got.Description != "Why" {
		t.Errorf("after Update = %+v, %v; want the new title and the old description", got, err)
	}
	if evs, _ := r.Events(ctx, pr.ID); len(evs) != 2 || evs[1].EventType != model.PullRequestEventEdited {
		t.Errorf("events = %+v; want opened then edited", evs)
	}
	if err := r.Update(ctx, uuid.New(), &title, nil, nil); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Update of an unknown pull request = %v; want ErrNotFound", err)
	}
}

func TestDB_PullRequest_ListFiltersAndCursor(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()

	// Newest last: IDs are UUIDv7, so the list (newest first) runs p4, p3, p2, p1.
	p1 := createPR(t, ctx, db, r, w, w.R1)
	p2 := createPR(t, ctx, db, r, w, w.R2)
	p3 := createPR(t, ctx, db, r, w, w.R1)
	p4 := createPR(t, ctx, db, r, w, w.R1)
	if _, err := r.SetState(ctx, p3.ID, model.PullRequestOpen, model.PullRequestClosed, &w.User, nil); err != nil {
		t.Fatalf("closing p3: %v", err)
	}
	if _, err := r.LinkItem(ctx, p2.ID, w.I2, &w.User, nil); err != nil {
		t.Fatalf("linking: %v", err)
	}
	// A pull request of another project never lists.
	other := newPullRequestFor(w, w.R1, w.P2, seedSessionOn(t, db, w.I2))
	if err := r.Create(ctx, other, w.I2, nil); err != nil {
		t.Fatalf("Create in another project: %v", err)
	}
	// A comment counts, a deleted one does not.
	for _, deleted := range []bool{false, true} {
		if _, err := db.Exec(`INSERT INTO pull_request_comments (id, pull_request_id, body, deleted_at)
			VALUES ($1, $2, 'hi', CASE WHEN $3 THEN now() END)`, uuid.Must(uuid.NewV7()), p4.ID, deleted); err != nil {
			t.Fatalf("seeding comment: %v", err)
		}
	}

	ids := func(prs []model.PullRequest) []uuid.UUID {
		var out []uuid.UUID
		for _, p := range prs {
			out = append(out, p.ID)
		}
		return out
	}
	check := func(step string, f model.PullRequestFilter, wantIDs ...uuid.UUID) bool {
		t.Helper()
		f.ProjectID = w.P1
		prs, more, err := r.List(ctx, f)
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		got := ids(prs)
		if len(got) != len(wantIDs) {
			t.Errorf("%s: got %d pull requests; want %d", step, len(got), len(wantIDs))
			return more
		}
		for i := range got {
			if got[i] != wantIDs[i] {
				t.Errorf("%s: row %d = %v; want %v", step, i, got[i], wantIDs[i])
			}
		}
		return more
	}

	check("every state", model.PullRequestFilter{}, p4.ID, p3.ID, p2.ID, p1.ID)
	check("open", model.PullRequestFilter{State: model.PullRequestOpen}, p4.ID, p2.ID, p1.ID)
	check("closed", model.PullRequestFilter{State: model.PullRequestClosed}, p3.ID)
	check("merged", model.PullRequestFilter{State: model.PullRequestMerged})
	check("repository", model.PullRequestFilter{RepositoryID: &w.R2}, p2.ID)
	check("item", model.PullRequestFilter{WorkItemID: &w.I2}, p2.ID)
	check("session item", model.PullRequestFilter{WorkItemID: &w.I1}, p4.ID, p3.ID, p2.ID, p1.ID)
	check("cursor", model.PullRequestFilter{Cursor: &p3.ID}, p2.ID, p1.ID)
	if more := check("full page", model.PullRequestFilter{Limit: 2}, p4.ID, p3.ID); !more {
		t.Error("a full page reported no more rows")
	}
	if more := check("exact last page", model.PullRequestFilter{Limit: 2, Cursor: &p3.ID}, p2.ID, p1.ID); more {
		t.Error("the last page reported more rows")
	}

	prs, _, err := r.List(ctx, model.PullRequestFilter{ProjectID: w.P1})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if prs[0].CommentCount != 1 || prs[0].RepositoryName != "r1" {
		t.Errorf("first row = comments %d, repo %q; want 1 comment and r1", prs[0].CommentCount, prs[0].RepositoryName)
	}
}

func TestDB_PullRequest_OpenForFollowScope(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()

	a := createPR(t, ctx, db, r, w, w.R1)
	b := createPR(t, ctx, db, r, w, w.R1)
	closed := createPR(t, ctx, db, r, w, w.R1)
	if ok, err := r.SetState(ctx, closed.ID, model.PullRequestOpen, model.PullRequestClosed, &w.User, nil); err != nil || !ok {
		t.Fatalf("closing: %v, %v", ok, err)
	}
	// r3 is a deleted repository, still assigned to P1.
	gone := createPR(t, ctx, db, r, w, w.R3)
	// r2 is not assigned to P1: a pull request opened there has lost its assignment.
	unassigned := createPR(t, ctx, db, r, w, w.R2)

	got, err := r.OpenForFollow(ctx)
	if err != nil {
		t.Fatalf("OpenForFollow: %v", err)
	}
	var ids []uuid.UUID
	for _, f := range got {
		ids = append(ids, f.ID)
	}
	if len(ids) != 2 || ids[0] != a.ID || ids[1] != b.ID {
		t.Errorf("OpenForFollow = %v; want the two open pull requests of r1 (not %v, %v, %v)", ids, closed.ID, gone.ID, unassigned.ID)
	}
	if got[0].RepositoryID != w.R1 || got[0].HeadBranch != "feature" || got[0].BaseBranch != "main" || got[0].HeadCommit != nil {
		t.Errorf("first follow row = %+v", got[0])
	}

	// A deleted project drops its pull requests too.
	if _, err := db.Exec(`UPDATE projects SET deleted_at = now() WHERE id = $1`, w.P1); err != nil {
		t.Fatalf("deleting the project: %v", err)
	}
	if got, err := r.OpenForFollow(ctx); err != nil || len(got) != 0 {
		t.Errorf("OpenForFollow of a deleted project = %v, %v; want none", got, err)
	}
}

func TestDB_PullRequest_RecordHeadIsConditional(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()
	pr := createPR(t, ctx, db, r, w, w.R1)
	str := func(s string) *string { return &s }
	pushed := func(from *string, to string) *model.PullRequestEvent {
		f := any(nil)
		if from != nil {
			f = *from
		}
		return eventOf(pr.ID, model.PullRequestEventPushed, map[string]any{"from": f, "to": to})
	}
	countEvents := func(typ string) int {
		t.Helper()
		evs, err := r.Events(ctx, pr.ID)
		if err != nil {
			t.Fatalf("Events: %v", err)
		}
		n := 0
		for _, e := range evs {
			if e.EventType == typ {
				n++
			}
		}
		return n
	}

	// First sight: from NULL fills the head, opened_commit and merge base.
	ok, err := r.RecordHead(ctx, model.PullRequestHeadUpdate{ID: pr.ID, From: nil, To: "aaa", MergeBase: str("mb1")}, pushed(nil, "aaa"))
	if err != nil || !ok {
		t.Fatalf("first RecordHead = %v, %v; want true", ok, err)
	}
	got, _ := r.GetByNumber(ctx, w.R1, pr.Number)
	if got.HeadCommit == nil || *got.HeadCommit != "aaa" || got.OpenedCommit == nil || *got.OpenedCommit != "aaa" || got.MergeBase == nil || *got.MergeBase != "mb1" {
		t.Fatalf("after first sight = head %v, opened %v, merge base %v", got.HeadCommit, got.OpenedCommit, got.MergeBase)
	}

	// A move with no merge base keeps the stored one and the opened commit,
	// and clears a branch-deleted mark.
	if _, err := db.Exec(`UPDATE pull_requests SET branch_deleted_at = now() WHERE id = $1`, pr.ID); err != nil {
		t.Fatalf("marking deleted: %v", err)
	}
	ok, err = r.RecordHead(ctx, model.PullRequestHeadUpdate{ID: pr.ID, From: str("aaa"), To: "bbb"}, pushed(str("aaa"), "bbb"))
	if err != nil || !ok {
		t.Fatalf("second RecordHead = %v, %v; want true", ok, err)
	}
	got, _ = r.GetByNumber(ctx, w.R1, pr.Number)
	if *got.HeadCommit != "bbb" || *got.OpenedCommit != "aaa" || got.MergeBase == nil || *got.MergeBase != "mb1" || got.BranchDeletedAt != nil {
		t.Errorf("after the second = head %v, opened %v, merge base %v, deleted %v", *got.HeadCommit, *got.OpenedCommit, got.MergeBase, got.BranchDeletedAt)
	}
	if n := countEvents(model.PullRequestEventPushed); n != 2 {
		t.Fatalf("pushed events = %d; want 2", n)
	}

	// A stale From moves nothing and records nothing.
	ok, err = r.RecordHead(ctx, model.PullRequestHeadUpdate{ID: pr.ID, From: str("aaa"), To: "ccc"}, pushed(str("aaa"), "ccc"))
	if err != nil || ok {
		t.Errorf("stale RecordHead = %v, %v; want false", ok, err)
	}
	if n := countEvents(model.PullRequestEventPushed); n != 2 {
		t.Errorf("pushed events after a stale write = %d; want 2", n)
	}

	// A closed pull request is left alone.
	if ok, err := r.SetState(ctx, pr.ID, model.PullRequestOpen, model.PullRequestClosed, &w.User, nil); err != nil || !ok {
		t.Fatalf("closing: %v, %v", ok, err)
	}
	ok, err = r.RecordHead(ctx, model.PullRequestHeadUpdate{ID: pr.ID, From: str("bbb"), To: "ddd"}, pushed(str("bbb"), "ddd"))
	if err != nil || ok {
		t.Errorf("RecordHead on a closed pull request = %v, %v; want false", ok, err)
	}
	if n := countEvents(model.PullRequestEventPushed); n != 2 {
		t.Errorf("pushed events after a closed write = %d; want 2", n)
	}
	if ok, err := r.RecordBranchDeleted(ctx, pr.ID, eventOf(pr.ID, model.PullRequestEventBranchDeleted, nil)); err != nil || ok {
		t.Errorf("RecordBranchDeleted on a closed pull request = %v, %v; want false", ok, err)
	}
}

func TestDB_PullRequest_RecordBranchDeletedOnce(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()
	pr := createPR(t, ctx, db, r, w, w.R1)

	for i, want := range []bool{true, false} {
		ok, err := r.RecordBranchDeleted(ctx, pr.ID, eventOf(pr.ID, model.PullRequestEventBranchDeleted, nil))
		if err != nil || ok != want {
			t.Fatalf("RecordBranchDeleted #%d = %v, %v; want %v", i+1, ok, err, want)
		}
	}
	evs, err := r.Events(ctx, pr.ID)
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	n := 0
	for _, e := range evs {
		if e.EventType == model.PullRequestEventBranchDeleted {
			n++
		}
	}
	got, _ := r.GetByNumber(ctx, w.R1, pr.Number)
	if n != 1 || got.BranchDeletedAt == nil || got.BranchDeletedAt.Location().String() != "UTC" {
		t.Errorf("branch_deleted events = %d, branch_deleted_at = %v; want one event and a UTC time", n, got.BranchDeletedAt)
	}
}

func TestDB_PullRequest_ClearBranchDeleted(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()
	pr := createPR(t, ctx, db, r, w, w.R1)
	events := func() int {
		t.Helper()
		evs, err := r.Events(ctx, pr.ID)
		if err != nil {
			t.Fatalf("Events: %v", err)
		}
		return len(evs)
	}
	if _, err := db.Exec(`UPDATE pull_requests SET head_commit = 'aaa', opened_commit = 'aaa', branch_deleted_at = now() WHERE id = $1`, pr.ID); err != nil {
		t.Fatalf("seeding a deleted branch: %v", err)
	}
	before := events()

	// A head that is no longer the stored one clears nothing.
	if ok, err := r.ClearBranchDeleted(ctx, pr.ID, "zzz"); err != nil || ok {
		t.Errorf("ClearBranchDeleted with a stale head = %v, %v; want false", ok, err)
	}
	if ok, err := r.ClearBranchDeleted(ctx, pr.ID, "aaa"); err != nil || !ok {
		t.Fatalf("ClearBranchDeleted = %v, %v; want true", ok, err)
	}
	got, _ := r.GetByNumber(ctx, w.R1, pr.Number)
	if got.BranchDeletedAt != nil || got.HeadCommit == nil || *got.HeadCommit != "aaa" {
		t.Errorf("after clearing = head %v, deleted %v; want the head kept and the mark gone", got.HeadCommit, got.BranchDeletedAt)
	}
	if n := events(); n != before {
		t.Errorf("events = %d, want %d: clearing the mark writes none", n, before)
	}
	// Nothing is marked any more.
	if ok, err := r.ClearBranchDeleted(ctx, pr.ID, "aaa"); err != nil || ok {
		t.Errorf("second ClearBranchDeleted = %v, %v; want false", ok, err)
	}

	// A closed pull request is left alone.
	if _, err := db.Exec(`UPDATE pull_requests SET branch_deleted_at = now() WHERE id = $1`, pr.ID); err != nil {
		t.Fatalf("marking again: %v", err)
	}
	if ok, err := r.SetState(ctx, pr.ID, model.PullRequestOpen, model.PullRequestClosed, &w.User, nil); err != nil || !ok {
		t.Fatalf("closing: %v, %v", ok, err)
	}
	if ok, err := r.ClearBranchDeleted(ctx, pr.ID, "aaa"); err != nil || ok {
		t.Errorf("ClearBranchDeleted on a closed pull request = %v, %v; want false", ok, err)
	}
}

// Deleting a namespace cascades to its repositories, and a pull request on one
// (with its comments, events and linked items) goes with it rather than
// blocking the delete. The namespace's projects are soft-deleted and detached
// first, as NamespaceService.DeleteNamespace does.
func TestDB_PullRequest_NamespaceDeleteTakesItsPullRequests(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()
	pr := createPR(t, ctx, db, r, w, w.R1)
	by := w.User
	if ok, err := r.LinkItem(ctx, pr.ID, w.I2, &by, eventOf(pr.ID, model.PullRequestEventItemLinked, nil)); err != nil || !ok {
		t.Fatalf("LinkItem = %v, %v", ok, err)
	}
	comment := &model.PullRequestComment{ID: uuid.Must(uuid.NewV7()), PullRequestID: pr.ID, AuthorID: &by, Body: "a comment"}
	if err := NewPullRequestCommentRepository(db).Create(ctx, comment); err != nil {
		t.Fatalf("creating a comment: %v", err)
	}

	if _, err := db.Exec(`UPDATE projects SET deleted_at = now() WHERE namespace_id = $1 AND deleted_at IS NULL`, w.N1); err != nil {
		t.Fatalf("soft-deleting the namespace's projects: %v", err)
	}
	namespaces := NewNamespaceRepository(db)
	if err := namespaces.DetachDeletedProjects(ctx, w.N1); err != nil {
		t.Fatalf("DetachDeletedProjects: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM namespace_members WHERE namespace_id = $1`, w.N1); err != nil {
		t.Fatalf("removing members: %v", err)
	}
	if err := namespaces.Delete(ctx, w.N1); err != nil {
		t.Fatalf("Delete of a namespace holding a pull request: %v", err)
	}

	for _, table := range []string{"pull_requests", "pull_request_comments", "pull_request_events", "pull_request_work_items"} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil {
			t.Fatalf("counting %s: %v", table, err)
		}
		if n != 0 {
			t.Errorf("%s rows after the delete = %d; want 0", table, n)
		}
	}
}

// RecordMergeBase fills a missing merge base of an open pull request that still
// holds the head it was read at, and nothing else.
func TestDB_PullRequest_RecordMergeBaseFillsOnlyAMissingOne(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()
	pr := createPR(t, ctx, db, r, w, w.R1)
	if _, err := db.Exec(`UPDATE pull_requests SET head_commit = 'aaa', opened_commit = 'aaa', merge_base = NULL WHERE id = $1`, pr.ID); err != nil {
		t.Fatalf("seeding a head with no merge base: %v", err)
	}
	events := func() int {
		evs, err := r.Events(ctx, pr.ID)
		if err != nil {
			t.Fatalf("Events: %v", err)
		}
		return len(evs)
	}
	before := events()

	if ok, err := r.RecordMergeBase(ctx, pr.ID, "zzz", "mmm"); err != nil || ok {
		t.Errorf("RecordMergeBase with a stale head = %v, %v; want false", ok, err)
	}
	if ok, err := r.RecordMergeBase(ctx, pr.ID, "aaa", "mmm"); err != nil || !ok {
		t.Fatalf("RecordMergeBase = %v, %v; want true", ok, err)
	}
	got, _ := r.GetByNumber(ctx, w.R1, pr.Number)
	if got.MergeBase == nil || *got.MergeBase != "mmm" || got.HeadCommit == nil || *got.HeadCommit != "aaa" {
		t.Errorf("after the fill = merge base %v, head %v; want mmm and aaa", got.MergeBase, got.HeadCommit)
	}
	if n := events(); n != before {
		t.Errorf("events = %d, want %d: the fill writes none", n, before)
	}
	// A stored merge base is never overwritten.
	if ok, err := r.RecordMergeBase(ctx, pr.ID, "aaa", "nnn"); err != nil || ok {
		t.Errorf("RecordMergeBase over a stored one = %v, %v; want false", ok, err)
	}

	// A closed pull request is left alone.
	if _, err := db.Exec(`UPDATE pull_requests SET merge_base = NULL WHERE id = $1`, pr.ID); err != nil {
		t.Fatalf("clearing the merge base: %v", err)
	}
	if ok, err := r.SetState(ctx, pr.ID, model.PullRequestOpen, model.PullRequestClosed, &w.User, nil); err != nil || !ok {
		t.Fatalf("closing: %v, %v", ok, err)
	}
	if ok, err := r.RecordMergeBase(ctx, pr.ID, "aaa", "mmm"); err != nil || ok {
		t.Errorf("RecordMergeBase on a closed pull request = %v, %v; want false", ok, err)
	}
}

func TestDB_PullRequest_SetMerged(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()
	const commit = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	merged := func(id uuid.UUID) *model.PullRequestEvent {
		return eventOf(id, model.PullRequestEventMerged, map[string]any{"commit": commit, "base": "main", "already": false})
	}

	// An open one merges, stamping now for a zero merge time.
	pr := createPR(t, ctx, db, r, w, w.R1)
	before := time.Now().UTC().Add(-time.Minute)
	if moved, err := r.SetMerged(ctx, pr.ID, commit, time.Time{}, merged(pr.ID)); err != nil || !moved {
		t.Fatalf("SetMerged = %v, %v; want true", moved, err)
	}
	got, err := r.GetByNumber(ctx, w.R1, pr.Number)
	if err != nil || got.State != model.PullRequestMerged || got.LandedCommit == nil || *got.LandedCommit != commit ||
		got.MergedAt == nil || got.MergedAt.Before(before) || got.ClosedAt != nil {
		t.Fatalf("merged pull request = %+v, %v; want merged with landed_commit and merged_at near now", got, err)
	}
	// A second call moves nothing and records nothing.
	if moved, err := r.SetMerged(ctx, pr.ID, commit, time.Time{}, merged(pr.ID)); err != nil || moved {
		t.Errorf("SetMerged again = %v, %v; want false", moved, err)
	}
	evs, err := r.Events(ctx, pr.ID)
	if err != nil || len(evs) != 2 || evs[1].EventType != model.PullRequestEventMerged || evs[1].Metadata["commit"] != commit {
		t.Errorf("events = %+v, %v; want opened and one merged", evs, err)
	}

	// A closed one merges too, clearing closed_at and closed_by, and keeps the
	// merge time it is given, in UTC.
	closed := createPR(t, ctx, db, r, w, w.R1)
	by := w.User
	if _, err := r.SetState(ctx, closed.ID, model.PullRequestOpen, model.PullRequestClosed, &by, nil); err != nil {
		t.Fatal(err)
	}
	if c, err := r.GetByNumber(ctx, w.R1, closed.Number); err != nil || c.ClosedAt == nil || c.ClosedBy == nil {
		t.Fatalf("closed pull request = %+v, %v; want closed_at and closed_by set", c, err)
	}
	at := time.Date(2026, 12, 1, 9, 30, 0, 0, time.FixedZone("UTC+2", 2*60*60))
	if moved, err := r.SetMerged(ctx, closed.ID, commit, at, merged(closed.ID)); err != nil || !moved {
		t.Fatalf("SetMerged of a closed one = %v, %v; want true", moved, err)
	}
	got, err = r.GetByNumber(ctx, w.R1, closed.Number)
	if err != nil {
		t.Fatalf("reading the merged pull request back: %v", err)
	}
	if got.State != model.PullRequestMerged || got.ClosedAt != nil || got.ClosedBy != nil ||
		got.MergedAt == nil || !got.MergedAt.Equal(at) || got.MergedAt.Location() != time.UTC {
		t.Errorf("merged-from-closed pull request = %+v; want merged at %v (UTC) with closed_at and closed_by cleared", got, at)
	}
	evs, err = r.Events(ctx, closed.ID)
	if err != nil || len(evs) != 2 || evs[1].EventType != model.PullRequestEventMerged {
		t.Errorf("events = %+v, %v; want opened and one merged", evs, err)
	}
}

func TestDB_PullRequest_GitHubOpenedOnce(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()
	const head = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const url = "https://github.com/o/r/pull/7"
	opened := func(id uuid.UUID) *model.PullRequestEvent {
		return eventOf(id, model.PullRequestEventGitHubOpened, map[string]any{"number": 7, "adopted": false})
	}

	pr := createPR(t, ctx, db, r, w, w.R1)
	if err := r.SetGitHubError(ctx, pr.ID, "github_no_credential", "no token", nil, nil); err != nil {
		t.Fatal(err)
	}
	if moved, err := r.SetGitHubOpened(ctx, pr.ID, 7, url, head, opened(pr.ID)); err != nil || !moved {
		t.Fatalf("SetGitHubOpened = %v, %v; want true", moved, err)
	}
	got, err := r.GetByNumber(ctx, w.R1, pr.Number)
	if err != nil {
		t.Fatal(err)
	}
	if got.GitHubNumber == nil || *got.GitHubNumber != 7 || got.GitHubURL == nil || *got.GitHubURL != url ||
		got.GitHubHead == nil || *got.GitHubHead != head {
		t.Errorf("GitHub fields = number %v, url %v, head %v; want 7, %s, %s", got.GitHubNumber, got.GitHubURL, got.GitHubHead, url, head)
	}
	if got.GitHubErrorKey != nil || got.GitHubErrorDetail != "" || got.GitHubErrorHead != nil ||
		got.GitHubAttempts != 0 || got.GitHubNextAttemptAt != nil {
		t.Errorf("error columns = %v, %q, %v, %d, %v; want them cleared", got.GitHubErrorKey, got.GitHubErrorDetail,
			got.GitHubErrorHead, got.GitHubAttempts, got.GitHubNextAttemptAt)
	}
	if got.RepositoryProvider != "generic" {
		t.Errorf("RepositoryProvider = %q; want generic", got.RepositoryProvider)
	}

	// A second call answers false and records nothing.
	if moved, err := r.SetGitHubOpened(ctx, pr.ID, 8, "other", "cccc", opened(pr.ID)); err != nil || moved {
		t.Errorf("SetGitHubOpened again = %v, %v; want false", moved, err)
	}
	if got, _ = r.GetByNumber(ctx, w.R1, pr.Number); got.GitHubNumber == nil || *got.GitHubNumber != 7 {
		t.Errorf("GitHubNumber after a second call = %v; want it kept at 7", got.GitHubNumber)
	}
	evs, err := r.Events(ctx, pr.ID)
	if err != nil || len(evs) != 2 || evs[1].EventType != model.PullRequestEventGitHubOpened || evs[1].Metadata["number"] != float64(7) {
		t.Errorf("events = %+v, %v; want opened and one github_opened", evs, err)
	}

	// The number is unique in a repository, and free in another.
	second := createPR(t, ctx, db, r, w, w.R1)
	if _, err := r.SetGitHubOpened(ctx, second.ID, 7, url, head, opened(second.ID)); !errors.Is(err, model.ErrAlreadyExists) {
		t.Errorf("SetGitHubOpened with a number the repository already holds = %v; want model.ErrAlreadyExists from the unique index", err)
	}
	if got, _ = r.GetByNumber(ctx, w.R1, second.Number); got.GitHubNumber != nil {
		t.Errorf("GitHubNumber after the refused write = %v; want none", got.GitHubNumber)
	}
	if evs, _ = r.Events(ctx, second.ID); len(evs) != 1 {
		t.Errorf("events after the refused write = %+v; want only opened", evs)
	}
	other := createPR(t, ctx, db, r, w, w.R2)
	if moved, err := r.SetGitHubOpened(ctx, other.ID, 7, url, head, nil); err != nil || !moved {
		t.Errorf("SetGitHubOpened of the same number on another repository = %v, %v; want true", moved, err)
	}
}

// A pull request closed in Weaver while the worker created its GitHub pull
// request takes no number: the store answers model.ErrPullRequestNotOpen,
// which is not model.ErrAlreadyExists, and records nothing.
func TestDB_PullRequest_GitHubOpenedRefusesAClosedRow(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()
	const head = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	opened := func(id uuid.UUID, number int) *model.PullRequestEvent {
		return eventOf(id, model.PullRequestEventGitHubOpened, map[string]any{"number": number, "adopted": false})
	}

	pr := createPR(t, ctx, db, r, w, w.R1)
	if moved, err := r.SetState(ctx, pr.ID, model.PullRequestOpen, model.PullRequestClosed, nil, nil); err != nil || !moved {
		t.Fatalf("SetState = %v, %v; want the row closed", moved, err)
	}
	moved, err := r.SetGitHubOpened(ctx, pr.ID, 9, "https://github.com/o/r/pull/9", head, opened(pr.ID, 9))
	if !errors.Is(err, model.ErrPullRequestNotOpen) || errors.Is(err, model.ErrAlreadyExists) || moved {
		t.Errorf("SetGitHubOpened on a closed row = %v, %v; want false and model.ErrPullRequestNotOpen only", moved, err)
	}
	got, err := r.GetByNumber(ctx, w.R1, pr.Number)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.PullRequestClosed || got.GitHubNumber != nil || got.GitHubURL != nil || got.GitHubHead != nil {
		t.Errorf("row = state %s, number %v, url %v, head %v; want closed with nothing stored", got.State, got.GitHubNumber, got.GitHubURL, got.GitHubHead)
	}
	if evs, err := r.Events(ctx, pr.ID); err != nil || len(evs) != 1 {
		t.Errorf("events = %+v, %v; want only opened", evs, err)
	}

	// A number another pull request holds is still model.ErrAlreadyExists on
	// an open row.
	holder := createPR(t, ctx, db, r, w, w.R1)
	if moved, err := r.SetGitHubOpened(ctx, holder.ID, 9, "u", head, opened(holder.ID, 9)); err != nil || !moved {
		t.Fatalf("SetGitHubOpened on an open row = %v, %v; want true", moved, err)
	}
	second := createPR(t, ctx, db, r, w, w.R1)
	if _, err := r.SetGitHubOpened(ctx, second.ID, 9, "u", head, opened(second.ID, 9)); !errors.Is(err, model.ErrAlreadyExists) ||
		errors.Is(err, model.ErrPullRequestNotOpen) {
		t.Errorf("SetGitHubOpened with a held number = %v; want model.ErrAlreadyExists only", err)
	}

	// A closed row that already has a number answers false, as before.
	if moved, err := r.SetState(ctx, holder.ID, model.PullRequestOpen, model.PullRequestClosed, nil, nil); err != nil || !moved {
		t.Fatalf("SetState = %v, %v", moved, err)
	}
	if moved, err := r.SetGitHubOpened(ctx, holder.ID, 10, "u", head, nil); err != nil || moved {
		t.Errorf("SetGitHubOpened on a closed numbered row = %v, %v; want false and no error", moved, err)
	}
}

func TestDB_PullRequest_GitHubError(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()
	pr := createPR(t, ctx, db, r, w, w.R1)
	head := "dddddddddddddddddddddddddddddddddddddddd"
	next := time.Date(2026, 12, 18, 12, 0, 0, 0, time.FixedZone("UTC+2", 2*60*60))

	for attempt := 1; attempt <= 2; attempt++ {
		if err := r.SetGitHubError(ctx, pr.ID, "github_create_failed", "422 no commits", &head, &next); err != nil {
			t.Fatal(err)
		}
		got, err := r.GetByNumber(ctx, w.R1, pr.Number)
		if err != nil {
			t.Fatal(err)
		}
		if got.GitHubErrorKey == nil || *got.GitHubErrorKey != "github_create_failed" || got.GitHubErrorDetail != "422 no commits" ||
			got.GitHubErrorHead == nil || *got.GitHubErrorHead != head ||
			got.GitHubNextAttemptAt == nil || !got.GitHubNextAttemptAt.Equal(next) || got.GitHubNextAttemptAt.Location() != time.UTC ||
			got.GitHubAttempts != attempt {
			t.Fatalf("after attempt %d: %v, %q, %v, %v, %d; want the error, its head and next attempt, and the count",
				attempt, got.GitHubErrorKey, got.GitHubErrorDetail, got.GitHubErrorHead, got.GitHubNextAttemptAt, got.GitHubAttempts)
		}
	}

	if err := r.ClearGitHubError(ctx, pr.ID); err != nil {
		t.Fatal(err)
	}
	got, err := r.GetByNumber(ctx, w.R1, pr.Number)
	if err != nil {
		t.Fatal(err)
	}
	if got.GitHubErrorKey != nil || got.GitHubErrorDetail != "" || got.GitHubErrorHead != nil ||
		got.GitHubNextAttemptAt != nil || got.GitHubAttempts != 0 {
		t.Errorf("after ClearGitHubError: %v, %q, %v, %v, %d; want all cleared", got.GitHubErrorKey, got.GitHubErrorDetail,
			got.GitHubErrorHead, got.GitHubNextAttemptAt, got.GitHubAttempts)
	}

	// A pull request that is not there is ErrNotFound, for either write.
	if err := r.SetGitHubError(ctx, uuid.New(), "k", "d", nil, nil); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("SetGitHubError of a missing pull request = %v; want ErrNotFound", err)
	}
	if err := r.ClearGitHubError(ctx, uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("ClearGitHubError of a missing pull request = %v; want ErrNotFound", err)
	}
}

func TestDB_PullRequest_RecordGitHubState(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()
	pr := createPR(t, ctx, db, r, w, w.R1)
	read := func() *model.PullRequest {
		t.Helper()
		got, err := r.GetByNumber(ctx, w.R1, pr.Number)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	str := func(s string) *string { return &s }
	yes := true

	// A first read, with mergeability.
	updated := time.Date(2026, 12, 18, 10, 0, 0, 0, time.FixedZone("UTC+1", 60*60))
	if err := r.RecordGitHubState(ctx, pr.ID, model.PullRequestGitHubUpdate{
		Head: str("h1"), UpdatedAt: &updated,
		MergeableRead: true, Mergeable: &yes, MergeableState: str("clean"), CheckedBase: str("base1"),
	}); err != nil {
		t.Fatal(err)
	}
	got := read()
	if got.GitHubHead == nil || *got.GitHubHead != "h1" || got.GitHubUpdatedAt == nil || !got.GitHubUpdatedAt.Equal(updated) ||
		got.GitHubUpdatedAt.Location() != time.UTC ||
		got.GitHubMergeable == nil || !*got.GitHubMergeable || got.GitHubMergeableState == nil || *got.GitHubMergeableState != "clean" ||
		got.GitHubCheckedBase == nil || *got.GitHubCheckedBase != "base1" || got.GitHubSyncedAt == nil {
		t.Fatalf("after the first read: %+v", got)
	}
	firstSync := *got.GitHubSyncedAt

	// A read without mergeability keeps the three, the head and updated_at, and stamps the sync.
	if err := r.RecordGitHubState(ctx, pr.ID, model.PullRequestGitHubUpdate{}); err != nil {
		t.Fatal(err)
	}
	got = read()
	if got.GitHubHead == nil || *got.GitHubHead != "h1" || got.GitHubUpdatedAt == nil || !got.GitHubUpdatedAt.Equal(updated) ||
		got.GitHubMergeable == nil || !*got.GitHubMergeable || got.GitHubMergeableState == nil || *got.GitHubMergeableState != "clean" ||
		got.GitHubCheckedBase == nil || *got.GitHubCheckedBase != "base1" {
		t.Errorf("a read without MergeableRead changed the stored values: %+v", got)
	}
	if got.GitHubSyncedAt == nil || got.GitHubSyncedAt.Before(firstSync) {
		t.Errorf("github_synced_at = %v after %v; want it stamped again", got.GitHubSyncedAt, firstSync)
	}

	// A read with mergeability and no values clears the three.
	if err := r.RecordGitHubState(ctx, pr.ID, model.PullRequestGitHubUpdate{Head: str("h2"), MergeableRead: true}); err != nil {
		t.Fatal(err)
	}
	got = read()
	if got.GitHubMergeable != nil || got.GitHubMergeableState != nil || got.GitHubCheckedBase != nil {
		t.Errorf("mergeability = %v, %v, %v; want NULL for a read that GitHub had not computed", got.GitHubMergeable,
			got.GitHubMergeableState, got.GitHubCheckedBase)
	}
	if got.GitHubHead == nil || *got.GitHubHead != "h2" {
		t.Errorf("GitHubHead = %v; want h2", got.GitHubHead)
	}

	if err := r.RecordGitHubState(ctx, uuid.New(), model.PullRequestGitHubUpdate{}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("RecordGitHubState of a missing pull request = %v; want ErrNotFound", err)
	}
}

func TestDB_PullRequest_ListForGitHubSync(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()
	by := w.User
	number := 100
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	// makePR makes a pull request on repo in state with closed_at at closedAt
	// (a closed one only) and a GitHub number when numbered.
	makePR := func(repo uuid.UUID, state string, numbered bool, closedAt time.Time) *model.PullRequest {
		t.Helper()
		pr := createPR(t, ctx, db, r, w, repo)
		if numbered {
			number++
			if _, err := r.SetGitHubOpened(ctx, pr.ID, number, "https://github.com/o/r/pull/1", "h", nil); err != nil {
				t.Fatal(err)
			}
		}
		switch state {
		case model.PullRequestClosed:
			if _, err := r.SetState(ctx, pr.ID, model.PullRequestOpen, model.PullRequestClosed, &by, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`UPDATE pull_requests SET closed_at = $2 WHERE id = $1`, pr.ID, closedAt); err != nil {
				t.Fatal(err)
			}
		case model.PullRequestMerged:
			if _, err := r.SetMerged(ctx, pr.ID, "c", time.Time{}, nil); err != nil {
				t.Fatal(err)
			}
		}
		return pr
	}
	openPlain := makePR(w.R1, model.PullRequestOpen, false, time.Time{})
	openNumbered := makePR(w.R1, model.PullRequestOpen, true, time.Time{})
	closedRecent := makePR(w.R1, model.PullRequestClosed, true, since.Add(time.Hour))
	closedAtFloor := makePR(w.R1, model.PullRequestClosed, true, since)
	makePR(w.R1, model.PullRequestClosed, false, since.Add(time.Hour)) // no number
	makePR(w.R1, model.PullRequestClosed, true, since.Add(-time.Hour)) // older than the floor
	makePR(w.R1, model.PullRequestMerged, true, time.Time{})           // merged
	makePR(w.R2, model.PullRequestOpen, true, time.Time{})             // another repository's

	got, err := r.ListForGitHubSync(ctx, w.R1, since)
	if err != nil {
		t.Fatal(err)
	}
	want := map[uuid.UUID]bool{openPlain.ID: true, openNumbered.ID: true, closedRecent.ID: true, closedAtFloor.ID: true}
	if len(got) != len(want) {
		t.Fatalf("ListForGitHubSync returned %d rows; want %d", len(got), len(want))
	}
	for _, pr := range got {
		if !want[pr.ID] {
			t.Errorf("ListForGitHubSync returned pull request #%d (%s); it should not", pr.Number, pr.State)
		}
		if pr.RepositoryID != w.R1 {
			t.Errorf("ListForGitHubSync returned another repository's pull request #%d", pr.Number)
		}
	}

	none, err := r.ListForGitHubSync(ctx, uuid.New(), since)
	if err != nil || none == nil || len(none) != 0 {
		t.Errorf("ListForGitHubSync of an unknown repository = %v, %v; want an empty slice", none, err)
	}
}
