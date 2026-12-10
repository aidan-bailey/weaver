package handler

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

type fakeLabelProject struct {
	NamespaceID *uuid.UUID
	Key         string
	Deleted     bool
}

type fakeLabelRepo struct {
	NamespaceID uuid.UUID
	Name        string
	Deleted     bool
}

// fakeLabelStore is an in-memory service.LabelStore and model.LabelTx with the
// semantics of repository.LabelRepository: the same ordering, the same owner
// liveness rules, the same per-owner unique name, and a rule lock the callback
// holds for its whole run. Later tasks add methods to it.
type fakeLabelStore struct {
	mu       sync.Mutex
	ruleMu   sync.Mutex
	inRule   bool
	n        int
	labels   map[uuid.UUID]model.Label
	nsSlugs  map[uuid.UUID]string
	projects map[uuid.UUID]fakeLabelProject
	repos    map[uuid.UUID]fakeLabelRepo
	assigned map[[2]uuid.UUID]bool // project, repository
	attached map[uuid.UUID][]uuid.UUID
	itemProj map[uuid.UUID]uuid.UUID // item -> its project

	// blindPeers makes Peers report nothing, as a rule check that ran before a
	// concurrent write committed would, so the unique name has to stop it.
	blindPeers bool
	// changes logs every ChangeItemLabels call that succeeded.
	changes []fakeLabelChange
	// fail makes the named method (GetByID, ListByOwner, ListReachingProject,
	// WithRuleLock, Delete, ItemRefs, ChangeItemLabels, Peers, Insert, Update,
	// AssignRepo, UnassignRepo, UnlinkRepo, DeleteRepo, MoveProject; TxGet and
	// TxProjectNamespace for the tx's reads) return the error.
	fail map[string]error
	// beforeLock, when set, runs once as WithRuleLock (or AssignRepo, MoveProject) starts,
	// before it takes the lock: the moment another request can slip in between
	// a caller's earlier read and its locked write.
	beforeLock func()

	// The repository tables the reach operations (AssignRepo, UnassignRepo,
	// UnlinkRepo, DeleteRepo) write besides the labels, which the real
	// repository does in the same transaction. A nil one is left alone.
	catalog     *srFakeCatalog
	assignments *srFakeAssignments
	links       *srFakeLinks
	// projectOf finds the project of an item the store was not told about
	// through attach.
	projectOf func(item uuid.UUID) (uuid.UUID, bool)
}

// fakeLabelChange is one ChangeItemLabels call.
type fakeLabelChange struct {
	Item        uuid.UUID
	Add, Remove []uuid.UUID
	By          *uuid.UUID
}

var (
	_ service.LabelStore         = (*fakeLabelStore)(nil)
	_ service.WorkItemLabelStore = (*fakeLabelStore)(nil)
	_ service.RepoLabelOps       = (*fakeLabelStore)(nil)
	_ service.ProjectMover       = (*fakeLabelStore)(nil)
	_ model.LabelTx              = (*fakeLabelTx)(nil)
)

func newFakeLabelStore() *fakeLabelStore {
	return &fakeLabelStore{
		labels:   map[uuid.UUID]model.Label{},
		nsSlugs:  map[uuid.UUID]string{},
		projects: map[uuid.UUID]fakeLabelProject{},
		repos:    map[uuid.UUID]fakeLabelRepo{},
		assigned: map[[2]uuid.UUID]bool{},
		attached: map[uuid.UUID][]uuid.UUID{},
		itemProj: map[uuid.UUID]uuid.UUID{},
	}
}

// lock takes the store's mutex for a public method. It panics when called from
// inside WithRuleLock's callback: the real callback holds a pooled transaction,
// and a second connection per waiter exhausts the pool.
func (s *fakeLabelStore) lock() func() {
	s.mu.Lock()
	if s.inRule {
		s.mu.Unlock()
		panic("label store method called inside WithRuleLock; use the tx")
	}
	return s.mu.Unlock
}

