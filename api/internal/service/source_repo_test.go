package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// --- In-memory fakes for the source repository interfaces ---

type srFakeCatalog struct {
	repos   map[uuid.UUID]*model.SourceRepo
	deleted map[uuid.UUID]bool

	// ListAcross: repo -> linked projects, and the last call's arguments.
	links            map[uuid.UUID][]uuid.UUID
	acrossCalls      int
	acrossCatalogIDs []uuid.UUID
	acrossProjectIDs []uuid.UUID
}

func newSRFakeCatalog() *srFakeCatalog {
	return &srFakeCatalog{repos: map[uuid.UUID]*model.SourceRepo{}, deleted: map[uuid.UUID]bool{}}
}

func (f *srFakeCatalog) Create(_ context.Context, r *model.SourceRepo) error {
	for id, existing := range f.repos {
		if !f.deleted[id] && existing.NamespaceID == r.NamespaceID && strings.EqualFold(existing.URL, r.URL) {
			return model.ErrAlreadyExists
		}
	}
	r.CreatedAt, r.UpdatedAt = time.Now().UTC(), time.Now().UTC()
	cp := *r
	f.repos[r.ID] = &cp
	return nil
}

func (f *srFakeCatalog) GetByID(_ context.Context, id uuid.UUID) (*model.SourceRepo, error) {
	r, ok := f.repos[id]
	if !ok || f.deleted[id] {
		return nil, model.ErrNotFound
	}
	cp := *r
	return &cp, nil
}

func (f *srFakeCatalog) GetByNamespaceAndURL(_ context.Context, nsID uuid.UUID, url string) (*model.SourceRepo, error) {
	for id, r := range f.repos {
		if !f.deleted[id] && r.NamespaceID == nsID && strings.EqualFold(r.URL, url) {
			cp := *r
			return &cp, nil
		}
	}
	return nil, model.ErrNotFound
}

func (f *srFakeCatalog) ListByNamespace(_ context.Context, nsID uuid.UUID, includeArchived bool) ([]model.SourceRepo, error) {
	var out []model.SourceRepo
	for id, r := range f.repos {
		if f.deleted[id] || r.NamespaceID != nsID {
			continue
		}
		if !includeArchived && r.Archived != nil && *r.Archived {
			continue
		}
		out = append(out, *r)
	}
	return out, nil
}

// ListAcross records its arguments and returns the repositories of the
// catalog namespaces, plus those linked to one of projectIDs.
func (f *srFakeCatalog) ListAcross(_ context.Context, catalogNamespaceIDs, projectIDs []uuid.UUID, _ *uuid.UUID, _ int) ([]model.ScopedSourceRepo, bool, error) {
	f.acrossCalls++
	f.acrossCatalogIDs, f.acrossProjectIDs = catalogNamespaceIDs, projectIDs
	var out []model.ScopedSourceRepo
	for id, r := range f.repos {
		if f.deleted[id] {
			continue
		}
		var linked []uuid.UUID
		for _, pid := range f.links[id] {
			if slices.Contains(projectIDs, pid) {
				linked = append(linked, pid)
			}
		}
		if slices.Contains(catalogNamespaceIDs, r.NamespaceID) || len(linked) > 0 {
			out = append(out, model.ScopedSourceRepo{Repo: *r, LinkedProjectIDs: linked})
		}
	}
	return out, false, nil
}

func (f *srFakeCatalog) Update(_ context.Context, r *model.SourceRepo) error {
	if _, ok := f.repos[r.ID]; !ok || f.deleted[r.ID] {
		return model.ErrNotFound
	}
	cp := *r
	f.repos[r.ID] = &cp
	return nil
}

func (f *srFakeCatalog) SoftDelete(_ context.Context, id uuid.UUID) error {
	if _, ok := f.repos[id]; !ok || f.deleted[id] {
		return model.ErrNotFound
	}
	f.deleted[id] = true
	return nil
}

type srFakeAssignments struct {
	catalog *srFakeCatalog
	pairs   map[[2]uuid.UUID]bool // {projectID, repoID}

	// SetHome: the store it writes the home repository to, the error it
	// returns instead when set, and how often it was called.
	projects interface {
		GetByID(ctx context.Context, id uuid.UUID) (*model.Project, error)
	}
	setHomeErr   error
	setHomeCalls int
}

func newSRFakeAssignments(c *srFakeCatalog) *srFakeAssignments {
	return &srFakeAssignments{catalog: c, pairs: map[[2]uuid.UUID]bool{}}
}

func (f *srFakeAssignments) Assign(_ context.Context, projectID, repoID uuid.UUID) (bool, error) {
	key := [2]uuid.UUID{projectID, repoID}
	if f.pairs[key] {
		return false, nil
	}
	f.pairs[key] = true
	return true, nil
}

func (f *srFakeAssignments) Unassign(_ context.Context, projectID, repoID uuid.UUID) error {
	key := [2]uuid.UUID{projectID, repoID}
	if !f.pairs[key] {
		return model.ErrNotFound
	}
	delete(f.pairs, key)
	return nil
}

func (f *srFakeAssignments) IsAssigned(_ context.Context, projectID, repoID uuid.UUID) (bool, error) {
	return f.pairs[[2]uuid.UUID{projectID, repoID}] && !f.catalog.deleted[repoID], nil
}

func (f *srFakeAssignments) SetHome(ctx context.Context, projectID uuid.UUID, repoID *uuid.UUID) error {
	f.setHomeCalls++
	if f.setHomeErr != nil {
		return f.setHomeErr
	}
	if repoID != nil && !f.pairs[[2]uuid.UUID{projectID, *repoID}] {
		return model.ErrUnprocessable
	}
	p, err := f.projects.GetByID(ctx, projectID)
	if err != nil {
		return err
	}
	p.HomeSourceRepositoryID = repoID
	return nil
}

func (f *srFakeAssignments) ListByProject(_ context.Context, projectID uuid.UUID) ([]model.SourceRepo, error) {
	var out []model.SourceRepo
	for key := range f.pairs {
		if key[0] != projectID || f.catalog.deleted[key[1]] {
			continue
		}
		if r, ok := f.catalog.repos[key[1]]; ok {
			out = append(out, *r)
		}
	}
	return out, nil
}

type srFakeEncryptor struct{ err error }

func (f srFakeEncryptor) Encrypt(s string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return "enc(" + s + ")", nil
}

type srFakePublisher struct {
	subjects []string
	payloads []any
}

func (f *srFakePublisher) Publish(subject string, data any) error {
	f.subjects = append(f.subjects, subject)
	f.payloads = append(f.payloads, data)
	return nil
}

// srFakeLabelOps is RepoLabelOps over the fake catalog and assignments, with
// no labels of its own: it reports the clash, strips and item refs it is given.
type srFakeLabelOps struct {
	catalog     *srFakeCatalog
	assignments *srFakeAssignments
	clash       []string
	stripped    []model.StrippedLabel
	refs        []model.ItemRef
	err         error
	calls       []string
}

var _ RepoLabelOps = (*srFakeLabelOps)(nil)

func (f *srFakeLabelOps) AssignRepo(ctx context.Context, projectID, repoID uuid.UUID) (bool, []string, error) {
	f.calls = append(f.calls, "AssignRepo")
	if f.err != nil {
		return false, nil, f.err
	}
	if len(f.clash) > 0 {
		return false, f.clash, nil
	}
	created, err := f.assignments.Assign(ctx, projectID, repoID)
	return created, nil, err
}

func (f *srFakeLabelOps) UnassignRepo(ctx context.Context, projectID, repoID uuid.UUID) ([]model.StrippedLabel, error) {
	f.calls = append(f.calls, "UnassignRepo")
	if f.err != nil {
		return nil, f.err
	}
	if err := f.assignments.Unassign(ctx, projectID, repoID); err != nil {
		return nil, err
	}
	return f.stripped, nil
}

func (f *srFakeLabelOps) DeleteRepo(ctx context.Context, repoID uuid.UUID) ([]model.ItemRef, error) {
	f.calls = append(f.calls, "DeleteRepo")
	if f.err != nil {
		return nil, f.err
	}
	if err := f.catalog.SoftDelete(ctx, repoID); err != nil {
		return nil, err
	}
	return f.refs, nil
}

// srFakeStripRecorder records the strips it is asked to write events for.
type srFakeStripRecorder struct {
	infos    []*model.AuthInfo
	stripped [][]model.StrippedLabel
}

