package runner

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

func prefixed(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "mcp__weaver__" + n
	}
	return strings.Join(out, ",")
}

func TestClaudeArgs_Fresh(t *testing.T) {
	got := ClaudeArgs(ProcessSpec{ClaudePath: "claude", MCPConfigPath: "/w/mcp.json", SystemPrompt: "be helpful"})
	want := []string{
		"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--include-partial-messages", "--tools", "", "--strict-mcp-config", "--mcp-config", "/w/mcp.json",
		"--allowedTools", prefixed(assistant.ReadOnlyTools),
		"--disallowedTools", prefixed(assistant.DisallowedTools),
		"--permission-prompt-tool", "mcp__assistant__approve",
		"--system-prompt", "be helpful",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("args\n got %q\nwant %q", got, want)
	}
	if slices.Contains(got, "--resume") {
		t.Fatal("fresh process must not resume")
	}
}

func TestClaudeArgs_Resume(t *testing.T) {
	got := ClaudeArgs(ProcessSpec{MCPConfigPath: "/w/mcp.json", ResumeSessionID: "sess-1"})
	if n := len(got); n < 2 || got[n-2] != "--resume" || got[n-1] != "sess-1" {
		t.Fatalf("want trailing --resume sess-1, got %q", got)
	}
}

func TestClaudeArgs_ModelAndEffort(t *testing.T) {
	got := ClaudeArgs(ProcessSpec{MCPConfigPath: "/w/mcp.json", Model: "opus", Effort: "medium", ResumeSessionID: "sess-1"})
	i := slices.Index(got, "--model")
	if i < 0 || i+1 >= len(got) || got[i+1] != "opus" {
		t.Fatalf("want --model opus, got %q", got)
	}
	j := slices.Index(got, "--effort")
	if j < 0 || j+1 >= len(got) || got[j+1] != "medium" {
		t.Fatalf("want --effort medium, got %q", got)
	}
	if n := len(got); got[n-2] != "--resume" {
		t.Fatalf("--resume must stay last, got %q", got)
	}
	if bare := ClaudeArgs(ProcessSpec{MCPConfigPath: "/w/mcp.json"}); slices.Contains(bare, "--model") || slices.Contains(bare, "--effort") {
		t.Fatalf("no model or effort set, got %q", bare)
	}
}

func TestModelSettings(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	ms, err := LoadModelSettings(env(nil))
	if err != nil || ms.Model != "opus" || ms.Effort != "medium" {
		t.Fatalf("defaults: %+v, %v", ms, err)
	}
	ms, err = LoadModelSettings(env(map[string]string{"ASSISTANT_MODEL": " claude-sonnet-5-5 ", "ASSISTANT_EFFORT": "HIGH"}))
	if err != nil || ms.Model != "claude-sonnet-5-5" || ms.Effort != "high" {
		t.Fatalf("set: %+v, %v", ms, err)
	}
	if ms, err = LoadModelSettings(env(map[string]string{"ASSISTANT_MODEL": "opus[1m]"})); err != nil || ms.Model != "opus[1m]" {
		t.Fatalf("bracketed alias: %+v, %v", ms, err)
	}
	for _, bad := range []map[string]string{
		{"ASSISTANT_EFFORT": "ultracode"},
		{"ASSISTANT_EFFORT": "extreme"},
		{"ASSISTANT_MODEL": "--dangerously-skip-permissions"},
		{"ASSISTANT_MODEL": "opus sonnet"},
	} {
		if _, err := LoadModelSettings(env(bad)); err == nil {
			t.Errorf("%v: want an error", bad)
		}
	}
}

func TestReadOnlyAndDisallowedLists(t *testing.T) {
	for _, d := range []string{"login", "logout", "download_attachment", "upload_attachment"} {
		if !slices.Contains(assistant.DisallowedTools, d) {
			t.Errorf("%s must be disallowed", d)
		}
		if slices.Contains(assistant.ReadOnlyTools, d) {
			t.Errorf("%s must not be read-only", d)
		}
	}
	for _, w := range []string{"update_work_item", "delete_project", "add_comment", "remove_member", "add_labels", "remove_labels"} {
		if slices.Contains(assistant.ReadOnlyTools, w) {
			t.Errorf("write tool %s in the read-only list", w)
		}
	}
	if !slices.Contains(assistant.ReadOnlyTools, "get_work_item") || !slices.Contains(assistant.ReadOnlyTools, "set_namespace") {
		t.Error("read-only list misses get_work_item or set_namespace")
	}
}