func (s *fakeLabelStore) tick() time.Time {
	s.n++
	return time.Unix(int64(1_000_000+s.n), 0).UTC()
}

// live reports whether the label's project or repository still exists.
func (s *fakeLabelStore) live(l model.Label) bool {
	if l.ProjectID != nil && s.projects[*l.ProjectID].Deleted {
		return false
	}
	if l.RepositoryID != nil && s.repos[*l.RepositoryID].Deleted {
		return false
	}
	return true
}

// decorate fills the query-computed fields, as labelColumns does.
func (s *fakeLabelStore) decorate(l model.Label) model.Label {
	l.NamespaceSlug, l.ProjectKey, l.RepositoryName, l.OwnerNamespaceID = "", "", "", nil
	switch {
	case l.NamespaceID != nil:
		l.NamespaceSlug = s.nsSlugs[*l.NamespaceID]
		l.OwnerNamespaceID = l.NamespaceID
	case l.ProjectID != nil:
		p := s.projects[*l.ProjectID]
		l.ProjectKey = p.Key
		l.OwnerNamespaceID = p.NamespaceID
	case l.RepositoryID != nil:
		r := s.repos[*l.RepositoryID]
		l.RepositoryName = r.Name
		ns := r.NamespaceID
		l.OwnerNamespaceID = &ns
	}
	l.ItemCount = 0
	for _, ids := range s.attached {
		for _, id := range ids {
			if id == l.ID {
				l.ItemCount++
			}
		}
	}
	return l
}

func sameOwner(a, b model.Label) bool {
	if a.Scope != b.Scope {
		return false
	}
	switch a.Scope {
	case model.LabelScopeNamespace:
		return *a.NamespaceID == *b.NamespaceID
	case model.LabelScopeProject:
		return *a.ProjectID == *b.ProjectID
	case model.LabelScopeRepository:
		return *a.RepositoryID == *b.RepositoryID
	}
	return true
}

func scopeRank(scope string) int {
	switch scope {
	case model.LabelScopeProject:
		return 0
	case model.LabelScopeNamespace:
		return 1
	case model.LabelScopeGlobal:
		return 2
	}
	return 3
}

func (s *fakeLabelStore) GetByID(_ context.Context, id uuid.UUID) (*model.Label, error) {
	defer s.lock()()
	if err := s.fail["GetByID"]; err != nil {
		return nil, err
	}
	l, ok := s.labels[id]
	if !ok || !s.live(l) {
		return nil, model.ErrNotFound
	}
	d := s.decorate(l)
	return &d, nil
}

func (s *fakeLabelStore) ListByOwner(_ context.Context, scope string, ownerID *uuid.UUID) ([]model.Label, error) {
	defer s.lock()()
	if err := s.fail["ListByOwner"]; err != nil {
		return nil, err
	}
	out := []model.Label{}
	for _, l := range s.labels {
		if l.Scope != scope || !s.live(l) {
			continue
		}
		var owner *uuid.UUID
		switch scope {
		case model.LabelScopeNamespace:
			owner = l.NamespaceID
		case model.LabelScopeProject:
			owner = l.ProjectID
		case model.LabelScopeRepository:
			owner = l.RepositoryID
		}
		if (owner == nil) != (ownerID == nil) || (owner != nil && *owner != *ownerID) {
			continue
		}
		out = append(out, s.decorate(l))
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].ID.String() < out[j].ID.String()
	})
	return out, nil
}