func (f *srFakeStripRecorder) RecordLabelsStripped(_ context.Context, info *model.AuthInfo, stripped []model.StrippedLabel) {
	f.infos = append(f.infos, info)
	f.stripped = append(f.stripped, stripped)
}

// --- Test environment ---

type srTestEnv struct {
	svc         *SourceRepoService
	catalog     *srFakeCatalog
	assignments *srFakeAssignments
	publisher   *srFakePublisher
	labelOps    *srFakeLabelOps
	recorder    *srFakeStripRecorder
	nsRepo      *mockNamespaceRepo
	nsMembers   *mockNamespaceMemberRepo
	members     *mockProjectMemberRepo
	ns          *model.Namespace
	project     *model.Project
}

func newSRTestEnv(t *testing.T) *srTestEnv {
	t.Helper()
	ctx := context.Background()
	e := &srTestEnv{catalog: newSRFakeCatalog(), publisher: &srFakePublisher{}}
	e.assignments = newSRFakeAssignments(e.catalog)

	nsRepo := newMockNamespaceRepo()
	e.nsRepo = nsRepo
	e.nsMembers = newMockNamespaceMemberRepo()
	projects := newMockProjectRepo()
	e.members = newMockProjectMemberRepo()

	e.ns = &model.Namespace{ID: uuid.New(), Slug: "acme", DisplayName: "Acme"}
	nsRepo.Create(ctx, e.ns)
	e.project = &model.Project{ID: uuid.New(), Key: "TEST", Name: "Test", NamespaceID: &e.ns.ID}
	projects.Create(ctx, e.project)
	e.assignments.projects = projects

	e.svc = NewSourceRepoService(SourceRepoDeps{
		Repos:       e.catalog,
		Assignments: e.assignments,
		Namespaces:  nsRepo,
		NSMembers:   e.nsMembers,
		Projects:    projects,
		Members:     e.members,
		Encryptor:   srFakeEncryptor{},
	})
	e.svc.SetPublisher(e.publisher)
	e.labelOps = &srFakeLabelOps{catalog: e.catalog, assignments: e.assignments}
	e.recorder = &srFakeStripRecorder{}
	e.svc.SetLabelOps(e.labelOps, e.recorder)
	flags := &mockFlagSettings{settings: map[string]*model.SystemSetting{
		"semantic_search": {Key: "semantic_search", Value: json.RawMessage("true")},
	}}
	e.svc.SetEmbedCache(NewFeatureFlagCache("semantic_search", time.Minute, flags))
	return e
}

// nsUser returns a user holding role in the env namespace ("" = not a member).
func (e *srTestEnv) nsUser(role string) *model.AuthInfo {
	info := userAuthInfo()
	if role != "" {
		e.nsMembers.Add(context.Background(), &model.NamespaceMember{NamespaceID: e.ns.ID, UserID: info.UserID, Role: role})
	}
	return info
}

// projectUser returns a user holding role in the env project.
func (e *srTestEnv) projectUser(role string) *model.AuthInfo {
	info := userAuthInfo()
	e.members.Add(context.Background(), &model.ProjectMember{ID: uuid.New(), ProjectID: e.project.ID, UserID: info.UserID, Role: role})
	return info
}

// seedRepo stores a GitHub repository directly in a namespace's catalog.
func (e *srTestEnv) seedRepo(t *testing.T, nsID uuid.UUID, url string) *model.SourceRepo {
	t.Helper()
	r := &model.SourceRepo{ID: uuid.New(), NamespaceID: nsID, Name: url, URL: url,
		Provider: model.SourceRepoProviderGitHub, SyncStatus: model.SourceRepoSyncOK}
	if err := e.catalog.Create(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	return r
}

func srErrKey(err error) string {
	key, _ := model.ErrorKey(err)
	return key
}

func strPtrSR(s string) *string { return &s }

// --- Catalog ---

func TestCreateNamespaceRepo_NormalizesEncryptsAndPublishes(t *testing.T) {
	e := newSRTestEnv(t)
	info := e.nsUser(model.NamespaceRoleOwner)

	repo, err := e.svc.CreateNamespaceRepo(context.Background(), info, "acme", CreateSourceRepoInput{
		URL: "git@github.com:acme/api.git", Token: strPtrSR("  tok  "),
	})
	if err != nil {
		t.Fatalf("CreateNamespaceRepo: %v", err)
	}
	if repo.URL != "https://github.com/acme/api" || repo.Name != "acme/api" || repo.Provider != model.SourceRepoProviderGitHub {
		t.Fatalf("unexpected repo %+v", repo)
	}
	if repo.SyncStatus != model.SourceRepoSyncPending {
		t.Fatalf("sync status = %q", repo.SyncStatus)
	}
	if repo.TokenEnc == nil || *repo.TokenEnc != "enc(tok)" {
		t.Fatalf("token not encrypted: %v", repo.TokenEnc)
	}
	if len(e.publisher.subjects) != 1 || e.publisher.subjects[0] != model.EventRepositorySync {
		t.Fatalf("published %v", e.publisher.subjects)
	}
	if evt := e.publisher.payloads[0].(model.RepositorySyncEvent); evt.RepositoryID != repo.ID {
		t.Fatalf("payload = %+v", evt)
	}
}

func TestCreateNamespaceRepo_GenericIsUnsupportedAndNotPublished(t *testing.T) {
	e := newSRTestEnv(t)
	repo, err := e.svc.CreateNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleAdmin), "acme",
		CreateSourceRepoInput{URL: "https://gitlab.com/acme/api", Name: strPtrSR("API")})
	if err != nil {
		t.Fatal(err)
	}
	if repo.Provider != model.SourceRepoProviderGeneric || repo.SyncStatus != model.SourceRepoSyncUnsupported || repo.Name != "API" {
		t.Fatalf("unexpected repo %+v", repo)
	}
	if len(e.publisher.subjects) != 0 {
		t.Fatalf("generic repo published %v", e.publisher.subjects)
	}
}

func TestCreateNamespaceRepo_ValidationErrors(t *testing.T) {
	cases := []struct {
		name  string
		input CreateSourceRepoInput
		key   string
	}{
		{"invalid url", CreateSourceRepoInput{URL: "not a url"}, "repo_url_invalid"},
		{"token on generic", CreateSourceRepoInput{URL: "https://gitlab.com/a/b", Token: strPtrSR("t")}, "repo_token_unsupported"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newSRTestEnv(t)
			_, err := e.svc.CreateNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme", tc.input)
			if !errors.Is(err, model.ErrValidation) || srErrKey(err) != tc.key {
				t.Fatalf("error = %v (key %q), want key %q", err, srErrKey(err), tc.key)
			}
		})
	}
}

func TestCreateNamespaceRepo_DuplicateURL(t *testing.T) {
	e := newSRTestEnv(t)
	info := e.nsUser(model.NamespaceRoleOwner)
	if _, err := e.svc.CreateNamespaceRepo(context.Background(), info, "acme", CreateSourceRepoInput{URL: "https://github.com/acme/api"}); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.CreateNamespaceRepo(context.Background(), info, "acme", CreateSourceRepoInput{URL: "https://github.com/acme/api.git"})
	if !errors.Is(err, model.ErrAlreadyExists) || srErrKey(err) != "repo_url_in_use" {
		t.Fatalf("error = %v", err)
	}
}

func TestCreateNamespaceRepo_Authorization(t *testing.T) {
	cases := []struct {
		name string
		info func(e *srTestEnv) *model.AuthInfo
		want error
	}{
		{"member forbidden", func(e *srTestEnv) *model.AuthInfo { return e.nsUser(model.NamespaceRoleMember) }, model.ErrForbidden},
		{"non-member not found", func(e *srTestEnv) *model.AuthInfo { return e.nsUser("") }, model.ErrNotFound},
		{"system admin allowed", func(e *srTestEnv) *model.AuthInfo {
			info := e.nsUser("")
			info.GlobalRole = model.RoleAdmin
			return info
		}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newSRTestEnv(t)
			_, err := e.svc.CreateNamespaceRepo(context.Background(), tc.info(e), "acme", CreateSourceRepoInput{URL: "https://github.com/a/b"})
			if (tc.want == nil && err != nil) || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestCreateNamespaceRepo_EncryptFailure(t *testing.T) {
	e := newSRTestEnv(t)
	e.svc.encryptor = srFakeEncryptor{err: errors.New("boom")}
	_, err := e.svc.CreateNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme",
		CreateSourceRepoInput{URL: "https://github.com/a/b", Token: strPtrSR("t")})
	if err == nil || !strings.Contains(err.Error(), "encrypting repository token") {
		t.Fatalf("error = %v", err)
	}
}

func TestListNamespaceRepos_MemberReadsAndArchivedHidden(t *testing.T) {
	e := newSRTestEnv(t)
	e.seedRepo(t, e.ns.ID, "https://github.com/a/live")
	archived := e.seedRepo(t, e.ns.ID, "https://github.com/a/old")
	yes := true
	e.catalog.repos[archived.ID].Archived = &yes
	info := e.nsUser(model.NamespaceRoleMember)

	got, err := e.svc.ListNamespaceRepos(context.Background(), info, "acme", false)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %d repos, err %v", len(got), err)
	}
	all, _ := e.svc.ListNamespaceRepos(context.Background(), info, "acme", true)
	if len(all) != 2 {
		t.Fatalf("include archived: got %d", len(all))
	}
}

func TestGetNamespaceRepo_OtherNamespaceIsNotFound(t *testing.T) {
	e := newSRTestEnv(t)
	foreign := e.seedRepo(t, uuid.New(), "https://github.com/x/y")
	_, err := e.svc.GetNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme", foreign.ID)
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("error = %v", err)
	}
}

