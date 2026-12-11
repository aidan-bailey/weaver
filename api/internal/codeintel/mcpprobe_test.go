package codeintel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// mcpStub is a streamable-HTTP MCP server that records what it was sent.
type mcpStub struct {
	sse       bool
	pages     [][]string // tools/list pages; the cursor is the page index
	sessionID string
	toolError string            // when set, tools/call answers with isError and this text
	refused   map[string]string // relative_path -> isError text, for those files only

	mu       sync.Mutex
	called   []string // name and relative_path of each tools/call
	methods  []string
	sessions []string // Mcp-Session-Id of each request, in order
	headers  []http.Header
	deleted  bool
}

func (s *mcpStub) handler(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Method == http.MethodDelete {
		s.deleted = r.Header.Get("Mcp-Session-Id") == s.sessionID
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Cursor    string `json:"cursor"`
			Name      string `json:"name"`
			Arguments struct {
				RelativePath string `json:"relative_path"`
			} `json:"arguments"`
		} `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.methods = append(s.methods, req.Method)
	s.sessions = append(s.sessions, r.Header.Get("Mcp-Session-Id"))
	s.headers = append(s.headers, r.Header.Clone())
	var result any
	switch req.Method {
	case "initialize":
		if s.sessionID != "" {
			w.Header().Set("Mcp-Session-Id", s.sessionID)
		}
		result = map[string]any{"protocolVersion": "2025-03-26"}
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
		return
	case "tools/call":
		s.called = append(s.called, req.Params.Name+" "+req.Params.Arguments.RelativePath)
		text, isErr := "{}", false
		if s.toolError != "" {
			text, isErr = s.toolError, true
		}
		if refusal, ok := s.refused[req.Params.Arguments.RelativePath]; ok {
			text, isErr = refusal, true
		}
		result = map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isErr}
	case "tools/list":
		page := 0
		if req.Params.Cursor != "" {
			_, _ = fmt.Sscanf(req.Params.Cursor, "p%d", &page)
		}
		tools := []map[string]any{}
		for _, n := range s.pages[page] {
			tools = append(tools, map[string]any{"name": n})
		}
		res := map[string]any{"tools": tools}
		if page+1 < len(s.pages) {
			res["nextCursor"] = fmt.Sprintf("p%d", page+1)
		}
		result = res
	}
	msg, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	if s.sse {
		w.Header().Set("Content-Type", "text/event-stream")
		// A notification first: the probe must wait for its own response.
		fmt.Fprint(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{}}\n\n")
		fmt.Fprintf(w, ": comment\nevent: message\ndata: %s\n\n", msg)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(msg)
}

func TestProbeTools(t *testing.T) {
	for _, sse := range []bool{false, true} {
		name := "json"
		if sse {
			name = "event stream"
		}
		t.Run(name, func(t *testing.T) {
			stub := &mcpStub{sse: sse, sessionID: "sess-1", pages: [][]string{{"get_symbols_overview", "find_symbol", "find_referencing_symbols"}}}
			srv := httptest.NewServer(http.HandlerFunc(stub.handler))
			defer srv.Close()

			names, err := ProbeTools(context.Background(), srv.URL)
			check(t, err)
			wantEqual(t, "names", names, []string{"find_referencing_symbols", "find_symbol", "get_symbols_overview"})

			stub.mu.Lock()
			defer stub.mu.Unlock()
			wantEqual(t, "methods", stub.methods, []string{"initialize", "notifications/initialized", "tools/list"})
			wantEqual(t, "session ids sent (on every request after initialize)", stub.sessions, []string{"", "sess-1", "sess-1"})
			for _, h := range stub.headers {
				wantEqual(t, "Content-Type", h.Get("Content-Type"), "application/json")
				wantEqual(t, "Accept", h.Get("Accept"), "application/json, text/event-stream")
			}
			if !stub.deleted {
				t.Error("the session was not ended")
			}
		})
	}
}

func TestProbeTools_NoSession(t *testing.T) {
	stub := &mcpStub{pages: [][]string{{"find_symbol"}}}
	srv := httptest.NewServer(http.HandlerFunc(stub.handler))
	defer srv.Close()
	names, err := ProbeTools(context.Background(), srv.URL+"/")
	check(t, err)
	wantEqual(t, "names", names, []string{"find_symbol"})
	stub.mu.Lock()
	defer stub.mu.Unlock()
	wantEqual(t, "session ids sent", stub.sessions, []string{"", "", ""})
}

func TestProbeTools_FollowsNextCursor(t *testing.T) {
	stub := &mcpStub{sessionID: "s", pages: [][]string{{"b", "a"}, {"d"}, {"c"}}}
	srv := httptest.NewServer(http.HandlerFunc(stub.handler))
	defer srv.Close()
	names, err := ProbeTools(context.Background(), srv.URL)
	check(t, err)
	wantEqual(t, "names", names, []string{"a", "b", "c", "d"})
}

func TestProbeTools_Errors(t *testing.T) {
	serve := func(h http.HandlerFunc) string {
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		return srv.URL
	}
	jsonReply := func(w http.ResponseWriter, body string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
	tests := map[string]struct {
		handler http.HandlerFunc
		want    string
	}{
		"non-200 initialize": {
			handler: func(w http.ResponseWriter, r *http.Request) { http.Error(w, "nope", http.StatusForbidden) },
			want:    "403",
		},
		"non-200 notification": {
			handler: func(w http.ResponseWriter, r *http.Request) {
				var req struct{ Method string }
				_ = json.NewDecoder(r.Body).Decode(&req)
				if req.Method == "initialize" {
					jsonReply(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
					return
				}
				http.Error(w, "broken", http.StatusInternalServerError)
			},
			want: "500",
		},
		"rpc error": {
			handler: func(w http.ResponseWriter, r *http.Request) {
				jsonReply(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32600,"message":"bad request"}}`)
			},
			want: "bad request",
		},
		"id mismatch": {
			handler: func(w http.ResponseWriter, r *http.Request) { jsonReply(w, `{"jsonrpc":"2.0","id":99,"result":{}}`) },
			want:    "does not match",
		},
		"not json": {
			handler: func(w http.ResponseWriter, r *http.Request) { jsonReply(w, `<html>`) },
			want:    "decoding",
		},
		"wrong content type": {
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte("hi"))
			},
			want: "content type",
		},
		"no content type": {
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header()["Content-Type"] = nil
				_, _ = w.Write([]byte(`{}`))
			},
			want: "content type",
		},
		"response over 1 MiB": {
			handler: func(w http.ResponseWriter, r *http.Request) {
				jsonReply(w, `{"jsonrpc":"2.0","id":1,"result":{"pad":"`+strings.Repeat("x", 2<<20)+`"}}`)
			},
			want: "larger than 1 MiB",
		},
		"stream ends without a response": {
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"jsonrpc\":\"2.0\",\"method\":\"ping\"}\n\n")
			},
			want: "without a response",
		},
		"stream over 1 MiB": {
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: "+strings.Repeat("x", 2<<20)+"\n\n")
			},
			want: "reading event stream",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := ProbeTools(context.Background(), serve(tc.handler))
			wantErr(t, err, tc.want)
		})
	}
}

