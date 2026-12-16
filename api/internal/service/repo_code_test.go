package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

type rcRepos struct {
	repo *model.SourceRepo
	err  error
}

func (f *rcRepos) GetByID(_ context.Context, _ uuid.UUID) (*model.SourceRepo, error) {
	return f.repo, f.err
}

type rcMembers struct {
	member *model.NamespaceMember
	err    error
	calls  int
}

func (f *rcMembers) GetByNamespaceAndUser(_ context.Context, _, _ uuid.UUID) (*model.NamespaceMember, error) {
	f.calls++
	return f.member, f.err
}

type rcProjectAccess struct {
	ok    bool
	err   error
	calls int
}

func (f *rcProjectAccess) UserHasProjectAccess(_ context.Context, _, _ uuid.UUID) (bool, error) {
	f.calls++
	return f.ok, f.err
}

type rcMirrors struct {
	status map[uuid.UUID]model.SourceRepoMirror
	err    error
}

func (f *rcMirrors) Statuses(_ context.Context, _ []uuid.UUID) (map[uuid.UUID]model.SourceRepoMirror, error) {
	return f.status, f.err
}

type rcReader struct {
	exists bool

	branches      []model.CodeBranch
	tags          []model.CodeBranch
	truncated     bool
	defaultBranch string
	resolved      model.CodeRef

	err      error // returned by every read
	resolveE error

	tree      model.CodeTree // returned by Tree
	treePath  string         // the path Tree was last asked for
	treeCalls int

	resolveRef                      string
	treeCommit, fileCommit, srchCom string
	calls                           int

	// Compare's reads: answers, the arguments each was last given, how often
	// each ran and the error each returns.
	revs                      map[string]model.CodeRef
	revCalls                  []string
	mergeBase                 string
	commits                   model.CodeCommitList
	diff                      model.CodeDiff
	mergeBaseArgs, commitArgs [2]string
	diffArgs                  [2]string
	commitCalls, diffCalls    int
	revE, mergeBaseE          error
	revErrs                   map[string]error // per revision, before revE
	commitsE, diffE           error
}

func (f *rcReader) ResolveRev(_ context.Context, _ uuid.UUID, rev string) (model.CodeRef, error) {
	f.calls++
	f.revCalls = append(f.revCalls, rev)
	if err := f.revErrs[rev]; err != nil {
		return model.CodeRef{}, err
	}
	return f.revs[rev], f.revE
}

func (f *rcReader) MergeBase(_ context.Context, _ uuid.UUID, a, b string) (string, error) {
	f.calls++
	f.mergeBaseArgs = [2]string{a, b}
	return f.mergeBase, f.mergeBaseE
}

func (f *rcReader) Commits(_ context.Context, _ uuid.UUID, base, head string) (model.CodeCommitList, error) {
	f.calls++
	f.commitCalls++
	f.commitArgs = [2]string{base, head}
	return f.commits, f.commitsE
}

func (f *rcReader) Diff(_ context.Context, _ uuid.UUID, from, to string) (model.CodeDiff, error) {
	f.calls++
	f.diffCalls++
	f.diffArgs = [2]string{from, to}
	return f.diff, f.diffE
}

func (f *rcReader) Exists(uuid.UUID) bool { return f.exists }

func (f *rcReader) Refs(context.Context, uuid.UUID) (model.CodeRefList, error) {
	f.calls++
	return model.CodeRefList{DefaultBranch: f.defaultBranch, Branches: f.branches, Tags: f.tags, Truncated: f.truncated}, f.err
}

func (f *rcReader) Resolve(_ context.Context, _ uuid.UUID, ref string) (model.CodeRef, error) {
	f.calls++
	f.resolveRef = ref
	return f.resolved, f.resolveE
}

func (f *rcReader) Tree(_ context.Context, _ uuid.UUID, commit, path string, _ bool) (model.CodeTree, error) {
	f.calls++
	f.treeCalls++
	f.treeCommit = commit
	f.treePath = path
	return f.tree, f.err
}

