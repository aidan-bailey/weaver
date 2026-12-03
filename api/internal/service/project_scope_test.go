package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func scoped(ns, key string) model.ScopedProject {
	return model.ScopedProject{
		ProjectID:     uuid.New(),
		ProjectKey:    key,
		ProjectName:   key + " project",
		NamespaceID:   uuid.NewSHA1(uuid.NameSpaceDNS, []byte(ns)),
		NamespaceSlug: ns,
		NamespaceName: ns,
	}
}

func scopeKeys(scope *model.ProjectScope) []string {
	var keys []string
	for _, p := range scope.Projects {
		keys = append(keys, p.NamespaceSlug+"/"+p.ProjectKey)
	}
	return keys
}

func requireKeys(t *testing.T, scope *model.ProjectScope, want ...string) {
	t.Helper()
	got := scopeKeys(scope)
	if len(got) != len(want) {
		t.Fatalf("scope = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("scope = %v, want %v", got, want)
		}
	}
}

func TestResolveScope_MemberUsesMemberQuery(t *testing.T) {
	s := newTestProjectSetup()
	s.projectRepo.scopeRows = []model.ScopedProject{scoped("default", "TF")}

	scope, err := s.svc.ResolveScope(context.Background(), userAuthInfo(), model.ScopeQuery{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if s.projectRepo.scopeAll == nil || *s.projectRepo.scopeAll {
		t.Fatalf("ListScope all = %v, want false", s.projectRepo.scopeAll)
	}
	if scope.AllProjects {
		t.Error("AllProjects = true for a non-admin")
	}
	requireKeys(t, scope, "default/TF")
}

func TestResolveScope_AdminWithoutHidePrefSeesAll(t *testing.T) {
	s := newTestProjectSetup()
	s.projectRepo.scopeRows = []model.ScopedProject{scoped("default", "TF")}

	scope, err := s.svc.ResolveScope(context.Background(), adminAuthInfo(), model.ScopeQuery{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if s.projectRepo.scopeAll == nil || !*s.projectRepo.scopeAll {
		t.Fatalf("ListScope all = %v, want true", s.projectRepo.scopeAll)
	}
	if !scope.AllProjects {
		t.Error("AllProjects = false for an admin without the hide preference")
	}
}

func TestResolveScope_AdminWithHidePrefSeesMembersOnly(t *testing.T) {
	s := newTestProjectSetup()
	admin := adminAuthInfo()
	s.userSettingRepo.settings[settingKey(admin.UserID, nil, "hide_non_member_projects")] = &model.UserSetting{
		UserID: admin.UserID,
		Key:    "hide_non_member_projects",
		Value:  json.RawMessage(`true`),
	}

	scope, err := s.svc.ResolveScope(context.Background(), admin, model.ScopeQuery{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if s.projectRepo.scopeAll == nil || *s.projectRepo.scopeAll {
		t.Fatalf("ListScope all = %v, want false", s.projectRepo.scopeAll)
	}
	if scope.AllProjects {
		t.Error("AllProjects = true for an admin who hides non-member projects")
	}
}

func TestResolveScope_NamespaceFilterNarrows(t *testing.T) {
	s := newTestProjectSetup()
	s.projectRepo.scopeRows = []model.ScopedProject{scoped("default", "TF"), scoped("personal", "ME")}

	scope, err := s.svc.ResolveScope(context.Background(), userAuthInfo(), model.ScopeQuery{Namespaces: []string{"personal"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	requireKeys(t, scope, "personal/ME")

	scope, err = s.svc.ResolveScope(context.Background(), userAuthInfo(), model.ScopeQuery{Namespaces: []string{"nope"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	requireKeys(t, scope)
}

func TestResolveScope_ProjectRefQualified(t *testing.T) {
	s := newTestProjectSetup()
	s.projectRepo.scopeRows = []model.ScopedProject{scoped("personal", "TF"), scoped("team", "TF")}

	scope, err := s.svc.ResolveScope(context.Background(), userAuthInfo(), model.ScopeQuery{Projects: []string{"team/TF"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	requireKeys(t, scope, "team/TF")
}

func TestResolveScope_BareKeyUniqueAccepted(t *testing.T) {
	s := newTestProjectSetup()
	s.projectRepo.scopeRows = []model.ScopedProject{scoped("default", "ADEVT"), scoped("default", "TF")}

	scope, err := s.svc.ResolveScope(context.Background(), userAuthInfo(), model.ScopeQuery{Projects: []string{"ADEVT"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	requireKeys(t, scope, "default/ADEVT")
}

func TestResolveScope_BareKeyAmbiguousRejected(t *testing.T) {
	s := newTestProjectSetup()
	s.projectRepo.scopeRows = []model.ScopedProject{scoped("personal", "TF"), scoped("team", "TF")}

	_, err := s.svc.ResolveScope(context.Background(), userAuthInfo(), model.ScopeQuery{Projects: []string{"TF"}})
	if !errors.Is(err, model.ErrValidation) {
		t.Fatalf("err = %v, want ErrValidation", err)
	}
	key, params := model.ErrorKey(err)
	if key != "project_ref_ambiguous" || params["key"] != "TF" {
		t.Errorf("key = %q params = %v, want project_ref_ambiguous with key TF", key, params)
	}
}

func TestResolveScope_NoProjectsEmpty(t *testing.T) {
	s := newTestProjectSetup()

	scope, err := s.svc.ResolveScope(context.Background(), userAuthInfo(), model.ScopeQuery{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if scope == nil || len(scope.Projects) != 0 {
		t.Fatalf("scope = %+v, want non-nil and empty", scope)
	}
}

func TestResolveScope_RepoErrorWrapped(t *testing.T) {
	s := newTestProjectSetup()
	boom := errors.New("boom")
	s.projectRepo.scopeErr = boom

	if _, err := s.svc.ResolveScope(context.Background(), userAuthInfo(), model.ScopeQuery{}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want it to wrap the repository error", err)
	}
}
