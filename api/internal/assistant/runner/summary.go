package runner

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	summaryValueRunes = 60
	summaryTotalRunes = 200
)

// identKeys name the thing a call acts on; the first one present leads the
// summary without a label.
var identKeys = []string{"item", "project", "workflow", "repository", "title", "user", "milestone", "queue", "id"}

// targetList is one list argument of a tool whose elements are the things the
// call acts on. With inner set, each element holds its own list of targets
// under that key (update_items: each update names its items).
type targetList struct {
	key, one, many, inner string
}

// toolTargets are the target lists of the Weaver MCP tools that take them.
// A tool not listed here acts on one thing.
var toolTargets = map[string][]targetList{
	"get_items":               {{key: "items", one: "item", many: "items"}},
	"get_projects":            {{key: "projects", one: "project", many: "projects"}},
	"get_workflows":           {{key: "workflows", one: "workflow", many: "workflows"}},
	"read_code":               {{key: "paths", one: "path", many: "paths"}},
	"search_code":             {{key: "queries", one: "query", many: "queries"}},
	"get_symbols":             {{key: "paths", one: "path", many: "paths"}},
	"find_symbols":            {{key: "names", one: "name", many: "names"}},
	"find_references":         {{key: "symbols", one: "symbol", many: "symbols"}},
	"search_graph":            {{key: "questions", one: "question", many: "questions"}},
	"find_graph_paths":        {{key: "paths", one: "path", many: "paths"}},
	"get_graph":               {{key: "repositories", one: "repository", many: "repositories"}},
	"create_items":            {{key: "items", one: "item", many: "items"}},
	"update_items":            {{key: "updates", one: "item", many: "items", inner: "items"}},
	"add_comments":            {{key: "comments", one: "comment", many: "comments"}, {key: "edits", one: "edit", many: "edits"}},
	"add_attachments":         {{key: "attachments", one: "attachment", many: "attachments"}},
	"read_attachments":        {{key: "attachments", one: "attachment", many: "attachments"}},
	"relate_items":            {{key: "add", one: "relation to add", many: "relations to add"}, {key: "remove", one: "relation to remove", many: "relations to remove"}},
	"log_time":                {{key: "entries", one: "entry", many: "entries"}, {key: "edits", one: "edit", many: "edits"}},
	"update_project":          {{key: "members", one: "member", many: "members"}, {key: "milestones", one: "milestone", many: "milestones"}, {key: "queues", one: "queue", many: "queues"}},
	"save_transition_actions": {{key: "actions", one: "action", many: "actions"}},
	"save_labels":             {{key: "labels", one: "label", many: "labels"}},
	"save_workflow":           {{key: "statuses", one: "status", many: "statuses"}, {key: "transitions", one: "transition", many: "transitions"}},
	"delete":                  {{key: "targets", one: "target", many: "targets"}},
}

func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

func valueString(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return string(raw)
}

// targets returns the elements of one target list: for a list with inner, the
// targets of every element together.
func (l targetList) targets(fields map[string]json.RawMessage) []json.RawMessage {
	var elems []json.RawMessage
	if json.Unmarshal(fields[l.key], &elems) != nil {
		return nil
	}
	if l.inner == "" {
		return elems
	}
	var out []json.RawMessage
	for _, e := range elems {
		var obj map[string]json.RawMessage
		var in []json.RawMessage
		if json.Unmarshal(e, &obj) == nil && json.Unmarshal(obj[l.inner], &in) == nil {
			out = append(out, in...)
		}
	}
	return out
}

// TargetCount returns how many things a tool call acts on: the elements of
// its target lists together, or 0 for a tool without one or an input that
// does not parse.
func TargetCount(tool string, input json.RawMessage) int {
	var fields map[string]json.RawMessage
	if json.Unmarshal(input, &fields) != nil {
		return 0
	}
	n := 0
	for _, l := range toolTargets[tool] {
		n += len(l.targets(fields))
	}
	return n
}

