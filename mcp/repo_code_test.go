package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

const repoTestID = "11111111-2222-3333-4444-555555555555"

// codeAPIServer serves one canned response for the request path and records the
// request it saw, failing the test when the path or a query value differs.
func codeAPIServer(t *testing.T, wantPath string, wantQuery map[string]string, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != wantPath {
			t.Errorf("path = %s, want %s", r.URL.Path, wantPath)
		}
		for k, want := range wantQuery {
			if got := r.URL.Query().Get(k); got != want {
				t.Errorf("query %s = %q, want %q", k, got, want)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func callTool(t *testing.T, h func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error), args map[string]any) (*mcp.CallToolResult, string) {
	t.Helper()
	result, err := h(context.Background(), toolRequest(args))
	if err != nil {
		t.Fatalf("handler returned a Go error: %v", err)
	}
	return result, resultText(t, result)
}

func TestReadRepositoryFile(t *testing.T) {
	body := `{"data":{"ref":"main","commit":"0123456789abcdef0123456789abcdef01234567","path":"cmd/app.go","size":120,
		"binary":false,"content":"foo\nbar\n","total_lines":40,"start_line":3,"end_line":4,"truncated":true,"synced_at":"2026-12-03T07:30:00Z"}}`
	srv := codeAPIServer(t, "/api/v1/repositories/"+repoTestID+"/file", map[string]string{
		"path": "cmd/app.go", "ref": "main", "start_line": "3", "end_line": "10",
	}, 200, body)
	useServerURL(t, srv.URL)

	result, text := callTool(t, handleReadRepositoryFile, map[string]any{
		"repository_id": repoTestID, "path": "cmd/app.go", "ref": "main", "start_line": float64(3), "end_line": float64(10),
	})
	if result.IsError {
		t.Fatalf("unexpected tool error: %s", text)
	}
	for _, want := range []string{"cmd/app.go", "main", "0123456", "     3\tfoo", "     4\tbar", "start_line=5", "40", "Mirror last synced: 2026-12-03T07:30:00Z"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "0123456789abcdef") {
		t.Errorf("commit should be shortened:\n%s", text)
	}
}

func TestReadRepositoryFile_NotTruncatedHasNoContinuation(t *testing.T) {
	body := `{"data":{"ref":"main","commit":"0123456789abcdef","path":"a.txt","size":4,"binary":false,"content":"x\n",
		"total_lines":1,"start_line":1,"end_line":1,"truncated":false,"synced_at":null}}`
	srv := codeAPIServer(t, "/api/v1/repositories/"+repoTestID+"/file", nil, 200, body)
	useServerURL(t, srv.URL)

	_, text := callTool(t, handleReadRepositoryFile, map[string]any{"repository_id": repoTestID, "path": "a.txt"})
	if strings.Contains(text, "start_line=") {
		t.Errorf("complete file should not suggest continuing:\n%s", text)
	}
	if !strings.Contains(text, "Mirror last synced: unknown") {
		t.Errorf("null synced_at should read unknown:\n%s", text)
	}
	if !strings.Contains(text, "     1\tx") {
		t.Errorf("missing numbered line:\n%s", text)
	}
}

func TestReadRepositoryFile_OmitsUnsetOptionalQuery(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		_, _ = w.Write([]byte(`{"data":{"ref":"main","commit":"abc","path":"a","size":0,"binary":false,"content":"","total_lines":0,"start_line":1,"end_line":0,"truncated":false}}`))
	}))
	t.Cleanup(srv.Close)
	useServerURL(t, srv.URL)

	callTool(t, handleReadRepositoryFile, map[string]any{"repository_id": repoTestID, "path": "a", "start_line": float64(0)})
	if gotQuery != "path=a" {
		t.Errorf("query = %q, want only path=a", gotQuery)
	}
}

