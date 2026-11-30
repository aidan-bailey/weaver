package service

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	ghapp "github.com/aidan-bailey/weaver/internal/vcs/github/app"
)

// --- fakes ---

type gaFakeInstallations struct {
	byID   map[uuid.UUID]*model.GitHubInstallation
	grants map[[2]uuid.UUID]bool // {namespaceID, installationID}
	slugs  map[uuid.UUID][2]string
}

func newGAFakeInstallations() *gaFakeInstallations {
	return &gaFakeInstallations{byID: map[uuid.UUID]*model.GitHubInstallation{}, grants: map[[2]uuid.UUID]bool{}, slugs: map[uuid.UUID][2]string{}}
}

func (f *gaFakeInstallations) Upsert(_ context.Context, inst *model.GitHubInstallation) error {
	for id, e := range f.byID {
		if e.InstallationID == inst.InstallationID {
			inst.ID = id
		}
	}
	cp := *inst
	f.byID[inst.ID] = &cp
	return nil
}

func (f *gaFakeInstallations) MarkRemovedExcept(_ context.Context, keep []int64, at time.Time) error {
	kept := map[int64]bool{}
	for _, k := range keep {
		kept[k] = true
	}
	for _, e := range f.byID {
		if !kept[e.InstallationID] && e.Status != model.GitHubInstallationRemoved {
			e.Status, e.LastReconciledAt = model.GitHubInstallationRemoved, at
		}
	}
	return nil
}

func (f *gaFakeInstallations) GetByID(_ context.Context, id uuid.UUID) (*model.GitHubInstallation, error) {
	e, ok := f.byID[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	cp := *e
	return &cp, nil
}

func (f *gaFakeInstallations) List(_ context.Context) ([]model.GitHubInstallation, error) {
	out := []model.GitHubInstallation{}
	for _, e := range f.byID {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AccountLogin < out[j].AccountLogin })
	return out, nil
}

func (f *gaFakeInstallations) Grant(_ context.Context, nsID, instID, _ uuid.UUID) (bool, error) {
	key := [2]uuid.UUID{nsID, instID}
	if f.grants[key] {
		return false, nil
	}
	f.grants[key] = true
	return true, nil
}

func (f *gaFakeInstallations) Revoke(_ context.Context, nsID, instID uuid.UUID) (bool, error) {
	key := [2]uuid.UUID{nsID, instID}
	if !f.grants[key] {
		return false, nil
	}
	delete(f.grants, key)
	return true, nil
}

func (f *gaFakeInstallations) ListGrants(_ context.Context) ([]model.GitHubInstallationGrant, error) {
	out := []model.GitHubInstallationGrant{}
	for key := range f.grants {
		s := f.slugs[key[0]]
		out = append(out, model.GitHubInstallationGrant{NamespaceID: key[0], InstallationID: key[1], Slug: s[0], DisplayName: s[1]})
	}
	return out, nil
}

func (f *gaFakeInstallations) ListActiveForNamespace(_ context.Context, nsID uuid.UUID) ([]model.GitHubInstallation, error) {
	out := []model.GitHubInstallation{}
	for key := range f.grants {
		if e := f.byID[key[1]]; key[0] == nsID && e != nil && e.Status == model.GitHubInstallationActive {
			out = append(out, *e)
		}
	}
	return out, nil
}

// ListGitHubWithoutTokenByOwner makes srFakeCatalog satisfy GitHubAppSourceRepos.
func (f *srFakeCatalog) ListGitHubWithoutTokenByOwner(_ context.Context, nsID uuid.UUID, owner string) ([]model.SourceRepo, error) {
	var out []model.SourceRepo
	for id, r := range f.repos {
		o, ok := vcs.GitHubOwner(r.URL)
		if !f.deleted[id] && r.NamespaceID == nsID && r.Provider == model.SourceRepoProviderGitHub &&
			!r.HasToken() && ok && strings.EqualFold(o, owner) {
			out = append(out, *r)
		}
	}
	return out, nil
}

type gaFakeClient struct {
	installations []ghapp.Installation
	complete      bool
	listErr       error
	repos         []ghapp.Repo
	truncated     bool
	reposErr      error
	gotRepoInst   int64
}

func (c *gaFakeClient) ListInstallations(context.Context) ([]ghapp.Installation, bool, error) {
	return c.installations, c.complete, c.listErr
}

func (c *gaFakeClient) ListInstallationRepos(_ context.Context, id int64) ([]ghapp.Repo, bool, error) {
	c.gotRepoInst = id
	return c.repos, c.truncated, c.reposErr
}

// --- env ---

type gaTestEnv struct {
	svc           *GitHubAppService
	installations *gaFakeInstallations
	catalog       *srFakeCatalog
	client        *gaFakeClient
	publisher     *srFakePublisher
	nsMembers     *mockNamespaceMemberRepo
	ns            *model.Namespace
}

