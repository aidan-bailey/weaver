package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

type rsReader struct {
	exists, layout bool

	local, upstream string
	tipsErr         error

	ahead, behind int
	abErr         error
	abArgs        [2]string // upstream, local
	abCalls       int

	commits     model.CodeCommitList
	commitsErr  error
	commitsArgs [2]string
	commitCalls int

	newCommits model.CodeCommitList
	newCount   int
	newErr     error
	newHead    string
	newCalls   int
	tipsBranch string
	tipsCalls  int
}

func (f *rsReader) Exists(uuid.UUID) bool    { return f.exists }
func (f *rsReader) HasLayout(uuid.UUID) bool { return f.layout }

func (f *rsReader) BranchTips(_ context.Context, _ uuid.UUID, branch string) (string, string, error) {
	f.tipsCalls++
	f.tipsBranch = branch
	return f.local, f.upstream, f.tipsErr
}

func (f *rsReader) AheadBehind(_ context.Context, _ uuid.UUID, upstream, local string) (int, int, error) {
	f.abCalls++
	f.abArgs = [2]string{upstream, local}
	return f.ahead, f.behind, f.abErr
}

func (f *rsReader) Commits(_ context.Context, _ uuid.UUID, base, head string) (model.CodeCommitList, error) {
	f.commitCalls++
	f.commitsArgs = [2]string{base, head}
	return f.commits, f.commitsErr
}

func (f *rsReader) NewBranchCommits(_ context.Context, _ uuid.UUID, head string) (model.CodeCommitList, int, error) {
	f.newCalls++
	f.newHead = head
	return f.newCommits, f.newCount, f.newErr
}

type rsStore struct {
	latest    *model.RepoSend
	latestErr error
	createErr error
	created   []*model.RepoSend

	// rereadName is the display name Latest gives a row Create made, as the
	// store's join does; rereadErr fails that read.
	rereadName string
	rereadErr  error
}

func (f *rsStore) Create(_ context.Context, s *model.RepoSend) error {
	if f.createErr != nil {
		return f.createErr
	}
	s.ID = uuid.New()
	f.created = append(f.created, s)
	return nil
}

func (f *rsStore) Latest(context.Context, uuid.UUID, string) (*model.RepoSend, error) {
	if n := len(f.created); n > 0 {
		if f.rereadErr != nil {
			return nil, f.rereadErr
		}
		row := *f.created[n-1]
		row.RequestedByName = f.rereadName
		return &row, nil
	}
	if f.latestErr != nil {
		return nil, f.latestErr
	}
	if f.latest == nil {
		return nil, model.ErrNotFound
	}
	return f.latest, nil
}

type rsInstallations struct {
	inst  *model.GitHubInstallation
	err   error
	owner string
	calls int
}

func (f *rsInstallations) FindActiveGrantedInstallation(_ context.Context, _ uuid.UUID, owner string) (*model.GitHubInstallation, error) {
	f.calls++
	f.owner = owner
	if f.err != nil {
		return nil, f.err
	}
	if f.inst == nil {
		return nil, model.ErrNotFound
	}
	return f.inst, nil
}

// rsFixture is a synced GitHub repository with a token, a branch "main" that is
// two commits ahead of GitHub's, and an owner of its namespace signed in with a
// browser session.
type rsFixture struct {
	repoID   uuid.UUID
	repo     *model.SourceRepo
	repos    *rcRepos
	members  *rcMembers
	access   *rcProjectAccess
	mirrors  *rcMirrors
	reader   *rsReader
	store    *rsStore
	insts    *rsInstallations
	info     *model.AuthInfo
	syncedAt time.Time
}

func rsHash(c string) string { return strings.Repeat(c, 40) }

func newRSFixture() *rsFixture {
	enc := "enc"
	f := &rsFixture{repoID: uuid.New(), syncedAt: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)}
	f.repo = &model.SourceRepo{
		ID: f.repoID, NamespaceID: uuid.New(), Provider: model.SourceRepoProviderGitHub,
		URL: "https://github.com/acme/api", TokenEnc: &enc,
	}
	f.repos = &rcRepos{repo: f.repo}
	f.members = &rcMembers{member: &model.NamespaceMember{Role: model.NamespaceRoleOwner}}
	f.access = &rcProjectAccess{}
	f.mirrors = &rcMirrors{status: map[uuid.UUID]model.SourceRepoMirror{
		f.repoID: {Status: model.MirrorStatusOK, LastSyncedAt: &f.syncedAt},
	}}
	f.reader = &rsReader{
		exists: true, layout: true,
		local: rsHash("a"), upstream: rsHash("b"), ahead: 2,
		commits: model.CodeCommitList{Commits: []model.CodeCommit{{Hash: rsHash("a")}, {Hash: rsHash("c")}}},
	}
	f.store = &rsStore{}
	f.info = &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	return f
}

func (f *rsFixture) svc() *RepoSendService {
	d := RepoSendDeps{
		Repos: f.repos, NamespaceMembers: f.members, ProjectAccess: f.access, Mirrors: f.mirrors,
		Sends: f.store,
	}
	if f.reader != nil {
		d.Reader = f.reader
	}
	if f.insts != nil {
		d.Installations = f.insts
	}
	return NewRepoSendService(d)
}

func (f *rsFixture) state(t *testing.T) *RepoSendState {
	t.Helper()
	st, err := f.svc().State(context.Background(), f.info, f.repoID, "main")
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	return st
}

func (f *rsFixture) input() RepoSendInput {
	u := f.reader.upstream
	in := RepoSendInput{Branch: "main", Commit: f.reader.local}
	if u != "" {
		in.UpstreamCommit = &u
	}
	return in
}

func rsCommits(n int) model.CodeCommitList {
	list := model.CodeCommitList{}
	for i := 0; i < n; i++ {
		list.Commits = append(list.Commits, model.CodeCommit{Hash: fmt.Sprintf("%040x", i+1)})
	}
	return list
}

