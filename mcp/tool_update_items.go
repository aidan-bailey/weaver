package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// update_items: any change to existing work items, many at a time.

func updateItemsTool(string) mcp.Tool {
	return rawTool("update_items",
		"Change work items. Each update applies its fields to every item it lists.",
		`{"type":"object","required":["updates"],"properties":{"updates":{"type":"array","items":{"type":"object","required":["items"],"properties":{
"items":{"type":"array","items":{"type":"string"},"description":"KEY-N or namespace/KEY-N"},
"title":{"type":"string"},
"type":{"type":"string","description":"task, ticket, bug, feedback or epic"},
"status":{"type":"string","description":"Status name (get_projects lists them)"},
"priority":{"type":"string","description":"critical, high, medium or low"},
"complexity":{"type":"string","description":"low, medium, high, xhigh or 'none'"},
"description":{"type":"string","description":"Markdown; an empty string clears it"},
"assignee":{"type":"string","description":"Email, exact name, 'me' or 'none'"},
"labels":{"type":"array","items":{"type":"string"},"description":"Replaces every label"},
"add_labels":{"type":"array","items":{"type":"string"}},
"remove_labels":{"type":"array","items":{"type":"string"}},
"due_date":{"type":"string","description":"YYYY-MM-DD, or 'none'"},
"milestone":{"type":"string","description":"Name, or 'none'"},
"queue":{"type":"string","description":"Name, or 'none'"},
"estimate_minutes":{"type":"integer","description":"0 clears it"},
"parent":{"type":"string","description":"Parent item reference, or 'none'"},
"add_repositories":{"type":"array","items":{"type":"string"},"description":"Repository names, assigned to the project"},
"remove_repositories":{"type":"array","items":{"type":"string"}},
"sub_item_order":{"type":"array","items":{"type":"string"},"description":"Every sub-item, in the new order"},
"inbox":{"type":"string","enum":["add","remove"]},
"inbox_position":{"type":"integer","description":"0-based position"}}}}}}`)
}

type itemUpdate struct {
	Items              []string  `json:"items"`
	Title              *string   `json:"title"`
	Type               *string   `json:"type"`
	Status             *string   `json:"status"`
	Priority           *string   `json:"priority"`
	Complexity         *string   `json:"complexity"`
	Description        *string   `json:"description"`
	Assignee           *string   `json:"assignee"`
	Labels             *[]string `json:"labels"`
	AddLabels          []string  `json:"add_labels"`
	RemoveLabels       []string  `json:"remove_labels"`
	DueDate            *string   `json:"due_date"`
	Milestone          *string   `json:"milestone"`
	Queue              *string   `json:"queue"`
	EstimateMinutes    *int      `json:"estimate_minutes"`
	Parent             *string   `json:"parent"`
	AddRepositories    []string  `json:"add_repositories"`
	RemoveRepositories []string  `json:"remove_repositories"`
	SubItemOrder       []string  `json:"sub_item_order"`
	Inbox              *string   `json:"inbox"`
	InboxPosition      *int      `json:"inbox_position"`
}

// empty reports whether the update names no change.
func (u itemUpdate) empty() bool {
	return u.Title == nil && u.Type == nil && u.Status == nil && u.Priority == nil && u.Complexity == nil && u.Description == nil &&
		u.Assignee == nil && u.Labels == nil && len(u.AddLabels) == 0 && len(u.RemoveLabels) == 0 &&
		u.DueDate == nil && u.Milestone == nil && u.Queue == nil && u.EstimateMinutes == nil && u.Parent == nil &&
		len(u.AddRepositories) == 0 && len(u.RemoveRepositories) == 0 && len(u.SubItemOrder) == 0 &&
		u.Inbox == nil && u.InboxPosition == nil
}

