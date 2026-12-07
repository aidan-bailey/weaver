package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/graphiti"
	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	// memoryCurateBudget is how long one memory.curate run keeps starting new work.
	memoryCurateBudget = 2 * time.Minute
	// memoryDraftsPerRepo caps the drafts one run asks for per repository, each
	// of which is an LLM call.
	memoryDraftsPerRepo = 5
	// memoryCurationBackoffCap is the longest a repository whose draft keeps
	// failing waits for its next attempt. Curation never gives up.
	memoryCurationBackoffCap = 2 * time.Hour
)

// curationBackoff is how long a repository waits after its failures-th
// consecutive failed draft: 10 minutes, then 30, then the cap.
func curationBackoff(failures int) time.Duration {
	switch {
	case failures <= 1:
		return 10 * time.Minute
	case failures == 2:
		return 30 * time.Minute
	default:
		return memoryCurationBackoffCap
	}
}

// The kinds of curation issue.
const (
	curationInvalid   = "invalid"
	curationDuplicate = "duplicate"
)

// MemoryCurationStore is the facts copy and the proposals in Postgres
// (*repository.MemoryGraphRepository).
type MemoryCurationStore interface {
	FactGraph(ctx context.Context, repoID uuid.UUID) (*model.MemoryFactGraph, error)
	DueCurationRepos(ctx context.Context, now time.Time) ([]uuid.UUID, error)
	ClearCurationDue(ctx context.Context, repoID uuid.UUID, startedAt time.Time) error
	// RecordCurationFailure counts a failed draft and returns the consecutive
	// count, or 0 when an ingest rescheduled curation after startedAt.
	RecordCurationFailure(ctx context.Context, repoID uuid.UUID, startedAt time.Time) (int, error)
	ResetCurationFailures(ctx context.Context, repoID uuid.UUID) error
	// DeferCuration moves the due time to at unless it is later than startedAt.
	DeferCuration(ctx context.Context, repoID uuid.UUID, startedAt, at time.Time) error
	OpenProposals(ctx context.Context, repoID uuid.UUID) ([]model.MemoryProposal, error)
	RejectedIssueKeys(ctx context.Context, repoID uuid.UUID) ([]string, error)
	CreateProposal(ctx context.Context, p model.MemoryProposal) error
	SupersedeProposals(ctx context.Context, ids []uuid.UUID) error
}

// MemoryCurrentFiles reads a repository's live memory files
// (*repository.MemoryRepository).
type MemoryCurrentFiles interface {
	ListCurrent(ctx context.Context, repoID uuid.UUID) ([]model.MemoryVersion, error)
}

// MemoryCurationDeps is what MemoryCurationService is built from.
type MemoryCurationDeps struct {
	Store MemoryCurationStore
	Files MemoryCurrentFiles
	Graph GraphitiClient
	// Now defaults to time.Now in UTC.
	Now func() time.Time
}

// MemoryCurationService drafts proposals that fix the contradictions and
// repeats the memory graph finds in a repository's memory files.
type MemoryCurationService struct {
	store MemoryCurationStore
	files MemoryCurrentFiles
	graph GraphitiClient
	now   func() time.Time
}

// NewMemoryCurationService returns a MemoryCurationService over the given dependencies.
func NewMemoryCurationService(d MemoryCurationDeps) *MemoryCurationService {
	now := d.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &MemoryCurationService{store: d.Store, files: d.Files, graph: d.Graph, now: now}
}

// curationIssue is a finding to draft a fix for. Key identifies it across runs,
// so one a proposal already covers, or a person rejected, is not drafted again.
type curationIssue struct {
	Key    string
	Kind   string // curationInvalid or curationDuplicate
	FactID uuid.UUID
	Paths  []string
}

