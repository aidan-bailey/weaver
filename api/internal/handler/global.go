package handler

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/loom"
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
	sla        *service.SLAService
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
	sla *service.SLAService,
	baseURL string,
) *GlobalHandler {
	return &GlobalHandler{
		projects:   projects,
		items:      items,
		milestones: milestones,
		repos:      repos,
		agents:     agents,
		sla:        sla,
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
	withRelations, msg := parseListInclude(q)
	if msg != "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, msg)
		return
	}
	for _, c := range splitCSV(q.Get("status_category")) {
		if !validStatusCategories[c] {
			writeError(w, http.StatusBadRequest, CodeValidationError, "invalid status_category parameter")
			return
		}
		filter.StatusCategories = append(filter.StatusCategories, c)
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

	// ListAcross has filled the rows' status categories already.
	var relations *model.ItemRelations
	if withRelations {
		if relations, err = h.items.RelationsForItems(r.Context(), info, result.Items); err != nil {
			handleWorkItemError(w, r, err, "failed to list work items")
			return
		}
	}

	// A failed SLA lookup leaves the rows without sla rather than failing the list.
	slaMap := h.sla.ComputeSLAAcross(r.Context(), result.Items)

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
		resp.SLA = slaMap[result.Items[i].ID]
		items[i] = resp
	}

	body := map[string]interface{}{
		"data": items,
		"meta": map[string]interface{}{
			"cursor":   result.Cursor,
			"has_more": result.HasMore,
			"total":    result.Total,
		},
	}
	if relations != nil {
		addRelations(body, relations)
	}
	writeJSON(w, http.StatusOK, body)
}

// globalMilestoneResponse is a milestone row labelled with its namespace and
// project, so a cross-project list can say where each row lives.
type globalMilestoneResponse struct {
	milestoneResponse
	NamespaceSlug  string `json:"namespace_slug"`
	NamespaceName  string `json:"namespace_name"`
	NamespaceIcon  string `json:"namespace_icon"`
	NamespaceColor string `json:"namespace_color"`
	ProjectKey     string `json:"project_key"`
	ProjectName    string `json:"project_name"`
}

// parseCursorLimit reads the cursor and limit paging parameters. A missing
// cursor is nil and a missing limit is 0 (the repository applies its default);
// a limit above maxLimit is clamped, not rejected. It returns a message when either
// is invalid.
func parseCursorLimit(q url.Values, maxLimit int) (cursor *uuid.UUID, limit int, msg string) {
	if v := q.Get("cursor"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return nil, 0, "invalid cursor parameter"
		}
		cursor = &id
	}
	limit, msg = parseLimit(q, maxLimit)
	if msg != "" {
		return nil, 0, msg
	}
	return cursor, limit, ""
}

// parseLimit reads the limit parameter: 0 when absent (the caller's default
// applies), a message for one that is not a whole number of at least 1, and
// otherwise the number held to maxLimit.
func parseLimit(q url.Values, maxLimit int) (limit int, msg string) {
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return 0, "invalid limit parameter"
		}
		limit = min(n, maxLimit)
	}
	return limit, ""
}

// parseMilestonePage reads status, cursor and limit; it returns a message when
// one is invalid.
func parseMilestonePage(q url.Values) (model.MilestonePage, string) {
	var page model.MilestonePage

	page.Status = q.Get("status")
	if page.Status != "" && page.Status != model.MilestoneStatusOpen && page.Status != model.MilestoneStatusClosed {
		return page, "invalid status parameter"
	}
	cursor, limit, msg := parseCursorLimit(q, model.MaxMilestonePageLimit)
	if msg != "" {
		return page, msg
	}
	page.Cursor, page.Limit = cursor, limit
	return page, ""
}

