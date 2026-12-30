// Package runner is the AI assistant's runner: it owns one headless Claude
// Code process per conversation, turns Claude Code's stream-json into
// assistant.Event, and serves the approval tool Claude Code calls through
// --permission-prompt-tool. testdata/SPIKE.md records the CLI behaviour this
// package relies on.
package runner

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

const (
	weaverServer   = "weaver"
	approvalServer = "assistant"
	approvalTool   = "mcp__" + approvalServer + "__approve"
	context7Server = "context7"
)

// Context7URL is Context7's hosted MCP endpoint (streamable HTTP).
const Context7URL = "https://mcp.context7.com/mcp"

// context7Tools are Context7's lookup tools, run without asking while the
// assistant_context7 switch is on. They are named one by one, never as the
// whole server, so a tool Context7 adds later still asks.
var context7Tools = []string{"resolve-library-id", "query-docs"}

// ProcessSpec is what one claude process is started with.
type ProcessSpec struct {
	ClaudePath    string
	MCPConfigPath string
	// SystemPrompt replaces Claude Code's default prompt (--system-prompt):
	// the assistant is no coding agent, so this text carries every rule it needs.
	SystemPrompt    string
	ResumeSessionID string
	// Model and Effort become --model and --effort; empty leaves Claude Code's default.
	Model, Effort string
	// Context7 lets the process call Context7's lookup tools without asking.
	Context7 bool
	// ToolSet is the Weaver tool set the process runs with; its NoAsk tools
	// are the --allowedTools.
	ToolSet assistant.ToolSet
}

// The model and effort the runner uses when ASSISTANT_MODEL and
// ASSISTANT_EFFORT are unset.
const (
	DefaultModel  = "opus"
	DefaultEffort = "medium"
)

// ModelSettings is the model and effort a claude process starts with unless
// its turn names its own.
type ModelSettings struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// LoadModelSettings reads ASSISTANT_MODEL and ASSISTANT_EFFORT through get,
// defaulting to DefaultModel and DefaultEffort.
func LoadModelSettings(get func(string) string) (ModelSettings, error) {
	ms := ModelSettings{Model: strings.TrimSpace(get("ASSISTANT_MODEL")), Effort: strings.ToLower(strings.TrimSpace(get("ASSISTANT_EFFORT")))}
	if ms.Model == "" {
		ms.Model = DefaultModel
	}
	if ms.Effort == "" {
		ms.Effort = DefaultEffort
	}
	if !assistant.ValidModel(ms.Model) {
		return ModelSettings{}, fmt.Errorf("ASSISTANT_MODEL %q is not a model alias or ID", ms.Model)
	}
	if !assistant.ValidEffort(ms.Effort) {
		return ModelSettings{}, fmt.Errorf("ASSISTANT_EFFORT %q must be one of %s", ms.Effort, strings.Join(assistant.Efforts, ", "))
	}
	return ms, nil
}

func serverTools(server string, names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "mcp__" + server + "__" + n
	}
	return out
}

// allowedTools is the --allowedTools value: the set's tools that run without
// asking, plus Context7's lookup tools when the switch is on.
func allowedTools(set assistant.ToolSet, context7 bool) string {
	tools := serverTools(weaverServer, set.NoAsk())
	if context7 {
		tools = append(tools, serverTools(context7Server, context7Tools)...)
	}
	return strings.Join(tools, ",")
}

// ClaudeArgs returns the argv (without the program) for one claude process.
func ClaudeArgs(s ProcessSpec) []string {
	args := []string{
		"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--include-partial-messages", "--tools", "", "--strict-mcp-config", "--mcp-config", s.MCPConfigPath,
		"--allowedTools", allowedTools(s.ToolSet, s.Context7),
		"--permission-prompt-tool", approvalTool,
		"--system-prompt", s.SystemPrompt,
	}
	if s.Model != "" {
		args = append(args, "--model", s.Model)
	}
	if s.Effort != "" {
		args = append(args, "--effort", s.Effort)
	}
	if s.ResumeSessionID != "" {
		args = append(args, "--resume", s.ResumeSessionID)
	}
	return args
}

