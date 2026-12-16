package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// find_items: work items by filter, the caller's inbox, or (assistant set
// only) a search by meaning.

const (
	findItemsDefaultLimit = 50
	findItemsQueryLimit   = 10 // a search by meaning returns up to this many per section by default
	findItemsMaxLimit     = 100
)

var findItemsSorts = []string{"created_at", "updated_at", "due_date", "item_number", "type", "title", "status", "priority", "complexity", "sla_target_at"}

// complexityFilters are the values the complexity filter takes: the levels
// and none, for an item with no complexity.
var complexityFilters = []string{"low", "medium", "high", "xhigh", "none"}

var statusCategories = []string{"todo", "in_progress", "done", "cancelled"}

func findItemsTool(set string) mcp.Tool {
	description := "Find work items by filters, or list your inbox (inbox: true). One line per item, then the total and, if more remain, a cursor to pass back."
	props := `"project":{"type":"string","description":"KEY or namespace/KEY"},
"namespace":{"type":"string","description":"Namespace slug: narrows a search without project"},
"status":{"type":"array","items":{"type":"string"},"description":"Status names; needs project (see get_projects)"},
"status_category":{"type":"array","items":{"type":"string","enum":["todo","in_progress","done","cancelled"]}},
"priority":{"type":"array","items":{"type":"string","enum":["critical","high","medium","low"]}},
"complexity":{"type":"array","items":{"type":"string","enum":["low","medium","high","xhigh","none"]}},
"type":{"type":"array","items":{"type":"string","enum":["task","ticket","bug","feedback","epic"]}},
"assignee":{"type":"string","description":"Email, exact name, 'me' or 'unassigned'"},
"milestone":{"type":"array","items":{"type":"string"},"description":"Milestone names (needs project), or ['none']"},
"repositories":{"type":"array","items":{"type":"string"},"description":"Linked repository names, or ['none']"},
"label":{"type":"array","items":{"type":"string"},"description":"Carrying all of these"},
"queue":{"type":"array","items":{"type":"string"},"description":"One queue name; needs project"},
"parent":{"type":"string","description":"Parent item, or 'none' for top-level items"},
"has_parent":{"type":"boolean"},
"has_sub_items":{"type":"boolean"},
"has_problems":{"type":"boolean","description":"Has open item-check findings"},
"dependency":{"type":"string","enum":["blocked","ready"]},
"text":{"type":"string","description":"Keyword search"},
"inbox":{"type":"boolean","description":"Your inbox in its order; combines only with text and include_completed"},
"include_completed":{"type":"boolean","description":"Inbox only"},
"sort":{"type":"string","enum":["created_at","updated_at","due_date","item_number","type","title","status","priority","complexity","sla_target_at"]},
"order":{"type":"string","enum":["asc","desc"]},
"limit":{"type":"integer","description":"Default 50, at most 100"},
"cursor":{"type":"string","description":"From the last result; repeat its filters"},
"detail":{"type":"string","enum":["brief","full"],"description":"full adds descriptions"}`
	if slices.Contains(runnerSets, set) {
		description += " With query, searches by meaning instead."
		props += `,
"query":{"type":"string","description":"By meaning, at most 200 bytes; combines only with project, namespace, kinds, limit (default 10)"},
"kinds":{"type":"array","items":{"type":"string","enum":["work_item","project","milestone","queue","team","comment","attachment"]},"description":"With query: what to return. Default all"}`
	}
	return rawTool("find_items", description, `{"type":"object","properties":{`+props+`}}`)
}

type findItemsArgs struct {
	Project          string   `json:"project"`
	Namespace        string   `json:"namespace"`
	Status           []string `json:"status"`
	StatusCategory   []string `json:"status_category"`
	Priority         []string `json:"priority"`
	Type             []string `json:"type"`
	Complexity       []string `json:"complexity"`
	Assignee         string   `json:"assignee"`
	Milestone        []string `json:"milestone"`
	Repositories     []string `json:"repositories"`
	Label            []string `json:"label"`
	Queue            []string `json:"queue"`
	Parent           string   `json:"parent"`
	HasParent        *bool    `json:"has_parent"`
	HasSubItems      *bool    `json:"has_sub_items"`
	HasProblems      bool     `json:"has_problems"`
	Dependency       string   `json:"dependency"`
	Text             string   `json:"text"`
	Inbox            bool     `json:"inbox"`
	IncludeCompleted bool     `json:"include_completed"`
	Sort             string   `json:"sort"`
	Order            string   `json:"order"`
	Limit            int      `json:"limit"`
	Cursor           string   `json:"cursor"`
	Detail           string   `json:"detail"`
	Query            string   `json:"query"`
	Kinds            []string `json:"kinds"`
}

