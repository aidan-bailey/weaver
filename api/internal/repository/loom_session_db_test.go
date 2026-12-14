package repository

// The tests in this file need Postgres: they are TestDB_* tests, which `go test`
// skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs. They run the
// whereabouts writes' COALESCE/CASE logic, the ended-row guard and the new
// columns' scan, which only the real table decides.

import (
	"context"
	"database/sql"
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

func strp(s string) *string { return &s }
func intp(n int) *int       { return &n }

func eqStr(a, b *string) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }
func eqInt(a, b *int) bool    { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

func str(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return `"` + *p + `"`
}

func num(p *int) string {
	if p == nil {
		return "<nil>"
	}
	return strconv.Itoa(*p)
}

// wantBranch is what a SetBranch return should hold.
type wantBranch struct {
	branch, head, aheadHead *string
	ahead                   *int
	prNumber                *int
	prURL, pushedHead       *string
}

func checkBranch(t *testing.T, step string, got *model.LoomSessionBranch, w wantBranch) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: SetBranch returned nil", step)
	}
	if !eqStr(got.Branch, w.branch) || !eqStr(got.HeadCommit, w.head) || !eqInt(got.Ahead, w.ahead) ||
		!eqStr(got.AheadHead, w.aheadHead) || !eqInt(got.PRNumber, w.prNumber) || !eqStr(got.PRURL, w.prURL) ||
		!eqStr(got.PushedHead, w.pushedHead) {
		t.Errorf("%s: got branch=%s head=%s ahead=%s aheadHead=%s pr=%s url=%s pushedHead=%s; want branch=%s head=%s ahead=%s aheadHead=%s pr=%s url=%s pushedHead=%s", step,
			str(got.Branch), str(got.HeadCommit), num(got.Ahead), str(got.AheadHead), num(got.PRNumber), str(got.PRURL), str(got.PushedHead),
			str(w.branch), str(w.head), num(w.ahead), str(w.aheadHead), num(w.prNumber), str(w.prURL), str(w.pushedHead))
	}
}

