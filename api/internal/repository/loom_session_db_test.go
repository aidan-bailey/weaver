package repository

// The tests in this file need Postgres: they are TestDB_* tests, which `go test`
// skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs. They run the
// whereabouts writes' COALESCE/CASE logic, the ended-row guard and the new
// columns' scan, which only the real table decides.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// seedWhereaboutsSession seeds a world and an active session on its first item.
func seedWhereaboutsSession(t *testing.T, db *sql.DB) (id, itemID uuid.UUID) {
	t.Helper()
	w := seedLabelWorld(t, db)
	return seedLoomSession(t, db, w.I1), w.I1
}

func loomStrPtr(s string) *string { return &s }
func loomIntPtr(n int) *int       { return &n }

func eqStr(a, b *string) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }
func eqInt(a, b *int) bool    { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

func loomStrText(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return `"` + *p + `"`
}

func loomIntText(p *int) string {
	if p == nil {
		return "<nil>"
	}
	return strconv.Itoa(*p)
}

// wantWhereabouts is what a SetWhereabouts return should hold.
type wantWhereabouts struct {
	head, aheadHead   *string
	ahead             *int
	prNumber          *int
	prURL, pushedHead *string
}

func checkWhereabouts(t *testing.T, step string, got *model.LoomSessionWhereabouts, w wantWhereabouts) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: SetWhereabouts returned nil", step)
	}
	if !eqStr(got.HeadCommit, w.head) || !eqInt(got.Ahead, w.ahead) ||
		!eqStr(got.AheadHead, w.aheadHead) || !eqInt(got.PRNumber, w.prNumber) || !eqStr(got.PRURL, w.prURL) ||
		!eqStr(got.PushedHead, w.pushedHead) {
		t.Errorf("%s: got head=%s ahead=%s aheadHead=%s pr=%s url=%s pushedHead=%s; want head=%s ahead=%s aheadHead=%s pr=%s url=%s pushedHead=%s", step,
			loomStrText(got.HeadCommit), loomIntText(got.Ahead), loomStrText(got.AheadHead), loomIntText(got.PRNumber), loomStrText(got.PRURL), loomStrText(got.PushedHead),
			loomStrText(w.head), loomIntText(w.ahead), loomStrText(w.aheadHead), loomIntText(w.prNumber), loomStrText(w.prURL), loomStrText(w.pushedHead))
	}
}