func TestRepoSend_State_Relations(t *testing.T) {
	two := rsCommits(2)
	tests := []struct {
		name         string
		setup        func(f *rsFixture)
		wantRelation string
		wantUpstream string
		wantAhead    int
		wantBehind   int
		wantCommits  int
		wantTrunc    bool
		check        func(t *testing.T, f *rsFixture)
	}{
		{
			name: "new", wantRelation: model.SendRelationNew, wantAhead: 3, wantCommits: 3,
			setup: func(f *rsFixture) {
				f.reader.upstream = ""
				f.reader.newCommits, f.reader.newCount = rsCommits(3), 3
			},
			check: func(t *testing.T, f *rsFixture) {
				if f.reader.newHead != f.reader.local || f.reader.abCalls != 0 || f.reader.commitCalls != 0 {
					t.Errorf("new: NewBranchCommits head %q, AheadBehind calls %d, Commits calls %d", f.reader.newHead, f.reader.abCalls, f.reader.commitCalls)
				}
			},
		},
		{
			name: "same", wantRelation: model.SendRelationSame, wantUpstream: rsHash("a"),
			setup: func(f *rsFixture) { f.reader.upstream = f.reader.local },
			check: func(t *testing.T, f *rsFixture) {
				if f.reader.abCalls != 0 || f.reader.commitCalls != 0 {
					t.Errorf("same: AheadBehind %d, Commits %d calls, want none", f.reader.abCalls, f.reader.commitCalls)
				}
			},
		},
		{
			name: "ahead", wantRelation: model.SendRelationAhead, wantUpstream: rsHash("b"), wantAhead: 2, wantCommits: 2,
			setup: func(f *rsFixture) { f.reader.ahead, f.reader.behind, f.reader.commits = 2, 0, two },
			check: func(t *testing.T, f *rsFixture) {
				if f.reader.commitsArgs != [2]string{rsHash("b"), rsHash("a")} {
					t.Errorf("Commits(%v), want (U, L)", f.reader.commitsArgs)
				}
				if f.reader.abArgs != [2]string{rsHash("b"), rsHash("a")} {
					t.Errorf("AheadBehind(%v), want (U, L)", f.reader.abArgs)
				}
			},
		},
		{
			name: "behind", wantRelation: model.SendRelationBehind, wantUpstream: rsHash("b"), wantBehind: 2,
			setup: func(f *rsFixture) { f.reader.ahead, f.reader.behind = 0, 2 },
		},
		{
			name: "diverged", wantRelation: model.SendRelationDiverged, wantUpstream: rsHash("b"), wantAhead: 1, wantBehind: 1,
			setup: func(f *rsFixture) { f.reader.ahead, f.reader.behind = 1, 1 },
		},
		{
			name: "sixty ahead", wantRelation: model.SendRelationAhead, wantUpstream: rsHash("b"), wantAhead: 60, wantCommits: 50, wantTrunc: true,
			setup: func(f *rsFixture) { f.reader.ahead, f.reader.commits = 60, rsCommits(60) },
		},
		{
			name: "reader capped below the count", wantRelation: model.SendRelationAhead, wantUpstream: rsHash("b"), wantAhead: 500, wantCommits: 50, wantTrunc: true,
			setup: func(f *rsFixture) {
				f.reader.ahead = 500
				f.reader.commits = rsCommits(50)
				f.reader.commits.Truncated = true
			},
		},
		{
			name: "new branch of sixty", wantRelation: model.SendRelationNew, wantAhead: 60, wantCommits: 50, wantTrunc: true,
			setup: func(f *rsFixture) {
				f.reader.upstream = ""
				f.reader.newCommits, f.reader.newCount = rsCommits(60), 60
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newRSFixture()
			tc.setup(f)
			st := f.state(t)
			if st.Relation != tc.wantRelation || st.Commit != f.reader.local || st.UpstreamCommit != tc.wantUpstream {
				t.Errorf("relation %q commit %q upstream %q, want %q %q %q", st.Relation, st.Commit, st.UpstreamCommit, tc.wantRelation, f.reader.local, tc.wantUpstream)
			}
			if st.Ahead != tc.wantAhead || st.Behind != tc.wantBehind || len(st.Commits) != tc.wantCommits || st.CommitsTruncated != tc.wantTrunc {
				t.Errorf("ahead %d behind %d commits %d truncated %v, want %d %d %d %v",
					st.Ahead, st.Behind, len(st.Commits), st.CommitsTruncated, tc.wantAhead, tc.wantBehind, tc.wantCommits, tc.wantTrunc)
			}
			if st.Branch != "main" || st.SyncedAt == nil || !st.SyncedAt.Equal(f.syncedAt) {
				t.Errorf("branch %q synced at %v", st.Branch, st.SyncedAt)
			}
			if tc.check != nil {
				tc.check(t, f)
			}
		})
	}
}

func TestRepoSend_State_ReturnsLatestSend(t *testing.T) {
	f := newRSFixture()
	f.store.latest = &model.RepoSend{ID: uuid.New(), State: model.RepoSendFailed}
	st := f.state(t)
	if st.Send != f.store.latest {
		t.Errorf("Send = %v, want the latest send", st.Send)
	}
	if st.Blocked != "" {
		t.Errorf("a failed send blocks nothing; Blocked = %q", st.Blocked)
	}
}

