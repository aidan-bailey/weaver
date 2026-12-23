package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

type gitKeysFake struct {
	keys      map[string]*model.AuthInfo
	lookupErr map[string]error // a lookup that fails, not a refusal
	calls     []string
}

func (f *gitKeysFake) ValidateAPIKey(_ context.Context, key string) (*model.AuthInfo, error) {
	f.calls = append(f.calls, key)
	if info, ok := f.keys[key]; ok {
		return info, nil
	}
	if err, ok := f.lookupErr[key]; ok {
		return nil, err
	}
	return nil, model.ErrUnauthorized
}

type gitMirrorFake struct {
	exists, layout, writable bool
	layoutErr                error
	serveErr                 error
	served                   []gitmirror.ServeRequest
}

func (f *gitMirrorFake) Exists(uuid.UUID) bool { return f.exists }
func (f *gitMirrorFake) CheckLayout(uuid.UUID) (bool, error) {
	return f.layout && f.layoutErr == nil, f.layoutErr
}
func (f *gitMirrorFake) Writable(uuid.UUID) bool { return f.writable }
func (f *gitMirrorFake) Serve(_ context.Context, req gitmirror.ServeRequest) error {
	f.served = append(f.served, req)
	return f.serveErr
}

func basic(userPass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(userPass))
}

func wantGitError(t *testing.T, err error, status int, msg string) *GitError {
	t.Helper()
	var ge *GitError
	if !errors.As(err, &ge) {
		t.Fatalf("err = %v, want a *GitError", err)
	}
	if ge.Status != status || ge.Message != msg {
		t.Errorf("got %d %q, want %d %q", ge.Status, ge.Message, status, msg)
	}
	return ge
}

func TestGitService_Authenticate(t *testing.T) {
	good := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser, KeyType: model.KeyTypeUser}
	tests := []struct {
		name       string
		header     string
		want       *model.AuthInfo
		badKey     bool
		wantLookup bool
		lookupDown bool // the key lookup failed: 503, no challenge, not counted
	}{
		{name: "no header", header: ""},
		{name: "basic", header: basic("x:wvk_good"), want: good, wantLookup: true},
		{name: "basic empty username", header: basic(":wvk_good"), want: good, wantLookup: true},
		{name: "basic scheme in lower case", header: "basic " + base64.StdEncoding.EncodeToString([]byte("x:wvk_good")), want: good, wantLookup: true},
		{name: "bearer", header: "Bearer wvk_good", want: good, wantLookup: true},
		{name: "bearer scheme in upper case", header: "BEARER wvk_good", want: good, wantLookup: true},
		{name: "unknown key", header: basic("x:wvk_bad"), badKey: true, wantLookup: true},
		{name: "lookup fails", header: basic("x:wvk_down"), wantLookup: true, lookupDown: true},
		// A header that is not a credential at all guesses no key, so it is
		// refused without counting.
		{name: "bad base64", header: "Basic !!!"},
		{name: "no colon", header: basic("nocolon")},
		{name: "no credentials", header: "Basic "},
		{name: "empty key", header: basic("x:"), badKey: true},
		{name: "system key bearer", header: "Bearer wvks_system", badKey: true},
		{name: "system key basic", header: basic("x:wvks_system"), badKey: true},
		{name: "jwt", header: "Bearer eyJhbGciOiJIUzI1NiJ9.e30.sig", badKey: true},
		{name: "other scheme", header: "Digest abc", badKey: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keys := &gitKeysFake{
				keys:      map[string]*model.AuthInfo{"wvk_good": good},
				lookupErr: map[string]error{"wvk_down": errors.New("dial tcp: connection refused")},
			}
			svc := NewGitService(GitDeps{Keys: keys})
			info, err := svc.Authenticate(context.Background(), tt.header)
			switch {
			case tt.want != nil:
				if err != nil || info != tt.want {
					t.Fatalf("got %v, %v; want the key's AuthInfo", info, err)
				}
			case tt.lookupDown:
				ge := wantGitError(t, err, http.StatusServiceUnavailable, "Weaver could not check the API key, try again")
				if ge.Challenge || ge.BadKey {
					t.Errorf("Challenge = %v, BadKey = %v; want both false", ge.Challenge, ge.BadKey)
				}
				if strings.Contains(err.Error(), "wvk_") || strings.Contains(err.Error(), "refused") {
					t.Errorf("error %q carries the key or the cause", err.Error())
				}
			default:
				ge := wantGitError(t, err, http.StatusUnauthorized, "authentication required")
				if !ge.Challenge || ge.BadKey != tt.badKey {
					t.Errorf("Challenge = %v, BadKey = %v; want true, %v", ge.Challenge, ge.BadKey, tt.badKey)
				}
				if info != nil {
					t.Errorf("info = %v, want nil", info)
				}
				// The message and the error text never carry what was sent.
				for _, secret := range []string{"wvk_", "wvks_", "eyJ", "nocolon", "Digest"} {
					if strings.Contains(err.Error(), secret) {
						t.Errorf("error %q contains %q", err.Error(), secret)
					}
				}
			}
			if got := len(keys.calls) > 0; got != tt.wantLookup {
				t.Errorf("ValidateAPIKey called = %v (%v), want %v", got, keys.calls, tt.wantLookup)
			}
		})
	}
}