func TestUpdateNamespaceRepo_TokenChangeResetsStatusAndPublishes(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	e.catalog.repos[repo.ID].SyncStatus = model.SourceRepoSyncError
	e.catalog.repos[repo.ID].SyncError = strPtrSR(model.SourceRepoErrAuthFailed)

	got, err := e.svc.UpdateNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme", repo.ID,
		UpdateSourceRepoInput{Token: strPtrSR("new")})
	if err != nil {
		t.Fatal(err)
	}
	if got.TokenEnc == nil || *got.TokenEnc != "enc(new)" || got.SyncStatus != model.SourceRepoSyncPending || got.SyncError != nil {
		t.Fatalf("unexpected repo %+v", got)
	}
	if len(e.publisher.subjects) != 1 {
		t.Fatalf("published %d events", len(e.publisher.subjects))
	}
}

func TestUpdateNamespaceRepo_ClearTokenAndRename(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	e.catalog.repos[repo.ID].TokenEnc = strPtrSR("enc(old)")
	info := e.nsUser(model.NamespaceRoleAdmin)

	got, err := e.svc.UpdateNamespaceRepo(context.Background(), info, "acme", repo.ID, UpdateSourceRepoInput{Token: strPtrSR("")})
	if err != nil || got.TokenEnc != nil {
		t.Fatalf("clear token: %+v, %v", got, err)
	}
	published := len(e.publisher.subjects)

	got, err = e.svc.UpdateNamespaceRepo(context.Background(), info, "acme", repo.ID, UpdateSourceRepoInput{Name: strPtrSR("   ")})
	if err != nil || got.Name != "a/b" {
		t.Fatalf("blank rename should restore the default name: %+v, %v", got, err)
	}
	if len(e.publisher.subjects) != published {
		t.Fatal("a rename must not publish a sync")
	}
}

func TestUpdateNamespaceRepo_TokenOnGenericRejected(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://gitlab.com/a/b")
	e.catalog.repos[repo.ID].Provider = model.SourceRepoProviderGeneric
	_, err := e.svc.UpdateNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme", repo.ID,
		UpdateSourceRepoInput{Token: strPtrSR("t")})
	if srErrKey(err) != "repo_token_unsupported" {
		t.Fatalf("error = %v", err)
	}
}

func TestDeleteNamespaceRepo_SoftDeletes(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	info := e.nsUser(model.NamespaceRoleOwner)
	if err := e.svc.DeleteNamespaceRepo(context.Background(), info, "acme", repo.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.GetNamespaceRepo(context.Background(), info, "acme", repo.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("deleted repo still readable: %v", err)
	}
}

func TestSyncNamespaceRepo(t *testing.T) {
	e := newSRTestEnv(t)
	info := e.nsUser(model.NamespaceRoleOwner)
	gh := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	e.catalog.repos[gh.ID].SyncError = strPtrSR(model.SourceRepoErrFetchFailed)
	if err := e.svc.SyncNamespaceRepo(context.Background(), info, "acme", gh.ID); err != nil {
		t.Fatal(err)
	}
	if len(e.publisher.subjects) != 1 {
		t.Fatalf("published %v", e.publisher.subjects)
	}
	if got := e.catalog.repos[gh.ID]; got.SyncStatus != model.SourceRepoSyncPending || got.SyncError != nil {
		t.Fatalf("a manual sync must mark the repo pending: %+v", got)
	}

	generic := e.seedRepo(t, e.ns.ID, "https://gitlab.com/a/b")
	e.catalog.repos[generic.ID].Provider = model.SourceRepoProviderGeneric
	if err := e.svc.SyncNamespaceRepo(context.Background(), info, "acme", generic.ID); srErrKey(err) != "repo_sync_unsupported" {
		t.Fatalf("error = %v", err)
	}
}

// --- Project assignment ---

func TestAssignProjectRepo_IdempotentAndListed(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	info := e.projectUser(model.ProjectRoleAdmin)

	_, created, err := e.svc.AssignProjectRepo(context.Background(), info, "TEST", repo.ID)
	if err != nil || !created {
		t.Fatalf("first assign: created=%v err=%v", created, err)
	}
	_, created, err = e.svc.AssignProjectRepo(context.Background(), info, "TEST", repo.ID)
	if err != nil || created {
		t.Fatalf("second assign: created=%v err=%v", created, err)
	}
	listed, err := e.svc.ListProjectRepos(context.Background(), e.projectUser(model.ProjectRoleViewer), "TEST")
	if err != nil || len(listed) != 1 {
		t.Fatalf("viewer list: %d repos, err %v", len(listed), err)
	}
}

func TestAssignProjectRepo_Rejections(t *testing.T) {
	e := newSRTestEnv(t)
	foreign := e.seedRepo(t, uuid.New(), "https://github.com/x/y")
	own := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")

	_, _, err := e.svc.AssignProjectRepo(context.Background(), e.projectUser(model.ProjectRoleOwner), "TEST", foreign.ID)
	if srErrKey(err) != "repo_not_in_namespace" {
		t.Fatalf("foreign repo: %v", err)
	}
	_, _, err = e.svc.AssignProjectRepo(context.Background(), e.projectUser(model.ProjectRoleMember), "TEST", own.ID)
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
	_, _, err = e.svc.AssignProjectRepo(context.Background(), e.projectUser(model.ProjectRoleOwner), "TEST", uuid.New())
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown repo: %v", err)
	}
}

func TestSetProjectHomeRepo(t *testing.T) {
	ctx := context.Background()
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	unassigned := e.seedRepo(t, e.ns.ID, "https://github.com/a/c")
	e.assignments.Assign(ctx, e.project.ID, repo.ID)
	admin := e.projectUser(model.ProjectRoleAdmin)

	got, err := e.svc.SetProjectHomeRepo(ctx, admin, "TEST", &repo.ID)
	if err != nil {
		t.Fatalf("set: %v", err)
	}
	if got.HomeSourceRepositoryID == nil || *got.HomeSourceRepositoryID != repo.ID {
		t.Fatalf("home = %v, want %v", got.HomeSourceRepositoryID, repo.ID)
	}

	if _, err := e.svc.SetProjectHomeRepo(ctx, admin, "TEST", &unassigned.ID); srErrKey(err) != "project_home_repo_not_assigned" || !errors.Is(err, model.ErrUnprocessable) {
		t.Fatalf("unassigned: %v", err)
	}

	// A soft-deleted repository keeps its assignment row, which SetHome's
	// foreign key accepts; the service refuses it.
	e.catalog.deleted[repo.ID] = true
	calls := e.assignments.setHomeCalls
	if _, err := e.svc.SetProjectHomeRepo(ctx, admin, "TEST", &repo.ID); srErrKey(err) != "project_home_repo_not_assigned" {
		t.Fatalf("soft-deleted: %v", err)
	}
	if e.assignments.setHomeCalls != calls {
		t.Error("a soft-deleted repository reached SetHome")
	}
	delete(e.catalog.deleted, repo.ID)

	e.assignments.setHomeErr = fmt.Errorf("unassigned meanwhile: %w", model.ErrUnprocessable)
	if _, err := e.svc.SetProjectHomeRepo(ctx, admin, "TEST", &repo.ID); srErrKey(err) != "project_home_repo_not_assigned" {
		t.Fatalf("concurrent unassign: %v", err)
	}
	e.assignments.setHomeErr = errors.New("db down")
	if _, err := e.svc.SetProjectHomeRepo(ctx, admin, "TEST", &repo.ID); err == nil || errors.Is(err, model.ErrUnprocessable) {
		t.Fatalf("storage failure: %v", err)
	}
	e.assignments.setHomeErr = nil

	if _, err := e.svc.SetProjectHomeRepo(ctx, e.projectUser(model.ProjectRoleMember), "TEST", &repo.ID); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
	if _, err := e.svc.SetProjectHomeRepo(ctx, userAuthInfo(), "TEST", &repo.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("non-member: %v", err)
	}
	if _, err := e.svc.SetProjectHomeRepo(ctx, admin, "NOPE", &repo.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown project: %v", err)
	}

	got, err = e.svc.SetProjectHomeRepo(ctx, admin, "TEST", nil)
	if err != nil || got.HomeSourceRepositoryID != nil {
		t.Fatalf("clear: home = %v, err = %v", got.HomeSourceRepositoryID, err)
	}
}