func TestRepoSend_State_Blocked(t *testing.T) {
	emptyShape := func(t *testing.T, st *RepoSendState) {
		t.Helper()
		if st.Commit != "" || st.UpstreamCommit != "" || st.Relation != "" || st.Ahead != 0 || st.Behind != 0 || len(st.Commits) != 0 || st.CommitsTruncated {
			t.Errorf("a blocked state of this kind carries nothing about the branch, got %+v", st)
		}
	}
	tests := []struct {
		name  string
		setup func(f *rsFixture)
		want  string
		empty bool
		tips  bool // whether the branch's tips are read
	}{
		{name: "generic provider", empty: true,
			setup: func(f *rsFixture) { f.repo.Provider = model.SourceRepoProviderGeneric; f.repo.TokenEnc = nil },
			want:  model.SendErrProviderUnsupported},
		{name: "no mirror row", empty: true,
			setup: func(f *rsFixture) { f.mirrors.status = nil },
			want:  model.SendErrNotSynced},
		{name: "mirror status none", empty: true,
			setup: func(f *rsFixture) {
				f.mirrors.status[f.repoID] = model.SourceRepoMirror{Status: model.MirrorStatusNone}
			},
			want: model.SendErrNotSynced},
		{name: "never synced", empty: true,
			setup: func(f *rsFixture) {
				f.mirrors.status[f.repoID] = model.SourceRepoMirror{Status: model.MirrorStatusPending}
			},
			want: model.SendErrNotSynced},
		{name: "directory missing", empty: true,
			setup: func(f *rsFixture) { f.reader.exists = false },
			want:  model.SendErrNotSynced},
		{name: "no fork layout", empty: true,
			setup: func(f *rsFixture) { f.reader.layout = false },
			want:  model.SendErrNotSynced},
		{name: "directory vanished while reading", empty: true,
			setup: func(f *rsFixture) { f.reader.tipsErr = fmt.Errorf("reading: %w", gitmirror.ErrMirrorMissing) },
			want:  model.SendErrNotSynced},
		{name: "no token and no installation", tips: true,
			setup: func(f *rsFixture) { f.repo.TokenEnc = nil },
			want:  model.SendErrNoCredential},
		{name: "installation found", tips: true,
			setup: func(f *rsFixture) {
				f.repo.TokenEnc = nil
				f.insts = &rsInstallations{inst: &model.GitHubInstallation{}}
			},
			want: ""},
		{name: "installation lookup finds none", tips: true,
			setup: func(f *rsFixture) { f.repo.TokenEnc = nil; f.insts = &rsInstallations{} },
			want:  model.SendErrNoCredential},
		{name: "send pending", tips: true,
			setup: func(f *rsFixture) { f.store.latest = &model.RepoSend{State: model.RepoSendPending} },
			want:  model.SendErrInProgress},
		{name: "send sending", tips: true,
			setup: func(f *rsFixture) { f.store.latest = &model.RepoSend{State: model.RepoSendSending} },
			want:  model.SendErrInProgress},
		{name: "no credential beats in progress", tips: true,
			setup: func(f *rsFixture) {
				f.repo.TokenEnc = nil
				f.store.latest = &model.RepoSend{State: model.RepoSendPending}
			},
			want: model.SendErrNoCredential},
		{name: "in progress beats diverged", tips: true,
			setup: func(f *rsFixture) {
				f.reader.ahead, f.reader.behind = 1, 1
				f.store.latest = &model.RepoSend{State: model.RepoSendPending}
			},
			want: model.SendErrInProgress},
		{name: "diverged", tips: true,
			setup: func(f *rsFixture) { f.reader.ahead, f.reader.behind = 1, 1 },
			want:  model.SendErrDiverged},
		{name: "same", tips: true,
			setup: func(f *rsFixture) { f.reader.upstream = f.reader.local },
			want:  model.SendErrNothingToSend},
		{name: "behind", tips: true,
			setup: func(f *rsFixture) { f.reader.ahead, f.reader.behind = 0, 3 },
			want:  model.SendErrNothingToSend},
		{name: "ahead with a token", tips: true, setup: func(f *rsFixture) {}, want: ""},
		{name: "new with a token", tips: true,
			setup: func(f *rsFixture) {
				f.reader.upstream = ""
				f.reader.newCommits, f.reader.newCount = rsCommits(1), 1
			},
			want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newRSFixture()
			tc.setup(f)
			st := f.state(t)
			if st.Blocked != tc.want {
				t.Fatalf("Blocked = %q, want %q", st.Blocked, tc.want)
			}
			if tc.empty {
				emptyShape(t, st)
			} else if st.Relation == "" {
				t.Errorf("a state blocked at the credential or later still says how the branch stands")
			}
			if tc.tips != (f.reader.tipsCalls > 0) && !strings.Contains(tc.name, "vanished") {
				t.Errorf("tips read %d times, want read: %v", f.reader.tipsCalls, tc.tips)
			}
		})
	}
}

func TestRepoSend_State_InstallationLookup(t *testing.T) {
	t.Run("asked for the repository's owner", func(t *testing.T) {
		f := newRSFixture()
		f.repo.TokenEnc = nil
		f.insts = &rsInstallations{inst: &model.GitHubInstallation{}}
		f.state(t)
		if f.insts.owner != "acme" || f.insts.calls != 1 {
			t.Errorf("lookup for %q, %d calls; want acme once", f.insts.owner, f.insts.calls)
		}
	})
	t.Run("a token makes the lookup unnecessary", func(t *testing.T) {
		f := newRSFixture()
		f.insts = &rsInstallations{}
		f.state(t)
		if f.insts.calls != 0 {
			t.Errorf("%d installation lookups with a token present", f.insts.calls)
		}
	})
	t.Run("a failing lookup is an error, not no credential", func(t *testing.T) {
		f := newRSFixture()
		f.repo.TokenEnc = nil
		boom := errors.New("db down")
		f.insts = &rsInstallations{err: boom}
		_, err := f.svc().State(context.Background(), f.info, f.repoID, "main")
		if !errors.Is(err, boom) {
			t.Errorf("err = %v, want it to wrap the lookup's error", err)
		}
	})
	t.Run("an owner that is not a GitHub one has no installation", func(t *testing.T) {
		f := newRSFixture()
		f.repo.TokenEnc = nil
		f.repo.URL = "https://gitlab.com/acme/api"
		f.insts = &rsInstallations{inst: &model.GitHubInstallation{}}
		if got := f.state(t).Blocked; got != model.SendErrNoCredential {
			t.Errorf("Blocked = %q, want %q", got, model.SendErrNoCredential)
		}
		if f.insts.calls != 0 {
			t.Errorf("asked for an installation of a non-GitHub URL")
		}
	})
}