// Milestones handles GET /api/v1/milestones: milestones with progress across
// the caller's projects, ordered by due date (undated last) and paginated by
// cursor.
func (h *GlobalHandler) Milestones(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	q := r.URL.Query()
	page, msg := parseMilestonePage(q)
	if msg != "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, msg)
		return
	}

	scope, err := h.projects.ResolveScope(r.Context(), info, parseScopeQuery(q))
	if err != nil {
		handleMilestoneError(w, r, err, "failed to resolve project scope")
		return
	}

	milestones, hasMore, err := h.milestones.ListAcross(r.Context(), scope, page)
	if err != nil {
		handleMilestoneError(w, r, err, "failed to list milestones")
		return
	}

	byID := scope.ByID()
	rows := make([]globalMilestoneResponse, len(milestones))
	for i := range milestones {
		sp := byID[milestones[i].ProjectID]
		rows[i] = globalMilestoneResponse{
			milestoneResponse: toMilestoneResponse(&milestones[i]),
			NamespaceSlug:     sp.NamespaceSlug,
			NamespaceName:     sp.NamespaceName,
			NamespaceIcon:     sp.NamespaceIcon,
			NamespaceColor:    sp.NamespaceColor,
			ProjectKey:        sp.ProjectKey,
			ProjectName:       sp.ProjectName,
		}
	}

	cursor := ""
	if hasMore && len(milestones) > 0 {
		cursor = milestones[len(milestones)-1].ID.String()
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"data": rows,
		"meta": map[string]interface{}{
			"cursor":   cursor,
			"has_more": hasMore,
		},
	})
}

// globalRepositoryProject names a project in the caller's scope that links a
// repository.
type globalRepositoryProject struct {
	NamespaceSlug string `json:"namespace_slug"`
	ProjectKey    string `json:"project_key"`
	ProjectName   string `json:"project_name"`
}

// globalRepositoryResponse is a repository labelled with its namespace and the
// in-scope projects that link it. It embeds the DTO, never model.SourceRepo,
// which carries the encrypted token.
type globalRepositoryResponse struct {
	sourceRepoResponse
	NamespaceSlug  string                    `json:"namespace_slug"`
	NamespaceName  string                    `json:"namespace_name"`
	NamespaceIcon  string                    `json:"namespace_icon"`
	NamespaceColor string                    `json:"namespace_color"`
	Projects       []globalRepositoryProject `json:"projects"`
}

// Repositories handles GET /api/v1/repositories: repositories across the
// caller's namespaces and projects, ordered by namespace slug and name and
// paginated by cursor. A repository is listed when a project in the caller's
// scope links it, or when it is in the catalog of a namespace the caller
// belongs to. Naming a project lists only the repositories that project links.
func (h *GlobalHandler) Repositories(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	q := r.URL.Query()
	cursor, limit, msg := parseCursorLimit(q, model.MaxSourceRepoPageLimit)
	if msg != "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, msg)
		return
	}

	query := parseScopeQuery(q)
	scope, err := h.projects.ResolveScope(r.Context(), info, query)
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to resolve project scope")
		return
	}

	includeCatalog := len(query.Projects) == 0
	repos, hasMore, err := h.repos.ListAcross(r.Context(), info, scope, query.Namespaces, includeCatalog, cursor, limit)
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to list source repositories")
		return
	}

	byID := scope.ByID()
	rows := make([]globalRepositoryResponse, len(repos))
	for i := range repos {
		projects := make([]globalRepositoryProject, 0, len(repos[i].LinkedProjectIDs))
		for _, id := range repos[i].LinkedProjectIDs {
			if sp, ok := byID[id]; ok {
				projects = append(projects, globalRepositoryProject{
					NamespaceSlug: sp.NamespaceSlug, ProjectKey: sp.ProjectKey, ProjectName: sp.ProjectName,
				})
			}
		}
		slices.SortFunc(projects, func(a, b globalRepositoryProject) int {
			return cmp.Or(strings.Compare(a.NamespaceSlug, b.NamespaceSlug), strings.Compare(a.ProjectKey, b.ProjectKey))
		})
		rows[i] = globalRepositoryResponse{
			sourceRepoResponse: toSourceRepoResponse(&repos[i].Repo),
			NamespaceSlug:      repos[i].NamespaceSlug,
			NamespaceName:      repos[i].NamespaceName,
			NamespaceIcon:      repos[i].NamespaceIcon,
			NamespaceColor:     repos[i].NamespaceColor,
			Projects:           projects,
		}
	}

	cursorOut := ""
	if hasMore && len(repos) > 0 {
		cursorOut = repos[len(repos)-1].Repo.ID.String()
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"data": rows,
		"meta": map[string]interface{}{
			"cursor":   cursorOut,
			"has_more": hasMore,
		},
	})
}

