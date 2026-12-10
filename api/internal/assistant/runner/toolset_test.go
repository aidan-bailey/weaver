package runner

import (
	"encoding/json"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

// mcp/ is its own Go module, so nothing compiles between the tools it
// registers and the lists here that decide which of them run without asking.
// These tests read mcp/toolset.json, the checked-in list the MCP server
// registers from, and hold the runner's lists to it.
const toolsetPath = "../../../../mcp/toolset.json"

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

// A read tool missing from ReadOnlyTools asks for approval on every read; a
// write tool in it changes data without asking. Neither shows as an error.
func TestReadOnlyTools_AreTheAssistantSetsReadTools(t *testing.T) {
	want := ofKind(loadToolSet(t, "assistant"), "read")
	got := slices.Clone(assistant.ReadOnlyTools)
	sort.Strings(got)
	if !slices.Equal(got, want) {
		t.Fatalf("assistant.ReadOnlyTools\n got %v\nwant %v (the read tools of the assistant set)", got, want)
	}
}

// "Approve for this chat" must never cover a tool that destroys content.
func TestAlwaysAskTools_AreTheAssistantSetsDeleteTools(t *testing.T) {
	want := ofKind(loadToolSet(t, "assistant"), "delete")
	got := slices.Clone(assistant.AlwaysAskTools)
	sort.Strings(got)
	if !slices.Equal(got, want) {
		t.Fatalf("assistant.AlwaysAskTools\n got %v\nwant %v (the delete tools of the assistant set)", got, want)
	}
}

// The runner no longer passes --disallowedTools: the assistant's server must
// not register a tool that handles credentials or the runner's own files.
func TestAssistantSet_HasNoLocalTools(t *testing.T) {
	if local := ofKind(loadToolSet(t, "assistant"), "local"); len(local) > 0 {
		t.Fatalf("the assistant set registers local tools: %s", strings.Join(local, ", "))
	}
}