func TestRepoSend_State_MaySend(t *testing.T) {
	tests := []struct {
		name  string
		setup func(f *rsFixture)
		want  bool
	}{
		{"namespace owner", func(f *rsFixture) {}, true},
		{"namespace admin", func(f *rsFixture) { f.members.member.Role = model.NamespaceRoleAdmin }, true},
		{"system admin with a JWT", func(f *rsFixture) {
			f.info.GlobalRole = model.RoleAdmin
			f.members.member, f.members.err = nil, model.ErrNotFound
		}, true},
		{"namespace member", func(f *rsFixture) { f.members.member.Role = model.NamespaceRoleMember }, false},
		{"project member who is no namespace member", func(f *rsFixture) {
			f.members.member, f.members.err = nil, model.ErrNotFound
			f.access.ok = true
		}, false},
		{"owner with a user API key", func(f *rsFixture) { f.info.KeyType = model.KeyTypeUser }, false},
		{"system admin with a user API key", func(f *rsFixture) {
			f.info.GlobalRole = model.RoleAdmin
			f.info.KeyType = model.KeyTypeUser
		}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newRSFixture()
			tc.setup(f)
			if got := f.state(t).MaySend; got != tc.want {
				t.Errorf("MaySend = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRepoSend_State_Access(t *testing.T) {
	bare := func(t *testing.T, err error) {
		t.Helper()
		if !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
		if key, _ := model.ErrorKey(err); key != "" {
			t.Errorf("key = %q, want none", key)
		}
	}
	t.Run("a caller with no access", func(t *testing.T) {
		f := newRSFixture()
		f.members.member, f.members.err = nil, model.ErrNotFound
		_, err := f.svc().State(context.Background(), f.info, f.repoID, "main")
		bare(t, err)
	})
	t.Run("a missing repository", func(t *testing.T) {
		f := newRSFixture()
		f.repos.repo, f.repos.err = nil, model.ErrNotFound
		_, err := f.svc().State(context.Background(), f.info, f.repoID, "main")
		bare(t, err)
	})
	t.Run("a system key", func(t *testing.T) {
		f := newRSFixture()
		f.info.KeyType = model.KeyTypeSystem
		_, err := f.svc().State(context.Background(), f.info, f.repoID, "main")
		bare(t, err)
	})
	t.Run("hosting off", func(t *testing.T) {
		f := newRSFixture()
		f.reader = nil
		_, err := f.svc().State(context.Background(), f.info, f.repoID, "main")
		if !errors.Is(err, model.ErrUnavailable) {
			t.Fatalf("err = %v, want ErrUnavailable", err)
		}
		if key, _ := model.ErrorKey(err); key != "mirror_unavailable" {
			t.Errorf("key = %q, want mirror_unavailable", key)
		}
	})
	t.Run("a branch Weaver lacks", func(t *testing.T) {
		f := newRSFixture()
		f.reader.local = ""
		_, err := f.svc().State(context.Background(), f.info, f.repoID, "main")
		if !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
		if key, _ := model.ErrorKey(err); key != model.SendErrBranchNotFound {
			t.Errorf("key = %q, want %q", key, model.SendErrBranchNotFound)
		}
	})
	t.Run("a malformed branch", func(t *testing.T) {
		for _, branch := range []string{"", "a..b", "-x", "+main", "has space"} {
			f := newRSFixture()
			_, err := f.svc().State(context.Background(), f.info, f.repoID, branch)
			if !errors.Is(err, model.ErrValidation) {
				t.Errorf("branch %q: err = %v, want ErrValidation", branch, err)
			}
			if f.reader.tipsCalls != 0 {
				t.Errorf("branch %q reached the reader", branch)
			}
		}
	})
	t.Run("a malformed branch is checked after access", func(t *testing.T) {
		f := newRSFixture()
		f.members.member, f.members.err = nil, model.ErrNotFound
		_, err := f.svc().State(context.Background(), f.info, f.repoID, "a..b")
		bare(t, err)
	})
	t.Run("a reader failure is not hidden", func(t *testing.T) {
		f := newRSFixture()
		boom := errors.New("git broke")
		f.reader.tipsErr = boom
		_, err := f.svc().State(context.Background(), f.info, f.repoID, "main")
		if !errors.Is(err, boom) {
			t.Errorf("err = %v, want the reader's error", err)
		}
	})
	t.Run("a failing mirror status lookup", func(t *testing.T) {
		f := newRSFixture()
		f.mirrors.err = errors.New("db down")
		if _, err := f.svc().State(context.Background(), f.info, f.repoID, "main"); err == nil {
			t.Error("no error")
		}
	})
	t.Run("a failing latest send lookup", func(t *testing.T) {
		f := newRSFixture()
		f.store.latestErr = errors.New("db down")
		if _, err := f.svc().State(context.Background(), f.info, f.repoID, "main"); err == nil {
			t.Error("no error")
		}
	})
	t.Run("a reader error that names a ref maps to its key", func(t *testing.T) {
		f := newRSFixture()
		f.reader.abErr = fmt.Errorf("counting: %w", gitmirror.ErrRefNotFound)
		_, err := f.svc().State(context.Background(), f.info, f.repoID, "main")
		if !errors.Is(err, model.ErrNotFound) {
			t.Errorf("err = %v, want ErrNotFound", err)
		}
	})
}

// wantRefusal asserts err is the sentinel with the key, and that no send was created.
func wantRefusal(t *testing.T, f *rsFixture, err, sentinel error, key string) {
	t.Helper()
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want %v", err, sentinel)
	}
	if got, _ := model.ErrorKey(err); got != key {
		t.Errorf("key = %q, want %q", got, key)
	}
	if len(f.store.created) != 0 {
		t.Errorf("Create ran %d times on a refused request", len(f.store.created))
	}
}

func TestRepoSend_Request_Refusals(t *testing.T) {
	ctx := context.Background()
	t.Run("a user key is refused before anything is loaded", func(t *testing.T) {
		f := newRSFixture()
		f.info.KeyType = model.KeyTypeUser
		f.repos.err = errors.New("must not be read")
		_, err := f.svc().Request(ctx, f.info, f.repoID, f.input())
		wantRefusal(t, f, err, model.ErrForbidden, model.SendErrRequiresSignIn)
	})
	t.Run("a system key", func(t *testing.T) {
		f := newRSFixture()
		f.info.KeyType = model.KeyTypeSystem
		_, err := f.svc().Request(ctx, f.info, f.repoID, f.input())
		wantRefusal(t, f, err, model.ErrForbidden, model.SendErrRequiresSignIn)
	})
	t.Run("a namespace member", func(t *testing.T) {
		f := newRSFixture()
		f.members.member.Role = model.NamespaceRoleMember
		_, err := f.svc().Request(ctx, f.info, f.repoID, f.input())
		wantRefusal(t, f, err, model.ErrForbidden, "")
	})
	t.Run("a project member who is no namespace member", func(t *testing.T) {
		f := newRSFixture()
		f.members.member, f.members.err = nil, model.ErrNotFound
		f.access.ok = true
		_, err := f.svc().Request(ctx, f.info, f.repoID, f.input())
		wantRefusal(t, f, err, model.ErrForbidden, "")
	})
	t.Run("a non-reader", func(t *testing.T) {
		f := newRSFixture()
		f.members.member, f.members.err = nil, model.ErrNotFound
		_, err := f.svc().Request(ctx, f.info, f.repoID, f.input())
		wantRefusal(t, f, err, model.ErrNotFound, "")
	})
	t.Run("hosting off", func(t *testing.T) {
		f := newRSFixture()
		f.reader = nil
		_, err := f.svc().Request(ctx, f.info, f.repoID, RepoSendInput{Branch: "main", Commit: rsHash("a")})
		wantRefusal(t, f, err, model.ErrUnavailable, "mirror_unavailable")
	})

	conflicts := []struct {
		name  string
		setup func(f *rsFixture) RepoSendInput
		key   string
	}{
		{"provider", func(f *rsFixture) RepoSendInput {
			f.repo.Provider = model.SourceRepoProviderGeneric
			return f.input()
		}, model.SendErrProviderUnsupported},
		{"not synced", func(f *rsFixture) RepoSendInput { f.reader.layout = false; return f.input() }, model.SendErrNotSynced},
		{"no credential", func(f *rsFixture) RepoSendInput { f.repo.TokenEnc = nil; return f.input() }, model.SendErrNoCredential},
		{"in progress", func(f *rsFixture) RepoSendInput {
			f.store.latest = &model.RepoSend{State: model.RepoSendPending}
			return f.input()
		}, model.SendErrInProgress},
		{"branch moved", func(f *rsFixture) RepoSendInput {
			in := f.input()
			in.Commit = rsHash("d")
			return in
		}, model.SendErrBranchMoved},
		{"upstream moved", func(f *rsFixture) RepoSendInput {
			in := f.input()
			other := rsHash("d")
			in.UpstreamCommit = &other
			return in
		}, model.SendErrUpstreamMoved},
		{"upstream appeared since the caller saw none", func(f *rsFixture) RepoSendInput {
			in := f.input()
			in.UpstreamCommit = nil
			return in
		}, model.SendErrUpstreamMoved},
		{"upstream gone since the caller saw one", func(f *rsFixture) RepoSendInput {
			in := f.input()
			f.reader.upstream = ""
			f.reader.newCommits, f.reader.newCount = rsCommits(1), 1
			return in
		}, model.SendErrUpstreamMoved},
		{"diverged", func(f *rsFixture) RepoSendInput {
			f.reader.ahead, f.reader.behind = 1, 1
			return f.input()
		}, model.SendErrDiverged},
		{"nothing to send, same", func(f *rsFixture) RepoSendInput {
			f.reader.upstream = f.reader.local
			return f.input()
		}, model.SendErrNothingToSend},
		{"nothing to send, behind", func(f *rsFixture) RepoSendInput {
			f.reader.ahead, f.reader.behind = 0, 2
			return f.input()
		}, model.SendErrNothingToSend},
		{"branch gone in Weaver", func(f *rsFixture) RepoSendInput {
			in := f.input()
			f.reader.local = ""
			return in
		}, model.SendErrBranchMoved},
	}
	for _, tc := range conflicts {
		t.Run(tc.name, func(t *testing.T) {
			f := newRSFixture()
			in := tc.setup(f)
			_, err := f.svc().Request(ctx, f.info, f.repoID, in)
			wantRefusal(t, f, err, model.ErrConflict, tc.key)
		})
	}

	t.Run("the table's order", func(t *testing.T) {
		// Everything is wrong at once; each fix reveals the next refusal.
		f := newRSFixture()
		f.repo.Provider = model.SourceRepoProviderGeneric
		f.reader.layout = false
		f.repo.TokenEnc = nil
		f.store.latest = &model.RepoSend{State: model.RepoSendSending}
		other := rsHash("d")
		in := RepoSendInput{Branch: "main", Commit: other, UpstreamCommit: &other}
		f.reader.ahead, f.reader.behind = 1, 1
		steps := []struct {
			fix func()
			key string
		}{
			{func() {}, model.SendErrProviderUnsupported},
			{func() { f.repo.Provider = model.SourceRepoProviderGitHub }, model.SendErrNotSynced},
			{func() { f.reader.layout = true }, model.SendErrNoCredential},
			{func() { enc := "enc"; f.repo.TokenEnc = &enc }, model.SendErrInProgress},
			{func() { f.store.latest = nil }, model.SendErrBranchMoved},
			{func() { in.Commit = f.reader.local }, model.SendErrUpstreamMoved},
			{func() { u := f.reader.upstream; in.UpstreamCommit = &u }, model.SendErrDiverged},
		}
		for _, s := range steps {
			s.fix()
			_, err := f.svc().Request(ctx, f.info, f.repoID, in)
			wantRefusal(t, f, err, model.ErrConflict, s.key)
		}
	})

	t.Run("malformed input", func(t *testing.T) {
		upper := strings.ToUpper(rsHash("a"))
		short := rsHash("a")[:39]
		bad := []struct {
			name string
			in   func(f *rsFixture) RepoSendInput
		}{
			{"commit too short", func(f *rsFixture) RepoSendInput { in := f.input(); in.Commit = short; return in }},
			{"commit uppercase", func(f *rsFixture) RepoSendInput {
				in := f.input()
				in.Commit = strings.Replace(upper, "A", "a", 1)
				return in
			}},
			{"commit empty", func(f *rsFixture) RepoSendInput { in := f.input(); in.Commit = ""; return in }},
			{"commit a ref", func(f *rsFixture) RepoSendInput { in := f.input(); in.Commit = "main"; return in }},
			{"upstream commit malformed", func(f *rsFixture) RepoSendInput { in := f.input(); s := "xyz"; in.UpstreamCommit = &s; return in }},
			{"upstream commit empty", func(f *rsFixture) RepoSendInput { in := f.input(); s := ""; in.UpstreamCommit = &s; return in }},
			{"branch malformed", func(f *rsFixture) RepoSendInput { in := f.input(); in.Branch = "a..b"; return in }},
			{"branch force refspec", func(f *rsFixture) RepoSendInput { in := f.input(); in.Branch = "+main"; return in }},
		}
		for _, tc := range bad {
			f := newRSFixture()
			_, err := f.svc().Request(ctx, f.info, f.repoID, tc.in(f))
			if !errors.Is(err, model.ErrValidation) {
				t.Errorf("%s: err = %v, want ErrValidation", tc.name, err)
			}
			if len(f.store.created) != 0 {
				t.Errorf("%s: Create ran", tc.name)
			}
		}
	})
	t.Run("malformed input is checked after access", func(t *testing.T) {
		f := newRSFixture()
		f.members.member.Role = model.NamespaceRoleMember
		in := f.input()
		in.Commit = "nope"
		_, err := f.svc().Request(ctx, f.info, f.repoID, in)
		wantRefusal(t, f, err, model.ErrForbidden, "")
	})
}

func TestRepoSend_Request_Creates(t *testing.T) {
	ctx := context.Background()
	t.Run("ahead", func(t *testing.T) {
		f := newRSFixture()
		got, err := f.svc().Request(ctx, f.info, f.repoID, f.input())
		if err != nil {
			t.Fatal(err)
		}
		if len(f.store.created) != 1 || got.ID != f.store.created[0].ID {
			t.Fatalf("created %d sends, returned %+v", len(f.store.created), got)
		}
		if got.RepositoryID != f.repoID || got.Branch != "main" || got.Commit != rsHash("a") || got.State != model.RepoSendPending {
			t.Errorf("send = %+v", got)
		}
		if got.ExpectedUpstream == nil || *got.ExpectedUpstream != rsHash("b") {
			t.Errorf("ExpectedUpstream = %v, want U", got.ExpectedUpstream)
		}
		if got.RequestedBy == nil || *got.RequestedBy != f.info.UserID {
			t.Errorf("RequestedBy = %v, want the caller", got.RequestedBy)
		}
	})
	t.Run("the answer carries the requester's display name", func(t *testing.T) {
		f := newRSFixture()
		f.store.rereadName = "Ada Lovelace"
		got, err := f.svc().Request(ctx, f.info, f.repoID, f.input())
		if err != nil {
			t.Fatal(err)
		}
		if got.RequestedByName != "Ada Lovelace" {
			t.Errorf("RequestedByName = %q, want the name the store joins in", got.RequestedByName)
		}
	})
	t.Run("a failed re-read does not fail a recorded request", func(t *testing.T) {
		f := newRSFixture()
		f.store.rereadErr = errors.New("db blip")
		var logs bytes.Buffer
		got, err := f.svc().Request(zerolog.New(&logs).WithContext(ctx), f.info, f.repoID, f.input())
		if err != nil {
			t.Fatalf("err = %v, want the send that was recorded", err)
		}
		if got.ID != f.store.created[0].ID || got.State != model.RepoSendPending {
			t.Errorf("send = %+v, want the created row", got)
		}
		// The failure is not swallowed: it is logged at warn with the send's ID.
		if l := logs.String(); !strings.Contains(l, `"level":"warn"`) || !strings.Contains(l, "db blip") || !strings.Contains(l, got.ID.String()) {
			t.Errorf("log = %q, want a warning naming the error and the send", l)
		}
	})
	t.Run("new", func(t *testing.T) {
		f := newRSFixture()
		f.reader.upstream = ""
		f.reader.newCommits, f.reader.newCount = rsCommits(2), 2
		got, err := f.svc().Request(ctx, f.info, f.repoID, f.input())
		if err != nil {
			t.Fatal(err)
		}
		if got.ExpectedUpstream != nil {
			t.Errorf("ExpectedUpstream = %v, want nil for a new branch", *got.ExpectedUpstream)
		}
	})
	t.Run("a system admin with a JWT", func(t *testing.T) {
		f := newRSFixture()
		f.info.GlobalRole = model.RoleAdmin
		f.members.member, f.members.err = nil, model.ErrNotFound
		if _, err := f.svc().Request(ctx, f.info, f.repoID, f.input()); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a namespace admin", func(t *testing.T) {
		f := newRSFixture()
		f.members.member.Role = model.NamespaceRoleAdmin
		if _, err := f.svc().Request(ctx, f.info, f.repoID, f.input()); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("the race the index catches", func(t *testing.T) {
		f := newRSFixture()
		f.store.createErr = fmt.Errorf("creating send: %w", model.ErrConflict)
		_, err := f.svc().Request(ctx, f.info, f.repoID, f.input())
		wantRefusal(t, f, err, model.ErrConflict, model.SendErrInProgress)
	})
	t.Run("another Create failure is not hidden", func(t *testing.T) {
		f := newRSFixture()
		boom := errors.New("db down")
		f.store.createErr = boom
		_, err := f.svc().Request(ctx, f.info, f.repoID, f.input())
		if !errors.Is(err, boom) || errors.Is(err, model.ErrConflict) {
			t.Errorf("err = %v, want the store's error", err)
		}
	})
	t.Run("commits are not listed for a request", func(t *testing.T) {
		f := newRSFixture()
		if _, err := f.svc().Request(ctx, f.info, f.repoID, f.input()); err != nil {
			t.Fatal(err)
		}
		if f.reader.commitCalls != 0 || f.reader.newCalls != 0 {
			t.Errorf("Request listed commits (%d, %d)", f.reader.commitCalls, f.reader.newCalls)
		}
	})
}

// rsPullRequest is a pull request from weaver/feature into main, at Weaver's
// tip of the branch.
func rsPullRequest(f *rsFixture) *model.PullRequest {
	head := f.reader.local
	author := uuid.New()
	return &model.PullRequest{ID: uuid.New(), RepositoryID: f.repoID, HeadBranch: "weaver/feature", BaseBranch: "main", AuthorID: &author, HeadCommit: &head}
}

// The send for a pull request never pushes its base or the repository's
// default branch, whatever the stored row says.
func TestRepoSend_RequestForPullRequest_NeverSendsTheBase(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name  string
		setup func(f *rsFixture, pr *model.PullRequest)
		base  string // the base param of the refusal
	}{
		{"the head is the base", func(_ *rsFixture, pr *model.PullRequest) { pr.HeadBranch = "main" }, "main"},
		{"the head is the default branch", func(f *rsFixture, pr *model.PullRequest) {
			trunk := "trunk"
			f.repo.DefaultBranch = &trunk
			pr.HeadBranch = "trunk"
		}, "trunk"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newRSFixture()
			pr := rsPullRequest(f)
			tt.setup(f, pr)
			got, err := f.svc().RequestForPullRequest(ctx, f.repo, pr)
			if got != nil {
				t.Errorf("send = %+v, want none", got)
			}
			wantRefusal(t, f, err, model.ErrConflict, "pull_request_already_on_base")
			if _, params := model.ErrorKey(err); params["base"] != tt.base {
				t.Errorf("params = %v, want base %s", params, tt.base)
			}
			if f.reader.tipsCalls != 0 {
				t.Errorf("the branch was read %d times, want none", f.reader.tipsCalls)
			}
		})
	}
	t.Run("a default branch that is not the head sends", func(t *testing.T) {
		f := newRSFixture()
		trunk := "main"
		f.repo.DefaultBranch = &trunk
		if got, err := f.svc().RequestForPullRequest(ctx, f.repo, rsPullRequest(f)); err != nil || got == nil {
			t.Errorf("got %+v, %v; want a send", got, err)
		}
	})
}

func TestRepoSend_RequestForPullRequest_Creates(t *testing.T) {
	ctx := context.Background()
	t.Run("ahead", func(t *testing.T) {
		f := newRSFixture()
		pr := rsPullRequest(f)
		got, err := f.svc().RequestForPullRequest(ctx, f.repo, pr)
		if err != nil {
			t.Fatal(err)
		}
		if got == nil || len(f.store.created) != 1 || got.ID != f.store.created[0].ID {
			t.Fatalf("created %d sends, returned %+v", len(f.store.created), got)
		}
		if got.RepositoryID != f.repoID || got.Branch != "weaver/feature" || got.State != model.RepoSendPending {
			t.Errorf("send = %+v", got)
		}
		if got.PullRequestID == nil || *got.PullRequestID != pr.ID {
			t.Errorf("PullRequestID = %v, want %v", got.PullRequestID, pr.ID)
		}
		if got.RequestedBy == nil || *got.RequestedBy != *pr.AuthorID {
			t.Errorf("RequestedBy = %v, want the pull request's author", got.RequestedBy)
		}
		if got.Commit != *pr.HeadCommit {
			t.Errorf("Commit = %q, want %q", got.Commit, *pr.HeadCommit)
		}
		if got.ExpectedUpstream == nil || *got.ExpectedUpstream != rsHash("b") {
			t.Errorf("ExpectedUpstream = %v, want the upstream tip", got.ExpectedUpstream)
		}
		if f.reader.commitCalls != 0 || f.reader.newCalls != 0 {
			t.Errorf("listed commits (%d, %d)", f.reader.commitCalls, f.reader.newCalls)
		}
	})
	t.Run("new", func(t *testing.T) {
		f := newRSFixture()
		f.reader.upstream = ""
		got, err := f.svc().RequestForPullRequest(ctx, f.repo, rsPullRequest(f))
		if err != nil {
			t.Fatal(err)
		}
		if got == nil || got.ExpectedUpstream != nil {
			t.Errorf("send = %+v, want one with a nil ExpectedUpstream", got)
		}
	})
	t.Run("a pull request with no author sends as no one", func(t *testing.T) {
		f := newRSFixture()
		pr := rsPullRequest(f)
		pr.AuthorID = nil
		got, err := f.svc().RequestForPullRequest(ctx, f.repo, pr)
		if err != nil {
			t.Fatal(err)
		}
		if got.RequestedBy != nil {
			t.Errorf("RequestedBy = %v, want nil", got.RequestedBy)
		}
	})
	t.Run("a failed re-read does not fail a recorded request", func(t *testing.T) {
		f := newRSFixture()
		f.store.rereadErr = errors.New("db blip")
		got, err := f.svc().RequestForPullRequest(ctx, f.repo, rsPullRequest(f))
		if err != nil || got == nil || got.ID != f.store.created[0].ID {
			t.Fatalf("got %+v, %v; want the created row", got, err)
		}
	})
	t.Run("another Create failure is not hidden", func(t *testing.T) {
		f := newRSFixture()
		boom := errors.New("db down")
		f.store.createErr = boom
		got, err := f.svc().RequestForPullRequest(ctx, f.repo, rsPullRequest(f))
		if !errors.Is(err, boom) || got != nil {
			t.Errorf("got %+v, %v; want the store's error", got, err)
		}
	})
}

func TestRepoSend_RequestForPullRequest_KeepsEveryOtherRefusal(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name  string
		setup func(f *rsFixture, pr *model.PullRequest)
		key   string
	}{
		{"not a GitHub repository", func(f *rsFixture, _ *model.PullRequest) { f.repo.Provider = "gitlab" }, model.SendErrProviderUnsupported},
		{"not synced", func(f *rsFixture, _ *model.PullRequest) { f.mirrors.status = nil }, model.SendErrNotSynced},
		{"no credential", func(f *rsFixture, _ *model.PullRequest) { f.repo.TokenEnc = nil }, model.SendErrNoCredential},
		{"diverged", func(f *rsFixture, _ *model.PullRequest) { f.reader.ahead, f.reader.behind = 1, 1 }, model.SendErrDiverged},
		{"same", func(f *rsFixture, _ *model.PullRequest) { f.reader.upstream = f.reader.local }, model.SendErrNothingToSend},
		{"behind", func(f *rsFixture, _ *model.PullRequest) { f.reader.ahead, f.reader.behind = 0, 2 }, model.SendErrNothingToSend},
		{"Weaver's tip is not the stored head", func(f *rsFixture, pr *model.PullRequest) {
			other := rsHash("d")
			pr.HeadCommit = &other
		}, model.SendErrBranchMoved},
		{"the branch is gone", func(f *rsFixture, _ *model.PullRequest) { f.reader.local = "" }, model.SendErrBranchMoved},
		{"no stored head", func(f *rsFixture, pr *model.PullRequest) { pr.HeadCommit = nil }, model.SendErrBranchMoved},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRSFixture()
			pr := rsPullRequest(f)
			tt.setup(f, pr)
			got, err := f.svc().RequestForPullRequest(ctx, f.repo, pr)
			if got != nil {
				t.Errorf("send = %+v, want none", got)
			}
			wantRefusal(t, f, err, model.ErrConflict, tt.key)
		})
	}
	t.Run("mirroring is off", func(t *testing.T) {
		f := newRSFixture()
		pr := rsPullRequest(f)
		f.reader = nil
		_, err := f.svc().RequestForPullRequest(ctx, f.repo, pr)
		if !errors.Is(err, model.ErrUnavailable) {
			t.Errorf("err = %v, want ErrUnavailable", err)
		}
	})
	t.Run("a branch name the reader would refuse", func(t *testing.T) {
		f := newRSFixture()
		pr := rsPullRequest(f)
		pr.HeadBranch = "+main"
		_, err := f.svc().RequestForPullRequest(ctx, f.repo, pr)
		if !errors.Is(err, model.ErrValidation) {
			t.Errorf("err = %v, want ErrValidation", err)
		}
	})
}

