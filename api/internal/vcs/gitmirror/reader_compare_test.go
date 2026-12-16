package gitmirror

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// newCompareMirror builds a bare mirror whose main is first → F → M1 and whose
// branch topic forks at F with T1 and T2, both by Ada, at pinned dates. Tag rel
// is an annotated tag of T1, and lone is an orphan branch of one commit L.
// hashes maps F, T1, T2, M1, L and "rel" (the tag object) to full hashes.
func newCompareMirror(t *testing.T) (root string, id uuid.UUID, hashes map[string]string) {
	t.Helper()
	up := t.TempDir()
	ada := func(date string) []string {
		return []string{"GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_DATE=" + date, "GIT_COMMITTER_DATE=" + date}
	}
	gitT(t, up, "init", "--quiet")
	gitAtT(t, up, "2026-01-01T00:00:00Z", "commit", "--allow-empty", "--quiet", "-m", "first")
	gitAtT(t, up, "2026-01-02T00:00:00Z", "commit", "--allow-empty", "--quiet", "-m", "fork point")
	gitT(t, up, "checkout", "--quiet", "-b", "topic")
	gitEnvT(t, up, ada("2026-01-03T00:00:00Z"), "commit", "--allow-empty", "--quiet", "-m", "[X-1] Topic one")
	gitT(t, up, "tag", "-a", "-m", "release", "rel")
	gitEnvT(t, up, ada("2026-01-04T00:00:00Z"), "commit", "--allow-empty", "--quiet", "-m", "[X-1] Topic two")
	gitT(t, up, "checkout", "--quiet", "main")
	gitAtT(t, up, "2026-01-05T00:00:00Z", "commit", "--allow-empty", "--quiet", "-m", "main moves on")
	gitT(t, up, "checkout", "--quiet", "--orphan", "lone")
	gitAtT(t, up, "2026-01-06T00:00:00Z", "commit", "--allow-empty", "--quiet", "-m", "unrelated")
	gitT(t, up, "checkout", "--quiet", "main")

	root = t.TempDir()
	id = uuid.New()
	gitT(t, root, "clone", "--quiet", "--bare", up, filepath.Join(root, id.String()+".git"))
	hashes = map[string]string{
		"F":   gitT(t, up, "rev-parse", "main~1"),
		"M1":  gitT(t, up, "rev-parse", "main"),
		"T1":  gitT(t, up, "rev-parse", "topic~1"),
		"T2":  gitT(t, up, "rev-parse", "topic"),
		"L":   gitT(t, up, "rev-parse", "lone"),
		"rel": gitT(t, up, "rev-parse", "rel"),
	}
	return root, id, hashes
}

func TestReader_ResolveRev(t *testing.T) {
	root, id, h := newCompareMirror(t)
	r := NewReader(ReaderOptions{Root: root})
	ctx := context.Background()

	got, err := r.ResolveRev(ctx, id, "main")
	if err != nil || got != (model.CodeRef{Name: "main", Commit: h["M1"]}) {
		t.Errorf(`ResolveRev("main") = %+v, %v; want main at M1`, got, err)
	}
	got, err = r.ResolveRev(ctx, id, h["T2"])
	if err != nil || got != (model.CodeRef{Name: "", Commit: h["T2"]}) {
		t.Errorf("ResolveRev(T2) = %+v, %v; want T2 with no name", got, err)
	}
	// An uppercase object ID is the same commit, not a branch of that name.
	got, err = r.ResolveRev(ctx, id, strings.ToUpper(h["T2"]))
	if err != nil || got.Commit != h["T2"] || got.Name != "" {
		t.Errorf("ResolveRev(uppercase T2) = %+v, %v; want T2 with no name", got, err)
	}
	got, err = r.ResolveRev(ctx, id, h["rel"])
	if err != nil || got != (model.CodeRef{Name: "", Commit: h["T1"]}) {
		t.Errorf("ResolveRev(tag object) = %+v, %v; want it peeled to T1", got, err)
	}
	tree := gitT(t, filepath.Join(root, id.String()+".git"), "rev-parse", "main^{tree}")
	for name, rev := range map[string]string{"no such object": strings.Repeat("ab", 20), "a tree": tree} {
		if _, err := r.ResolveRev(ctx, id, rev); !errors.Is(err, ErrRefNotFound) {
			t.Errorf("ResolveRev(%s) error = %v, want ErrRefNotFound", name, err)
		}
	}
	if _, err := r.ResolveRev(ctx, id, "-x"); !errors.Is(err, ErrInvalidRef) {
		t.Errorf(`ResolveRev("-x") error = %v, want ErrInvalidRef`, err)
	}
	if _, err := r.ResolveRev(ctx, uuid.New(), h["T2"]); !errors.Is(err, ErrMirrorMissing) {
		t.Errorf("ResolveRev on no mirror: error = %v, want ErrMirrorMissing", err)
	}
}