// MCPConfigSpec is what a claude process's --mcp-config file holds.
type MCPConfigSpec struct {
	WeaverMCPPath, WeaverURL, WeaverAPIKey, WeaverConfigDir string
	SelfPath, ApprovalSocket                                string
	ConversationID                                          uuid.UUID
	// Context7 adds Context7's server, with Context7Key as its bearer token
	// when set (without one Context7 applies its anonymous rate limit).
	Context7    bool
	Context7Key string
	// ToolSet is the name of the Weaver tool set the server runs (WEAVER_TOOLSET).
	ToolSet string
}

// mcpServer is one --mcp-config entry: a stdio server (Command, Args, Env) or,
// with Type "http", a remote one (URL, Headers). An entry with no type is stdio.
type mcpServer struct {
	Type    string            `json:"type,omitempty"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

// MCPConfigJSON renders the --mcp-config file: Weaver's MCP server with the
// user's key and the turn's tool set, the runner's own approval server,
// and Context7's server only while the assistant_context7 switch is on. The
// Weaver server gets no home namespace: the prompt and the context blocks give
// the assistant namespace-qualified references.
func MCPConfigJSON(s MCPConfigSpec) ([]byte, error) {
	// mcp/toolset.go reads an empty WEAVER_TOOLSET as its full set, with the
	// credential and local-file tools: never hand it a name the API's table lacks.
	if !slices.Contains(assistant.ToolSetNames(), s.ToolSet) {
		return nil, fmt.Errorf("mcp config for tool set %q: %w", s.ToolSet, assistant.ErrUnknownToolSet)
	}
	cfg := map[string]map[string]mcpServer{"mcpServers": {
		weaverServer: {Command: s.WeaverMCPPath, Env: map[string]string{
			"WEAVER_URL":        s.WeaverURL,
			"WEAVER_API_KEY":    s.WeaverAPIKey,
			"WEAVER_CONFIG_DIR": s.WeaverConfigDir,
			// The turn's set of api/internal/assistant/toolsets.go, which
			// mcp/toolset.json registers: no credential or local-file tools.
			"WEAVER_TOOLSET": s.ToolSet,
		}},
		approvalServer: {Command: s.SelfPath, Args: []string{"mcp-approve"}, Env: map[string]string{
			"ASSISTANT_APPROVAL_SOCKET": s.ApprovalSocket,
			"ASSISTANT_CONVERSATION":    s.ConversationID.String(),
		}},
	}}
	if s.Context7 {
		c7 := mcpServer{Type: "http", URL: Context7URL}
		if s.Context7Key != "" {
			c7.Headers = map[string]string{"Authorization": "Bearer " + s.Context7Key}
		}
		cfg["mcpServers"][context7Server] = c7
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("encoding mcp config: %w", err)
	}
	return b, nil
}

// UserLine renders one user turn as a stream-json stdin line. A line with an id
// (a UUID) is reported on stdout in command_lifecycle lines and in its turn's
// result. Claude Code ignores an id it has already seen.
func UserLine(id, text string) []byte {
	type message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	b, _ := json.Marshal(struct {
		Type    string  `json:"type"`
		Message message `json:"message"`
		UUID    string  `json:"uuid,omitempty"`
	}{"user", message{"user", text}, id})
	return append(b, '\n')
}

// InterruptLine renders the control request that stops the running turn;
// claude answers it with a control_response carrying requestID. With
// cancelQueued it also drops the lines still waiting for a turn, which
// otherwise start as soon as the turn stops.
func InterruptLine(requestID string, cancelQueued bool) []byte {
	type request struct {
		Subtype      string `json:"subtype"`
		CancelQueued bool   `json:"cancel_queued,omitempty"`
	}
	b, _ := json.Marshal(struct {
		Type      string  `json:"type"`
		RequestID string  `json:"request_id"`
		Request   request `json:"request"`
	}{"control_request", requestID, request{"interrupt", cancelQueued}})
	return append(b, '\n')
}