func (f *rcReader) File(_ context.Context, _ uuid.UUID, commit, _ string, _ model.CodeFileRange) (model.CodeFile, error) {
	f.calls++
	f.fileCommit = commit
	return model.CodeFile{}, f.err
}

func (f *rcReader) Search(_ context.Context, _ uuid.UUID, commit, _ string, _ model.CodeSearchOptions) (model.CodeSearchResult, error) {
	f.calls++
	f.srchCom = commit
	return model.CodeSearchResult{}, f.err
}

// rcFixture is a service over fakes where a plain user is a namespace member
// of a mirrored, ready repository.
type rcFixture struct {
	svc     *RepoCodeService
	repos   *rcRepos
	members *rcMembers
	access  *rcProjectAccess
	mirrors *rcMirrors
	reader  *rcReader
	symbols *rcSymbols
	repoID  uuid.UUID
	synced  time.Time
	user    *model.AuthInfo
}

func newRCFixture() *rcFixture {
	f := &rcFixture{repoID: uuid.New(), synced: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	f.repos = &rcRepos{repo: &model.SourceRepo{ID: f.repoID, NamespaceID: uuid.New()}}
	f.members = &rcMembers{member: &model.NamespaceMember{Role: model.NamespaceRoleOwner}}
	f.access = &rcProjectAccess{}
	f.mirrors = &rcMirrors{status: map[uuid.UUID]model.SourceRepoMirror{
		f.repoID: {Status: model.MirrorStatusOK, LastSyncedAt: &f.synced},
	}}
	f.reader = &rcReader{
		exists:        true,
		defaultBranch: "main",
		branches:      []model.CodeBranch{{Name: "main", Commit: "c1"}},
		tags:          []model.CodeBranch{{Name: "v1", Commit: "t1"}},
		truncated:     true,
		resolved:      model.CodeRef{Name: "main", Commit: "0123456789abcdef0123456789abcdef01234567"},
	}
	f.symbols = &rcSymbols{}
	f.user = &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	f.build()
	return f
}

func (f *rcFixture) build() {
	d := RepoCodeDeps{Repos: f.repos, NamespaceMembers: f.members, ProjectAccess: f.access, Mirrors: f.mirrors}
	if f.reader != nil {
		d.Reader = f.reader
	}
	if f.symbols != nil {
		d.Symbols = f.symbols
	}
	f.svc = NewRepoCodeService(d)
}

func wantKeyed(t *testing.T, err error, sentinel error, key string) {
	t.Helper()
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want sentinel %v", err, sentinel)
	}
	if got, _ := model.ErrorKey(err); got != key {
		t.Fatalf("key = %q, want %q", got, key)
	}
}

func TestRepoCode_Visibility(t *testing.T) {
	tests := []struct {
		name     string
		info     *model.AuthInfo
		member   error // nil = member
		access   bool
		repoErr  error
		wantErr  error
		wantNoDB bool // neither membership fake may be called
	}{
		{name: "system admin", info: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}, member: model.ErrNotFound, wantNoDB: true},
		{name: "namespace member", info: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}},
		{name: "project access", info: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}, member: model.ErrNotFound, access: true},
		{name: "neither", info: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}, member: model.ErrNotFound, wantErr: model.ErrNotFound},
		{name: "system key", info: &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeSystem}, access: true, wantErr: model.ErrNotFound, wantNoDB: true},
		{name: "deleted repository", info: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}, repoErr: model.ErrNotFound, wantErr: model.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRCFixture()
			f.members.err = tt.member
			f.access.ok = tt.access
			f.repos.err = tt.repoErr
			if tt.repoErr != nil {
				f.repos.repo = nil
			}
			_, err := f.svc.Branches(context.Background(), tt.info, f.repoID)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("Branches: %v", err)
				}
			} else if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantNoDB && (f.members.calls != 0 || f.access.calls != 0) {
				t.Errorf("membership consulted: members=%d access=%d", f.members.calls, f.access.calls)
			}
			if tt.wantErr != nil && f.reader.calls != 0 {
				t.Error("reader called for a caller without access")
			}
		})
	}
}