func TestListAvailableProjectRepos_ExcludesAssigned(t *testing.T) {
	e := newSRTestEnv(t)
	assigned := e.seedRepo(t, e.ns.ID, "https://github.com/a/one")
	free := e.seedRepo(t, e.ns.ID, "https://github.com/a/two")
	info := e.projectUser(model.ProjectRoleOwner)
	if _, _, err := e.svc.AssignProjectRepo(context.Background(), info, "TEST", assigned.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.ListAvailableProjectRepos(context.Background(), info, "TEST")
	if err != nil || len(got) != 1 || got[0].ID != free.ID {
		t.Fatalf("available = %+v, err %v", got, err)
	}
	if _, err := e.svc.ListAvailableProjectRepos(context.Background(), e.projectUser(model.ProjectRoleMember), "TEST"); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("member must not browse the catalog: %v", err)
	}
}

func TestUnassignProjectRepo(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	info := e.projectUser(model.ProjectRoleOwner)
	if _, _, err := e.svc.AssignProjectRepo(context.Background(), info, "TEST", repo.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.UnassignProjectRepo(context.Background(), info, "TEST", repo.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.UnassignProjectRepo(context.Background(), info, "TEST", repo.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("second unassign: %v", err)
	}
}

func TestUpdateNamespaceRepo_LoomWorkspace(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	info := e.nsUser(model.NamespaceRoleAdmin)
	published := len(e.publisher.subjects)

	got, err := e.svc.UpdateNamespaceRepo(context.Background(), info, "acme", repo.ID,
		UpdateSourceRepoInput{LoomWorkspaceSet: true, LoomWorkspace: strPtrSR("  weaver ")})
	if err != nil || got.LoomWorkspace == nil || *got.LoomWorkspace != "weaver" {
		t.Fatalf("set: %+v, %v", got, err)
	}
	if len(e.publisher.subjects) != published {
		t.Fatal("mapping a workspace must not publish a sync")
	}

	got, err = e.svc.UpdateNamespaceRepo(context.Background(), info, "acme", repo.ID, UpdateSourceRepoInput{Name: strPtrSR("Renamed")})
	if err != nil || got.LoomWorkspace == nil || *got.LoomWorkspace != "weaver" {
		t.Fatalf("an update without the field must keep it: %+v, %v", got, err)
	}

	got, err = e.svc.UpdateNamespaceRepo(context.Background(), info, "acme", repo.ID,
		UpdateSourceRepoInput{LoomWorkspaceSet: true, LoomWorkspace: nil})
	if err != nil || got.LoomWorkspace != nil {
		t.Fatalf("clear with null: %+v, %v", got, err)
	}

	e.catalog.repos[repo.ID].LoomWorkspace = strPtrSR("weaver")
	got, err = e.svc.UpdateNamespaceRepo(context.Background(), info, "acme", repo.ID,
		UpdateSourceRepoInput{LoomWorkspaceSet: true, LoomWorkspace: strPtrSR("  ")})
	if err != nil || got.LoomWorkspace != nil {
		t.Fatalf("clear with blank: %+v, %v", got, err)
	}
}

func TestUpdateNamespaceRepo_CodeIntelligence(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	ctx := context.Background()
	on, off := true, false

	// A namespace admin is refused with the key, and nothing else in the
	// request is applied.
	_, err := e.svc.UpdateNamespaceRepo(ctx, e.nsUser(model.NamespaceRoleAdmin), "acme", repo.ID,
		UpdateSourceRepoInput{Name: strPtrSR("x"), CodeIntelligence: &on})
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("namespace admin: %v, want ErrForbidden", err)
	}
	if key, _ := model.ErrorKey(err); key != "code_intelligence_admin_only" {
		t.Fatalf("error key = %q", key)
	}
	if stored := e.catalog.repos[repo.ID]; stored.Name != repo.Name || stored.CodeIntelligence {
		t.Fatalf("a refused request changed the repository: %+v", stored)
	}

	// A system administrator sets and clears it; other fields still apply.
	root := adminAuthInfo()
	got, err := e.svc.UpdateNamespaceRepo(ctx, root, "acme", repo.ID, UpdateSourceRepoInput{CodeIntelligence: &on})
	if err != nil || !got.CodeIntelligence || !e.catalog.repos[repo.ID].CodeIntelligence {
		t.Fatalf("set: %+v, %v", got, err)
	}
	got, err = e.svc.UpdateNamespaceRepo(ctx, e.nsUser(model.NamespaceRoleAdmin), "acme", repo.ID, UpdateSourceRepoInput{Name: strPtrSR("Renamed")})
	if err != nil || !got.CodeIntelligence || got.Name != "Renamed" {
		t.Fatalf("an update without the field must keep it: %+v, %v", got, err)
	}
	got, err = e.svc.UpdateNamespaceRepo(ctx, root, "acme", repo.ID, UpdateSourceRepoInput{CodeIntelligence: &off})
	if err != nil || got.CodeIntelligence || e.catalog.repos[repo.ID].CodeIntelligence {
		t.Fatalf("clear: %+v, %v", got, err)
	}
}

func TestUpdateNamespaceRepo_CodeGraph(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	ctx := context.Background()
	on, off := true, false

	// A namespace admin is refused with the key, and nothing else in the
	// request is applied.
	_, err := e.svc.UpdateNamespaceRepo(ctx, e.nsUser(model.NamespaceRoleAdmin), "acme", repo.ID,
		UpdateSourceRepoInput{Name: strPtrSR("x"), CodeGraph: &on})
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("namespace admin: %v, want ErrForbidden", err)
	}
	if key, _ := model.ErrorKey(err); key != "code_graph_admin_only" {
		t.Fatalf("error key = %q", key)
	}
	if stored := e.catalog.repos[repo.ID]; stored.Name != repo.Name || stored.CodeGraph {
		t.Fatalf("a refused request changed the repository: %+v", stored)
	}

	// A system administrator sets and clears it; other fields still apply.
	root := adminAuthInfo()
	got, err := e.svc.UpdateNamespaceRepo(ctx, root, "acme", repo.ID, UpdateSourceRepoInput{CodeGraph: &on})
	if err != nil || !got.CodeGraph || !e.catalog.repos[repo.ID].CodeGraph {
		t.Fatalf("set: %+v, %v", got, err)
	}
	got, err = e.svc.UpdateNamespaceRepo(ctx, e.nsUser(model.NamespaceRoleAdmin), "acme", repo.ID, UpdateSourceRepoInput{Name: strPtrSR("Renamed")})
	if err != nil || !got.CodeGraph || got.Name != "Renamed" {
		t.Fatalf("an update without the field must keep it: %+v, %v", got, err)
	}
	got, err = e.svc.UpdateNamespaceRepo(ctx, root, "acme", repo.ID, UpdateSourceRepoInput{CodeGraph: &off})
	if err != nil || got.CodeGraph || e.catalog.repos[repo.ID].CodeGraph {
		t.Fatalf("clear: %+v, %v", got, err)
	}
}

// --- Mirrors ---

type srFakeMirrors struct {
	statuses  map[uuid.UUID]model.SourceRepoMirror
	err       error
	wanted    map[uuid.UUID]bool
	requested []uuid.UUID
	reqErr    error
}

func (f *srFakeMirrors) Statuses(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]model.SourceRepoMirror, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := map[uuid.UUID]model.SourceRepoMirror{}
	for _, id := range ids {
		if m, ok := f.statuses[id]; ok {
			out[id] = m
		}
	}
	return out, nil
}

