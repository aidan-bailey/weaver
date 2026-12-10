package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// LabelStore is the storage the label service needs.
type LabelStore interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.Label, error)
	ListByOwner(ctx context.Context, scope string, ownerID *uuid.UUID) ([]model.Label, error)
	ListReachingProject(ctx context.Context, projectID uuid.UUID) ([]model.Label, error)
	// WithRuleLock runs fn holding the rule lock. fn may use only the tx it is
	// given: a store call from inside takes a second pooled connection while
	// other writers wait on the lock holding theirs.
	WithRuleLock(ctx context.Context, fn func(tx model.LabelTx) error) error
	Delete(ctx context.Context, id uuid.UUID) ([]model.ItemRef, error)
	ItemRefs(ctx context.Context, labelID uuid.UUID) ([]model.ItemRef, error)
}

// The lookups of namespaces, namespace members, projects and project members
// are the ones the assistant skills use.
type (
	LabelNamespaces       = AssistantSkillNamespaces
	LabelNamespaceMembers = AssistantSkillNamespaceMembers
	LabelProjects         = AssistantSkillProjects
	LabelProjectMembers   = AssistantSkillProjectMembers
)

// LabelRepos loads a repository of the catalog.
type LabelRepos interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.SourceRepo, error)
}

// LabelItems loads a work item by its number.
type LabelItems interface {
	GetByProjectAndNumber(ctx context.Context, projectID uuid.UUID, number int) (*model.WorkItem, error)
}

// LabelRepoLinks lists the repositories linked to a work item.
type LabelRepoLinks interface {
	ListByWorkItem(ctx context.Context, workItemID, projectID uuid.UUID) ([]model.WorkItemSourceRepo, error)
}

// LabelDeps are the dependencies of LabelService.
type LabelDeps struct {
	Store            LabelStore
	Namespaces       LabelNamespaces
	NamespaceMembers LabelNamespaceMembers
	Projects         LabelProjects
	ProjectMembers   LabelProjectMembers
	Repos            LabelRepos
	Items            LabelItems
	RepoLinks        LabelRepoLinks
}

// LabelService manages labels at their four scopes: who may read and write
// each, validation, and the duplicate rule.
type LabelService struct {
	store            LabelStore
	namespaces       LabelNamespaces
	namespaceMembers LabelNamespaceMembers
	projects         LabelProjects
	projectMembers   LabelProjectMembers
	repos            LabelRepos
	items            LabelItems
	repoLinks        LabelRepoLinks
	publisher        EventPublisher
	embedCache       *FeatureFlagCache
}

// NewLabelService creates a LabelService.
func NewLabelService(d LabelDeps) *LabelService {
	return &LabelService{
		store:            d.Store,
		namespaces:       d.Namespaces,
		namespaceMembers: d.NamespaceMembers,
		projects:         d.Projects,
		projectMembers:   d.ProjectMembers,
		repos:            d.Repos,
		items:            d.Items,
		repoLinks:        d.RepoLinks,
	}
}

// SetPublisher configures the publisher that queues re-indexing of the items
// whose label was renamed or deleted.
func (s *LabelService) SetPublisher(p EventPublisher) { s.publisher = p }

// SetEmbedCache configures the semantic search flag cache.
func (s *LabelService) SetEmbedCache(c *FeatureFlagCache) { s.embedCache = c }

// LabelScopeRef names the scope of a collection route. Namespace is a slug
// (scopes namespace and repository), ProjectKey a project key (scope project,
// whose namespace comes from ctx), RepositoryID a repository (scope
// repository).
type LabelScopeRef struct {
	Scope, Namespace, ProjectKey string
	RepositoryID                 uuid.UUID
	ItemNumber                   int // with scope project: only labels that reach this item; 0 = the whole project
}

// LabelInput is a new label.
type LabelInput struct{ Name, Color, Description string }

// LabelPatch is an edit: a nil field keeps its current value.
type LabelPatch struct{ Name, Color, Description *string }

// LabelView is a label with whether the caller may edit and delete it.
type LabelView struct {
	Label     model.Label
	CanManage bool
}

// --- permissions ---