func TestReadRepositoryFile_EmptyRange(t *testing.T) {
	for name, tc := range map[string]struct {
		total int
		want  string
		not   string
	}{
		"empty file":       {0, "The file is empty.", "has 0 lines"},
		"past the end":     {12, "No lines in that range; the file has 12 lines.", "The file is empty."},
		"single-line file": {1, "No lines in that range; the file has 1 line.", "The file is empty."},
	} {
		t.Run(name, func(t *testing.T) {
			body := fmt.Sprintf(`{"data":{"ref":"main","commit":"0123456789abcdef","path":"a.txt","size":9,"binary":false,"content":"",
				"total_lines":%d,"start_line":50,"end_line":49,"truncated":false,"synced_at":null}}`, tc.total)
			srv := codeAPIServer(t, "/api/v1/repositories/"+repoTestID+"/file", nil, 200, body)
			useServerURL(t, srv.URL)
			_, text := callTool(t, handleReadRepositoryFile, map[string]any{"repository_id": repoTestID, "path": "a.txt", "start_line": float64(50)})
			if !strings.Contains(text, tc.want) || strings.Contains(text, tc.not) {
				t.Errorf("want %q and not %q in:\n%s", tc.want, tc.not, text)
			}
		})
	}
}

func TestReadRepositoryFile_Binary(t *testing.T) {
	body := `{"data":{"ref":"main","commit":"0123456789abcdef","path":"logo.png","size":2048,"binary":true,
		"total_lines":0,"start_line":0,"end_line":0,"truncated":false,"synced_at":null}}`
	srv := codeAPIServer(t, "/api/v1/repositories/"+repoTestID+"/file", nil, 200, body)
	useServerURL(t, srv.URL)

	_, text := callTool(t, handleReadRepositoryFile, map[string]any{"repository_id": repoTestID, "path": "logo.png"})
	if !strings.Contains(text, "binary") {
		t.Errorf("output should say the file is binary:\n%s", text)
	}
	if strings.Contains(text, "\t") {
		t.Errorf("binary file should print no numbered content:\n%s", text)
	}
}

func TestListRepositoryFiles(t *testing.T) {
	body := `{"data":{"ref":"main","commit":"0123456789abcdef","path":"src","entries":[
		{"path":"src/pkg","type":"dir"},{"path":"src/main.go","type":"file","size":1234},{"path":"src/link","type":"symlink"}],
		"truncated":true,"synced_at":"2026-12-03T08:00:00Z"}}`
	srv := codeAPIServer(t, "/api/v1/repositories/"+repoTestID+"/tree", map[string]string{
		"path": "src", "ref": "main", "recursive": "true",
	}, 200, body)
	useServerURL(t, srv.URL)

	_, text := callTool(t, handleListRepositoryFiles, map[string]any{
		"repository_id": repoTestID, "path": "src", "ref": "main", "recursive": true,
	})
	for _, want := range []string{"dir  src/pkg", "file src/main.go (1234 bytes)", "symlink src/link", "truncated", "Mirror last synced: 2026-12-03T08:00:00Z"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}

func TestListRepositoryFiles_Empty(t *testing.T) {
	body := `{"data":{"ref":"main","commit":"0123456789abcdef","path":"","entries":[],"truncated":false,"synced_at":null}}`
	srv := codeAPIServer(t, "/api/v1/repositories/"+repoTestID+"/tree", nil, 200, body)
	useServerURL(t, srv.URL)

	_, text := callTool(t, handleListRepositoryFiles, map[string]any{"repository_id": repoTestID})
	if !strings.Contains(strings.ToLower(text), "no entries") {
		t.Errorf("empty listing should say so:\n%s", text)
	}
	if !strings.Contains(text, "Mirror last synced: unknown") {
		t.Errorf("empty listing should still show freshness:\n%s", text)
	}
}

func TestSearchRepositoryCode(t *testing.T) {
	body := `{"data":{"ref":"main","commit":"0123456789abcdef","matches":[
		{"path":"a/b.go","line":12,"text":"func Foo() {"},{"path":"c.go","line":3,"text":"Foo()"}],"truncated":true,"synced_at":"2026-12-03T09:00:00Z"}}`
	srv := codeAPIServer(t, "/api/v1/repositories/"+repoTestID+"/search", map[string]string{
		"q": "Foo", "ref": "dev", "path": "a", "regex": "true", "ignore_case": "true",
	}, 200, body)
	useServerURL(t, srv.URL)

	_, text := callTool(t, handleSearchRepositoryCode, map[string]any{
		"repository_id": repoTestID, "query": "Foo", "ref": "dev", "path": "a", "regex": true, "ignore_case": true,
	})
	for _, want := range []string{"a/b.go:12: func Foo() {", "c.go:3: Foo()", "truncated", "Mirror last synced: 2026-12-03T09:00:00Z"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}

func TestSearchRepositoryCode_NoMatches(t *testing.T) {
	body := `{"data":{"ref":"main","commit":"0123456789abcdef","matches":[],"truncated":false,"synced_at":null}}`
	srv := codeAPIServer(t, "/api/v1/repositories/"+repoTestID+"/search", nil, 200, body)
	useServerURL(t, srv.URL)

	result, text := callTool(t, handleSearchRepositoryCode, map[string]any{"repository_id": repoTestID, "query": "zzz"})
	if result.IsError {
		t.Fatalf("no matches is not an error: %s", text)
	}
	if !strings.Contains(strings.ToLower(text), "no matches") {
		t.Errorf("output should say no matches:\n%s", text)
	}
	if !strings.Contains(text, "Mirror last synced: unknown") {
		t.Errorf("no-match result should still show freshness:\n%s", text)
	}
}

func TestListRepositoryBranches(t *testing.T) {
	body := `{"data":{"default_branch":"main","branches":[
		{"name":"dev","commit":"aaaaaaaaaaaaaaaa"},{"name":"main","commit":"bbbbbbbbbbbbbbbb"}],"synced_at":"2026-12-03T07:30:00Z"}}`
	srv := codeAPIServer(t, "/api/v1/repositories/"+repoTestID+"/branches", nil, 200, body)
	useServerURL(t, srv.URL)

	_, text := callTool(t, handleListRepositoryBranches, map[string]any{"repository_id": repoTestID})
	var devLine, mainLine string
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.Contains(line, "dev"):
			devLine = line
		case strings.Contains(line, "main"):
			mainLine = line
		}
	}
	if !strings.Contains(mainLine, "default") {
		t.Errorf("default branch not marked, main line %q in:\n%s", mainLine, text)
	}
	if !strings.Contains(text, "Mirror last synced: 2026-12-03T07:30:00Z") {
		t.Errorf("synced_at missing:\n%s", text)
	}
	if devLine == "" || strings.Contains(devLine, "default") {
		t.Errorf("dev line %q should exist and not be marked default", devLine)
	}
}

