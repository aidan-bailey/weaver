package codeintel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// probeCallTimeout bounds each HTTP call of a probe.
	probeCallTimeout = 10 * time.Second
	// probeMaxBody bounds what is read from one response.
	probeMaxBody = 1 << 20
	// probeMaxPages bounds the pages of a paginated tools/list.
	probeMaxPages = 50
)

// mcpClient is one MCP session over streamable HTTP, as much of it as a tool
// list needs.
type mcpClient struct {
	http    *http.Client
	url     string
	session string
	nextID  int
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      *int   `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcMessage struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// ProbeTools asks the MCP server at baseURL (streamable HTTP, endpoint
// baseURL + "/mcp") for its tool list: initialize, the initialized
// notification, then tools/list, following pages. It returns the tool names,
// sorted. Every call has a 10 second timeout and every response is read up to
// 1 MiB.
func ProbeTools(ctx context.Context, baseURL string) ([]string, error) {
	c := &mcpClient{
		// A fresh client per probe: no idle connection outlives it, and the
		// loopback target needs no proxy.
		http: &http.Client{Transport: &http.Transport{DisableKeepAlives: true}},
		url:  strings.TrimRight(baseURL, "/") + "/mcp",
	}
	defer c.close()

	if err := c.initialize(ctx); err != nil {
		return nil, err
	}

	var names []string
	cursor := ""
	for page := 0; ; page++ {
		if page == probeMaxPages {
			return nil, fmt.Errorf("tools/list has more than %d pages", probeMaxPages)
		}
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		}
		raw, err := c.call(ctx, "tools/list", params)
		if err != nil {
			return nil, err
		}
		var res struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return nil, fmt.Errorf("decoding tools/list result: %w", err)
		}
		for _, t := range res.Tools {
			names = append(names, t.Name)
		}
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	sort.Strings(names)
	return names, nil
}

// probeTool is the tool ProbeLanguageServers calls: the cheapest of the three,
// one file's symbols.
const probeTool = "get_symbols_overview"

// toolError is a tool call the server answered with isError set; text is what
// it said.
type toolError struct{ text string }

func (e *toolError) Error() string { return e.text }

// ProbeLanguageServers calls get_symbols_overview on the files (paths relative
// to the project's root) in turn and returns nil as soon as one call ran. The
// tool list does not show whether the language servers started: Serena serves
// it while it starts them in the background, and when they failed to start it
// serves it all the same and answers every call with an error. A call waits
// for the start to finish, so it takes as long as that does, and only ctx
// bounds it. Serena may also refuse one file for a reason of its own, so a
// tool error on a file is final only when every file got one: then it returns
// the first file's *toolError. Any other error means a call itself failed.
func ProbeLanguageServers(ctx context.Context, baseURL string, files []string) error {
	c := &mcpClient{
		http: &http.Client{Transport: &http.Transport{DisableKeepAlives: true}},
		url:  strings.TrimRight(baseURL, "/") + "/mcp",
	}
	defer c.close()
	if err := c.initialize(ctx); err != nil {
		return err
	}
	var first error
	for _, file := range files {
		err := c.callProbeTool(ctx, file)
		var te *toolError
		if err == nil {
			return nil
		}
		if !errors.As(err, &te) {
			return err
		}
		if first == nil {
			first = err
		}
	}
	if first == nil {
		return errors.New("no file to probe")
	}
	return first
}

// callProbeTool calls the probe tool on one file.
func (c *mcpClient) callProbeTool(ctx context.Context, file string) error {
	raw, err := c.call(ctx, "tools/call", map[string]any{
		"name":      probeTool,
		"arguments": map[string]any{"relative_path": file},
	})
	if err != nil {
		return err
	}
	var res struct {
		IsError bool `json:"isError"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return fmt.Errorf("decoding tools/call result: %w", err)
	}
	if res.IsError {
		var text []string
		for _, part := range res.Content {
			text = append(text, part.Text)
		}
		return &toolError{text: strings.Join(text, "\n")}
	}
	return nil
}

// initialize opens the session: initialize, then the initialized notification.
func (c *mcpClient) initialize(ctx context.Context) error {
	if _, err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "weaver-serena-supervisor", "version": "1"},
	}); err != nil {
		return err
	}
	return c.notify(ctx, "notifications/initialized")
}