func (s *fakeLabelStore) ListReachingProject(_ context.Context, projectID uuid.UUID) ([]model.Label, error) {
	defer s.lock()()
	if err := s.fail["ListReachingProject"]; err != nil {
		return nil, err
	}
	proj := s.projects[projectID]
	out := []model.Label{}
	for _, l := range s.labels {
		if !s.live(l) {
			continue
		}
		reaches := false
		switch l.Scope {
		case model.LabelScopeGlobal:
			reaches = true
		case model.LabelScopeNamespace:
			reaches = proj.NamespaceID != nil && *l.NamespaceID == *proj.NamespaceID
		case model.LabelScopeProject:
			reaches = *l.ProjectID == projectID
		case model.LabelScopeRepository:
			reaches = s.assigned[[2]uuid.UUID{projectID, *l.RepositoryID}]
		}
		if reaches {
			out = append(out, s.decorate(l))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if ra, rb := scopeRank(a.Scope), scopeRank(b.Scope); ra != rb {
			return ra < rb
		}
		if x, y := strings.ToLower(a.RepositoryName), strings.ToLower(b.RepositoryName); x != y {
			return x < y
		}
		if x, y := strings.ToLower(a.Name), strings.ToLower(b.Name); x != y {
			return x < y
		}
		return a.ID.String() < b.ID.String()
	})
	return out, nil
}

// WithRuleLock runs fn holding the rule lock. fn gets a tx, and any other
// store method it calls panics.
func (s *fakeLabelStore) WithRuleLock(_ context.Context, fn func(tx model.LabelTx) error) error {
	if hook := s.beforeLock; hook != nil {
		s.beforeLock = nil
		hook()
	}
	if err := s.fail["WithRuleLock"]; err != nil {
		return err
	}
	s.ruleMu.Lock()
	defer s.ruleMu.Unlock()
	s.mu.Lock()
	s.inRule = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.inRule = false
		s.mu.Unlock()
	}()
	return fn(&fakeLabelTx{s: s})
}

func (s *fakeLabelStore) itemRefs(labelID uuid.UUID) []model.ItemRef {
	out := []model.ItemRef{}
	for item, ids := range s.attached {
		for _, id := range ids {
			if id == labelID {
				out = append(out, model.ItemRef{ID: item, ProjectID: s.projectOfItem(item)})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID.String() < out[j].ID.String() })
	return out
}

func (s *fakeLabelStore) Delete(_ context.Context, id uuid.UUID) ([]model.ItemRef, error) {
	defer s.lock()()
	if err := s.fail["Delete"]; err != nil {
		return nil, err
	}
	if _, ok := s.labels[id]; !ok {
		return nil, model.ErrNotFound
	}
	refs := s.itemRefs(id)
	for item, ids := range s.attached {
		kept := ids[:0:0]
		for _, x := range ids {
			if x != id {
				kept = append(kept, x)
			}
		}
		s.attached[item] = kept
	}
	delete(s.labels, id)
	return refs, nil
}

func (s *fakeLabelStore) ItemRefs(_ context.Context, labelID uuid.UUID) ([]model.ItemRef, error) {
	defer s.lock()()
	if err := s.fail["ItemRefs"]; err != nil {
		return nil, err
	}
	return s.itemRefs(labelID), nil
}

// ChangeItemLabels removes, then attaches, like repository.LabelRepository: an
// attached label stays attached, and an unknown label fails the whole change.
func (s *fakeLabelStore) ChangeItemLabels(_ context.Context, itemID uuid.UUID, add, remove []uuid.UUID, by *uuid.UUID) error {
	defer s.lock()()
	if err := s.fail["ChangeItemLabels"]; err != nil {
		return err
	}
	for _, id := range add {
		if _, ok := s.labels[id]; !ok {
			return fmt.Errorf("attaching label %s: foreign key violation", id)
		}
	}
	kept := []uuid.UUID{}
	for _, id := range s.attached[itemID] {
		if !slices.Contains(remove, id) {
			kept = append(kept, id)
		}
	}
	for _, id := range add {
		if !slices.Contains(kept, id) {
			kept = append(kept, id)
		}
	}
	s.attached[itemID] = kept
	s.changes = append(s.changes, fakeLabelChange{Item: itemID, Add: add, Remove: remove, By: by})
	return nil
}

// itemLabels returns the labels an item carries as the item queries list them:
// non-repository labels first, then by repository and label name, leaving out
// a label whose repository is soft-deleted.
func (s *fakeLabelStore) itemLabels(itemID uuid.UUID) []model.ItemLabel {
	s.mu.Lock()
	defer s.mu.Unlock()
	var labels []model.Label
	for _, id := range s.attached[itemID] {
		l, ok := s.labels[id]
		if !ok || (l.RepositoryID != nil && s.repos[*l.RepositoryID].Deleted) {
			continue
		}
		labels = append(labels, s.decorate(l))
	}
	sort.Slice(labels, func(i, j int) bool {
		a, b := labels[i], labels[j]
		if ra, rb := a.Scope == model.LabelScopeRepository, b.Scope == model.LabelScopeRepository; ra != rb {
			return rb
		}
		if x, y := strings.ToLower(a.RepositoryName), strings.ToLower(b.RepositoryName); x != y {
			return x < y
		}
		if x, y := strings.ToLower(a.Name), strings.ToLower(b.Name); x != y {
			return x < y
		}
		return a.ID.String() < b.ID.String()
	})
	out := make([]model.ItemLabel, len(labels))
	for i, l := range labels {
		out[i] = l.ItemLabel()
	}
	return out
}

// attach records that an item of the project carries the label.
func (s *fakeLabelStore) attach(item, project, label uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.itemProj[item] = project
	s.attached[item] = append(s.attached[item], label)
}

// carried returns the ids of the labels an item carries.
func (s *fakeLabelStore) carried(item uuid.UUID) []uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uuid.UUID(nil), s.attached[item]...)
}

