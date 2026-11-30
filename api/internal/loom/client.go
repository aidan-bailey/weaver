// Package loom is Weaver's client for loom's integration API: the
// bearer-token listener a loom daemon on the same machine serves (spec
// docs/superpowers/specs/2026-11-30-loom-integration-design.md, section 1).
// Relayed bodies stay raw JSON, so Weaver never reshapes loom's types.
package loom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultTimeout bounds every call but Create.
	DefaultTimeout = 15 * time.Second
	// CreateTimeout bounds Create, which loom answers once the session runs.
	CreateTimeout = 60 * time.Second
	// maxBody caps a response read from loom.
	maxBody = 8 << 20
)

var (
	// ErrUnreachable is a dial failure, a timeout or a 5xx from loom.
	ErrUnreachable = errors.New("loom is unreachable")
	// ErrUnauthorized is loom refusing the integration token (401).
	ErrUnauthorized = errors.New("loom refused the integration token")
	// ErrNotFound is loom answering 404: it has no such session.
	ErrNotFound = errors.New("loom has no such session")
)

// RejectedError is loom answering 400 or 409; Message is loom's error text.
type RejectedError struct {
	Status  int
	Message string
}

func (e *RejectedError) Error() string {
	return fmt.Sprintf("loom rejected the request (%d): %s", e.Status, e.Message)
}

// Workspace is a loom workspace, as GET /workspaces lists it.
type Workspace struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// MCPServer is one entry of a create request's mcp_servers.
type MCPServer struct {
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// CreateRequest is POST /sessions' body.
type CreateRequest struct {
	Workspace  string               `json:"workspace"`
	Title      string               `json:"title"`
	Prompt     string               `json:"prompt"`
	MCPServers map[string]MCPServer `json:"mcp_servers,omitempty"`
}

// SessionState is what Weaver stores of loom's Session object.
type SessionState struct {
	Status     string
	Group      string
	Verdict    string
	WaitReason string
}

// Client calls one loom integration listener.
type Client struct {
	baseURL    string
	token      string
	http       *http.Client
	createHTTP *http.Client
}

// New returns a Client for the listener at baseURL, authenticating with token.
func New(baseURL, token string) *Client {
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		token:      token,
		http:       &http.Client{Timeout: DefaultTimeout},
		createHTTP: &http.Client{Timeout: CreateTimeout},
	}
}

// Workspaces lists loom's registered workspaces.
func (c *Client) Workspaces(ctx context.Context) ([]Workspace, error) {
	data, err := c.do(ctx, c.http, http.MethodGet, "/workspaces", nil, nil)
	if err != nil {
		return nil, err
	}
	var ws []Workspace
	if err := json.Unmarshal(data, &ws); err != nil {
		return nil, fmt.Errorf("decoding loom workspaces: %w", err)
	}
	return ws, nil
}

// Create starts a session and returns its loom ID.
func (c *Client) Create(ctx context.Context, req CreateRequest) (int64, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return 0, fmt.Errorf("encoding loom create request: %w", err)
	}
	data, err := c.do(ctx, c.createHTTP, http.MethodPost, "/sessions", nil, body)
	if err != nil {
		return 0, err
	}
	var out struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return 0, fmt.Errorf("decoding loom create response: %w", err)
	}
	if out.ID == 0 {
		return 0, errors.New("loom created a session but answered no id")
	}
	return out.ID, nil
}

// Session returns loom's Session object unchanged, and the fields Weaver stores.
func (c *Client) Session(ctx context.Context, id int64) (json.RawMessage, SessionState, error) {
	data, err := c.do(ctx, c.http, http.MethodGet, sessionPath(id, ""), nil, nil)
	if err != nil {
		return nil, SessionState{}, err
	}
	var s struct {
		Status  string `json:"status"`
		Group   string `json:"group"`
		Verdict string `json:"verdict"`
		Wait    struct {
			Reason string `json:"reason"`
		} `json:"wait"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, SessionState{}, fmt.Errorf("decoding loom session: %w", err)
	}
	return json.RawMessage(data), SessionState{Status: s.Status, Group: s.Group, Verdict: s.Verdict, WaitReason: s.Wait.Reason}, nil
}

// Turns returns a page of the session's turns unchanged.
func (c *Client) Turns(ctx context.Context, id int64, query url.Values) (json.RawMessage, error) {
	data, err := c.do(ctx, c.http, http.MethodGet, sessionPath(id, "/turns"), query, nil)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(data), nil
}

// Send queues body ({text}) as the person's message.
func (c *Client) Send(ctx context.Context, id int64, body json.RawMessage) error {
	_, err := c.do(ctx, c.http, http.MethodPost, sessionPath(id, "/send"), nil, body)
	return err
}

// Answer answers one of the session's asks with body (loom's AnswerBody).
func (c *Client) Answer(ctx context.Context, id int64, ask string, body json.RawMessage) error {
	_, err := c.do(ctx, c.http, http.MethodPost, sessionPath(id, "/asks/"+url.PathEscape(ask)+"/answer"), nil, body)
	return err
}

// Kill kills the session: its agent, tmux session and worktree.
func (c *Client) Kill(ctx context.Context, id int64) error {
	_, err := c.do(ctx, c.http, http.MethodPost, sessionPath(id, "/kill"), nil, nil)
	return err
}

func sessionPath(id int64, rest string) string {
	return "/sessions/" + strconv.FormatInt(id, 10) + rest
}

// do sends one request and maps loom's status to the package's errors. It
// never puts the token or a body in an error.
func (c *Client) do(ctx context.Context, hc *http.Client, method, path string, query url.Values, body []byte) ([]byte, error) {
	target := c.baseURL + "/api/v1" + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, rdr)
	if err != nil {
		return nil, fmt.Errorf("building loom request %s %s: %w", method, path, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %s %s: %v", ErrUnreachable, method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("%w: reading %s %s: %v", ErrUnreachable, method, path, err)
	}
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return data, nil
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrUnauthorized
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusConflict:
		return nil, &RejectedError{Status: resp.StatusCode, Message: errorText(data)}
	default:
		return nil, fmt.Errorf("%w: %s %s answered %d", ErrUnreachable, method, path, resp.StatusCode)
	}
}

// errorText is loom's {"error": "..."} message, or the trimmed body.
func errorText(data []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &e) == nil && e.Error != "" {
		return e.Error
	}
	s := strings.TrimSpace(string(data))
	if len(s) > 500 {
		s = s[:500]
	}
	return s
}