func TestDB_LoomSessionSetBranch_KeepsWhatAReadLacks(t *testing.T) {
	db := dbtest.Migrated(t)
	id, _ := seedWhereaboutsSession(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	set := func(step string, b model.LoomBranchRead) *model.LoomSessionBranch {
		t.Helper()
		got, err := r.SetBranch(ctx, id, b, at)
		if err != nil {
			t.Fatalf("%s: SetBranch: %v", step, err)
		}
		return got
	}

	full := wantBranch{branch: strp("agent/1"), head: strp("h1"), ahead: intp(2), aheadHead: strp("h1"),
		prNumber: intp(12), prURL: strp("https://gh/pr/12")}
	got := set("full read", model.LoomBranchRead{Branch: "agent/1", Head: "h1", Ahead: intp(2),
		PR: &model.LoomPullRequest{Number: 12, URL: "https://gh/pr/12"}})
	checkBranch(t, "full read", got, full)

	got = set("empty read", model.LoomBranchRead{})
	checkBranch(t, "empty read", got, full)

	got = set("new head only", model.LoomBranchRead{Head: "h2"})
	checkBranch(t, "new head only", got, wantBranch{branch: strp("agent/1"), head: strp("h2"), ahead: intp(2), aheadHead: strp("h1"),
		prNumber: intp(12), prURL: strp("https://gh/pr/12")})
	if got.UsableAhead() != nil {
		t.Errorf("new head only: UsableAhead = %d, want nil (counted at h1, head is h2)", *got.UsableAhead())
	}

	got = set("new head and count", model.LoomBranchRead{Head: "h2", Ahead: intp(0)})
	checkBranch(t, "new head and count", got, wantBranch{branch: strp("agent/1"), head: strp("h2"), ahead: intp(0), aheadHead: strp("h2"),
		prNumber: intp(12), prURL: strp("https://gh/pr/12")})
	if u := got.UsableAhead(); u == nil || *u != 0 {
		t.Errorf("new head and count: UsableAhead = %v, want 0", u)
	}

	got = set("count without a head", model.LoomBranchRead{Ahead: intp(5)})
	checkBranch(t, "count without a head", got, wantBranch{branch: strp("agent/1"), head: strp("h2"), ahead: intp(5), aheadHead: nil,
		prNumber: intp(12), prURL: strp("https://gh/pr/12")})
	if got.UsableAhead() != nil {
		t.Errorf("count without a head: UsableAhead = %d, want nil", *got.UsableAhead())
	}

	got = set("PR without a URL", model.LoomBranchRead{PR: &model.LoomPullRequest{Number: 13}})
	checkBranch(t, "PR without a URL", got, wantBranch{branch: strp("agent/1"), head: strp("h2"), ahead: intp(5), aheadHead: nil,
		prNumber: intp(13), prURL: nil})
}

func TestDB_LoomSessionSetBranch_PushedHead(t *testing.T) {
	db := dbtest.Migrated(t)
	id, itemID := seedWhereaboutsSession(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	T := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	if err := r.SetPushed(ctx, id, T); err != nil {
		t.Fatalf("SetPushed: %v", err)
	}
	read := func(head string, at time.Time) *model.LoomSessionBranch {
		t.Helper()
		got, err := r.SetBranch(ctx, id, model.LoomBranchRead{Head: head}, at)
		if err != nil {
			t.Fatalf("SetBranch(%q, %v): %v", head, at, err)
		}
		if got == nil {
			t.Fatalf("SetBranch(%q, %v) returned nil", head, at)
		}
		return got
	}
	wantPushed := func(step string, got *model.LoomSessionBranch, want *string) {
		t.Helper()
		if !eqStr(got.PushedHead, want) {
			t.Errorf("%s: PushedHead = %s, want %s", step, str(got.PushedHead), str(want))
		}
	}

	wantPushed("a read 3s after the push (inside the settle window)", read("hA", T.Add(3*time.Second)), nil)
	wantPushed("a read 4s after the push with no head", read("", T.Add(4*time.Second)), nil)
	wantPushed("a read 4s after the push", read("hB", T.Add(4*time.Second)), strp("hB"))
	wantPushed("a later read", read("hC", T.Add(10*time.Second)), strp("hB"))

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
	wantPushed("after a second push", &s.LoomSessionBranch, nil)

	wantPushed("a read after the second push", read("hC", T.Add(25*time.Second)), strp("hC"))
}

func TestDB_LoomSessionWhereabouts_EndedRowUnchanged(t *testing.T) {
	db := dbtest.Migrated(t)
	id, itemID := seedWhereaboutsSession(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	if _, err := r.SetBranch(ctx, id, model.LoomBranchRead{Branch: "agent/1", Head: "h1", Ahead: intp(2),
		PR: &model.LoomPullRequest{Number: 12, URL: "https://gh/pr/12"}}, at); err != nil {
		t.Fatalf("seeding SetBranch: %v", err)
	}
	if _, err := db.Exec(`UPDATE loom_sessions SET ended_at = now() WHERE id = $1`, id); err != nil {
		t.Fatalf("ending the session: %v", err)
	}

	got, err := r.SetBranch(ctx, id, model.LoomBranchRead{Branch: "other", Head: "h9", Ahead: intp(9),
		PR: &model.LoomPullRequest{Number: 99, URL: "https://gh/pr/99"}}, at.Add(time.Minute))
	if err != nil || got != nil {
		t.Errorf("SetBranch on an ended row = %+v, %v; want nil, nil", got, err)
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
	checkBranch(t, "ended row", &s.LoomSessionBranch, wantBranch{branch: strp("agent/1"), head: strp("h1"), ahead: intp(2),
		aheadHead: strp("h1"), prNumber: intp(12), prURL: strp("https://gh/pr/12")})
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
	if !eqStr(s.LandedBase, strp("main")) || !eqStr(s.LandedHead, strp("h2")) {
		t.Errorf("Landed = %s %s, want main h2", str(s.LandedBase), str(s.LandedHead))
	}
	if s.LandedAt == nil || !s.LandedAt.Equal(T.Add(time.Minute)) || s.LandedAt.Location() != time.UTC {
		t.Errorf("LandedAt = %v, want %v in UTC", s.LandedAt, T.Add(time.Minute))
	}
}