// given names every argument that was set, except project, namespace, limit,
// query and kinds, which each mode checks itself.
func (a findItemsArgs) given() []string {
	var out []string
	add := func(name string, set bool) {
		if set {
			out = append(out, name)
		}
	}
	add("status", len(a.Status) > 0)
	add("status_category", len(a.StatusCategory) > 0)
	add("priority", len(a.Priority) > 0)
	add("type", len(a.Type) > 0)
	add("complexity", len(a.Complexity) > 0)
	add("assignee", a.Assignee != "")
	add("milestone", len(a.Milestone) > 0)
	add("repositories", len(a.Repositories) > 0)
	add("label", len(a.Label) > 0)
	add("queue", len(a.Queue) > 0)
	add("parent", a.Parent != "")
	add("has_parent", a.HasParent != nil)
	add("has_sub_items", a.HasSubItems != nil)
	add("has_problems", a.HasProblems)
	add("dependency", a.Dependency != "")
	add("text", a.Text != "")
	add("inbox", a.Inbox)
	add("include_completed", a.IncludeCompleted)
	add("sort", a.Sort != "")
	add("order", a.Order != "")
	add("cursor", a.Cursor != "")
	add("detail", a.Detail != "")
	return out
}

func handleFindItems(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args findItemsArgs
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	args.Query = strings.TrimSpace(args.Query)
	args.Text = strings.TrimSpace(args.Text)
	args.Project = strings.TrimSpace(args.Project)
	args.Namespace = strings.TrimSpace(args.Namespace)
	if args.Limit < 0 {
		return mcp.NewToolResultError("limit must be 1 to 100"), nil
	}
	if err := checkFindItemsEnums(args); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	switch {
	case args.Query != "":
		return findBySearch(args), nil
	case len(args.Kinds) > 0:
		return mcp.NewToolResultError("kinds goes with query; to filter work items use type"), nil
	case args.Inbox:
		return findInInbox(args), nil
	case args.IncludeCompleted:
		return mcp.NewToolResultError("include_completed is for inbox: true; elsewhere filter with status_category"), nil
	}
	return findByFilters(args), nil
}

// checkFindItemsEnums refuses a value outside its enum before any request.
func checkFindItemsEnums(a findItemsArgs) error {
	check := func(name, v string, allowed []string) error {
		if v != "" && !slices.Contains(allowed, v) {
			return fmt.Errorf("unknown %s %q; use one of %s", name, v, strings.Join(allowed, ", "))
		}
		return nil
	}
	for _, c := range a.StatusCategory {
		if err := check("status_category", c, statusCategories); err != nil {
			return err
		}
	}
	for _, c := range a.Complexity {
		if err := check("complexity", c, complexityFilters); err != nil {
			return err
		}
	}
	for _, k := range a.Kinds {
		if err := check("kind", k, searchEntityTypes); err != nil {
			return err
		}
	}
	for _, e := range []error{
		check("sort", a.Sort, findItemsSorts),
		check("order", a.Order, []string{"asc", "desc"}),
		check("dependency", a.Dependency, []string{"blocked", "ready"}),
		check("detail", a.Detail, []string{"brief", "full"}),
	} {
		if e != nil {
			return e
		}
	}
	return nil
}

// --- Search by meaning ---

func findBySearch(a findItemsArgs) *mcp.CallToolResult {
	if extra := a.given(); len(extra) > 0 {
		return mcp.NewToolResultError(fmt.Sprintf("query searches by meaning and combines only with project, namespace, kinds and limit, not %s. Drop query and use text (keyword search) to combine a search with filters",
			strings.Join(extra, ", ")))
	}
	if len(a.Query) > searchMaxQueryBytes {
		return mcp.NewToolResultError(fmt.Sprintf("query is too long (%d bytes; the search takes at most %d). Shorten it to its key words", len(a.Query), searchMaxQueryBytes))
	}
	limit := a.Limit
	if limit == 0 {
		limit = findItemsQueryLimit
	}
	limit = min(limit, findItemsMaxLimit)
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error())
	}
	p := SearchParams{Query: a.Query, EntityTypes: strings.Join(a.Kinds, ","), Limit: limit}
	if a.Namespace != "" {
		p.Namespace = normalizeNamespace(a.Namespace)
	}
	if a.Project != "" {
		loc, err := resolveProject(c, qualifyProject(a.Project, a.Namespace))
		if err != nil {
			return mcp.NewToolResultError(err.Error())
		}
		p.Project, p.Namespace = loc.Key, loc.Namespace
	}
	res, err := c.SearchAll(p)
	if err != nil {
		return mcp.NewToolResultError("search failed: " + err.Error())
	}
	var out output
	if _, cut := out.addCut(formatSearch(a.Query, a.Kinds, limit, res)); cut {
		out.left("further matches: call find_items with a smaller limit, kinds, or a narrower query")
	}
	return out.result()
}