func (f *srFakeMirrors) RequestSync(_ context.Context, id uuid.UUID) (bool, error) {
	if f.reqErr != nil {
		return false, f.reqErr
	}
	if !f.wanted[id] {
		return false, nil
	}
	f.requested = append(f.requested, id)
	return true, nil
}

func TestListNamespaceRepos_AnnotatesMirrors(t *testing.T) {
	e := newSRTestEnv(t)
	linked := e.seedRepo(t, e.ns.ID, "https://github.com/a/linked")
	unlinked := e.seedRepo(t, e.ns.ID, "https://github.com/a/unlinked")
	e.svc.SetMirrors(&srFakeMirrors{statuses: map[uuid.UUID]model.SourceRepoMirror{
		linked.ID:   {Status: model.MirrorStatusOK, HeadSHA: strPtrSR("abc")},
		unlinked.ID: {Status: model.MirrorStatusNone},
	}})
	repos, err := e.svc.ListNamespaceRepos(context.Background(), e.nsUser(model.NamespaceRoleMember), "acme", false)
	if err != nil {
		t.Fatal(err)
	}
	got := map[uuid.UUID]*model.SourceRepoMirror{}
	for i := range repos {
		got[repos[i].ID] = repos[i].Mirror
	}
	if m := got[linked.ID]; m == nil || m.Status != model.MirrorStatusOK || *m.HeadSHA != "abc" {
		t.Errorf("linked mirror = %+v, want ok with head abc", m)
	}
	if m := got[unlinked.ID]; m == nil || m.Status != model.MirrorStatusNone {
		t.Errorf("unlinked mirror = %+v, want none", m)
	}
}

func TestSourceRepoService_MirrorAnnotationOnSingleRepoPaths(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	e.svc.SetMirrors(&srFakeMirrors{statuses: map[uuid.UUID]model.SourceRepoMirror{repo.ID: {Status: model.MirrorStatusPending}}})
	got, err := e.svc.GetNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleMember), "acme", repo.ID)
	if err != nil || got.Mirror == nil || got.Mirror.Status != model.MirrorStatusPending {
		t.Fatalf("GetNamespaceRepo mirror = %+v, err %v", got, err)
	}
	assigned, _, err := e.svc.AssignProjectRepo(context.Background(), e.projectUser(model.ProjectRoleOwner), "TEST", repo.ID)
	if err != nil || assigned.Mirror == nil || assigned.Mirror.Status != model.MirrorStatusPending {
		t.Fatalf("AssignProjectRepo mirror = %+v, err %v", assigned, err)
	}
	listed, err := e.svc.ListProjectRepos(context.Background(), e.projectUser(model.ProjectRoleMember), "TEST")
	if err != nil || len(listed) != 1 || listed[0].Mirror == nil {
		t.Fatalf("ListProjectRepos = %+v, err %v", listed, err)
	}
}

func TestListNamespaceRepos_MirrorErrorIsNotFatal(t *testing.T) {
	e := newSRTestEnv(t)
	e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	e.svc.SetMirrors(&srFakeMirrors{err: errors.New("db down")})
	repos, err := e.svc.ListNamespaceRepos(context.Background(), e.nsUser(model.NamespaceRoleMember), "acme", false)
	if err != nil || len(repos) != 1 || repos[0].Mirror != nil {
		t.Fatalf("repos = %+v, err = %v; want the list without mirror status", repos, err)
	}
}

func TestListNamespaceRepos_NoMirrorsLeavesMirrorNil(t *testing.T) {
	e := newSRTestEnv(t)
	e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	repos, err := e.svc.ListNamespaceRepos(context.Background(), e.nsUser(model.NamespaceRoleMember), "acme", false)
	if err != nil || repos[0].Mirror != nil {
		t.Fatalf("repos = %+v, err = %v; want Mirror nil without SetMirrors", repos, err)
	}
}

func TestSyncNamespaceRepo_GitHubRequestsMirror(t *testing.T) {
	e := newSRTestEnv(t)
	gh := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	mirrors := &srFakeMirrors{wanted: map[uuid.UUID]bool{gh.ID: true}}
	e.svc.SetMirrors(mirrors)
	if err := e.svc.SyncNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme", gh.ID); err != nil {
		t.Fatal(err)
	}
	if len(e.publisher.subjects) != 1 || len(mirrors.requested) != 1 || mirrors.requested[0] != gh.ID {
		t.Fatalf("published %v, mirror requests %v; want one of each", e.publisher.subjects, mirrors.requested)
	}
	if e.catalog.repos[gh.ID].SyncStatus != model.SourceRepoSyncPending {
		t.Fatal("metadata status not marked pending")
	}
}

func TestSyncNamespaceRepo_GitHubRequestError(t *testing.T) {
	e := newSRTestEnv(t)
	gh := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	e.svc.SetMirrors(&srFakeMirrors{reqErr: errors.New("db down")})
	if err := e.svc.SyncNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme", gh.ID); err == nil {
		t.Fatal("want the mirror request error returned")
	}
}

func TestSyncNamespaceRepo_GenericWanted(t *testing.T) {
	e := newSRTestEnv(t)
	generic := e.seedRepo(t, e.ns.ID, "https://gitlab.com/a/b")
	e.catalog.repos[generic.ID].Provider = model.SourceRepoProviderGeneric
	e.catalog.repos[generic.ID].SyncStatus = model.SourceRepoSyncUnsupported
	mirrors := &srFakeMirrors{wanted: map[uuid.UUID]bool{generic.ID: true}}
	e.svc.SetMirrors(mirrors)
	if err := e.svc.SyncNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme", generic.ID); err != nil {
		t.Fatalf("SyncNamespaceRepo: %v", err)
	}
	if len(mirrors.requested) != 1 || len(e.publisher.subjects) != 0 {
		t.Fatalf("mirror requests %v, published %v; want one request and no publish", mirrors.requested, e.publisher.subjects)
	}
	if e.catalog.repos[generic.ID].SyncStatus != model.SourceRepoSyncUnsupported {
		t.Fatal("metadata status of a generic repo changed")
	}
}

func TestSyncNamespaceRepo_GenericNotWanted(t *testing.T) {
	e := newSRTestEnv(t)
	generic := e.seedRepo(t, e.ns.ID, "https://gitlab.com/a/b")
	e.catalog.repos[generic.ID].Provider = model.SourceRepoProviderGeneric
	e.svc.SetMirrors(&srFakeMirrors{})
	err := e.svc.SyncNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme", generic.ID)
	if srErrKey(err) != "repo_sync_unsupported" {
		t.Fatalf("error = %v, want repo_sync_unsupported", err)
	}
}

// --- Clone URL ---

func TestCloneURL(t *testing.T) {
	id := uuid.New()
	repo := &model.SourceRepo{ID: id, Name: "My Repo"}
	want := "http://localhost:3000/git/" + id.String() + "/My%20Repo.git"
	for _, base := range []string{"http://localhost:3000/", "http://localhost:3000", "http://localhost:3000///"} {
		if got := cloneURL(base, repo); got != want {
			t.Errorf("cloneURL(%q) = %q, want %q", base, got, want)
		}
	}
	// A slash or a dot in the name must stay inside the last path segment.
	odd := &model.SourceRepo{ID: id, Name: "a/b.git?x#y"}
	if got, want := cloneURL("https://w.example", odd), "https://w.example/git/"+id.String()+"/a%2Fb.git%3Fx%23y.git"; got != want {
		t.Errorf("cloneURL(odd) = %q, want %q", got, want)
	}
}