// put stores a label directly, bypassing the rules, and returns its id.
func (s *fakeLabelStore) put(l model.Label) uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	l.ID = uuid.New()
	l.CreatedAt = s.tick()
	l.UpdatedAt = l.CreatedAt
	s.labels[l.ID] = l
	return l.ID
}

// rename changes a label's name directly, as another request would.
func (s *fakeLabelStore) rename(id uuid.UUID, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.labels[id]
	l.Name = name
	s.labels[id] = l
}

// remove deletes a label directly, as another request would.
func (s *fakeLabelStore) remove(id uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.labels, id)
}

type fakeLabelTx struct{ s *fakeLabelStore }

func (t *fakeLabelTx) Get(_ context.Context, id uuid.UUID) (*model.Label, error) {
	s := t.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail["TxGet"]; err != nil {
		return nil, err
	}
	l, ok := s.labels[id]
	if !ok || !s.live(l) {
		return nil, model.ErrNotFound
	}
	d := s.decorate(l)
	return &d, nil
}

func (t *fakeLabelTx) ProjectNamespace(_ context.Context, projectID uuid.UUID) (*uuid.UUID, error) {
	s := t.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail["TxProjectNamespace"]; err != nil {
		return nil, err
	}
	p, ok := s.projects[projectID]
	if !ok || p.Deleted {
		return nil, model.ErrNotFound
	}
	return p.NamespaceID, nil
}

func (t *fakeLabelTx) Peers(_ context.Context, name string, excludeID *uuid.UUID) ([]model.LabelPeer, error) {
	s := t.s
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []model.LabelPeer{}
	if err := s.fail["Peers"]; err != nil {
		return nil, err
	}
	if s.blindPeers {
		return out, nil
	}
	for _, l := range s.labels {
		if !strings.EqualFold(l.Name, name) || !s.live(l) || (excludeID != nil && l.ID == *excludeID) {
			continue
		}
		p := model.LabelPeer{Label: s.decorate(l), LinkedIDs: []uuid.UUID{}}
		switch l.Scope {
		case model.LabelScopeProject:
			for key, ok := range s.assigned {
				if ok && key[0] == *l.ProjectID && !s.repos[key[1]].Deleted {
					p.LinkedIDs = append(p.LinkedIDs, key[1])
				}
			}
		case model.LabelScopeRepository:
			for key, ok := range s.assigned {
				if ok && key[1] == *l.RepositoryID && !s.projects[key[0]].Deleted {
					p.LinkedIDs = append(p.LinkedIDs, key[0])
				}
			}
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID.String() < out[j].ID.String()
	})
	return out, nil
}

