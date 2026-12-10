package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// create_items: new work items, many at a time, with sub-items and relations
// among them in the same call.

func createItemsTool(string) mcp.Tool {
	return rawTool("create_items",
		"Create work items, each with any field. Give an item a ref and a later item's parent or relation target can name it as $ref, so a parent and its children, or items that block each other, are made in one call. Runs in order; an item whose $ref parent was not created is skipped, a failure does not stop the rest, and nothing is rolled back.",
		`{"type":"object","required":["items"],"properties":{"items":{"type":"array","items":{"type":"object","required":["project","title"],"properties":{
"project":{"type":"string","description":"KEY or namespace/KEY"},
"title":{"type":"string"},
"type":{"type":"string","description":"task (default), ticket, bug, feedback or epic"},
"priority":{"type":"string","description":"critical, high, medium or low; a sub-item defaults to its parent's"},
"description":{"type":"string","description":"Markdown"},
"labels":{"type":"array","items":{"type":"string"}},
"due_date":{"type":"string","description":"YYYY-MM-DD"},
"assignee":{"type":"string","description":"Email, exact name or 'me'"},
"status":{"type":"string","description":"An open status of the item's workflow; default its first"},
"milestone":{"type":"string","description":"Milestone name"},
"queue":{"type":"string","description":"Queue name"},
"parent":{"type":"string","description":"Item reference (KEY-N or namespace/KEY-N), or $ref of an earlier item"},
"repositories":{"type":"array","items":{"type":"string"},"description":"Repository names to link; each must be assigned to the project"},
"relations":{"type":"array","items":{"type":"object","required":["type","target"],"properties":{
"type":{"type":"string","enum":["blocks","blocked_by","relates_to","duplicates","caused_by"]},
"target":{"type":"string","description":"Item reference, or $ref of an earlier item"}}},"description":"Relations from the new item"},
"ref":{"type":"string","description":"A label later items name as $label"}}}}}}`)
}

type newItemArg struct {
	Project      string           `json:"project"`
	Title        string           `json:"title"`
	Type         string           `json:"type"`
	Priority     string           `json:"priority"`
	Description  *string          `json:"description"`
	Labels       []string         `json:"labels"`
	DueDate      *string          `json:"due_date"`
	Assignee     string           `json:"assignee"`
	Status       string           `json:"status"`
	Milestone    string           `json:"milestone"`
	Queue        string           `json:"queue"`
	Parent       string           `json:"parent"`
	Repositories []string         `json:"repositories"`
	Relations    []newRelationArg `json:"relations"`
	Ref          string           `json:"ref"`
}

type newRelationArg struct {
	Type   string `json:"type"`
	Target string `json:"target"`
}

// labelOf returns the label a "$label" reference names, and whether ref is one.
func labelOf(ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if !strings.HasPrefix(ref, "$") {
		return "", false
	}
	return strings.TrimPrefix(ref, "$"), true
}

// checkNewItems refuses a malformed create_items call before any request: a
// missing project or title, a ref given twice, a $label that names no earlier
// item, or an unknown relation type. It returns the call's target count.
func checkNewItems(items []newItemArg) (int, error) {
	targets := 0
	refs := map[string]bool{}
	for i := range items {
		it := &items[i]
		if strings.TrimSpace(it.Project) == "" {
			return 0, fmt.Errorf("items[%d] has no project", i)
		}
		if strings.TrimSpace(it.Title) == "" {
			return 0, fmt.Errorf("items[%d] has no title", i)
		}
		if label, ok := labelOf(it.Parent); ok && !refs[label] {
			return 0, fmt.Errorf("items[%d]: parent %s names no earlier item's ref", i, it.Parent)
		}
		for j, rel := range it.Relations {
			if !isRelationType(strings.ToLower(strings.TrimSpace(rel.Type))) {
				return 0, fmt.Errorf("items[%d].relations[%d]: type %q is not one of %s", i, j, rel.Type, relationTypeList)
			}
			if strings.TrimSpace(rel.Target) == "" {
				return 0, fmt.Errorf("items[%d].relations[%d] has no target", i, j)
			}
			if label, ok := labelOf(rel.Target); ok && !refs[label] {
				return 0, fmt.Errorf("items[%d].relations[%d]: target %s names no earlier item's ref", i, j, rel.Target)
			}
		}
		if ref := strings.TrimPrefix(strings.TrimSpace(it.Ref), "$"); ref != "" {
			if refs[ref] {
				return 0, fmt.Errorf("items[%d]: ref %q is used twice", i, ref)
			}
			refs[ref] = true
		}
		targets += 1 + len(it.Relations)
	}
	return targets, nil
}

