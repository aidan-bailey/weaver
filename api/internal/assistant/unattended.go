package assistant

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// The reasons DecideUnattended refuses a call. They are also the suffixes of
// the panel's i18n keys under assistant.autoApproval.reasons.
const (
	// RunRefusedFields: the call names fields a run may not set. Params: tool, fields.
	RunRefusedFields = "fields"
	// RunRefusedUnknownField: the call names a field the rule has not classified. Params: tool, field.
	RunRefusedUnknownField = "unknown_field"
	// RunRefusedCommentEdit: the call edits existing comments. No params.
	RunRefusedCommentEdit = "comment_edit"
	// RunRefusedTool: a run never uses this tool. Params: tool.
	RunRefusedTool = "tool"
	// RunRefusedInput: the call has no input to check: the runner sends none
	// for an empty, oversized or invalid one. Params: tool.
	RunRefusedInput = "input"
	// RunRefusedMalformed: the input is not the shape the rule checks (the top
	// not an object, a list missing or not an array, an element not an object,
	// an item not a string). Params: tool.
	RunRefusedMalformed = "malformed"
	// RunRefusedReadOnly: the run's agent may only read. Params: tool.
	RunRefusedReadOnly = "read_only"
	// RunRefusedOtherItem: the run's rule lets it write to its own item only. Params: tool, item
	// (the run's item, as KEY-N).
	RunRefusedOtherItem = "other_item"
)

// UnattendedDecision is the verdict on one tool call of an unattended run.
type UnattendedDecision struct {
	Allow bool
	// Reason is one of the RunRefused* constants; empty when Allow.
	Reason string
	// Params fill the reason's translated text; nil when Allow.
	Params map[string]string
}

// unattendedKind says how DecideUnattended treats a tool.
type unattendedKind int

const (
	// unattendedRefused: a run never uses the tool.
	unattendedRefused unattendedKind = iota
	// unattendedAllowed: allowed whatever the input.
	unattendedAllowed
	// unattendedInspected: allowed when the input passes a field check.
	unattendedInspected
)

// unattendedTools classifies every write or delete tool of every runner set
// (ToolSets, held equal to mcp/toolset.json). A tool missing from it is
// refused, and a test fails until the new tool has a row here.
var unattendedTools = map[string]unattendedKind{
	"update_items":            unattendedInspected,
	"create_items":            unattendedInspected,
	"add_comments":            unattendedInspected,
	"split_item":              unattendedAllowed,
	"relate_items":            unattendedAllowed,
	"add_attachments":         unattendedAllowed, // adds a file; sets no status, assignee or due date
	"show_screen":             unattendedAllowed, // no-ask, so a run never asks; stores a screen, changes no Weaver data
	"log_time":                unattendedRefused,
	"update_project":          unattendedRefused,
	"save_transition_actions": unattendedRefused,
	"save_labels":             unattendedRefused,
	"save_workflow":           unattendedRefused,
	"delete":                  unattendedRefused,
}

// unattendedForbiddenFields change who owns an item, when it is due or how far
// it has got: a person's call, not a run's.
var unattendedForbiddenFields = []string{"status", "assignee", "due_date"}

var updateItemsFields = []string{
	"items", "title", "type", "priority", "complexity", "description", "labels", "add_labels",
	"remove_labels", "milestone", "queue", "estimate_minutes", "parent",
	"add_repositories", "remove_repositories", "sub_item_order", "inbox", "inbox_position",
}

var createItemsFields = []string{
	"project", "title", "type", "priority", "complexity", "description", "labels", "milestone",
	"queue", "parent", "repositories", "relations", "ref",
}

// DecideUnattended decides one tool call of an unattended run judged by rule,
// one of the Unattended* names. item is the item the run was queued for; only
// UnattendedOwnItem reads it. tool is the short tool name; input is the
// call's JSON input, nil when the runner left it out. UnattendedReadOnly
// refuses every call it is asked about, and a rule that is none of
// UnattendedStandard, UnattendedReadOnly and UnattendedOwnItem (off, empty,
// unknown) refuses every call too.
func DecideUnattended(rule string, item RunItem, tool string, input json.RawMessage) UnattendedDecision {
	switch rule {
	case UnattendedStandard:
		return decideStandard(tool, input)
	case UnattendedOwnItem:
		return decideOwnItem(item, tool, input)
	case UnattendedReadOnly:
		return refuseUnattended(RunRefusedReadOnly, "tool", tool)
	default:
		return refuseUnattended(RunRefusedTool, "tool", tool)
	}
}