func TestRepoCode_Visibility_LookupFailuresAreNotNotFound(t *testing.T) {
	boom := errors.New("db down")
	f := newRCFixture()
	f.members.err = boom
	if _, err := f.svc.Branches(context.Background(), f.user, f.repoID); !errors.Is(err, boom) || errors.Is(err, model.ErrNotFound) {
		t.Errorf("membership failure: err = %v", err)
	}
	f = newRCFixture()
	f.members.err = model.ErrNotFound
	f.access.err = boom
	if _, err := f.svc.Branches(context.Background(), f.user, f.repoID); !errors.Is(err, boom) || errors.Is(err, model.ErrNotFound) {
		t.Errorf("project access failure: err = %v", err)
	}
}

func TestRepoCode_MirrorStates(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(f *rcFixture)
		wantErr error
		wantKey string
	}{
		{"mirroring off", func(f *rcFixture) { f.reader = nil }, model.ErrUnavailable, "mirror_unavailable"},
		{"not mirrored", func(f *rcFixture) {
			f.mirrors.status[f.repoID] = model.SourceRepoMirror{Status: model.MirrorStatusNone}
		}, model.ErrConflict, "repo_not_mirrored"},
		{"no status row", func(f *rcFixture) { f.mirrors.status = map[uuid.UUID]model.SourceRepoMirror{} }, model.ErrConflict, "repo_not_mirrored"},
		{"never synced", func(f *rcFixture) {
			f.mirrors.status[f.repoID] = model.SourceRepoMirror{Status: model.MirrorStatusPending}
		}, model.ErrConflict, "mirror_not_ready"},
		{"missing on disk", func(f *rcFixture) { f.reader.exists = false }, model.ErrConflict, "mirror_not_ready"},
		{"error after a sync is served", func(f *rcFixture) {
			f.mirrors.status[f.repoID] = model.SourceRepoMirror{Status: model.MirrorStatusError, LastSyncedAt: &f.synced}
		}, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRCFixture()
			tt.mutate(f)
			f.build()
			_, err := f.svc.Branches(context.Background(), f.user, f.repoID)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("err = %v, want served", err)
				}
				return
			}
			wantKeyed(t, err, tt.wantErr, tt.wantKey)
			if f.reader != nil && f.reader.calls != 0 {
				t.Error("reader read although the mirror is not ready")
			}
		})
	}
}

func TestRepoCode_MirrorStatusLookupFailure(t *testing.T) {
	boom := errors.New("db down")
	f := newRCFixture()
	f.mirrors.err = boom
	if _, err := f.svc.Branches(context.Background(), f.user, f.repoID); !errors.Is(err, boom) {
		t.Errorf("err = %v, want wrapped %v", err, boom)
	}
}