var (
	labelNamespaceManagers = []string{model.NamespaceRoleOwner, model.NamespaceRoleAdmin}
	labelProjectManagers   = []string{model.ProjectRoleOwner, model.ProjectRoleAdmin}
)

// labelAccess answers who may read or manage a label, caching the memberships
// it looks up so a list costs one lookup per owner, not per label.
type labelAccess struct {
	s    *LabelService
	ctx  context.Context
	info *model.AuthInfo
	ns   map[uuid.UUID]string // namespace -> the caller's role, "" for none
	proj map[uuid.UUID]string
}

func (s *LabelService) access(ctx context.Context, info *model.AuthInfo) *labelAccess {
	return &labelAccess{s: s, ctx: ctx, info: info, ns: map[uuid.UUID]string{}, proj: map[uuid.UUID]string{}}
}

func (a *labelAccess) namespaceRole(id uuid.UUID) (string, error) {
	if role, ok := a.ns[id]; ok {
		return role, nil
	}
	role := ""
	m, err := a.s.namespaceMembers.GetByNamespaceAndUser(a.ctx, id, a.info.UserID)
	switch {
	case err == nil:
		role = m.Role
	case !errors.Is(err, model.ErrNotFound):
		return "", fmt.Errorf("checking namespace membership: %w", err)
	}
	a.ns[id] = role
	return role, nil
}

func (a *labelAccess) projectRole(id uuid.UUID) (string, error) {
	if role, ok := a.proj[id]; ok {
		return role, nil
	}
	role := ""
	m, err := a.s.projectMembers.GetByProjectAndUser(a.ctx, id, a.info.UserID)
	switch {
	case err == nil:
		role = m.Role
	case !errors.Is(err, model.ErrNotFound):
		return "", fmt.Errorf("checking project membership: %w", err)
	}
	a.proj[id] = role
	return role, nil
}

// check reports whether the caller may read l's scope (manage false: any
// member of its namespace or project) or write it (manage true: an owner or
// admin of it). The scope of a repository label is its repository's
// namespace. It returns model.ErrNotFound for a non-member and
// model.ErrForbidden for a member of the wrong role; a global scope is the
// instance admin's alone, and instance admins pass every check. A system API
// key may read a project's scope (the labels that reach it and its items),
// because it may change an item's labels as WorkItemService.requireMembership
// lets it; it manages nothing beyond its user's own roles.
func (a *labelAccess) check(l model.Label, manage bool) error {
	if a.info.GlobalRole == model.RoleAdmin {
		return nil
	}
	if !manage && l.Scope == model.LabelScopeProject && a.info.IsSystemKey() {
		return nil
	}
	var (
		role string
		err  error
		need []string
	)
	switch l.Scope {
	case model.LabelScopeGlobal:
		return model.ErrForbidden
	case model.LabelScopeNamespace, model.LabelScopeRepository:
		id := l.NamespaceID
		if l.Scope == model.LabelScopeRepository {
			id = l.OwnerNamespaceID
		}
		if id == nil {
			return fmt.Errorf("%s label without a namespace: %w", l.Scope, model.ErrNotFound)
		}
		role, err = a.namespaceRole(*id)
		need = labelNamespaceManagers
	case model.LabelScopeProject:
		if l.ProjectID == nil {
			return fmt.Errorf("project label without a project: %w", model.ErrNotFound)
		}
		role, err = a.projectRole(*l.ProjectID)
		need = labelProjectManagers
	default:
		return fmt.Errorf("unknown label scope %q: %w", l.Scope, model.ErrValidation)
	}
	if err != nil {
		return err
	}
	if role == "" {
		return model.ErrNotFound
	}
	if manage && !hasRole(role, need) {
		return model.ErrForbidden
	}
	return nil
}

// canManage reports whether the caller may edit and delete l.
func (a *labelAccess) canManage(l model.Label) (bool, error) {
	err := a.check(l, true)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, model.ErrNotFound), errors.Is(err, model.ErrForbidden):
		return false, nil
	}
	return false, err
}

// --- scopes ---

// labelPlace is where a collection route points, resolved: label holds the
// owner a new label would get (only the column of its scope, plus the
// namespace it sits in and the names of its owners), target the ids the
// duplicate rule compares.
type labelPlace struct {
	label  model.Label
	target LabelTarget
}