// decideStandard is the UnattendedStandard rule. It works on field allowlists,
// so a field added to a tool later is refused until it is classified.
func decideStandard(tool string, input json.RawMessage) UnattendedDecision {
	switch unattendedTools[tool] {
	case unattendedAllowed:
		return UnattendedDecision{Allow: true}
	case unattendedInspected:
	default:
		return refuseUnattended(RunRefusedTool, "tool", tool)
	}

	if len(input) == 0 {
		return refuseUnattended(RunRefusedInput, "tool", tool)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(input, &top); err != nil || top == nil {
		return refuseUnattended(RunRefusedMalformed, "tool", tool)
	}

	switch tool {
	case "update_items":
		return decideElements(tool, top, "updates", updateItemsFields)
	case "create_items":
		return decideElements(tool, top, "items", createItemsFields)
	default: // add_comments
		return decideComments(tool, top)
	}
}

// decideElements checks every element of top[key], an array of objects, and
// reports the forbidden fields of all of them together, else the first
// unknown field. Any other top-level key is refused first: the tools' JSON
// decoding matches a key case-insensitively, so an "Updates" beside "updates"
// could carry what the check never read.
func decideElements(tool string, top map[string]json.RawMessage, key string, allowed []string) UnattendedDecision {
	for _, field := range sortedKeys(top) {
		if field != key {
			return refuseUnattended(RunRefusedUnknownField, "tool", tool, "field", field)
		}
	}
	var elements []map[string]json.RawMessage
	if err := json.Unmarshal(top[key], &elements); err != nil {
		return refuseUnattended(RunRefusedMalformed, "tool", tool)
	}
	forbidden := map[string]bool{}
	firstUnknown := ""
	for _, element := range elements {
		if element == nil {
			return refuseUnattended(RunRefusedMalformed, "tool", tool)
		}
		for _, field := range sortedKeys(element) {
			switch {
			case slices.Contains(unattendedForbiddenFields, field):
				forbidden[field] = true
			case !slices.Contains(allowed, field) && firstUnknown == "":
				firstUnknown = field
			}
		}
	}
	if len(forbidden) > 0 {
		fields := make([]string, 0, len(forbidden))
		for f := range forbidden {
			fields = append(fields, f)
		}
		sort.Strings(fields)
		return refuseUnattended(RunRefusedFields, "tool", tool, "fields", strings.Join(fields, ", "))
	}
	if firstUnknown != "" {
		return refuseUnattended(RunRefusedUnknownField, "tool", tool, "field", firstUnknown)
	}
	return UnattendedDecision{Allow: true}
}

// decideComments allows add_comments unless it carries edits of existing comments.
func decideComments(tool string, top map[string]json.RawMessage) UnattendedDecision {
	if raw, ok := top["edits"]; ok {
		var edits []json.RawMessage
		if err := json.Unmarshal(raw, &edits); err != nil {
			return refuseUnattended(RunRefusedMalformed, "tool", tool)
		}
		if len(edits) > 0 {
			return refuseUnattended(RunRefusedCommentEdit)
		}
	}
	for _, field := range sortedKeys(top) {
		if field != "comments" && field != "edits" {
			return refuseUnattended(RunRefusedUnknownField, "tool", tool, "field", field)
		}
	}
	return UnattendedDecision{Allow: true}
}

// ownItemElementFields are the fields of one element of add_comments'
// comments and of add_attachments' attachments that UnattendedOwnItem
// allows. mcp/ is a separate Go module, so a field added there is refused as
// unknown until it is listed here.
var ownItemElementFields = map[string][]string{
	"add_comments":    {"item", "body", "internal"},
	"add_attachments": {"item", "filename", "content", "content_base64", "content_type", "comment"},
}

// decideOwnItem is the UnattendedOwnItem rule: comments (not edits) and
// attachments on the run's own item, and show_screen. It works on field
// allowlists like decideStandard, and requires every element to name the run's
// own item. A run that does not know its item (the zero RunItem) may not
// write comments or attachments at all.
func decideOwnItem(item RunItem, tool string, input json.RawMessage) UnattendedDecision {
	switch tool {
	case ToolShowScreen:
		return UnattendedDecision{Allow: true}
	case "add_comments", "add_attachments":
		if !item.Known() {
			return refuseUnattended(RunRefusedTool, "tool", tool)
		}
	default:
		return refuseUnattended(RunRefusedTool, "tool", tool)
	}

	if len(input) == 0 {
		return refuseUnattended(RunRefusedInput, "tool", tool)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(input, &top); err != nil || top == nil {
		return refuseUnattended(RunRefusedMalformed, "tool", tool)
	}
	listKey := "comments"
	if tool == "add_attachments" {
		listKey = "attachments"
	}
	for _, field := range sortedKeys(top) {
		if field != listKey && !(tool == "add_comments" && field == "edits") {
			return refuseUnattended(RunRefusedUnknownField, "tool", tool, "field", field)
		}
	}
	if raw, ok := top["edits"]; ok {
		var edits []json.RawMessage
		if err := json.Unmarshal(raw, &edits); err != nil {
			return refuseUnattended(RunRefusedMalformed, "tool", tool)
		}
		if len(edits) > 0 {
			return refuseUnattended(RunRefusedCommentEdit)
		}
	}

	raw, ok := top[listKey]
	if !ok {
		if tool == "add_comments" {
			return UnattendedDecision{Allow: true}
		}
		return refuseUnattended(RunRefusedMalformed, "tool", tool)
	}
	var elements []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &elements); err != nil {
		return refuseUnattended(RunRefusedMalformed, "tool", tool)
	}
	for _, element := range elements {
		if element == nil {
			return refuseUnattended(RunRefusedMalformed, "tool", tool)
		}
		for _, field := range sortedKeys(element) {
			if !slices.Contains(ownItemElementFields[tool], field) {
				return refuseUnattended(RunRefusedUnknownField, "tool", tool, "field", field)
			}
		}
	}
	for _, element := range elements {
		raw, ok := element["item"]
		if !ok {
			return refuseUnattended(RunRefusedOtherItem, "tool", tool, "item", item.DisplayID())
		}
		var ref string
		if err := json.Unmarshal(raw, &ref); err != nil {
			return refuseUnattended(RunRefusedMalformed, "tool", tool)
		}
		if !item.Matches(ref) {
			return refuseUnattended(RunRefusedOtherItem, "tool", tool, "item", item.DisplayID())
		}
	}
	return UnattendedDecision{Allow: true}
}

// refuseUnattended builds a refusal; kv are alternating param names and values.
func refuseUnattended(reason string, kv ...string) UnattendedDecision {
	var params map[string]string
	if len(kv) > 0 {
		params = make(map[string]string, len(kv)/2)
		for i := 0; i+1 < len(kv); i += 2 {
			params[kv[i]] = kv[i+1]
		}
	}
	return UnattendedDecision{Reason: reason, Params: params}
}

// Message is the English text the model reads when the call is refused, and ""
// when it is allowed.
func (d UnattendedDecision) Message() string {
	if d.Allow {
		return ""
	}
	const handOff = " Leave this change to a person and say so in your hand-off."
	switch d.Reason {
	case RunRefusedFields:
		return fmt.Sprintf("An unattended run may not set %s with %s; a person decides those.%s",
			d.Params["fields"], d.Params["tool"], handOff)
	case RunRefusedUnknownField:
		return fmt.Sprintf("An unattended run may not use the field %q of %s: it is not one the rule allows.%s",
			d.Params["field"], d.Params["tool"], handOff)
	case RunRefusedCommentEdit:
		return "An unattended run may add comments but not edit existing ones." + handOff
	case RunRefusedTool:
		return fmt.Sprintf("An unattended run may not use %s.%s", d.Params["tool"], handOff)
	case RunRefusedReadOnly:
		return fmt.Sprintf("This run's agent may only read, so it may not use %s.%s", d.Params["tool"], handOff)
	case RunRefusedOtherItem:
		return fmt.Sprintf("This run may only write to its own item, %s, so it may not use %s on another item.%s",
			d.Params["item"], d.Params["tool"], handOff)
	case RunRefusedInput:
		return fmt.Sprintf("The input of %s is missing or too large to check, so an unattended run may not make this call.%s",
			d.Params["tool"], handOff)
	case RunRefusedMalformed:
		return fmt.Sprintf("The input of %s is not in a form an unattended run can check, so it may not make this call.%s",
			d.Params["tool"], handOff)
	}
	return "An unattended run may not make this call." + handOff
}

func sortedKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