func handleUpdateItems(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		Updates []itemUpdate `json:"updates"`
	}
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	targets := 0
	for i, u := range args.Updates {
		if len(u.Items) == 0 {
			return mcp.NewToolResultError(fmt.Sprintf("updates[%d] lists no items", i)), nil
		}
		if u.empty() {
			return mcp.NewToolResultError(fmt.Sprintf("updates[%d] changes nothing: give at least one field", i)), nil
		}
		if u.Labels != nil && (len(u.AddLabels) > 0 || len(u.RemoveLabels) > 0) {
			return mcp.NewToolResultError(fmt.Sprintf("updates[%d]: give labels, or add_labels and remove_labels, not both", i)), nil
		}
		if u.Inbox != nil && *u.Inbox != "add" && *u.Inbox != "remove" {
			return mcp.NewToolResultError(fmt.Sprintf("updates[%d]: inbox must be add or remove", i)), nil
		}
		targets += len(u.Items)
	}
	if err := checkTargets(targets, "items across all updates"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var rep report
	run := &updateRun{c: c, parents: map[string]string{}}
	for _, u := range args.Updates {
		for _, ref := range u.Items {
			done, err := run.apply(ref, u)
			switch {
			case err != nil && len(done) > 0:
				rep.fail(ref, fmt.Errorf("after %s: %w", strings.Join(done, ", "), err))
			case err != nil:
				rep.fail(ref, err)
			default:
				rep.ok("%s: %s", ref, strings.Join(done, ", "))
			}
			for _, w := range run.warnings {
				rep.note("%s", w)
			}
			run.warnings = nil
		}
	}
	return rep.result(), nil
}

// updateRun is the state one update_items call shares between its items.
type updateRun struct {
	c        *Client
	parents  map[string]string // parent reference → its item UUID
	inbox    []InboxItem       // the caller's inbox, read once when needed
	inboxOK  bool
	warnings []string
}

// apply makes one update to one item and returns what it changed. On an
// error the changes made before it stay.
func (r *updateRun) apply(ref string, u itemUpdate) (done []string, err error) {
	loc, err := resolveItem(r.c, ref)
	if err != nil {
		return nil, err
	}
	nc := r.c.in(loc.Namespace)
	patch, changed, err := r.patchBody(nc, loc, u)
	if err != nil {
		return nil, err
	}
	var itemID string
	if len(patch) > 0 {
		item, err := nc.UpdateWorkItem(loc.Key, loc.Number, patch)
		if err != nil {
			return nil, err
		}
		itemID = item.ID
		done = append(done, changed...)
		for _, w := range item.Warnings {
			r.warnings = append(r.warnings, formatItemWarning(w))
		}
	}

	// One request adds and removes labels atomically; the API resolves names
	// (case-insensitively, a repository's label as <repository>/<label>).
	if len(u.AddLabels) > 0 || len(u.RemoveLabels) > 0 {
		item, err := nc.ChangeItemLabels(loc.Key, loc.Number, u.AddLabels, u.RemoveLabels)
		if err != nil {
			return done, err
		}
		itemID = item.ID
		if len(u.AddLabels) > 0 {
			done = append(done, "added labels "+strings.Join(u.AddLabels, ", "))
		}
		if len(u.RemoveLabels) > 0 {
			done = append(done, "removed labels "+strings.Join(u.RemoveLabels, ", "))
		}
	}

	for _, name := range u.AddRepositories {
		repo, err := resolveProjectRepository(nc, loc.Key, name)
		if err != nil {
			return done, err
		}
		if _, err := nc.LinkItemRepo(loc.Key, loc.Number, repo.ID); err != nil {
			return done, fmt.Errorf("linking repository %s: %w", repo.Label, err)
		}
		done = append(done, "linked "+repo.Label)
	}
	for _, name := range u.RemoveRepositories {
		repo, err := resolveProjectRepository(nc, loc.Key, name)
		if err != nil {
			return done, err
		}
		if err := nc.UnlinkItemRepo(loc.Key, loc.Number, repo.ID); err != nil {
			return done, fmt.Errorf("unlinking repository %s: %w", repo.Label, err)
		}
		done = append(done, "unlinked "+repo.Label)
	}

	if len(u.SubItemOrder) > 0 {
		if err := r.reorderSubItems(nc, loc, u.SubItemOrder); err != nil {
			return done, err
		}
		done = append(done, fmt.Sprintf("ordered %d sub-items", len(u.SubItemOrder)))
	}

	if u.Inbox != nil || u.InboxPosition != nil {
		what, err := r.applyInbox(nc, loc, itemID, u)
		if err != nil {
			return done, err
		}
		done = append(done, what...)
	}
	return done, nil
}