// taken reports whether another label of the same owner has the name.
func (s *fakeLabelStore) taken(l *model.Label) bool {
	for _, o := range s.labels {
		if o.ID != l.ID && sameOwner(o, *l) && strings.EqualFold(o.Name, l.Name) {
			return true
		}
	}
	return false
}

func (t *fakeLabelTx) Insert(_ context.Context, l *model.Label) error {
	s := t.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail["Insert"]; err != nil {
		return err
	}
	if s.taken(l) {
		return model.ErrAlreadyExists
	}
	l.ID = uuid.New()
	l.CreatedAt = s.tick()
	l.UpdatedAt = l.CreatedAt
	s.labels[l.ID] = *l
	return nil
}

func (t *fakeLabelTx) Update(_ context.Context, l *model.Label) error {
	s := t.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail["Update"]; err != nil {
		return err
	}
	cur, ok := s.labels[l.ID]
	if !ok {
		return model.ErrNotFound
	}
	probe := cur
	probe.Name = l.Name
	if s.taken(&probe) {
		return model.ErrAlreadyExists
	}
	cur.Name, cur.Color, cur.Description = l.Name, l.Color, l.Description
	cur.UpdatedAt = s.tick()
	s.labels[l.ID] = cur
	l.UpdatedAt = cur.UpdatedAt
	return nil
}

// --- repository reach operations ---

// projectOfItem is the project the item belongs to.
func (s *fakeLabelStore) projectOfItem(item uuid.UUID) uuid.UUID {
	if p, ok := s.itemProj[item]; ok {
		return p
	}
	if s.projectOf != nil {
		if p, ok := s.projectOf(item); ok {
			return p
		}
	}
	return uuid.Nil
}

// stripLabelsWhere detaches every attached label the match accepts from the
// items it accepts and returns what it removed, ordered by item then label
// name. Items the store never heard of belong to no project and are skipped.
func (s *fakeLabelStore) stripLabelsWhere(match func(item uuid.UUID, l model.Label) bool) []model.StrippedLabel {
	var out []model.StrippedLabel
	for item, ids := range s.attached {
		kept := []uuid.UUID{}
		for _, id := range ids {
			l, ok := s.labels[id]
			if !ok || !match(item, l) {
				kept = append(kept, id)
				continue
			}
			out = append(out, model.StrippedLabel{
				WorkItemID: item, ProjectID: s.projectOfItem(item), Label: s.decorate(l).ItemLabel(),
			})
		}
		s.attached[item] = kept
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.WorkItemID != b.WorkItemID {
			return a.WorkItemID.String() < b.WorkItemID.String()
		}
		return strings.ToLower(a.Label.Name) < strings.ToLower(b.Label.Name)
	})
	return out
}

// stripRepoLabels detaches the labels of the repository from the items the
// match accepts.
func (s *fakeLabelStore) stripRepoLabels(repoID uuid.UUID, match func(item uuid.UUID) bool) []model.StrippedLabel {
	return s.stripLabelsWhere(func(item uuid.UUID, l model.Label) bool {
		return match(item) && l.RepositoryID != nil && *l.RepositoryID == repoID
	})
}

