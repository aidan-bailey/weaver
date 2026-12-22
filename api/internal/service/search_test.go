package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// --- mock embedding repo ---

type mockSearchEmbedding struct {
	results []model.SearchResult
	err     error
	// recorded args for assertions
	lastAccess model.SearchAccess
	lastFilter *model.SearchFilter
}

func (m *mockSearchEmbedding) SearchByVector(_ context.Context, _ []float32, filter *model.SearchFilter, access model.SearchAccess) ([]model.SearchResult, error) {
	m.lastAccess = access
	m.lastFilter = filter
	return m.results, m.err
}

// --- mock work item repo ---

type mockSearchWorkItems struct {
	results []model.SearchResult
	err     error
	// recorded args for assertions
	lastAccess model.SearchAccess
}

func (m *mockSearchWorkItems) SearchFTS(_ context.Context, _ string, access model.SearchAccess, _ int) ([]model.SearchResult, error) {
	m.lastAccess = access
	return m.results, m.err
}

// --- mock search members ---

type mockSearchMembers struct {
	memberships []model.ProjectMemberWithProject
	err         error
}

func (m *mockSearchMembers) ListByUser(_ context.Context, _ uuid.UUID) ([]model.ProjectMemberWithProject, error) {
	return m.memberships, m.err
}

// --- mock entity FTS repo (teams, queues, milestones) ---

type mockSearchEntityFTS struct {
	results []model.SearchResult
	err     error
	// recorded args for assertions
	called         bool
	lastProjectIDs []uuid.UUID
}

func (m *mockSearchEntityFTS) SearchFTS(_ context.Context, _ string, projectIDs []uuid.UUID, _ int) ([]model.SearchResult, error) {
	m.called = true
	m.lastProjectIDs = projectIDs
	return m.results, m.err
}

// --- mock search settings ---

type mockSearchSettings struct {
	settings map[string]*model.SystemSetting
}

func (m *mockSearchSettings) Get(_ context.Context, key string) (*model.SystemSetting, error) {
	if s, ok := m.settings[key]; ok {
		return s, nil
	}
	return nil, model.ErrNotFound
}

// membership is a tiny helper to build ProjectMemberWithProject for tests.
func membership(projectID uuid.UUID, role string) model.ProjectMemberWithProject {
	return model.ProjectMemberWithProject{
		ProjectMember: model.ProjectMember{ProjectID: projectID, Role: role},
	}
}

// membershipWithKey builds a membership that also carries the project key, as
// the real repository does — required by project-scope resolution.
func membershipWithKey(projectID uuid.UUID, key, role string) model.ProjectMemberWithProject {
	m := membership(projectID, role)
	m.ProjectKey = key
	return m
}

func TestSearchService_FeatureDisabled(t *testing.T) {
	svc := NewSearchService(
		&EmbeddingService{},
		&mockSearchEmbedding{},
		&mockSearchWorkItems{},
		&mockSearchEntityFTS{}, &mockSearchEntityFTS{}, &mockSearchEntityFTS{},
		&mockSearchMembers{},
		&mockSearchSettings{settings: map[string]*model.SystemSetting{}},
	)

	info := &model.AuthInfo{UserID: uuid.New()}
	_, err := svc.Search(context.Background(), info, &model.SearchFilter{Query: "test"})
	if err != model.ErrFeatureDisabled {
		t.Fatalf("expected ErrFeatureDisabled, got %v", err)
	}
}

func TestSearchService_SemanticEnabled(t *testing.T) {
	svc := NewSearchService(
		&EmbeddingService{},
		&mockSearchEmbedding{},
		&mockSearchWorkItems{},
		&mockSearchEntityFTS{}, &mockSearchEntityFTS{}, &mockSearchEntityFTS{},
		&mockSearchMembers{
			memberships: []model.ProjectMemberWithProject{membership(uuid.New(), model.ProjectRoleOwner)},
		},
		&mockSearchSettings{
			settings: map[string]*model.SystemSetting{
				model.SettingFeatureSemanticSearch: {Key: model.SettingFeatureSemanticSearch, Value: []byte("true")},
			},
		},
	)

	enabled := svc.SemanticEnabled(context.Background())
	if !enabled {
		t.Fatal("expected SemanticEnabled to return true")
	}
}