// qualifyProject puts a bare project key in namespace ns when one is given.
func qualifyProject(project, ns string) string {
	if ns == "" || strings.Contains(project, "/") {
		return project
	}
	return ns + "/" + project
}

// --- Inbox ---

func findInInbox(a findItemsArgs) *mcp.CallToolResult {
	var extra []string
	for _, name := range a.given() {
		if !slices.Contains([]string{"inbox", "text", "include_completed", "detail"}, name) {
			extra = append(extra, name)
		}
	}
	if a.Project != "" {
		extra = append(extra, "project")
	}
	if a.Namespace != "" {
		extra = append(extra, "namespace")
	}
	if len(extra) > 0 {
		return mcp.NewToolResultError(fmt.Sprintf("inbox combines only with text and include_completed, not %s. Drop inbox to filter work items", strings.Join(extra, ", ")))
	}
	limit := a.Limit
	if limit == 0 {
		limit = findItemsDefaultLimit
	}
	limit = min(limit, findItemsMaxLimit)
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error())
	}
	list, err := c.ListInbox(ListInboxParams{Search: a.Text, IncludeCompleted: a.IncludeCompleted, Limit: limit})
	if err != nil {
		return mcp.NewToolResultError("listing your inbox: " + err.Error())
	}
	dir, _ := projectDirectory(c, false)

	var out output
	which := "not counting completed items"
	if a.IncludeCompleted {
		which = "completed items included"
	}
	out.add(fmt.Sprintf("Your inbox: %d items (%s), in inbox order.\n\n", list.Total, which))
	var notShown []string
	for i, it := range list.Items {
		ref := inboxRef(c, dir, it)
		var parts []string
		parts = append(parts, fmt.Sprintf("%d. %s [%s] %s", i+1, ref, it.Type, it.Title), it.Status, it.Priority)
		if it.AssigneeDisplayName != "" {
			parts = append(parts, it.AssigneeDisplayName)
		} else {
			parts = append(parts, "unassigned")
		}
		if it.DueDate != nil && *it.DueDate != "" {
			parts = append(parts, "due "+*it.DueDate)
		}
		if it.ProjectName != "" {
			parts = append(parts, "project "+it.ProjectName)
		}
		block := strings.Join(parts, " · ") + "\n"
		if a.Detail == "full" && strings.TrimSpace(it.Description) != "" {
			block += indentLines(it.Description) + "\n"
		}
		if out.room() < len(block)+300 {
			notShown = append(notShown, ref)
			continue
		}
		out.add(block)
	}
	if len(list.Items) == 0 {
		out.add("Nothing in it matches.\n")
	}
	if len(notShown) > 0 {
		out.left("inbox items not shown: " + strings.Join(notShown, ", ") + ". get_items reads them, or call find_items with inbox true and detail brief")
	}
	if list.HasMore && limit < findItemsMaxLimit {
		out.left(fmt.Sprintf("the rest of your inbox: call find_items with inbox true and limit %d", findItemsMaxLimit))
	}
	return out.result()
}

// inboxRef prints an inbox row's item so it can be passed back. The row names
// its project by key and name but not namespace, so the namespace is found
// through the project directory when the key alone is ambiguous.
func inboxRef(c *Client, dir []Project, it InboxItem) string {
	var byKey, byName []Project
	for _, p := range dir {
		if p.Key == it.ProjectKey {
			byKey = append(byKey, p)
			if p.Name == it.ProjectName {
				byName = append(byName, p)
			}
		}
	}
	pick := byKey
	if len(byKey) > 1 {
		pick = byName
	}
	if len(pick) != 1 {
		return it.DisplayID
	}
	n := strings.TrimPrefix(it.DisplayID, it.ProjectKey+"-")
	return showProject(c, projectLoc{Namespace: pick[0].NamespaceSlug, Key: pick[0].Key}) + "-" + n
}

// --- Filters ---