var gaNow = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

// newGATestEnv builds the service; configured=false leaves Client unset.
func newGATestEnv(t *testing.T, configured bool) *gaTestEnv {
	t.Helper()
	e := &gaTestEnv{installations: newGAFakeInstallations(), catalog: newSRFakeCatalog(),
		client: &gaFakeClient{complete: true}, publisher: &srFakePublisher{}, nsMembers: newMockNamespaceMemberRepo()}
	nsRepo := newMockNamespaceRepo()
	e.ns = &model.Namespace{ID: uuid.New(), Slug: "acme", DisplayName: "Acme"}
	nsRepo.Create(context.Background(), e.ns)
	e.installations.slugs[e.ns.ID] = [2]string{"acme", "Acme"}

	deps := GitHubAppDeps{Installations: e.installations, Repos: e.catalog, Namespaces: nsRepo,
		NSMembers: e.nsMembers, Slug: "weaver-test"}
	if configured {
		deps.Client = e.client
	}
	e.svc = NewGitHubAppService(deps)
	e.svc.now = func() time.Time { return gaNow }
	e.svc.SetPublisher(e.publisher)
	return e
}

func (e *gaTestEnv) seedInstallation(login, status string) *model.GitHubInstallation {
	inst := &model.GitHubInstallation{ID: uuid.New(), InstallationID: int64(len(e.installations.byID) + 100),
		AccountLogin: login, AccountType: "Organization", RepositorySelection: "all", Status: status}
	e.installations.byID[inst.ID] = inst
	return inst
}

func (e *gaTestEnv) seedRepo(url string, token bool) *model.SourceRepo {
	r := &model.SourceRepo{ID: uuid.New(), NamespaceID: e.ns.ID, Name: url, URL: url,
		Provider: model.SourceRepoProviderGitHub, SyncStatus: model.SourceRepoSyncOK}
	if token {
		enc := "enc(t)"
		r.TokenEnc = &enc
	}
	e.catalog.Create(context.Background(), r)
	return r
}

func (e *gaTestEnv) nsUser(role string) *model.AuthInfo {
	info := userAuthInfo()
	e.nsMembers.Add(context.Background(), &model.NamespaceMember{NamespaceID: e.ns.ID, UserID: info.UserID, Role: role})
	return info
}

// --- Reconcile ---

func TestReconcile_UpsertsAndMarksRemovedOnCompleteListing(t *testing.T) {
	e := newGATestEnv(t, true)
	gone := e.seedInstallation("old-org", model.GitHubInstallationActive)
	kept := e.seedInstallation("acme", model.GitHubInstallationActive)
	e.client.installations = []ghapp.Installation{
		{ID: kept.InstallationID, AccountLogin: "Acme", AccountType: "Organization", RepositorySelection: "selected"},
		{ID: 900, AccountLogin: "octo", AccountType: "User", RepositorySelection: "all", Suspended: true},
		{ID: 901, AccountLogin: "big-co", AccountType: "Enterprise", RepositorySelection: "all"},
	}

	if err := e.svc.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if got := e.installations.byID[kept.ID]; got.AccountLogin != "Acme" || got.RepositorySelection != "selected" ||
		got.Status != model.GitHubInstallationActive || !got.LastReconciledAt.Equal(gaNow) {
		t.Fatalf("kept = %+v", got)
	}
	if e.installations.byID[gone.ID].Status != model.GitHubInstallationRemoved {
		t.Fatalf("missing installation not marked removed")
	}
	var octo, enterprise bool
	for _, in := range e.installations.byID {
		octo = octo || (in.InstallationID == 900 && in.Status == model.GitHubInstallationSuspended)
		enterprise = enterprise || in.InstallationID == 901
	}
	if !octo || enterprise {
		t.Fatalf("octo suspended=%v, enterprise stored=%v", octo, enterprise)
	}
}

func TestReconcile_IncompleteListingRemovesNothing(t *testing.T) {
	e := newGATestEnv(t, true)
	inst := e.seedInstallation("acme", model.GitHubInstallationActive)
	e.client.complete = false
	if err := e.svc.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.installations.byID[inst.ID].Status != model.GitHubInstallationActive {
		t.Fatal("an incomplete listing must not mark installations removed")
	}
}

func TestReconcile_ErrorsAndNotConfigured(t *testing.T) {
	if err := newGATestEnv(t, false).svc.Reconcile(context.Background()); srErrKey(err) != "github_app_not_configured" {
		t.Fatalf("err = %v", err)
	}
	e := newGATestEnv(t, true)
	e.client.listErr = vcs.ErrAppAuth
	if err := e.svc.Reconcile(context.Background()); !errors.Is(err, vcs.ErrAppAuth) {
		t.Fatalf("err = %v", err)
	}
}

// --- Admin view and grants ---

