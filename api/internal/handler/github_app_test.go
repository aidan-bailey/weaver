package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
	"github.com/aidan-bailey/weaver/internal/vcs"
	ghapp "github.com/aidan-bailey/weaver/internal/vcs/github/app"
)

type gaHFakeInstallations struct {
	byID   map[uuid.UUID]*model.GitHubInstallation
	grants map[[2]uuid.UUID]bool
}

func (f *gaHFakeInstallations) Upsert(_ context.Context, inst *model.GitHubInstallation) error {
	for id, e := range f.byID {
		if e.InstallationID == inst.InstallationID {
			inst.ID = id
		}
	}
	cp := *inst
	f.byID[inst.ID] = &cp
	return nil
}
func (f *gaHFakeInstallations) MarkRemovedExcept(context.Context, []int64, time.Time) error {
	return nil
}
func (f *gaHFakeInstallations) GetByID(_ context.Context, id uuid.UUID) (*model.GitHubInstallation, error) {
	if e, ok := f.byID[id]; ok {
		return e, nil
	}
	return nil, model.ErrNotFound
}
func (f *gaHFakeInstallations) List(context.Context) ([]model.GitHubInstallation, error) {
	out := []model.GitHubInstallation{}
	for _, e := range f.byID {
		out = append(out, *e)
	}
	return out, nil
}
func (f *gaHFakeInstallations) Grant(_ context.Context, ns, inst, _ uuid.UUID) (bool, error) {
	k := [2]uuid.UUID{ns, inst}
	created := !f.grants[k]
	f.grants[k] = true
	return created, nil
}
func (f *gaHFakeInstallations) Revoke(_ context.Context, ns, inst uuid.UUID) (bool, error) {
	k := [2]uuid.UUID{ns, inst}
	had := f.grants[k]
	delete(f.grants, k)
	return had, nil
}
func (f *gaHFakeInstallations) ListGrants(context.Context) ([]model.GitHubInstallationGrant, error) {
	out := []model.GitHubInstallationGrant{}
	for k := range f.grants {
		out = append(out, model.GitHubInstallationGrant{NamespaceID: k[0], InstallationID: k[1], Slug: "acme", DisplayName: "Acme"})
	}
	return out, nil
}
func (f *gaHFakeInstallations) ListActiveForNamespace(_ context.Context, ns uuid.UUID) ([]model.GitHubInstallation, error) {
	out := []model.GitHubInstallation{}
	for k := range f.grants {
		if e := f.byID[k[1]]; k[0] == ns && e.Status == model.GitHubInstallationActive {
			out = append(out, *e)
		}
	}
	return out, nil
}

func (f *gaHFakeInstallations) ListActiveLoginsForNamespaces(_ context.Context, ids []uuid.UUID) (map[uuid.UUID][]string, error) {
	out := map[uuid.UUID][]string{}
	for k := range f.grants {
		if e := f.byID[k[1]]; e.Status == model.GitHubInstallationActive && slices.Contains(ids, k[0]) {
			out[k[0]] = append(out[k[0]], e.AccountLogin)
		}
	}
	return out, nil
}

// ListGitHubWithoutTokenByOwner makes srFakeCatalog satisfy service.GitHubAppSourceRepos.
func (f *srFakeCatalog) ListGitHubWithoutTokenByOwner(_ context.Context, nsID uuid.UUID, owner string) ([]model.SourceRepo, error) {
	var out []model.SourceRepo
	for id, r := range f.repos {
		o, ok := vcs.GitHubOwner(r.URL)
		if !f.deleted[id] && r.NamespaceID == nsID && !r.HasToken() && ok && strings.EqualFold(o, owner) {
			out = append(out, *r)
		}
	}
	return out, nil
}

type gaHFakeClient struct {
	repos    []ghapp.Repo
	reposErr error
}

func (c *gaHFakeClient) ListInstallations(context.Context) ([]ghapp.Installation, bool, error) {
	return []ghapp.Installation{{ID: 5, AccountLogin: "acme", AccountType: "Organization", RepositorySelection: "all"}}, true, nil
}
func (c *gaHFakeClient) ListInstallationRepos(context.Context, int64) ([]ghapp.Repo, bool, error) {
	return c.repos, false, c.reposErr
}

type gaHandlerEnv struct {
	h             *GitHubAppHandler
	installations *gaHFakeInstallations
	client        *gaHFakeClient
	nsMembers     *srFakeNSMembers
	ns            *model.Namespace
	publisher     *srFakePublisher
}