func handleCreateItems(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		Items []newItemArg `json:"items"`
	}
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	targets, err := checkNewItems(args.Items)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if err := checkTargets(targets, "items and relations"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var rep report
	run := &createRun{c: c, labeled: map[string]createdItem{}, parents: map[string]*WorkItem{}}
	for i, it := range args.Items {
		what := fmt.Sprintf("items[%d] %q", i, it.Title)
		if label, ok := labelOf(it.Parent); ok {
			if _, made := run.labeled[label]; !made {
				rep.skip(what, "its parent $"+label+" was not created")
				continue
			}
		}
		made, err := run.create(it)
		if err != nil {
			rep.fail(what, err)
			continue
		}
		if ref := strings.TrimPrefix(strings.TrimSpace(it.Ref), "$"); ref != "" {
			run.labeled[ref] = made
		}
		ref := showItem(c, made.loc)
		done := []string{fmt.Sprintf("created %q", made.item.Title)}
		if made.item.URL != "" {
			done[0] += " " + made.item.URL
		}
		var failures []string
		for _, rel := range it.Relations {
			line, err := run.relate(made, rel)
			if err != nil {
				failures = append(failures, err.Error())
				continue
			}
			done = append(done, line)
		}
		if len(failures) > 0 {
			rep.fail(ref, fmt.Errorf("after %s: %s", strings.Join(done, ", "), strings.Join(failures, "; ")))
			continue
		}
		rep.ok("%s: %s", ref, strings.Join(done, ", "))
	}
	return rep.result(), nil
}

// createdItem is an item this call created.
type createdItem struct {
	loc  itemLoc
	item *WorkItem
}

// createRun is the state one create_items call shares between its items.
type createRun struct {
	c       *Client
	labeled map[string]createdItem // ref → the item created for it
	parents map[string]*WorkItem   // parent reference → the item, read once
}

// create makes one item, resolving its names to IDs.
func (r *createRun) create(it newItemArg) (createdItem, error) {
	p, err := resolveProject(r.c, it.Project)
	if err != nil {
		return createdItem{}, err
	}
	nc := r.c.in(p.Namespace)
	body := CreateItemParams{
		Type:        strings.TrimSpace(it.Type),
		Title:       it.Title,
		Description: it.Description,
		Priority:    strings.TrimSpace(it.Priority),
		Status:      strings.TrimSpace(it.Status),
		Labels:      it.Labels,
		DueDate:     it.DueDate,
	}
	if body.Type == "" {
		body.Type = "task"
	}
	if a := strings.TrimSpace(it.Assignee); a != "" && !isNone(a) && !strings.EqualFold(a, "unassigned") {
		id, err := resolveUser(r.c, a)
		if err != nil {
			return createdItem{}, err
		}
		body.AssigneeID = &id
	}
	if strings.TrimSpace(it.Milestone) != "" {
		m, err := resolveMilestone(nc, p.Key, it.Milestone)
		if err != nil {
			return createdItem{}, err
		}
		body.MilestoneID = &m.ID
	}
	if strings.TrimSpace(it.Queue) != "" {
		q, err := resolveQueue(nc, p.Key, it.Queue)
		if err != nil {
			return createdItem{}, err
		}
		body.QueueID = &q.ID
	}
	for _, name := range it.Repositories {
		repo, err := resolveProjectRepository(nc, p.Key, name)
		if err != nil {
			return createdItem{}, err
		}
		body.RepositoryIDs = append(body.RepositoryIDs, repo.ID)
	}
	if strings.TrimSpace(it.Parent) != "" {
		parent, err := r.parent(it.Parent)
		if err != nil {
			return createdItem{}, err
		}
		body.ParentID = &parent.ID
		// As the sub-items route does, a sub-item takes its parent's priority
		// unless it names one.
		if body.Priority == "" {
			body.Priority = parent.Priority
		}
	}
	// The child's own project route with parent_id creates a sub-item in any
	// project of the parent's namespace; the sub-items route cannot set the
	// status, milestone, queue, labels, due date or repositories.
	item, err := nc.CreateItem(p.Key, body)
	if err != nil {
		return createdItem{}, err
	}
	return createdItem{loc: itemLoc{projectLoc: p, Number: item.ItemNumber}, item: item}, nil
}