// A key lookup that failed answers 503 whatever the cause, but one that failed
// because the client hung up is not a fault of Weaver's, so it is logged below
// error.
func TestGitService_Authenticate_LookupFailureLogLevel(t *testing.T) {
	tests := []struct {
		name      string
		err       error
		wantLevel string
	}{
		{"a database error", errors.New("dial tcp: connection refused"), `"level":"error"`},
		{"the client hung up", fmt.Errorf("validating key: %w", context.Canceled), `"level":"debug"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keys := &gitKeysFake{lookupErr: map[string]error{"wvk_down": tt.err}}
			var logs strings.Builder
			ctx := zerolog.New(&logs).WithContext(context.Background())
			_, err := NewGitService(GitDeps{Keys: keys}).Authenticate(ctx, "Bearer wvk_down")
			wantGitError(t, err, http.StatusServiceUnavailable, "Weaver could not check the API key, try again")
			if !strings.Contains(logs.String(), tt.wantLevel) || !strings.Contains(logs.String(), "checking an API key failed") {
				t.Errorf("log = %s, want one line at %s", logs.String(), tt.wantLevel)
			}
		})
	}
}

func agentUser() *model.AuthInfo {
	info := plainUser()
	info.Kind = model.UserKindAgent
	return info
}

// gitFixture is a service over fakes where a plain user is a namespace member
// of the repository "My Repo", whose mirror is ready.
type gitFixture struct {
	repo    *model.SourceRepo
	repos   *rcRepos
	members *rcMembers
	access  *writeAccessFake
	mirrors *rcMirrors
	mirror  *gitMirrorFake
	deps    GitDeps
}

func newGitFixture() *gitFixture {
	repo := &model.SourceRepo{ID: uuid.New(), NamespaceID: uuid.New(), Name: "My Repo"}
	synced := time.Now()
	f := &gitFixture{
		repo:    repo,
		repos:   &rcRepos{repo: repo},
		members: &rcMembers{member: &model.NamespaceMember{}},
		access:  &writeAccessFake{},
		mirrors: &rcMirrors{status: map[uuid.UUID]model.SourceRepoMirror{
			repo.ID: {Status: model.MirrorStatusOK, LastSyncedAt: &synced},
		}},
		mirror: &gitMirrorFake{exists: true, layout: true, writable: true},
	}
	f.deps = GitDeps{
		Repos: f.repos, NamespaceMembers: f.members, ProjectAccess: f.access,
		Mirrors: f.mirrors, Mirror: f.mirror,
	}
	return f
}

// service builds the service from the fixture's dependencies as they are
// now, so a case changes them first and builds it after.
func (f *gitFixture) service() *GitService { return NewGitService(f.deps) }

func TestGitService_Open(t *testing.T) {
	const (
		notFound = "repository not found"
		readOnly = "this API key is read-only"
		viewer   = "you can read this repository but not push to it"
	)
	tests := []struct {
		name    string
		mutate  func(f *gitFixture) // runs before the service is built
		info    *model.AuthInfo
		push    bool
		status  int // 0 = nil error
		message string
	}{
		{name: "member clones", info: plainUser()},
		{name: "member pushes", info: plainUser(), push: true},
		{name: "stranger", info: plainUser(), status: 404, message: notFound,
			mutate: func(f *gitFixture) { f.members.member, f.members.err = nil, model.ErrNotFound }},
		{name: "viewer pushes", info: plainUser(), push: true, status: 403, message: viewer,
			mutate: func(f *gitFixture) {
				f.members.member, f.members.err = nil, model.ErrNotFound
				f.access.ok, f.access.write = true, false
			}},
		{name: "viewer clones", info: plainUser(),
			mutate: func(f *gitFixture) {
				f.members.member, f.members.err = nil, model.ErrNotFound
				f.access.ok, f.access.write = true, false
			}},
		{name: "read-only key pushes", info: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser, Permissions: []string{model.PermissionRead}},
			push: true, status: 403, message: readOnly},
		{name: "read-only key clones", info: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser, Permissions: []string{model.PermissionRead}}},
		{name: "read-only key of a viewer is told about the key first",
			info: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser, Permissions: []string{model.PermissionRead}},
			push: true, status: 403, message: readOnly,
			mutate: func(f *gitFixture) {
				f.members.member, f.members.err = nil, model.ErrNotFound
				f.access.ok, f.access.write = true, false
			}},
		{name: "hosting off", info: plainUser(), status: 503, message: "repository hosting is not available",
			mutate: func(f *gitFixture) { f.deps.Mirror = nil }},
		{name: "stranger while hosting is off", info: plainUser(), status: 404, message: notFound,
			mutate: func(f *gitFixture) {
				f.deps.Mirror = nil
				f.members.member, f.members.err = nil, model.ErrNotFound
			}},
		{name: "status none", info: plainUser(), status: 409,
			message: "this repository is not used by any project, so Weaver holds no copy of it",
			mutate: func(f *gitFixture) {
				f.mirrors.status[f.repo.ID] = model.SourceRepoMirror{Status: model.MirrorStatusNone}
			}},
		{name: "status absent", info: plainUser(), status: 409,
			message: "this repository is not used by any project, so Weaver holds no copy of it",
			mutate:  func(f *gitFixture) { f.mirrors.status = map[uuid.UUID]model.SourceRepoMirror{} }},
		{name: "never synced", info: plainUser(), status: 409, message: "Weaver's copy is not ready yet",
			mutate: func(f *gitFixture) {
				f.mirrors.status[f.repo.ID] = model.SourceRepoMirror{Status: model.MirrorStatusPending}
			}},
		{name: "copy missing on disk", info: plainUser(), status: 409, message: "Weaver's copy is not ready yet",
			mutate: func(f *gitFixture) { f.mirror.exists = false }},
		{name: "no layout, push", info: plainUser(), push: true, status: 409,
			message: "Weaver's copy is not ready for pushes yet; it converts at its next sync",
			mutate:  func(f *gitFixture) { f.mirror.layout = false }},
		{name: "no layout, clone", info: plainUser(),
			mutate: func(f *gitFixture) { f.mirror.layout = false }},
		{name: "unknown layout version, push", info: plainUser(), push: true, status: 409,
			message: "Weaver's copy is in a layout this version of Weaver does not know, so it cannot take pushes",
			mutate: func(f *gitFixture) {
				f.mirror.layoutErr = fmt.Errorf("%w: weaver-layout holds \"3\"", gitmirror.ErrUnknownLayout)
			}},
		{name: "unknown layout version, clone", info: plainUser(),
			mutate: func(f *gitFixture) { f.mirror.layoutErr = gitmirror.ErrUnknownLayout }},
		{name: "read-only mount, push", info: plainUser(), push: true, status: 503,
			message: "the API's mirror mount is read-only",
			mutate:  func(f *gitFixture) { f.mirror.writable = false }},
		{name: "read-only mount, clone", info: plainUser(),
			mutate: func(f *gitFixture) { f.mirror.writable = false }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newGitFixture()
			if tt.mutate != nil {
				tt.mutate(f)
			}
			err := f.service().Open(context.Background(), tt.info, f.repo.ID, tt.push)
			if tt.status == 0 {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			ge := wantGitError(t, err, tt.status, tt.message)
			if ge.Challenge || ge.BadKey {
				t.Errorf("Challenge = %v, BadKey = %v; want both false", ge.Challenge, ge.BadKey)
			}
		})
	}
}

// An agent user's key pushes nowhere, and the answer is the same whatever its
// memberships and permissions would have allowed.
func TestGitOpen_AgentKey_PushRefused(t *testing.T) {
	viewerOnly := func(f *gitFixture) {
		f.members.member, f.members.err = nil, model.ErrNotFound
		f.access.ok, f.access.write = true, false
	}
	tests := []struct {
		name        string
		mutate      func(f *gitFixture)
		permissions []string
	}{
		{name: "with write access"},
		{name: "without write access", mutate: viewerOnly},
		{name: "a read-only key", permissions: []string{model.PermissionRead}},
		{name: "while hosting is off", mutate: func(f *gitFixture) { f.deps.Mirror = nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newGitFixture()
			if tt.mutate != nil {
				tt.mutate(f)
			}
			info := agentUser()
			info.Permissions = tt.permissions
			err := f.service().Open(context.Background(), info, f.repo.ID, true)
			wantGitError(t, err, http.StatusForbidden, "an agent's key can't push to Weaver yet")
		})
	}
}

// An agent user's key fetches what its memberships let it read, as a person's
// does.
func TestGitOpen_AgentKey_FetchAllowed(t *testing.T) {
	f := newGitFixture()
	if err := f.service().Open(context.Background(), agentUser(), f.repo.ID, false); err != nil {
		t.Fatalf("an agent member's fetch: err = %v, want nil", err)
	}

	f.members.member, f.members.err = nil, model.ErrNotFound
	f.access.ok = true
	if err := f.service().Open(context.Background(), agentUser(), f.repo.ID, false); err != nil {
		t.Fatalf("an agent project viewer's fetch: err = %v, want nil", err)
	}

	f.access.ok = false
	err := f.service().Open(context.Background(), agentUser(), f.repo.ID, false)
	wantGitError(t, err, http.StatusNotFound, "repository not found")
}

func TestGitService_Open_DependencyErrorsAreNotGitErrors(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name   string
		mutate func(f *gitFixture)
	}{
		{"repository lookup", func(f *gitFixture) { f.repos.repo, f.repos.err = nil, boom }},
		{"mirror status", func(f *gitFixture) { f.mirrors.err = boom }},
		{"layout file read", func(f *gitFixture) { f.mirror.layoutErr = boom }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newGitFixture()
			tt.mutate(f)
			err := f.service().Open(context.Background(), plainUser(), f.repo.ID, true)
			var ge *GitError
			if !errors.Is(err, boom) || errors.As(err, &ge) {
				t.Fatalf("err = %v, want boom wrapped and no GitError", err)
			}
		})
	}
}

func TestGitService_Serve_MapsBusy(t *testing.T) {
	f := newGitFixture()
	f.mirror.serveErr = gitmirror.ErrServeBusy
	err := f.service().Serve(context.Background(), gitmirror.ServeRequest{RepoID: f.repo.ID, Service: gitmirror.ServiceUploadPack})
	wantGitError(t, err, http.StatusServiceUnavailable, "Weaver's copy is busy, try again")
	if len(f.mirror.served) != 1 || f.mirror.served[0].RepoID != f.repo.ID {
		t.Errorf("mirror served %v, want the one request", f.mirror.served)
	}
}

func TestGitService_Serve_PassesOtherErrorsThroughWrapped(t *testing.T) {
	f := newGitFixture()
	boom := errors.New("git died")
	f.mirror.serveErr = boom
	err := f.service().Serve(context.Background(), gitmirror.ServeRequest{RepoID: f.repo.ID})
	var ge *GitError
	if !errors.Is(err, boom) || errors.As(err, &ge) {
		t.Fatalf("err = %v, want boom wrapped and no GitError", err)
	}
}

func TestGitService_Serve_HostingOff(t *testing.T) {
	f := newGitFixture()
	f.deps.Mirror = nil // a nil interface, as main.go leaves it when MIRROR_DIR is unset
	err := f.service().Serve(context.Background(), gitmirror.ServeRequest{RepoID: f.repo.ID, Service: gitmirror.ServiceUploadPack})
	wantGitError(t, err, http.StatusServiceUnavailable, "repository hosting is not available")
}

func TestGitService_Serve_Success(t *testing.T) {
	f := newGitFixture()
	if err := f.service().Serve(context.Background(), gitmirror.ServeRequest{RepoID: f.repo.ID}); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
}

func TestGitError_Error(t *testing.T) {
	e := &GitError{Status: 404, Message: "repository not found"}
	if e.Error() != "repository not found" {
		t.Errorf("Error() = %q", e.Error())
	}
}
