package gitmirror

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func TestDecideFollow(t *testing.T) {
	tests := []struct {
		name        string
		o, u, l     string
		isDefault   bool
		ancestor    *bool // nil: the row must not ask
		want        followOp
		wantCalled  bool
		ancestorErr error
		wantErr     bool
	}{
		{name: "new upstream branch, no local: create", o: "", u: "A", l: "", want: followCreate},
		{name: "deleted in Weaver: leave", o: "A", u: "B", l: "", want: followNone},
		{name: "deleted in Weaver but default: create", o: "A", u: "B", l: "", isDefault: true, want: followCreate},
		{name: "already equal", o: "A", u: "B", l: "B", want: followNone},
		{name: "untouched: move, forced move included", o: "A", u: "B", l: "A", want: followMove},
		{name: "behind: move", o: "A", u: "B", l: "C", ancestor: boolPtr(true), want: followMove, wantCalled: true},
		{name: "ahead or diverged: leave", o: "A", u: "B", l: "C", ancestor: boolPtr(false), want: followNone, wantCalled: true},
		{name: "new upstream name Weaver already has, behind: move", o: "", u: "B", l: "C", ancestor: boolPtr(true), want: followMove, wantCalled: true},
		{name: "deleted upstream, untouched: delete", o: "A", u: "", l: "A", want: followDelete},
		{name: "deleted upstream, has own work: leave", o: "A", u: "", l: "C", want: followNone},
		{name: "deleted upstream and in Weaver: nothing", o: "A", u: "", l: "", want: followNone},
		{name: "upstream unchanged, deleted in Weaver: leave", o: "A", u: "A", l: "", want: followNone},
		{name: "ancestor check fails", o: "A", u: "B", l: "C", ancestorErr: errors.New("boom"), wantErr: true, wantCalled: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			ancestor := func() (bool, error) {
				called = true
				if tt.ancestorErr != nil {
					return false, tt.ancestorErr
				}
				if tt.ancestor == nil {
					t.Error("ancestor called, want it skipped")
					return false, nil
				}
				return *tt.ancestor, nil
			}
			got, err := decideFollow(tt.o, tt.u, tt.l, tt.isDefault, ancestor)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("decideFollow = %v, want %v", got, tt.want)
			}
			if called != tt.wantCalled {
				t.Errorf("ancestor called = %v, want %v", called, tt.wantCalled)
			}
		})
	}
}

func boolPtr(b bool) *bool { return &b }

// refT returns the commit ID of ref in dir, or "" when it does not exist.
func refT(t *testing.T, dir, ref string) string {
	t.Helper()
	for _, line := range strings.Split(gitT(t, dir, "for-each-ref", "--format=%(refname) %(objectname)", ref), "\n") {
		if name, oid, ok := strings.Cut(line, " "); ok && name == ref {
			return oid
		}
	}
	return ""
}

func symrefT(t *testing.T, dir string) string { return gitT(t, dir, "symbolic-ref", "HEAD") }

// syncedT is a mirror of up that has been through Ensure and one Fetch.
func syncedT(t *testing.T, up string) (*Mirror, string) {
	t.Helper()
	dir := mirrorDir(t)
	m := testMirror()
	if err := m.Ensure(context.Background(), dir, fileURL(up)); err != nil {
		t.Fatal(err)
	}
	fetchT(t, m, dir)
	return m, dir
}

func fetchT(t *testing.T, m *Mirror, dir string) {
	t.Helper()
	if err := m.Fetch(context.Background(), dir, ""); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
}

// weaverCloneT clones the mirror: the working copy Weaver's users push from.
func weaverCloneT(t *testing.T, dir string) string {
	t.Helper()
	c := t.TempDir()
	gitT(t, c, "clone", "--quiet", fileURL(dir), ".")
	return c
}

// weaverPushT pushes to the mirror the way a user's git does.
func weaverPushT(t *testing.T, dir, clone string, refspecs ...string) {
	t.Helper()
	gitT(t, clone, append([]string{"push", "--quiet", fileURL(dir)}, refspecs...)...)
}

// weaverCommitT makes a commit on a new branch of the clone, off from, pushes
// it to the mirror and returns its ID.
func weaverCommitT(t *testing.T, dir, clone, branch, from string) string {
	t.Helper()
	gitT(t, clone, "checkout", "--quiet", "-B", branch, from)
	gitT(t, clone, "commit", "--allow-empty", "--quiet", "-m", "weaver on "+branch)
	weaverPushT(t, dir, clone, "--force", branch)
	return gitT(t, clone, "rev-parse", "HEAD")
}

