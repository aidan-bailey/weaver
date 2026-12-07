package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// MemoryFactStore reads and steers a repository's memory graph
// (*repository.MemoryGraphRepository).
type MemoryFactStore interface {
	RequestRebuild(ctx context.Context, repoID uuid.UUID) error
	RetryFailed(ctx context.Context, repoID uuid.UUID) (int, error)
	RepoStatus(ctx context.Context, repoID uuid.UUID) (*model.MemoryGraphRepoStatus, error)
	FactGraph(ctx context.Context, repoID uuid.UUID) (*model.MemoryFactGraph, error)
	OpenProposals(ctx context.Context, repoID uuid.UUID) ([]model.MemoryProposal, error)
	GetProposal(ctx context.Context, repoID, id uuid.UUID) (*model.MemoryProposal, error)         // model.ErrNotFound
	SetProposalStatus(ctx context.Context, id uuid.UUID, from, to string, userID uuid.UUID) error // model.ErrConflict when the status is not from
	SetCurationDue(ctx context.Context, repoID uuid.UUID, at time.Time) error
	SearchFacts(ctx context.Context, s model.MemoryFactSearch) ([]model.MemoryFactSearchHit, error)
}

// MemoryGraphStatus reports whether Graphiti answered the API's last health probe.
type MemoryGraphStatus interface {
	Available(ctx context.Context) bool
}

// MemorySettingGetter reads one system setting (*repository.SystemSettingRepository).
type MemorySettingGetter interface {
	Get(ctx context.Context, key string) (*model.SystemSetting, error)
}

type settingGraphStatus struct{ settings MemorySettingGetter }

// NewSettingGraphStatus reads the health probe's verdict from the system
// settings. A missing or unreadable setting is "not available".
func NewSettingGraphStatus(s MemorySettingGetter) MemoryGraphStatus {
	return settingGraphStatus{settings: s}
}

func (g settingGraphStatus) Available(ctx context.Context) bool {
	s, err := g.settings.Get(ctx, model.SettingGraphitiAvailable)
	if err != nil || s == nil {
		return false
	}
	var ok bool
	if err := json.Unmarshal(s.Value, &ok); err != nil {
		return false
	}
	return ok
}

// MemoryFactsStatus is the repository's fact extraction progress, for the
// memory list. Available is the last health probe of Graphiti; CaughtUp says
// the first backfill or last rebuild has finished.
type MemoryFactsStatus struct {
	Available     bool
	CaughtUp      bool
	VersionsTotal int
	VersionsDone  int
	Failed        int
}

// MemoryFactSource is a version of a memory file a fact was read from.
type MemoryFactSource struct {
	Path      string
	Version   int
	VersionID uuid.UUID
}

// MemoryFactRef names a fact that replaced another.
type MemoryFactRef struct {
	ID   uuid.UUID
	Fact string
}

// MemoryFact is a fact as one file shows it. Valid is false while a live
// version of another file invalidated it, and InvalidatedBy then names that
// version. Resolved is true when an accepted curation already rewrote this
// file for the fact.
type MemoryFact struct {
	ID            uuid.UUID
	Fact          string
	Valid         bool
	Resolved      bool
	Sources       []MemoryFactSource
	InvalidatedBy *MemoryFactSource
	ReplacedBy    []MemoryFactRef
}

// The states of a file's fact extraction.
const (
	MemoryFactsCurrent      = "current"
	MemoryFactsExtracting   = "extracting"
	MemoryFactsFailed       = "failed"
	MemoryFactsTooLarge     = "too_large"
	MemoryFactsNotExtracted = "not_extracted"
)

// MemoryFileFacts is what the audit page shows for one file: its newest
// version's extraction State, and the facts of the newest version that was
// extracted (FromVersion, 0 and FromVersionID nil when none was).
type MemoryFileFacts struct {
	State         string
	Error         *string
	FromVersionID *uuid.UUID
	FromVersion   int
	Facts         []MemoryFact
}

// memoryFactView is the fact graph worked out per live file.
type memoryFactView struct {
	files map[string]*memoryFileView
	// currentIn lists, per fact, the live files where it is current and unresolved.
	currentIn map[uuid.UUID][]string
	// byID holds every fact row of the graph, and describe turns one into the
	// audit page's MemoryFact; both serve status.
	byID     map[uuid.UUID]*model.MemoryFactRow
	describe func(f *model.MemoryFactRow, resolved bool) MemoryFact
}

// MemoryFactStatus is how fact search shows one fact: the audit page's
// description of it (Resolved is always false) and the live files where it
// is current and unresolved, sorted; empty means historical.
type MemoryFactStatus struct {
	Fact      MemoryFact
	CurrentIn []string // never nil
}

type memoryFileView struct {
	facts           *MemoryFileFacts
	invalid         int // current, unresolved, invalid facts
	unresolved      int // current, unresolved facts
	allInvalidFlags bool
}