func TestRepoCode_ErrorMapping(t *testing.T) {
	tests := []struct {
		reader  error
		want    error
		wantKey string
	}{
		{gitmirror.ErrRefNotFound, model.ErrNotFound, "ref_not_found"},
		{gitmirror.ErrPathNotFound, model.ErrNotFound, "path_not_found"},
		{gitmirror.ErrInvalidRef, model.ErrValidation, "invalid_ref"},
		{gitmirror.ErrInvalidPath, model.ErrValidation, "invalid_path"},
		{gitmirror.ErrInvalidQuery, model.ErrValidation, "invalid_query"},
		{gitmirror.ErrFileTooLarge, model.ErrValidation, "file_too_large"},
		{gitmirror.ErrBusy, model.ErrUnavailable, "mirror_busy"},
		{gitmirror.ErrTimeout, model.ErrUnavailable, "mirror_busy"},
		{gitmirror.ErrMirrorMissing, model.ErrConflict, "mirror_not_ready"},
	}
	ctx := context.Background()
	for _, tt := range tests {
		wrapped := errors.Join(errors.New("detail"), tt.reader)
		calls := map[string]func(f *rcFixture) error{
			"Branches": func(f *rcFixture) error { _, err := f.svc.Branches(ctx, f.user, f.repoID); return err },
			"Resolve": func(f *rcFixture) error {
				_, _, err := f.svc.Tree(ctx, f.user, f.repoID, "main", "", false)
				return err
			},
			"Tree": func(f *rcFixture) error {
				_, _, err := f.svc.Tree(ctx, f.user, f.repoID, "main", "", false)
				return err
			},
			"File": func(f *rcFixture) error {
				_, _, err := f.svc.File(ctx, f.user, f.repoID, "main", "a", model.CodeFileRange{})
				return err
			},
			"Search": func(f *rcFixture) error {
				_, _, err := f.svc.Search(ctx, f.user, f.repoID, "main", "q", model.CodeSearchOptions{})
				return err
			},
		}
		for name, call := range calls {
			t.Run(tt.wantKey+"/"+name, func(t *testing.T) {
				f := newRCFixture()
				if name == "Resolve" {
					f.reader.resolveE = wrapped
				} else {
					f.reader.err = wrapped
				}
				wantKeyed(t, call(f), tt.want, tt.wantKey)
			})
		}
	}

	t.Run("unknown error passes through unkeyed", func(t *testing.T) {
		boom := errors.New("boom")
		f := newRCFixture()
		f.reader.err = boom
		_, _, err := f.svc.File(ctx, f.user, f.repoID, "main", "a", model.CodeFileRange{})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want it to wrap boom", err)
		}
		if key, _ := model.ErrorKey(err); key != "" {
			t.Errorf("unknown error has key %q", key)
		}
	})
}

func TestRepoCode_PassesResolvedCommit(t *testing.T) {
	ctx := context.Background()
	f := newRCFixture()
	f.reader.resolved = model.CodeRef{Name: "v1.0", Commit: "0123456789abcdef0123456789abcdef01234567"}
	want := f.reader.resolved.Commit

	at, _, err := f.svc.Tree(ctx, f.user, f.repoID, "tags-ish", "src", true)
	if err != nil {
		t.Fatalf("Tree: %v", err)
	}
	if f.reader.resolveRef != "tags-ish" {
		t.Errorf("Resolve got %q, want the raw ref", f.reader.resolveRef)
	}
	if at.Ref != "v1.0" || at.Commit != want {
		t.Errorf("at = %+v, want resolved name and commit", at)
	}
	if at.SyncedAt == nil || !at.SyncedAt.Equal(f.synced) {
		t.Errorf("SyncedAt = %v, want %v", at.SyncedAt, f.synced)
	}
	if _, _, err := f.svc.File(ctx, f.user, f.repoID, "tags-ish", "a", model.CodeFileRange{}); err != nil {
		t.Fatalf("File: %v", err)
	}
	if _, _, err := f.svc.Search(ctx, f.user, f.repoID, "tags-ish", "q", model.CodeSearchOptions{}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	for name, got := range map[string]string{"Tree": f.reader.treeCommit, "File": f.reader.fileCommit, "Search": f.reader.srchCom} {
		if got != want {
			t.Errorf("%s read %q, want the resolved commit %q", name, got, want)
		}
	}
}

func TestRepoCode_BranchesResult(t *testing.T) {
	f := newRCFixture()
	got, err := f.svc.Branches(context.Background(), f.user, f.repoID)
	if err != nil {
		t.Fatalf("Branches: %v", err)
	}
	if got.DefaultBranch != "main" || len(got.Branches) != 1 || got.Branches[0].Name != "main" {
		t.Errorf("got %+v", got)
	}
	if len(got.Tags) != 1 || got.Tags[0].Name != "v1" || got.Tags[0].Commit != "t1" {
		t.Errorf("Tags = %+v, want v1", got.Tags)
	}
	if got.Truncated != f.reader.truncated {
		t.Errorf("Truncated = %v, want %v", got.Truncated, f.reader.truncated)
	}
	if got.SyncedAt == nil || !got.SyncedAt.Equal(f.synced) {
		t.Errorf("SyncedAt = %v, want %v", got.SyncedAt, f.synced)
	}
}

func TestRepoCode_FileRangeValidation(t *testing.T) {
	for name, rng := range map[string]model.CodeFileRange{
		"negative start":   {StartLine: -1},
		"negative end":     {EndLine: -1},
		"end before start": {StartLine: 5, EndLine: 3},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRCFixture()
			_, _, err := f.svc.File(context.Background(), f.user, f.repoID, "main", "a", rng)
			wantKeyed(t, err, model.ErrValidation, "invalid_line_range")
			if f.reader.calls != 0 {
				t.Error("reader called with an invalid range")
			}
		})
	}
	t.Run("valid ranges pass", func(t *testing.T) {
		for _, rng := range []model.CodeFileRange{{}, {StartLine: 3}, {EndLine: 3}, {StartLine: 3, EndLine: 3}} {
			f := newRCFixture()
			if _, _, err := f.svc.File(context.Background(), f.user, f.repoID, "main", "a", rng); err != nil {
				t.Errorf("range %+v: %v", rng, err)
			}
		}
	})
}