// AssignRepo assigns the repository unless one of its labels has the name of
// a label of the project; then it writes nothing and returns those names.
func (s *fakeLabelStore) AssignRepo(_ context.Context, projectID, repoID uuid.UUID) (bool, []string, error) {
	if hook := s.beforeLock; hook != nil {
		s.beforeLock = nil
		hook()
	}
	s.ruleMu.Lock()
	defer s.ruleMu.Unlock()
	defer s.lock()()
	if err := s.fail["AssignRepo"]; err != nil {
		return false, nil, err
	}
	// Under the lock: a live repository of the live project's namespace.
	p, pok := s.projects[projectID]
	r, rok := s.repos[repoID]
	if !pok || p.Deleted || !rok || r.Deleted || p.NamespaceID == nil || *p.NamespaceID != r.NamespaceID {
		return false, nil, model.ErrNotFound
	}
	var names []string
	for _, rl := range s.labels {
		if rl.Scope != model.LabelScopeRepository || *rl.RepositoryID != repoID || !s.live(rl) {
			continue
		}
		for _, pl := range s.labels {
			if pl.Scope == model.LabelScopeProject && *pl.ProjectID == projectID && s.live(pl) && strings.EqualFold(rl.Name, pl.Name) {
				names = append(names, rl.Name)
				break
			}
		}
	}
	if len(names) > 0 {
		sort.Slice(names, func(i, j int) bool {
			if a, b := strings.ToLower(names[i]), strings.ToLower(names[j]); a != b {
				return a < b
			}
			return names[i] < names[j]
		})
		return false, names, nil
	}
	key := [2]uuid.UUID{projectID, repoID}
	created := !s.assigned[key]
	s.assigned[key] = true
	if s.assignments != nil {
		s.assignments.pairs[key] = true
	}
	return created, nil, nil
}

// UnassignRepo removes the assignment and the repository's labels from every
// item of the project. ErrNotFound when it is not assigned.
func (s *fakeLabelStore) UnassignRepo(_ context.Context, projectID, repoID uuid.UUID) ([]model.StrippedLabel, error) {
	defer s.lock()()
	if err := s.fail["UnassignRepo"]; err != nil {
		return nil, err
	}
	key := [2]uuid.UUID{projectID, repoID}
	if !s.assigned[key] {
		return nil, model.ErrNotFound
	}
	delete(s.assigned, key)
	if s.assignments != nil {
		delete(s.assignments.pairs, key)
	}
	return s.stripRepoLabels(repoID, func(item uuid.UUID) bool { return s.projectOfItem(item) == projectID }), nil
}

// UnlinkRepo removes the item's link and the repository's labels from the
// item. ErrNotFound when it is not linked.
func (s *fakeLabelStore) UnlinkRepo(_ context.Context, itemID, repoID uuid.UUID) ([]model.StrippedLabel, error) {
	defer s.lock()()
	if err := s.fail["UnlinkRepo"]; err != nil {
		return nil, err
	}
	if s.links != nil {
		key := [2]uuid.UUID{itemID, repoID}
		if _, ok := s.links.links[key]; !ok {
			return nil, model.ErrNotFound
		}
		delete(s.links.links, key)
	}
	return s.stripRepoLabels(repoID, func(item uuid.UUID) bool { return item == itemID }), nil
}

// DeleteRepo soft-deletes the repository and deletes its labels with their
// attachments. It returns the items that carried one.
func (s *fakeLabelStore) DeleteRepo(_ context.Context, repoID uuid.UUID) ([]model.ItemRef, error) {
	defer s.lock()()
	if err := s.fail["DeleteRepo"]; err != nil {
		return nil, err
	}
	// The catalog, when there is one, is where repositories live.
	if s.catalog != nil {
		c, ok := s.catalog.repos[repoID]
		if !ok || s.catalog.deleted[repoID] {
			return nil, model.ErrNotFound
		}
		if _, known := s.repos[repoID]; !known {
			s.repos[repoID] = fakeLabelRepo{NamespaceID: c.NamespaceID, Name: c.Name}
		}
	} else if r, ok := s.repos[repoID]; !ok || r.Deleted {
		return nil, model.ErrNotFound
	}
	seen := map[uuid.UUID]bool{}
	refs := []model.ItemRef{}
	for id, l := range s.labels {
		if l.RepositoryID == nil || *l.RepositoryID != repoID {
			continue
		}
		for _, ref := range s.itemRefs(id) {
			if !seen[ref.ID] {
				seen[ref.ID] = true
				refs = append(refs, ref)
			}
		}
		for item, ids := range s.attached {
			s.attached[item] = slices.DeleteFunc(slices.Clone(ids), func(x uuid.UUID) bool { return x == id })
		}
		delete(s.labels, id)
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].ID.String() < refs[j].ID.String() })
	r := s.repos[repoID]
	r.Deleted = true
	s.repos[repoID] = r
	if s.catalog != nil {
		s.catalog.deleted[repoID] = true
	}
	return refs, nil
}

