package service

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// tagWordPrefix reports whether q (already lower-cased) starts s or any word
// of s, comparing case-insensitively.
func tagWordPrefix(s, q string) bool {
	s = strings.ToLower(s)
	if strings.HasPrefix(s, q) {
		return true
	}
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if strings.HasPrefix(w, q) {
			return true
		}
	}
	return false
}

// clipRunes returns the first max characters of s, with no ellipsis; cutRunes (push_text.go) marks a cut.
func clipRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// tagLabelMilestoneScan is how many of a project's milestones a "KEY:name" query
// reads before keeping those whose name starts with name: the store's match
// also takes a later word, which ranks among the prefixes.
const tagLabelMilestoneScan = 100

// tagQuery is a typed @ query read for the shapes tag labels have:
//
//	ns/rest        a visible namespace slug and the query's rest (the slug restricts, only rest is matched)
//	left:right     a project key and a milestone-name prefix, or a repository
//	               name (or full name) and a prefix of "memories"
type tagQuery struct {
	raw       string // as typed, cut and trimmed
	rest      string // raw without a leading "<visible namespace slug>/"
	ns        string // that slug as the namespace spells it, or ""
	left      string // before the first ":" of rest; empty when rest has no label shape
	right     string // after it
	hasLabel  bool
	lowerRest string
}

func parseTagQuery(q string, nss []model.Namespace) tagQuery {
	pq := tagQuery{raw: q, rest: q}
	if i := strings.Index(q, "/"); i > 0 {
		for _, ns := range nss {
			if strings.EqualFold(ns.Slug, q[:i]) {
				pq.ns, pq.rest = ns.Slug, strings.TrimSpace(q[i+1:])
				break
			}
		}
	}
	if i := strings.Index(pq.rest, ":"); i > 0 {
		pq.left, pq.right, pq.hasLabel = pq.rest[:i], pq.rest[i+1:], true
	}
	pq.lowerRest = strings.ToLower(pq.rest)
	return pq
}

// context reports the query is empty: the popup shows the chat's context.
func (pq tagQuery) context() bool { return pq.rest == "" && pq.ns == "" }

// inNamespace reports whether slug passes the namespace restriction, if any.
func (pq tagQuery) inNamespace(slug string) bool {
	return pq.ns == "" || strings.EqualFold(slug, pq.ns)
}

// exactLabel reports whether label is what the person typed, with or without
// the namespace qualifier.
func (pq tagQuery) exactLabel(label string) bool {
	l := strings.TrimPrefix(label, "@")
	if strings.EqualFold(l, pq.raw) {
		return true
	}
	if pre := pq.ns + "/"; pq.ns != "" && len(l) >= len(pre) && strings.EqualFold(l[:len(pre)], pre) {
		l = l[len(pre):]
	}
	return strings.EqualFold(l, pq.rest)
}