// A merged pull request reads by commit once its branch is gone from the
// mirror (the fetcher prunes deleted branches).
func TestReader_ResolveRev_ReadsADeletedBranchByCommit(t *testing.T) {
	root, id, h := newCompareMirror(t)
	gitT(t, filepath.Join(root, id.String()+".git"), "update-ref", "-d", "refs/heads/topic")
	r := NewReader(ReaderOptions{Root: root})
	if _, err := r.Resolve(context.Background(), id, "topic"); !errors.Is(err, ErrRefNotFound) {
		t.Fatalf(`Resolve("topic") error = %v, want ErrRefNotFound once the branch is deleted`, err)
	}
	got, err := r.ResolveRev(context.Background(), id, h["T2"])
	if err != nil || got.Commit != h["T2"] {
		t.Errorf("ResolveRev(T2) = %+v, %v; want T2", got, err)
	}
	commits, err := r.Commits(context.Background(), id, h["M1"], h["T2"])
	if err != nil || len(commits.Commits) != 2 {
		t.Errorf("Commits(M1, T2) = %+v, %v; want T2 and T1", commits, err)
	}
}

func TestReader_MergeBase(t *testing.T) {
	root, id, h := newCompareMirror(t)
	r := NewReader(ReaderOptions{Root: root})
	ctx := context.Background()
	for _, tc := range []struct{ name, a, b, want string }{
		{"main and topic", h["M1"], h["T2"], h["F"]},
		{"an ancestor", h["F"], h["T2"], h["F"]},
		{"the same commit", h["T2"], h["T2"], h["T2"]},
		{"no shared history", h["M1"], h["L"], ""},
	} {
		got, err := r.MergeBase(ctx, id, tc.a, tc.b)
		if err != nil || got != tc.want {
			t.Errorf("MergeBase(%s) = %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}
	if _, err := r.MergeBase(ctx, id, strings.Repeat("ab", 20), h["T2"]); !errors.Is(err, ErrRefNotFound) {
		t.Errorf("MergeBase(unknown) error = %v, want ErrRefNotFound", err)
	}
	if _, err := r.MergeBase(ctx, id, h["M1"][:12], h["T2"]); !errors.Is(err, ErrInvalidRef) {
		t.Errorf("MergeBase(short hash) error = %v, want ErrInvalidRef", err)
	}
	if _, err := r.MergeBase(ctx, id, h["M1"], "main"); !errors.Is(err, ErrInvalidRef) {
		t.Errorf("MergeBase(a branch name) error = %v, want ErrInvalidRef", err)
	}
	if _, err := r.MergeBase(ctx, uuid.New(), h["M1"], h["T2"]); !errors.Is(err, ErrMirrorMissing) {
		t.Errorf("MergeBase on no mirror: error = %v, want ErrMirrorMissing", err)
	}
}

func TestReader_Commits(t *testing.T) {
	root, id, h := newCompareMirror(t)
	r := NewReader(ReaderOptions{Root: root})
	ctx := context.Background()

	got, err := r.Commits(ctx, id, h["M1"], h["T2"])
	if err != nil {
		t.Fatal(err)
	}
	want := []model.CodeCommit{
		{Hash: h["T2"], Author: "Ada", AuthoredAt: utc(t, "2026-01-04T00:00:00Z"), Subject: "[X-1] Topic two"},
		{Hash: h["T1"], Author: "Ada", AuthoredAt: utc(t, "2026-01-03T00:00:00Z"), Subject: "[X-1] Topic one"},
	}
	if !reflect.DeepEqual(got.Commits, want) || got.Truncated {
		t.Errorf("Commits(M1, T2) = %+v, want %+v, not truncated", got, want)
	}

	// The other way round lists what main has that topic lacks.
	got, err = r.Commits(ctx, id, h["T2"], h["M1"])
	if err != nil || len(got.Commits) != 1 || got.Commits[0].Hash != h["M1"] || got.Commits[0].Author != "Test" {
		t.Errorf("Commits(T2, M1) = %+v, %v; want only M1 by Test", got, err)
	}

	got, err = r.Commits(ctx, id, h["T2"], h["T2"])
	if err != nil || got.Commits == nil || len(got.Commits) != 0 || got.Truncated {
		t.Errorf("Commits(T2, T2) = %+v, %v; want empty and not truncated", got, err)
	}

	for name, args := range map[string][2]string{
		"unknown base": {strings.Repeat("ab", 20), h["T2"]},
		"unknown head": {h["M1"], strings.Repeat("cd", 20)},
	} {
		if _, err := r.Commits(ctx, id, args[0], args[1]); !errors.Is(err, ErrRefNotFound) {
			t.Errorf("Commits(%s) error = %v, want ErrRefNotFound", name, err)
		}
	}
	if _, err := r.Commits(ctx, id, "^"+h["M1"][:39], h["T2"]); !errors.Is(err, ErrInvalidRef) {
		t.Errorf("Commits(a revision expression) error = %v, want ErrInvalidRef", err)
	}
	if _, err := r.Commits(ctx, uuid.New(), h["M1"], h["T2"]); !errors.Is(err, ErrMirrorMissing) {
		t.Errorf("Commits on no mirror: error = %v, want ErrMirrorMissing", err)
	}
}

func TestReader_Commits_Truncated(t *testing.T) {
	root, id, h := newCompareMirror(t)
	r := NewReader(ReaderOptions{Root: root})
	r.maxCommits = 1
	got, err := r.Commits(context.Background(), id, h["M1"], h["T2"])
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Commits) != 1 || got.Commits[0].Hash != h["T2"] || !got.Truncated {
		t.Errorf("Commits = %+v, want only T2, truncated", got)
	}
}

// A cap that cuts the output inside the second record's subject, where the
// partial line still splits into four valid fields, keeps only the whole first
// record: the partial line must be dropped, not parsed.
func TestReader_Commits_OutputCapTruncates(t *testing.T) {
	root, id, h := newCompareMirror(t)
	r := NewReader(ReaderOptions{Root: root})
	// "commit <hash>\n<hash>\0Ada\0<at>\0<subject>\n" per commit.
	record := func(subject string) int {
		return len("commit ") + 40 + 1 + 40 + 1 + len("Ada") + 1 + len("1767484800") + 1 + len(subject) + 1
	}
	r.maxLogOut = record("[X-1] Topic two") + record("[X-1")
	got, err := r.Commits(context.Background(), id, h["M1"], h["T2"])
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Commits) != 1 || got.Commits[0].Hash != h["T2"] || !got.Truncated {
		t.Errorf("Commits = %+v, want only T2, truncated", got)
	}
}

func TestReader_Commits_CutsLongFields(t *testing.T) {
	up := newUpstream(t)
	subject := strings.Repeat("s", 599) + "é"
	author := strings.Repeat("é", 300)
	gitEnvT(t, up, []string{"GIT_AUTHOR_NAME=" + author}, "commit", "--allow-empty", "--quiet", "-m", subject)
	root := t.TempDir()
	id := uuid.New()
	gitT(t, root, "clone", "--quiet", "--bare", up, filepath.Join(root, id.String()+".git"))
	r := NewReader(ReaderOptions{Root: root})
	head := revParse(t, root, id, "main")
	base := revParse(t, root, id, "main~1")
	got, err := r.Commits(context.Background(), id, base, head)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Commits) != 1 {
		t.Fatalf("Commits = %+v, want one", got.Commits)
	}
	c := got.Commits[0]
	if n := utf8.RuneCountInString(c.Subject); n != 500 || !utf8.ValidString(c.Subject) {
		t.Errorf("subject has %d characters (valid UTF-8 %v), want 500", n, utf8.ValidString(c.Subject))
	}
	if n := utf8.RuneCountInString(c.Author); n != 200 || !utf8.ValidString(c.Author) {
		t.Errorf("author has %d characters (valid UTF-8 %v), want 200", n, utf8.ValidString(c.Author))
	}
}