// detectIssues finds, in the fact view, the unresolved invalid facts (one
// issue per fact, over the files where it is still current) and the facts
// current in two or more live files. Issues are sorted by key.
func detectIssues(v *memoryFactView, g *model.MemoryFactGraph) []curationIssue {
	latest := map[string]uuid.UUID{}
	for _, f := range g.Files {
		if f.LatestIngested != nil {
			latest[f.Path] = f.LatestIngested.ID
		}
	}
	seen := map[string]bool{}
	var issues []curationIssue
	add := func(i curationIssue) {
		if !seen[i.Key] {
			seen[i.Key] = true
			issues = append(issues, i)
		}
	}
	for _, f := range g.Files {
		fv := v.fileFacts(f.Path)
		if fv == nil {
			continue
		}
		for _, fact := range fv.Facts {
			if fact.Resolved || fact.Valid || fact.InvalidatedBy == nil {
				continue
			}
			add(curationIssue{
				Key:    fmt.Sprintf("invalid:%s:%s", fact.ID, fact.InvalidatedBy.VersionID),
				Kind:   curationInvalid,
				FactID: fact.ID,
				Paths:  append([]string(nil), v.currentPaths(fact.ID)...),
			})
		}
	}
	for factID, paths := range v.currentIn {
		if len(paths) < 2 {
			continue
		}
		ids := make([]string, 0, len(paths))
		for _, p := range paths {
			ids = append(ids, latest[p].String())
		}
		sort.Strings(ids)
		add(curationIssue{
			Key:    fmt.Sprintf("duplicate:%s:%s", factID, strings.Join(ids, ",")),
			Kind:   curationDuplicate,
			FactID: factID,
			Paths:  append([]string(nil), paths...),
		})
	}
	sort.Slice(issues, func(i, j int) bool { return issues[i].Key < issues[j].Key })
	return issues
}

// groupIssues collects the issues that touch the same files, so one draft
// fixes them together. Groups come ordered by their first issue's key.
func groupIssues(issues []curationIssue) [][]curationIssue {
	sorted := append([]curationIssue(nil), issues...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Key < sorted[j].Key })
	index := map[string]int{}
	var groups [][]curationIssue
	for _, is := range sorted {
		paths := append([]string(nil), is.Paths...)
		sort.Strings(paths)
		k := strings.Join(paths, "\x00")
		i, ok := index[k]
		if !ok {
			i = len(groups)
			index[k] = i
			groups = append(groups, nil)
		}
		groups[i] = append(groups[i], is)
	}
	return groups
}

// validateDraft checks the files Graphiti drafted against the files they
// rewrite and returns them as proposal files, leaving out those that came back
// unchanged. It refuses a file that is not a live memory file, content over the
// size limit, a changed frontmatter name, and a lost frontmatter block.
func validateDraft(base map[string]model.MemoryVersion, res *graphiti.DraftResult) ([]model.MemoryProposalFile, error) {
	out := []model.MemoryProposalFile{}
	seen := map[string]bool{}
	for _, f := range res.Files {
		b, ok := base[f.Path]
		if !ok {
			return nil, fmt.Errorf("draft rewrites %q, which is not a live memory file", f.Path)
		}
		if seen[f.Path] {
			return nil, fmt.Errorf("draft rewrites %q twice", f.Path)
		}
		seen[f.Path] = true
		if len(f.Content) > MemoryMaxContentBytes {
			return nil, fmt.Errorf("draft of %q is %d bytes, over the %d byte limit", f.Path, len(f.Content), MemoryMaxContentBytes)
		}
		baseContent := ""
		if b.Content != nil {
			baseContent = *b.Content
		}
		if _, hadBlock := frontmatterBlock(baseContent); hadBlock {
			if _, hasBlock := frontmatterBlock(f.Content); !hasBlock {
				return nil, fmt.Errorf("draft of %q drops its frontmatter", f.Path)
			}
		}
		baseName, _ := memoryFrontmatter(baseContent)
		if name, _ := memoryFrontmatter(f.Content); name != baseName {
			return nil, fmt.Errorf("draft of %q renames it from %q to %q", f.Path, baseName, name)
		}
		if f.Content == baseContent {
			continue
		}
		out = append(out, model.MemoryProposalFile{
			Path: f.Path, FileID: b.FileID, BaseVersionID: b.ID, BaseVersion: b.Version, ProposedContent: f.Content,
		})
	}
	return out, nil
}

// proposalStale reports whether a file the proposal rewrites has changed since
// the proposal was drafted, or is gone.
func proposalStale(p model.MemoryProposal, current map[string]model.MemoryVersion) bool {
	for _, f := range p.Files {
		if cur, ok := current[f.Path]; !ok || cur.ID != f.BaseVersionID {
			return true
		}
	}
	return false
}