// Search finds the entities an @ query matches, for the chat's popup. The
// result order is work items, projects, milestones, namespaces, then each
// repository followed by its memories.
//
// A query shaped like a label finds what the label names: "ns/" limits the
// results to a namespace, "KEY:name" adds that project's milestones whose name
// starts with name, and "repo:mem" adds that repository's memories.
func (s *AssistantTagService) Search(ctx context.Context, info *model.AuthInfo, q string, c model.AssistantTagContext) ([]model.AssistantTagResult, error) {
	q = clipRunes(strings.TrimSpace(q), tagQueryMaxRunes)

	scope, err := s.scope.ResolveScope(ctx, info, model.ScopeQuery{})
	if err != nil {
		return nil, fmt.Errorf("resolving tag search scope: %w", err)
	}
	nss, err := s.namespaces.ListUserNamespaces(ctx, info)
	if err != nil {
		return nil, fmt.Errorf("listing tag namespaces: %w", err)
	}
	pq := parseTagQuery(q, nss)
	rest, lq := pq.rest, pq.lowerRest

	var ctxProject *model.ScopedProject
	keyCount := make(map[string]int)
	var inScope []model.ScopedProject // the projects the namespace restriction leaves
	for i := range scope.Projects {
		p := &scope.Projects[i]
		keyCount[strings.ToLower(p.ProjectKey)]++
		if strings.EqualFold(p.NamespaceSlug, c.Namespace) && strings.EqualFold(p.ProjectKey, c.ProjectKey) {
			ctxProject = p
		}
		if pq.inNamespace(p.NamespaceSlug) {
			inScope = append(inScope, *p)
		}
	}
	ctxID := uuid.Nil
	if ctxProject != nil {
		ctxID = ctxProject.ProjectID
	}
	qualifyKey := func(key string) bool { return keyCount[strings.ToLower(key)] > 1 }
	scopeIDs := make([]uuid.UUID, len(inScope))
	for i, p := range inScope {
		scopeIDs[i] = p.ProjectID
	}

	var results []model.AssistantTagResult

	// Work items.
	itemProjects := scopeIDs
	if pq.context() && ctxProject != nil {
		itemProjects = []uuid.UUID{ctxID}
	}
	if len(itemProjects) > 0 {
		hits, err := s.store.SearchWorkItems(ctx, model.TagItemSearch{
			ProjectIDs: itemProjects, Query: rest, Pattern: escapeLike(rest),
			ContextProject: ctxID, Limit: tagSearchItemLimit,
		})
		if err != nil {
			return nil, fmt.Errorf("searching tag work items: %w", err)
		}
		byID := scope.ByID()
		for _, h := range hits {
			p, ok := byID[h.ProjectID]
			if !ok {
				continue
			}
			results = append(results, model.AssistantTagResult{
				Kind:     model.AssistantTagWorkItem,
				Label:    itemLabel(p.NamespaceSlug, p.ProjectKey, h.Number, qualifyKey(p.ProjectKey)),
				Title:    h.Title,
				Subtitle: p.NamespaceSlug + " · " + h.Status,
				Path:     itemPath(p.NamespaceSlug, p.ProjectKey, h.Number),
				Ref: model.AssistantTagRef{Kind: model.AssistantTagWorkItem,
					Namespace: p.NamespaceSlug, ProjectKey: p.ProjectKey, Number: h.Number},
			})
		}
	}

	// Projects.
	var projects []model.ScopedProject
	for _, p := range inScope {
		switch {
		case pq.context():
			if ctxProject != nil && p.ProjectID == ctxID {
				projects = append(projects, p)
			}
		case rest == "", strings.HasPrefix(strings.ToLower(p.ProjectKey), lq) || tagWordPrefix(p.ProjectName, lq):
			projects = append(projects, p)
		}
	}
	sort.SliceStable(projects, func(i, j int) bool {
		a, b := projects[i], projects[j]
		if ea, eb := strings.EqualFold(a.ProjectKey, rest), strings.EqualFold(b.ProjectKey, rest); ea != eb {
			return ea
		}
		if ca, cb := a.ProjectID == ctxID, b.ProjectID == ctxID; ca != cb {
			return ca
		}
		if a.NamespaceSlug != b.NamespaceSlug {
			return a.NamespaceSlug < b.NamespaceSlug
		}
		return a.ProjectKey < b.ProjectKey
	})
	for _, p := range firstN(projects, tagSearchOtherLimit) {
		results = append(results, model.AssistantTagResult{
			Kind:     model.AssistantTagProject,
			Label:    projectLabel(p.NamespaceSlug, p.ProjectKey, qualifyKey(p.ProjectKey)),
			Title:    p.ProjectName,
			Subtitle: p.NamespaceName,
			Path:     projectPath(p.NamespaceSlug, p.ProjectKey),
			Ref: model.AssistantTagRef{Kind: model.AssistantTagProject,
				Namespace: p.NamespaceSlug, ProjectKey: p.ProjectKey},
		})
	}

	// Milestones.
	milestones, err := s.searchMilestones(ctx, pq, inScope, scopeIDs, ctxID)
	if err != nil {
		return nil, err
	}
	byID := scope.ByID()
	sort.SliceStable(milestones, func(i, j int) bool {
		return pq.exactLabel(milestoneLabelOf(byID, milestones[i], qualifyKey)) &&
			!pq.exactLabel(milestoneLabelOf(byID, milestones[j], qualifyKey))
	})
	for _, h := range firstN(milestones, tagSearchOtherLimit) {
		p, ok := byID[h.ProjectID]
		if !ok {
			continue
		}
		sub := p.ProjectKey + " · " + h.Status
		if h.DueDate != nil {
			sub += " · due " + h.DueDate.UTC().Format("2006-01-02")
		}
		results = append(results, model.AssistantTagResult{
			Kind:     model.AssistantTagMilestone,
			Label:    milestoneLabelOf(byID, h, qualifyKey),
			Title:    h.Name,
			Subtitle: sub,
			Path:     milestonePath(p.NamespaceSlug, p.ProjectKey, h.ID),
			Ref: model.AssistantTagRef{Kind: model.AssistantTagMilestone,
				Namespace: p.NamespaceSlug, ProjectKey: p.ProjectKey, MilestoneID: h.ID.String()},
		})
	}

	// Namespaces.
	var matched []model.Namespace
	for _, ns := range nss {
		switch {
		case !pq.inNamespace(ns.Slug):
		case pq.context():
			if strings.EqualFold(ns.Slug, c.Namespace) {
				matched = append(matched, ns)
			}
		case rest == "", strings.HasPrefix(strings.ToLower(ns.Slug), lq) || tagWordPrefix(ns.DisplayName, lq):
			matched = append(matched, ns)
		}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		a, b := matched[i], matched[j]
		if ea, eb := strings.EqualFold(a.Slug, rest), strings.EqualFold(b.Slug, rest); ea != eb {
			return ea
		}
		if ca, cb := strings.EqualFold(a.Slug, c.Namespace), strings.EqualFold(b.Slug, c.Namespace); ca != cb {
			return ca
		}
		return a.Slug < b.Slug
	})
	for _, ns := range firstN(matched, tagSearchOtherLimit) {
		results = append(results, model.AssistantTagResult{
			Kind:  model.AssistantTagNamespace,
			Label: namespaceLabel(ns.Slug),
			Title: ns.DisplayName,
			Path:  namespacePath(ns.Slug),
			Ref:   model.AssistantTagRef{Kind: model.AssistantTagNamespace, Namespace: ns.Slug},
		})
	}

	// Repositories, each followed by its memories.
	if !pq.context() {
		repoResults, err := s.searchRepos(ctx, info, scope, pq, ctxProject)
		if err != nil {
			return nil, err
		}
		results = append(results, repoResults...)
	}
	return results, nil
}

