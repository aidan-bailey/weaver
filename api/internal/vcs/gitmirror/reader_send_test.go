package gitmirror

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// sendMirror is a fork-layout mirror of a one-commit upstream (branch main),
// under a Reader's root as <id>.git. up is the upstream working repository,
// dir the mirror, and first the commit both branches start at.
type sendMirror struct {
	up, dir, root string
	id            uuid.UUID
	first         string
	r             *Reader
}

func newSendMirror(t *testing.T) *sendMirror {
	t.Helper()
	up := t.TempDir()
	gitT(t, up, "init", "--quiet")
	gitAtT(t, up, "2026-01-01T00:00:00Z", "commit", "--allow-empty", "--quiet", "-m", "first")
	root := t.TempDir()
	id := uuid.New()
	dir := filepath.Join(root, id.String()+".git")
	m := testMirror()
	if err := m.Ensure(context.Background(), dir, fileURL(up)); err != nil {
		t.Fatal(err)
	}
	fetchT(t, m, dir)
	return &sendMirror{up: up, dir: dir, root: root, id: id, first: gitT(t, up, "rev-parse", "main"),
		r: NewReader(ReaderOptions{Root: root})}
}

// commit adds n empty commits to ref (a full ref name) of the mirror, on top of
// from, and returns the new tip.
func (s *sendMirror) commit(t *testing.T, ref, from string, n int) string {
	t.Helper()
	tip := from
	for i := 0; i < n; i++ {
		tree := gitT(t, s.dir, "rev-parse", from+"^{tree}")
		tip = gitT(t, s.dir, "commit-tree", "-p", tip, "-m", "c"+ref+strings.Repeat("x", i), tree)
	}
	gitT(t, s.dir, "update-ref", ref, tip)
	return tip
}

func TestReader_BranchTips(t *testing.T) {
	s := newSendMirror(t)
	ctx := context.Background()
	hex := func(c string) bool { return validCommit(c) }

	// main, synced and untouched.
	local, upstream, err := s.r.BranchTips(ctx, s.id, "main")
	if err != nil || local != s.first || upstream != s.first || !hex(local) {
		t.Errorf("BranchTips(main) = %q, %q, %v; want %s on both sides", local, upstream, err, s.first)
	}

	// A branch only in Weaver.
	topic := s.commit(t, "refs/heads/topic", s.first, 1)
	local, upstream, err = s.r.BranchTips(ctx, s.id, "topic")
	if err != nil || local != topic || upstream != "" {
		t.Errorf("BranchTips(topic) = %q, %q, %v; want %s and none", local, upstream, err, topic)
	}

	// A branch only upstream, which Weaver deleted.
	s.commit(t, "refs/upstream/heads/gone", s.first, 1)
	local, upstream, err = s.r.BranchTips(ctx, s.id, "gone")
	if err != nil || local != "" || upstream == "" {
		t.Errorf("BranchTips(gone) = %q, %q, %v; want no local and an upstream tip", local, upstream, err)
	}

	// A slash in the name.
	slash := s.commit(t, "refs/heads/feature/retry-floor", s.first, 1)
	local, _, err = s.r.BranchTips(ctx, s.id, "feature/retry-floor")
	if err != nil || local != slash {
		t.Errorf("BranchTips(feature/retry-floor) = %q, %v; want %s", local, err, slash)
	}

	// A tag is never a branch.
	gitT(t, s.dir, "update-ref", "refs/tags/v1", s.first)
	local, upstream, err = s.r.BranchTips(ctx, s.id, "v1")
	if err != nil || local != "" || upstream != "" {
		t.Errorf("BranchTips(v1, a tag) = %q, %q, %v; want none", local, upstream, err)
	}

	for _, bad := range []string{"+main", "-f", "a b", "main:refs/tags/x", ""} {
		if _, _, err := s.r.BranchTips(ctx, s.id, bad); !errors.Is(err, ErrInvalidRef) {
			t.Errorf("BranchTips(%q) error = %v, want ErrInvalidRef", bad, err)
		}
	}
	if _, _, err := s.r.BranchTips(ctx, uuid.New(), "main"); !errors.Is(err, ErrMirrorMissing) {
		t.Errorf("BranchTips on no mirror: error = %v, want ErrMirrorMissing", err)
	}
}

