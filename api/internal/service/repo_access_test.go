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

// writeAccessFake adds the write check to rcProjectAccess.
type writeAccessFake struct {
	rcProjectAccess
	write      bool
	writeErr   error
	writeCalls int
}

func (f *writeAccessFake) UserHasProjectWriteAccess(_ context.Context, _, _ uuid.UUID) (bool, error) {
	f.writeCalls++
	return f.write, f.writeErr
}

func TestResolveRepoWriteAccess(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name       string
		info       *model.AuthInfo
		inNS       bool
		read       bool
		write      bool
		writeErr   error
		wantRepo   bool
		wantWrite  bool
		wantErr    error // matched with errors.Is
		wantBare   bool  // err must be exactly model.ErrNotFound
		wantWCalls int
		missing    bool // the lookup finds no repository: none has the ID, or it is soft-deleted
	}{
		{name: "system admin", info: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}, wantRepo: true, wantWrite: true},
		{name: "namespace member", info: plainUser(), inNS: true, wantRepo: true, wantWrite: true},
		{name: "project member with write", info: plainUser(), read: true, write: true, wantRepo: true, wantWrite: true, wantWCalls: 1},
		{name: "project viewer", info: plainUser(), read: true, write: false, wantRepo: true, wantWrite: false, wantWCalls: 1},
		{name: "stranger", info: plainUser(), wantBare: true},
		{name: "system key", info: &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeSystem}, wantBare: true},
		{name: "write query fails", info: plainUser(), read: true, writeErr: boom, wantErr: boom, wantWCalls: 1},
		// SourceRepoRepository.GetByID reads only rows with no deleted_at, so a
		// soft-deleted repository reaches the service as the same
		// model.ErrNotFound a missing one does, before any role is looked at.
		{name: "soft-deleted, namespace member", info: plainUser(), inNS: true, missing: true, wantBare: true},
		{name: "soft-deleted, project member with write", info: plainUser(), read: true, write: true, missing: true, wantBare: true},
		{name: "soft-deleted, system admin", info: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}, missing: true, wantBare: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repos, members, _ := accessFakes()
			repoID := repos.repo.ID
			if !tt.inNS {
				members.member, members.err = nil, model.ErrNotFound
			}
			if tt.missing {
				repos.repo, repos.err = nil, model.ErrNotFound
			}
			access := &writeAccessFake{write: tt.write, writeErr: tt.writeErr}
			access.ok = tt.read
			repo, canWrite, err := resolveRepoWriteAccess(context.Background(), repos, members, access, tt.info, repoID)
			switch {
			case tt.wantBare:
				if err != model.ErrNotFound {
					t.Fatalf("err = %v, want bare model.ErrNotFound", err)
				}
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) || err == tt.wantErr {
					t.Fatalf("err = %v, want wrapped %v", err, tt.wantErr)
				}
			case err != nil:
				t.Fatalf("unexpected error %v", err)
			}
			if gotRepo := repo != nil; gotRepo != tt.wantRepo {
				t.Errorf("repo returned = %v, want %v", gotRepo, tt.wantRepo)
			}
			if canWrite != tt.wantWrite {
				t.Errorf("canWrite = %v, want %v", canWrite, tt.wantWrite)
			}
			if access.writeCalls != tt.wantWCalls {
				t.Errorf("write query ran %d times, want %d", access.writeCalls, tt.wantWCalls)
			}
			if tt.missing && (members.calls != 0 || access.calls != 0) {
				t.Errorf("a repository the lookup did not find had its access checked (%d membership, %d project)", members.calls, access.calls)
			}
		})
	}
}