func TestListNamespaceRepos_SetsCloneURL(t *testing.T) {
	ctx := context.Background()
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	repo.Name = "My Repo"
	if err := e.catalog.Update(ctx, repo); err != nil {
		t.Fatal(err)
	}
	want := "https://weaver.example/git/" + repo.ID.String() + "/My%20Repo.git"
	member := e.nsUser(model.NamespaceRoleMember)

	repos, err := e.svc.ListNamespaceRepos(ctx, member, "acme", false)
	if err != nil || len(repos) != 1 || repos[0].CloneURL != nil {
		t.Fatalf("without a base: repos = %+v, err = %v; want CloneURL nil", repos, err)
	}

	// The clone URL does not depend on a mirror status, or on any mirrors being configured.
	e.svc.SetCloneURLBase("https://weaver.example/")
	repos, err = e.svc.ListNamespaceRepos(ctx, member, "acme", false)
	if err != nil || len(repos) != 1 || repos[0].CloneURL == nil || *repos[0].CloneURL != want {
		t.Fatalf("catalog list: repos = %+v, err = %v; want %q", repos, err, want)
	}

	// Still set when the mirror lookup fails.
	e.svc.SetMirrors(&srFakeMirrors{err: errors.New("db down")})
	repos, err = e.svc.ListNamespaceRepos(ctx, member, "acme", false)
	if err != nil || repos[0].CloneURL == nil || *repos[0].CloneURL != want {
		t.Fatalf("mirror lookup failing: repos = %+v, err = %v; want %q", repos, err, want)
	}

	got, err := e.svc.GetNamespaceRepo(ctx, member, "acme", repo.ID)
	if err != nil || got.CloneURL == nil || *got.CloneURL != want {
		t.Fatalf("GetNamespaceRepo = %+v, err = %v; want %q", got, err, want)
	}

	// With mirrors reporting a status, the copy into the original is not lost.
	e.svc.SetMirrors(&srFakeMirrors{statuses: map[uuid.UUID]model.SourceRepoMirror{repo.ID: {Status: model.MirrorStatusOK}}})
	got, err = e.svc.GetNamespaceRepo(ctx, member, "acme", repo.ID)
	if err != nil || got.Mirror == nil || got.CloneURL == nil || *got.CloneURL != want {
		t.Fatalf("GetNamespaceRepo with a mirror = %+v, err = %v; want %q", got, err, want)
	}
}

func TestSourceRepoService_SetsCloneURLOnProjectLists(t *testing.T) {
	ctx := context.Background()
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	e.svc.SetCloneURLBase("https://weaver.example")
	want := "https://weaver.example/git/" + repo.ID.String() + "/" + url.PathEscape(repo.Name) + ".git"

	assigned, _, err := e.svc.AssignProjectRepo(ctx, e.projectUser(model.ProjectRoleOwner), "TEST", repo.ID)
	if err != nil || assigned.CloneURL == nil || *assigned.CloneURL != want {
		t.Fatalf("AssignProjectRepo = %+v, err = %v; want %q", assigned, err, want)
	}
	listed, err := e.svc.ListProjectRepos(ctx, e.projectUser(model.ProjectRoleMember), "TEST")
	if err != nil || len(listed) != 1 || listed[0].CloneURL == nil || *listed[0].CloneURL != want {
		t.Fatalf("ListProjectRepos = %+v, err = %v; want %q", listed, err, want)
	}
	available, err := e.svc.ListAvailableProjectRepos(ctx, e.projectUser(model.ProjectRoleOwner), "TEST")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range available {
		if r.CloneURL == nil || *r.CloneURL != "https://weaver.example/git/"+r.ID.String()+"/"+url.PathEscape(r.Name)+".git" {
			t.Errorf("available repo %s: CloneURL = %v", r.ID, r.CloneURL)
		}
	}
}

func TestListAcross_SetsCloneURL(t *testing.T) {
	ctx := context.Background()
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	member := e.nsUser(model.NamespaceRoleMember)

	rows, _, err := e.svc.ListAcross(ctx, member, scopeOf(false), nil, true, nil, 10)
	if err != nil || len(rows) != 1 || rows[0].Repo.CloneURL != nil {
		t.Fatalf("without a base: rows = %+v, err = %v; want CloneURL nil", rows, err)
	}

	e.svc.SetCloneURLBase("https://weaver.example")
	rows, _, err = e.svc.ListAcross(ctx, member, scopeOf(false), nil, true, nil, 10)
	want := "https://weaver.example/git/" + repo.ID.String() + "/" + url.PathEscape(repo.Name) + ".git"
	if err != nil || len(rows) != 1 || rows[0].Repo.CloneURL == nil || *rows[0].Repo.CloneURL != want {
		t.Fatalf("rows = %+v, err = %v; want %q", rows, err, want)
	}
}

// --- ListAcross ---

// addNamespace creates another namespace and returns it.
func (e *srTestEnv) addNamespace(slug string) *model.Namespace {
	ns := &model.Namespace{ID: uuid.New(), Slug: slug, DisplayName: slug}
	e.nsRepo.Create(context.Background(), ns)
	return ns
}

func scopeOf(allProjects bool, projects ...model.ScopedProject) *model.ProjectScope {
	return &model.ProjectScope{Projects: projects, AllProjects: allProjects}
}

func TestListAcross_CatalogIsTheCallersNamespaceMemberships(t *testing.T) {
	e := newSRTestEnv(t)
	other := e.addNamespace("other")
	info := e.nsUser(model.NamespaceRoleMember) // member of acme only
	_ = other

	_, _, err := e.svc.ListAcross(context.Background(), info, scopeOf(false), nil, true, nil, 10)
	if err != nil {
		t.Fatalf("ListAcross: %v", err)
	}
	if len(e.catalog.acrossCatalogIDs) != 1 || e.catalog.acrossCatalogIDs[0] != e.ns.ID {
		t.Errorf("catalog namespaces = %v, want only %v", e.catalog.acrossCatalogIDs, e.ns.ID)
	}
}

func TestListAcross_NoMembershipNoScopeSkipsRepository(t *testing.T) {
	e := newSRTestEnv(t)
	rows, hasMore, err := e.svc.ListAcross(context.Background(), e.nsUser(""), scopeOf(false), nil, true, nil, 10)
	if err != nil || hasMore || len(rows) != 0 {
		t.Fatalf("rows = %v, hasMore = %v, err = %v, want an empty page", rows, hasMore, err)
	}
	if e.catalog.acrossCalls != 0 {
		t.Errorf("repository called %d times, want 0", e.catalog.acrossCalls)
	}
}

func TestListAcross_NamespaceFilterNarrowsMembership(t *testing.T) {
	e := newSRTestEnv(t)
	other := e.addNamespace("other")
	info := e.nsUser(model.NamespaceRoleMember)
	e.nsMembers.Add(context.Background(), &model.NamespaceMember{NamespaceID: other.ID, UserID: info.UserID, Role: model.NamespaceRoleMember})

	cases := []struct {
		filter []string
		want   []uuid.UUID
	}{
		{[]string{"other"}, []uuid.UUID{other.ID}},
		{[]string{"other", "acme"}, []uuid.UUID{other.ID, e.ns.ID}},
		{[]string{"unknown"}, nil},
	}
	for _, c := range cases {
		e.catalog.acrossCalls, e.catalog.acrossCatalogIDs = 0, nil
		if _, _, err := e.svc.ListAcross(context.Background(), info, scopeOf(false), c.filter, true, nil, 10); err != nil {
			t.Fatalf("filter %v: %v", c.filter, err)
		}
		if !sameIDs(e.catalog.acrossCatalogIDs, c.want) {
			t.Errorf("filter %v: catalog namespaces = %v, want %v", c.filter, e.catalog.acrossCatalogIDs, c.want)
		}
	}
}

func TestListAcross_NamespaceFilterNeverAddsANonMemberNamespace(t *testing.T) {
	e := newSRTestEnv(t)
	e.addNamespace("other")
	info := e.nsUser(model.NamespaceRoleMember) // not a member of other

	if _, _, err := e.svc.ListAcross(context.Background(), info, scopeOf(false), []string{"other"}, true, nil, 10); err != nil {
		t.Fatal(err)
	}
	if len(e.catalog.acrossCatalogIDs) != 0 {
		t.Errorf("catalog namespaces = %v, want none: the caller is not a member of other", e.catalog.acrossCatalogIDs)
	}
}

func TestListAcross_AllProjectsListsEveryCatalog(t *testing.T) {
	e := newSRTestEnv(t)
	other := e.addNamespace("other")
	info := e.nsUser("")
	info.GlobalRole = model.RoleAdmin

	if _, _, err := e.svc.ListAcross(context.Background(), info, scopeOf(true), nil, true, nil, 10); err != nil {
		t.Fatal(err)
	}
	if !sameIDs(e.catalog.acrossCatalogIDs, []uuid.UUID{e.ns.ID, other.ID}) {
		t.Errorf("catalog namespaces = %v, want every namespace", e.catalog.acrossCatalogIDs)
	}

	e.catalog.acrossCatalogIDs = nil
	if _, _, err := e.svc.ListAcross(context.Background(), info, scopeOf(true), []string{"other"}, true, nil, 10); err != nil {
		t.Fatal(err)
	}
	if !sameIDs(e.catalog.acrossCatalogIDs, []uuid.UUID{other.ID}) {
		t.Errorf("catalog namespaces = %v, want only other", e.catalog.acrossCatalogIDs)
	}
}

