package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// delete: the one tool that destroys content. One kind per call, so an
// approval card reads plainly.

func deleteTool(string) mcp.Tool {
	return rawTool("delete",
		"Delete permanently (cannot be undone): one kind per call, many targets. Deleting a project deletes all its work items. Targets by kind: item {item}; comment, attachment, time_entry {item, id}; milestone {project, milestone}; queue {project, queue}; project {project}; transition_action {workflow, transition, id}; workflow {workflow}; label {label} with namespace, project or repository unless global (it comes off every item). To keep a transition action, set enabled: false in save_transition_actions. A failure does not stop the rest; nothing is rolled back.",
		`{"type":"object","required":["kind","targets"],"properties":{
"kind":{"type":"string","enum":["item","comment","attachment","time_entry","milestone","queue","project","transition_action","workflow","label"]},
"targets":{"type":"array","items":{"type":"object","properties":{
"item":{"type":"string","description":"KEY-N or namespace/KEY-N"},
"id":{"type":"string","description":"Object ID"},
"project":{"type":"string","description":"KEY or namespace/KEY"},
"milestone":{"type":"string","description":"Name or ID"},
"queue":{"type":"string","description":"Name or ID"},
"workflow":{"type":"string","description":"Name or ID"},
"transition":{"type":"string","description":"ID, or 'from_status -> to_status'"},
"label":{"type":"string","description":"Name or ID"},
"namespace":{"type":"string","description":"Slug"},
"repository":{"type":"string","description":"Name or ID"}}}}}}`)
}

const deleteKindList = "item, comment, attachment, time_entry, milestone, queue, project, transition_action, workflow, label"

// deleteFields returns the fields a target of kind has, in order.
func deleteFields(kind string) ([]string, bool) {
	switch kind {
	case "item":
		return []string{"item"}, true
	case "comment", "attachment", "time_entry":
		return []string{"item", "id"}, true
	case "milestone":
		return []string{"project", "milestone"}, true
	case "queue":
		return []string{"project", "queue"}, true
	case "project":
		return []string{"project"}, true
	case "transition_action":
		return []string{"workflow", "transition", "id"}, true
	case "workflow":
		return []string{"workflow"}, true
	case "label":
		return []string{"label"}, true
	}
	return nil, false
}

func handleDelete(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		Kind    string           `json:"kind"`
		Targets []map[string]any `json:"targets"`
	}
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	fields, ok := deleteFields(args.Kind)
	if !ok {
		return mcp.NewToolResultError(fmt.Sprintf("kind %q is not one of %s", args.Kind, deleteKindList)), nil
	}
	if err := checkTargets(len(args.Targets), "targets"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	targets := make([]map[string]string, len(args.Targets))
	for i, raw := range args.Targets {
		t, err := deleteTarget(args.Kind, fields, raw)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("targets[%d]: %v", i, err)), nil
		}
		targets[i] = t
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var rep report
	for _, t := range targets {
		line, err := deleteOne(c, args.Kind, t)
		if err != nil {
			rep.fail(describeDeleteTarget(args.Kind, t), err)
			continue
		}
		rep.ok("%s", line)
	}
	if rep.done > 0 {
		resetLookups() // cached names may list what is gone
	}
	return rep.result(), nil
}

// deleteTarget checks one target against its kind's fields: each present as
// a non-empty string, and nothing else. A label target may also name its
// scope with one of labelScopeKeys.
func deleteTarget(kind string, fields []string, raw map[string]any) (map[string]string, error) {
	shape := fmt.Sprintf("a %s target is {%s}", kind, strings.Join(fields, ", "))
	var optional []string
	if kind == "label" {
		shape += ", with namespace, project or repository unless global"
		optional = labelScopeKeys
	}
	t := make(map[string]string, len(fields)+1)
	for _, f := range fields {
		v, ok := raw[f].(string)
		if !ok || strings.TrimSpace(v) == "" {
			return nil, fmt.Errorf("%s; %s is missing, empty or not a string", shape, f)
		}
		t[f] = strings.TrimSpace(v)
	}
	for _, f := range optional {
		if _, ok := raw[f]; !ok {
			continue
		}
		v, ok := raw[f].(string)
		if !ok || strings.TrimSpace(v) == "" {
			return nil, fmt.Errorf("%s; %s is empty or not a string", shape, f)
		}
		t[f] = strings.TrimSpace(v)
	}
	for k := range raw {
		if _, ok := t[k]; !ok {
			return nil, fmt.Errorf("%s; it does not take %s", shape, k)
		}
	}
	if kind == "label" {
		if _, _, err := pickLabelScope(t); err != nil {
			return nil, fmt.Errorf("%s; %v", shape, err)
		}
	}
	return t, nil
}