// parent returns the item a parent reference names: an item this call
// created ($label), or an existing item, read once per call.
func (r *createRun) parent(ref string) (*WorkItem, error) {
	if label, ok := labelOf(ref); ok {
		return r.labeled[label].item, nil
	}
	if item, ok := r.parents[ref]; ok {
		return item, nil
	}
	loc, err := resolveItem(r.c, ref)
	if err != nil {
		return nil, fmt.Errorf("parent: %w", err)
	}
	item, err := r.c.in(loc.Namespace).GetWorkItem(loc.Key, loc.Number)
	if err != nil {
		return nil, fmt.Errorf("reading parent %s: %w", ref, err)
	}
	r.parents[ref] = item
	return item, nil
}

// relate creates one relation from a created item and returns what it did.
func (r *createRun) relate(from createdItem, rel newRelationArg) (string, error) {
	kind := strings.ToLower(strings.TrimSpace(rel.Type))
	var target itemLoc
	if label, ok := labelOf(rel.Target); ok {
		made, ok := r.labeled[label]
		if !ok {
			return "", fmt.Errorf("%s %s: $%s was not created", kind, rel.Target, label)
		}
		if made.loc.Namespace != from.loc.Namespace {
			return "", fmt.Errorf("%s %s: a relation joins items of one namespace", kind, rel.Target)
		}
		target = made.loc
	} else {
		var err error
		if target, err = relationTarget(r.c, from.loc.Namespace, rel.Target); err != nil {
			return "", fmt.Errorf("%s %s: %w", kind, rel.Target, err)
		}
	}
	nc := r.c.in(from.loc.Namespace)
	if _, err := nc.CreateRelation(from.loc.Key, from.loc.Number, target.ID(), kind); err != nil {
		return "", fmt.Errorf("%s %s: %w", kind, showItem(r.c, target), err)
	}
	return kind + " " + showItem(r.c, target), nil
}

// CreateItemParams is the body of a work item create, with every field
// create_items sets. CreateWorkItemParams predates it and sends fewer.
type CreateItemParams struct {
	Type          string   `json:"type"`
	Title         string   `json:"title"`
	Description   *string  `json:"description,omitempty"`
	Priority      string   `json:"priority,omitempty"`
	Status        string   `json:"status,omitempty"`
	AssigneeID    *string  `json:"assignee_id,omitempty"`
	Labels        []string `json:"labels,omitempty"`
	ParentID      *string  `json:"parent_id,omitempty"`
	QueueID       *string  `json:"queue_id,omitempty"`
	MilestoneID   *string  `json:"milestone_id,omitempty"`
	DueDate       *string  `json:"due_date,omitempty"`
	RepositoryIDs []string `json:"repository_ids,omitempty"`
}

// CreateItem creates a work item in the project.
func (c *Client) CreateItem(projectKey string, params CreateItemParams) (*WorkItem, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items", url.PathEscape(projectKey))
	data, err := c.doRequest("POST", path, params)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var item WorkItem
	if err := json.Unmarshal(resp.Data, &item); err != nil {
		return nil, fmt.Errorf("decode work item: %w", err)
	}
	return &item, nil
}