// place resolves ref and checks the caller may read (manage false) or write
// (manage true) its scope, before it reveals whether a repository exists.
func (s *LabelService) place(ctx context.Context, acc *labelAccess, ref LabelScopeRef, manage bool) (*labelPlace, error) {
	p := &labelPlace{label: model.Label{Scope: ref.Scope}, target: LabelTarget{Scope: ref.Scope}}
	switch ref.Scope {
	case model.LabelScopeGlobal:
	case model.LabelScopeNamespace, model.LabelScopeRepository:
		ns, err := s.namespaces.GetBySlug(ctx, ref.Namespace)
		if err != nil {
			return nil, fmt.Errorf("resolving namespace: %w", err)
		}
		p.label.OwnerNamespaceID, p.target.NamespaceID = &ns.ID, &ns.ID
		if ref.Scope == model.LabelScopeNamespace {
			p.label.NamespaceID, p.label.NamespaceSlug = &ns.ID, ns.Slug
			break
		}
		// The check names the repository label's namespace, so a stranger
		// learns nothing of which repositories exist.
		p.label.RepositoryID = &ref.RepositoryID
		if err := acc.check(p.label, manage); err != nil {
			return nil, err
		}
		repo, err := s.repos.GetByID(ctx, ref.RepositoryID)
		if err != nil {
			return nil, fmt.Errorf("resolving repository: %w", err)
		}
		if repo.NamespaceID != ns.ID {
			return nil, model.ErrNotFound
		}
		p.label.RepositoryName, p.target.RepositoryID = repo.Name, &repo.ID
		return p, nil
	case model.LabelScopeProject:
		project, err := s.projects.GetByKey(ctx, ref.ProjectKey)
		if err != nil {
			return nil, fmt.Errorf("resolving project: %w", err)
		}
		p.label.ProjectID, p.label.ProjectKey, p.label.OwnerNamespaceID = &project.ID, project.Key, project.NamespaceID
		p.target.ProjectID, p.target.NamespaceID = &project.ID, project.NamespaceID
	default:
		return nil, fmt.Errorf("unknown label scope %q: %w", ref.Scope, model.ErrValidation)
	}
	if err := acc.check(p.label, manage); err != nil {
		return nil, err
	}
	return p, nil
}

// targetOf is where an existing label lives, for the duplicate rule.
func targetOf(l model.Label) LabelTarget {
	return LabelTarget{Scope: l.Scope, NamespaceID: l.OwnerNamespaceID, ProjectID: l.ProjectID, RepositoryID: l.RepositoryID}
}

// checkLabelName runs the duplicate rule for name against target inside the
// rule lock.
func checkLabelName(ctx context.Context, tx model.LabelTx, target LabelTarget, name string, excludeID *uuid.UUID) error {
	peers, err := tx.Peers(ctx, name, excludeID)
	if err != nil {
		return fmt.Errorf("listing label peers: %w", err)
	}
	if clashes := LabelClashes(target, peers); len(clashes) > 0 {
		return labelNameTakenError(name, clashes)
	}
	return nil
}

// --- collection routes ---

// List returns the labels of a scope, each with whether the caller may manage
// it: global, the global labels (instance admin); namespace, the namespace's
// then the global ones; repository, its own, its namespace's, then the global
// ones; project, every label that reaches the project, or with ItemNumber set,
// the item.
func (s *LabelService) List(ctx context.Context, info *model.AuthInfo, ref LabelScopeRef) ([]LabelView, error) {
	acc := s.access(ctx, info)
	p, err := s.place(ctx, acc, ref, false)
	if err != nil {
		return nil, err
	}
	var labels []model.Label
	switch ref.Scope {
	case model.LabelScopeProject:
		labels, err = s.reachingLabels(ctx, *p.label.ProjectID, ref.ItemNumber)
	default:
		labels, err = s.ownedLabels(ctx, p)
	}
	if err != nil {
		return nil, err
	}
	out := make([]LabelView, 0, len(labels))
	for _, l := range labels {
		can, err := acc.canManage(l)
		if err != nil {
			return nil, err
		}
		out = append(out, LabelView{Label: l, CanManage: can})
	}
	return out, nil
}

