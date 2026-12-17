package service

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

// The prompts Weaver gives a model name MCP tools in plain text, and mcp/ is
// its own Go module, so nothing compiles across the two. These tests read
// mcp/toolset.json, the checked-in list of tools and the sets that register
// them, and hold every prompt to the set of the server it goes to: the
// assistant's to "assistant", a loom agent session's to "agent".

const toolsetPath = "../../../mcp/toolset.json"

// toolSetSwitchMigration rewrites the seeded /agentic-workflow skill, which
// the assistant reads, to the new tools.
const toolSetSwitchMigration = "../database/migrations/000086_mcp_tool_set_switch.up.sql"

// oldToolNames are the 76 tools the 21 of toolset.json replaced (ADEVT-479).
// Six names (login, logout, log_time, update_project, upload_attachment,
// download_attachment) are in both lists; only the others count as old.
var oldToolNames = strings.Fields(`
	add_comment add_member add_to_inbox clear_completed_inbox create_milestone create_project
	create_queue create_relation create_sub_item create_transition_action create_work_item
	delete_attachment delete_comment delete_milestone delete_project delete_queue delete_relation
	delete_time_entry delete_transition_action delete_work_item download_attachment get_milestone
	get_project get_queue get_workflow get_work_item inbox_count link_repository link_sub_item
	list_attachments list_comments list_events list_inbox list_members list_milestones
	list_namespaces list_project_repositories list_projects list_queues list_relations
	list_repository_branches list_repository_files list_statuses list_sub_items list_time_entries
	list_transition_actions list_workflows list_work_items login logout log_time read_memory
	read_repository_file remove_from_inbox remove_member reorder_inbox reorder_sub_items
	reorder_transition_actions search_memories search_repository_code search_users semantic_search
	set_namespace split_work_item unlink_repository unlink_sub_item update_comment
	update_member_role update_milestone update_project update_queue update_time_entry
	update_transition_action update_work_item upload_attachment whoami`)

type toolSets struct {
	names []string                   // every tool in toolset.json
	sets  map[string]map[string]bool // set name -> tool names
}

