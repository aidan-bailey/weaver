package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// The fakes rcRepos, rcMembers and rcProjectAccess live in repo_code_test.go.

func accessFakes() (*rcRepos, *rcMembers, *rcProjectAccess) {
	repo := &model.SourceRepo{ID: uuid.New(), NamespaceID: uuid.New()}
	return &rcRepos{repo: repo}, &rcMembers{member: &model.NamespaceMember{}}, &rcProjectAccess{}
}

func plainUser() *model.AuthInfo {
	return &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
}

func TestResolveRepoAccess_Admin(t *testing.T) {
	repos, members, access := accessFakes()
	info := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}
	repo, reach, err := resolveRepoAccess(context.Background(), repos, members, access, info, repos.repo.ID)
	if err != nil || repo != repos.repo || reach != reachAdmin {
		t.Fatalf("got %v, %v, %v; want the repo, reachAdmin, nil", repo, reach, err)
	}
	if members.calls != 0 {
		t.Errorf("namespace membership checked %d times for an admin", members.calls)
	}
}

func TestResolveRepoAccess_NamespaceMember(t *testing.T) {
	repos, members, access := accessFakes()
	_, reach, err := resolveRepoAccess(context.Background(), repos, members, access, plainUser(), repos.repo.ID)
	if err != nil || reach != reachNamespace {
		t.Fatalf("got %v, %v; want reachNamespace, nil", reach, err)
	}
	if access.calls != 0 {
		t.Errorf("project access checked for a namespace member")
	}
}

func TestResolveRepoAccess_ProjectMember(t *testing.T) {
	repos, members, access := accessFakes()
	members.member, members.err = nil, model.ErrNotFound
	access.ok = true
	_, reach, err := resolveRepoAccess(context.Background(), repos, members, access, plainUser(), repos.repo.ID)
	if err != nil || reach != reachProject {
		t.Fatalf("got %v, %v; want reachProject, nil", reach, err)
	}
}

func TestResolveRepoAccess_Outsider(t *testing.T) {
	repos, members, access := accessFakes()
	members.member, members.err = nil, model.ErrNotFound
	_, _, err := resolveRepoAccess(context.Background(), repos, members, access, plainUser(), repos.repo.ID)
	if err != model.ErrNotFound {
		t.Fatalf("err = %v, want bare model.ErrNotFound", err)
	}
}

func TestResolveRepoAccess_SystemKey(t *testing.T) {
	repos, members, access := accessFakes()
	info := &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeSystem}
	_, _, err := resolveRepoAccess(context.Background(), repos, members, access, info, repos.repo.ID)
	if err != model.ErrNotFound {
		t.Fatalf("err = %v, want bare model.ErrNotFound", err)
	}
}

func TestResolveRepoAccess_DeletedRepo(t *testing.T) {
	repos, members, access := accessFakes()
	repos.repo, repos.err = nil, model.ErrNotFound
	_, _, err := resolveRepoAccess(context.Background(), repos, members, access, plainUser(), uuid.New())
	if err != model.ErrNotFound {
		t.Fatalf("err = %v, want bare model.ErrNotFound", err)
	}
}

func TestResolveRepoAccess_LookupErrorsWrapped(t *testing.T) {
	boom := errors.New("boom")
	repos, members, access := accessFakes()
	repos.repo, repos.err = nil, boom
	if _, _, err := resolveRepoAccess(context.Background(), repos, members, access, plainUser(), uuid.New()); !errors.Is(err, boom) || err == boom {
		t.Errorf("repo lookup: err = %v, want wrapped boom", err)
	}
	repos, members, access = accessFakes()
	members.member, members.err = nil, boom
	if _, _, err := resolveRepoAccess(context.Background(), repos, members, access, plainUser(), repos.repo.ID); !errors.Is(err, boom) {
		t.Errorf("membership: err = %v, want wrapped boom", err)
	}
	repos, members, access = accessFakes()
	members.member, members.err = nil, model.ErrNotFound
	access.err = boom
	if _, _, err := resolveRepoAccess(context.Background(), repos, members, access, plainUser(), repos.repo.ID); !errors.Is(err, boom) {
		t.Errorf("project access: err = %v, want wrapped boom", err)
	}
}