func TestListAcross_AdminWhoHidesNonMemberProjectsGetsMembershipsOnly(t *testing.T) {
	e := newSRTestEnv(t)
	e.addNamespace("other")
	info := e.nsUser(model.NamespaceRoleMember)
	info.GlobalRole = model.RoleAdmin

	// the scope says AllProjects is false: the admin opted out of the global view
	if _, _, err := e.svc.ListAcross(context.Background(), info, scopeOf(false), nil, true, nil, 10); err != nil {
		t.Fatal(err)
	}
	if !sameIDs(e.catalog.acrossCatalogIDs, []uuid.UUID{e.ns.ID}) {
		t.Errorf("catalog namespaces = %v, want only the membership", e.catalog.acrossCatalogIDs)
	}
}

func TestListAcross_WithoutCatalogOnlyScopedProjectsLink(t *testing.T) {
	e := newSRTestEnv(t)
	info := e.nsUser(model.NamespaceRoleMember)
	project := model.ScopedProject{ProjectID: e.project.ID, NamespaceID: e.ns.ID}
	linked := e.seedRepo(t, e.ns.ID, "https://github.com/acme/linked")
	e.seedRepo(t, e.ns.ID, "https://github.com/acme/unlinked")
	e.catalog.links = map[uuid.UUID][]uuid.UUID{linked.ID: {e.project.ID}}

	rows, _, err := e.svc.ListAcross(context.Background(), info, scopeOf(false, project), nil, false, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.catalog.acrossCatalogIDs) != 0 {
		t.Errorf("catalog namespaces = %v, want none", e.catalog.acrossCatalogIDs)
	}
	if len(rows) != 1 || rows[0].Repo.ID != linked.ID {
		t.Fatalf("rows = %v, want only the linked repository", rows)
	}
	if !sameIDs(e.catalog.acrossProjectIDs, []uuid.UUID{e.project.ID}) {
		t.Errorf("project IDs = %v, want the scope's", e.catalog.acrossProjectIDs)
	}
}

// srCountingAuthSources counts how a service resolves auth sources.
type srCountingAuthSources struct {
	logins        map[uuid.UUID]map[string]bool
	singleLookups int
	batchLookups  int
	batchedIDs    []uuid.UUID
}

func (f *srCountingAuthSources) AuthSources(_ context.Context, id uuid.UUID) (map[string]bool, error) {
	f.singleLookups++
	return f.logins[id], nil
}

func (f *srCountingAuthSources) AuthSourcesFor(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]map[string]bool, error) {
	f.batchLookups++
	f.batchedIDs = ids
	return f.logins, nil
}

// TestListAcross_AuthSourcesBatched pins that a page whose rows come from
// several namespaces costs one installation lookup, not one per namespace.
func TestListAcross_AuthSourcesBatched(t *testing.T) {
	e := newSRTestEnv(t)
	info := e.nsUser(model.NamespaceRoleMember)
	other := e.addNamespace("other")
	third := e.addNamespace("third")
	app := e.seedRepo(t, e.ns.ID, "https://github.com/acme/api")
	appOther := e.seedRepo(t, other.ID, "https://github.com/acme/web")
	noneThird := e.seedRepo(t, third.ID, "https://github.com/acme/cli")
	tok := "enc(x)"
	withToken := e.seedRepo(t, e.ns.ID, "https://github.com/acme/tok")
	e.catalog.repos[withToken.ID].TokenEnc = &tok
	e.nsMembers.Add(context.Background(), &model.NamespaceMember{NamespaceID: other.ID, UserID: info.UserID, Role: model.NamespaceRoleMember})
	e.nsMembers.Add(context.Background(), &model.NamespaceMember{NamespaceID: third.ID, UserID: info.UserID, Role: model.NamespaceRoleMember})
	sources := &srCountingAuthSources{logins: map[uuid.UUID]map[string]bool{
		e.ns.ID: {"acme": true}, other.ID: {"acme": true}, third.ID: {},
	}}
	e.svc.SetAuthSources(sources)

	rows, _, err := e.svc.ListAcross(context.Background(), info, scopeOf(false), nil, true, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if sources.batchLookups != 1 || sources.singleLookups != 0 {
		t.Errorf("batched lookups = %d, per-namespace lookups = %d; want 1 and 0", sources.batchLookups, sources.singleLookups)
	}
	if !sameIDs(sources.batchedIDs, []uuid.UUID{e.ns.ID, other.ID, third.ID}) {
		t.Errorf("batched namespaces = %v, want each page namespace once", sources.batchedIDs)
	}
	got := map[uuid.UUID]string{}
	for _, r := range rows {
		got[r.Repo.ID] = r.Repo.AuthSource
	}
	want := map[uuid.UUID]string{
		app.ID: model.SourceRepoAuthApp, appOther.ID: model.SourceRepoAuthApp,
		noneThird.ID: model.SourceRepoAuthNone, withToken.ID: model.SourceRepoAuthToken,
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("repo %s: AuthSource = %q, want %q", id, got[id], w)
		}
	}
}

func TestListAcross_AuthSourcesFailureFallsBack(t *testing.T) {
	e := newSRTestEnv(t)
	e.svc.SetAuthSources(srFakeAuthSources{err: errors.New("db down")})
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/acme/api")
	rows, _, err := e.svc.ListAcross(context.Background(), e.nsUser(model.NamespaceRoleMember), scopeOf(false), nil, true, nil, 10)
	if err != nil || len(rows) != 1 || rows[0].Repo.ID != repo.ID || rows[0].Repo.AuthSource != model.SourceRepoAuthNone {
		t.Fatalf("rows = %+v, %v; want the repository listed without an app auth source", rows, err)
	}
}

// slugLookupCounter counts GetBySlug calls on the namespace fake.
type slugLookupCounter struct {
	SourceRepoNamespaceLookup
	getBySlug int
}

func (c *slugLookupCounter) GetBySlug(ctx context.Context, slug string) (*model.Namespace, error) {
	c.getBySlug++
	return c.SourceRepoNamespaceLookup.GetBySlug(ctx, slug)
}

func TestListAcross_NamespaceFilterResolvesSlugsWithoutPerSlugLookups(t *testing.T) {
	e := newSRTestEnv(t)
	other := e.addNamespace("other")
	info := e.nsUser(model.NamespaceRoleMember)
	e.nsMembers.Add(context.Background(), &model.NamespaceMember{NamespaceID: other.ID, UserID: info.UserID, Role: model.NamespaceRoleMember})
	counter := &slugLookupCounter{SourceRepoNamespaceLookup: e.svc.namespaces}
	e.svc.namespaces = counter

	if _, _, err := e.svc.ListAcross(context.Background(), info, scopeOf(false), []string{"other", "acme", "nope"}, true, nil, 10); err != nil {
		t.Fatal(err)
	}
	if counter.getBySlug != 0 {
		t.Errorf("GetBySlug called %d times, want 0", counter.getBySlug)
	}
	if !sameIDs(e.catalog.acrossCatalogIDs, []uuid.UUID{other.ID, e.ns.ID}) {
		t.Errorf("catalog namespaces = %v, want other and acme", e.catalog.acrossCatalogIDs)
	}
}

func sameIDs(a, b []uuid.UUID) bool {
	if len(a) != len(b) {
		return false
	}
	for _, id := range a {
		if !slices.Contains(b, id) {
			return false
		}
	}
	return true
}

// --- Reach changes: labels ---

func TestAssignProjectRepo_LabelClash(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	e.labelOps.clash = []string{"api", "Docs"}

	_, _, err := e.svc.AssignProjectRepo(context.Background(), e.projectUser(model.ProjectRoleOwner), "TEST", repo.ID)
	if !errors.Is(err, model.ErrConflict) {
		t.Fatalf("error = %v, want ErrConflict", err)
	}
	if key, params := model.ErrorKey(err); key != "repo_label_clash" || params["names"] != "api, Docs" {
		t.Errorf("error key %q params %v, want repo_label_clash naming api, Docs", key, params)
	}
	if ok, _ := e.assignments.IsAssigned(context.Background(), e.project.ID, repo.ID); ok {
		t.Errorf("the clashing repository was assigned")
	}
}

