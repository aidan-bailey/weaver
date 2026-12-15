package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/weburl"
)

const (
	preambleMaxValues    = 20
	preambleMaxValueLen  = 100 // runes
	preambleMaxPathRunes = 200
)

// preambleFilterKeys are the filters the preamble passes on, in the order it
// prints them.
var preambleFilterKeys = []string{"status", "type", "priority", "complexity", "assignee", "milestone", "repositories", "hierarchy", "labels_all", "labels_any", "labels_none", "q", "sort", "order", "view"}

var preambleSlug = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// PreambleRefs is what BuildPreamble needs beyond the page context.
type PreambleRefs struct {
	BaseURL     string
	SavedSearch *model.SavedSearch
	Workflow    *model.Workflow
}

// BuildPreamble renders the page-context block put before the user's text. It
// returns "" for a nil or empty context. pc must already be validated.
func BuildPreamble(pc *model.AssistantPageContext, r PreambleRefs) string {
	if pc == nil {
		return ""
	}
	var lines []string
	if pc.Namespace != "" {
		lines = append(lines, "Namespace: "+pc.Namespace)
	}
	if pc.ProjectKey != "" {
		lines = append(lines, "Project: "+qualifiedProject(pc.Namespace, pc.ProjectKey))
	}
	if page := preamblePage(pc, r); page != "" {
		lines = append(lines, "Page: "+page)
	}
	if ss := r.SavedSearch; ss != nil {
		line := fmt.Sprintf("Saved search: %q", cleanText(ss.Name, preambleMaxValueLen))
		if f := savedSearchFilterText(ss.Filters); f != "" {
			line += " (" + f + ")"
		}
		lines = append(lines, line)
	}
	if f := filterText(pc.Filters); f != "" {
		lines = append(lines, "Filters: "+f)
	}
	if len(lines) == 0 {
		return ""
	}
	return "[Weaver page context: what the user is looking at]\n" + strings.Join(lines, "\n") + "\n[End page context]"
}

func preamblePage(pc *model.AssistantPageContext, refs PreambleRefs) string {
	base := refs.BaseURL
	project := func() string { return weburl.Project(base, pc.Namespace, pc.ProjectKey) }
	hasProject := pc.ProjectKey != ""
	switch pc.Page {
	case "item":
		if hasProject && pc.ItemNumber > 0 {
			return fmt.Sprintf("work item %s (%s)", qualifiedItem(pc.Namespace, pc.ProjectKey, pc.ItemNumber),
				weburl.WorkItem(base, pc.Namespace, pc.ProjectKey, pc.ItemNumber))
		}
	case "board":
		return "board"
	case "items":
		return "work item list"
	case "milestones":
		return "milestone list"
	case "milestone":
		if hasProject && pc.MilestoneID != "" {
			return fmt.Sprintf("milestone %s (%s/milestones/%s)", pc.MilestoneID, project(), pc.MilestoneID)
		}
	case "queues":
		return "queue list"
	case "queue":
		if hasProject && pc.QueueID != "" {
			return fmt.Sprintf("queue %s (%s/queues/%s/items)", pc.QueueID, project(), pc.QueueID)
		}
	case "overview":
		return "project overview"
	case "settings":
		return "project settings"
	case "workflow_actions":
		if pc.WorkflowID == "" {
			return ""
		}
		wf := refs.Workflow
		if wf == nil {
			return "agentic actions for workflow " + pc.WorkflowID
		}
		line := fmt.Sprintf("agentic actions for workflow %q (%s) (%s/admin/workflows/%s/actions)",
			cleanText(wf.Name, preambleMaxValueLen), pc.WorkflowID, base, pc.WorkflowID)
		if wf.ProjectID != nil {
			line += " (project workflow: actions can't attach to it)"
		}
		return line
	case "other":
		return pc.Path
	}
	return ""
}

func filterText(f map[string][]string) string {
	var parts []string
	for _, k := range preambleFilterKeys {
		if vs := f[k]; len(vs) > 0 {
			parts = append(parts, k+"="+strings.Join(vs, ","))
		}
	}
	return strings.Join(parts, "; ")
}

