package main

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

const (
	memRepoWeaver = "aaaaaaaa-0000-0000-0000-000000000001"
	memRepoLoom   = "aaaaaaaa-0000-0000-0000-000000000002"
	memVerA       = "bbbbbbbb-0000-0000-0000-000000000001"
	memVerB       = "bbbbbbbb-0000-0000-0000-000000000002"
	memVerC       = "bbbbbbbb-0000-0000-0000-000000000003"
)

func memoryHit(repoID, repoName, ns, path, versionID string, version, current int, status, author, createdAt string, deletedAt, snippet string) string {
	deleted := "null"
	if deletedAt != "" {
		deleted = `"` + deletedAt + `"`
	}
	return `{"repository":{"id":"` + repoID + `","name":"` + repoName + `","namespace_slug":"` + ns + `"},` +
		`"path":"` + path + `","version_id":"` + versionID + `","version":` + strconv.Itoa(version) + `,"current_version":` + strconv.Itoa(current) + `,` +
		`"status":"` + status + `","author":"` + author + `","user":null,"agent":null,"created_at":"` + createdAt + `",` +
		`"deleted_at":` + deleted + `,"snippet":"` + snippet + `"}`
}

func TestSearchMemories(t *testing.T) {
	hits := []string{
		memoryHit(memRepoWeaver, "weaver", "aidan", "feedback/migrations.md", memVerA, 4, 4, "current", "claude", "2026-11-20T10:00:00Z", "", `never edit\n  a shipped **migration**`),
		memoryHit(memRepoLoom, "loom", "aidan", "project_db.md", memVerB, 2, 5, "superseded", "human", "2026-10-02T09:00:00Z", "", `rollback plan`),
		memoryHit(memRepoWeaver, "weaver", "aidan", "old_notes.md", memVerC, 3, 4, "deleted", "claude", "2026-09-14T12:00:00Z", "2026-11-01T08:00:00Z", `old`),
	}
	body := `{"data":{"results":[` + strings.Join(hits, ",") + `],"truncated":false}}`
	srv := codeAPIServer(t, "/api/v1/memories/search", map[string]string{
		"q": "migration rollback", "repository_id": repoTestID, "limit": "5",
	}, 200, body)
	useServerURL(t, srv.URL)

	result, text := callTool(t, handleSearchMemories, map[string]any{
		"query": "migration rollback", "repository_id": repoTestID, "limit": float64(5),
	})
	if result.IsError {
		t.Fatalf("unexpected tool error: %s", text)
	}
	for _, want := range []string{
		`Found 3 memories for "migration rollback":`,
		"1. aidan/weaver · feedback/migrations.md · v4 (current) · claude · 2026-11-20",
		"   repository_id: " + memRepoWeaver + " · version_id: " + memVerA,
		"   never edit a shipped **migration**",
		"2. aidan/loom · project_db.md · v2 of 5 (superseded) · human · 2026-10-02",
		"3. aidan/weaver · old_notes.md · v3 (deleted 2026-11-01) · claude · 2026-09-14",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "More matches exist") {
		t.Errorf("output should not say more matches exist:\n%s", text)
	}
}

