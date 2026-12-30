package assistant

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// mcp/ is its own Go module, so nothing compiles between the tools it
// registers and the tables here that decide which of them run without asking.
// These tests read mcp/toolset.json, the checked-in list the MCP server
// registers from, and mcp/toolset.go, and hold ToolSets to them.
const (
	toolsetPath   = "../../../mcp/toolset.json"
	toolsetGoPath = "../../../mcp/toolset.go"
)

// loadToolSet returns the tools of one set of mcp/toolset.json, name to kind.
func loadToolSet(t *testing.T, set string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(toolsetPath)
	if err != nil {
		t.Fatalf("reading %s: %v", toolsetPath, err)
	}
	var f struct {
		Tools []struct {
			Name string   `json:"name"`
			Kind string   `json:"kind"`
			Sets []string `json:"sets"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("parsing %s: %v", toolsetPath, err)
	}
	out := map[string]string{}
	for _, tool := range f.Tools {
		if slices.Contains(tool.Sets, set) {
			out[tool.Name] = tool.Kind
		}
	}
	if len(out) == 0 {
		t.Fatalf("%s has no %q set", toolsetPath, set)
	}
	return out
}

// noAskTools returns the tools of one set of mcp/toolset.json that carry
// "no_ask", sorted.
func noAskTools(t *testing.T, set string) []string {
	t.Helper()
	raw, err := os.ReadFile(toolsetPath)
	if err != nil {
		t.Fatalf("reading %s: %v", toolsetPath, err)
	}
	var f struct {
		Tools []struct {
			Name  string   `json:"name"`
			Sets  []string `json:"sets"`
			NoAsk bool     `json:"no_ask"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("parsing %s: %v", toolsetPath, err)
	}
	var out []string
	for _, tool := range f.Tools {
		if tool.NoAsk && slices.Contains(tool.Sets, set) {
			out = append(out, tool.Name)
		}
	}
	sort.Strings(out)
	return out
}

func ofKind(set map[string]string, kind string) []string {
	var out []string
	for name, k := range set {
		if k == kind {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// A tool missing from a set's table is not allowed to run for it, and one
// with the wrong kind asks, or doesn't ask, when it shouldn't. Neither shows
// as an error.
func TestToolSets_MatchTheMCPSets(t *testing.T) {
	for _, s := range ToolSets {
		want := loadToolSet(t, s.Name)
		got := map[string]string{}
		for _, tool := range s.Tools {
			if _, dup := got[tool.Name]; dup {
				t.Errorf("%s lists %s twice", s.Name, tool.Name)
			}
			got[tool.Name] = string(tool.Kind)
		}
		if len(got) != len(want) {
			t.Errorf("%s: %d tools, mcp/toolset.json has %d", s.Name, len(got), len(want))
		}
		for name, kind := range want {
			g, ok := got[name]
			switch {
			case !ok:
				t.Errorf("%s: missing %s (%s)", s.Name, name, kind)
			case g != kind:
				t.Errorf("%s: %s is %s, mcp/toolset.json says %s", s.Name, name, g, kind)
			}
		}
		for name := range got {
			if _, ok := want[name]; !ok {
				t.Errorf("%s: %s is not in mcp/toolset.json's set", s.Name, name)
			}
		}
	}
}

func TestToolSets_NoAskIsReadPlusExtras(t *testing.T) {
	for _, s := range ToolSets {
		var want []string
		for _, tool := range s.Tools {
			if tool.Kind == ToolRead {
				want = append(want, tool.Name)
			}
		}
		want = append(want, s.ExtraNoAsk...)
		if got := s.NoAsk(); !slices.Equal(got, want) {
			t.Errorf("%s NoAsk()\n got %v\nwant %v", s.Name, got, want)
		}
		for _, extra := range s.ExtraNoAsk {
			kind := ToolKind("")
			for _, tool := range s.Tools {
				if tool.Name == extra {
					kind = tool.Kind
				}
			}
			if kind != ToolWrite {
				t.Errorf("%s: extra no-ask tool %q has kind %q; an extra is a write tool of the set", s.Name, extra, kind)
			}
		}
	}
}

// A write tool runs without asking in a set exactly when mcp/toolset.json
// marks it "no_ask" there.
func TestToolSets_ExtraNoAskIsTheJSONsNoAskTools(t *testing.T) {
	for _, s := range ToolSets {
		got := slices.Clone(s.ExtraNoAsk)
		sort.Strings(got)
		if want := noAskTools(t, s.Name); !slices.Equal(got, want) {
			t.Errorf("%s ExtraNoAsk = %v, mcp/toolset.json's no_ask tools = %v", s.Name, got, want)
		}
	}
}

// "Approve for this chat" must never cover a tool that destroys content.
func TestToolSets_AlwaysAskIsTheDeleteTools(t *testing.T) {
	for _, s := range ToolSets {
		want := ofKind(loadToolSet(t, s.Name), "delete")
		got := slices.Clone(s.AlwaysAsk())
		sort.Strings(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s AlwaysAsk()\n got %v\nwant %v (the delete tools of the set)", s.Name, got, want)
		}
	}
}

// The runner passes no --disallowedTools: a set's server must not register a
// tool that handles credentials or the runner's own files.
func TestToolSets_HaveNoLocalTools(t *testing.T) {
	for _, s := range ToolSets {
		if local := ofKind(loadToolSet(t, s.Name), "local"); len(local) > 0 {
			t.Errorf("the %s set registers local tools: %s", s.Name, strings.Join(local, ", "))
		}
	}
}

// ToolSets must name every set the MCP server's runner starts, no more and no
// fewer: find_items' query parameter exists in those sets only.
func TestToolSets_AreTheMCPRunnerSets(t *testing.T) {
	raw, err := os.ReadFile(toolsetGoPath)
	if err != nil {
		t.Fatalf("reading %s: %v", toolsetGoPath, err)
	}
	src := string(raw)
	consts := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^\s*(set\w+)\s*=\s*"([a-z-]+)"`).FindAllStringSubmatch(src, -1) {
		consts[m[1]] = m[2]
	}
	if len(consts) == 0 {
		t.Fatalf("%s: no set constants found (pattern (?m)^\\s*(set\\w+)\\s*=\\s*\"([a-z-]+)\"); the test needs updating with the file", toolsetGoPath)
	}
	m := regexp.MustCompile(`(?m)^var runnerSets = \[\]string\{([^}]*)\}`).FindStringSubmatch(src)
	if m == nil {
		t.Fatalf("%s: no one-line `var runnerSets = []string{...}` found; keep it in that form or update this test", toolsetGoPath)
	}
	var got []string
	for _, id := range strings.Split(m[1], ",") {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		name, ok := consts[id]
		if !ok {
			t.Fatalf("%s: runnerSets names %q, which is no set constant", toolsetGoPath, id)
		}
		got = append(got, name)
	}
	sort.Strings(got)
	want := ToolSetNames()
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Fatalf("mcp runnerSets %v, assistant.ToolSets %v: they must name the same sets", got, want)
	}
}

// A save_workflow call that drops transition actions asks every time, even
// after "approve for this chat": its card is the only place that names them.
func TestToolSet_AlwaysAsksFor(t *testing.T) {
	a, ok := ToolSetByName("assistant")
	if !ok {
		t.Fatal("no assistant tool set")
	}
	tests := []struct {
		name  string
		tool  string
		input string
		want  bool
	}{
		{"delete with any input", "delete", `{"kind":"item"}`, true},
		{"delete with no input", "delete", ``, true},
		{"save_workflow that drops actions", "save_workflow", `{"drops_actions_on":["a -> b"]}`, true},
		{"save_workflow with an empty drop list", "save_workflow", `{"drops_actions_on":[]}`, false},
		{"save_workflow with no drop list", "save_workflow", `{}`, false},
		{"save_workflow with invalid JSON", "save_workflow", `{"drops_actions_on":`, false},
		{"save_workflow with no input", "save_workflow", ``, false},
		{"save_workflow with a non-object input", "save_workflow", `["a -> b"]`, false},
		{"another tool naming drops_actions_on", "update_items", `{"drops_actions_on":["a -> b"]}`, false},
		// encoding/json binds a key in any case, so the rule can't be dodged by case.
		{"save_workflow with Drops_actions_on", "save_workflow", `{"Drops_actions_on":["a -> b"]}`, true},
		// A struct binding keeps the last of the two, here the empty one.
		{"save_workflow with DROPS_ACTIONS_ON before an empty drop list", "save_workflow", `{"DROPS_ACTIONS_ON":["a -> b"],"drops_actions_on":[]}`, true},
		{"save_workflow with an empty Drops_actions_on", "save_workflow", `{"Drops_actions_on":[]}`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := a.AlwaysAsksFor(tc.tool, json.RawMessage(tc.input)); got != tc.want {
				t.Errorf("AlwaysAsksFor(%q, %s) = %v, want %v", tc.tool, tc.input, got, tc.want)
			}
		})
	}
}

func TestToolSet_AssistantNoAskIsTodaysAllowList(t *testing.T) {
	reads := []string{"get_items", "find_items", "get_projects", "read_code", "search_code", "get_symbols", "find_symbols", "find_references", "search_graph", "find_graph_paths", "get_graph", "find_memories", "get_workflows", "find_users", "find_ci_runs"}

	a, ok := ToolSetByName("assistant")
	if !ok {
		t.Fatal("no assistant tool set")
	}
	if got := a.NoAsk(); !slices.Equal(got, reads) {
		t.Errorf("assistant NoAsk() = %v, want %v", got, reads)
	}
	if got := a.AlwaysAsk(); !slices.Equal(got, []string{"delete"}) {
		t.Errorf("assistant AlwaysAsk() = %v, want [delete]", got)
	}
	if !a.Asks() {
		t.Error("assistant Asks() = false, want true")
	}
	if !a.Has("delete") {
		t.Error(`assistant Has("delete") = false`)
	}

	r, ok := ToolSetByName("reader")
	if !ok {
		t.Fatal("no reader tool set")
	}
	if got := r.NoAsk(); !slices.Equal(got, reads) {
		t.Errorf("reader NoAsk() = %v, want %v", got, reads)
	}
	if got := r.AlwaysAsk(); len(got) != 0 {
		t.Errorf("reader AlwaysAsk() = %v, want none", got)
	}
	if r.Asks() {
		t.Error("reader Asks() = true, want false")
	}
	if r.Has("update_items") {
		t.Error(`reader Has("update_items") = true`)
	}

	if _, ok := ToolSetByName("full"); ok {
		t.Error(`ToolSetByName("full") found a set`)
	}
}

func TestToolSetByName_ReturnsACopy(t *testing.T) {
	a, _ := ToolSetByName("assistant")
	a.Tools[0].Name = "changed"
	if b, _ := ToolSetByName("assistant"); b.Tools[0].Name == "changed" {
		t.Fatal("ToolSetByName shares the table's tools")
	}
}

func TestToolSetNames_FollowTheTable(t *testing.T) {
	if got := ToolSetNames(); !slices.Equal(got, []string{ToolSetAssistant, ToolSetReader, ToolSetAuthor}) {
		t.Fatalf("ToolSetNames() = %v", got)
	}
}

// author's uploads and comments ask; its reads, read_attachments among them,
// and show_screen don't; and it has nothing that asks every time.
func TestToolSet_AuthorAsksForItsWrites(t *testing.T) {
	set, ok := ToolSetByName(ToolSetAuthor)
	if !ok {
		t.Fatal("no author set")
	}
	var want []string
	for _, tool := range readTools {
		want = append(want, tool.Name)
	}
	want = append(want, "read_attachments", "show_screen")
	if got := set.NoAsk(); !slices.Equal(got, want) {
		t.Errorf("NoAsk() = %v, want %v", got, want)
	}
	if got := set.AlwaysAsk(); len(got) != 0 {
		t.Errorf("AlwaysAsk() = %v, want none", got)
	}
	if !set.Asks() {
		t.Error("author asks before a comment or an upload")
	}
}