func savedSearchFilterText(f model.SavedSearchFilters) string {
	m := map[string][]string{
		"status": f.Status, "type": f.Type, "priority": f.Priority, "complexity": f.Complexity, "assignee": f.Assignee,
		"milestone": f.Milestone, "repositories": f.Repositories, "hierarchy": f.Hierarchy,
		"labels_all": f.LabelsAll, "labels_any": f.LabelsAny, "labels_none": f.LabelsNone,
	}
	if f.Search != "" {
		m["q"] = []string{f.Search}
	}
	for k, vs := range m {
		m[k] = cleanValues(vs)
	}
	return filterText(m)
}

// cleanText removes control characters (newlines included), turns square
// brackets into parentheses so no value can open or close the page-context
// block, and cuts s to max runes.
func cleanText(s string, max int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if unicode.IsControl(r) {
			continue
		}
		if n == max {
			break
		}
		switch r {
		case '[':
			r = '('
		case ']':
			r = ')'
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

func cleanValues(vs []string) []string {
	var out []string
	for _, v := range vs {
		if len(out) == preambleMaxValues {
			break
		}
		if c := cleanText(v, preambleMaxValueLen); c != "" {
			out = append(out, c)
		}
	}
	return out
}

func validUUID(s string) string {
	if _, err := uuid.Parse(s); err != nil {
		return ""
	}
	return s
}

// validatePageContext returns a cleaned copy of pc, or nil when its namespace
// or project key is malformed. The saved search ID is checked here for shape
// only; preambleFor checks who may see it.
func validatePageContext(pc *model.AssistantPageContext) *model.AssistantPageContext {
	if pc == nil {
		return nil
	}
	if (pc.Namespace != "" && !preambleSlug.MatchString(pc.Namespace)) ||
		(pc.ProjectKey != "" && !preambleSlug.MatchString(pc.ProjectKey)) {
		return nil
	}
	out := &model.AssistantPageContext{
		Namespace:     pc.Namespace,
		ProjectKey:    pc.ProjectKey,
		Page:          pc.Page,
		MilestoneID:   validUUID(pc.MilestoneID),
		QueueID:       validUUID(pc.QueueID),
		SavedSearchID: validUUID(pc.SavedSearchID),
		WorkflowID:    validUUID(pc.WorkflowID),
		Path:          cleanText(pc.Path, preambleMaxPathRunes),
	}
	if pc.ItemNumber > 0 {
		out.ItemNumber = pc.ItemNumber
	}
	for _, k := range preambleFilterKeys {
		if vs := cleanValues(pc.Filters[k]); len(vs) > 0 {
			if out.Filters == nil {
				out.Filters = map[string][]string{}
			}
			out.Filters[k] = vs
		}
	}
	return out
}

// preambleFor validates pc and renders its preamble. It loads the saved search
// only when it belongs to the context's project and is shared or the caller's,
// and the workflow only on the actions page.
func (s *AssistantService) preambleFor(ctx context.Context, info *model.AuthInfo, raw *model.AssistantPageContext) string {
	pc := validatePageContext(raw)
	if pc == nil {
		return ""
	}
	refs := PreambleRefs{BaseURL: s.baseURL}
	if pc.SavedSearchID != "" && pc.ProjectKey != "" && s.savedSearches != nil && s.projects != nil {
		refs.SavedSearch = s.visibleSavedSearch(ctx, info, pc)
	}
	if pc.Page == "workflow_actions" && pc.WorkflowID != "" && s.workflows != nil {
		wf, err := s.workflows.GetByID(ctx, uuid.MustParse(pc.WorkflowID))
		switch {
		case err == nil:
			refs.Workflow = wf
		case !errors.Is(err, model.ErrNotFound):
			log.Ctx(ctx).Warn().Err(err).Str("workflow_id", pc.WorkflowID).Msg("assistant: load workflow for page context")
		}
	}
	return BuildPreamble(pc, refs)
}

func (s *AssistantService) visibleSavedSearch(ctx context.Context, info *model.AuthInfo, pc *model.AssistantPageContext) *model.SavedSearch {
	project, err := s.projects.GetByKey(ctx, pc.ProjectKey)
	if err != nil {
		return nil
	}
	ss, err := s.savedSearches.GetByID(ctx, uuid.MustParse(pc.SavedSearchID))
	if err != nil || ss.ProjectID != project.ID || (ss.UserID != nil && *ss.UserID != info.UserID) {
		return nil
	}
	cp := *ss
	cp.Name = cleanText(ss.Name, preambleMaxValueLen)
	return &cp
}