func TestSearchService_SemanticDisabled(t *testing.T) {
	svc := NewSearchService(
		&EmbeddingService{},
		&mockSearchEmbedding{},
		&mockSearchWorkItems{},
		&mockSearchEntityFTS{}, &mockSearchEntityFTS{}, &mockSearchEntityFTS{},
		&mockSearchMembers{},
		&mockSearchSettings{settings: map[string]*model.SystemSetting{}},
	)

	enabled := svc.SemanticEnabled(context.Background())
	if enabled {
		t.Fatal("expected SemanticEnabled to return false")
	}
}

func TestSearchService_SearchFTS(t *testing.T) {
	projectID := uuid.New()
	itemID := uuid.New()
	num := 42

	svc := NewSearchService(
		&EmbeddingService{},
		&mockSearchEmbedding{},
		&mockSearchWorkItems{
			results: []model.SearchResult{
				{EntityType: "work_item", EntityID: itemID, ProjectID: &projectID, Content: "[task] Fix login", ProjectKey: "TF", ItemNumber: &num},
			},
		},
		&mockSearchEntityFTS{}, &mockSearchEntityFTS{}, &mockSearchEntityFTS{},
		&mockSearchMembers{
			memberships: []model.ProjectMemberWithProject{membership(projectID, model.ProjectRoleMember)},
		},
		&mockSearchSettings{settings: map[string]*model.SystemSetting{}},
	)

	info := &model.AuthInfo{UserID: uuid.New()}
	results, err := svc.SearchFTS(context.Background(), info, &model.SearchFilter{Query: "fix login", Limit: 20})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].EntityID != itemID {
		t.Errorf("expected entity ID %s, got %s", itemID, results[0].EntityID)
	}
}

func TestSearchService_FTSStatusFields(t *testing.T) {
	projectID := uuid.New()
	itemID := uuid.New()
	num := 7

	svc := NewSearchService(
		&EmbeddingService{},
		&mockSearchEmbedding{},
		&mockSearchWorkItems{
			results: []model.SearchResult{
				{
					EntityType:     "work_item",
					EntityID:       itemID,
					ProjectID:      &projectID,
					Content:        "[task] Done item",
					ProjectKey:     "TF",
					ItemNumber:     &num,
					Status:         "done",
					StatusCategory: "done",
				},
			},
		},
		&mockSearchEntityFTS{}, &mockSearchEntityFTS{}, &mockSearchEntityFTS{},
		&mockSearchMembers{
			memberships: []model.ProjectMemberWithProject{membership(projectID, model.ProjectRoleMember)},
		},
		&mockSearchSettings{settings: map[string]*model.SystemSetting{}},
	)

	info := &model.AuthInfo{UserID: uuid.New()}
	results, err := svc.SearchFTS(context.Background(), info, &model.SearchFilter{Query: "done item", Limit: 20})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].Status != "done" {
		t.Errorf("expected status 'done', got %q", results[0].Status)
	}
	if results[0].StatusCategory != "done" {
		t.Errorf("expected status_category 'done', got %q", results[0].StatusCategory)
	}
}

func TestSearchService_ProjectIDFiltering(t *testing.T) {
	allowedProject := uuid.New()
	disallowedProject := uuid.New()

	workItemMock := &mockSearchWorkItems{results: []model.SearchResult{}}
	svc := NewSearchService(
		&EmbeddingService{},
		&mockSearchEmbedding{results: []model.SearchResult{}},
		workItemMock,
		&mockSearchEntityFTS{}, &mockSearchEntityFTS{}, &mockSearchEntityFTS{},
		&mockSearchMembers{
			memberships: []model.ProjectMemberWithProject{membership(allowedProject, model.ProjectRoleMember)},
		},
		&mockSearchSettings{settings: map[string]*model.SystemSetting{}},
	)

	info := &model.AuthInfo{UserID: uuid.New()}
	filter := &model.SearchFilter{
		Query:      "test",
		ProjectIDs: []uuid.UUID{allowedProject, disallowedProject},
	}

	if _, err := svc.SearchFTS(context.Background(), info, filter); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// The disallowed project must not leak through — only the allowed one should
	// survive the intersection.
	if got := workItemMock.lastAccess.FullProjectIDs; len(got) != 1 || got[0] != allowedProject {
		t.Errorf("expected full access to contain only %s, got %v", allowedProject, got)
	}
	if len(workItemMock.lastAccess.CustomerProjectIDs) != 0 {
		t.Errorf("expected no customer projects, got %v", workItemMock.lastAccess.CustomerProjectIDs)
	}
}