// labelOwnerRef names one owner whose labels ListByOwner returns.
type labelOwnerRef struct {
	scope string
	id    *uuid.UUID
}

// ownedLabels lists a scope's own labels, then those of the scopes above it:
// a repository's, its namespace's, the global ones.
func (s *LabelService) ownedLabels(ctx context.Context, p *labelPlace) ([]model.Label, error) {
	var owners []labelOwnerRef
	if p.label.Scope == model.LabelScopeRepository {
		owners = append(owners, labelOwnerRef{model.LabelScopeRepository, p.label.RepositoryID})
	}
	if p.label.Scope == model.LabelScopeRepository || p.label.Scope == model.LabelScopeNamespace {
		owners = append(owners, labelOwnerRef{model.LabelScopeNamespace, p.label.OwnerNamespaceID})
	}
	owners = append(owners, labelOwnerRef{model.LabelScopeGlobal, nil})

	var all []model.Label
	for _, o := range owners {
		labels, err := s.store.ListByOwner(ctx, o.scope, o.id)
		if err != nil {
			return nil, fmt.Errorf("listing %s labels: %w", o.scope, err)
		}
		all = append(all, labels...)
	}
	return all, nil
}

// reachingLabels lists the labels that reach a project, narrowed to the
// repositories linked to one of its items when itemNumber is set.
func (s *LabelService) reachingLabels(ctx context.Context, projectID uuid.UUID, itemNumber int) ([]model.Label, error) {
	labels, err := s.store.ListReachingProject(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing labels reaching project: %w", err)
	}
	if itemNumber == 0 {
		return labels, nil
	}
	item, err := s.items.GetByProjectAndNumber(ctx, projectID, itemNumber)
	if err != nil {
		return nil, fmt.Errorf("getting work item: %w", err)
	}
	links, err := s.repoLinks.ListByWorkItem(ctx, item.ID, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing work item repositories: %w", err)
	}
	linked := make([]uuid.UUID, len(links))
	for i, l := range links {
		linked[i] = l.ID
	}
	return filterItemReach(labels, linked), nil
}

// filterItemReach drops the repository labels of repositories the item is not
// linked to from the labels that reach its project.
func filterItemReach(projectReach []model.Label, linkedRepoIDs []uuid.UUID) []model.Label {
	out := make([]model.Label, 0, len(projectReach))
	for _, l := range projectReach {
		if l.Scope == model.LabelScopeRepository && (l.RepositoryID == nil || !containsID(linkedRepoIDs, *l.RepositoryID)) {
			continue
		}
		out = append(out, l)
	}
	return out
}