func TestDB_LoomSessionSetWhereabouts_KeepsWhatAReadLacks(t *testing.T) {
	db := dbtest.Migrated(t)
	id, _ := seedWhereaboutsSession(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	set := func(step string, b model.LoomWhereaboutsRead) *model.LoomSessionWhereabouts {
		t.Helper()
		got, err := r.SetWhereabouts(ctx, id, b, at)
		if err != nil {
			t.Fatalf("%s: SetWhereabouts: %v", step, err)
		}
		return got
	}

	full := wantWhereabouts{head: loomStrPtr("h1"), ahead: loomIntPtr(2), aheadHead: loomStrPtr("h1"),
		prNumber: loomIntPtr(12), prURL: loomStrPtr("https://gh/pr/12")}
	got := set("full read", model.LoomWhereaboutsRead{Head: "h1", Ahead: loomIntPtr(2),
		PR: &model.LoomPullRequest{Number: 12, URL: "https://gh/pr/12"}})
	checkWhereabouts(t, "full read", got, full)

	got = set("empty read", model.LoomWhereaboutsRead{})
	checkWhereabouts(t, "empty read", got, full)

	got = set("new head only", model.LoomWhereaboutsRead{Head: "h2"})
	checkWhereabouts(t, "new head only", got, wantWhereabouts{head: loomStrPtr("h2"), ahead: loomIntPtr(2), aheadHead: loomStrPtr("h1"),
		prNumber: loomIntPtr(12), prURL: loomStrPtr("https://gh/pr/12")})
	if got.UsableAhead() != nil {
		t.Errorf("new head only: UsableAhead = %d, want nil (counted at h1, head is h2)", *got.UsableAhead())
	}

	got = set("new head and count", model.LoomWhereaboutsRead{Head: "h2", Ahead: loomIntPtr(0)})
	checkWhereabouts(t, "new head and count", got, wantWhereabouts{head: loomStrPtr("h2"), ahead: loomIntPtr(0), aheadHead: loomStrPtr("h2"),
		prNumber: loomIntPtr(12), prURL: loomStrPtr("https://gh/pr/12")})
	if u := got.UsableAhead(); u == nil || *u != 0 {
		t.Errorf("new head and count: UsableAhead = %v, want 0", u)
	}

	got = set("count without a head", model.LoomWhereaboutsRead{Ahead: loomIntPtr(5)})
	checkWhereabouts(t, "count without a head", got, wantWhereabouts{head: loomStrPtr("h2"), ahead: loomIntPtr(5), aheadHead: nil,
		prNumber: loomIntPtr(12), prURL: loomStrPtr("https://gh/pr/12")})
	if got.UsableAhead() != nil {
		t.Errorf("count without a head: UsableAhead = %d, want nil", *got.UsableAhead())
	}

	got = set("PR without a URL", model.LoomWhereaboutsRead{PR: &model.LoomPullRequest{Number: 13}})
	checkWhereabouts(t, "PR without a URL", got, wantWhereabouts{head: loomStrPtr("h2"), ahead: loomIntPtr(5), aheadHead: nil,
		prNumber: loomIntPtr(13), prURL: nil})
}

func TestDB_LoomSessionSetWhereabouts_PushedHead(t *testing.T) {
	db := dbtest.Migrated(t)
	id, itemID := seedWhereaboutsSession(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	T := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	if err := r.SetPushed(ctx, id, T); err != nil {
		t.Fatalf("SetPushed: %v", err)
	}
	read := func(head string, at time.Time) *model.LoomSessionWhereabouts {
		t.Helper()
		got, err := r.SetWhereabouts(ctx, id, model.LoomWhereaboutsRead{Head: head}, at)
		if err != nil {
			t.Fatalf("SetWhereabouts(%q, %v): %v", head, at, err)
		}
		if got == nil {
			t.Fatalf("SetWhereabouts(%q, %v) returned nil", head, at)
		}
		return got
	}
	wantPushed := func(step string, got *model.LoomSessionWhereabouts, want *string) {
		t.Helper()
		if !eqStr(got.PushedHead, want) {
			t.Errorf("%s: PushedHead = %s, want %s", step, loomStrText(got.PushedHead), loomStrText(want))
		}
	}

	wantPushed("a read 3s after the push (inside the settle window)", read("hA", T.Add(3*time.Second)), nil)
	wantPushed("a read 4s after the push with no head", read("", T.Add(4*time.Second)), nil)
	wantPushed("a read 4s after the push", read("hB", T.Add(4*time.Second)), loomStrPtr("hB"))
	wantPushed("a later read", read("hC", T.Add(10*time.Second)), loomStrPtr("hB"))

	if err := r.SetPushed(ctx, id, T.Add(20*time.Second)); err != nil {
		t.Fatalf("second SetPushed: %v", err)
	}
	s, err := r.GetForItem(ctx, id, itemID)
	if err != nil || s == nil {
		t.Fatalf("GetForItem: %v, %v", s, err)
	}
	if s.PushedAt == nil || !s.PushedAt.Equal(T.Add(20*time.Second)) || s.PushedAt.Location() != time.UTC {
		t.Errorf("PushedAt = %v, want %v in UTC", s.PushedAt, T.Add(20*time.Second))
	}
	wantPushed("after a second push", &s.LoomSessionWhereabouts, nil)

	wantPushed("a read after the second push", read("hC", T.Add(25*time.Second)), loomStrPtr("hC"))
}

func eqTime(a, b *time.Time) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && a.Equal(*b) && a.Location() == time.UTC)
}

// wantLoomPush is what the four loom_push_* columns should hold.
type wantLoomPush struct {
	head, err   *string
	at, errorAt *time.Time
}

func checkLoomPush(t *testing.T, step string, got *model.LoomSessionWhereabouts, w wantLoomPush) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: no whereabouts", step)
	}
	if !eqStr(got.LoomPushHead, w.head) || !eqTime(got.LoomPushAt, w.at) ||
		!eqStr(got.LoomPushError, w.err) || !eqTime(got.LoomPushErrorAt, w.errorAt) {
		t.Errorf("%s: got head=%s at=%v error=%s error_at=%v; want head=%s at=%v error=%s error_at=%v (times in UTC)", step,
			loomStrText(got.LoomPushHead), got.LoomPushAt, loomStrText(got.LoomPushError), got.LoomPushErrorAt,
			loomStrText(w.head), w.at, loomStrText(w.err), w.errorAt)
	}
}