func loadToolSets(t *testing.T) toolSets {
	t.Helper()
	raw, err := os.ReadFile(toolsetPath)
	if err != nil {
		t.Fatalf("reading %s: %v", toolsetPath, err)
	}
	var f struct {
		Tools []struct {
			Name string   `json:"name"`
			Sets []string `json:"sets"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("parsing %s: %v", toolsetPath, err)
	}
	ts := toolSets{sets: map[string]map[string]bool{}}
	for _, tool := range f.Tools {
		ts.names = append(ts.names, tool.Name)
		for _, s := range tool.Sets {
			if ts.sets[s] == nil {
				ts.sets[s] = map[string]bool{}
			}
			ts.sets[s][tool.Name] = true
		}
	}
	if len(ts.sets["assistant"]) == 0 || len(ts.sets["agent"]) == 0 {
		t.Fatalf("%s has no assistant or agent set: %+v", toolsetPath, ts.sets)
	}
	return ts
}

// onlyOld is oldToolNames without the names the new set kept.
func (ts toolSets) onlyOld() []string {
	var out []string
	for _, n := range oldToolNames {
		if !slices.Contains(ts.names, n) {
			out = append(out, n)
		}
	}
	return out
}

// namedTools returns the names that appear in text as whole words: not inside
// a longer identifier (so "delete" does not match "delete_comment").
func namedTools(text string, names []string) []string {
	var found []string
	for _, n := range names {
		if regexp.MustCompile(`(^|[^A-Za-z0-9_])` + regexp.QuoteMeta(n) + `([^A-Za-z0-9_]|$)`).MatchString(text) {
			found = append(found, n)
		}
	}
	return found
}

// namedToolsStrict is namedTools for the guard that a text names some tool: a
// name without an underscore (delete, login, logout) is an English word too,
// so it counts only written as `name`.
func namedToolsStrict(text string, names []string) []string {
	var found []string
	for _, n := range names {
		if strings.Contains(n, "_") {
			found = append(found, namedTools(text, []string{n})...)
		} else if strings.Contains(text, "`"+n+"`") {
			found = append(found, n)
		}
	}
	return found
}

// goStrings returns the string literals of a Go source file, unquoted: the
// text a Go file can give a model, without its identifiers and comments.
func goStrings(t *testing.T, path string) string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	var b strings.Builder
	ast.Inspect(file, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			s, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatalf("%s: unquoting %s: %v", path, lit.Value, err)
			}
			b.WriteString(s + "\n")
		}
		return true
	})
	return b.String()
}

// skillBody returns the body a migration writes between $new$ quotes.
func skillBody(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	parts := strings.Split(string(raw), "$new$")
	if len(parts) < 3 {
		t.Fatalf("%s has no $new$ body", path)
	}
	return parts[1]
}

type promptText struct {
	name  string
	text  string
	named bool // the text must name at least one tool, so a broken scan can't pass
}

func checkPromptTools(t *testing.T, ts toolSets, set string, texts []promptText) {
	t.Helper()
	known := append(slices.Clone(ts.names), oldToolNames...)
	for _, p := range texts {
		found := namedTools(p.text, known)
		if p.named && len(namedToolsStrict(p.text, known)) == 0 {
			t.Errorf("%s names no tool; the scan or the text is wrong", p.name)
		}
		for _, n := range found {
			if !ts.sets[set][n] {
				t.Errorf("%s names %s, which the %q tool set does not register", p.name, n, set)
			}
		}
		if old := namedTools(p.text, ts.onlyOld()); len(old) > 0 {
			t.Errorf("%s names old tools %v", p.name, old)
		}
	}
}

// screensGated matches the parts of the frame only an agent whose set has
// show_screen gets. They name that tool, which the assistant set lacks, so the
// raw-template check leaves them out; the frame test below renders them for
// the set that has it. It stops at the first {{end}}, so it assumes a gated
// part nests no {{if}} or other block of its own.
var screensGated = regexp.MustCompile(`(?s)\{\{if \.Screens\}\}.*?\{\{end\}\}`)

func TestPromptTools_AssistantTextsNameAssistantTools(t *testing.T) {
	ts := loadToolSets(t)
	checkPromptTools(t, ts, "assistant", []promptText{
		// Outside its screens parts the frame names a tool only in prose ("the
		// delete tool"), which the named guard does not count; the texts below
		// keep the scan honest.
		{name: "assistant_prompt.tmpl without its screens parts", text: screensGated.ReplaceAllString(assistantPromptSource, "")},
		{name: "assistant_tags_render.go", text: goStrings(t, "assistant_tags_render.go"), named: true},
		{name: "assistant_preamble.go", text: goStrings(t, "assistant_preamble.go")},
		{name: "the /agentic-workflow skill of " + toolSetSwitchMigration, text: skillBody(t, toolSetSwitchMigration), named: true},
	})
}

func TestPromptTools_AgentTextsNameAgentTools(t *testing.T) {
	ts := loadToolSets(t)
	checkPromptTools(t, ts, "agent", []promptText{
		{name: "agent_prompt.tmpl", text: agentPromptSource, named: true},
		{name: "agent_wrapup.tmpl", text: agentWrapUpSource, named: true},
		{name: "transition_prompt.go", text: goStrings(t, "transition_prompt.go"), named: true},
		{name: "agent_session_transition.go", text: goStrings(t, "agent_session_transition.go"), named: true},
	})
}

// The checks above are only as good as the scan: it must find a tool named as
// a word in prose and leave alone a name inside a longer one.
func TestNamedTools_WholeWords(t *testing.T) {
	names := []string{"delete", "get_items", "add_comment"}
	got := namedTools("Read it with get_items. Use add_comments, not delete_comment; (create, update or delete)", names)
	if want := []string{"delete", "get_items"}; !slices.Equal(got, want) {
		t.Fatalf("namedTools = %v, want %v", got, want)
	}
	if got := namedTools("`get_items`", names); !slices.Equal(got, []string{"get_items"}) {
		t.Fatalf("namedTools in backticks = %v", got)
	}

	// The named guard's scan counts a name without an underscore, an English
	// word too, only in backticks.
	if got := namedToolsStrict("delete the item, then get_items", names); !slices.Equal(got, []string{"get_items"}) {
		t.Fatalf("namedToolsStrict in prose = %v, want [get_items]", got)
	}
	if got := namedToolsStrict("call `delete` on it", names); !slices.Equal(got, []string{"delete"}) {
		t.Fatalf("namedToolsStrict in backticks = %v, want [delete]", got)
	}
	if got := namedToolsStrict("`delete_comment` or `deleted`", names); len(got) != 0 {
		t.Fatalf("namedToolsStrict inside longer names = %v, want none", got)
	}
}

func TestPromptTools_BuiltinInstructionsNameTheirSetsTools(t *testing.T) {
	ts := loadToolSets(t)
	for _, b := range assistant.BuiltinAgents {
		checkPromptTools(t, ts, b.ToolSet, []promptText{{name: b.Key + "'s default instructions", text: b.Instructions, named: true}})
	}
}

// The frame, rendered for each set with every optional part on, names only
// tools that set registers.
func TestPromptTools_FrameNamesOnlyItsSetsTools(t *testing.T) {
	ts := loadToolSets(t)
	for _, set := range assistant.ToolSets {
		d := assistantPromptData{UserName: "Ada Admin", UserEmail: "ada@example.test", BaseURL: "https://weaver.example", DocLookup: true,
			Item: &assistantPromptItem{Ref: "acme/ADEVT-92", URL: "https://weaver.example/acme/projects/ADEVT/items/92"}}
		d.setAgent(promptAgent{Name: "Agent", Set: set})
		rendered, err := renderAssistantPrompt(d)
		if err != nil {
			t.Fatal(err)
		}
		checkPromptTools(t, ts, set.Name, []promptText{{name: "the frame for " + set.Name, text: rendered}})
	}
}