func TestSourceRepoReach_StoreErrors(t *testing.T) {
	boom := errors.New("boom")
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	e.labelOps.err = boom
	owner := e.projectUser(model.ProjectRoleOwner)

	if _, _, err := e.svc.AssignProjectRepo(context.Background(), owner, "TEST", repo.ID); !errors.Is(err, boom) {
		t.Errorf("assign error = %v, want the store's", err)
	}
	if err := e.svc.UnassignProjectRepo(context.Background(), owner, "TEST", repo.ID); !errors.Is(err, boom) {
		t.Errorf("unassign error = %v, want the store's", err)
	}
	if err := e.svc.DeleteNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme", repo.ID); !errors.Is(err, boom) {
		t.Errorf("delete error = %v, want the store's", err)
	}
	if len(e.recorder.stripped) != 0 || len(e.publisher.subjects) != 0 {
		t.Errorf("a failed change recorded events %v or published %v", e.recorder.stripped, e.publisher.subjects)
	}
}

func TestUnassignProjectRepo_RecordsStrippedLabels(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	info := e.projectUser(model.ProjectRoleOwner)
	if _, _, err := e.svc.AssignProjectRepo(context.Background(), info, "TEST", repo.ID); err != nil {
		t.Fatal(err)
	}
	stripped := []model.StrippedLabel{{WorkItemID: uuid.New(), ProjectID: e.project.ID, Label: model.ItemLabel{ID: uuid.New(), Name: "api"}}}
	e.labelOps.stripped = stripped

	if err := e.svc.UnassignProjectRepo(context.Background(), info, "TEST", repo.ID); err != nil {
		t.Fatal(err)
	}
	if len(e.recorder.stripped) != 1 || !slices.Equal(e.recorder.stripped[0], stripped) || e.recorder.infos[0] != info {
		t.Errorf("recorded %+v for %v, want the strip by the caller", e.recorder.stripped, e.recorder.infos)
	}

	// A change that fails records nothing.
	before := len(e.recorder.stripped)
	if err := e.svc.UnassignProjectRepo(context.Background(), info, "TEST", repo.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("second unassign: %v", err)
	}
	if len(e.recorder.stripped) != before {
		t.Errorf("a failed unassign recorded a strip")
	}
}

func TestDeleteNamespaceRepo_ReindexesItemsAndWritesNoEvents(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	refs := []model.ItemRef{{ID: uuid.New(), ProjectID: e.project.ID}, {ID: uuid.New(), ProjectID: e.project.ID}}
	e.labelOps.refs = refs

	if err := e.svc.DeleteNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme", repo.ID); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(e.labelOps.calls, []string{"DeleteRepo"}) {
		t.Errorf("label ops calls = %v, want one DeleteRepo", e.labelOps.calls)
	}
	var got []uuid.UUID
	for i, subject := range e.publisher.subjects {
		evt, ok := e.publisher.payloads[i].(model.EmbedIndexEvent)
		if subject != "embed.index" || !ok || evt.EntityType != model.EntityTypeWorkItem || evt.ProjectID == nil || *evt.ProjectID != e.project.ID {
			t.Errorf("published %q %#v, want embed.index of a work item of the project", subject, e.publisher.payloads[i])
			continue
		}
		got = append(got, evt.EntityID)
	}
	if !slices.Equal(got, []uuid.UUID{refs[0].ID, refs[1].ID}) {
		t.Errorf("re-indexed %v, want the two items", got)
	}
	if len(e.recorder.stripped) != 0 {
		t.Errorf("deleting a repository recorded unlabeled events: %v", e.recorder.stripped)
	}
}

func TestSourceRepoReach_RefusesWithoutLabelOps(t *testing.T) {
	e := newSRTestEnv(t)
	repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
	e.svc.SetLabelOps(nil, nil)
	owner := e.projectUser(model.ProjectRoleOwner)

	if _, _, err := e.svc.AssignProjectRepo(context.Background(), owner, "TEST", repo.ID); !errors.Is(err, errRepoLabelOpsNotConfigured) {
		t.Errorf("assign error = %v", err)
	}
	if err := e.svc.UnassignProjectRepo(context.Background(), owner, "TEST", repo.ID); !errors.Is(err, errRepoLabelOpsNotConfigured) {
		t.Errorf("unassign error = %v", err)
	}
	if err := e.svc.DeleteNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme", repo.ID); !errors.Is(err, errRepoLabelOpsNotConfigured) {
		t.Errorf("delete error = %v", err)
	}
	if _, err := e.svc.GetNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme", repo.ID); err != nil {
		t.Errorf("the refused delete removed the repository: %v", err)
	}
}

// --- automatic loom set-up ---

func TestCreateNamespaceRepo_RequestsALoomSetup(t *testing.T) {
	create := func(e *srTestEnv) (*model.SourceRepo, error) {
		return e.svc.CreateNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme",
			CreateSourceRepoInput{URL: "github.com/a/b"})
	}
	t.Run("with loom on, the new repository is requested without retry", func(t *testing.T) {
		e := newSRTestEnv(t)
		setups := &lwFakeSetups{}
		e.svc.SetLoomSetups(setups)
		repo, err := create(e)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := setups.requests[repo.ID]; !ok || got.retry || len(setups.requests) != 1 {
			t.Fatalf("requests = %+v, want one for %s without retry", setups.requests, repo.ID)
		}
	})
	t.Run("without loom, the create succeeds and nothing is requested", func(t *testing.T) {
		e := newSRTestEnv(t)
		if _, err := create(e); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a failed request still returns the repository", func(t *testing.T) {
		e := newSRTestEnv(t)
		setups := &lwFakeSetups{requestErr: errors.New("db down")}
		e.svc.SetLoomSetups(setups)
		repo, err := create(e)
		if err != nil || repo == nil {
			t.Fatalf("create = %v, %v", repo, err)
		}
	})
	t.Run("a rejected create requests nothing", func(t *testing.T) {
		e := newSRTestEnv(t)
		setups := &lwFakeSetups{}
		e.svc.SetLoomSetups(setups)
		_, err := e.svc.CreateNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleOwner), "acme",
			CreateSourceRepoInput{URL: "not a url"})
		if err == nil || len(setups.requests) != 0 {
			t.Fatalf("err %v, requests %+v", err, setups.requests)
		}
	})
}

func TestUpdateNamespaceRepo_LoomWorkspaceClearsTheSetup(t *testing.T) {
	update := func(t *testing.T, input UpdateSourceRepoInput, setups *lwFakeSetups) {
		t.Helper()
		e := newSRTestEnv(t)
		if setups != nil {
			e.svc.SetLoomSetups(setups)
		}
		repo := e.seedRepo(t, e.ns.ID, "https://github.com/a/b")
		if setups != nil {
			setups.Request(context.Background(), repo.ID, false)
		}
		if _, err := e.svc.UpdateNamespaceRepo(context.Background(), e.nsUser(model.NamespaceRoleAdmin), "acme", repo.ID, input); err != nil {
			t.Fatal(err)
		}
		if setups != nil && len(setups.cleared) > 0 && setups.cleared[0] != repo.ID {
			t.Fatalf("cleared %v, want %s", setups.cleared, repo.ID)
		}
	}
	t.Run("setting a workspace clears the set-up", func(t *testing.T) {
		s := &lwFakeSetups{}
		update(t, UpdateSourceRepoInput{LoomWorkspaceSet: true, LoomWorkspace: strPtrSR("w")}, s)
		if len(s.cleared) != 1 {
			t.Fatalf("cleared = %v", s.cleared)
		}
	})
	t.Run("unmapping clears the set-up", func(t *testing.T) {
		s := &lwFakeSetups{}
		update(t, UpdateSourceRepoInput{LoomWorkspaceSet: true}, s)
		if len(s.cleared) != 1 {
			t.Fatalf("cleared = %v", s.cleared)
		}
	})
	t.Run("an update that leaves loom_workspace out does not", func(t *testing.T) {
		s := &lwFakeSetups{}
		update(t, UpdateSourceRepoInput{Name: strPtrSR("Renamed")}, s)
		if len(s.cleared) != 0 {
			t.Fatalf("cleared = %v", s.cleared)
		}
	})
	t.Run("a failing clear does not fail the update", func(t *testing.T) {
		s := &lwFakeSetups{clearErr: errors.New("db down")}
		update(t, UpdateSourceRepoInput{LoomWorkspaceSet: true, LoomWorkspace: strPtrSR("w")}, s)
		if len(s.cleared) != 1 {
			t.Fatalf("cleared = %v", s.cleared)
		}
	})
	t.Run("without loom the update works", func(t *testing.T) {
		update(t, UpdateSourceRepoInput{LoomWorkspaceSet: true, LoomWorkspace: strPtrSR("w")}, nil)
	})
}