func newGAHandlerEnv(t *testing.T, configured bool) *gaHandlerEnv {
	t.Helper()
	e := &gaHandlerEnv{
		installations: &gaHFakeInstallations{byID: map[uuid.UUID]*model.GitHubInstallation{}, grants: map[[2]uuid.UUID]bool{}},
		client:        &gaHFakeClient{},
		nsMembers:     &srFakeNSMembers{roles: map[[2]uuid.UUID]string{}},
		ns:            &model.Namespace{ID: uuid.New(), Slug: "acme", DisplayName: "Acme"},
		publisher:     &srFakePublisher{},
	}
	deps := service.GitHubAppDeps{
		Installations: e.installations,
		Repos:         newSRFakeCatalog(),
		Namespaces:    &srFakeNamespaces{bySlug: map[string]*model.Namespace{"acme": e.ns}},
		NSMembers:     e.nsMembers,
		Slug:          "weaver-test",
	}
	if configured {
		deps.Client = e.client
	}
	svc := service.NewGitHubAppService(deps)
	svc.SetPublisher(e.publisher)
	e.h = NewGitHubAppHandler(svc)
	return e
}

func (e *gaHandlerEnv) seed(status string) *model.GitHubInstallation {
	inst := &model.GitHubInstallation{ID: uuid.New(), InstallationID: 5, AccountLogin: "acme",
		AccountType: "Organization", RepositorySelection: "all", Status: status}
	e.installations.byID[inst.ID] = inst
	return inst
}

func gaAdmin() *model.AuthInfo {
	return &model.AuthInfo{UserID: uuid.New(), Email: "a@test.com", GlobalRole: model.RoleAdmin}
}

func gaUser() *model.AuthInfo {
	return &model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser}
}