// upCommitT commits on branch in the upstream working repository, leaving
// whichever branch was checked out checked out, and returns the new tip.
func upCommitT(t *testing.T, up, branch, msg string) string {
	t.Helper()
	prev := gitT(t, up, "symbolic-ref", "--short", "HEAD")
	gitT(t, up, "checkout", "--quiet", branch)
	gitT(t, up, "commit", "--allow-empty", "--quiet", "-m", msg)
	tip := gitT(t, up, "rev-parse", "HEAD")
	gitT(t, up, "checkout", "--quiet", prev)
	return tip
}

func wantRef(t *testing.T, dir, ref, want string) {
	t.Helper()
	if got := refT(t, dir, ref); got != want {
		t.Errorf("%s = %q, want %q", ref, got, want)
	}
}

func TestFetch_UntouchedBranchFollowsForcePush(t *testing.T) {
	up := newUpstream(t)
	m, dir := syncedT(t, up)
	gitT(t, up, "checkout", "--quiet", "feature")
	gitT(t, up, "commit", "--amend", "--allow-empty", "--quiet", "-m", "rewritten")
	gitT(t, up, "checkout", "--quiet", "main")
	fetchT(t, m, dir)
	want := gitT(t, up, "rev-parse", "feature")
	wantRef(t, dir, "refs/heads/feature", want)
	wantRef(t, dir, "refs/upstream/heads/feature", want)
}

func TestFetch_BehindBranchFastForwards(t *testing.T) {
	up := newUpstream(t)
	upCommitT(t, up, "feature", "f2")
	upCommitT(t, up, "feature", "f3")
	m, dir := syncedT(t, up)
	clone := weaverCloneT(t, dir)
	weaverPushT(t, dir, clone, "--force", "origin/feature~1:refs/heads/feature")
	wantRef(t, dir, "refs/heads/feature", gitT(t, up, "rev-parse", "feature~1"))
	tip := upCommitT(t, up, "feature", "f4")
	fetchT(t, m, dir)
	wantRef(t, dir, "refs/heads/feature", tip)
}

func TestFetch_AheadBranchIsKept(t *testing.T) {
	up := newUpstream(t)
	m, dir := syncedT(t, up)
	clone := weaverCloneT(t, dir)
	own := weaverCommitT(t, dir, clone, "main", "origin/main")
	fetchT(t, m, dir)
	wantRef(t, dir, "refs/heads/main", own)
	tip := upCommitT(t, up, "main", "m3")
	fetchT(t, m, dir)
	wantRef(t, dir, "refs/heads/main", own)
	wantRef(t, dir, "refs/upstream/heads/main", tip)
}

func TestFetch_UpstreamDeleteRemovesUntouchedBranch(t *testing.T) {
	up := newUpstream(t)
	m, dir := syncedT(t, up)
	gitT(t, up, "branch", "-D", "feature")
	fetchT(t, m, dir)
	wantRef(t, dir, "refs/heads/feature", "")
	wantRef(t, dir, "refs/upstream/heads/feature", "")
}

func TestFetch_UpstreamDeleteKeepsBranchWithOwnWork(t *testing.T) {
	up := newUpstream(t)
	m, dir := syncedT(t, up)
	clone := weaverCloneT(t, dir)
	own := weaverCommitT(t, dir, clone, "feature", "origin/feature")
	gitT(t, up, "branch", "-D", "feature")
	fetchT(t, m, dir)
	wantRef(t, dir, "refs/heads/feature", own)
	wantRef(t, dir, "refs/upstream/heads/feature", "")
}

func TestFetch_BranchDeletedInWeaverStaysDeleted(t *testing.T) {
	up := newUpstream(t)
	m, dir := syncedT(t, up)
	clone := weaverCloneT(t, dir)
	weaverPushT(t, dir, clone, ":refs/heads/feature")
	tip := upCommitT(t, up, "feature", "f2")
	fetchT(t, m, dir)
	wantRef(t, dir, "refs/heads/feature", "")
	wantRef(t, dir, "refs/upstream/heads/feature", tip)
}

