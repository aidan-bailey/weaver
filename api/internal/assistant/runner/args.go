// Package runner is the AI assistant's runner: it owns one headless Claude
// Code process per user, turns Claude Code's stream-json into
// assistant.Event, and serves the approval tool Claude Code calls through
// --permission-prompt-tool. testdata/SPIKE.md records the CLI behaviour this
// package relies on.
package runner

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

const (
	weaverServer   = "weaver"
	approvalServer = "assistant"
	approvalTool   = "mcp__" + approvalServer + "__approve"
)

// ProcessSpec is what one claude process is started with.
type ProcessSpec struct {
	ClaudePath      string
	MCPConfigPath   string
	SystemPrompt    string
	ResumeSessionID string
}

func weaverTools(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "mcp__" + weaverServer + "__" + n
	}
	return strings.Join(out, ",")
}

// ClaudeArgs returns the argv (without the program) for one claude process.
func ClaudeArgs(s ProcessSpec) []string {
	args := []string{
		"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--include-partial-messages", "--tools", "", "--strict-mcp-config", "--mcp-config", s.MCPConfigPath,
		"--allowedTools", weaverTools(assistant.ReadOnlyTools),
		"--disallowedTools", weaverTools(assistant.DisallowedTools),
		"--permission-prompt-tool", approvalTool,
		"--append-system-prompt", s.SystemPrompt,
	}
	if s.ResumeSessionID != "" {
		args = append(args, "--resume", s.ResumeSessionID)
	}
	return args
}

// MCPConfigSpec is what a claude process's --mcp-config file holds.
type MCPConfigSpec struct {
	WeaverMCPPath, WeaverURL, WeaverAPIKey, Namespace, WeaverConfigDir string
	SelfPath, ApprovalSocket                                           string
	UserID                                                             uuid.UUID
}

type mcpServer struct {
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env"`
}

// MCPConfigJSON renders the --mcp-config file: Weaver's MCP server with the
// user's key, and the runner's own approval server.
func MCPConfigJSON(s MCPConfigSpec) ([]byte, error) {
	cfg := map[string]map[string]mcpServer{"mcpServers": {
		weaverServer: {Command: s.WeaverMCPPath, Env: map[string]string{
			"WEAVER_URL":        s.WeaverURL,
			"WEAVER_API_KEY":    s.WeaverAPIKey,
			"WEAVER_NAMESPACE":  s.Namespace,
			"WEAVER_CONFIG_DIR": s.WeaverConfigDir,
		}},
		approvalServer: {Command: s.SelfPath, Args: []string{"mcp-approve"}, Env: map[string]string{
			"ASSISTANT_APPROVAL_SOCKET": s.ApprovalSocket,
			"ASSISTANT_CONVERSATION":    s.UserID.String(),
		}},
	}}
	b, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("encoding mcp config: %w", err)
	}
	return b, nil
}

// UserLine renders one user turn as a stream-json stdin line.
func UserLine(text string) []byte {
	type message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	b, _ := json.Marshal(struct {
		Type    string  `json:"type"`
		Message message `json:"message"`
	}{"user", message{"user", text}})
	return append(b, '\n')
}
