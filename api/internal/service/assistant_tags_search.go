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

func cutRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// Search finds the entities an @ query matches, for the chat's popup. The
// result order is work items, projects, milestones, namespaces, then each
// repository followed by its memories.
func (s *AssistantTagService) Search(ctx context.Context, info *model.AuthInfo, q string, c model.AssistantTagContext) ([]model.AssistantTagResult, error) {
	q = cutRunes(strings.TrimSpace(q), tagQueryMaxRunes)
	lq := strings.ToLower(q)

	scope, err := s.scope.ResolveScope(ctx, info, model.ScopeQuery{})
	if err != nil {
		return nil, fmt.Errorf("resolving tag search scope: %w", err)
	}

	var ctxProject *model.ScopedProject
	keyCount := make(map[string]int)
	for i := range scope.Projects {
		p := &scope.Projects[i]
		keyCount[strings.ToLower(p.ProjectKey)]++
		if strings.EqualFold(p.NamespaceSlug, c.Namespace) && strings.EqualFold(p.ProjectKey, c.ProjectKey) {
			ctxProject = p
		}
	}
	ctxID := uuid.Nil
	if ctxProject != nil {
		ctxID = ctxProject.ProjectID
	}
	qualifyKey := func(key string) bool { return keyCount[strings.ToLower(key)] > 1 }

	var results []model.AssistantTagResult

	// Work items.
	itemProjects := scope.IDs()
	if q == "" && ctxProject != nil {
		itemProjects = []uuid.UUID{ctxID}
	}
	if len(itemProjects) > 0 {
		hits, err := s.store.SearchWorkItems(ctx, model.TagItemSearch{
			ProjectIDs: itemProjects, Query: q, Pattern: escapeLike(q),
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
	for _, p := range scope.Projects {
		switch {
		case q == "":
			if ctxProject != nil && p.ProjectID == ctxID {
				projects = append(projects, p)
			}
		case strings.HasPrefix(strings.ToLower(p.ProjectKey), lq) || tagWordPrefix(p.ProjectName, lq):
			projects = append(projects, p)
		}
	}
	sort.SliceStable(projects, func(i, j int) bool {
		a, b := projects[i], projects[j]
		if ea, eb := strings.EqualFold(a.ProjectKey, q), strings.EqualFold(b.ProjectKey, q); ea != eb {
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
	if q != "" && len(scope.Projects) > 0 {
		hits, err := s.store.SearchMilestones(ctx, scope.IDs(), q, escapeLike(q), ctxID, tagSearchOtherLimit)
		if err != nil {
			return nil, fmt.Errorf("searching tag milestones: %w", err)
		}
		byID := scope.ByID()
		for _, h := range hits {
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
				Label:    milestoneLabel(p.NamespaceSlug, p.ProjectKey, h.Name, qualifyKey(p.ProjectKey)),
				Title:    h.Name,
				Subtitle: sub,
				Path:     milestonePath(p.NamespaceSlug, p.ProjectKey, h.ID),
				Ref: model.AssistantTagRef{Kind: model.AssistantTagMilestone,
					Namespace: p.NamespaceSlug, ProjectKey: p.ProjectKey, MilestoneID: h.ID.String()},
			})
		}
	}

	// Namespaces.
	nss, err := s.namespaces.ListUserNamespaces(ctx, info)
	if err != nil {
		return nil, fmt.Errorf("listing tag namespaces: %w", err)
	}
	var matched []model.Namespace
	for _, ns := range nss {
		switch {
		case q == "":
			if strings.EqualFold(ns.Slug, c.Namespace) {
				matched = append(matched, ns)
			}
		case strings.HasPrefix(strings.ToLower(ns.Slug), lq) || tagWordPrefix(ns.DisplayName, lq):
			matched = append(matched, ns)
		}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		a, b := matched[i], matched[j]
		if ea, eb := strings.EqualFold(a.Slug, q), strings.EqualFold(b.Slug, q); ea != eb {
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
	if q != "" {
		repoResults, err := s.searchRepos(ctx, info, scope, q, ctxProject)
		if err != nil {
			return nil, err
		}
		results = append(results, repoResults...)
	}
	return results, nil
}

func (s *AssistantTagService) searchRepos(ctx context.Context, info *model.AuthInfo, scope *model.ProjectScope, q string, ctxProject *model.ScopedProject) ([]model.AssistantTagResult, error) {
	lq := strings.ToLower(q)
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

	var matched []model.ScopedSourceRepo
	for _, r := range repos {
		full := ""
		if r.Repo.FullName != nil {
			full = *r.Repo.FullName
		}
		if strings.HasPrefix(strings.ToLower(r.Repo.Name), lq) || strings.HasPrefix(strings.ToLower(full), lq) {
			matched = append(matched, r)
		}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		a, b := matched[i], matched[j]
		if ea, eb := strings.EqualFold(a.Repo.Name, q), strings.EqualFold(b.Repo.Name, q); ea != eb {
			return ea
		}
		if ca, cb := linkedToContext(a), linkedToContext(b); ca != cb {
			return ca
		}
		return a.Repo.Name < b.Repo.Name
	})
	matched = firstN(matched, tagSearchOtherLimit)
	if len(matched) == 0 {
		return nil, nil
	}

	ids := make([]uuid.UUID, len(matched))
	for i, r := range matched {
		ids[i] = r.Repo.ID
	}
	counts, err := s.store.MemoryFileCounts(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("counting tag memory files: %w", err)
	}

	byID := scope.ByID()
	var out []model.AssistantTagResult
	for _, r := range matched {
		qualify := nameCount[strings.ToLower(r.Repo.Name)] > 1
		path, memPath := s.repoPaths(r, ctxID, byID)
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