func TestFetch_SessionBranchSurvivesPrune(t *testing.T) {
	up := newUpstream(t)
	m, dir := syncedT(t, up)
	clone := weaverCloneT(t, dir)
	own := weaverCommitT(t, dir, clone, "aidanb/x", "origin/main")
	gitT(t, up, "branch", "-D", "feature")
	fetchT(t, m, dir)
	wantRef(t, dir, "refs/heads/aidanb/x", own)
	wantRef(t, dir, "refs/heads/feature", "")
}

func TestFetch_DefaultBranchRecreated(t *testing.T) {
	up := newUpstream(t)
	m, dir := syncedT(t, up)
	clone := weaverCloneT(t, dir)
	weaverPushT(t, dir, clone, ":refs/heads/feature")
	gitT(t, up, "checkout", "--quiet", "feature")
	fetchT(t, m, dir)
	wantRef(t, dir, "refs/heads/feature", gitT(t, up, "rev-parse", "feature"))
	if got := symrefT(t, dir); got != "refs/heads/feature" {
		t.Errorf("HEAD -> %s, want refs/heads/feature", got)
	}
}

func TestFetch_PushDuringFollowWins(t *testing.T) {
	up := newUpstream(t)
	m, dir := syncedT(t, up)
	clone := weaverCloneT(t, dir)
	gitT(t, clone, "checkout", "--quiet", "-B", "feature", "origin/feature")
	gitT(t, clone, "commit", "--allow-empty", "--quiet", "-m", "weaver, mid-sync")
	pushed := gitT(t, clone, "rev-parse", "HEAD")
	upCommitT(t, up, "feature", "f2")
	m.afterFollowRead = func() {
		m.afterFollowRead = nil
		weaverPushT(t, dir, clone, "feature")
	}
	fetchT(t, m, dir)
	wantRef(t, dir, "refs/heads/feature", pushed)
}

