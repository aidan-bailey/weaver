package assistant

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// A session agent's tool set names a set of mcp/toolset.go's toolSets that the
// runner (ToolSets) does not start: the MCP server registers it for a loom
// session, so a name here that the MCP lacks would start a session with no
// tools, and a runner name here would pass off a chat tool set as a session's.
func TestSessionToolSets_AreMCPSetsAndNotRunnerSets(t *testing.T) {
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
		t.Fatalf("%s: no set constants found; the test needs updating with the file", toolsetGoPath)
	}
	m := regexp.MustCompile(`(?m)^var toolSets = \[\]string\{([^}]*)\}`).FindStringSubmatch(src)
	if m == nil {
		t.Fatalf("%s: no one-line `var toolSets = []string{...}` found; keep it in that form or update this test", toolsetGoPath)
	}
	var mcpSets []string
	for _, id := range strings.Split(m[1], ",") {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		name, ok := consts[id]
		if !ok {
			t.Fatalf("%s: toolSets names %q, which is no set constant", toolsetGoPath, id)
		}
		mcpSets = append(mcpSets, name)
	}
	if len(SessionToolSets) == 0 {
		t.Fatal("SessionToolSets is empty")
	}
	runner := ToolSetNames()
	for _, name := range SessionToolSets {
		if !slices.Contains(mcpSets, name) {
			t.Errorf("session tool set %q is not in the MCP's toolSets %v", name, mcpSets)
		}
		if slices.Contains(runner, name) {
			t.Errorf("session tool set %q is a runner tool set (ToolSets): the two lists must stay apart", name)
		}
		if !ValidSessionToolSet(name) {
			t.Errorf("ValidSessionToolSet(%q) = false", name)
		}
	}
	for _, name := range append(slices.Clone(runner), "", "full", "nope") {
		if ValidSessionToolSet(name) {
			t.Errorf("ValidSessionToolSet(%q) = true", name)
		}
	}
}

func TestPermissionModes_AreLoomsSeven(t *testing.T) {
	want := []string{"default", "manual", "acceptEdits", "plan", "auto", "dontAsk", "bypassPermissions"}
	if !slices.Equal(PermissionModes, want) {
		t.Fatalf("PermissionModes = %v, want %v", PermissionModes, want)
	}
	for _, m := range want {
		if !ValidPermissionMode(m) {
			t.Errorf("ValidPermissionMode(%q) = false", m)
		}
	}
	for _, m := range []string{"", "Default", "bypass", "acceptedits"} {
		if ValidPermissionMode(m) {
			t.Errorf("ValidPermissionMode(%q) = true", m)
		}
	}
}

func TestPlaces(t *testing.T) {
	if !slices.Equal(Places, []string{PlaceChat, PlaceSession}) {
		t.Fatalf("Places = %v", Places)
	}
	for _, p := range Places {
		if !ValidPlace(p) {
			t.Errorf("ValidPlace(%q) = false", p)
		}
	}
	for _, p := range []string{"", "Chat", "terminal"} {
		if ValidPlace(p) {
			t.Errorf("ValidPlace(%q) = true", p)
		}
	}
	if got := (BuiltinAgent{}).PlaceOrChat(); got != PlaceChat {
		t.Errorf("an empty Place reads as %q, want %q", got, PlaceChat)
	}
	if got := (BuiltinAgent{Place: PlaceSession}).PlaceOrChat(); got != PlaceSession {
		t.Errorf("PlaceOrChat = %q, want %q", got, PlaceSession)
	}
}

// This plan ships no built-in session agent: a session agent is an admin's.
func TestBuiltinAgents_AreChatAgents(t *testing.T) {
	for _, b := range BuiltinAgents {
		if b.PlaceOrChat() != PlaceChat {
			t.Errorf("built-in agent %q has place %q, want %q", b.Key, b.PlaceOrChat(), PlaceChat)
		}
		if b.PermissionMode != "" {
			t.Errorf("built-in agent %q has permission mode %q: only a session agent has one", b.Key, b.PermissionMode)
		}
	}
}