// TestSearchService_CustomerRoleSplit verifies that customer-role memberships
// are partitioned into CustomerProjectIDs (not FullProjectIDs) and the caller's
// UserID is propagated — so downstream SQL can scope customer results to their
// own portal tickets.
func TestSearchService_CustomerRoleSplit(t *testing.T) {
	ownedProject := uuid.New()
	customerProject := uuid.New()
	userID := uuid.New()

	workItemMock := &mockSearchWorkItems{}
	embeddingMock := &mockSearchEmbedding{}

	svc := NewSearchService(
		&EmbeddingService{},
		embeddingMock,
		workItemMock,
		&mockSearchEntityFTS{}, &mockSearchEntityFTS{}, &mockSearchEntityFTS{},
		&mockSearchMembers{
			memberships: []model.ProjectMemberWithProject{
				membership(ownedProject, model.ProjectRoleOwner),
				membership(customerProject, model.ProjectRoleCustomer),
			},
		},
		&mockSearchSettings{settings: map[string]*model.SystemSetting{}},
	)

	info := &model.AuthInfo{UserID: userID}
	if _, err := svc.SearchFTS(context.Background(), info, &model.SearchFilter{Query: "q", Limit: 20}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	access := workItemMock.lastAccess
	if access.UserID != userID {
		t.Errorf("expected access.UserID=%s, got %s", userID, access.UserID)
	}
	if len(access.FullProjectIDs) != 1 || access.FullProjectIDs[0] != ownedProject {
		t.Errorf("expected full project %s, got %v", ownedProject, access.FullProjectIDs)
	}
	if len(access.CustomerProjectIDs) != 1 || access.CustomerProjectIDs[0] != customerProject {
		t.Errorf("expected customer project %s, got %v", customerProject, access.CustomerProjectIDs)
	}
}

// TestSearchService_CustomerOnly verifies that a user who is only a customer
// (no other memberships) ends up with zero full-access projects and only
// customer projects passed through.
func TestSearchService_CustomerOnly(t *testing.T) {
	customerProject := uuid.New()
	userID := uuid.New()

	workItemMock := &mockSearchWorkItems{}
	svc := NewSearchService(
		&EmbeddingService{},
		&mockSearchEmbedding{},
		workItemMock,
		&mockSearchEntityFTS{}, &mockSearchEntityFTS{}, &mockSearchEntityFTS{},
		&mockSearchMembers{
			memberships: []model.ProjectMemberWithProject{
				membership(customerProject, model.ProjectRoleCustomer),
			},
		},
		&mockSearchSettings{settings: map[string]*model.SystemSetting{}},
	)

	info := &model.AuthInfo{UserID: userID}
	if _, err := svc.SearchFTS(context.Background(), info, &model.SearchFilter{Query: "q", Limit: 20}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	access := workItemMock.lastAccess
	if len(access.FullProjectIDs) != 0 {
		t.Errorf("expected no full-access projects, got %v", access.FullProjectIDs)
	}
	if len(access.CustomerProjectIDs) != 1 || access.CustomerProjectIDs[0] != customerProject {
		t.Errorf("expected customer project %s, got %v", customerProject, access.CustomerProjectIDs)
	}
	if access.UserID != userID {
		t.Errorf("expected user id %s, got %s", userID, access.UserID)
	}
}

// TestSearchService_FTSMultiEntity verifies that SearchFTS queries all entity
// types (work items, teams, queues, milestones) and merges results.
func TestSearchService_FTSMultiEntity(t *testing.T) {
	projectID := uuid.New()
	itemID := uuid.New()
	teamID := uuid.New()
	queueID := uuid.New()
	milestoneID := uuid.New()
	num := 1

	svc := NewSearchService(
		&EmbeddingService{},
		&mockSearchEmbedding{},
		&mockSearchWorkItems{results: []model.SearchResult{
			{EntityType: "work_item", EntityID: itemID, ProjectID: &projectID, Content: "[task] Test", ItemNumber: &num},
		}},
		&mockSearchEntityFTS{results: []model.SearchResult{
			{EntityType: "team", EntityID: teamID, ProjectID: &projectID, Content: "Team: Backend"},
		}},
		&mockSearchEntityFTS{results: []model.SearchResult{
			{EntityType: "queue", EntityID: queueID, ProjectID: &projectID, Content: "Queue: Support"},
		}},
		&mockSearchEntityFTS{results: []model.SearchResult{
			{EntityType: "milestone", EntityID: milestoneID, ProjectID: &projectID, Content: "Milestone: v1"},
		}},
		&mockSearchMembers{
			memberships: []model.ProjectMemberWithProject{membership(projectID, model.ProjectRoleMember)},
		},
		&mockSearchSettings{settings: map[string]*model.SystemSetting{}},
	)

	info := &model.AuthInfo{UserID: uuid.New()}
	results, err := svc.SearchFTS(context.Background(), info, &model.SearchFilter{Query: "test", Limit: 20})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 4 {
		t.Fatalf("expected 4 results (1 per entity type), got %d", len(results))
	}

	typeSet := map[string]bool{}
	for _, r := range results {
		typeSet[r.EntityType] = true
	}
	for _, et := range []string{"work_item", "team", "queue", "milestone"} {
		if !typeSet[et] {
			t.Errorf("expected entity type %s in results", et)
		}
	}
}

// TestSearchService_FTSEntityTypeFilter verifies that entity_type filter
// restricts which entity types are queried.
func TestSearchService_FTSEntityTypeFilter(t *testing.T) {
	projectID := uuid.New()
	teamID := uuid.New()

	teamMock := &mockSearchEntityFTS{results: []model.SearchResult{
		{EntityType: "team", EntityID: teamID, ProjectID: &projectID, Content: "Team: Backend"},
	}}
	queueMock := &mockSearchEntityFTS{results: []model.SearchResult{
		{EntityType: "queue", EntityID: uuid.New(), ProjectID: &projectID, Content: "Queue: Support"},
	}}

	svc := NewSearchService(
		&EmbeddingService{},
		&mockSearchEmbedding{},
		&mockSearchWorkItems{},
		teamMock, queueMock, &mockSearchEntityFTS{},
		&mockSearchMembers{
			memberships: []model.ProjectMemberWithProject{membership(projectID, model.ProjectRoleMember)},
		},
		&mockSearchSettings{settings: map[string]*model.SystemSetting{}},
	)

	info := &model.AuthInfo{UserID: uuid.New()}
	results, err := svc.SearchFTS(context.Background(), info, &model.SearchFilter{
		Query:       "test",
		EntityTypes: []string{"team"},
		Limit:       20,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Only team results should be returned (queue filtered out, work items filtered out)
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].EntityType != "team" {
		t.Errorf("expected entity type 'team', got %s", results[0].EntityType)
	}
}

// --- project scoping (TF-432) ---

// newScopeTestService builds a SearchService whose members repo knows about the
// given memberships, capturing the FTS mocks so tests can assert on the project
// IDs each one received.
func newScopeTestService(memberships []model.ProjectMemberWithProject) (*SearchService, *mockSearchWorkItems, *mockSearchEntityFTS) {
	workItems := &mockSearchWorkItems{}
	teams := &mockSearchEntityFTS{}
	svc := NewSearchService(
		&EmbeddingService{},
		&mockSearchEmbedding{},
		workItems,
		teams, &mockSearchEntityFTS{}, &mockSearchEntityFTS{},
		&mockSearchMembers{memberships: memberships},
		&mockSearchSettings{settings: map[string]*model.SystemSetting{}},
	)
	return svc, workItems, teams
}

func TestSearchService_ResolveProjectScope(t *testing.T) {
	tf := uuid.New()
	ops := uuid.New()
	info := &model.AuthInfo{UserID: uuid.New()}
	memberships := []model.ProjectMemberWithProject{
		membershipWithKey(tf, "TF", model.ProjectRoleMember),
		membershipWithKey(ops, "OPS", model.ProjectRoleCustomer),
	}

	tests := []struct {
		name    string
		key     string
		want    uuid.UUID
		wantErr error
	}{
		{name: "exact key", key: "TF", want: tf},
		{name: "customer membership still resolves", key: "OPS", want: ops},
		{name: "case-insensitive key", key: "tf", want: tf},
		{name: "surrounding whitespace", key: "  TF  ", want: tf},
		{name: "empty key", key: "   ", wantErr: model.ErrValidation},
		{name: "unknown key", key: "NOPE", wantErr: model.ErrForbidden},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, _ := newScopeTestService(memberships)
			got, err := svc.ResolveProjectScope(context.Background(), info, tc.key, "")
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("expected error %v, got %v", tc.wantErr, err)
				}
				if got != uuid.Nil {
					t.Errorf("expected uuid.Nil on error, got %s", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("expected %s, got %s", tc.want, got)
			}
		})
	}
}

// A project the caller is not a member of is indistinguishable from one that
// does not exist: both are ErrForbidden, so the endpoint leaks no existence.
func TestSearchService_ResolveProjectScope_NonMember(t *testing.T) {
	info := &model.AuthInfo{UserID: uuid.New()}
	svc, _, _ := newScopeTestService([]model.ProjectMemberWithProject{
		membershipWithKey(uuid.New(), "TF", model.ProjectRoleMember),
	})

	_, notMemberErr := svc.ResolveProjectScope(context.Background(), info, "SECRET", "")
	_, unknownErr := svc.ResolveProjectScope(context.Background(), info, "DOESNOTEXIST", "")

	if !errors.Is(notMemberErr, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for a non-member project, got %v", notMemberErr)
	}
	if !errors.Is(unknownErr, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for an unknown project, got %v", unknownErr)
	}
}

func TestSearchService_ResolveProjectScope_MembershipError(t *testing.T) {
	svc := NewSearchService(
		&EmbeddingService{},
		&mockSearchEmbedding{},
		&mockSearchWorkItems{},
		&mockSearchEntityFTS{}, &mockSearchEntityFTS{}, &mockSearchEntityFTS{},
		&mockSearchMembers{err: errors.New("boom")},
		&mockSearchSettings{settings: map[string]*model.SystemSetting{}},
	)

	_, err := svc.ResolveProjectScope(context.Background(), &model.AuthInfo{UserID: uuid.New()}, "TF", "")
	if err == nil {
		t.Fatal("expected an error when listing memberships fails")
	}
	if errors.Is(err, model.ErrForbidden) {
		t.Fatal("a repository failure must not be reported as forbidden")
	}
}

// FTS: with a scope set, every project-scoped source sees only that project.
func TestSearchService_FTSProjectScope(t *testing.T) {
	tf := uuid.New()
	other := uuid.New()

	svc, workItems, teams := newScopeTestService([]model.ProjectMemberWithProject{
		membershipWithKey(tf, "TF", model.ProjectRoleMember),
		membershipWithKey(other, "OTHER", model.ProjectRoleOwner),
	})

	info := &model.AuthInfo{UserID: uuid.New()}
	if _, err := svc.SearchFTS(context.Background(), info, &model.SearchFilter{
		Query:          "test",
		Limit:          20,
		ScopeProjectID: &tf,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := workItems.lastAccess.FullProjectIDs; len(got) != 1 || got[0] != tf {
		t.Errorf("expected work item search scoped to %s, got %v", tf, got)
	}
	if got := teams.lastProjectIDs; len(got) != 1 || got[0] != tf {
		t.Errorf("expected team search scoped to %s, got %v", tf, got)
	}
}

// Omitting the scope must preserve the pre-TF-432 behaviour exactly.
func TestSearchService_FTSWithoutProjectScope(t *testing.T) {
	tf := uuid.New()
	other := uuid.New()

	svc, workItems, teams := newScopeTestService([]model.ProjectMemberWithProject{
		membershipWithKey(tf, "TF", model.ProjectRoleMember),
		membershipWithKey(other, "OTHER", model.ProjectRoleOwner),
	})

	info := &model.AuthInfo{UserID: uuid.New()}
	if _, err := svc.SearchFTS(context.Background(), info, &model.SearchFilter{Query: "test", Limit: 20}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := workItems.lastAccess.FullProjectIDs; len(got) != 2 {
		t.Errorf("expected both projects to be searched, got %v", got)
	}
	if got := teams.lastProjectIDs; len(got) != 2 {
		t.Errorf("expected both projects to be searched for teams, got %v", got)
	}
}

// A caller who is only a customer in the scoped project keeps the customer
// restriction: scoping must never promote them to full access.
func TestSearchService_FTSProjectScopeCustomerRole(t *testing.T) {
	customerProject := uuid.New()
	ownedProject := uuid.New()
	userID := uuid.New()

	svc, workItems, teams := newScopeTestService([]model.ProjectMemberWithProject{
		membershipWithKey(customerProject, "CUST", model.ProjectRoleCustomer),
		membershipWithKey(ownedProject, "OWN", model.ProjectRoleOwner),
	})

	info := &model.AuthInfo{UserID: userID}
	if _, err := svc.SearchFTS(context.Background(), info, &model.SearchFilter{
		Query:          "test",
		Limit:          20,
		ScopeProjectID: &customerProject,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	access := workItems.lastAccess
	if len(access.FullProjectIDs) != 0 {
		t.Errorf("expected no full-access projects, got %v", access.FullProjectIDs)
	}
	if len(access.CustomerProjectIDs) != 1 || access.CustomerProjectIDs[0] != customerProject {
		t.Errorf("expected customer project %s, got %v", customerProject, access.CustomerProjectIDs)
	}
	if access.UserID != userID {
		t.Errorf("expected user id %s, got %s", userID, access.UserID)
	}
	// Teams/queues/milestones are full-access only, so a customer-scoped search
	// must hand them an empty project list.
	if !teams.called {
		t.Fatal("expected the team FTS source to be consulted")
	}
	if len(teams.lastProjectIDs) != 0 {
		t.Errorf("expected no full-access projects for team search, got %v", teams.lastProjectIDs)
	}
}

// Scoping to a project the caller cannot see yields no access at all — it must
// never fall back to a global search.
func TestSearchService_FTSProjectScopeUnreachableProject(t *testing.T) {
	tf := uuid.New()
	foreign := uuid.New()

	svc, workItems, teams := newScopeTestService([]model.ProjectMemberWithProject{
		membershipWithKey(tf, "TF", model.ProjectRoleMember),
	})

	info := &model.AuthInfo{UserID: uuid.New()}
	if _, err := svc.SearchFTS(context.Background(), info, &model.SearchFilter{
		Query:          "test",
		Limit:          20,
		ScopeProjectID: &foreign,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if workItems.lastAccess.HasAny() {
		t.Errorf("expected empty access, got %+v", workItems.lastAccess)
	}
	if len(teams.lastProjectIDs) != 0 {
		t.Errorf("expected empty project list for teams, got %v", teams.lastProjectIDs)
	}
}

// Semantic: the scope travels on the filter and the RBAC access set stays the
// caller's full reach, so `project` results are not scoped away.
func TestSearchService_SemanticProjectScope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"embeddings":[[0.1,0.2,0.3]]}`)
	}))
	defer srv.Close()

	tf := uuid.New()
	other := uuid.New()

	embeddings := &mockSearchEmbedding{}
	svc := NewSearchService(
		NewEmbeddingService(srv.URL, "test-model"),
		embeddings,
		&mockSearchWorkItems{},
		&mockSearchEntityFTS{}, &mockSearchEntityFTS{}, &mockSearchEntityFTS{},
		&mockSearchMembers{memberships: []model.ProjectMemberWithProject{
			membershipWithKey(tf, "TF", model.ProjectRoleMember),
			membershipWithKey(other, "OTHER", model.ProjectRoleOwner),
		}},
		&mockSearchSettings{settings: map[string]*model.SystemSetting{}},
	)

	info := &model.AuthInfo{UserID: uuid.New()}
	if _, err := svc.SearchSemantic(context.Background(), info, &model.SearchFilter{
		Query:          "test",
		Limit:          20,
		ScopeProjectID: &tf,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if embeddings.lastFilter == nil || embeddings.lastFilter.ScopeProjectID == nil {
		t.Fatal("expected the project scope to reach the embedding repository")
	}
	if *embeddings.lastFilter.ScopeProjectID != tf {
		t.Errorf("expected scope %s, got %s", tf, *embeddings.lastFilter.ScopeProjectID)
	}
	// Access must stay unscoped so `project` rows from OTHER survive the
	// carve-out applied in SQL.
	if len(embeddings.lastAccess.FullProjectIDs) != 2 {
		t.Errorf("expected access to keep both projects, got %v", embeddings.lastAccess.FullProjectIDs)
	}
}

// inNamespace builds a membership with a project key in the given namespace.
func inNamespace(projectID uuid.UUID, key, role, ns string) model.ProjectMemberWithProject {
	m := membershipWithKey(projectID, key, role)
	m.NamespaceSlug = ns
	return m
}

func TestSearchService_ResolveNamespaceScope(t *testing.T) {
	a1, a2, b1, cust := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	info := &model.AuthInfo{UserID: uuid.New()}
	memberships := []model.ProjectMemberWithProject{
		inNamespace(a1, "A1", model.ProjectRoleMember, "acme"),
		inNamespace(a2, "A2", model.ProjectRoleOwner, "acme"),
		inNamespace(cust, "CU", model.ProjectRoleCustomer, "acme"),
		inNamespace(b1, "B1", model.ProjectRoleMember, "default"),
	}

	tests := []struct {
		name    string
		slug    string
		want    []uuid.UUID
		wantErr error
	}{
		{name: "every membership in the namespace, customers included", slug: "acme", want: []uuid.UUID{a1, a2, cust}},
		{name: "case-insensitive and trimmed", slug: "  ACME ", want: []uuid.UUID{a1, a2, cust}},
		{name: "default namespace", slug: "default", want: []uuid.UUID{b1}},
		{name: "empty slug", slug: "  ", wantErr: model.ErrValidation},
		{name: "no visible projects", slug: "secret", wantErr: model.ErrForbidden},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, _ := newScopeTestService(memberships)
			got, err := svc.ResolveNamespaceScope(context.Background(), info, tc.slug)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("expected error %v, got %v", tc.wantErr, err)
				}
				if len(got) != 0 {
					t.Errorf("expected no project IDs on error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("expected %v, got %v", tc.want, got)
			}
		})
	}
}

func TestSearchService_ResolveNamespaceScope_MembershipError(t *testing.T) {
	svc := NewSearchService(
		&EmbeddingService{},
		&mockSearchEmbedding{},
		&mockSearchWorkItems{},
		&mockSearchEntityFTS{}, &mockSearchEntityFTS{}, &mockSearchEntityFTS{},
		&mockSearchMembers{err: errors.New("boom")},
		&mockSearchSettings{settings: map[string]*model.SystemSetting{}},
	)

	_, err := svc.ResolveNamespaceScope(context.Background(), &model.AuthInfo{UserID: uuid.New()}, "acme")
	if err == nil {
		t.Fatal("expected an error when listing memberships fails")
	}
	if errors.Is(err, model.ErrForbidden) {
		t.Fatal("a repository failure must not be reported as forbidden")
	}
}

// Project keys are unique per namespace, not globally: with a namespace, the
// key resolves only among that namespace's memberships.
func TestSearchService_ResolveProjectScope_WithinNamespace(t *testing.T) {
	acmeTF, defaultTF := uuid.New(), uuid.New()
	info := &model.AuthInfo{UserID: uuid.New()}
	memberships := []model.ProjectMemberWithProject{
		inNamespace(acmeTF, "TF", model.ProjectRoleMember, "acme"),
		inNamespace(defaultTF, "TF", model.ProjectRoleMember, "default"),
	}

	tests := []struct {
		name      string
		key       string
		namespace string
		want      uuid.UUID
		wantErr   error
	}{
		{name: "default namespace", key: "TF", namespace: "default", want: defaultTF},
		{name: "acme namespace", key: "TF", namespace: "acme", want: acmeTF},
		{name: "namespace case-insensitive", key: "tf", namespace: "ACME", want: acmeTF},
		{name: "key not in namespace", key: "TF", namespace: "other", wantErr: model.ErrForbidden},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, _ := newScopeTestService(memberships)
			got, err := svc.ResolveProjectScope(context.Background(), info, tc.key, tc.namespace)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("expected error %v, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("expected %s, got %s", tc.want, got)
			}
		})
	}
}

// Results in a project where the caller is only a customer are marked, so the
// handler can link them to the portal instead of the staff item page.
func TestSearchService_MarksCustomerResults(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"embeddings":[[0.1,0.2,0.3]]}`)
	}))
	defer srv.Close()

	cust, own := uuid.New(), uuid.New()
	hits := func() []model.SearchResult {
		return []model.SearchResult{
			{EntityType: model.EntityTypeWorkItem, EntityID: uuid.New(), ProjectID: &cust, ProjectKey: "CU"},
			{EntityType: model.EntityTypeWorkItem, EntityID: uuid.New(), ProjectID: &own, ProjectKey: "OWN"},
		}
	}
	svc := NewSearchService(
		NewEmbeddingService(srv.URL, "test-model"),
		&mockSearchEmbedding{results: hits()},
		&mockSearchWorkItems{results: hits()},
		&mockSearchEntityFTS{}, &mockSearchEntityFTS{}, &mockSearchEntityFTS{},
		&mockSearchMembers{memberships: []model.ProjectMemberWithProject{
			membershipWithKey(cust, "CU", model.ProjectRoleCustomer),
			membershipWithKey(own, "OWN", model.ProjectRoleOwner),
		}},
		&mockSearchSettings{settings: map[string]*model.SystemSetting{}},
	)
	info := &model.AuthInfo{UserID: uuid.New()}
	filter := &model.SearchFilter{Query: "test", Limit: 20}

	fts, err := svc.SearchFTS(context.Background(), info, filter)
	if err != nil {
		t.Fatalf("SearchFTS: %v", err)
	}
	sem, err := svc.SearchSemantic(context.Background(), info, filter)
	if err != nil {
		t.Fatalf("SearchSemantic: %v", err)
	}
	for name, results := range map[string][]model.SearchResult{"fts": fts, "semantic": sem} {
		if len(results) != 2 {
			t.Fatalf("%s: expected 2 results, got %d", name, len(results))
		}
		if !results[0].CustomerProject {
			t.Errorf("%s: expected the customer-project hit to be marked", name)
		}
		if results[1].CustomerProject {
			t.Errorf("%s: expected the owner-project hit to be unmarked", name)
		}
	}
}

// newIssueSearchService wires a SearchService whose caller holds the
// memberships, with a recording repository for GitHub issues.
func newIssueSearchService(memberships ...model.ProjectMemberWithProject) (*SearchService, *mockSearchEntityFTS) {
	issues := &mockSearchEntityFTS{results: []model.SearchResult{{EntityType: model.EntityTypeGitHubIssue, EntityID: uuid.New()}}}
	svc := NewSearchService(
		&EmbeddingService{},
		&mockSearchEmbedding{},
		&mockSearchWorkItems{},
		&mockSearchEntityFTS{}, &mockSearchEntityFTS{}, &mockSearchEntityFTS{},
		&mockSearchMembers{memberships: memberships},
		&mockSearchSettings{settings: map[string]*model.SystemSetting{}},
	).WithGitHubIssues(issues)
	return svc, issues
}

func TestSearchFTS_GitHubIssuesOnlyWhenNamed(t *testing.T) {
	full := uuid.New()
	for _, c := range []struct {
		types []string
		named bool
	}{
		{nil, false},
		{[]string{model.EntityTypeWorkItem}, false},
		{[]string{model.EntityTypeWorkItem, model.EntityTypeGitHubIssue}, true},
	} {
		svc, issues := newIssueSearchService(membership(full, model.ProjectRoleViewer))
		results, err := svc.SearchFTS(context.Background(), &model.AuthInfo{UserID: uuid.New()},
			&model.SearchFilter{Query: "login", EntityTypes: c.types, Limit: 20})
		if err != nil {
			t.Fatalf("SearchFTS %v: %v", c.types, err)
		}
		want := 0
		if c.named {
			want = 1
		}
		if issues.called != c.named || len(results) != want {
			t.Errorf("types %v: repository called %v with %d results, want %v", c.types, issues.called, len(results), c.named)
		}
		if c.named && !slices.Equal(issues.lastProjectIDs, []uuid.UUID{full}) {
			t.Errorf("types %v: projects = %v, want %v", c.types, issues.lastProjectIDs, full)
		}
	}
}

func TestSearchFTS_GitHubIssues_CustomerAndScope(t *testing.T) {
	full, second, customer := uuid.New(), uuid.New(), uuid.New()
	for name, c := range map[string]struct {
		scope *uuid.UUID
		want  []uuid.UUID
	}{
		"unscoped":                   {nil, []uuid.UUID{full, second}},
		"scoped":                     {&second, []uuid.UUID{second}},
		"scoped to a customer's own": {&customer, nil},
	} {
		svc, issues := newIssueSearchService(
			membership(full, model.ProjectRoleMember),
			membership(second, model.ProjectRoleOwner),
			membership(customer, model.ProjectRoleCustomer),
		)
		_, err := svc.SearchFTS(context.Background(), &model.AuthInfo{UserID: uuid.New()},
			&model.SearchFilter{Query: "login", EntityTypes: []string{model.EntityTypeGitHubIssue}, ScopeProjectID: c.scope, Limit: 20})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !issues.called || !slices.Equal(issues.lastProjectIDs, c.want) {
			t.Errorf("%s: called %v with %v, want %v", name, issues.called, issues.lastProjectIDs, c.want)
		}
	}
}

// Without WithGitHubIssues the type finds nothing.
func TestSearchFTS_GitHubIssuesUnset(t *testing.T) {
	svc, _, _ := newScopeTestService([]model.ProjectMemberWithProject{membership(uuid.New(), model.ProjectRoleOwner)})
	results, err := svc.SearchFTS(context.Background(), &model.AuthInfo{UserID: uuid.New()},
		&model.SearchFilter{Query: "login", EntityTypes: []string{model.EntityTypeGitHubIssue}, Limit: 20})
	if err != nil || len(results) != 0 {
		t.Fatalf("SearchFTS = %v, %v; want nothing", results, err)
	}
}

func TestSearchFTS_GitHubIssuesError(t *testing.T) {
	svc, issues := newIssueSearchService(membership(uuid.New(), model.ProjectRoleOwner))
	issues.err = errors.New("db down")
	_, err := svc.SearchFTS(context.Background(), &model.AuthInfo{UserID: uuid.New()},
		&model.SearchFilter{Query: "login", EntityTypes: []string{model.EntityTypeGitHubIssue}, Limit: 20})
	if !errors.Is(err, issues.err) {
		t.Fatalf("error = %v, want the repository's", err)
	}
}