// Summarize renders a tool call as one line for the panel. A call on one
// thing names it and what it sets ("update_items TF-141: status → Done"); a
// call on several gives their number and the fields set
// ("update_items: 177 items, parent").
func Summarize(tool string, input json.RawMessage) string {
	var fields map[string]json.RawMessage
	if len(input) == 0 || json.Unmarshal(input, &fields) != nil || len(fields) == 0 {
		return tool
	}
	// A screen's summary is its title exactly as the API stores it (the page
	// matches a line to its screen by that title); its html is a page, not a line.
	// Only a title past the API's cap is cut: the tool and the API refuse it,
	// so its line matches no screen either way.
	if tool == "show_screen" {
		if title, ok := fields["title"]; ok {
			return cutRunes(model.NormalizeScreenTitle(valueString(title)), model.AssistantScreenTitleMaxRunes)
		}
		return tool
	}
	head := tool
	// delete's kind says what a target is, so it reads best beside the tool.
	if kind, ok := fields["kind"]; ok && tool == "delete" {
		head += " " + cutRunes(valueString(kind), summaryValueRunes)
		delete(fields, "kind")
	}
	lists := toolTargets[tool]
	count := 0
	for _, l := range lists {
		count += len(l.targets(fields))
	}
	var parts []string
	switch {
	case count == 1:
		flattenOne(fields, lists)
	case count > 1:
		parts = countParts(fields, lists)
	}
	for _, k := range identKeys {
		if v, ok := fields[k]; ok {
			head += " " + cutRunes(valueString(v), summaryValueRunes)
			delete(fields, k)
			break
		}
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if count > 1 {
			parts = append(parts, k)
		} else {
			parts = append(parts, k+" → "+cutRunes(valueString(fields[k]), summaryValueRunes))
		}
	}
	out := head
	if len(parts) > 0 {
		out += ": " + strings.Join(parts, ", ")
	}
	if utf8.RuneCountInString(out) > summaryTotalRunes {
		out = string([]rune(out)[:summaryTotalRunes-1]) + "…"
	}
	return out
}

// flattenOne replaces the target lists of a call on one thing with that
// thing's own fields, so the summary reads like a call that took no list.
func flattenOne(fields map[string]json.RawMessage, lists []targetList) {
	for _, l := range lists {
		var elems []json.RawMessage
		if json.Unmarshal(fields[l.key], &elems) != nil {
			continue
		}
		delete(fields, l.key)
		for _, e := range elems {
			var obj map[string]json.RawMessage
			if json.Unmarshal(e, &obj) != nil {
				fields[l.one] = e // a bare reference
				continue
			}
			for k, v := range obj {
				if k != l.inner {
					fields[k] = v
					continue
				}
				var in []json.RawMessage
				if json.Unmarshal(v, &in) == nil && len(in) == 1 {
					fields[l.one] = in[0]
				}
			}
		}
	}
}

// countParts replaces the target lists of a call on several things with
// their sizes, and returns those ("177 items") followed by the names of the
// fields their elements set.
func countParts(fields map[string]json.RawMessage, lists []targetList) []string {
	var parts []string
	set := map[string]bool{}
	for _, l := range lists {
		n := len(l.targets(fields))
		var elems []json.RawMessage
		_ = json.Unmarshal(fields[l.key], &elems)
		delete(fields, l.key)
		if n == 0 {
			continue
		}
		noun := l.many
		if n == 1 {
			noun = l.one
		}
		parts = append(parts, fmt.Sprintf("%d %s", n, noun))
		for _, e := range elems {
			var obj map[string]json.RawMessage
			if json.Unmarshal(e, &obj) != nil {
				continue
			}
			for k := range obj {
				if k != l.inner {
					set[k] = true
				}
			}
		}
	}
	// What names a target is no news; the fields a batch sets are.
	for _, k := range append([]string{"comment_id", "entry_id", "from", "to", "ref", "label", "namespace"}, identKeys...) {
		delete(set, k)
	}
	names := make([]string, 0, len(set))
	for k := range set {
		names = append(names, k)
	}
	sort.Strings(names)
	return append(parts, names...)
}