// Access is checked before the line range, so a caller without it learns
// nothing from a 400, and a missing repository is the bare sentinel.
func TestRepoCode_FileRangeValidation_AfterAccess(t *testing.T) {
	bad := model.CodeFileRange{StartLine: 5, EndLine: 3}
	t.Run("outsider", func(t *testing.T) {
		f := newRCFixture()
		f.members.err = model.ErrNotFound
		_, _, err := f.svc.File(context.Background(), f.user, f.repoID, "main", "a", bad)
		if !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
		if key, _ := model.ErrorKey(err); key != "" {
			t.Errorf("key = %q, want none", key)
		}
	})
	t.Run("missing repository", func(t *testing.T) {
		f := newRCFixture()
		f.repos.repo, f.repos.err = nil, model.ErrNotFound
		_, _, err := f.svc.File(context.Background(), f.user, f.repoID, "main", "a", bad)
		if err != model.ErrNotFound {
			t.Errorf("err = %#v, want the bare model.ErrNotFound", err)
		}
	})
}

func TestRepoCode_MissingRepositoryIsBareNotFound(t *testing.T) {
	f := newRCFixture()
	f.repos.repo, f.repos.err = nil, model.ErrNotFound
	_, err := f.svc.Branches(context.Background(), f.user, f.repoID)
	if err != model.ErrNotFound {
		t.Errorf("err = %#v, want the bare model.ErrNotFound", err)
	}
}

func TestRepoCode_InvalidQueryMessageCarriesGitsReason(t *testing.T) {
	f := newRCFixture()
	f.reader.err = fmt.Errorf("searching: %w", gitmirror.NewInvalidQueryError("'(': Unmatched ( or \\("))
	_, _, err := f.svc.Search(context.Background(), f.user, f.repoID, "main", "(", model.CodeSearchOptions{Regex: true})
	wantKeyed(t, err, model.ErrValidation, "invalid_query")
	if !strings.Contains(err.Error(), "Unmatched ( or") {
		t.Errorf("message %q lacks git's reason", err.Error())
	}
}

// compareFixture is an rcFixture whose reader compares topic (head H) with main
// (B), merge base MB.
func compareFixture() (f *rcFixture, b, h, mb string) {
	f = newRCFixture()
	b, h, mb = strings.Repeat("b", 40), strings.Repeat("e", 40), strings.Repeat("a", 40)
	f.reader.revs = map[string]model.CodeRef{"main": {Name: "main", Commit: b}, "topic": {Name: "topic", Commit: h}, h: {Commit: h}}
	f.reader.mergeBase = mb
	f.reader.commits = model.CodeCommitList{Commits: []model.CodeCommit{{Hash: h, Author: "Ada", Subject: "work"}}, Truncated: true}
	f.reader.diff = model.CodeDiff{Files: []model.CodeDiffFile{{Path: "a.go", Status: model.CodeDiffModified, Added: 1}}}
	return f, b, h, mb
}