func TestRepoSend_RequestForPullRequest_ActiveSendIsNotAnError(t *testing.T) {
	ctx := context.Background()
	for _, state := range []string{model.RepoSendPending, model.RepoSendSending} {
		t.Run("a "+state+" send", func(t *testing.T) {
			f := newRSFixture()
			f.store.latest = &model.RepoSend{ID: uuid.New(), State: state}
			got, err := f.svc().RequestForPullRequest(ctx, f.repo, rsPullRequest(f))
			if got != nil || err != nil {
				t.Errorf("got %+v, %v; want nil, nil", got, err)
			}
			if len(f.store.created) != 0 {
				t.Errorf("Create ran %d times", len(f.store.created))
			}
		})
	}
	t.Run("losing the unique-index race", func(t *testing.T) {
		f := newRSFixture()
		f.store.createErr = fmt.Errorf("creating send: %w", model.ErrConflict)
		got, err := f.svc().RequestForPullRequest(ctx, f.repo, rsPullRequest(f))
		if got != nil || err != nil {
			t.Errorf("got %+v, %v; want nil, nil", got, err)
		}
	})
}

// A pull request of another repository never sends this repository's branch.
func TestRepoSend_RequestForPullRequest_RefusesAnotherRepositorysPullRequest(t *testing.T) {
	f := newRSFixture()
	pr := rsPullRequest(f)
	pr.RepositoryID = uuid.New()
	got, err := f.svc().RequestForPullRequest(context.Background(), f.repo, pr)
	if err == nil || got != nil {
		t.Fatalf("got %+v, %v; want an error", got, err)
	}
	if key, _ := model.ErrorKey(err); key != "" {
		t.Errorf("err = %v carries key %q; want a plain error", err, key)
	}
	if len(f.store.created) != 0 {
		t.Errorf("Create ran %d times", len(f.store.created))
	}
}