// describeDeleteTarget names a target in a failure line.
func describeDeleteTarget(kind string, t map[string]string) string {
	switch kind {
	case "item":
		return t["item"]
	case "comment", "attachment", "time_entry":
		return fmt.Sprintf("%s %s on %s", strings.ReplaceAll(kind, "_", " "), t["id"], t["item"])
	case "milestone", "queue":
		return fmt.Sprintf("%s %s in %s", kind, t[kind], t["project"])
	case "project":
		return "project " + t["project"]
	case "workflow":
		return "workflow " + t["workflow"]
	case "label":
		key, ref, _ := pickLabelScope(t)
		return describeLabel(key, ref, t["label"])
	}
	return fmt.Sprintf("action %s on %s, %s", t["id"], t["workflow"], t["transition"])
}

// deleteOne resolves and deletes one target and says what it deleted.
func deleteOne(c *Client, kind string, t map[string]string) (string, error) {
	switch kind {
	case "item", "comment", "attachment", "time_entry":
		loc, err := resolveItem(c, t["item"])
		if err != nil {
			return "", err
		}
		nc, ref := c.in(loc.Namespace), showItem(c, loc)
		switch kind {
		case "item":
			return "deleted item " + ref, nc.DeleteWorkItem(loc.Key, loc.Number)
		case "comment":
			return fmt.Sprintf("deleted comment %s on %s", t["id"], ref), nc.DeleteComment(loc.Key, loc.Number, t["id"])
		case "attachment":
			return fmt.Sprintf("deleted attachment %s from %s", t["id"], ref), nc.DeleteAttachment(loc.Key, loc.Number, t["id"])
		default:
			return fmt.Sprintf("deleted time entry %s from %s", t["id"], ref), nc.DeleteTimeEntry(loc.Key, loc.Number, t["id"])
		}

	case "milestone", "queue", "project":
		p, err := resolveProject(c, t["project"])
		if err != nil {
			return "", err
		}
		nc, ref := c.in(p.Namespace), showProject(c, p)
		switch kind {
		case "project":
			return fmt.Sprintf("deleted project %s with all its work items", ref), nc.DeleteProject(p.Key)
		case "milestone":
			m, err := resolveMilestone(nc, p.Key, t["milestone"])
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("deleted milestone %s (id %s) from %s", m.Label, m.ID, ref), nc.DeleteMilestone(p.Key, m.ID)
		default:
			q, err := resolveQueue(nc, p.Key, t["queue"])
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("deleted queue %s (id %s) from %s", q.Label, q.ID, ref), nc.DeleteQueue(p.Key, q.ID)
		}
	}

	if kind == "workflow" {
		w, err := resolveWorkflowByRef(c, t["workflow"])
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("deleted workflow %s (id %s)", w.Label, w.ID), needsSystemAdmin(c.DeleteWorkflow(w.ID))
	}
	if kind == "label" {
		return deleteLabel(c, t)
	}

	tr, err := resolveTransitionByRef(c, t["workflow"], t["transition"])
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("deleted action %s from %s", t["id"], tr.Label), needsSystemAdmin(c.DeleteTransitionAction(tr.WorkflowID, tr.TransitionID, t["id"]))
}

// deleteLabel deletes a label its scope owns and says how many items lost it.
func deleteLabel(c *Client, t map[string]string) (string, error) {
	key, ref, err := pickLabelScope(t)
	if err != nil {
		return "", err
	}
	s, err := resolveLabelScope(c, key, ref)
	if err != nil {
		return "", err
	}
	l, err := resolveOwnLabel(c, s, t["label"])
	if err != nil {
		return "", err
	}
	if err := c.DeleteLabel(l.ID); err != nil {
		return "", labelPermission(s, err)
	}
	s.forgetLabels()
	items := "items"
	if l.ItemCount == 1 {
		items = "item"
	}
	return fmt.Sprintf("deleted %s label %s (id %s), removed from %d %s", s.Name, l.Name, l.ID, l.ItemCount, items), nil
}