// Loom's push block: a head replaces the stored one with its time, an error replaces the stored
// one with its time, a head with no error clears a stored error, and anything else (no block, or
// the empty block of a restarted daemon) keeps what is stored.
func TestDB_LoomSessionSetWhereabouts_LoomPush(t *testing.T) {
	db := dbtest.Migrated(t)
	id, itemID := seedWhereaboutsSession(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	at := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	// t2 is in another zone, to check it is stored and read back in UTC.
	t1, t2, t3 := at.Add(-time.Hour), at.Add(-30*time.Minute).In(time.FixedZone("+02", 2*3600)), at.Add(-10*time.Minute)

	steps := []struct {
		name string
		push *model.LoomPushRead
		want wantLoomPush
	}{
		{"a pushed head", &model.LoomPushRead{Head: "p1", At: &t1}, wantLoomPush{head: loomStrPtr("p1"), at: &t1}},
		{"no block", nil, wantLoomPush{head: loomStrPtr("p1"), at: &t1}},
		{"a restarted daemon's empty block", &model.LoomPushRead{}, wantLoomPush{head: loomStrPtr("p1"), at: &t1}},
		{"a failure after the push", &model.LoomPushRead{Head: "p1", At: &t1, Error: "rejected", ErrorAt: &t2},
			wantLoomPush{head: loomStrPtr("p1"), at: &t1, err: loomStrPtr("rejected"), errorAt: &t2}},
		{"a failure without a head", &model.LoomPushRead{Error: "still rejected", ErrorAt: &t3},
			wantLoomPush{head: loomStrPtr("p1"), at: &t1, err: loomStrPtr("still rejected"), errorAt: &t3}},
		{"a new push clears the failure", &model.LoomPushRead{Head: "p2", At: &t3}, wantLoomPush{head: loomStrPtr("p2"), at: &t3}},
		{"a head with an unreadable time", &model.LoomPushRead{Head: "p3"}, wantLoomPush{head: loomStrPtr("p3")}},
	}
	for _, s := range steps {
		got, err := r.SetWhereabouts(ctx, id, model.LoomWhereaboutsRead{Push: s.push}, at)
		if err != nil {
			t.Fatalf("%s: SetWhereabouts: %v", s.name, err)
		}
		checkLoomPush(t, s.name, got, s.want)
	}

	row, err := r.GetForItem(ctx, id, itemID)
	if err != nil || row == nil {
		t.Fatalf("GetForItem: %v, %v", row, err)
	}
	checkLoomPush(t, "the row read back", &row.LoomSessionWhereabouts, wantLoomPush{head: loomStrPtr("p3")})
}

func TestDB_LoomSessionWhereabouts_EndedRowUnchanged(t *testing.T) {
	db := dbtest.Migrated(t)
	id, itemID := seedWhereaboutsSession(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	pushAt := at.Add(-time.Minute)
	if _, err := r.SetWhereabouts(ctx, id, model.LoomWhereaboutsRead{Head: "h1", Ahead: loomIntPtr(2),
		PR: &model.LoomPullRequest{Number: 12, URL: "https://gh/pr/12"}, Push: &model.LoomPushRead{Head: "p1", At: &pushAt}}, at); err != nil {
		t.Fatalf("seeding SetWhereabouts: %v", err)
	}
	if _, err := db.Exec(`UPDATE loom_sessions SET ended_at = now() WHERE id = $1`, id); err != nil {
		t.Fatalf("ending the session: %v", err)
	}

	got, err := r.SetWhereabouts(ctx, id, model.LoomWhereaboutsRead{Head: "h9", Ahead: loomIntPtr(9),
		PR: &model.LoomPullRequest{Number: 99, URL: "https://gh/pr/99"}, Push: &model.LoomPushRead{Head: "p9", Error: "x", ErrorAt: &at}}, at.Add(time.Minute))
	if err != nil || got != nil {
		t.Errorf("SetWhereabouts on an ended row = %+v, %v; want nil, nil", got, err)
	}
	if err := r.SetLanded(ctx, id, "main", "h9", at); err != nil {
		t.Errorf("SetLanded on an ended row: %v", err)
	}
	if err := r.SetPushed(ctx, id, at); err != nil {
		t.Errorf("SetPushed on an ended row: %v", err)
	}

	s, err := r.GetForItem(ctx, id, itemID)
	if err != nil || s == nil {
		t.Fatalf("GetForItem: %v, %v", s, err)
	}
	checkWhereabouts(t, "ended row", &s.LoomSessionWhereabouts, wantWhereabouts{head: loomStrPtr("h1"), ahead: loomIntPtr(2),
		aheadHead: loomStrPtr("h1"), prNumber: loomIntPtr(12), prURL: loomStrPtr("https://gh/pr/12")})
	checkLoomPush(t, "ended row", &s.LoomSessionWhereabouts, wantLoomPush{head: loomStrPtr("p1"), at: &pushAt})
	if s.LandedAt != nil || s.PushedAt != nil || s.LandedBase != nil || s.LandedHead != nil {
		t.Errorf("ended row landed/pushed = %v %v %v %v, want all nil", s.LandedBase, s.LandedHead, s.LandedAt, s.PushedAt)
	}
}

func TestDB_LoomSessionSetLanded_ReplacesAndScans(t *testing.T) {
	db := dbtest.Migrated(t)
	id, itemID := seedWhereaboutsSession(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	T := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	if err := r.SetLanded(ctx, id, "main", "h1", T); err != nil {
		t.Fatalf("SetLanded: %v", err)
	}
	if err := r.SetLanded(ctx, id, "main", "h2", T.Add(time.Minute)); err != nil {
		t.Fatalf("second SetLanded: %v", err)
	}
	s, err := r.GetForItem(ctx, id, itemID)
	if err != nil || s == nil {
		t.Fatalf("GetForItem: %v, %v", s, err)
	}
	if !eqStr(s.LandedBase, loomStrPtr("main")) || !eqStr(s.LandedHead, loomStrPtr("h2")) {
		t.Errorf("Landed = %s %s, want main h2", loomStrText(s.LandedBase), loomStrText(s.LandedHead))
	}
	if s.LandedAt == nil || !s.LandedAt.Equal(T.Add(time.Minute)) || s.LandedAt.Location() != time.UTC {
		t.Errorf("LandedAt = %v, want %v in UTC", s.LandedAt, T.Add(time.Minute))
	}
}

// GetByID reads any session by its ID, and ListBranchedForItem lists the item's
// sessions that have both a (non-empty) branch and a repository, newest first.
func TestDB_LoomSession_GetByIDAndListBranchedForItem(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()

	seed := func(item uuid.UUID, branch *string, repo *uuid.UUID, created string) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := db.QueryRow(`INSERT INTO loom_sessions (id, work_item_id, loom_workspace, title, status, branch, source_repository_id, ended_at, created_at)
			VALUES (gen_random_uuid(), $1, 'ws', 't', 'ended', $2, $3, now(), $4::timestamptz) RETURNING id`,
			item, branch, repo, created).Scan(&id); err != nil {
			t.Fatalf("seeding loom session: %v", err)
		}
		return id
	}
	branch := "weaver/feature"
	oldest := seed(w.I1, &branch, &w.R1, "2026-01-01T00:00:00Z")
	newest := seed(w.I1, &branch, &w.R1, "2026-03-01T00:00:00Z")
	seed(w.I1, nil, &w.R1, "2026-02-01T00:00:00Z") // no branch
	empty := ""
	seed(w.I1, &empty, &w.R1, "2026-02-01T12:00:00Z") // an empty branch, which Open refuses
	seed(w.I1, &branch, nil, "2026-02-02T00:00:00Z")  // no repository
	seed(w.I2, &branch, &w.R1, "2026-02-03T00:00:00Z")

	got, err := r.ListBranchedForItem(ctx, w.I1)
	if err != nil {
		t.Fatalf("ListBranchedForItem: %v", err)
	}
	if len(got) != 2 || got[0].ID != newest || got[1].ID != oldest {
		t.Fatalf("ListBranchedForItem = %d sessions, want the item's two branched ones, newest first", len(got))
	}
	if got[0].Branch == nil || *got[0].Branch != branch || got[0].SourceRepositoryID == nil || *got[0].SourceRepositoryID != w.R1 {
		t.Errorf("branch/repository = %v / %v", got[0].Branch, got[0].SourceRepositoryID)
	}

	one, err := r.GetByID(ctx, oldest)
	if err != nil || one.ID != oldest || one.WorkItemID != w.I1 {
		t.Errorf("GetByID = %+v, %v", one, err)
	}
	if _, err := r.GetByID(ctx, uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("GetByID of an unknown ID: err = %v, want ErrNotFound", err)
	}
}

// A session inserted with an agent reads back with it from every read that
// scans the session's columns, and one with none reads back nil. Agent, which no
// query fills, stays nil.
func TestDB_LoomSession_AgentRoundTrip(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()

	var agentID uuid.UUID
	if err := db.QueryRow(`SELECT id FROM assistant_agents WHERE key = 'assistant'`).Scan(&agentID); err != nil {
		t.Fatal(err)
	}
	with := &model.LoomSession{ID: uuid.New(), WorkItemID: w.I1, LoomWorkspace: "ws", Title: "t", Status: model.LoomSessionStarting, AgentID: &agentID}
	if err := r.Create(ctx, with); err != nil {
		t.Fatalf("Create with an agent: %v", err)
	}
	without := &model.LoomSession{ID: uuid.New(), WorkItemID: w.I2, LoomWorkspace: "ws", Title: "t", Status: model.LoomSessionStarting}
	if err := r.Create(ctx, without); err != nil {
		t.Fatalf("Create without an agent: %v", err)
	}

	got, err := r.GetByID(ctx, with.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentID == nil || *got.AgentID != agentID || got.Agent != nil {
		t.Errorf("GetByID: AgentID = %v, Agent = %v; want %s and nil", got.AgentID, got.Agent, agentID)
	}
	got, err = r.GetByID(ctx, without.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentID != nil {
		t.Errorf("a session with no agent read back AgentID %v, want nil", got.AgentID)
	}

	// A read that appends joined columns after the session's still scans.
	active, err := r.ActiveForProject(ctx, w.P1)
	if err != nil {
		t.Fatalf("ActiveForProject: %v", err)
	}
	var found bool
	for _, s := range active {
		if s.ID == with.ID {
			found = true
			if s.AgentID == nil || *s.AgentID != agentID {
				t.Errorf("ActiveForProject: AgentID = %v, want %s", s.AgentID, agentID)
			}
		}
	}
	if !found {
		t.Errorf("ActiveForProject did not return the session: %d sessions", len(active))
	}
}

// UpdateState stores loom's since as the text loom wrote, and an empty since (loom sent none)
// as NULL, so a read returns nil.
func TestDB_LoomSession_UpdateState_StoresStatusSince(t *testing.T) {
	db := dbtest.Migrated(t)
	id, _ := seedWhereaboutsSession(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	at := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

	read := func(step string) *string {
		t.Helper()
		s, err := r.GetByID(ctx, id)
		if err != nil {
			t.Fatalf("%s: GetByID: %v", step, err)
		}
		return s.StatusSince
	}
	if got := read("fresh row"); got != nil {
		t.Errorf("a row never synced has StatusSince %s, want nil", loomStrText(got))
	}
	if err := r.UpdateState(ctx, id, model.LoomSessionState{Status: "Prompting", Since: "2026-12-16T08:00:00Z"}, at); err != nil {
		t.Fatalf("UpdateState with a since: %v", err)
	}
	if got := read("with a since"); !eqStr(got, loomStrPtr("2026-12-16T08:00:00Z")) {
		t.Errorf("StatusSince = %s, want 2026-12-16T08:00:00Z", loomStrText(got))
	}
	if err := r.UpdateState(ctx, id, model.LoomSessionState{Status: "Running"}, at); err != nil {
		t.Fatalf("UpdateState without a since: %v", err)
	}
	if got := read("without a since"); got != nil {
		t.Errorf("StatusSince = %s after a read with no since, want nil", loomStrText(got))
	}
}

// A live read's usage can reach the store after the close machine stored a
// newer block; the older block must not replace it. A block with no usable at
// stores unconditionally, and so does one over an empty or unreadable stored at.
func TestDB_LoomSession_SetUsage_KeepsTheNewerBlock(t *testing.T) {
	db := dbtest.Migrated(t)
	id, itemID := seedWhereaboutsSession(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	t1, t2, t3 := "2026-12-14T10:00:00Z", "2026-12-14T10:05:00Z", "2026-12-14T10:10:00+00:00"

	usd := func(step string) float64 {
		t.Helper()
		s, err := r.GetForItem(ctx, id, itemID)
		if err != nil || s == nil || s.Usage == nil {
			t.Fatalf("%s: GetForItem: %v, %v", step, s, err)
		}
		return s.Usage.USD
	}
	set := func(step string, usd float64, at string) {
		t.Helper()
		if err := r.SetUsage(ctx, id, &model.LoomSessionUsage{USD: usd, At: at}); err != nil {
			t.Fatalf("%s: SetUsage: %v", step, err)
		}
	}
	// A row with no usage takes the first block, whatever its at.
	set("first", 2, t2)
	if got := usd("first"); got != 2 {
		t.Fatalf("first: usd = %v, want 2", got)
	}
	// An older block leaves the newer one.
	set("older", 1, t1)
	if got := usd("older"); got != 2 {
		t.Errorf("older block replaced the newer: usd = %v, want 2", got)
	}
	// The same instant and a later one replace it.
	set("same", 2.5, t2)
	if got := usd("same"); got != 2.5 {
		t.Errorf("same instant: usd = %v, want 2.5", got)
	}
	set("newer", 3, t3)
	if got := usd("newer"); got != 3 {
		t.Errorf("newer block: usd = %v, want 3", got)
	}
	// A block with an empty or unparseable at stores whatever is there.
	set("empty at", 4, "")
	if got := usd("empty at"); got != 4 {
		t.Errorf("empty at: usd = %v, want 4", got)
	}
	// A stored block with an empty at is replaced by any block.
	set("over an empty at", 5, t1)
	if got := usd("over an empty at"); got != 5 {
		t.Errorf("over an empty at: usd = %v, want 5", got)
	}
	set("unparseable at", 6, "yesterday")
	if got := usd("unparseable at"); got != 6 {
		t.Errorf("unparseable at: usd = %v, want 6", got)
	}
	// A stored at that is not a time is replaced rather than failing the write.
	set("over an unparseable at", 7, t1)
	if got := usd("over an unparseable at"); got != 7 {
		t.Errorf("over an unparseable at: usd = %v, want 7", got)
	}
	// So is one that looks like a time and is not one.
	set("impossible at", 8, "2026-13-45T00:00:00Z")
	set("over an impossible at", 9, t1)
	if got := usd("over an impossible at"); got != 9 {
		t.Errorf("over an impossible at: usd = %v, want 9", got)
	}
}

// An at Postgres cannot cast never fails a write. A stored one (a row written
// before every at was stored in UTC) is replaced by the next block, and an
// incoming offset past Postgres' 15:59 stores as the same instant in UTC, so
// the write after it compares with it.
func TestDB_LoomSession_SetUsage_AnAtPostgresCannotCastNeverFailsAWrite(t *testing.T) {
	db := dbtest.Migrated(t)
	id, itemID := seedWhereaboutsSession(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	t1 := "2026-12-14T10:00:00Z"

	read := func(step string) *model.LoomSessionUsage {
		t.Helper()
		s, err := r.GetForItem(ctx, id, itemID)
		if err != nil || s == nil || s.Usage == nil {
			t.Fatalf("%s: GetForItem: %v, %v", step, s, err)
		}
		return s.Usage
	}
	set := func(step string, usd float64, at string) {
		t.Helper()
		if err := r.SetUsage(ctx, id, &model.LoomSessionUsage{USD: usd, At: at}); err != nil {
			t.Fatalf("%s: SetUsage: %v", step, err)
		}
	}
	// runSQL stores a block with this at as an older build could have.
	runSQL := func(at string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, `UPDATE loom_sessions SET usage = jsonb_build_object('usd', 0, 'at', $2::text) WHERE id = $1`, id, at); err != nil {
			t.Fatalf("storing at %q: %v", at, err)
		}
	}
	for i, stored := range []string{"2026-02-30T00:00:00Z", "2026-02-29T00:00:00Z", "0000-01-01T00:00:00Z", "2026-12-14T10:00:00+20:00"} {
		runSQL(stored)
		usd := float64(i + 1)
		set("over "+stored, usd, t1)
		if got := read("over " + stored); got.USD != usd || got.At != t1 {
			t.Errorf("over a stored %s: usage = %+v, want usd %v at %s", stored, got, usd, t1)
		}
	}

	// 2026-12-15T10:00+20:00 is 2026-12-14T14:00Z, after t1.
	set("an offset past 15:59", 10, "2026-12-15T10:00:00+20:00")
	if got := read("an offset past 15:59"); got.USD != 10 || got.At != "2026-12-14T14:00:00Z" {
		t.Errorf("an offset past 15:59: usage = %+v, want usd 10 at 2026-12-14T14:00:00Z", got)
	}
	set("older than it", 11, "2026-12-14T13:00:00Z")
	if got := read("older than it"); got.USD != 10 {
		t.Errorf("an older block replaced it: usd = %v, want 10", got.USD)
	}
	set("newer than it", 12, "2026-12-14T15:00:00Z")
	if got := read("newer than it"); got.USD != 12 {
		t.Errorf("newer than it: usd = %v, want 12", got.USD)
	}
	set("year 0", 13, "0000-01-01T00:00:00Z")
	if got := read("year 0"); got.USD != 13 || got.At != "" {
		t.Errorf("year 0: usage = %+v, want usd 13 and no at", got)
	}
}

// UpdateState stores loom's label as loom wrote it, and an empty label (loom sent none) as
// NULL, so a read returns nil and nothing stale outlives a loom that stops sending one.
func TestDB_LoomSession_UpdateState_StoresStatusLabel(t *testing.T) {
	db := dbtest.Migrated(t)
	id, _ := seedWhereaboutsSession(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)

	read := func(step string) *string {
		t.Helper()
		s, err := r.GetByID(ctx, id)
		if err != nil {
			t.Fatalf("%s: GetByID: %v", step, err)
		}
		return s.StatusLabel
	}
	if got := read("fresh row"); got != nil {
		t.Errorf("a row never synced has StatusLabel %s, want nil", loomStrText(got))
	}
	if err := r.UpdateState(ctx, id, model.LoomSessionState{Status: "Ready", Group: "needs_you", Label: "Asks you"}, at); err != nil {
		t.Fatalf("UpdateState with a label: %v", err)
	}
	if got := read("with a label"); !eqStr(got, loomStrPtr("Asks you")) {
		t.Errorf("StatusLabel = %s, want Asks you", loomStrText(got))
	}
	if err := r.UpdateState(ctx, id, model.LoomSessionState{Status: "Running"}, at); err != nil {
		t.Fatalf("UpdateState without a label: %v", err)
	}
	if got := read("without a label"); got != nil {
		t.Errorf("StatusLabel = %s after a read with no label, want nil", loomStrText(got))
	}
}

// RequestClose writes the wrap-up skip with the close itself: one read right
// after it shows the close started at wrapping_up with the flag as asked, and a
// later request without the flag clears it.
func TestDB_LoomSession_RequestClose_WritesTheSkipInOneWrite(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	id, by := seedLoomSession(t, db, w.I1), w.User
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)

	read := func(step string) (closeStep string, skip bool) {
		t.Helper()
		var cs sql.NullString
		if err := db.QueryRow(`SELECT close_step, close_skip_wrap_up FROM loom_sessions WHERE id = $1`, id).Scan(&cs, &skip); err != nil {
			t.Fatalf("%s: reading the row: %v", step, err)
		}
		return cs.String, skip
	}
	if err := r.RequestClose(ctx, id, by, at, nil, true); err != nil {
		t.Fatalf("RequestClose with the skip: %v", err)
	}
	if step, skip := read("with the skip"); step != model.LoomCloseStepWrappingUp || !skip {
		t.Errorf("after RequestClose(skip): close_step = %q, close_skip_wrap_up = %v; want wrapping_up, true", step, skip)
	}
	if err := r.RequestClose(ctx, id, by, at, nil, false); err != nil {
		t.Fatalf("RequestClose without the skip: %v", err)
	}
	if step, skip := read("without the skip"); step != model.LoomCloseStepWrappingUp || skip {
		t.Errorf("after RequestClose(no skip): close_step = %q, close_skip_wrap_up = %v; want wrapping_up, false", step, skip)
	}
}

// The needs-you list leaves a closing session out, but for the one close that waits on a person:
// at wrapping_up, not skipped, its wrap-up sent at or after the close was requested, and loom's
// status Prompting. Each of the other four closing rows differs from it in exactly one fact.
func TestDB_LoomSession_NeedsYou_TakesACloseWaitingOnAQuestion(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	if _, err := db.Exec(`INSERT INTO project_members (project_id, user_id, role) VALUES ($1, $2, 'member')`, w.P1, w.User); err != nil {
		t.Fatalf("seeding the membership: %v", err)
	}

	// One session per item, on its own item in P1, assigned to the user. The close columns are
	// written as the close machine leaves them: requested at 09:00, the wrap-up sent after it.
	n := 100
	seed := func(name, group, verdict, status string, closing bool, step string, skip bool, sentAt string) uuid.UUID {
		t.Helper()
		n++
		var item uuid.UUID
		if err := db.QueryRow(`INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id, assignee_id)
			VALUES ($1, $2, $3, 'task', $4, $5, $5) RETURNING id`, w.P1, n, fmt.Sprintf("SEED-%d", n), name, w.User).Scan(&item); err != nil {
			t.Fatalf("seeding item %s: %v", name, err)
		}
		id := seedLoomSession(t, db, item)
		if _, err := db.Exec(`UPDATE loom_sessions SET status = $2, session_group = NULLIF($3, ''), verdict = NULLIF($4, ''),
			close_requested_at = CASE WHEN $5 THEN TIMESTAMPTZ '2026-12-17 09:00:00+00' END,
			close_step = NULLIF($6, ''), close_skip_wrap_up = $7, close_wrap_up_sent_at = NULLIF($8, '')::timestamptz
			WHERE id = $1`, id, status, group, verdict, closing, step, skip, sentAt); err != nil {
			t.Fatalf("seeding session %s: %v", name, err)
		}
		return id
	}
	const sentAfter = "2026-12-17 09:01:00+00"
	waiting := seed("closing, waiting on a question", "needs_you", "", "Prompting", true, "wrapping_up", false, sentAfter)
	seed("closing, skipped", "needs_you", "", "Prompting", true, "wrapping_up", true, sentAfter)
	seed("closing, wrap-up not sent", "needs_you", "", "Prompting", true, "wrapping_up", false, "")
	seed("closing, wrap-up sent by an earlier close", "needs_you", "", "Prompting", true, "wrapping_up", false, "2026-12-17 08:00:00+00")
	seed("closing, loom running", "working", "", "Running", true, "wrapping_up", false, sentAfter)
	seed("closing, past the wrap-up", "needs_you", "", "Prompting", true, "pausing", false, sentAfter)
	seed("closing, done", "your_turn", "done", "Ready", true, "wrapping_up", false, sentAfter)
	plain := seed("not closing, needs you", "needs_you", "", "Prompting", false, "", false, "")
	finished := seed("not closing, done", "your_turn", "done", "Ready", false, "", false, "")
	seed("not closing, running", "working", "", "Running", false, "", false, "")

	got, err := r.NeedsYouForUser(ctx, w.User)
	if err != nil {
		t.Fatalf("NeedsYouForUser: %v", err)
	}
	var ids []uuid.UUID
	for _, s := range got {
		ids = append(ids, s.ID)
	}
	// The needs-you rows (the closing one and the plain one, newest first) come before the done one.
	if want := []uuid.UUID{plain, waiting, finished}; len(ids) != len(want) || ids[0] != want[0] || ids[1] != want[1] || ids[2] != want[2] {
		t.Fatalf("NeedsYouForUser = %v, want [plain %v, closing %v, finished %v]", ids, plain, waiting, finished)
	}
	if got[1].CloseRequestedAt == nil || got[1].CloseStep == nil || *got[1].CloseStep != model.LoomCloseStepWrappingUp {
		t.Errorf("the closing row lost its close columns: requested %v, step %v", got[1].CloseRequestedAt, got[1].CloseStep)
	}
}