// computeFactView works out, for every live file, the facts its latest
// ingested version holds and which of them are invalid or resolved. Invalidation
// is sticky: a fact stays invalid until its invalidating version leaves the
// graph (its file is deleted), or curation resolves it for the file.
func computeFactView(g *model.MemoryFactGraph) *memoryFactView {
	byID := make(map[uuid.UUID]*model.MemoryFactRow, len(g.Facts))
	bySource := map[uuid.UUID][]*model.MemoryFactRow{}
	for i := range g.Facts {
		f := &g.Facts[i]
		byID[f.ID] = f
		for _, s := range f.Sources {
			bySource[s] = append(bySource[s], f)
		}
	}
	type pair struct{ fact, file uuid.UUID }
	resolvedAt := map[pair]int{}
	for _, p := range g.Resolved {
		k := pair{p.FactID, p.FileID}
		if p.CurationVersion > resolvedAt[k] {
			resolvedAt[k] = p.CurationVersion
		}
	}
	source := func(id uuid.UUID) (MemoryFactSource, bool) {
		v, ok := g.Versions[id]
		if !ok {
			return MemoryFactSource{}, false
		}
		return MemoryFactSource{Path: v.Path, Version: v.Version, VersionID: v.ID}, true
	}
	invalidator := func(f *model.MemoryFactRow) (MemoryFactSource, bool) {
		if f.InvalidatedBy == nil {
			return MemoryFactSource{}, false
		}
		if v, ok := g.Versions[*f.InvalidatedBy]; !ok || !v.Live {
			return MemoryFactSource{}, false
		}
		return source(*f.InvalidatedBy)
	}
	describe := func(f *model.MemoryFactRow, resolved bool) MemoryFact {
		out := MemoryFact{ID: f.ID, Fact: f.Fact, Valid: true, Resolved: resolved, Sources: []MemoryFactSource{}, ReplacedBy: []MemoryFactRef{}}
		for _, id := range f.Sources {
			if s, ok := source(id); ok {
				out.Sources = append(out.Sources, s)
			}
		}
		sort.Slice(out.Sources, func(i, j int) bool {
			a, b := out.Sources[i], out.Sources[j]
			if a.Path != b.Path {
				return a.Path < b.Path
			}
			return a.Version < b.Version
		})
		inv, ok := invalidator(f)
		if !ok {
			return out
		}
		out.Valid = false
		out.InvalidatedBy = &inv
		for _, r := range bySource[inv.VersionID] {
			if r.ID != f.ID && sharesEntity(f, r) {
				out.ReplacedBy = append(out.ReplacedBy, MemoryFactRef{ID: r.ID, Fact: r.Fact})
			}
		}
		sort.Slice(out.ReplacedBy, func(i, j int) bool { return out.ReplacedBy[i].Fact < out.ReplacedBy[j].Fact })
		return out
	}

	v := &memoryFactView{files: map[string]*memoryFileView{}, currentIn: map[uuid.UUID][]string{}, byID: byID, describe: describe}
	for _, file := range g.Files {
		fv := &memoryFileView{facts: &MemoryFileFacts{State: factsState(file.Newest), Facts: []MemoryFact{}}}
		if file.Newest != nil && file.Newest.State == model.MemoryGraphFailed {
			fv.facts.Error = file.Newest.LastError
		}
		if li := file.LatestIngested; li != nil {
			id := li.ID
			fv.facts.FromVersionID, fv.facts.FromVersion = &id, li.Version
			for _, f := range bySource[li.ID] {
				resolved := resolvedAt[pair{f.ID, file.FileID}] > li.Version
				mf := describe(f, resolved)
				fv.facts.Facts = append(fv.facts.Facts, mf)
				if resolved {
					continue
				}
				fv.unresolved++
				if !mf.Valid {
					fv.invalid++
				}
				v.currentIn[f.ID] = append(v.currentIn[f.ID], file.Path)
			}
		}
		fv.allInvalidFlags = fv.unresolved > 0 && fv.invalid == fv.unresolved
		sortPanel(fv.facts.Facts)
		v.files[file.Path] = fv
	}
	for _, paths := range v.currentIn {
		sort.Strings(paths)
	}
	return v
}

// sharesEntity reports whether two facts have an entity in common, as source or target.
func sharesEntity(a, b *model.MemoryFactRow) bool {
	return a.SourceEntityID == b.SourceEntityID || a.SourceEntityID == b.TargetEntityID ||
		a.TargetEntityID == b.SourceEntityID || a.TargetEntityID == b.TargetEntityID
}

// sortPanel orders facts the way the panel lists them: unresolved invalid
// facts, then valid ones, then resolved ones, each by text.
func sortPanel(facts []MemoryFact) {
	rank := func(f MemoryFact) int {
		switch {
		case f.Resolved:
			return 2
		case !f.Valid:
			return 0
		}
		return 1
	}
	sort.SliceStable(facts, func(i, j int) bool {
		if ri, rj := rank(facts[i]), rank(facts[j]); ri != rj {
			return ri < rj
		}
		if facts[i].Fact != facts[j].Fact {
			return facts[i].Fact < facts[j].Fact
		}
		return facts[i].ID.String() < facts[j].ID.String()
	})
}

