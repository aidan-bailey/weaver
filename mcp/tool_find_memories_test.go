package main

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const (
	fmRepoWeaver = "f0000000-0000-0000-0000-000000000001"
	fmRepoLoom   = "f0000000-0000-0000-0000-000000000002"
	fmRepoFork   = "f0000000-0000-0000-0000-000000000003"
	fmVerA       = "f1000000-0000-0000-0000-000000000001"
	fmVerB       = "f1000000-0000-0000-0000-000000000002"
	fmVerC       = "f1000000-0000-0000-0000-000000000003"
	fmVerTomb    = "f1000000-0000-0000-0000-000000000004"
)

// serveMemoryRepos registers the repository list memory results are named
// from: weaver, loom, and with fork a second repository named weaver.
func serveMemoryRepos(api *fakeAPI, fork bool) {
	repos := []map[string]any{
		{"id": fmRepoWeaver, "name": "weaver", "full_name": "acme/weaver"},
		{"id": fmRepoLoom, "name": "loom", "full_name": "acme/loom"},
	}
	if fork {
		repos = append(repos, map[string]any{"id": fmRepoFork, "name": "weaver", "full_name": "other/weaver"})
	}
	api.data("GET /api/v1/repositories", repos)
}

// fmHit is a file hit of the memory search.
func fmHit(repoID, repoName, path, versionID string, version, current int) map[string]any {
	return map[string]any{
		"repository": map[string]any{"id": repoID, "name": repoName, "namespace_slug": "aidan"},
		"path":       path, "version_id": versionID, "version": version, "current_version": current,
		"status": "current", "author": "claude", "created_at": "2026-11-20T10:00:00Z", "deleted_at": nil, "snippet": "hit",
	}
}

// serveMemoryVersion answers one version of a memory file.
func serveMemoryVersion(api *fakeAPI, repoID, versionID, path string, version int, content string) {
	api.data("GET /api/v1/repositories/"+repoID+"/memories/versions/"+versionID, map[string]any{
		"id": versionID, "path": path, "version": version, "deleted": false, "author": "claude",
		"user": map[string]any{"id": "u1", "display_name": "Ada"}, "created_at": "2026-11-21T09:00:00Z", "content": content,
	})
}

func serveMemorySearch(api *fakeAPI, facts map[string]any, hits []map[string]any, truncated bool) {
	data := map[string]any{"results": hits, "truncated": truncated}
	if facts != nil {
		data["facts"] = facts
	}
	api.data("GET /api/v1/memories/search", data)
}