func milestoneLabelOf(byID map[uuid.UUID]model.ScopedProject, h model.TagMilestoneHit, qualifyKey func(string) bool) string {
	p := byID[h.ProjectID]
	return milestoneLabel(p.NamespaceSlug, p.ProjectKey, h.Name, qualifyKey(p.ProjectKey))
}

// searchMilestones finds the milestones the query names: those matching its
// rest by name, then, for a "KEY:name" query, those of the projects with that
// key whose name starts with name. Each milestone is listed once.
func (s *AssistantTagService) searchMilestones(ctx context.Context, pq tagQuery, inScope []model.ScopedProject, scopeIDs []uuid.UUID, ctxID uuid.UUID) ([]model.TagMilestoneHit, error) {
	var out []model.TagMilestoneHit
	seen := make(map[uuid.UUID]bool)
	add := func(hits []model.TagMilestoneHit, keep func(string) bool) {
		for _, h := range hits {
			if !seen[h.ID] && keep(h.Name) {
				seen[h.ID] = true
				out = append(out, h)
			}
		}
	}
	all := func(string) bool { return true }

	if pq.rest != "" && len(scopeIDs) > 0 {
		hits, err := s.store.SearchMilestones(ctx, scopeIDs, pq.rest, escapeLike(pq.rest), ctxID, tagSearchOtherLimit)
		if err != nil {
			return nil, fmt.Errorf("searching tag milestones: %w", err)
		}
		add(hits, all)
	}
	if !pq.hasLabel {
		return out, nil
	}
	var keyed []uuid.UUID
	for _, p := range inScope {
		if strings.EqualFold(p.ProjectKey, pq.left) {
			keyed = append(keyed, p.ProjectID)
		}
	}
	if len(keyed) == 0 {
		return out, nil
	}
	hits, err := s.store.SearchMilestones(ctx, keyed, pq.right, escapeLike(pq.right), ctxID, tagLabelMilestoneScan)
	if err != nil {
		return nil, fmt.Errorf("searching tag milestones by label: %w", err)
	}
	lright := strings.ToLower(pq.right)
	add(hits, func(name string) bool { return strings.HasPrefix(strings.ToLower(name), lright) })
	return out, nil
}