func gaErrorKey(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var resp struct {
		Error struct {
			Key string `json:"error_key"`
		} `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	return resp.Error.Key
}

func TestGitHubAppHandler_AdminGetAndReconcile(t *testing.T) {
	e := newGAHandlerEnv(t, true)

	w := httptest.NewRecorder()
	e.h.AdminGet(w, srRequest(http.MethodGet, "/admin/github-app", "", gaUser(), nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("non-admin status = %d", w.Code)
	}

	w = httptest.NewRecorder()
	e.h.AdminReconcile(w, srRequest(http.MethodPost, "/admin/github-app/installations/reconcile", "", gaAdmin(), nil))
	if w.Code != http.StatusOK {
		t.Fatalf("reconcile status = %d: %s", w.Code, w.Body.String())
	}
	var view model.GitHubAppView
	srData(t, w, &view)
	if !view.Configured || len(view.Installations) != 1 || view.Installations[0].AccountLogin != "acme" ||
		view.InstallURL != "https://github.com/apps/weaver-test/installations/new" {
		t.Fatalf("view = %+v", view)
	}

	w = httptest.NewRecorder()
	e.h.AdminGet(w, srRequest(http.MethodGet, "/admin/github-app", "", nil, nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", w.Code)
	}
}

func TestGitHubAppHandler_ReconcileNotConfigured(t *testing.T) {
	e := newGAHandlerEnv(t, false)
	w := httptest.NewRecorder()
	e.h.AdminReconcile(w, srRequest(http.MethodPost, "/admin/github-app/installations/reconcile", "", gaAdmin(), nil))
	if w.Code != http.StatusBadRequest || gaErrorKey(t, w) != "github_app_not_configured" {
		t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
	}
}

func TestGitHubAppHandler_GrantRevoke(t *testing.T) {
	e := newGAHandlerEnv(t, true)
	active := e.seed(model.GitHubInstallationActive)
	params := map[string]string{"installationId": active.ID.String(), "slug": "acme"}

	w := httptest.NewRecorder()
	e.h.AdminGrant(w, srRequest(http.MethodPut, "/", "", gaAdmin(), params))
	if w.Code != http.StatusNoContent || !e.installations.grants[[2]uuid.UUID{e.ns.ID, active.ID}] {
		t.Fatalf("grant status = %d", w.Code)
	}

	w = httptest.NewRecorder()
	e.h.AdminRevoke(w, srRequest(http.MethodDelete, "/", "", gaAdmin(), params))
	if w.Code != http.StatusNoContent || e.installations.grants[[2]uuid.UUID{e.ns.ID, active.ID}] {
		t.Fatalf("revoke status = %d", w.Code)
	}

	for name, tc := range map[string]struct {
		params map[string]string
		info   *model.AuthInfo
		status int
		key    string
	}{
		"non-admin":         {params, gaUser(), http.StatusForbidden, ""},
		"bad id":            {map[string]string{"installationId": "x", "slug": "acme"}, gaAdmin(), http.StatusBadRequest, ""},
		"unknown id":        {map[string]string{"installationId": uuid.New().String(), "slug": "acme"}, gaAdmin(), http.StatusNotFound, ""},
		"unknown namespace": {map[string]string{"installationId": active.ID.String(), "slug": "nope"}, gaAdmin(), http.StatusNotFound, ""},
		"inactive":          {map[string]string{"installationId": e.seed(model.GitHubInstallationSuspended).ID.String(), "slug": "acme"}, gaAdmin(), http.StatusBadRequest, "github_app_installation_inactive"},
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			e.h.AdminGrant(w, srRequest(http.MethodPut, "/", "", tc.info, tc.params))
			if w.Code != tc.status || (tc.key != "" && gaErrorKey(t, w) != tc.key) {
				t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestGitHubAppHandler_NamespaceRoutes(t *testing.T) {
	e := newGAHandlerEnv(t, true)
	inst := e.seed(model.GitHubInstallationActive)
	e.installations.grants[[2]uuid.UUID{e.ns.ID, inst.ID}] = true
	e.client.repos = []ghapp.Repo{{FullName: "acme/api", HTMLURL: "https://github.com/acme/api", Private: true}}

	owner := gaUser()
	e.nsMembers.roles[[2]uuid.UUID{e.ns.ID, owner.UserID}] = model.NamespaceRoleOwner
	member := gaUser()
	e.nsMembers.roles[[2]uuid.UUID{e.ns.ID, member.UserID}] = model.NamespaceRoleMember

	w := httptest.NewRecorder()
	e.h.ListNamespaceInstallations(w, srRequest(http.MethodGet, "/", "", owner, map[string]string{"slug": "acme"}))
	var insts []model.GitHubInstallation
	srData(t, w, &insts)
	if w.Code != http.StatusOK || len(insts) != 1 || insts[0].ID != inst.ID {
		t.Fatalf("installations status = %d body = %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	e.h.ListNamespaceInstallations(w, srRequest(http.MethodGet, "/", "", member, map[string]string{"slug": "acme"}))
	if w.Code != http.StatusForbidden {
		t.Fatalf("member status = %d", w.Code)
	}

	repoParams := map[string]string{"slug": "acme", "installationId": inst.ID.String()}
	w = httptest.NewRecorder()
	e.h.ListInstallationRepos(w, srRequest(http.MethodGet, "/", "", owner, repoParams))
	var list model.GitHubAppRepoList
	srData(t, w, &list)
	if w.Code != http.StatusOK || len(list.Repositories) != 1 || !list.Repositories[0].Private {
		t.Fatalf("repos status = %d body = %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	e.h.ListInstallationRepos(w, srRequest(http.MethodGet, "/", "", owner,
		map[string]string{"slug": "acme", "installationId": uuid.New().String()}))
	if w.Code != http.StatusNotFound {
		t.Fatalf("ungranted status = %d", w.Code)
	}

	e.client.reposErr = vcs.ErrInstallationGone
	w = httptest.NewRecorder()
	e.h.ListInstallationRepos(w, srRequest(http.MethodGet, "/", "", owner, repoParams))
	if w.Code != http.StatusBadRequest || gaErrorKey(t, w) != "github_app_installation_unavailable" {
		t.Fatalf("gone status = %d body = %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	e.h.ListInstallationRepos(w, srRequest(http.MethodGet, "/", "", owner, map[string]string{"slug": "acme", "installationId": "x"}))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad id status = %d", w.Code)
	}
}

func TestGitHubAppHandler_UnauthenticatedAndRevokeErrors(t *testing.T) {
	e := newGAHandlerEnv(t, true)
	active := e.seed(model.GitHubInstallationActive)
	params := map[string]string{"installationId": active.ID.String(), "slug": "acme"}

	for name, fn := range map[string]http.HandlerFunc{
		"reconcile":     e.h.AdminReconcile,
		"grant":         e.h.AdminGrant,
		"revoke":        e.h.AdminRevoke,
		"installations": e.h.ListNamespaceInstallations,
		"repos":         e.h.ListInstallationRepos,
	} {
		w := httptest.NewRecorder()
		fn(w, srRequest(http.MethodGet, "/", "", nil, params))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, w.Code)
		}
	}

	for name, tc := range map[string]struct {
		params map[string]string
		info   *model.AuthInfo
		status int
	}{
		"non-admin":  {params, gaUser(), http.StatusForbidden},
		"bad id":     {map[string]string{"installationId": "x", "slug": "acme"}, gaAdmin(), http.StatusBadRequest},
		"unknown id": {map[string]string{"installationId": uuid.New().String(), "slug": "acme"}, gaAdmin(), http.StatusNotFound},
	} {
		w := httptest.NewRecorder()
		e.h.AdminRevoke(w, srRequest(http.MethodDelete, "/", "", tc.info, tc.params))
		if w.Code != tc.status {
			t.Errorf("revoke %s: status = %d, want %d", name, w.Code, tc.status)
		}
	}
}

func TestGitHubAppHandler_TransientGitHubErrorIs500(t *testing.T) {
	e := newGAHandlerEnv(t, true)
	inst := e.seed(model.GitHubInstallationActive)
	e.installations.grants[[2]uuid.UUID{e.ns.ID, inst.ID}] = true
	e.client.reposErr = errors.New("timeout")

	w := httptest.NewRecorder()
	e.h.ListInstallationRepos(w, srRequest(http.MethodGet, "/", "", gaAdmin(),
		map[string]string{"slug": "acme", "installationId": inst.ID.String()}))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", w.Code)
	}
}