func TestRepoCode_Compare(t *testing.T) {
	f, b, h, mb := compareFixture()
	got, err := f.svc.Compare(context.Background(), f.user, f.repoID, "main", "topic")
	if err != nil {
		t.Fatal(err)
	}
	r := f.reader
	if want := []string{"main", "topic"}; fmt.Sprint(r.revCalls) != fmt.Sprint(want) {
		t.Errorf("ResolveRev calls = %q, want %q", r.revCalls, want)
	}
	if r.mergeBaseArgs != [2]string{b, h} || r.commitArgs != [2]string{b, h} || r.diffArgs != [2]string{mb, h} {
		t.Errorf("merge base of %v, commits of %v, diff of %v; want (B, H), (B, H) and (MB, H)", r.mergeBaseArgs, r.commitArgs, r.diffArgs)
	}
	if got.Base != (RepoCodeRev{Ref: "main", Commit: b}) || got.Head != (RepoCodeRev{Ref: "topic", Commit: h}) || got.MergeBase != mb {
		t.Errorf("sides = %+v / %+v, merge base %q", got.Base, got.Head, got.MergeBase)
	}
	if fmt.Sprint(got.Commits) != fmt.Sprint(r.commits) || fmt.Sprint(got.Diff) != fmt.Sprint(r.diff) {
		t.Errorf("commits = %+v, diff = %+v; want the reader's", got.Commits, got.Diff)
	}
	if got.SyncedAt == nil || !got.SyncedAt.Equal(f.synced) {
		t.Errorf("SyncedAt = %v, want %v", got.SyncedAt, f.synced)
	}

	// A head given as a commit keeps no ref name.
	got, err = f.svc.Compare(context.Background(), f.user, f.repoID, "", h)
	if err != nil || got.Head != (RepoCodeRev{Commit: h}) {
		t.Errorf("Compare by commit = %+v, %v; want head %s with no ref", got, err, h)
	}
	if last := r.revCalls[len(r.revCalls)-2]; last != "" {
		t.Errorf("base passed as %q, want \"\" for the default branch", last)
	}
}

func TestRepoCode_Compare_NoMergeBase(t *testing.T) {
	f, _, _, _ := compareFixture()
	f.reader.mergeBase = ""
	_, err := f.svc.Compare(context.Background(), f.user, f.repoID, "main", "topic")
	wantKeyed(t, err, model.ErrConflict, "no_merge_base")
	if f.reader.commitCalls != 0 || f.reader.diffCalls != 0 {
		t.Errorf("commits read %d times and diff %d times, want neither", f.reader.commitCalls, f.reader.diffCalls)
	}
}

// A branch already merged into base compares as empty, not as an error.
func TestRepoCode_Compare_HeadAlreadyInBase(t *testing.T) {
	f, _, h, _ := compareFixture()
	f.reader.mergeBase = h
	f.reader.commits = model.CodeCommitList{Commits: []model.CodeCommit{}}
	f.reader.diff = model.CodeDiff{Files: []model.CodeDiffFile{}}
	got, err := f.svc.Compare(context.Background(), f.user, f.repoID, "main", "topic")
	if err != nil || got.MergeBase != h || len(got.Commits.Commits) != 0 || len(got.Diff.Files) != 0 {
		t.Errorf("Compare = %+v, %v; want merge base H with no commits or files", got, err)
	}
}