// patchBody builds the item PATCH for an update and the list of what it
// changes, resolving names to IDs.
func (r *updateRun) patchBody(nc *Client, loc itemLoc, u itemUpdate) (map[string]any, []string, error) {
	patch := map[string]any{}
	var changed []string
	set := func(field string, value any, label string) {
		patch[field] = value
		changed = append(changed, label)
	}
	if u.Title != nil {
		if strings.TrimSpace(*u.Title) == "" {
			return nil, nil, fmt.Errorf("title cannot be empty")
		}
		set("title", *u.Title, "title")
	}
	if u.Type != nil {
		set("type", *u.Type, "type → "+*u.Type)
	}
	if u.Status != nil {
		set("status", *u.Status, "status → "+*u.Status)
	}
	// Priority and complexity are trimmed, as create_items trims them.
	if u.Priority != nil {
		priority := strings.TrimSpace(*u.Priority)
		set("priority", priority, "priority → "+priority)
	}
	if u.Complexity != nil {
		if complexity := strings.TrimSpace(*u.Complexity); isNone(complexity) {
			set("complexity", nil, "complexity cleared")
		} else {
			set("complexity", complexity, "complexity → "+complexity)
		}
	}
	if u.Description != nil {
		set("description", *u.Description, "description")
	}
	if u.Assignee != nil {
		if isNone(*u.Assignee) {
			set("assignee_id", nil, "unassigned")
		} else {
			id, err := resolveUser(r.c, *u.Assignee)
			if err != nil {
				return nil, nil, err
			}
			set("assignee_id", id, "assignee → "+*u.Assignee)
		}
	}
	if u.Labels != nil {
		set("labels", *u.Labels, "labels")
	}
	if u.DueDate != nil {
		if isNone(*u.DueDate) {
			set("due_date", nil, "due date cleared")
		} else {
			set("due_date", *u.DueDate, "due "+*u.DueDate)
		}
	}
	if u.Milestone != nil {
		if isNone(*u.Milestone) {
			set("milestone_id", nil, "milestone cleared")
		} else {
			m, err := resolveMilestone(nc, loc.Key, *u.Milestone)
			if err != nil {
				return nil, nil, err
			}
			set("milestone_id", m.ID, "milestone → "+m.Label)
		}
	}
	if u.Queue != nil {
		if isNone(*u.Queue) {
			set("queue_id", nil, "queue cleared")
		} else {
			q, err := resolveQueue(nc, loc.Key, *u.Queue)
			if err != nil {
				return nil, nil, err
			}
			set("queue_id", q.ID, "queue → "+q.Label)
		}
	}
	if u.EstimateMinutes != nil {
		switch {
		case *u.EstimateMinutes < 0:
			return nil, nil, fmt.Errorf("estimate_minutes must be 0 or more")
		case *u.EstimateMinutes == 0:
			set("estimated_seconds", nil, "estimate cleared")
		default:
			set("estimated_seconds", *u.EstimateMinutes*60, fmt.Sprintf("estimate → %s", formatMinutes(*u.EstimateMinutes*60)))
		}
	}
	if u.Parent != nil {
		if isNone(*u.Parent) {
			set("parent_id", nil, "parent removed")
		} else {
			id, err := r.parentID(*u.Parent)
			if err != nil {
				return nil, nil, err
			}
			set("parent_id", id, "parent → "+*u.Parent)
		}
	}
	return patch, changed, nil
}

func isNone(s string) bool { return strings.EqualFold(strings.TrimSpace(s), "none") }

// parentID returns the UUID of the item a parent reference names, reading
// each parent once per call.
func (r *updateRun) parentID(ref string) (string, error) {
	if id, ok := r.parents[ref]; ok {
		return id, nil
	}
	loc, err := resolveItem(r.c, ref)
	if err != nil {
		return "", fmt.Errorf("parent: %w", err)
	}
	item, err := r.c.in(loc.Namespace).GetWorkItem(loc.Key, loc.Number)
	if err != nil {
		return "", fmt.Errorf("reading parent %s: %w", ref, err)
	}
	r.parents[ref] = item.ID
	return item.ID, nil
}

