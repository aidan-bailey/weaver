package runner

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

// assistantNoAsk is the assistant set's no-approval list.
func assistantNoAsk() []string {
	set, _ := assistant.ToolSetByName(assistant.ToolSetAssistant)
	return set.NoAsk()
}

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
		"--allowedTools", prefixed(assistantNoAsk()),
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

func TestMCPConfigJSON(t *testing.T) {
	conv := uuid.MustParse("11111111-2222-3333-4444-555555555555")
	b, err := MCPConfigJSON(MCPConfigSpec{
		WeaverMCPPath: "/usr/local/bin/weaver-mcp", WeaverURL: "http://api:8080", WeaverAPIKey: "wvk_secret",
		WeaverConfigDir: "/w/.assistant/weaver", SelfPath: "/usr/local/bin/assistant",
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
		w.Env["WEAVER_API_KEY"] != "wvk_secret" || w.Env["WEAVER_TOOLSET"] != "assistant" ||
		w.Env["WEAVER_CONFIG_DIR"] != "/w/.assistant/weaver" {
		t.Fatalf("weaver server: %+v", w)
	}
	// No home namespace: the assistant is given qualified references, and a
	// home would resolve a bare key in the wrong namespace without a word.
	if _, ok := w.Env["WEAVER_NAMESPACE"]; ok {
		t.Fatalf("the assistant's server must have no home namespace: %+v", w)
	}
	a := cfg.MCPServers["assistant"]
	if a.Command != "/usr/local/bin/assistant" || !slices.Equal(a.Args, []string{"mcp-approve"}) ||
		a.Env["ASSISTANT_APPROVAL_SOCKET"] != "/tmp/a.sock" || a.Env["ASSISTANT_CONVERSATION"] != conv.String() {
		t.Fatalf("assistant server: %+v", a)
	}
	if _, ok := a.Env["WEAVER_TOOLSET"]; ok {
		t.Fatalf("WEAVER_TOOLSET belongs to the weaver server only: %+v", a)
	}
	if len(cfg.MCPServers) != 2 {
		t.Fatalf("want exactly two servers, got %d", len(cfg.MCPServers))
	}
	// With the switch off Context7 is not in the config at all.
	if strings.Contains(string(b), "context7") {
		t.Fatalf("Context7 off, but the config names it: %s", b)
	}
}

// With the switch on the assistant may call Context7's two lookup tools
// without asking, named one by one so a tool Context7 adds later still asks;
// with it off nothing names Context7.
func TestClaudeArgs_Context7(t *testing.T) {
	on := ClaudeArgs(ProcessSpec{MCPConfigPath: "/w/mcp.json", Context7: true})
	want := prefixed(assistantNoAsk()) + ",mcp__context7__resolve-library-id,mcp__context7__query-docs"
	if got := argValue(on, "--allowedTools"); got != want {
		t.Fatalf("--allowedTools\n got %q\nwant %q", got, want)
	}
	for _, a := range ClaudeArgs(ProcessSpec{MCPConfigPath: "/w/mcp.json"}) {
		if strings.Contains(a, "context7") {
			t.Fatalf("Context7 off, but an argument names it: %q", a)
		}
	}
}

func argValue(args []string, flag string) string {
	if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

func TestMCPConfigJSON_Context7(t *testing.T) {
	spec := MCPConfigSpec{
		WeaverMCPPath: "/usr/local/bin/weaver-mcp", WeaverURL: "http://api:8080", WeaverAPIKey: "wvk_secret",
		WeaverConfigDir: "/w/.assistant/weaver", SelfPath: "/usr/local/bin/assistant",
		ApprovalSocket: "/tmp/a.sock", ConversationID: uuid.New(), Context7: true,
	}
	decode := func(t *testing.T, b []byte) (map[string]map[string]json.RawMessage, map[string]struct {
		Command string            `json:"command"`
		Type    string            `json:"type"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
		Env     map[string]string `json:"env"`
	}) {
		t.Helper()
		var raw struct {
			MCPServers map[string]map[string]json.RawMessage `json:"mcpServers"`
		}
		var typed struct {
			MCPServers map[string]struct {
				Command string            `json:"command"`
				Type    string            `json:"type"`
				URL     string            `json:"url"`
				Headers map[string]string `json:"headers"`
				Env     map[string]string `json:"env"`
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal(b, &raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &typed); err != nil {
			t.Fatal(err)
		}
		return raw.MCPServers, typed.MCPServers
	}

	t.Run("with a key", func(t *testing.T) {
		spec := spec
		spec.Context7Key = "ctx7sk-test"
		b, err := MCPConfigJSON(spec)
		if err != nil {
			t.Fatal(err)
		}
		raw, typed := decode(t, b)
		if len(typed) != 3 {
			t.Fatalf("want three servers, got %d: %s", len(typed), b)
		}
		c := typed["context7"]
		if c.Type != "http" || c.URL != "https://mcp.context7.com/mcp" || c.Headers["Authorization"] != "Bearer ctx7sk-test" {
			t.Fatalf("context7 server: %+v", c)
		}
		if _, ok := raw["context7"]["command"]; ok {
			t.Fatalf("an HTTP server must have no command: %s", b)
		}
		if w := typed["weaver"]; w.Command != "/usr/local/bin/weaver-mcp" || w.Env["WEAVER_API_KEY"] != "wvk_secret" || w.Env["WEAVER_TOOLSET"] != "assistant" {
			t.Fatalf("weaver server: %+v", w)
		}
		if a := typed["assistant"]; a.Command != "/usr/local/bin/assistant" || a.Env["ASSISTANT_APPROVAL_SOCKET"] != "/tmp/a.sock" {
			t.Fatalf("assistant server: %+v", a)
		}
	})

	t.Run("without a key", func(t *testing.T) {
		b, err := MCPConfigJSON(spec)
		if err != nil {
			t.Fatal(err)
		}
		raw, typed := decode(t, b)
		if c := typed["context7"]; c.Type != "http" || c.URL != "https://mcp.context7.com/mcp" {
			t.Fatalf("context7 server: %+v", c)
		}
		if _, ok := raw["context7"]["headers"]; ok {
			t.Fatalf("no key, but the server has headers: %s", b)
		}
	})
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