func TestAdminView(t *testing.T) {
	e := newGATestEnv(t, true)
	inst := e.seedInstallation("acme", model.GitHubInstallationActive)
	e.installations.grants[[2]uuid.UUID{e.ns.ID, inst.ID}] = true

	if _, err := e.svc.AdminView(context.Background(), userAuthInfo()); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("non-admin err = %v", err)
	}
	v, err := e.svc.AdminView(context.Background(), adminAuthInfo())
	if err != nil {
		t.Fatal(err)
	}
	if !v.Configured || v.InstallURL != "https://github.com/apps/weaver-test/installations/new" ||
		len(v.Installations) != 1 || len(v.Installations[0].Namespaces) != 1 || v.Installations[0].Namespaces[0].Slug != "acme" {
		t.Fatalf("view = %+v", v)
	}

	nv, err := newGATestEnv(t, false).svc.AdminView(context.Background(), adminAuthInfo())
	if err != nil || nv.Configured || nv.InstallURL != "" || nv.Installations == nil {
		t.Fatalf("unconfigured view = %+v, %v", nv, err)
	}
}

func TestAdminReconcile(t *testing.T) {
	e := newGATestEnv(t, true)
	e.client.installations = []ghapp.Installation{{ID: 5, AccountLogin: "acme", AccountType: "Organization", RepositorySelection: "all"}}
	if _, err := e.svc.AdminReconcile(context.Background(), userAuthInfo()); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("non-admin err = %v", err)
	}
	v, err := e.svc.AdminReconcile(context.Background(), adminAuthInfo())
	if err != nil || len(v.Installations) != 1 {
		t.Fatalf("view = %+v, %v", v, err)
	}
}

func TestGrant_PublishesForMatchingTokenlessRepos(t *testing.T) {
	e := newGATestEnv(t, true)
	inst := e.seedInstallation("acme", model.GitHubInstallationActive)
	match := e.seedRepo("https://github.com/ACME/api", false)
	e.seedRepo("https://github.com/acme/web", true)   // has a token
	e.seedRepo("https://github.com/other/api", false) // other owner

	if err := e.svc.Grant(context.Background(), userAuthInfo(), inst.ID, "acme"); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("non-admin err = %v", err)
	}
	if err := e.svc.Grant(context.Background(), adminAuthInfo(), inst.ID, "acme"); err != nil {
		t.Fatalf("Grant: %v", err)
	}
	if len(e.publisher.payloads) != 1 || e.publisher.payloads[0].(model.RepositorySyncEvent).RepositoryID != match.ID ||
		e.publisher.subjects[0] != model.EventRepositorySync {
		t.Fatalf("published %v %v", e.publisher.subjects, e.publisher.payloads)
	}

	// Granting again changes nothing and publishes nothing.
	if err := e.svc.Grant(context.Background(), adminAuthInfo(), inst.ID, "acme"); err != nil {
		t.Fatal(err)
	}
	if len(e.publisher.payloads) != 1 {
		t.Fatalf("an existing grant published again: %v", e.publisher.payloads)
	}
}

func TestGrant_Errors(t *testing.T) {
	e := newGATestEnv(t, true)
	active := e.seedInstallation("acme", model.GitHubInstallationActive)
	suspended := e.seedInstallation("octo", model.GitHubInstallationSuspended)

	if err := e.svc.Grant(context.Background(), adminAuthInfo(), uuid.New(), "acme"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown installation err = %v", err)
	}
	if err := e.svc.Grant(context.Background(), adminAuthInfo(), active.ID, "nope"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown namespace err = %v", err)
	}
	if err := e.svc.Grant(context.Background(), adminAuthInfo(), suspended.ID, "acme"); srErrKey(err) != "github_app_installation_inactive" {
		t.Fatalf("inactive err = %v", err)
	}
}

func TestRevoke(t *testing.T) {
	e := newGATestEnv(t, true)
	inst := e.seedInstallation("acme", model.GitHubInstallationActive)
	e.seedRepo("https://github.com/acme/api", false)

	if err := e.svc.Revoke(context.Background(), userAuthInfo(), inst.ID, "acme"); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("non-admin err = %v", err)
	}
	// No grant yet: idempotent, nothing published.
	if err := e.svc.Revoke(context.Background(), adminAuthInfo(), inst.ID, "acme"); err != nil || len(e.publisher.payloads) != 0 {
		t.Fatalf("revoke without grant: %v, %v", err, e.publisher.payloads)
	}
	e.installations.grants[[2]uuid.UUID{e.ns.ID, inst.ID}] = true
	if err := e.svc.Revoke(context.Background(), adminAuthInfo(), inst.ID, "acme"); err != nil || len(e.publisher.payloads) != 1 {
		t.Fatalf("revoke: %v, %v", err, e.publisher.payloads)
	}
	if e.installations.grants[[2]uuid.UUID{e.ns.ID, inst.ID}] {
		t.Fatal("grant still present")
	}
}
