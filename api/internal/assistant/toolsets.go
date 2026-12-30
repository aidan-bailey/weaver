package assistant

import (
	"encoding/json"
	"slices"
	"strings"
)

// ToolKind is what a Weaver MCP tool does, as mcp/toolset.json records it.
type ToolKind string

// The kinds a runner set holds. A `local` tool belongs to no runner set.
const (
	ToolRead   ToolKind = "read"
	ToolWrite  ToolKind = "write"
	ToolDelete ToolKind = "delete"
)

// Tool is one Weaver MCP tool of a set, by its short name.
type Tool struct {
	Name string
	Kind ToolKind
}

// ToolSet is one set of Weaver MCP tools the assistant's runner starts a
// server with (WEAVER_TOOLSET), with what runs without asking the user. The
// runner's server registers that set alone, so the tools a chat must never
// have, which handle credentials or the runner's own files, do not exist for
// it. The tests of toolsets_test.go hold every entry to mcp/toolset.json.
type ToolSet struct {
	Name  string
	Tools []Tool
	// ExtraNoAsk lists write tools of the set that also run without asking.
	// Each entry needs its reason in a comment beside it.
	ExtraNoAsk []string
}

// NoAsk returns the tools that run without approval: the set's read tools in
// table order, then ExtraNoAsk. Every other tool of the set asks the user first.
func (s ToolSet) NoAsk() []string {
	var out []string
	for _, t := range s.Tools {
		if t.Kind == ToolRead {
			out = append(out, t.Name)
		}
	}
	return append(out, s.ExtraNoAsk...)
}

// AlwaysAsk returns the tools that ask every time, even after "approve for
// this chat": the delete tools, whose effects cannot be put back.
func (s ToolSet) AlwaysAsk() []string {
	var out []string
	for _, t := range s.Tools {
		if t.Kind == ToolDelete {
			out = append(out, t.Name)
		}
	}
	return out
}

// AlwaysAsksFor reports whether one call asks even after "approve for this
// chat": a tool of AlwaysAsk(), or a save_workflow call whose drops_actions_on
// is not empty, because that call deletes transition actions and its approval
// card is where the user sees which ones. The key matches in any case, and
// every key that matches counts, as encoding/json binds a key in any case and
// keeps only the last of several.
func (s ToolSet) AlwaysAsksFor(tool string, input json.RawMessage) bool {
	if slices.Contains(s.AlwaysAsk(), tool) {
		return true
	}
	if tool != "save_workflow" {
		return false
	}
	var call map[string]json.RawMessage
	if json.Unmarshal(input, &call) != nil {
		return false
	}
	for k, v := range call {
		var drops []json.RawMessage
		if strings.EqualFold(k, "drops_actions_on") && json.Unmarshal(v, &drops) == nil && len(drops) > 0 {
			return true
		}
	}
	return false
}

// Asks reports whether the set has a tool outside NoAsk(): for every set
// today, a write or delete tool.
func (s ToolSet) Asks() bool {
	noAsk := s.NoAsk()
	for _, t := range s.Tools {
		if !slices.Contains(noAsk, t.Name) {
			return true
		}
	}
	return false
}

// Has reports whether the set registers the tool.
func (s ToolSet) Has(tool string) bool {
	return slices.ContainsFunc(s.Tools, func(t Tool) bool { return t.Name == tool })
}

// The runner's tool sets.
const (
	ToolSetAssistant = "assistant"
	ToolSetReader    = "reader"
	ToolSetAuthor    = "author"
)

// ToolShowScreen is the tool an agent shows a screen with, beside its chat.
const ToolShowScreen = "show_screen"

// readTools are the read tools every runner set holds, in the order
// --allowedTools lists them.
var readTools = []Tool{
	{"get_items", ToolRead}, {"find_items", ToolRead}, {"get_projects", ToolRead},
	{"read_code", ToolRead}, {"search_code", ToolRead}, {"get_symbols", ToolRead},
	{"find_symbols", ToolRead}, {"find_references", ToolRead}, {"search_graph", ToolRead},
	{"find_graph_paths", ToolRead}, {"get_graph", ToolRead}, {"find_memories", ToolRead},
	{"get_workflows", ToolRead}, {"find_users", ToolRead}, {"find_ci_runs", ToolRead},
}

// ToolSets are the sets of mcp/toolset.json the runner can start: the
// assistant's, the read-only reader, and author, for agents that write
// documents (the Designer, the Planner): the reader's tools, comments,
// attachments moved inline, and show_screen.
var ToolSets = []ToolSet{
	{
		Name: ToolSetAssistant,
		Tools: slices.Concat(readTools, []Tool{
			{"create_items", ToolWrite}, {"update_items", ToolWrite}, {"add_comments", ToolWrite},
			{"relate_items", ToolWrite}, {"split_item", ToolWrite}, {"log_time", ToolWrite},
			{"update_project", ToolWrite}, {"save_transition_actions", ToolWrite}, {"save_labels", ToolWrite},
			{"save_workflow", ToolWrite},
			{"delete", ToolDelete},
		}),
	},
	{
		Name:  ToolSetReader,
		Tools: slices.Clone(readTools),
	},
	{
		Name: ToolSetAuthor,
		Tools: slices.Concat(readTools, []Tool{
			{"read_attachments", ToolRead},
			{"add_comments", ToolWrite}, {"add_attachments", ToolWrite},
			{ToolShowScreen, ToolWrite},
		}),
		// show_screen stores a screen on the chat and changes no Weaver data.
		ExtraNoAsk: []string{ToolShowScreen},
	},
}

// ToolSetByName returns a copy of the named set.
func ToolSetByName(name string) (ToolSet, bool) {
	for _, s := range ToolSets {
		if s.Name == name {
			s.Tools = slices.Clone(s.Tools)
			s.ExtraNoAsk = slices.Clone(s.ExtraNoAsk)
			return s, true
		}
	}
	return ToolSet{}, false
}

// ToolSetNames returns the names of ToolSets, in its order.
func ToolSetNames() []string {
	out := make([]string, len(ToolSets))
	for i, s := range ToolSets {
		out[i] = s.Name
	}
	return out
}