func TestRepoCode_Compare_AccessAndReadiness(t *testing.T) {
	f, _, _, _ := compareFixture()
	f.members.err = model.ErrNotFound
	_, err := f.svc.Compare(context.Background(), f.user, f.repoID, "main", "topic")
	if !errors.Is(err, model.ErrNotFound) {
		t.Errorf("no access: err = %v, want ErrNotFound", err)
	}
	if key, _ := model.ErrorKey(err); key != "" {
		t.Errorf("no access: key %q, want a bare not found", key)
	}
	if f.reader.calls != 0 {
		t.Error("reader called for a caller without access")
	}

	f, _, _, _ = compareFixture()
	f.mirrors.status[f.repoID] = model.SourceRepoMirror{Status: model.MirrorStatusPending}
	_, err = f.svc.Compare(context.Background(), f.user, f.repoID, "main", "topic")
	wantKeyed(t, err, model.ErrConflict, "mirror_not_ready")
	if f.reader.calls != 0 {
		t.Error("reader read although the mirror is not ready")
	}
}

func TestRepoCodeService_Compare_RefNotFoundNamesTheRevision(t *testing.T) {
	for _, tt := range []struct{ missing, revision string }{{"main", "base"}, {"topic", "head"}} {
		t.Run(tt.revision, func(t *testing.T) {
			f, _, _, _ := compareFixture()
			f.reader.revErrs = map[string]error{tt.missing: fmt.Errorf("resolving: %w", gitmirror.ErrRefNotFound)}
			_, err := f.svc.Compare(context.Background(), f.user, f.repoID, "main", "topic")
			wantKeyed(t, err, model.ErrNotFound, "ref_not_found")
			if _, params := model.ErrorKey(err); params["revision"] != tt.revision {
				t.Errorf("params = %v, want revision %q", params, tt.revision)
			}
		})
	}
}

// The tag wraps the mirror's keyed error: the message is its own, and
// errors.Is still finds it.
func TestWithRevision_WrapsTheKeyedError(t *testing.T) {
	notFound := mapRepoCodeError(fmt.Errorf("resolving: %w", gitmirror.ErrRefNotFound))
	got := withRevision(notFound, "head")
	if !errors.Is(got, notFound) || !errors.Is(got, model.ErrNotFound) {
		t.Errorf("%v does not wrap the mirror's error", got)
	}
	if got.Error() != notFound.Error() {
		t.Errorf("message %q, want the mirror's %q", got.Error(), notFound.Error())
	}
	if key, params := model.ErrorKey(got); key != "ref_not_found" || params["revision"] != "head" {
		t.Errorf("key %q, params %v; want ref_not_found with revision head", key, params)
	}
	other := mapRepoCodeError(fmt.Errorf("resolving: %w", gitmirror.ErrInvalidRef))
	if withRevision(other, "head") != other {
		t.Error("an error that is not ref_not_found was changed")
	}
}

func TestRepoCode_Compare_ErrorMapping(t *testing.T) {
	for _, tt := range []struct {
		reader  error
		want    error
		wantKey string
	}{
		{gitmirror.ErrRefNotFound, model.ErrNotFound, "ref_not_found"},
		{gitmirror.ErrInvalidRef, model.ErrValidation, "invalid_ref"},
		{gitmirror.ErrBusy, model.ErrUnavailable, "mirror_busy"},
	} {
		wrapped := errors.Join(errors.New("detail"), tt.reader)
		for name, set := range map[string]func(r *rcReader){
			"ResolveRev": func(r *rcReader) { r.revE = wrapped },
			"MergeBase":  func(r *rcReader) { r.mergeBaseE = wrapped },
			"Commits":    func(r *rcReader) { r.commitsE = wrapped },
			"Diff":       func(r *rcReader) { r.diffE = wrapped },
		} {
			t.Run(tt.wantKey+"/"+name, func(t *testing.T) {
				f, _, _, _ := compareFixture()
				set(f.reader)
				_, err := f.svc.Compare(context.Background(), f.user, f.repoID, "main", "topic")
				wantKeyed(t, err, tt.want, tt.wantKey)
			})
		}
	}
}
