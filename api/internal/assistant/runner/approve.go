package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// approvalRequest is what the approval MCP server sends the runner over its
// unix socket for one permission prompt.
type approvalRequest struct {
	Conversation uuid.UUID       `json:"conversation"`
	ToolName     string          `json:"tool_name"`
	Input        json.RawMessage `json:"input"`
}

// approvalResponse is the runner's decision.
type approvalResponse struct {
	Allow   bool   `json:"allow"`
	Message string `json:"message,omitempty"`
}

// approvalWait bounds how long the MCP server waits on the runner; it must
// outlast the manager's ApprovalTimeout.
const approvalWait = 30 * time.Minute

// approvalRequestMaxBytes caps an approval request on the socket. It matches
// the stream-json line cap (Manager.read), so a call Claude Code could send
// reaches RequestApproval: add_attachments carries up to 1 MiB of content,
// which JSON escaping and base64 make larger.
const approvalRequestMaxBytes = 4 << 20

// requestApproval asks the runner, over the unix socket at socketPath.
func requestApproval(ctx context.Context, socketPath string, req approvalRequest) (approvalResponse, error) {
	client := &http.Client{
		Timeout: approvalWait,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		}},
	}
	body, err := json.Marshal(req)
	if err != nil {
		return approvalResponse{}, fmt.Errorf("encoding approval request: %w", err)
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/approve", bytes.NewReader(body))
	if err != nil {
		return approvalResponse{}, fmt.Errorf("building approval request: %w", err)
	}
	hreq.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(hreq)
	if err != nil {
		return approvalResponse{}, fmt.Errorf("asking the runner: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return approvalResponse{}, fmt.Errorf("runner answered %d", resp.StatusCode)
	}
	var out approvalResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return approvalResponse{}, fmt.Errorf("decoding approval response: %w", err)
	}
	return out, nil
}

// NewApprovalSocketHandler serves POST /approve on the runner's internal
// unix socket: it blocks until the user answers in the panel.
func NewApprovalSocketHandler(m *Manager) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /approve", func(w http.ResponseWriter, r *http.Request) {
		var req approvalRequest
		answer := func(allow bool, msg string) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(approvalResponse{Allow: allow, Message: msg})
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, approvalRequestMaxBytes)).Decode(&req); err != nil {
			// A 400 reaches the model as "assistant runner unavailable"; a call
			// over the cap gets a deny it can act on.
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				answer(false, approvalTooLargeMessage)
				return
			}
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		answer(m.RequestApproval(r.Context(), req.Conversation, req.ToolName, req.Input))
	})
	return mux
}

// ServeApprovalMCP serves the stdio MCP server Claude Code loads as
// "assistant": one tool, approve, which --permission-prompt-tool calls
// before every non-allowlisted tool. It replies with one text block and no
// structured content, as Claude Code requires.
func ServeApprovalMCP(ctx context.Context, socketPath string, conv uuid.UUID, in io.Reader, out io.Writer) error {
	s := server.NewMCPServer("assistant", "1.0.0", server.WithToolCapabilities(false))
	tool := mcp.NewTool("approve",
		mcp.WithDescription("Asks the Weaver user to approve a tool call."),
		mcp.WithString("tool_name", mcp.Required()),
		mcp.WithObject("input"),
		mcp.WithString("tool_use_id"),
	)
	s.AddTool(tool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		name, _ := args["tool_name"].(string)
		input, err := json.Marshal(args["input"])
		if err != nil || string(input) == "null" {
			input = []byte("{}")
		}
		resp, err := requestApproval(ctx, socketPath, approvalRequest{Conversation: conv, ToolName: name, Input: input})
		var decision any
		switch {
		case err != nil:
			decision = map[string]any{"behavior": "deny", "message": "assistant runner unavailable"}
		case resp.Allow:
			decision = map[string]any{"behavior": "allow", "updatedInput": json.RawMessage(input)}
		default:
			msg := resp.Message
			if msg == "" {
				msg = "the user denied this action"
			}
			decision = map[string]any{"behavior": "deny", "message": msg}
		}
		b, _ := json.Marshal(decision)
		return mcp.NewToolResultText(string(b)), nil
	})
	if err := server.NewStdioServer(s).Listen(ctx, in, out); err != nil && ctx.Err() == nil {
		return fmt.Errorf("serving the approval MCP server: %w", err)
	}
	return nil
}