func TestReader_Compare_PinsItsArguments(t *testing.T) {
	root, id, _ := newCompareMirror(t)
	record := filepath.Join(t.TempDir(), "args")
	a, b := strings.Repeat("ab", 20), strings.Repeat("cd", 20)
	git := fakeGit(t, `printf '%s\n' "$@" >> `+record+`
printf '\n--\n' >> `+record+`
case "$1" in
merge-base) echo `+a+` ;;
esac`)
	r := NewReader(ReaderOptions{Root: root, GitPath: git})
	r.maxCommits = 1
	if _, err := r.MergeBase(context.Background(), id, a, b); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Commits(context.Background(), id, a, b); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string][]string{}
	for _, call := range strings.Split(string(data), "\n--\n") {
		if lines := strings.Split(strings.TrimSpace(call), "\n"); lines[0] != "" {
			calls[lines[0]] = lines
		}
	}
	if want := []string{"merge-base", "--end-of-options", a, b}; !reflect.DeepEqual(calls["merge-base"], want) {
		t.Errorf("merge-base arguments = %q, want %q", calls["merge-base"], want)
	}
	want := []string{"rev-list", "--max-count=2", "--format=%H%x00%an%x00%at%x00%s", "--end-of-options", b, "^" + a}
	if !reflect.DeepEqual(calls["rev-list"], want) {
		t.Errorf("rev-list arguments = %q, want %q", calls["rev-list"], want)
	}
}