func TestProbeTools_ToolsListFailures(t *testing.T) {
	// initialize and the notification succeed; tools/list does not.
	for name, listReply := range map[string]string{
		"bad result":  `{"jsonrpc":"2.0","id":2,"result":"nope"}`,
		"rpc error":   `{"jsonrpc":"2.0","id":2,"error":{"code":-1,"message":"boom"}}`,
		"id mismatch": `{"jsonrpc":"2.0","id":7,"result":{"tools":[]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct{ Method string }
				_ = json.NewDecoder(r.Body).Decode(&req)
				w.Header().Set("Content-Type", "application/json")
				switch req.Method {
				case "initialize":
					_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
				case "notifications/initialized":
					w.WriteHeader(http.StatusOK)
				default:
					_, _ = w.Write([]byte(listReply))
				}
			}))
			defer srv.Close()
			if _, err := ProbeTools(context.Background(), srv.URL); err == nil {
				t.Error("no error")
			}
		})
	}
}

func TestProbeTools_UnreachableAndCancelled(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if _, err := ProbeTools(context.Background(), url); err == nil {
		t.Error("no error for a closed server")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ProbeTools(ctx, "http://127.0.0.1:1"); err == nil {
		t.Error("no error for a cancelled context")
	}
}

func TestProbeTools_TooManyPages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage
			Method string
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		result := `{"tools":[],"nextCursor":"again"}`
		if req.Method == "initialize" {
			result = `{}`
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, req.ID, result)
	}))
	defer srv.Close()
	_, err := ProbeTools(context.Background(), srv.URL)
	wantErr(t, err, "pages")
}

func TestProbeLanguageServers(t *testing.T) {
	for _, sse := range []bool{false, true} {
		name := "json"
		if sse {
			name = "event stream"
		}
		t.Run(name, func(t *testing.T) {
			stub := &mcpStub{sse: sse, sessionID: "sess-1"}
			srv := httptest.NewServer(http.HandlerFunc(stub.handler))
			defer srv.Close()

			check(t, ProbeLanguageServers(context.Background(), srv.URL, []string{"pkg/main.go"}))

			stub.mu.Lock()
			defer stub.mu.Unlock()
			wantEqual(t, "methods", stub.methods, []string{"initialize", "notifications/initialized", "tools/call"})
			wantEqual(t, "call", stub.called, []string{"get_symbols_overview pkg/main.go"})
			if !stub.deleted {
				t.Error("the session was not ended")
			}
		})
	}
}

func TestProbeLanguageServers_ToolErrorIsFinalOnlyWhenEveryFileGotOne(t *testing.T) {
	stub := &mcpStub{toolError: "Error executing tool: language server manager is not initialized\npython: boom"}
	srv := httptest.NewServer(http.HandlerFunc(stub.handler))
	defer srv.Close()

	err := ProbeLanguageServers(context.Background(), srv.URL, []string{"a.py", "b.py"})
	var te *toolError
	if !errors.As(err, &te) {
		t.Fatalf("error = %v, want a *toolError", err)
	}
	wantErr(t, err, "language server manager is not initialized", "python: boom")
	stub.mu.Lock()
	defer stub.mu.Unlock()
	wantEqual(t, "every file was tried", stub.called, []string{"get_symbols_overview a.py", "get_symbols_overview b.py"})
}

// Serena refuses a file it will not read (a gitignored one, say) with a tool
// error that says nothing about the language servers: the next file decides.
func TestProbeLanguageServers_AFileSerenaRefusesDoesNotDecide(t *testing.T) {
	stub := &mcpStub{refused: map[string]string{"gen.go": "Cannot extract symbols from file gen.go"}}
	srv := httptest.NewServer(http.HandlerFunc(stub.handler))
	defer srv.Close()

	check(t, ProbeLanguageServers(context.Background(), srv.URL, []string{"gen.go", "main.go", "other.go"}))
	stub.mu.Lock()
	defer stub.mu.Unlock()
	wantEqual(t, "calls stop at the first that ran", stub.called, []string{"get_symbols_overview gen.go", "get_symbols_overview main.go"})
	wantEqual(t, "one session", stub.methods, []string{"initialize", "notifications/initialized", "tools/call", "tools/call"})
}

func TestProbeLanguageServers_FirstRefusalIsReportedWhenAllAreRefused(t *testing.T) {
	stub := &mcpStub{refused: map[string]string{"a.go": "first refusal", "b.go": "second refusal"}}
	srv := httptest.NewServer(http.HandlerFunc(stub.handler))
	defer srv.Close()
	err := ProbeLanguageServers(context.Background(), srv.URL, []string{"a.go", "b.go"})
	var te *toolError
	if !errors.As(err, &te) {
		t.Fatalf("error = %v, want a *toolError", err)
	}
	wantErr(t, err, "first refusal")
	if strings.Contains(err.Error(), "second refusal") {
		t.Errorf("error = %v, want the first refusal only", err)
	}
}

func TestProbeLanguageServers_NoFilesIsAnError(t *testing.T) {
	err := ProbeLanguageServers(context.Background(), "http://127.0.0.1:1", nil)
	if err == nil {
		t.Fatal("no error for no files")
	}
}

func TestProbeLanguageServers_TransportErrorIsNotAToolError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	err := ProbeLanguageServers(context.Background(), srv.URL, []string{"a.go", "b.go"})
	var te *toolError
	if err == nil || errors.As(err, &te) {
		t.Fatalf("error = %v, want a plain error", err)
	}
}