// reorderSubItems puts the item's sub-items in the given order. The API takes
// item UUIDs, so the current sub-items are read to map the references.
func (r *updateRun) reorderSubItems(nc *Client, loc itemLoc, order []string) error {
	subs, err := nc.ListSubItems(loc.Key, loc.Number)
	if err != nil {
		return fmt.Errorf("reading sub-items: %w", err)
	}
	ids := make([]string, len(order))
	for i, ref := range order {
		child, err := resolveItem(r.c, ref)
		if err != nil {
			return fmt.Errorf("sub_item_order: %w", err)
		}
		for _, s := range subs.Items {
			if strings.EqualFold(s.DisplayID, child.ID()) {
				ids[i] = s.ID
			}
		}
		if ids[i] == "" {
			return fmt.Errorf("sub_item_order: %s is not a sub-item of %s", ref, loc.ID())
		}
	}
	if err := nc.ReorderSubItems(loc.Key, loc.Number, ids); err != nil {
		return fmt.Errorf("ordering sub-items: %w", err)
	}
	return nil
}

// applyInbox adds the item to the caller's inbox, removes it or moves it.
// itemID is the item's UUID when a PATCH already returned it.
func (r *updateRun) applyInbox(nc *Client, loc itemLoc, itemID string, u itemUpdate) ([]string, error) {
	var done []string
	// The inbox is keyed by the item's UUID, not its display ID.
	if itemID == "" {
		item, err := nc.GetWorkItem(loc.Key, loc.Number)
		if err != nil {
			return nil, fmt.Errorf("reading the item for the inbox: %w", err)
		}
		itemID = item.ID
	}
	if u.Inbox != nil && *u.Inbox == "add" {
		if err := r.c.AddToInbox(itemID); err != nil {
			return nil, fmt.Errorf("adding to inbox: %w", err)
		}
		r.inboxOK = false // the inbox changed; reread it before using entries
		done = append(done, "added to inbox")
	}
	if (u.Inbox != nil && *u.Inbox == "remove") || u.InboxPosition != nil {
		entry, err := r.inboxEntry(loc, itemID)
		if err != nil {
			return done, err
		}
		if u.Inbox != nil && *u.Inbox == "remove" {
			if err := r.c.RemoveFromInbox(entry.ID); err != nil {
				return done, fmt.Errorf("removing from inbox: %w", err)
			}
			r.inboxOK = false
			return append(done, "removed from inbox"), nil
		}
		if *u.InboxPosition < 0 {
			return done, fmt.Errorf("inbox_position must be 0 or more")
		}
		if err := r.c.ReorderInboxItem(entry.ID, *u.InboxPosition); err != nil {
			return done, fmt.Errorf("moving in inbox: %w", err)
		}
		r.inboxOK = false
		done = append(done, fmt.Sprintf("inbox position %d", *u.InboxPosition))
	}
	return done, nil
}

// inboxEntry finds the item's entry in the caller's inbox.
func (r *updateRun) inboxEntry(loc itemLoc, itemID string) (InboxItem, error) {
	if !r.inboxOK {
		list, err := r.c.ListInbox(ListInboxParams{IncludeCompleted: true, Limit: 100})
		if err != nil {
			return InboxItem{}, fmt.Errorf("reading inbox: %w", err)
		}
		r.inbox, r.inboxOK = list.Items, true
	}
	for _, e := range r.inbox {
		if e.WorkItemID == itemID {
			return e, nil
		}
	}
	return InboxItem{}, fmt.Errorf("%s is not in your inbox", loc.ID())
}

// formatItemWarning renders advice the API returned with a successful update.
func formatItemWarning(w WorkItemWarning) string {
	if w.Code != "blocked_item_started" {
		return "Warning: " + w.Code
	}
	text := "Warning: this item has open blockers: " + strings.Join(w.Blockers, ", ")
	if w.HiddenBlockers > 0 {
		text += fmt.Sprintf(" (+%d you can't see)", w.HiddenBlockers)
	}
	return text
}
