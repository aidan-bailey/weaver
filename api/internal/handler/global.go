package handler

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// GlobalHandler serves the cross-namespace list endpoints under /api/v1: one
// view over every project the caller can see, narrowed by namespace and
// project query parameters.
type GlobalHandler struct {
	projects   *service.ProjectService
	items      *service.WorkItemService
	milestones *service.MilestoneService
	repos      *service.SourceRepoService
	agents     *service.AgentSessionService
	baseURL    string
}

// NewGlobalHandler creates a GlobalHandler. baseURL is the public web base
// (e.g. https://weaver.example.com), used to build absolute work item links.
func NewGlobalHandler(
	projects *service.ProjectService,
	items *service.WorkItemService,
	milestones *service.MilestoneService,
	repos *service.SourceRepoService,
	agents *service.AgentSessionService,
	baseURL string,
) *GlobalHandler {
	return &GlobalHandler{
		projects:   projects,
		items:      items,
		milestones: milestones,
		repos:      repos,
		agents:     agents,
		baseURL:    baseURL,
	}
}

// parseScopeQuery reads the namespace and project narrowing parameters: each is
// a comma-separated list, trimmed, with empty entries dropped.
func parseScopeQuery(q url.Values) model.ScopeQuery {
	return model.ScopeQuery{
		Namespaces: splitCSV(q.Get("namespace")),
		Projects:   splitCSV(q.Get("project")),
	}
}

func splitCSV(v string) []string {
	var out []string
	for _, part := range strings.Split(v, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// validStatusCategories are the workflow categories the global views filter by.
var validStatusCategories = map[string]bool{
	model.CategoryTodo:       true,
	model.CategoryInProgress: true,
	model.CategoryDone:       true,
	model.CategoryCancelled:  true,
}

// Items handles GET /api/v1/items: work items across the caller's projects.
// Status filtering is by category (status_category), since status names differ
// per workflow, and a parent given as a display ID is rejected because the key
// is ambiguous across namespaces.
func (h *GlobalHandler) Items(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	q := r.URL.Query()
	filter, msg := parseWorkItemListFilter(r.Context(), q)
	if msg != "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, msg)
		return
	}
	if len(filter.Statuses) > 0 {
		writeError(w, http.StatusBadRequest, CodeValidationError,
			"status is per-workflow and not supported across projects; use status_category")
		return
	}
	if filter.ParentDisplayID != "" {
		writeError(w, http.StatusBadRequest, CodeValidationError,
			"parent must be an item ID or none across projects")
		return
	}
	if v := q.Get("status_category"); v != "" {
		for _, c := range strings.Split(v, ",") {
			c = strings.TrimSpace(c)
			if !validStatusCategories[c] {
				writeError(w, http.StatusBadRequest, CodeValidationError, "invalid status_category parameter")
				return
			}
			filter.StatusCategories = append(filter.StatusCategories, c)
		}
	}

	scope, err := h.projects.ResolveScope(r.Context(), info, parseScopeQuery(q))
	if err != nil {
		handleWorkItemError(w, r, err, "failed to resolve project scope")
		return
	}

	result, err := h.items.ListAcross(r.Context(), info, scope, filter)
	if err != nil {
		handleWorkItemError(w, r, err, "failed to list work items")
		return
	}

	byID := scope.ByID()
	items := make([]workItemResponse, len(result.Items))
	for i := range result.Items {
		sp := byID[result.Items[i].ProjectID]
		resp := toWorkItemResponse(&result.Items[i], sp.ProjectKey, h.baseURL, sp.NamespaceSlug)
		resp.NamespaceSlug = sp.NamespaceSlug
		resp.NamespaceName = sp.NamespaceName
		resp.NamespaceIcon = sp.NamespaceIcon
		resp.NamespaceColor = sp.NamespaceColor
		resp.ProjectName = sp.ProjectName
		items[i] = resp
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"data": items,
		"meta": map[string]interface{}{
			"cursor":   result.Cursor,
			"has_more": result.HasMore,
			"total":    result.Total,
		},
	})
}