// close ends the session, best effort: a server that keeps a session per
// probe would otherwise collect one a second while an instance starts.
func (c *mcpClient) close() {
	if c.session == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.url, nil)
	if err != nil {
		return
	}
	req.Header.Set("Mcp-Session-Id", c.session)
	if resp, err := c.http.Do(req); err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, probeMaxBody))
		resp.Body.Close()
	}
}

func (c *mcpClient) post(ctx context.Context, msg rpcRequest) (*http.Response, error) {
	body, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", msg.Method, err)
	}
	return resp, nil
}

// call sends a request and returns its result.
func (c *mcpClient) call(parent context.Context, method string, params any) (json.RawMessage, error) {
	var ctx context.Context
	var cancel context.CancelFunc
	if method == "tools/call" {
		// A tool call waits for the language servers to start, which takes
		// as long as it takes: the caller's context is its only bound.
		ctx, cancel = context.WithCancel(parent)
	} else {
		ctx, cancel = context.WithTimeout(parent, probeCallTimeout)
	}
	defer cancel()
	c.nextID++
	id := c.nextID
	resp, err := c.post(ctx, rpcRequest{JSONRPC: "2.0", ID: &id, Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(method, resp)
	}
	if method == "initialize" {
		c.session = resp.Header.Get("Mcp-Session-Id")
	}
	msg, err := readRPCResponse(resp, id)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	if msg.Error != nil {
		return nil, fmt.Errorf("%s: server error %d: %s", method, msg.Error.Code, msg.Error.Message)
	}
	return msg.Result, nil
}

// notify sends a notification, which has no id and no JSON-RPC response.
func (c *mcpClient) notify(parent context.Context, method string) error {
	ctx, cancel := context.WithTimeout(parent, probeCallTimeout)
	defer cancel()
	resp, err := c.post(ctx, rpcRequest{JSONRPC: "2.0", Method: method})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, probeMaxBody))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		return statusError(method, resp)
	}
	return nil
}

func statusError(method string, resp *http.Response) error {
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
	return fmt.Errorf("%s: unexpected status %d: %s", method, resp.StatusCode, strings.TrimSpace(string(snippet)))
}

// readRPCResponse reads the JSON-RPC message answering request id from a 200
// response, whether the server answered with one JSON body or an event stream.
func readRPCResponse(resp *http.Response, id int) (rpcMessage, error) {
	mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil {
		return rpcMessage{}, fmt.Errorf("unreadable content type %q: %w", resp.Header.Get("Content-Type"), err)
	}
	switch mt {
	case "application/json":
		body, err := io.ReadAll(io.LimitReader(resp.Body, probeMaxBody+1))
		if err != nil {
			return rpcMessage{}, fmt.Errorf("reading response: %w", err)
		}
		if len(body) > probeMaxBody {
			return rpcMessage{}, errors.New("response is larger than 1 MiB")
		}
		var msg rpcMessage
		if err := json.Unmarshal(body, &msg); err != nil {
			return rpcMessage{}, fmt.Errorf("decoding response: %w", err)
		}
		if !idMatches(msg.ID, id) {
			return rpcMessage{}, fmt.Errorf("response id %s does not match request id %d", msg.ID, id)
		}
		return msg, nil
	case "text/event-stream":
		return readEventStream(io.LimitReader(resp.Body, probeMaxBody), id)
	default:
		return rpcMessage{}, fmt.Errorf("unexpected content type %q", mt)
	}
}

// readEventStream returns the message of the stream whose id is id, skipping
// the server's other messages (notifications, requests).
func readEventStream(r io.Reader, id int) (rpcMessage, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), probeMaxBody)
	var data []string
	// dispatch handles the event collected so far.
	dispatch := func() (rpcMessage, bool) {
		defer func() { data = data[:0] }()
		if len(data) == 0 {
			return rpcMessage{}, false
		}
		var msg rpcMessage
		if json.Unmarshal([]byte(strings.Join(data, "\n")), &msg) != nil {
			return rpcMessage{}, false
		}
		return msg, idMatches(msg.ID, id) && (msg.Result != nil || msg.Error != nil)
	}
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if msg, ok := dispatch(); ok {
				return msg, nil
			}
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if err := sc.Err(); err != nil {
		return rpcMessage{}, fmt.Errorf("reading event stream: %w", err)
	}
	if msg, ok := dispatch(); ok {
		return msg, nil
	}
	return rpcMessage{}, errors.New("event stream ended without a response")
}

func idMatches(raw json.RawMessage, id int) bool {
	return string(bytes.TrimSpace(raw)) == strconv.Itoa(id)
}
