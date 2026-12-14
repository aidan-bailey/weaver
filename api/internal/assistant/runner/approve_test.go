package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// approvalSocket serves /approve with fixed answers and records requests.
func approvalSocket(t *testing.T, answers ...approvalResponse) (string, chan approvalRequest) {
	t.Helper()
	dir, err := os.MkdirTemp("", "ap")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(chan approvalRequest, 10)
	i := 0
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req approvalRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		seen <- req
		_ = json.NewEncoder(w).Encode(answers[i])
		i++
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return path, seen
}

type mcpClient struct {
	t   *testing.T
	in  io.WriteCloser
	out *bufio.Scanner
	id  int
}

func startApprovalMCP(t *testing.T, socket string, conv uuid.UUID) *mcpClient {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = ServeApprovalMCP(ctx, socket, conv, inR, outW)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		_ = inW.Close()
		_ = outW.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	})
	c := &mcpClient{t: t, in: inW, out: bufio.NewScanner(outR)}
	c.call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "0"}})
	_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n")
	return c
}

func (c *mcpClient) call(method string, params any) map[string]any {
	c.t.Helper()
	c.id++
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	if _, err := c.in.Write(append(b, '\n')); err != nil {
		c.t.Fatal(err)
	}
	for c.out.Scan() {
		var msg map[string]any
		if err := json.Unmarshal(c.out.Bytes(), &msg); err != nil {
			continue
		}
		if id, ok := msg["id"].(float64); ok && int(id) == c.id {
			return msg
		}
	}
	c.t.Fatalf("no response to %s", method)
	return nil
}

func approveCall(t *testing.T, c *mcpClient) (text string, result map[string]any) {
	t.Helper()
	resp := c.call("tools/call", map[string]any{"name": "approve", "arguments": map[string]any{
		"tool_name": "mcp__weaver__delete_project", "input": map[string]any{"project_key": "TF"}, "tool_use_id": "toolu_1",
	}})
	result, _ = resp["result"].(map[string]any)
	if result == nil {
		t.Fatalf("no result: %v", resp)
	}
	content, _ := result["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("want one content block: %v", result)
	}
	block := content[0].(map[string]any)
	if block["type"] != "text" {
		t.Fatalf("block %v", block)
	}
	return block["text"].(string), result
}

func TestServeApprovalMCP_ListsApprove(t *testing.T) {
	sock, _ := approvalSocket(t)
	c := startApprovalMCP(t, sock, uuid.New())
	resp := c.call("tools/list", map[string]any{})
	b, _ := json.Marshal(resp)
	if !strings.Contains(string(b), `"name":"approve"`) {
		t.Fatalf("tools/list %s", b)
	}
}

func TestServeApprovalMCP_AllowDeny(t *testing.T) {
	conv := uuid.New()
	sock, seen := approvalSocket(t, approvalResponse{Allow: true}, approvalResponse{Allow: false, Message: "no thanks"})
	c := startApprovalMCP(t, sock, conv)

	text, result := approveCall(t, c)
	if _, ok := result["structuredContent"]; ok {
		t.Fatal("approve must not return structuredContent")
	}
	var allow map[string]any
	if err := json.Unmarshal([]byte(text), &allow); err != nil {
		t.Fatal(err)
	}
	if allow["behavior"] != "allow" {
		t.Fatalf("allow reply %s", text)
	}
	if in, _ := allow["updatedInput"].(map[string]any); in["project_key"] != "TF" {
		t.Fatalf("updatedInput must echo the input: %s", text)
	}
	req := <-seen
	if req.Conversation != conv || req.ToolName != "mcp__weaver__delete_project" || !strings.Contains(string(req.Input), `"TF"`) {
		t.Fatalf("socket request %+v", req)
	}

	text, _ = approveCall(t, c)
	var deny map[string]any
	_ = json.Unmarshal([]byte(text), &deny)
	if deny["behavior"] != "deny" || deny["message"] != "no thanks" {
		t.Fatalf("deny reply %s", text)
	}
}

func TestServeApprovalMCP_SocketDown(t *testing.T) {
	c := startApprovalMCP(t, filepath.Join(t.TempDir(), "missing.sock"), uuid.New())
	text, _ := approveCall(t, c)
	var deny map[string]any
	_ = json.Unmarshal([]byte(text), &deny)
	if deny["behavior"] != "deny" || deny["message"] != "assistant runner unavailable" {
		t.Fatalf("reply %s", text)
	}
}

// approveOverSocket posts an approval request carrying a content string of
// n bytes to the socket handler and returns the status and decoded answer.
func approveOverSocket(t *testing.T, n int) (int, approvalResponse) {
	t.Helper()
	input, err := json.Marshal(map[string]any{"attachments": []map[string]string{{"item": "TF-7", "filename": "spec.md", "content": strings.Repeat("a", n)}}})
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(approvalRequest{Conversation: uuid.New(), ToolName: "mcp__weaver__add_attachments", Input: input})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	NewApprovalSocketHandler(NewManager(Config{})).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/approve", strings.NewReader(string(body))))
	var out approvalResponse
	if rec.Code == http.StatusOK {
		if err := json.NewDecoder(rec.Body).Decode(&out); err != nil {
			t.Fatalf("decoding the answer: %v", err)
		}
	}
	return rec.Code, out
}

// An add_attachments call carries up to 1 MiB of content, more once escaped
// as JSON: the socket must take it to RequestApproval (which, with no
// conversation, answers "no active conversation") rather than refuse it.
func TestApprovalSocket_TakesAOneMiBAttachmentCall(t *testing.T) {
	code, out := approveOverSocket(t, 3<<19) // 1.5 MiB
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if out.Allow || out.Message != "no active conversation" {
		t.Errorf("answer = %+v, want the manager's deny for an unknown conversation", out)
	}
}

// A request over the socket's cap is denied with a message the model can act
// on, not a 400 that reaches it as "assistant runner unavailable".
func TestApprovalSocket_OverTheCapIsDeniedAsTooLarge(t *testing.T) {
	code, out := approveOverSocket(t, approvalRequestMaxBytes)
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if out.Allow || out.Message != approvalTooLargeMessage {
		t.Errorf("answer = %+v, want a deny with approvalTooLargeMessage", out)
	}
}