func TestRepoTools_APIErrorSurfaced(t *testing.T) {
	body := `{"error":{"code":"CONFLICT","error_key":"mirror_not_ready","message":"repository mirror is not ready yet"}}`
	handlers := map[string]func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error){
		"branches": handleListRepositoryBranches,
		"tree":     handleListRepositoryFiles,
		"file":     handleReadRepositoryFile,
		"search":   handleSearchRepositoryCode,
	}
	for route, h := range handlers {
		t.Run(route, func(t *testing.T) {
			srv := codeAPIServer(t, "/api/v1/repositories/"+repoTestID+"/"+route, nil, 409, body)
			useServerURL(t, srv.URL)
			result, text := callTool(t, h, map[string]any{"repository_id": repoTestID, "path": "a", "query": "q"})
			if !result.IsError {
				t.Fatalf("expected a tool error, got: %s", text)
			}
			if !strings.Contains(text, "repository mirror is not ready yet") {
				t.Errorf("error should carry the API message:\n%s", text)
			}
		})
	}
}

func TestRepoTools_MissingRequired(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
	}))
	t.Cleanup(srv.Close)
	useServerURL(t, srv.URL)

	cases := []struct {
		name string
		h    func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error)
		args map[string]any
	}{
		{"branches no id", handleListRepositoryBranches, map[string]any{}},
		{"tree no id", handleListRepositoryFiles, map[string]any{}},
		{"file no id", handleReadRepositoryFile, map[string]any{"path": "a"}},
		{"file no path", handleReadRepositoryFile, map[string]any{"repository_id": repoTestID}},
		{"search no id", handleSearchRepositoryCode, map[string]any{"query": "q"}},
		{"search no query", handleSearchRepositoryCode, map[string]any{"repository_id": repoTestID}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, text := callTool(t, tc.h, tc.args)
			if !result.IsError {
				t.Errorf("expected a tool error, got: %s", text)
			}
		})
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("server saw %d requests, want 0", n)
	}
}

func TestRepoClient_EscapesRepositoryID(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		w.WriteHeader(404)
	}))
	t.Cleanup(srv.Close)
	useServerURL(t, srv.URL)

	callTool(t, handleListRepositoryBranches, map[string]any{"repository_id": "a/../b"})
	if gotPath != "/api/v1/repositories/a%2F..%2Fb/branches" {
		t.Errorf("escaped path = %q", gotPath)
	}
}
