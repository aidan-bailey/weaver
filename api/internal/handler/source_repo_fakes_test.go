package handler

import (
	"context"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

type srFakeCatalog struct {
	repos   map[uuid.UUID]*model.SourceRepo
	deleted map[uuid.UUID]bool

	// ListAcross: namespaces labelling rows, repo -> linked projects, the
	// last call's arguments, and a knob that makes it report more rows.
	namespaces       map[uuid.UUID]*model.Namespace
	links            map[uuid.UUID][]uuid.UUID
	acrossCalls      int
	acrossCatalogIDs []uuid.UUID
	acrossProjectIDs []uuid.UUID
	acrossHasMore    bool

	updateCalls int // Update calls, whether or not they found the repository
}

func newSRFakeCatalog() *srFakeCatalog {
	return &srFakeCatalog{repos: map[uuid.UUID]*model.SourceRepo{}, deleted: map[uuid.UUID]bool{}}
}

func (f *srFakeCatalog) Create(_ context.Context, r *model.SourceRepo) error {
	for id, e := range f.repos {
		if !f.deleted[id] && e.NamespaceID == r.NamespaceID && strings.EqualFold(e.URL, r.URL) {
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
		if f.deleted[id] || r.NamespaceID != nsID || (!includeArchived && r.Archived != nil && *r.Archived) {
			continue
		}
		out = append(out, *r)
	}
	return out, nil
}

// ListAcross returns the repositories of the catalog namespaces, plus those
// linked to one of projectIDs, sorted like the SQL query.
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
		if !slices.Contains(catalogNamespaceIDs, r.NamespaceID) && len(linked) == 0 {
			continue
		}
		row := model.ScopedSourceRepo{Repo: *r, LinkedProjectIDs: linked}
		if ns := f.namespaces[r.NamespaceID]; ns != nil {
			row.NamespaceSlug, row.NamespaceName = ns.Slug, ns.DisplayName
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Repo.Name < out[j].Repo.Name })
	return out, f.acrossHasMore, nil
}

func (f *srFakeCatalog) Update(_ context.Context, r *model.SourceRepo) error {
	f.updateCalls++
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
	pairs   map[[2]uuid.UUID]bool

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
	created := !f.pairs[key]
	f.pairs[key] = true
	return created, nil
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
		if r, ok := f.catalog.repos[key[1]]; ok && key[0] == projectID && !f.catalog.deleted[key[1]] {
			out = append(out, *r)
		}
	}
	return out, nil
}

type srFakeLinks struct {
	catalog     *srFakeCatalog
	assignments *srFakeAssignments
	links       map[[2]uuid.UUID]model.WorkItemSourceRepo
}

func newSRFakeLinks(c *srFakeCatalog, a *srFakeAssignments) *srFakeLinks {
	return &srFakeLinks{catalog: c, assignments: a, links: map[[2]uuid.UUID]model.WorkItemSourceRepo{}}
}

func (f *srFakeLinks) Link(_ context.Context, itemID, repoID, userID uuid.UUID) (bool, error) {
	key := [2]uuid.UUID{itemID, repoID}
	if _, ok := f.links[key]; ok {
		return false, nil
	}
	f.links[key] = model.WorkItemSourceRepo{LinkedBy: userID, LinkedAt: time.Now().UTC()}
	return true, nil
}

func (f *srFakeLinks) LinkMany(ctx context.Context, itemID uuid.UUID, repoIDs []uuid.UUID, userID uuid.UUID) error {
	for _, id := range repoIDs {
		f.Link(ctx, itemID, id, userID)
	}
	return nil
}

func (f *srFakeLinks) Unlink(_ context.Context, itemID, repoID uuid.UUID) error {
	key := [2]uuid.UUID{itemID, repoID}
	if _, ok := f.links[key]; !ok {
		return model.ErrNotFound
	}
	delete(f.links, key)
	return nil
}

func (f *srFakeLinks) ListByWorkItem(_ context.Context, itemID, projectID uuid.UUID) ([]model.WorkItemSourceRepo, error) {
	var out []model.WorkItemSourceRepo
	for key, l := range f.links {
		repo, ok := f.catalog.repos[key[1]]
		if key[0] != itemID || !ok || f.catalog.deleted[key[1]] {
			continue
		}
		l.SourceRepo = *repo
		l.Assigned = f.assignments.pairs[[2]uuid.UUID{projectID, key[1]}]
		out = append(out, l)
	}
	return out, nil
}

func (f *srFakeLinks) ListSummariesByWorkItems(_ context.Context, workItemIDs []uuid.UUID) (map[uuid.UUID][]model.WorkItemRepoSummary, error) {
	wanted := make(map[uuid.UUID]bool, len(workItemIDs))
	for _, id := range workItemIDs {
		wanted[id] = true
	}
	out := make(map[uuid.UUID][]model.WorkItemRepoSummary)
	for key := range f.links {
		if !wanted[key[0]] {
			continue
		}
		repo, ok := f.catalog.repos[key[1]]
		if !ok || f.catalog.deleted[key[1]] {
			continue
		}
		out[key[0]] = append(out[key[0]], model.WorkItemRepoSummary{
			ID:       repo.ID,
			Name:     repo.Name,
			URL:      repo.URL,
			Provider: repo.Provider,
		})
	}
	return out, nil
}

type srFakeNamespaces struct{ bySlug map[string]*model.Namespace }

func (f *srFakeNamespaces) List(_ context.Context) ([]model.Namespace, error) {
	var out []model.Namespace
	for _, ns := range f.bySlug {
		out = append(out, *ns)
	}
	return out, nil
}

func (f *srFakeNamespaces) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	ns, ok := f.bySlug[slug]
	if !ok {
		return nil, model.ErrNotFound
	}
	return ns, nil
}

type srFakeNSMembers struct{ roles map[[2]uuid.UUID]string } // {nsID, userID} -> role

func (f *srFakeNSMembers) GetByNamespaceAndUser(_ context.Context, nsID, userID uuid.UUID) (*model.NamespaceMember, error) {
	role, ok := f.roles[[2]uuid.UUID{nsID, userID}]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &model.NamespaceMember{NamespaceID: nsID, UserID: userID, Role: role}, nil
}

func (f *srFakeNSMembers) ListNamespaceIDsByUser(_ context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	for key := range f.roles {
		if key[1] == userID {
			ids = append(ids, key[0])
		}
	}
	return ids, nil
}

type srFakeEncryptor struct{}

func (srFakeEncryptor) Encrypt(s string) (string, error) { return "enc(" + s + ")", nil }

type srFakePublisher struct{ subjects []string }

func (f *srFakePublisher) Publish(subject string, _ any) error {
	f.subjects = append(f.subjects, subject)
	return nil
}