// globalAgentSessionResponse is an Agents page row labelled with its namespace
// and project and its work item's display ID.
type globalAgentSessionResponse struct {
	activeAgentSessionResponse
	DisplayID      string `json:"display_id"`
	NamespaceSlug  string `json:"namespace_slug"`
	NamespaceName  string `json:"namespace_name"`
	NamespaceIcon  string `json:"namespace_icon"`
	NamespaceColor string `json:"namespace_color"`
	ProjectKey     string `json:"project_key"`
	ProjectName    string `json:"project_name"`
}

// AgentSessions handles GET /api/v1/agent-sessions: active agent sessions
// across the caller's projects, newest first, paginated by cursor. With
// include_ended=true (any other value is ignored) it lists each item's latest
// session instead, ended ones included, in the same shape. The list is empty
// when the loom integration is off.
func (h *GlobalHandler) AgentSessions(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	q := r.URL.Query()
	cursor, limit, msg := parseCursorLimit(q, model.MaxAgentSessionPageLimit)
	if msg != "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, msg)
		return
	}

	scope, err := h.projects.ResolveScope(r.Context(), info, parseScopeQuery(q))
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to resolve project scope")
		return
	}

	list := h.agents.ListActiveAcross
	if q.Get("include_ended") == "true" {
		list = h.agents.ListLatestAcross
	}
	sessions, hasMore, err := list(r.Context(), scope, cursor, limit)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to list agent sessions")
		return
	}

	byID := scope.ByID()
	rows := make([]globalAgentSessionResponse, len(sessions))
	for i := range sessions {
		sp := byID[sessions[i].ProjectID]
		rows[i] = globalAgentSessionResponse{
			activeAgentSessionResponse: toActiveAgentSessionResponse(&sessions[i]),
			DisplayID:                  sp.ProjectKey + "-" + strconv.Itoa(sessions[i].ItemNumber),
			NamespaceSlug:              sp.NamespaceSlug,
			NamespaceName:              sp.NamespaceName,
			NamespaceIcon:              sp.NamespaceIcon,
			NamespaceColor:             sp.NamespaceColor,
			ProjectKey:                 sp.ProjectKey,
			ProjectName:                sp.ProjectName,
		}
	}

	cursorOut := ""
	if hasMore && len(sessions) > 0 {
		cursorOut = sessions[len(sessions)-1].ID.String()
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"data": rows,
		"meta": map[string]interface{}{
			"cursor":   cursorOut,
			"has_more": hasMore,
		},
	})
}

// agentAccountsResponse is loom's plan usage for every account.
type agentAccountsResponse struct {
	Accounts         []loom.AccountUsage `json:"accounts"`
	UsageStaleAfterS int                 `json:"usage_stale_after_s"`
}

// AgentAccounts handles GET /api/v1/agent-sessions/accounts: every loom
// account's plan usage, for the Agents pages' account bar. Only a caller with a
// write role in a scoped project that has a repository with a loom workspace
// may read it (403 otherwise); the list is empty when the loom integration is
// off.
func (h *GlobalHandler) AgentAccounts(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}

	scope, err := h.projects.ResolveScope(r.Context(), info, parseScopeQuery(r.URL.Query()))
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to resolve project scope")
		return
	}

	usage, err := h.agents.AccountUsage(r.Context(), info, scope)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to read loom account usage")
		return
	}
	writeData(w, http.StatusOK, agentAccountsResponse{Accounts: usage.Accounts, UsageStaleAfterS: usage.UsageStaleAfterS})
}