// followLogT fetches with a logger in the context and returns the sync's log
// lines that name branch, as level by message.
func followLogT(t *testing.T, m *Mirror, dir, branch string) map[string]string {
	t.Helper()
	var buf bytes.Buffer
	ctx := zerolog.New(&buf).Level(zerolog.DebugLevel).WithContext(context.Background())
	if err := m.Fetch(ctx, dir, ""); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	got := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var e struct {
			Level   string `json:"level"`
			Branch  string `json:"branch"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if e.Branch == branch {
			got[e.Message] = e.Level
		}
	}
	return got
}

// A branch a push moved since the sync read it is the expected race, logged
// at debug; a write that failed for any other reason is a warning.
func TestFetch_FollowLogLevels(t *testing.T) {
	t.Run("a push won the race", func(t *testing.T) {
		up := newUpstream(t)
		m, dir := syncedT(t, up)
		clone := weaverCloneT(t, dir)
		gitT(t, clone, "checkout", "--quiet", "-B", "feature", "origin/feature")
		gitT(t, clone, "commit", "--allow-empty", "--quiet", "-m", "weaver, mid-sync")
		upCommitT(t, up, "feature", "f2")
		m.afterFollowRead = func() {
			m.afterFollowRead = nil
			weaverPushT(t, dir, clone, "feature")
		}
		got := followLogT(t, m, dir, "feature")
		want := map[string]string{"mirror follow: branch changed since it was read; left as is": "debug"}
		if len(got) != 1 || got["mirror follow: branch changed since it was read; left as is"] != "debug" {
			t.Errorf("log lines for feature = %v, want %v", got, want)
		}
	})
	t.Run("the write failed for another reason", func(t *testing.T) {
		up := newUpstream(t)
		m, dir := syncedT(t, up)
		clone := weaverCloneT(t, dir)
		weaverCommitT(t, dir, clone, "feat", "origin/main")
		gitT(t, up, "branch", "feat/x") // refs/heads/feat/x cannot sit beside refs/heads/feat
		got := followLogT(t, m, dir, "feat/x")
		want := map[string]string{"mirror follow: could not update branch; left as is": "warn"}
		if len(got) != 1 || got["mirror follow: could not update branch; left as is"] != "warn" {
			t.Errorf("log lines for feat/x = %v, want %v", got, want)
		}
	})
}

func TestFetch_ConflictingBranchNameIsSkipped(t *testing.T) {
	up := newUpstream(t)
	m, dir := syncedT(t, up)
	clone := weaverCloneT(t, dir)
	own := weaverCommitT(t, dir, clone, "feat", "origin/main")
	gitT(t, up, "branch", "feat/x")
	tip := upCommitT(t, up, "main", "m3")
	fetchT(t, m, dir) // must not fail on feat/x
	wantRef(t, dir, "refs/heads/feat", own)
	wantRef(t, dir, "refs/heads/feat/x", "")
	wantRef(t, dir, "refs/upstream/heads/feat/x", gitT(t, up, "rev-parse", "feat/x"))
	wantRef(t, dir, "refs/heads/main", tip)
}

func TestFetch_ConflictingBranchIsRetried(t *testing.T) {
	up := newUpstream(t)
	m, dir := syncedT(t, up)
	clone := weaverCloneT(t, dir)
	weaverCommitT(t, dir, clone, "feat", "origin/main")
	gitT(t, up, "branch", "feat/x")
	fetchT(t, m, dir)
	wantRef(t, dir, "refs/heads/feat/x", "")
	wantRef(t, dir, "refs/weaver/followed/feat/x", "") // not judged: the next sync tries again

	weaverPushT(t, dir, clone, "--delete", "feat")
	fetchT(t, m, dir)
	want := gitT(t, up, "rev-parse", "feat/x")
	wantRef(t, dir, "refs/heads/feat/x", want)
	wantRef(t, dir, "refs/weaver/followed/feat/x", want)
}

// failingSymrefMirror is a Mirror whose git fails ls-remote --symref, the
// second network call of a sync, and runs everything else as the real git.
func failingSymrefMirror(t *testing.T) *Mirror {
	t.Helper()
	git := fakeGit(t, `if [ "$1" = ls-remote ] && [ "$2" = --symref ]; then echo "network down" >&2; exit 2; fi
exec git "$@"`)
	return New(Options{GitPath: git, AllowFileProtocol: true})
}

func TestFetch_FailedSyncLosesNothing(t *testing.T) {
	up := newUpstream(t)
	m, dir := syncedT(t, up)
	gitT(t, up, "branch", "new")
	gitT(t, up, "branch", "-D", "feature")
	gitT(t, up, "commit", "--amend", "--allow-empty", "--quiet", "-m", "main, rewritten")
	tip := gitT(t, up, "rev-parse", "main")

	err := failingSymrefMirror(t).Fetch(context.Background(), dir, "")
	if err == nil || !strings.Contains(err.Error(), "reading upstream HEAD") {
		t.Fatalf("Fetch error = %v, want the ls-remote failure", err)
	}
	wantRef(t, dir, "refs/upstream/heads/main", tip) // the fetch itself got through

	fetchT(t, m, dir)
	wantRef(t, dir, "refs/heads/new", gitT(t, up, "rev-parse", "new"))
	wantRef(t, dir, "refs/heads/feature", "")
	wantRef(t, dir, "refs/heads/main", tip)
}

func TestFetch_CancelledFollowLosesNothing(t *testing.T) {
	up := newUpstream(t)
	m, dir := syncedT(t, up)
	gitT(t, up, "branch", "new")
	gitT(t, up, "branch", "-D", "feature")

	ctx, cancel := context.WithCancel(context.Background())
	m.afterFollowRead = cancel
	if err := m.Fetch(ctx, dir, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("Fetch error = %v, want context.Canceled", err)
	}
	m.afterFollowRead = nil
	wantRef(t, dir, "refs/heads/new", "")

	fetchT(t, m, dir)
	wantRef(t, dir, "refs/heads/new", gitT(t, up, "rev-parse", "new"))
	wantRef(t, dir, "refs/heads/feature", "")
}

func TestFetch_HeadStaysWhenDefaultBranchMissing(t *testing.T) {
	up := newUpstream(t)
	m, dir := syncedT(t, up)
	clone := weaverCloneT(t, dir)
	own := weaverCommitT(t, dir, clone, "feat", "origin/main")
	// Upstream's new default, feat/x, can't be created beside Weaver's feat.
	gitT(t, up, "checkout", "--quiet", "-b", "feat/x")
	fetchT(t, m, dir)
	if got := symrefT(t, dir); got != "refs/heads/main" {
		t.Errorf("HEAD -> %s, want it left at refs/heads/main", got)
	}
	wantRef(t, dir, "refs/heads/feat", own)
}

func TestFetch_SHA256Repository(t *testing.T) {
	up := t.TempDir()
	if out, err := exec.Command("git", "init", "--quiet", "--object-format=sha256", up).CombinedOutput(); err != nil {
		t.Skipf("this git can't make a sha256 repository: %v %s", err, out)
	}
	gitT(t, up, "checkout", "--quiet", "-b", "main")
	gitT(t, up, "commit", "--allow-empty", "--quiet", "-m", "first")
	// Ensure makes sha1 mirrors, which cannot fetch a sha256 upstream, so the
	// mirror is made here, as a sha256 one, and Ensure only converts it.
	dir := mirrorDir(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "init", "--bare", "--quiet", "--object-format=sha256")
	gitT(t, dir, "config", "remote.origin.url", fileURL(up))
	gitT(t, dir, "config", "remote.origin.fetch", oldHeadsRefspec)
	m := testMirror()
	if err := m.Ensure(context.Background(), dir, fileURL(up)); err != nil {
		t.Fatal(err)
	}
	fetchT(t, m, dir)
	want := gitT(t, up, "rev-parse", "main")
	if len(want) != 64 {
		t.Fatalf("upstream ID %q is not sha256", want)
	}
	wantRef(t, dir, "refs/heads/main", want)
	wantRef(t, dir, "refs/upstream/heads/main", want)

	// A branch upstream creates later is created in Weaver's branches too.
	gitT(t, up, "branch", "next")
	fetchT(t, m, dir)
	wantRef(t, dir, "refs/heads/next", want)
}

func TestHasOwnWork(t *testing.T) {
	ctx := context.Background()
	up := newUpstream(t)
	m, dir := syncedT(t, up)
	has := func(want bool) {
		t.Helper()
		got, err := m.HasOwnWork(ctx, dir)
		if err != nil {
			t.Fatalf("HasOwnWork: %v", err)
		}
		if got != want {
			t.Errorf("HasOwnWork = %v, want %v", got, want)
		}
	}
	has(false)
	clone := weaverCloneT(t, dir)
	weaverCommitT(t, dir, clone, "own", "origin/main")
	has(true)
	// Upstream gains the commit.
	gitT(t, up, "fetch", "--quiet", clone, "own:own")
	fetchT(t, m, dir)
	has(false)
}

func TestHasOwnWork_EmptyMirror(t *testing.T) {
	up := t.TempDir()
	gitT(t, up, "init", "--quiet")
	m, dir := syncedT(t, up)
	got, err := m.HasOwnWork(context.Background(), dir)
	if err != nil || got {
		t.Errorf("HasOwnWork on an empty mirror = %v, %v; want false, nil", got, err)
	}
}

func TestHasOwnWork_NotARepository(t *testing.T) {
	if _, err := testMirror().HasOwnWork(context.Background(), t.TempDir()); err == nil {
		t.Error("HasOwnWork in a directory that is no repository: want an error")
	}
}

func TestFetch_UnreadableRefsFailsTheSync(t *testing.T) {
	git := fakeGit(t, `if [ "$1" = ls-remote ] && [ "$2" = --get-url ]; then echo file:///x; fi
if [ "$1" = for-each-ref ]; then echo broken >&2; exit 2; fi
exit 0`)
	m := New(Options{GitPath: git, AllowFileProtocol: true})
	err := m.Fetch(context.Background(), t.TempDir(), "")
	if err == nil || !strings.Contains(err.Error(), "listing "+followedPrefix) {
		t.Errorf("Fetch error = %v, want one naming %s", err, followedPrefix)
	}
}

func TestIsAncestor_ErrorIsNotFalse(t *testing.T) {
	up := newUpstream(t)
	m, dir := syncedT(t, up)
	good := gitT(t, up, "rev-parse", "main")
	ok, err := m.isAncestor(context.Background(), dir, good, good)
	if err != nil || !ok {
		t.Errorf("isAncestor(x, x) = %v, %v; want true, nil", ok, err)
	}
	ok, err = m.isAncestor(context.Background(), dir, good, gitT(t, up, "rev-parse", "feature"))
	if err != nil || ok {
		t.Errorf("isAncestor(main, feature) = %v, %v; want false, nil", ok, err)
	}
	if _, err := m.isAncestor(context.Background(), dir, strings.Repeat("1", 40), good); err == nil {
		t.Error("isAncestor with a missing commit: want an error, not false")
	}
}
