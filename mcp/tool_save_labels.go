package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// save_labels: create and edit labels at the global, namespace, project and
// repository scopes. Deleting one is delete's label kind.

func saveLabelsTool(string) mcp.Tool {
	return rawTool("save_labels",
		`Create or edit labels. An entry without label creates one (name and color #rrggbb required); with label (its name or ID) it edits that label, changing only the fields given ("" clears description). Scope: at most one of namespace, project, repository; none is global (system admins only). Runs in order; a failure does not stop the rest and nothing is rolled back.`,
		`{"type":"object","required":["labels"],"properties":{"labels":{"type":"array","items":{"type":"object","properties":{
"label":{"type":"string","description":"Label to edit: name or ID"},
"name":{"type":"string"},"color":{"type":"string"},"description":{"type":"string"},
"namespace":{"type":"string","description":"Slug"},
"project":{"type":"string","description":"KEY or namespace/KEY"},
"repository":{"type":"string","description":"Name or ID"}}}}}}`)
}

// labelEntry is one element of save_labels' list. The text fields are
// pointers so an edit tells a field it clears ("") from one it leaves alone.
type labelEntry struct {
	Label       *string `json:"label"`
	Name        *string `json:"name"`
	Color       *string `json:"color"`
	Description *string `json:"description"`
	Namespace   *string `json:"namespace"`
	Project     *string `json:"project"`
	Repository  *string `json:"repository"`
}

// checkedLabel is an entry that passed the shape check.
type checkedLabel struct {
	key, ref string // the scope field, "" for global
	edit     string // the label to edit; "" creates one
	name     string // the new label's name, or what describes the entry
	patch    map[string]string
}

func handleSaveLabels(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		Labels []map[string]any `json:"labels"`
	}
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	if err := checkTargets(len(args.Labels), "labels"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	entries := make([]checkedLabel, len(args.Labels))
	for i, raw := range args.Labels {
		e, err := labelEntryOf(raw)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("labels[%d]: %v", i, err)), nil
		}
		ce, err := checkLabelEntry(e)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("labels[%d]: %v", i, err)), nil
		}
		entries[i] = ce
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var rep report
	for _, e := range entries {
		line, err := saveLabel(c, e)
		if err != nil {
			rep.fail(describeLabel(e.key, e.ref, e.name), err)
			continue
		}
		rep.ok("%s", line)
	}
	if rep.done > 0 {
		resetLookups() // cached label lists may be stale
	}
	return rep.result(), nil
}

// labelEntryOf reads one entry, refusing a field save_labels does not take and
// a value that is not a string: a mistyped or null scope field would
// otherwise leave the entry with no scope, which makes a global label.
func labelEntryOf(raw map[string]any) (labelEntry, error) {
	var e labelEntry
	fields := map[string]**string{
		"label": &e.Label, "name": &e.Name, "color": &e.Color, "description": &e.Description,
		"namespace": &e.Namespace, "project": &e.Project, "repository": &e.Repository,
	}
	for k, v := range raw {
		dst, ok := fields[k]
		if !ok {
			return labelEntry{}, fmt.Errorf("unknown field %s; an entry takes label, name, color, description and at most one of %s", k, strings.Join(labelScopeKeys, ", "))
		}
		str, ok := v.(string)
		if !ok {
			return labelEntry{}, fmt.Errorf("%s is not a string", k)
		}
		*dst = &str
	}
	return e, nil
}

// checkLabelEntry checks an entry's shape before any request: one scope at
// most, a name and colour for a new label, something to change for an edit.
func checkLabelEntry(e labelEntry) (checkedLabel, error) {
	scope := map[string]string{}
	for k, v := range map[string]*string{"namespace": e.Namespace, "project": e.Project, "repository": e.Repository} {
		if v != nil {
			scope[k] = strings.TrimSpace(*v)
		}
	}
	key, ref, err := pickLabelScope(scope)
	if err != nil {
		return checkedLabel{}, err
	}
	if key != "" && ref == "" {
		return checkedLabel{}, fmt.Errorf("%s is empty", key)
	}
	ce := checkedLabel{key: key, ref: ref, patch: map[string]string{}}
	if e.Label == nil {
		if e.Name == nil || strings.TrimSpace(*e.Name) == "" || e.Color == nil || strings.TrimSpace(*e.Color) == "" {
			return checkedLabel{}, fmt.Errorf("a new label needs name and color")
		}
		ce.name = strings.TrimSpace(*e.Name)
		ce.patch["name"], ce.patch["color"] = ce.name, strings.TrimSpace(*e.Color)
		if e.Description != nil {
			ce.patch["description"] = *e.Description
		}
		return ce, nil
	}
	ce.edit = strings.TrimSpace(*e.Label)
	if ce.edit == "" {
		return checkedLabel{}, fmt.Errorf("label is empty; give the name or ID of the label to edit, or leave it out to create one")
	}
	ce.name = ce.edit
	// A name and a colour are trimmed as a new label's are, and an empty one
	// is refused here: the API would refuse it only after the label resolved.
	// An empty description clears it.
	for _, f := range []struct {
		key string
		v   *string
	}{{"name", e.Name}, {"color", e.Color}} {
		if f.v == nil {
			continue
		}
		v := strings.TrimSpace(*f.v)
		if v == "" {
			return checkedLabel{}, fmt.Errorf("%s is empty; leave it out to keep the label's", f.key)
		}
		ce.patch[f.key] = v
	}
	if e.Description != nil {
		ce.patch["description"] = *e.Description
	}
	if len(ce.patch) == 0 {
		return checkedLabel{}, fmt.Errorf("nothing to change; give name, color or description")
	}
	return ce, nil
}

// saveLabel creates or edits one label and says what it did.
func saveLabel(c *Client, e checkedLabel) (string, error) {
	s, err := resolveLabelScope(c, e.key, e.ref)
	if err != nil {
		return "", err
	}
	if e.edit == "" {
		l, err := c.CreateLabel(s.Path, e.patch["name"], e.patch["color"], e.patch["description"])
		if err != nil {
			return "", labelScopeError(s, err)
		}
		s.forgetLabels()
		return fmt.Sprintf("created %s label %s (id %s)", s.Name, l.Name, l.ID), nil
	}
	cur, err := resolveOwnLabel(c, s, e.edit)
	if err != nil {
		return "", err
	}
	l, err := c.UpdateLabel(cur.ID, e.patch)
	if err != nil {
		return "", labelPermission(s, err)
	}
	s.forgetLabels()
	// Each change as old → new, so the model can tell the user what changed.
	var changes []string
	if _, ok := e.patch["name"]; ok {
		changes = append(changes, fmt.Sprintf("name %s → %s", cur.Name, l.Name))
	}
	if _, ok := e.patch["color"]; ok {
		changes = append(changes, fmt.Sprintf("color %s → %s", cur.Color, l.Color))
	}
	if _, ok := e.patch["description"]; ok {
		switch {
		case l.Description == "":
			changes = append(changes, "description cleared")
		case cur.Description == "":
			changes = append(changes, "description → "+oneLine(l.Description))
		default:
			changes = append(changes, fmt.Sprintf("description %s → %s", oneLine(cur.Description), oneLine(l.Description)))
		}
	}
	return fmt.Sprintf("updated %s label %s (id %s): %s", s.Name, cur.Name, cur.ID, strings.Join(changes, ", ")), nil
}