func TestSearchMemories_OmitsUnsetFilters(t *testing.T) {
	var gotQuery map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"results":[],"truncated":false}}`))
	}))
	t.Cleanup(srv.Close)
	useServerURL(t, srv.URL)

	result, text := callTool(t, handleSearchMemories, map[string]any{"query": "x"})
	if result.IsError {
		t.Fatalf("unexpected tool error: %s", text)
	}
	if _, ok := gotQuery["repository_id"]; ok {
		t.Errorf("repository_id was sent: %v", gotQuery)
	}
	if _, ok := gotQuery["limit"]; ok {
		t.Errorf("limit was sent: %v", gotQuery)
	}
}

func TestSearchMemories_Truncated(t *testing.T) {
	body := `{"data":{"results":[` +
		memoryHit(memRepoWeaver, "weaver", "aidan", "a.md", memVerA, 1, 1, "current", "claude", "2026-11-20T10:00:00Z", "", "hit") +
		`],"truncated":true}}`
	srv := codeAPIServer(t, "/api/v1/memories/search", map[string]string{"q": "hit"}, 200, body)
	useServerURL(t, srv.URL)

	_, text := callTool(t, handleSearchMemories, map[string]any{"query": "hit"})
	if !strings.HasSuffix(text, "More matches exist; narrow the query or raise limit (max 50).\n") {
		t.Errorf("output does not end with the truncation notice:\n%s", text)
	}
}

func TestSearchMemories_Empty(t *testing.T) {
	srv := codeAPIServer(t, "/api/v1/memories/search", map[string]string{"q": "zzz"}, 200, `{"data":{"results":[],"truncated":false}}`)
	useServerURL(t, srv.URL)

	result, text := callTool(t, handleSearchMemories, map[string]any{"query": "zzz"})
	if result.IsError {
		t.Fatalf("unexpected tool error: %s", text)
	}
	want := `No memories match "zzz". Use distinctive keywords; common words are ignored.`
	if !strings.Contains(text, want) {
		t.Errorf("output = %q, want %q", text, want)
	}
}

func TestSearchMemories_Errors(t *testing.T) {
	srv := codeAPIServer(t, "/api/v1/memories/search", nil, 404, `{"error":{"code":"not_found","message":"nope"}}`)
	useServerURL(t, srv.URL)

	result, text := callTool(t, handleSearchMemories, map[string]any{})
	if !result.IsError {
		t.Errorf("missing query: want a tool error, got %q", text)
	}

	result, text = callTool(t, handleSearchMemories, map[string]any{"query": "x"})
	if !result.IsError || !strings.Contains(text, "Failed to search memories") {
		t.Errorf("API 404: want a tool error naming the failure, got IsError=%v %q", result.IsError, text)
	}
}

func TestReadMemory_ByPath(t *testing.T) {
	body := `{"data":{"path":"a.md","version":3,"version_id":"` + memVerA + `","content":"# A\nbody\n","content_hash":"h","author":"claude","updated_at":"2026-12-03T17:00:00Z"}}`
	srv := codeAPIServer(t, "/api/v1/repositories/"+repoTestID+"/memories/file", map[string]string{"path": "a.md"}, 200, body)
	useServerURL(t, srv.URL)

	result, text := callTool(t, handleReadMemory, map[string]any{"repository_id": repoTestID, "path": "a.md"})
	if result.IsError {
		t.Fatalf("unexpected tool error: %s", text)
	}
	if want := "a.md · v3 · claude · 2026-12-03\n\n# A\nbody\n"; text != want {
		t.Errorf("text = %q, want %q", text, want)
	}
}

func TestReadMemory_ByVersion(t *testing.T) {
	body := `{"data":{"id":"` + memVerB + `","path":"a.md","version":2,"deleted":false,"author":"human","user":{"id":"u1","display_name":"Ada"},"created_at":"2026-11-01T09:00:00Z","content":"old"}}`
	srv := codeAPIServer(t, "/api/v1/repositories/"+repoTestID+"/memories/versions/"+memVerB, nil, 200, body)
	useServerURL(t, srv.URL)

	result, text := callTool(t, handleReadMemory, map[string]any{"repository_id": repoTestID, "version_id": memVerB})
	if result.IsError {
		t.Fatalf("unexpected tool error: %s", text)
	}
	if want := "a.md · v2 · human (Ada) · 2026-11-01\n\nold"; text != want {
		t.Errorf("text = %q, want %q", text, want)
	}
}

func TestReadMemory_Tombstone(t *testing.T) {
	body := `{"data":{"id":"` + memVerC + `","path":"a.md","version":4,"deleted":true,"author":"claude","user":null,"created_at":"2026-11-02T09:00:00Z","content":null}}`
	srv := codeAPIServer(t, "/api/v1/repositories/"+repoTestID+"/memories/versions/"+memVerC, nil, 200, body)
	useServerURL(t, srv.URL)

	result, text := callTool(t, handleReadMemory, map[string]any{"repository_id": repoTestID, "version_id": memVerC})
	if result.IsError {
		t.Fatalf("unexpected tool error: %s", text)
	}
	if want := "a.md was deleted at v4 (2026-11-02)."; !strings.Contains(text, want) {
		t.Errorf("text = %q, want it to contain %q", text, want)
	}
}

func TestReadMemory_Args(t *testing.T) {
	srv := codeAPIServer(t, "/unused", nil, 500, `{}`)
	useServerURL(t, srv.URL)

	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"no repository_id", map[string]any{"path": "a.md"}, ""},
		{"neither path nor version_id", map[string]any{"repository_id": repoTestID}, "exactly one of path or version_id"},
		{"both", map[string]any{"repository_id": repoTestID, "path": "a.md", "version_id": memVerA}, "exactly one of path or version_id"},
	}
	for _, tc := range cases {
		result, text := callTool(t, handleReadMemory, tc.args)
		if !result.IsError {
			t.Errorf("%s: want a tool error, got %q", tc.name, text)
		}
		if !strings.Contains(text, tc.want) {
			t.Errorf("%s: text = %q, want it to contain %q", tc.name, text, tc.want)
		}
	}
}