// Create adds a label to a scope, unless its name is taken by a label it could
// share an item with. A project label's namespace is read again under the rule
// lock, which a project move also takes.
func (s *LabelService) Create(ctx context.Context, info *model.AuthInfo, ref LabelScopeRef, in LabelInput) (*LabelView, error) {
	p, err := s.place(ctx, s.access(ctx, info), ref, true)
	if err != nil {
		return nil, err
	}
	name, err := normalizeLabelName(in.Name)
	if err != nil {
		return nil, err
	}
	color, err := normalizeLabelColor(in.Color)
	if err != nil {
		return nil, err
	}
	description, err := normalizeLabelDescription(in.Description)
	if err != nil {
		return nil, err
	}

	l := p.label
	l.Name, l.Color, l.Description = name, color, description
	createdBy := info.UserID
	l.CreatedBy = &createdBy
	err = s.store.WithRuleLock(ctx, func(tx model.LabelTx) error {
		target := p.target
		if l.Scope == model.LabelScopeProject {
			// place read the project before the lock, and a move may have
			// committed since: compare names in the namespace it is in now.
			ns, err := tx.ProjectNamespace(ctx, *l.ProjectID)
			if err != nil {
				return mapLabelWriteError(err, name, p.label, "reading project namespace")
			}
			target.NamespaceID, l.OwnerNamespaceID = ns, ns
		}
		if err := checkLabelName(ctx, tx, target, name, nil); err != nil {
			return err
		}
		if err := tx.Insert(ctx, &l); err != nil {
			return mapLabelWriteError(err, name, p.label, "inserting label")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &LabelView{Label: l, CanManage: true}, nil
}

// mapLabelWriteError turns the unique name of the label's own scope, which
// stops a clash the peer check could not see, into the clash error; it names
// the owner from the label.
func mapLabelWriteError(err error, name string, owner model.Label, what string) error {
	switch {
	case errors.Is(err, model.ErrAlreadyExists):
		return labelNameTakenError(name, []model.LabelPeer{{Label: owner}})
	case errors.Is(err, model.ErrNotFound):
		return model.ErrNotFound
	}
	return fmt.Errorf("%s: %w", what, err)
}

// --- by-ID routes ---

// loadManaged loads a label by id and checks the caller may manage its scope.
func (s *LabelService) loadManaged(ctx context.Context, info *model.AuthInfo, id uuid.UUID) (*model.Label, error) {
	cur, err := s.store.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("getting label: %w", err)
	}
	if err := s.access(ctx, info).check(*cur, true); err != nil {
		return nil, err
	}
	return cur, nil
}

// Update edits a label. Renaming it runs the duplicate rule again, and queues
// the items that carry it for re-indexing.
func (s *LabelService) Update(ctx context.Context, info *model.AuthInfo, id uuid.UUID, patch LabelPatch) (*LabelView, error) {
	cur, err := s.loadManaged(ctx, info, id)
	if err != nil {
		return nil, err
	}
	// Validate the patch before taking the lock; it is applied to the label as
	// the lock sees it, not to the copy loaded for the permission check.
	var name, color, description string
	if patch.Name != nil {
		if name, err = normalizeLabelName(*patch.Name); err != nil {
			return nil, err
		}
	}
	if patch.Color != nil {
		if color, err = normalizeLabelColor(*patch.Color); err != nil {
			return nil, err
		}
	}
	if patch.Description != nil {
		if description, err = normalizeLabelDescription(*patch.Description); err != nil {
			return nil, err
		}
	}
	var next model.Label
	renamed := false
	err = s.store.WithRuleLock(ctx, func(tx model.LabelTx) error {
		fresh, err := tx.Get(ctx, id)
		if err != nil {
			return mapLabelWriteError(err, "", *cur, "reading label")
		}
		next = *fresh
		if patch.Name != nil {
			next.Name = name
		}
		if patch.Color != nil {
			next.Color = color
		}
		if patch.Description != nil {
			next.Description = description
		}
		if renamed = next.Name != fresh.Name; renamed {
			if err := checkLabelName(ctx, tx, targetOf(*fresh), next.Name, &fresh.ID); err != nil {
				return err
			}
		}
		if err := tx.Update(ctx, &next); err != nil {
			return mapLabelWriteError(err, next.Name, *fresh, "updating label")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if renamed {
		// The rename has committed: re-indexing is best effort, and a failure
		// here must not have the client retry a change that already happened.
		refs, err := s.store.ItemRefs(ctx, id)
		if err != nil {
			log.Ctx(ctx).Error().Err(err).Str("label_id", id.String()).Msg("failed to list the items of a renamed label for re-indexing")
		} else {
			s.reindex(ctx, refs)
		}
	}
	return &LabelView{Label: next, CanManage: true}, nil
}

// Delete removes a label and detaches it from every item, which are queued for
// re-indexing. No per-item event is written.
func (s *LabelService) Delete(ctx context.Context, info *model.AuthInfo, id uuid.UUID) error {
	if _, err := s.loadManaged(ctx, info, id); err != nil {
		return err
	}
	refs, err := s.store.Delete(ctx, id)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return model.ErrNotFound
		}
		return fmt.Errorf("deleting label: %w", err)
	}
	s.reindex(ctx, refs)
	return nil
}

// reindex queues semantic search re-indexing of each item.
func (s *LabelService) reindex(ctx context.Context, refs []model.ItemRef) {
	for _, ref := range refs {
		projectID := ref.ProjectID
		publishEmbedIndex(ctx, s.publisher, s.embedCache, model.EntityTypeWorkItem, ref.ID, &projectID)
	}
}
