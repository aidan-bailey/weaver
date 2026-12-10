package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// relate_items: add and remove relations between work items, many at a time.

func relateItemsTool(string) mcp.Tool {
	return rawTool("relate_items",
		"Add or remove relations between work items: blocks, blocked_by, relates_to, duplicates, caused_by. Both items must be in one namespace. Removals run first, then additions, in order; a failure does not stop the rest and nothing is rolled back. A parent and its sub-items are update_items' parent field, not a relation.",
		`{"type":"object","properties":{
"add":{"type":"array","items":`+relationSchema+`},
"remove":{"type":"array","items":`+relationSchema+`,"description":"Matched by from, type and to, in that direction"}}}`)
}

const relationSchema = `{"type":"object","required":["from","type","to"],"properties":{
"from":{"type":"string","description":"Item reference (KEY-N or namespace/KEY-N)"},
"type":{"type":"string","enum":["blocks","blocked_by","relates_to","duplicates","caused_by"]},
"to":{"type":"string","description":"Item reference"}}}`

// isRelationType reports whether t is a relation type the API accepts.
func isRelationType(t string) bool {
	switch t {
	case "blocks", "blocked_by", "relates_to", "duplicates", "caused_by":
		return true
	}
	return false
}

const relationTypeList = "blocks, blocked_by, relates_to, duplicates, caused_by"

type relationArg struct {
	From string `json:"from"`
	Type string `json:"type"`
	To   string `json:"to"`
}

// relationTarget resolves a relation's target. The API looks the target up in
// the source item's namespace, so a bare reference resolves there and one
// qualified with another namespace fails.
func relationTarget(c *Client, ns, ref string) (itemLoc, error) {
	tns, rest := splitNamespace(ref)
	switch {
	case tns == "":
		ref = ns + "/" + rest
	case tns != ns:
		return itemLoc{}, fmt.Errorf("%s is in namespace %s and the source in %s; a relation joins items of one namespace", ref, tns, ns)
	}
	return resolveItem(c, ref)
}

func handleRelateItems(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		Add    []relationArg `json:"add"`
		Remove []relationArg `json:"remove"`
	}
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	for _, l := range []struct {
		name string
		rels []relationArg
	}{{"remove", args.Remove}, {"add", args.Add}} {
		list := l.name
		for i := range l.rels {
			r := &l.rels[i]
			r.Type = strings.ToLower(strings.TrimSpace(r.Type))
			if strings.TrimSpace(r.From) == "" || strings.TrimSpace(r.To) == "" {
				return mcp.NewToolResultError(fmt.Sprintf("%s[%d] needs from and to", list, i)), nil
			}
			if !isRelationType(r.Type) {
				return mcp.NewToolResultError(fmt.Sprintf("%s[%d]: type %q is not one of %s", list, i, r.Type, relationTypeList)), nil
			}
		}
	}
	if err := checkTargets(len(args.Add)+len(args.Remove), "relations across add and remove"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var rep report
	run := &relateRun{c: c, lists: map[string][]Relation{}}
	for _, r := range args.Remove {
		what := fmt.Sprintf("remove %s %s %s", r.From, r.Type, r.To)
		if line, err := run.remove(r); err != nil {
			rep.fail(what, err)
		} else {
			rep.ok("%s", line)
		}
	}
	for _, r := range args.Add {
		what := fmt.Sprintf("add %s %s %s", r.From, r.Type, r.To)
		if line, err := run.add(r); err != nil {
			rep.fail(what, err)
		} else {
			rep.ok("%s", line)
		}
	}
	return rep.result(), nil
}

// relateRun is the state one relate_items call shares between its elements.
type relateRun struct {
	c     *Client
	lists map[string][]Relation // namespace/KEY-N → the item's relations, listed once
}

func (r *relateRun) ends(rel relationArg) (from, to itemLoc, err error) {
	if from, err = resolveItem(r.c, rel.From); err != nil {
		return from, to, err
	}
	to, err = relationTarget(r.c, from.Namespace, rel.To)
	return from, to, err
}

func (r *relateRun) add(rel relationArg) (string, error) {
	from, to, err := r.ends(rel)
	if err != nil {
		return "", err
	}
	if _, err := r.c.in(from.Namespace).CreateRelation(from.Key, from.Number, to.ID(), rel.Type); err != nil {
		return "", err
	}
	return fmt.Sprintf("added %s %s %s", showItem(r.c, from), rel.Type, showItem(r.c, to)), nil
}

func (r *relateRun) remove(rel relationArg) (string, error) {
	from, to, err := r.ends(rel)
	if err != nil {
		return "", err
	}
	nc := r.c.in(from.Namespace)
	key := from.Namespace + "/" + from.ID()
	list, ok := r.lists[key]
	if !ok {
		if list, err = nc.ListRelations(from.Key, from.Number); err != nil {
			return "", fmt.Errorf("listing relations of %s: %w", from.ID(), err)
		}
		r.lists[key] = list
	}
	i, err := matchRelation(list, from.ID(), to.ID(), rel.Type)
	if err != nil {
		return "", err
	}
	if err := nc.DeleteRelation(from.Key, from.Number, list[i].ID); err != nil {
		return "", err
	}
	r.lists[key] = append(list[:i:i], list[i+1:]...)
	return fmt.Sprintf("removed %s %s %s", showItem(r.c, from), rel.Type, showItem(r.c, to)), nil
}

// matchRelation finds the relation from → to of the type, in that direction
// only and ignoring case. A near miss names the relations that do exist
// between the two items rather than guessing.
func matchRelation(list []Relation, from, to, kind string) (int, error) {
	var between []string
	for i, rel := range list {
		forward := strings.EqualFold(rel.SourceDisplayID, from) && strings.EqualFold(rel.TargetDisplayID, to)
		reverse := strings.EqualFold(rel.SourceDisplayID, to) && strings.EqualFold(rel.TargetDisplayID, from)
		if forward && strings.EqualFold(rel.RelationType, kind) {
			return i, nil
		}
		if forward || reverse {
			between = append(between, rel.SourceDisplayID+" "+rel.RelationType+" "+rel.TargetDisplayID)
		}
	}
	if len(between) == 0 {
		return 0, fmt.Errorf("no relation between %s and %s", from, to)
	}
	return 0, fmt.Errorf("no %s relation from %s to %s; between them: %s", kind, from, to, strings.Join(between, ", "))
}