// MoveProject moves the project to the namespace: unless one of the project's
// labels has the name of a label of the namespace (then it writes nothing and
// returns the names), the old namespace's labels the project's items carry
// become project labels (or the namespace's label of that name), repository
// labels leave the items, and the assignments are cleared.
func (s *fakeLabelStore) MoveProject(_ context.Context, projectID, toNamespaceID uuid.UUID) ([]string, []model.StrippedLabel, error) {
	if hook := s.beforeLock; hook != nil {
		s.beforeLock = nil
		hook()
	}
	s.ruleMu.Lock()
	defer s.ruleMu.Unlock()
	defer s.lock()()
	if err := s.fail["MoveProject"]; err != nil {
		return nil, nil, err
	}
	p, ok := s.projects[projectID]
	if !ok || p.Deleted {
		return nil, nil, model.ErrNotFound
	}
	var names []string
	for _, pl := range s.labels {
		if pl.Scope != model.LabelScopeProject || *pl.ProjectID != projectID {
			continue
		}
		for _, nl := range s.labels {
			if nl.Scope == model.LabelScopeNamespace && *nl.NamespaceID == toNamespaceID && strings.EqualFold(pl.Name, nl.Name) {
				names = append(names, pl.Name)
				break
			}
		}
	}
	if len(names) > 0 {
		sort.Slice(names, func(i, j int) bool {
			if a, b := strings.ToLower(names[i]), strings.ToLower(names[j]); a != b {
				return a < b
			}
			return names[i] < names[j]
		})
		return names, nil, nil
	}

	oldNamespace := p.NamespaceID
	p.NamespaceID = &toNamespaceID
	s.projects[projectID] = p

	inProject := func(item uuid.UUID) bool { return s.projectOfItem(item) == projectID }
	repoint := map[uuid.UUID]uuid.UUID{} // an old label -> its replacement
	if oldNamespace != nil {
		old := []model.Label{}
		for item, ids := range s.attached {
			if !inProject(item) {
				continue
			}
			for _, id := range ids {
				l := s.labels[id]
				if l.Scope == model.LabelScopeNamespace && *l.NamespaceID == *oldNamespace {
					if _, done := repoint[id]; !done {
						repoint[id] = uuid.Nil
						old = append(old, l)
					}
				}
			}
		}
		for _, ol := range old {
			target := uuid.Nil
			for _, nl := range s.labels {
				if nl.Scope == model.LabelScopeNamespace && *nl.NamespaceID == toNamespaceID && strings.EqualFold(nl.Name, ol.Name) {
					target = nl.ID
				}
			}
			if target == uuid.Nil {
				pid := projectID
				c := model.Label{
					ID: uuid.New(), Scope: model.LabelScopeProject, ProjectID: &pid,
					Name: ol.Name, Color: ol.Color, Description: ol.Description,
					CreatedAt: s.tick(),
				}
				c.UpdatedAt = c.CreatedAt
				s.labels[c.ID] = c
				target = c.ID
			}
			repoint[ol.ID] = target
		}
		for item, ids := range s.attached {
			if !inProject(item) {
				continue
			}
			for i, id := range ids {
				if to, ok := repoint[id]; ok {
					ids[i] = to
				}
			}
			s.attached[item] = ids
		}
	}

	stripped := s.stripLabelsWhere(func(item uuid.UUID, l model.Label) bool {
		return inProject(item) && l.Scope == model.LabelScopeRepository
	})
	for key := range s.assigned {
		if key[0] == projectID {
			delete(s.assigned, key)
		}
	}
	if s.assignments != nil {
		for key := range s.assignments.pairs {
			if key[0] == projectID {
				delete(s.assignments.pairs, key)
			}
		}
	}
	return nil, stripped, nil
}