// listWorkItemsAt GETs one page of work items from a list route
// (/api/v1/items, or a project's items) with query q.
func (c *Client) listWorkItemsAt(path string, q url.Values) (*WorkItemList, error) {
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Data []WorkItem `json:"data"`
		Meta listMeta   `json:"meta"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode work items: %w", err)
	}
	return &WorkItemList{Items: raw.Data, Cursor: raw.Meta.Cursor, HasMore: raw.Meta.HasMore, Total: raw.Meta.Total}, nil
}

// resolveStatus resolves a status by name or display name within the
// project's workflow, case-insensitively, to the name the API filters by.
func resolveStatus(c *Client, projectKey, ref string) (string, error) {
	got, err := resolveNamed("status", ref, "statuses|"+c.namespace+"|"+projectKey, func() ([]named, error) {
		statuses, err := c.ListProjectStatuses(projectKey)
		if err != nil {
			return nil, err
		}
		out := make([]named, len(statuses))
		for i, s := range statuses {
			out[i] = named{ID: s.Name, Names: []string{s.Name, s.DisplayName}, Label: s.Name}
		}
		return out, nil
	})
	return got.ID, err
}

func findByFilters(a findItemsArgs) *mcp.CallToolResult {
	limit := a.Limit
	if limit == 0 {
		limit = findItemsDefaultLimit
	}
	limit = min(limit, findItemsMaxLimit)
	if a.Project == "" {
		switch {
		case len(a.Status) > 0:
			return mcp.NewToolResultError("status names belong to a project's workflow: give project (get_projects lists its statuses), or filter across projects with status_category")
		case len(a.Milestone) > 0 && !onlyNone(a.Milestone):
			return mcp.NewToolResultError("milestone names belong to a project: give project, or use ['none']")
		case len(a.Queue) > 0:
			return mcp.NewToolResultError("queue names belong to a project: give project")
		}
	}
	if len(a.Queue) > 1 {
		return mcp.NewToolResultError("the API filters by one queue at a time; give one queue per call")
	}
	if len(a.Status) > 0 && len(a.StatusCategory) > 0 {
		return mcp.NewToolResultError("give status or status_category, not both")
	}

	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error())
	}
	if _, err := projectDirectory(c, false); err != nil && a.Project != "" {
		return mcp.NewToolResultError("listing projects: " + err.Error())
	}

	q := url.Values{}
	var path string
	var loc projectLoc
	nc := c
	if a.Project != "" {
		loc, err = resolveProject(c, qualifyProject(a.Project, a.Namespace))
		if err != nil {
			return mcp.NewToolResultError(err.Error())
		}
		nc = c.in(loc.Namespace)
		if len(a.StatusCategory) > 0 {
			// The project route filters by status name only; the global route
			// takes a category and narrows to one project.
			path = "/api/v1/items"
			q.Set("project", loc.Namespace+"/"+loc.Key)
		} else {
			path = "/api/v1" + nc.nsPrefix() + "/projects/" + url.PathEscape(loc.Key) + "/items"
		}
	} else {
		path = "/api/v1/items"
		if a.Namespace != "" {
			q.Set("namespace", normalizeNamespace(a.Namespace))
		}
	}

	setList := func(name string, vals []string) {
		if len(vals) > 0 {
			q.Set(name, strings.Join(vals, ","))
		}
	}
	setList("status_category", a.StatusCategory)
	setList("priority", a.Priority)
	setList("type", a.Type)
	setList("complexity", a.Complexity)
	setList("labels_all", a.Label) // every one of them; ?label= is its deprecated alias
	if len(a.Status) > 0 {
		names := make([]string, len(a.Status))
		for i, s := range a.Status {
			if names[i], err = resolveStatus(nc, loc.Key, s); err != nil {
				return mcp.NewToolResultError(err.Error())
			}
		}
		q.Set("status", strings.Join(names, ","))
	}
	if a.Assignee != "" {
		switch v := strings.TrimSpace(a.Assignee); {
		case strings.EqualFold(v, "unassigned"), strings.EqualFold(v, "none"):
			q.Set("assignees", "unassigned")
		case strings.EqualFold(v, "me"):
			q.Set("assignees", "me")
		default:
			id, err := resolveUser(c, v)
			if err != nil {
				return mcp.NewToolResultError(err.Error())
			}
			q.Set("assignees", id)
		}
	}
	if len(a.Milestone) > 0 {
		ids := make([]string, len(a.Milestone))
		for i, m := range a.Milestone {
			if strings.EqualFold(strings.TrimSpace(m), "none") {
				ids[i] = "none"
				continue
			}
			got, err := resolveMilestone(nc, loc.Key, m)
			if err != nil {
				return mcp.NewToolResultError(err.Error())
			}
			ids[i] = got.ID
		}
		q.Set("milestones", strings.Join(ids, ","))
	}
	if len(a.Repositories) > 0 {
		ids := make([]string, len(a.Repositories))
		for i, r := range a.Repositories {
			if strings.EqualFold(strings.TrimSpace(r), "none") {
				ids[i] = "none"
				continue
			}
			var got named
			if a.Project != "" {
				got, err = resolveProjectRepository(nc, loc.Key, r)
			} else {
				got, err = resolveRepository(c, r)
			}
			if err != nil {
				return mcp.NewToolResultError(err.Error())
			}
			ids[i] = got.ID
		}
		q.Set("repositories", strings.Join(ids, ","))
	}
	if len(a.Queue) == 1 {
		got, err := resolveQueue(nc, loc.Key, a.Queue[0])
		if err != nil {
			return mcp.NewToolResultError(err.Error())
		}
		q.Set("queue", got.ID)
	}
	if a.Parent != "" {
		if strings.EqualFold(strings.TrimSpace(a.Parent), "none") {
			q.Set("parent", "none")
		} else {
			ploc, err := resolveItem(c, a.Parent)
			if err != nil {
				return mcp.NewToolResultError(err.Error())
			}
			parent, err := c.in(ploc.Namespace).GetWorkItem(ploc.Key, ploc.Number)
			if err != nil {
				return mcp.NewToolResultError(fmt.Sprintf("reading parent %s: %v", a.Parent, err))
			}
			q.Set("parent", parent.ID)
		}
	}
	if a.HasParent != nil {
		q.Set("has_parent", strconv.FormatBool(*a.HasParent))
	}
	if a.HasSubItems != nil {
		q.Set("has_sub_items", strconv.FormatBool(*a.HasSubItems))
	}
	if a.HasProblems {
		q.Set("has_problems", "true")
	}
	if a.Dependency != "" {
		q.Set("dependency", a.Dependency)
	}
	if a.Text != "" {
		q.Set("q", a.Text)
	}
	if a.Sort != "" {
		q.Set("sort", a.Sort)
	}
	if a.Order != "" {
		q.Set("order", a.Order)
	}
	if a.Cursor != "" {
		q.Set("cursor", strings.TrimSpace(a.Cursor))
	}
	q.Set("limit", strconv.Itoa(limit))

	list, err := c.listWorkItemsAt(path, q)
	if err != nil {
		return mcp.NewToolResultError("listing work items: " + err.Error())
	}
	return renderFoundItems(c, list, loc.Namespace, a.Detail == "full")
}

func onlyNone(vals []string) bool {
	for _, v := range vals {
		if !strings.EqualFold(strings.TrimSpace(v), "none") {
			return false
		}
	}
	return true
}

// projectNames holds the names a page of items needs from one project.
type projectNames struct {
	users      map[string]string
	milestones map[string]string
}

// renderFoundItems prints a page of items, one line each, naming users and
// milestones through each project's lists. ns is the namespace of a
// project-route page; global rows carry their own.
func renderFoundItems(c *Client, list *WorkItemList, ns string, full bool) *mcp.CallToolResult {
	nsOf := func(it WorkItem) string {
		if it.NamespaceSlug != "" {
			return normalizeNamespace(it.NamespaceSlug)
		}
		return normalizeNamespace(ns)
	}
	// One worker per project on the page reads its members and milestones.
	byProject := map[projectLoc][]string{}
	var order []projectLoc
	for _, it := range list.Items {
		p := projectLoc{Namespace: nsOf(it), Key: it.ProjectKey}
		if _, ok := byProject[p]; !ok {
			order = append(order, p)
			byProject[p] = nil
		}
		if it.MilestoneID != nil && !slices.Contains(byProject[p], *it.MilestoneID) {
			byProject[p] = append(byProject[p], *it.MilestoneID)
		}
	}
	loaded := parallelMap(len(order), func(i int) projectNames {
		p := order[i]
		pc := c.in(p.Namespace)
		pn := projectNames{users: userNames(pc, p.Key), milestones: map[string]string{}}
		for _, id := range byProject[p] {
			pn.milestones[id] = milestoneName(pc, p.Key, id)
		}
		return pn
	})
	names := make(map[projectLoc]projectNames, len(order))
	for i, p := range order {
		names[p] = loaded[i]
	}

	type row struct{ ref, line, desc string }
	rows := make([]row, len(list.Items))
	lineBytes := 0
	for i, it := range list.Items {
		p := projectLoc{Namespace: nsOf(it), Key: it.ProjectKey}
		pn := names[p]
		ref := fmt.Sprintf("%s-%d", showProject(c, p), it.ItemNumber)
		parts := []string{fmt.Sprintf("- %s [%s] %s", ref, it.Type, it.Title), it.Status, it.Priority}
		if it.Complexity != nil && *it.Complexity != "" {
			parts = append(parts, *it.Complexity)
		}
		if it.AssigneeID != nil {
			parts = append(parts, nameOr(pn.users, *it.AssigneeID))
		} else {
			parts = append(parts, "unassigned")
		}
		if it.MilestoneID != nil {
			parts = append(parts, "milestone "+pn.milestones[*it.MilestoneID])
		}
		if len(it.Labels) > 0 {
			parts = append(parts, "labels "+strings.Join(it.Labels, ", "))
		}
		if it.Parent != nil {
			pref := it.Parent.DisplayID
			if it.Parent.ProjectKey != "" && it.Parent.ItemNumber > 0 {
				pref = fmt.Sprintf("%s-%d", showProject(c, projectLoc{Namespace: p.Namespace, Key: it.Parent.ProjectKey}), it.Parent.ItemNumber)
			}
			parts = append(parts, "parent "+pref)
		}
		if s := it.SubItemSummary; s != nil && s.Total > 0 {
			text := fmt.Sprintf("sub-items %d/%d done", s.Completed, s.Total)
			if s.Blocked > 0 {
				text += fmt.Sprintf(" (%d blocked)", s.Blocked)
			}
			parts = append(parts, text)
		}
		if it.BlockerSummary != nil && it.BlockerSummary.Open > 0 {
			parts = append(parts, fmt.Sprintf("BLOCKED by %d", it.BlockerSummary.Open))
		}
		if len(it.Repositories) > 0 {
			repos := make([]string, len(it.Repositories))
			for j, r := range it.Repositories {
				repos[j] = r.Name
			}
			parts = append(parts, "repos "+strings.Join(repos, ", "))
		}
		if it.DueDate != nil && *it.DueDate != "" {
			parts = append(parts, "due "+*it.DueDate)
		}
		rows[i] = row{ref: ref, line: strings.Join(parts, " · ") + "\n"}
		if full && it.Description != nil && strings.TrimSpace(*it.Description) != "" {
			rows[i].desc = indentLines(*it.Description) + "\n"
		}
		lineBytes += len(rows[i].line)
	}

	var out output
	if len(list.Items) == 0 {
		out.add("No work items match.\n")
	} else {
		out.add(fmt.Sprintf("%d of %d matching work items:\n\n", len(list.Items), list.Total))
	}
	const footerRoom = 400
	// With descriptions, each item gets an equal share of what the lines leave.
	share := max(300, (out.room()-lineBytes-footerRoom)/max(1, len(rows)))
	var notShown, descCut []string
	for _, r := range rows {
		if out.room() < len(r.line)+footerRoom {
			notShown = append(notShown, r.ref)
			continue
		}
		out.add(r.line)
		if r.desc == "" {
			continue
		}
		budget := min(share, out.room()-footerRoom)
		if len(r.desc) <= budget {
			out.add(r.desc)
			continue
		}
		kept, _ := cutToLines(r.desc, max(0, budget-80))
		out.add(kept + "\n  (description cut short)\n")
		descCut = append(descCut, r.ref)
	}
	footer := fmt.Sprintf("\nTotal: %d.", list.Total)
	if list.HasMore && list.Cursor != nil && *list.Cursor != "" {
		footer += fmt.Sprintf(" More remain: call find_items with the same arguments and cursor %q.", *list.Cursor)
	}
	out.add(footer + "\n")
	if len(descCut) > 0 {
		out.left("the rest of these descriptions: " + strings.Join(descCut, ", ") + ". get_items reads them whole")
	}
	if len(notShown) > 0 {
		out.left("items not shown: " + strings.Join(notShown, ", ") + ". get_items reads them, or call find_items with a smaller limit")
	}
	return out.result()
}

// indentLines indents every line of text by two spaces, so a description
// sits under its item's line.
func indentLines(text string) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	for i, l := range lines {
		lines[i] = "  " + l
	}
	return strings.Join(lines, "\n")
}