// RequestForPullRequest takes no AuthInfo: no caller is checked.
func TestRepoSend_RequestForPullRequest_NeedsNoCaller(t *testing.T) {
	f := newRSFixture()
	f.members.member, f.members.err = nil, errors.New("must not be read")
	f.repos.err = errors.New("must not be read")
	got, err := f.svc().RequestForPullRequest(context.Background(), f.repo, rsPullRequest(f))
	if err != nil || got == nil {
		t.Fatalf("got %+v, %v; want a send", got, err)
	}
}

func TestRepoSend_Request_StillRefusesAKeyAndANonAdmin(t *testing.T) {
	ctx := context.Background()
	f := newRSFixture()
	f.info.KeyType = model.KeyTypeUser
	_, err := f.svc().Request(ctx, f.info, f.repoID, f.input())
	wantRefusal(t, f, err, model.ErrForbidden, model.SendErrRequiresSignIn)

	f = newRSFixture()
	f.members.member.Role = model.NamespaceRoleMember
	_, err = f.svc().Request(ctx, f.info, f.repoID, f.input())
	wantRefusal(t, f, err, model.ErrForbidden, "")
}

func TestRepoSend_Relation(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name     string
		setup    func(f *rsFixture)
		relation string
		blocked  string
	}{
		{"new", func(f *rsFixture) { f.reader.upstream = "" }, model.SendRelationNew, ""},
		{"ahead", func(f *rsFixture) {}, model.SendRelationAhead, ""},
		{"same", func(f *rsFixture) { f.reader.upstream = f.reader.local }, model.SendRelationSame, model.SendErrNothingToSend},
		{"behind", func(f *rsFixture) { f.reader.ahead, f.reader.behind = 0, 1 }, model.SendRelationBehind, model.SendErrNothingToSend},
		{"diverged", func(f *rsFixture) { f.reader.ahead, f.reader.behind = 1, 1 }, model.SendRelationDiverged, model.SendErrDiverged},
		{"a missing branch", func(f *rsFixture) { f.reader.local = "" }, "", ""},
		{"no credential", func(f *rsFixture) { f.repo.TokenEnc = nil }, model.SendRelationAhead, model.SendErrNoCredential},
		{"a send under way", func(f *rsFixture) {
			f.store.latest = &model.RepoSend{State: model.RepoSendPending}
		}, model.SendRelationAhead, model.SendErrInProgress},
		{"not synced", func(f *rsFixture) { f.mirrors.status = nil }, "", model.SendErrNotSynced},
		{"not a GitHub repository", func(f *rsFixture) { f.repo.Provider = "gitlab" }, "", model.SendErrProviderUnsupported},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRSFixture()
			tt.setup(f)
			relation, blocked, err := f.svc().Relation(ctx, f.repo, "main")
			if err != nil {
				t.Fatal(err)
			}
			if relation != tt.relation || blocked != tt.blocked {
				t.Errorf("relation, blocked = %q, %q; want %q, %q", relation, blocked, tt.relation, tt.blocked)
			}
		})
	}
	t.Run("a reader error is returned", func(t *testing.T) {
		f := newRSFixture()
		boom := errors.New("git down")
		f.reader.tipsErr = boom
		if _, _, err := f.svc().Relation(ctx, f.repo, "main"); !errors.Is(err, boom) {
			t.Errorf("err = %v, want the reader's", err)
		}
	})
	t.Run("a bad branch name", func(t *testing.T) {
		f := newRSFixture()
		if _, _, err := f.svc().Relation(ctx, f.repo, "+main"); !errors.Is(err, model.ErrValidation) {
			t.Errorf("err = %v, want ErrValidation", err)
		}
	})
	t.Run("mirroring is off", func(t *testing.T) {
		f := newRSFixture()
		f.reader = nil
		if _, _, err := f.svc().Relation(ctx, f.repo, "main"); !errors.Is(err, model.ErrUnavailable) {
			t.Errorf("err = %v, want ErrUnavailable", err)
		}
	})
}

func TestRepoSend_LatestSend(t *testing.T) {
	ctx := context.Background()
	t.Run("none", func(t *testing.T) {
		f := newRSFixture()
		got, err := f.svc().LatestSend(ctx, f.repoID, "main")
		if got != nil || err != nil {
			t.Errorf("got %+v, %v; want nil, nil", got, err)
		}
	})
	t.Run("the latest", func(t *testing.T) {
		f := newRSFixture()
		f.store.latest = &model.RepoSend{ID: uuid.New(), State: model.RepoSendFailed}
		got, err := f.svc().LatestSend(ctx, f.repoID, "main")
		if err != nil || got != f.store.latest {
			t.Errorf("got %+v, %v; want the store's row", got, err)
		}
	})
	t.Run("a store error", func(t *testing.T) {
		f := newRSFixture()
		boom := errors.New("db down")
		f.store.latestErr = boom
		if _, err := f.svc().LatestSend(ctx, f.repoID, "main"); !errors.Is(err, boom) {
			t.Errorf("err = %v, want the store's", err)
		}
	})
}