// Curate is the memory.curate worker's tick. It does nothing while Graphiti is
// down. For each repository whose curation is due it supersedes proposals gone
// stale, finds the issues no proposal covers and no person rejected, and asks
// Graphiti to draft a fix for each group of them, until the budget is spent.
// A repository's curation stays due when the budget runs out mid-repository or
// the cap on drafts left groups undrafted after this run stored proposals (the
// next run drafts the next batch). A repository whose draft fails because
// Graphiti is unavailable is deferred by a backoff that grows with its
// consecutive failures, and the run goes on to the next repository. The due
// time is cleared or deferred only if it was set before the run started, so an
// ingest's reschedule during the run survives.
func (s *MemoryCurationService) Curate(ctx context.Context) error {
	health, err := s.graph.Health(ctx)
	if err != nil {
		log.Ctx(ctx).Debug().Err(err).Msg("memory curation: graphiti is unreachable, skipping the run")
		return nil
	}
	if !health.OK {
		log.Ctx(ctx).Debug().Msg("memory curation: graphiti reports itself unhealthy, skipping the run")
		return nil
	}

	start := s.now()
	spent := func() bool { return ctx.Err() != nil || s.now().Sub(start) >= memoryCurateBudget }

	repos, err := s.store.DueCurationRepos(ctx, start)
	if err != nil {
		return fmt.Errorf("listing repositories due for memory curation: %w", err)
	}
	var errs []error
	for _, repoID := range repos {
		if spent() {
			break
		}
		finished, err := s.curateRepo(ctx, repoID, start, spent)
		if err != nil {
			log.Ctx(ctx).Error().Err(err).Str("repo", repoID.String()).Msg("memory curation: curating the repository failed")
			errs = append(errs, fmt.Errorf("curating repository %s: %w", repoID, err))
			continue
		}
		if !finished {
			break
		}
	}
	return errors.Join(errs...)
}

// curateRepo runs one repository's curation. finished is false when the budget
// ran out, which leaves the repository due and ends the run. A failed draft
// defers the repository and finishes it.
func (s *MemoryCurationService) curateRepo(ctx context.Context, repoID uuid.UUID, startedAt time.Time, spent func() bool) (finished bool, err error) {
	files, err := s.files.ListCurrent(ctx, repoID)
	if err != nil {
		return false, fmt.Errorf("reading memory files: %w", err)
	}
	current := make(map[string]model.MemoryVersion, len(files))
	for _, f := range files {
		current[f.Path] = f
	}

	open, err := s.store.OpenProposals(ctx, repoID)
	if err != nil {
		return false, fmt.Errorf("reading open proposals: %w", err)
	}
	var stale []uuid.UUID
	covered := map[string]bool{}
	for _, p := range open {
		if proposalStale(p, current) {
			stale = append(stale, p.ID)
			continue
		}
		for _, k := range p.IssueKeys {
			covered[k] = true
		}
	}
	if len(stale) > 0 {
		if err := s.store.SupersedeProposals(ctx, stale); err != nil {
			return false, fmt.Errorf("superseding stale proposals: %w", err)
		}
	}
	rejected, err := s.store.RejectedIssueKeys(ctx, repoID)
	if err != nil {
		return false, fmt.Errorf("reading rejected issues: %w", err)
	}
	for _, k := range rejected {
		covered[k] = true
	}

	g, err := s.store.FactGraph(ctx, repoID)
	if err != nil {
		return false, fmt.Errorf("reading memory facts: %w", err)
	}
	view := computeFactView(g)
	var issues []curationIssue
	for _, is := range detectIssues(view, g) {
		if !covered[is.Key] {
			issues = append(issues, is)
		}
	}
	groups := groupIssues(issues)
	capped := len(groups) > memoryDraftsPerRepo
	if capped {
		groups = groups[:memoryDraftsPerRepo]
	}

	facts := factIndex(view, g)
	stored := 0
	drafted := false // a draft came back and the failure count was reset
	for _, group := range groups {
		if spent() {
			return false, nil
		}
		ok, err := s.draftGroup(ctx, repoID, group, current, facts)
		if ok {
			stored++
		}
		if errors.Is(err, graphiti.ErrUnavailable) {
			if ctx.Err() != nil {
				return false, nil // the run was cancelled, not the draft's fault
			}
			return true, s.deferRepo(ctx, repoID, startedAt, err)
		}
		if err == nil && !drafted {
			// The draft came back, with a proposal or with nothing to change.
			drafted = true
			if err := s.store.ResetCurationFailures(ctx, repoID); err != nil {
				return false, fmt.Errorf("resetting curation failures: %w", err)
			}
		}
		var storeErr *proposalStoreError
		if errors.As(err, &storeErr) {
			return false, err
		}
		if err != nil {
			log.Ctx(ctx).Error().Err(err).Str("repo", repoID.String()).Msg("memory curation: drafting a proposal failed")
		}
	}
	if capped && stored > 0 {
		// Groups are left, and the proposals stored now cover their issues, so
		// the next run drafts the next batch. With nothing stored, a next run
		// would draft the same groups again.
		return true, nil
	}
	if err := s.store.ClearCurationDue(ctx, repoID, startedAt); err != nil {
		return false, fmt.Errorf("clearing curation due: %w", err)
	}
	return true, nil
}