func TestMCPConfigJSON(t *testing.T) {
	conv := uuid.MustParse("11111111-2222-3333-4444-555555555555")
	b, err := MCPConfigJSON(MCPConfigSpec{
		WeaverMCPPath: "/usr/local/bin/weaver-mcp", WeaverURL: "http://api:8080", WeaverAPIKey: "wvk_secret",
		Namespace: "acme", WeaverConfigDir: "/w/.assistant/weaver", SelfPath: "/usr/local/bin/assistant",
		ApprovalSocket: "/tmp/a.sock", ConversationID: conv,
	})
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		MCPServers map[string]struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	w := cfg.MCPServers["weaver"]
	if w.Command != "/usr/local/bin/weaver-mcp" || w.Env["WEAVER_URL"] != "http://api:8080" ||
		w.Env["WEAVER_API_KEY"] != "wvk_secret" || w.Env["WEAVER_NAMESPACE"] != "acme" ||
		w.Env["WEAVER_CONFIG_DIR"] != "/w/.assistant/weaver" || w.Env["WEAVER_ASSISTANT"] != "1" {
		t.Fatalf("weaver server: %+v", w)
	}
	a := cfg.MCPServers["assistant"]
	if a.Command != "/usr/local/bin/assistant" || !slices.Equal(a.Args, []string{"mcp-approve"}) ||
		a.Env["ASSISTANT_APPROVAL_SOCKET"] != "/tmp/a.sock" || a.Env["ASSISTANT_CONVERSATION"] != conv.String() {
		t.Fatalf("assistant server: %+v", a)
	}
	if _, ok := a.Env["WEAVER_ASSISTANT"]; ok {
		t.Fatalf("WEAVER_ASSISTANT belongs to the weaver server only: %+v", a)
	}
	if len(cfg.MCPServers) != 2 {
		t.Fatalf("want exactly two servers, got %d", len(cfg.MCPServers))
	}
}

func TestUserLine(t *testing.T) {
	line := UserLine("hi \"there\"\nnext")
	if line[len(line)-1] != '\n' {
		t.Fatal("line must end with a newline")
	}
	var msg struct {
		Type    string `json:"type"`
		Message struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(line, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Type != "user" || msg.Message.Role != "user" || msg.Message.Content != "hi \"there\"\nnext" {
		t.Fatalf("got %+v", msg)
	}
}

func TestReadOnlyTools_IncludeRepoCodeTools(t *testing.T) {
	for _, name := range []string{"list_repository_branches", "list_repository_files", "read_repository_file", "search_repository_code"} {
		if !slices.Contains(assistant.ReadOnlyTools, name) {
			t.Errorf("ReadOnlyTools is missing %q", name)
		}
	}
}

func TestReadOnlyTools_IncludeWorkflowTools(t *testing.T) {
	for _, name := range []string{"list_workflows", "get_workflow", "list_transition_actions"} {
		if !slices.Contains(assistant.ReadOnlyTools, name) {
			t.Errorf("ReadOnlyTools is missing %q", name)
		}
	}
}

func TestReadOnlyTools_IncludeLabelTools(t *testing.T) {
	if !slices.Contains(assistant.ReadOnlyTools, "list_labels") {
		t.Errorf("ReadOnlyTools is missing %q", "list_labels")
	}
}

func TestReadOnlyTools_IncludeMemoryTools(t *testing.T) {
	for _, name := range []string{"search_memories", "read_memory"} {
		if !slices.Contains(assistant.ReadOnlyTools, name) {
			t.Errorf("ReadOnlyTools is missing %q", name)
		}
	}
}

func TestReadOnlyTools_IncludeSemanticSearch(t *testing.T) {
	if !slices.Contains(assistant.ReadOnlyTools, "semantic_search") {
		t.Error("ReadOnlyTools is missing semantic_search")
	}
}