// factsState maps the file's newest version's queue state to what the panel shows.
func factsState(n *model.MemoryFactFileState) string {
	if n == nil {
		return MemoryFactsNotExtracted
	}
	switch n.State {
	case model.MemoryGraphStatePending:
		return MemoryFactsExtracting
	case model.MemoryGraphFailed:
		return MemoryFactsFailed
	case model.MemoryGraphSkipped:
		return MemoryFactsTooLarge
	case model.MemoryGraphIngested:
		return MemoryFactsCurrent
	}
	return MemoryFactsNotExtracted
}

// fileFacts returns what to show for a live file, or nil when the path is not
// a live file of the graph.
func (v *memoryFactView) fileFacts(path string) *MemoryFileFacts {
	if f := v.files[path]; f != nil {
		return f.facts
	}
	return nil
}

// invalidCount counts the file's current facts that are invalid and not resolved.
func (v *memoryFactView) invalidCount(path string) int {
	if f := v.files[path]; f != nil {
		return f.invalid
	}
	return 0
}

// allInvalid reports whether the file has current facts and every one of them
// (resolved ones aside) is invalid. A file with no facts is not.
func (v *memoryFactView) allInvalid(path string) bool {
	f := v.files[path]
	return f != nil && f.allInvalidFlags
}

// currentPaths lists the live files where the fact is current and unresolved.
func (v *memoryFactView) currentPaths(factID uuid.UUID) []string {
	return v.currentIn[factID]
}

// status describes any fact of the graph, including one that only older
// versions state; false when the graph has no such fact.
func (v *memoryFactView) status(id uuid.UUID) (MemoryFactStatus, bool) {
	f, ok := v.byID[id]
	if !ok {
		return MemoryFactStatus{}, false
	}
	return MemoryFactStatus{
		Fact:      v.describe(f, false),
		CurrentIn: append([]string{}, v.currentPaths(id)...),
	}, true
}

func errMemoryFactsDisabled() error {
	return model.NewKeyedError(model.ErrNotFound, "memory_facts_disabled", "memory facts are not enabled", nil)
}

// Facts returns the facts of a live file, for the audit page.
func (s *MemoryService) Facts(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path string) (*MemoryFileFacts, error) {
	if err := s.canRead(ctx, info, repoID); err != nil {
		return nil, err
	}
	if s.facts == nil {
		return nil, errMemoryFactsDisabled()
	}
	if err := validateMemoryPath(path); err != nil {
		return nil, err
	}
	g, err := s.facts.FactGraph(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("reading memory facts: %w", err)
	}
	out := computeFactView(g).fileFacts(path)
	if out == nil {
		return nil, errMemoryFileNotFound()
	}
	return out, nil
}

// RetryFailedFacts queues the repository's failed fact extractions again and
// returns how many.
func (s *MemoryService) RetryFailedFacts(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (int, error) {
	if err := s.canWrite(ctx, info, repoID); err != nil {
		return 0, err
	}
	if s.facts == nil {
		return 0, errMemoryFactsDisabled()
	}
	n, err := s.facts.RetryFailed(ctx, repoID)
	if err != nil {
		return 0, fmt.Errorf("retrying failed memory facts: %w", err)
	}
	return n, nil
}

// RequestFactsRebuild asks for the repository's facts to be extracted again
// from every version; it costs API usage, so only a system admin may.
func (s *MemoryService) RequestFactsRebuild(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) error {
	if info.GlobalRole != model.RoleAdmin {
		return model.ErrForbidden
	}
	if s.facts == nil {
		return errMemoryFactsDisabled()
	}
	if err := s.canRead(ctx, info, repoID); err != nil {
		return err
	}
	if err := s.facts.RequestRebuild(ctx, repoID); err != nil {
		return fmt.Errorf("requesting a memory facts rebuild: %w", err)
	}
	return nil
}

// factsForList fills the list's fact fields: the extraction status, the
// invalid fact count per live file, the open proposal count, and, once the
// facts copy has caught up, the ranked MEMORY.md.
func (s *MemoryService) factsForList(ctx context.Context, repoID uuid.UUID, set *MemorySet) error {
	st, err := s.facts.RepoStatus(ctx, repoID)
	if err != nil {
		return fmt.Errorf("reading memory fact status: %w", err)
	}
	g, err := s.facts.FactGraph(ctx, repoID)
	if err != nil {
		return fmt.Errorf("reading memory facts: %w", err)
	}
	view := computeFactView(g)
	set.Facts = &MemoryFactsStatus{
		Available: s.graphStatus != nil && s.graphStatus.Available(ctx), CaughtUp: st.CaughtUp,
		VersionsTotal: st.Total, VersionsDone: st.Done, Failed: st.Failed,
	}
	for _, f := range set.Files {
		if n := view.invalidCount(f.Path); n > 0 {
			set.InvalidFacts[f.Path] = n
		}
	}
	set.OpenProposals = st.OpenProposals
	if st.CaughtUp {
		set.Index, set.IndexTruncated = buildRankedMemoryIndex(set.Files, view)
		set.IndexSource = MemoryIndexRanked
	}
	return nil
}