// deferRepo pushes a repository's next curation attempt out by the backoff its
// consecutive failed drafts earn. When an ingest rescheduled curation during
// the run, the store reports no failure and the repository keeps the new due time.
func (s *MemoryCurationService) deferRepo(ctx context.Context, repoID uuid.UUID, startedAt time.Time, cause error) error {
	failures, err := s.store.RecordCurationFailure(ctx, repoID, startedAt)
	if err != nil {
		return fmt.Errorf("recording curation failure: %w", err)
	}
	if failures == 0 {
		return nil
	}
	delay := curationBackoff(failures)
	log.Ctx(ctx).Warn().Err(cause).Str("repo", repoID.String()).Int("failures", failures).Dur("delay", delay).
		Msg("memory curation: drafting failed, deferring the repository")
	if err := s.store.DeferCuration(ctx, repoID, startedAt, s.now().Add(delay)); err != nil {
		return fmt.Errorf("deferring curation: %w", err)
	}
	return nil
}

// factIndex finds each live file's facts by ID.
func factIndex(v *memoryFactView, g *model.MemoryFactGraph) map[uuid.UUID]MemoryFact {
	out := map[uuid.UUID]MemoryFact{}
	for _, f := range g.Files {
		if fv := v.fileFacts(f.Path); fv != nil {
			for _, fact := range fv.Facts {
				out[fact.ID] = fact
			}
		}
	}
	return out
}

// draftGroup asks Graphiti for one fix to the group's issues and stores it as
// an open proposal when it changes anything; stored says whether it did.
func (s *MemoryCurationService) draftGroup(ctx context.Context, repoID uuid.UUID, group []curationIssue,
	current map[string]model.MemoryVersion, facts map[uuid.UUID]MemoryFact) (stored bool, err error) {

	paths := map[string]bool{}
	for _, is := range group {
		for _, p := range is.Paths {
			paths[p] = true
		}
	}
	sortedPaths := make([]string, 0, len(paths))
	for p := range paths {
		sortedPaths = append(sortedPaths, p)
	}
	sort.Strings(sortedPaths)

	req := graphiti.DraftRequest{}
	// base is the files the request names: a draft may rewrite only those.
	base := make(map[string]model.MemoryVersion, len(sortedPaths))
	for _, p := range sortedPaths {
		v, ok := current[p]
		if !ok {
			return false, fmt.Errorf("memory file %q is no longer live", p)
		}
		content := ""
		if v.Content != nil {
			content = *v.Content
		}
		base[p] = v
		req.Files = append(req.Files, graphiti.DraftFile{Path: p, Content: content})
	}
	var factIDs []uuid.UUID
	seenFact := map[uuid.UUID]bool{}
	keys := make([]string, 0, len(group))
	for _, is := range group {
		keys = append(keys, is.Key)
		fact, ok := facts[is.FactID]
		if !ok {
			return false, fmt.Errorf("fact %s is no longer in the graph", is.FactID)
		}
		replaced := []string{}
		for _, r := range fact.ReplacedBy {
			replaced = append(replaced, r.Fact)
		}
		req.Issues = append(req.Issues, graphiti.DraftIssue{
			Kind: is.Kind, Facts: []graphiti.DraftFact{{Fact: fact.Fact, ReplacedBy: replaced}},
		})
		if !seenFact[is.FactID] {
			seenFact[is.FactID] = true
			factIDs = append(factIDs, is.FactID)
		}
	}

	res, err := s.graph.Draft(ctx, req)
	if err != nil {
		return false, fmt.Errorf("drafting a proposal: %w", err)
	}
	proposed, err := validateDraft(base, res)
	if err != nil {
		return false, fmt.Errorf("draft refused: %w", err)
	}
	if len(proposed) == 0 {
		return false, nil
	}
	id, err := uuid.NewV7()
	if err != nil {
		return false, fmt.Errorf("generating proposal ID: %w", err)
	}
	if err := s.store.CreateProposal(ctx, model.MemoryProposal{
		ID: id, RepoID: repoID, Status: model.MemoryProposalOpen, Reason: res.Reason,
		IssueKeys: keys, FactIDs: factIDs, CreatedAt: s.now(), Files: proposed,
	}); err != nil {
		return false, &proposalStoreError{err: err}
	}
	return true, nil
}

// proposalStoreError is a failure to store a valid draft. It is not the
// draft's fault, so the repository stays due and the draft is made again.
type proposalStoreError struct{ err error }

func (e *proposalStoreError) Error() string { return "storing proposal: " + e.err.Error() }
func (e *proposalStoreError) Unwrap() error { return e.err }