func TestFindMemories_SearchPrintsTheMatchingFilesInFull(t *testing.T) {
	api := newFakeAPI(t)
	serveMemoryRepos(api, false)
	serveMemorySearch(api, map[string]any{
		"mode": "hybrid", "truncated": false,
		"results": []map[string]any{{
			"id": "fact1", "kind": "decision", "fact": "Migrations run on startup", "valid": true, "current_in": []string{"a.md"},
			"repository": map[string]any{"id": fmRepoWeaver, "name": "weaver", "namespace_slug": "aidan"},
			"sources":    []map[string]any{{"path": "a.md", "version": 4, "version_id": fmVerA}},
		}},
	}, []map[string]any{
		fmHit(fmRepoWeaver, "weaver", "a.md", fmVerA, 4, 4),
		fmHit(fmRepoLoom, "loom", "b.md", fmVerB, 2, 5),
		fmHit(fmRepoWeaver, "weaver", "a.md", fmVerC, 3, 4),
	}, false)
	serveMemoryVersion(api, fmRepoWeaver, fmVerA, "a.md", 4, "# A\nBody of A.\n")
	serveMemoryVersion(api, fmRepoLoom, fmVerB, "b.md", 2, "# B\nBody of B.\n")

	text, isErr := runTool(t, handleFindMemories, map[string]any{"query": "migrations"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{
		"Facts (1) for \"migrations\":", "✓ valid · Migrations run on startup", "repository: weaver",
		"Files (3) for \"migrations\", best first:",
		"### 1. weaver · a.md · v4 (current) · claude · 2026-11-20\nversion_id: " + fmVerA + "\n\n# A\nBody of A.\n",
		"### 2. loom · b.md · v2 of 5 (superseded)", "# B\nBody of B.",
		"- 3. weaver · a.md · v3 of 4 (superseded) · version_id " + fmVerC + " (another version of a file above)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, fmRepoWeaver) || strings.Contains(text, fmRepoLoom) {
		t.Errorf("repositories must be named, not given by UUID:\n%s", text)
	}
	if strings.Index(text, "Body of A") > strings.Index(text, "Body of B") {
		t.Errorf("files must print best first:\n%s", text)
	}
	if n := len(api.sent("GET /api/v1/repositories/" + fmRepoWeaver + "/memories/versions/" + fmVerC)); n != 0 {
		t.Errorf("another version of a file shown in full was read")
	}
	if c := api.sent("GET /api/v1/memories/search"); len(c) != 1 || c[0].Query != "q=migrations" {
		t.Errorf("want one search with only q, got %v", c)
	}
}

func TestFindMemories_SearchOneRepositoryByName(t *testing.T) {
	api := newFakeAPI(t)
	serveMemoryRepos(api, false)
	serveMemorySearch(api, nil, []map[string]any{}, false)
	text, isErr := runTool(t, handleFindMemories, map[string]any{"query": "zzz", "repository": "acme/loom", "limit": 5})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	c := api.sent("GET /api/v1/memories/search")
	if len(c) != 1 || !strings.Contains(c[0].Query, "repository_id="+fmRepoLoom) || !strings.Contains(c[0].Query, "limit=5") {
		t.Errorf("want the repository's ID and the limit sent, got %v", c)
	}
	if !strings.Contains(text, `No memories match "zzz". Use distinctive keywords`) {
		t.Errorf("want the no-match message:\n%s", text)
	}
}

func TestFindMemories_SameNameIsGivenByFullName(t *testing.T) {
	api := newFakeAPI(t)
	serveMemoryRepos(api, true)
	serveMemorySearch(api, nil, []map[string]any{fmHit(fmRepoWeaver, "weaver", "a.md", fmVerA, 1, 1)}, true)
	serveMemoryVersion(api, fmRepoWeaver, fmVerA, "a.md", 1, "body")
	text, _ := runTool(t, handleFindMemories, map[string]any{"query": "x"})
	if !strings.Contains(text, "### 1. acme/weaver · a.md") {
		t.Errorf("a name two repositories share must be given in full:\n%s", text)
	}
	if !strings.Contains(text, "more matches: narrow the query or raise limit") {
		t.Errorf("a truncated search must say there is more:\n%s", text)
	}
}

func TestFindMemories_ManyLargeFilesStayUnderTheLimit(t *testing.T) {
	api := newFakeAPI(t)
	serveMemoryRepos(api, false)
	body := strings.Repeat("A line of a long memory file.\n", 300) // about 9 KB
	var hits []map[string]any
	for i := 1; i <= 12; i++ {
		ver := fmt.Sprintf("f2000000-0000-0000-0000-%012d", i)
		hits = append(hits, fmHit(fmRepoWeaver, "weaver", fmt.Sprintf("topic%02d.md", i), ver, 1, 1))
		serveMemoryVersion(api, fmRepoWeaver, ver, fmt.Sprintf("topic%02d.md", i), 1, body)
	}
	serveMemorySearch(api, nil, hits, false)
	text, isErr := runTool(t, handleFindMemories, map[string]any{"query": "long"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if len(text) > maxResultChars {
		t.Fatalf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	if !strings.Contains(text, "### 1. weaver · topic01.md") || !strings.Contains(text, "Not shown in full (") {
		t.Errorf("want the best files in full and the rest listed:\n%s", text[len(text)-2000:])
	}
	if !strings.Contains(text, `find_memories, e.g. {"repository":"weaver","version_ids":[`) {
		t.Errorf("want the call that reads the rest:\n%s", text[len(text)-800:])
	}
	for i := 1; i <= 12; i++ {
		if !strings.Contains(text, fmt.Sprintf("### %d. weaver", i)) && !strings.Contains(text, fmt.Sprintf("- %d. weaver", i)) {
			t.Errorf("file %d is neither shown nor listed", i)
		}
	}
}

func TestFindMemories_SearchFactsAndErrors(t *testing.T) {
	t.Run("catching up", func(t *testing.T) {
		api := newFakeAPI(t)
		serveMemorySearch(api, map[string]any{"mode": "catching_up", "results": []any{}, "truncated": false}, []map[string]any{}, false)
		text, _ := runTool(t, handleFindMemories, map[string]any{"query": "zzz"})
		if !strings.HasPrefix(text, "Facts for this repository are still being extracted") || !strings.Contains(text, "No memories match") {
			t.Errorf("unexpected result:\n%s", text)
		}
	})
	t.Run("facts only", func(t *testing.T) {
		api := newFakeAPI(t)
		serveMemoryRepos(api, false)
		serveMemorySearch(api, map[string]any{"mode": "keyword", "truncated": true, "results": []map[string]any{{
			"id": "f", "fact": "Postgres runs on 5432", "valid": false, "current_in": []string{},
			"repository":     map[string]any{"id": fmRepoLoom, "name": "loom", "namespace_slug": "aidan"},
			"invalidated_by": map[string]any{"path": "db.md", "version": 2, "version_id": fmVerB},
			"replaced_by":    []map[string]any{{"id": "g", "fact": "Postgres runs on 5433"}},
		}}}, []map[string]any{}, false)
		text, _ := runTool(t, handleFindMemories, map[string]any{"query": "postgres"})
		for _, want := range []string{"matched by keyword only", "✗ no longer valid · Postgres runs on 5432", "replaced by: Postgres runs on 5433 (db.md v2)",
			"historical · repository: loom", "More facts exist"} {
			if !strings.Contains(text, want) {
				t.Errorf("result lacks %q:\n%s", want, text)
			}
		}
		if strings.Contains(text, "No memories match") || strings.Contains(text, "Files (") {
			t.Errorf("facts alone: no file section expected:\n%s", text)
		}
	})
	t.Run("a hit that cannot be read is listed with why", func(t *testing.T) {
		api := newFakeAPI(t)
		serveMemoryRepos(api, false)
		serveMemorySearch(api, nil, []map[string]any{fmHit(fmRepoWeaver, "weaver", "a.md", fmVerA, 1, 1)}, false)
		api.fails("GET /api/v1/repositories/"+fmRepoWeaver+"/memories/versions/"+fmVerA, http.StatusNotFound, "version not found")
		text, isErr := runTool(t, handleFindMemories, map[string]any{"query": "x"})
		if isErr || !strings.Contains(text, "- 1. weaver · a.md · v1 (current) · version_id "+fmVerA+" (could not be read: version not found") {
			t.Errorf("want the hit listed with the API's message, got %v:\n%s", isErr, text)
		}
	})
	t.Run("the search fails", func(t *testing.T) {
		api := newFakeAPI(t)
		api.fails("GET /api/v1/memories/search", http.StatusBadRequest, "query too long")
		text, isErr := runTool(t, handleFindMemories, map[string]any{"query": "x"})
		if !isErr || !strings.Contains(text, "searching memories: query too long") {
			t.Errorf("want an error result with the API's message, got %v: %s", isErr, text)
		}
	})
}

func TestFindMemories_ReadPathsAndVersions(t *testing.T) {
	api := newFakeAPI(t)
	serveMemoryRepos(api, false)
	// The reply of GET memories/file as the API writes it
	// (memoryVersionContentJSON, api/internal/handler/memory.go): a version,
	// so its ID is "id" and its date "created_at".
	api.data("GET /api/v1/repositories/"+fmRepoWeaver+"/memories/file", map[string]any{
		"id": fmVerA, "path": "a.md", "version": 3, "deleted": false, "content_hash": "abc", "author": "claude", "user": nil,
		"created_at": "2026-12-03T17:00:00Z", "content": "# A\nbody\n",
	})
	serveMemoryVersion(api, fmRepoWeaver, fmVerB, "b.md", 2, "old body")
	api.data("GET /api/v1/repositories/"+fmRepoWeaver+"/memories/versions/"+fmVerTomb, map[string]any{
		"id": fmVerTomb, "path": "c.md", "version": 4, "deleted": true, "author": "claude", "user": nil, "created_at": "2026-11-02T09:00:00Z", "content": nil,
	})
	api.fails("GET /api/v1/repositories/"+fmRepoWeaver+"/memories/versions/"+fmVerC, http.StatusNotFound, "version not found")

	text, isErr := runTool(t, handleFindMemories, map[string]any{"repository": "weaver", "paths": []string{"a.md"}, "version_ids": []string{fmVerB, fmVerTomb, fmVerC}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{
		"## a.md · v3 · claude · 2026-12-03\nversion_id: " + fmVerA + "\n\n# A\nbody\n",
		"## b.md · v2 · claude (Ada) · 2026-11-21", "old body",
		"c.md was deleted at v4 (2026-11-02).",
		"## " + fmVerC + "\n\nFAILED: version not found",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if c := api.sent("GET /api/v1/repositories/" + fmRepoWeaver + "/memories/file"); len(c) != 1 || c[0].Query != "path=a.md" {
		t.Errorf("want the file read by path, got %v", c)
	}

	text, isErr = runTool(t, handleFindMemories, map[string]any{"repository": "weaver", "version_ids": []string{fmVerC}})
	if !isErr || !strings.Contains(text, "version not found") {
		t.Errorf("nothing readable: want an error result, got %v: %s", isErr, text)
	}
}

func TestFindMemories_ReadFileOverTheLimit(t *testing.T) {
	api := newFakeAPI(t)
	serveMemoryRepos(api, false)
	var big strings.Builder
	for i := 1; i <= 1500; i++ {
		fmt.Fprintf(&big, "line %d of a very large memory file.\n", i)
	}
	serveMemoryVersion(api, fmRepoWeaver, fmVerA, "big.md", 1, big.String())
	serveMemoryVersion(api, fmRepoWeaver, fmVerB, "small.md", 1, "small body")
	text, isErr := runTool(t, handleFindMemories, map[string]any{"repository": "weaver", "version_ids": []string{fmVerA, fmVerB}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if len(text) > maxResultChars {
		t.Fatalf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	// The cut names the next line, and the trailer gives the call that reads on.
	m := regexp.MustCompile(`\[Cut at the size limit, before line (\d+)\.\]`).FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("no cut note:\n%s", text[len(text)-800:])
	}
	next, _ := strconv.Atoi(m[1])
	for _, want := range []string{
		fmt.Sprintf("line %d of a very large memory file.\n[Cut", next-1),
		fmt.Sprintf(`the rest of %s: find_memories {"repository":"weaver","start_line":%d,"version_ids":["%s"]}`, fmVerA, next, fmVerA),
		`1 files that did not fit: find_memories {"repository":"weaver","version_ids":["` + fmVerB + `"]}`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text[len(text)-800:])
		}
	}
	if strings.Contains(text, fmt.Sprintf("line %d of", next)) || strings.Contains(text, "small body") {
		t.Errorf("nothing past the cut may be printed")
	}

	// Reading on starts at exactly that line and reaches the end.
	text, isErr = runTool(t, handleFindMemories, map[string]any{"repository": "weaver", "version_ids": []string{fmVerA}, "start_line": next})
	if isErr || !strings.Contains(text, fmt.Sprintf("from line %d of 1500\n\nline %d of a very", next, next)) ||
		!strings.Contains(text, "line 1500 of") || strings.Contains(text, fmt.Sprintf("line %d of a very", next-1)) || strings.Contains(text, "[Cut") {
		t.Errorf("continuation from line %d (error %v):\n%.300s", next, isErr, text)
	}
	// Past the end says so.
	text, _ = runTool(t, handleFindMemories, map[string]any{"repository": "weaver", "version_ids": []string{fmVerA}, "start_line": 1501})
	if !strings.Contains(text, "The file has 1500 lines") {
		t.Errorf("past the end: %s", text)
	}
}

func TestFindMemories_BadArguments(t *testing.T) {
	api := newFakeAPI(t)
	for name, args := range map[string]map[string]any{
		"nothing":              {},
		"query and paths":      {"query": "x", "repository": "weaver", "paths": []string{"a.md"}},
		"paths, no repository": {"paths": []string{"a.md"}},
		"limit 51":             {"query": "x", "limit": 51},
		"start_line in search": {"query": "x", "start_line": 5},
		"wrong type":           {"query": 3},
	} {
		if text, isErr := runTool(t, handleFindMemories, args); !isErr {
			t.Errorf("%s: want an error result, got %s", name, text)
		}
	}
	if reqs := api.requests(); len(reqs) != 0 {
		t.Errorf("bad arguments made requests: %v", reqs)
	}
	serveMemoryRepos(api, false)
	if text, isErr := runTool(t, handleFindMemories, map[string]any{"query": "x", "repository": "wevaer"}); !isErr || !strings.Contains(text, "acme/weaver") {
		t.Errorf("an unknown repository: want an error with the candidates, got %v: %s", isErr, text)
	}
}