func TestReader_AheadBehind(t *testing.T) {
	s := newSendMirror(t)
	ctx := context.Background()
	two := s.commit(t, "refs/heads/two", s.first, 2)
	left := s.commit(t, "refs/heads/left", s.first, 1)
	right := s.commit(t, "refs/heads/right", s.first, 1)

	for _, tc := range []struct {
		name            string
		upstream, local string
		ahead, behind   int
	}{
		{"local two past upstream", s.first, two, 2, 0},
		{"upstream two past local", two, s.first, 0, 2},
		{"one each side of a fork", left, right, 1, 1},
		{"equal", two, two, 0, 0},
	} {
		ahead, behind, err := s.r.AheadBehind(ctx, s.id, tc.upstream, tc.local)
		if err != nil || ahead != tc.ahead || behind != tc.behind {
			t.Errorf("AheadBehind(%s) = %d, %d, %v; want %d, %d", tc.name, ahead, behind, err, tc.ahead, tc.behind)
		}
	}
	if _, _, err := s.r.AheadBehind(ctx, s.id, s.first, strings.Repeat("ab", 20)); !errors.Is(err, ErrRefNotFound) {
		t.Errorf("AheadBehind(a commit the mirror lacks) error = %v, want ErrRefNotFound", err)
	}
	if _, _, err := s.r.AheadBehind(ctx, s.id, s.first, two[:12]); !errors.Is(err, ErrInvalidRef) {
		t.Errorf("AheadBehind(a short hash) error = %v, want ErrInvalidRef", err)
	}
	if _, _, err := s.r.AheadBehind(ctx, uuid.New(), s.first, two); !errors.Is(err, ErrMirrorMissing) {
		t.Errorf("AheadBehind on no mirror: error = %v, want ErrMirrorMissing", err)
	}
}

func TestReader_NewBranchCommits(t *testing.T) {
	s := newSendMirror(t)
	ctx := context.Background()

	two := s.commit(t, "refs/heads/new", s.first, 2)
	got, count, err := s.r.NewBranchCommits(ctx, s.id, two)
	if err != nil || count != 2 || len(got.Commits) != 2 || got.Truncated {
		t.Fatalf("NewBranchCommits(two past main) = %+v, %d, %v; want two commits", got, count, err)
	}
	if got.Commits[0].Hash != two || got.Commits[1].Hash != gitT(t, s.dir, "rev-parse", two+"~1") {
		t.Errorf("NewBranchCommits order = %v; want newest first", got.Commits)
	}

	// A commit upstream has.
	got, count, err = s.r.NewBranchCommits(ctx, s.id, s.first)
	if err != nil || count != 0 || got.Commits == nil || len(got.Commits) != 0 {
		t.Errorf("NewBranchCommits(upstream's main) = %+v, %d, %v; want an empty list", got, count, err)
	}

	// A commit on another of upstream's branches is upstream's too.
	other := s.commit(t, "refs/upstream/heads/other", s.first, 1)
	if _, count, err = s.r.NewBranchCommits(ctx, s.id, other); err != nil || count != 0 {
		t.Errorf("NewBranchCommits(another upstream branch's tip) count = %d, %v; want 0", count, err)
	}

	// The cap: the list is cut, the count is not.
	s.r.maxCommits = 1
	got, count, err = s.r.NewBranchCommits(ctx, s.id, two)
	if err != nil || count != 2 || len(got.Commits) != 1 || !got.Truncated {
		t.Errorf("NewBranchCommits capped at 1 = %+v, %d, %v; want one commit, count 2, truncated", got, count, err)
	}
	s.r.maxCommits = 250

	// A mirror with no upstream branches: every commit of head.
	for _, ref := range strings.Fields(gitT(t, s.dir, "for-each-ref", "--format=%(refname)", "refs/upstream/heads/")) {
		gitT(t, s.dir, "update-ref", "-d", ref)
	}
	got, count, err = s.r.NewBranchCommits(ctx, s.id, two)
	if err != nil || count != 3 || len(got.Commits) != 3 {
		t.Errorf("NewBranchCommits with no upstream branches = %+v, %d, %v; want all three commits", got, count, err)
	}

	if _, _, err := s.r.NewBranchCommits(ctx, s.id, two[:12]); !errors.Is(err, ErrInvalidRef) {
		t.Errorf("NewBranchCommits(a short hash) error = %v, want ErrInvalidRef", err)
	}
	if _, _, err := s.r.NewBranchCommits(ctx, s.id, strings.Repeat("ab", 20)); !errors.Is(err, ErrRefNotFound) {
		t.Errorf("NewBranchCommits(unknown commit) error = %v, want ErrRefNotFound", err)
	}
	if _, _, err := s.r.NewBranchCommits(ctx, uuid.New(), two); !errors.Is(err, ErrMirrorMissing) {
		t.Errorf("NewBranchCommits on no mirror: error = %v, want ErrMirrorMissing", err)
	}
}

func TestReader_HasLayout(t *testing.T) {
	s := newSendMirror(t)
	if !s.r.HasLayout(s.id) {
		t.Error("HasLayout(a fetched mirror) = false, want true")
	}
	if s.r.HasLayout(uuid.New()) {
		t.Error("HasLayout(a missing mirror) = true, want false")
	}
	if err := os.Remove(filepath.Join(s.dir, LayoutFile)); err != nil {
		t.Fatal(err)
	}
	if s.r.HasLayout(s.id) {
		t.Error("HasLayout(a mirror without the layout file) = true, want false")
	}
}