func (s *AssistantTagService) searchRepos(ctx context.Context, info *model.AuthInfo, scope *model.ProjectScope, pq tagQuery, ctxProject *model.ScopedProject) ([]model.AssistantTagResult, error) {
	lq := pq.lowerRest
	repos, err := s.visibleRepos(ctx, info, scope)
	if err != nil {
		return nil, err
	}
	nameCount := make(map[string]int)
	for _, r := range repos {
		nameCount[strings.ToLower(r.Repo.Name)]++
	}
	ctxID := uuid.Nil
	if ctxProject != nil {
		ctxID = ctxProject.ProjectID
	}
	linkedToContext := func(r model.ScopedSourceRepo) bool {
		return ctxID != uuid.Nil && slices.Contains(r.LinkedProjectIDs, ctxID)
	}
	qualified := func(r model.ScopedSourceRepo) bool { return nameCount[strings.ToLower(r.Repo.Name)] > 1 }

	// A repository matches by the start of its name or full name; for a
	// "repo:mem" query it also matches by the label of its memories alone.
	type candidate struct {
		r          model.ScopedSourceRepo
		memoryOnly bool
	}
	var matched []candidate
	var memoryOnly []uuid.UUID
	for _, r := range repos {
		if !pq.inNamespace(r.NamespaceSlug) {
			continue
		}
		full := ""
		if r.Repo.FullName != nil {
			full = *r.Repo.FullName
		}
		switch {
		case pq.rest == "", strings.HasPrefix(strings.ToLower(r.Repo.Name), lq), strings.HasPrefix(strings.ToLower(full), lq):
			matched = append(matched, candidate{r: r})
		case pq.hasLabel && (strings.EqualFold(r.Repo.Name, pq.left) || strings.EqualFold(full, pq.left)) &&
			strings.HasPrefix("memories", strings.ToLower(pq.right)):
			matched = append(matched, candidate{r: r, memoryOnly: true})
			memoryOnly = append(memoryOnly, r.Repo.ID)
		}
	}
	if len(memoryOnly) > 0 {
		// A repository reached only through its memories is worth a row only if it has memory files.
		counts, err := s.store.MemoryFileCounts(ctx, memoryOnly)
		if err != nil {
			return nil, fmt.Errorf("counting tag memory files: %w", err)
		}
		matched = slices.DeleteFunc(matched, func(m candidate) bool { return m.memoryOnly && counts[m.r.Repo.ID] == 0 })
	}
	exact := func(m candidate) bool {
		r := m.r
		return strings.EqualFold(r.Repo.Name, pq.rest) ||
			pq.exactLabel(repoLabel(r.NamespaceSlug, r.Repo.Name, qualified(r))) ||
			pq.exactLabel(memoriesLabel(r.NamespaceSlug, r.Repo.Name, qualified(r)))
	}
	sort.SliceStable(matched, func(i, j int) bool {
		a, b := matched[i], matched[j]
		if ea, eb := exact(a), exact(b); ea != eb {
			return ea
		}
		if ca, cb := linkedToContext(a.r), linkedToContext(b.r); ca != cb {
			return ca
		}
		return a.r.Repo.Name < b.r.Repo.Name
	})
	matched = firstN(matched, tagSearchOtherLimit)
	if len(matched) == 0 {
		return nil, nil
	}

	ids := make([]uuid.UUID, len(matched))
	for i, m := range matched {
		ids[i] = m.r.Repo.ID
	}
	counts, err := s.store.MemoryFileCounts(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("counting tag memory files: %w", err)
	}

	byID := scope.ByID()
	var out []model.AssistantTagResult
	for _, m := range matched {
		r := m.r
		qualify := qualified(r)
		path, memPath := s.repoPaths(r, ctxID, byID)
		if !m.memoryOnly {
			sub := r.Repo.Name
			if r.Repo.FullName != nil && *r.Repo.FullName != "" {
				sub = *r.Repo.FullName
			}
			out = append(out, model.AssistantTagResult{
				Kind:     model.AssistantTagRepository,
				Label:    repoLabel(r.NamespaceSlug, r.Repo.Name, qualify),
				Title:    r.Repo.Name,
				Subtitle: sub,
				Path:     path,
				Ref:      model.AssistantTagRef{Kind: model.AssistantTagRepository, RepositoryID: r.Repo.ID.String()},
			})
		}
		if n := counts[r.Repo.ID]; n > 0 {
			files := " files"
			if n == 1 {
				files = " file"
			}
			out = append(out, model.AssistantTagResult{
				Kind:     model.AssistantTagMemories,
				Label:    memoriesLabel(r.NamespaceSlug, r.Repo.Name, qualify),
				Title:    "Memories of " + r.Repo.Name,
				Subtitle: strconv.Itoa(n) + files,
				Path:     memPath,
				Ref:      model.AssistantTagRef{Kind: model.AssistantTagMemories, RepositoryID: r.Repo.ID.String()},
			})
		}
	}
	return out, nil
}

// repoPaths returns the repository's page and its memories page. They go
// through the context project when the repository is linked to it, otherwise
// through the first linked project in scope by namespace slug and key; both
// are "" when no linked project is in scope.
func (s *AssistantTagService) repoPaths(r model.ScopedSourceRepo, ctxID uuid.UUID, byID map[uuid.UUID]model.ScopedProject) (string, string) {
	var via *model.ScopedProject
	if ctxID != uuid.Nil && slices.Contains(r.LinkedProjectIDs, ctxID) {
		p := byID[ctxID]
		via = &p
	} else {
		for _, id := range r.LinkedProjectIDs {
			p, ok := byID[id]
			if !ok {
				continue
			}
			if via == nil || p.NamespaceSlug < via.NamespaceSlug ||
				(p.NamespaceSlug == via.NamespaceSlug && p.ProjectKey < via.ProjectKey) {
				via = &p
			}
		}
	}
	if via == nil {
		return "", ""
	}
	return repoPath(via.NamespaceSlug, via.ProjectKey, r.Repo.ID), memoriesPath(via.NamespaceSlug, via.ProjectKey, r.Repo.ID)
}

func firstN[T any](s []T, n int) []T {
	if len(s) > n {
		return s[:n]
	}
	return s
}
