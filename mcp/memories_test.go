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

const (
	memFactInvalid = "cccccccc-0000-0000-0000-000000000001"
	memFactValid   = "cccccccc-0000-0000-0000-000000000002"
	memFactNew     = "cccccccc-0000-0000-0000-000000000003"
)

func factSource(path string, version int, versionID string) string {
	return `{"path":"` + path + `","version":` + strconv.Itoa(version) + `,"version_id":"` + versionID + `"}`
}

// factHit is one entry of the API's facts.results; invalidatedBy, replacedBy
// and currentIn are already JSON; sources is comma-joined objects.
func factHit(id, fact string, valid bool, currentIn, invalidatedBy, replacedBy, sources string) string {
	return `{"id":"` + id + `","kind":"decision","fact":"` + fact + `","valid":` + strconv.FormatBool(valid) + `,` +
		`"current_in":` + currentIn + `,"repository":{"id":"` + memRepoWeaver + `","name":"weaver","namespace_slug":"aidan"},` +
		`"invalidated_by":` + invalidatedBy + `,"replaced_by":` + replacedBy + `,"sources":[` + sources + `]}`
}

func factsBody(mode, facts string, factsTruncated bool, files []string, filesTruncated bool) string {
	return `{"data":{"facts":{"mode":"` + mode + `","results":[` + facts + `],"truncated":` + strconv.FormatBool(factsTruncated) + `},` +
		`"results":[` + strings.Join(files, ",") + `],"truncated":` + strconv.FormatBool(filesTruncated) + `}}`
}

func searchMemoriesText(t *testing.T, body, query string) string {
	t.Helper()
	srv := codeAPIServer(t, "/api/v1/memories/search", map[string]string{"q": query}, 200, body)
	useServerURL(t, srv.URL)
	result, text := callTool(t, handleSearchMemories, map[string]any{"query": query})
	if result.IsError {
		t.Fatalf("unexpected tool error: %s", text)
	}
	return text
}

func oneFileHit() string {
	return memoryHit(memRepoWeaver, "weaver", "aidan", "db-setup.md", memVerA, 1, 1, "current", "claude", "2026-11-20T10:00:00Z", "", "hit")
}

func TestSearchMemories_FactsSection(t *testing.T) {
	invalid := factHit(memFactInvalid, "Postgres runs on 5432", false, `[]`,
		factSource("db-setup.md", 2, memVerB),
		`[{"id":"`+memFactNew+`","fact":"Postgres runs on 5433"}]`,
		factSource("db-setup.md", 1, memVerA)+","+factSource("notes.md", 3, memVerC))
	valid := factHit(memFactValid, "Migrations run on startup", true, `["main","dev"]`, `null`, `[]`,
		factSource("migrations.md", 4, memVerA))
	body := factsBody("hybrid", invalid+","+valid, false, []string{oneFileHit()}, false)

	text := searchMemoriesText(t, body, "postgres port")
	for _, want := range []string{
		"Facts (2) for \"postgres port\":\n",
		"1. ✗ no longer valid · Postgres runs on 5432\n",
		"   replaced by: Postgres runs on 5433 (db-setup.md v2)\n",
		"   aidan/weaver · historical · repository_id: " + memRepoWeaver + "\n",
		"   stated in: db-setup.md v1 (version_id: " + memVerA + "), notes.md v3 (version_id: " + memVerC + ")\n",
		"2. ✓ valid · Migrations run on startup\n",
		"   aidan/weaver · current in main, dev · repository_id: " + memRepoWeaver + "\n",
		"   stated in: migrations.md v4 (version_id: " + memVerA + ")\n",
		"\nFiles (1) for \"postgres port\":\n",
		"1. aidan/weaver · db-setup.md · v1 (current) · claude · 2026-11-20",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "Facts (2)") > strings.Index(text, "Files (1)") {
		t.Errorf("facts must come before files:\n%s", text)
	}
	if strings.Contains(text, "Found 1 memory") {
		t.Errorf("files heading should replace the Found line when facts are shown:\n%s", text)
	}
}

func TestSearchMemories_FactsKeywordNote(t *testing.T) {
	fact := factHit(memFactValid, "Migrations run on startup", true, `["main"]`, `null`, `[]`, factSource("migrations.md", 4, memVerA))
	text := searchMemoriesText(t, factsBody("keyword", fact, false, nil, false), "migrations")
	want := "Facts (1) for \"migrations\":\n   (matched by keyword only: meaning search is unavailable right now)\n1. "
	if !strings.Contains(text, want) {
		t.Errorf("output missing %q:\n%s", want, text)
	}
}

func TestSearchMemories_FactsCatchingUp(t *testing.T) {
	text := searchMemoriesText(t, factsBody("catching_up", "", false, []string{oneFileHit()}, false), "hit")
	if !strings.HasPrefix(text, "Facts for this repository are still being extracted; showing file matches only.\n\n") {
		t.Errorf("output does not start with the catching-up line:\n%s", text)
	}
	if !strings.Contains(text, `Found 1 memory for "hit":`) {
		t.Errorf("output missing today's file output:\n%s", text)
	}
	if strings.Contains(text, "Facts (") {
		t.Errorf("no facts section expected:\n%s", text)
	}
}

func TestSearchMemories_FactsCatchingUpNoFiles(t *testing.T) {
	text := searchMemoriesText(t, factsBody("catching_up", "", false, nil, false), "zzz")
	want := "Facts for this repository are still being extracted; showing file matches only.\n\n" +
		"No memories match \"zzz\". Use distinctive keywords; common words are ignored.\n"
	if text != want {
		t.Errorf("output = %q, want %q", text, want)
	}
}

func todaysThreeHitBody(extra string) (string, string) {
	hits := []string{
		memoryHit(memRepoWeaver, "weaver", "aidan", "feedback/migrations.md", memVerA, 4, 4, "current", "claude", "2026-11-20T10:00:00Z", "", `never edit\n  a shipped **migration**`),
		memoryHit(memRepoLoom, "loom", "aidan", "project_db.md", memVerB, 2, 5, "superseded", "human", "2026-10-02T09:00:00Z", "", `rollback plan`),
		memoryHit(memRepoWeaver, "weaver", "aidan", "old_notes.md", memVerC, 3, 4, "deleted", "claude", "2026-09-14T12:00:00Z", "2026-11-01T08:00:00Z", `old`),
	}
	return `{"data":` + extra + `"results":[` + strings.Join(hits, ",") + `],"truncated":false}}`, "migration rollback"
}

func TestSearchMemories_FactsOffIsTodaysOutput(t *testing.T) {
	plain, q := todaysThreeHitBody(`{`)
	want := searchMemoriesText(t, plain, q)
	withOff, _ := todaysThreeHitBody(`{"facts":{"mode":"off","results":[],"truncated":false},`)
	got := searchMemoriesText(t, withOff, q)
	if got != want {
		t.Errorf("mode off changed the output:\n got: %q\nwant: %q", got, want)
	}
	if !strings.HasPrefix(got, `Found 3 memories for "migration rollback":`) || strings.Contains(got, "Facts") {
		t.Errorf("unexpected output:\n%s", got)
	}
}

func TestSearchMemories_NoFactsFieldIsTodaysOutput(t *testing.T) {
	body, q := todaysThreeHitBody(`{`)
	got := searchMemoriesText(t, body, q)
	if !strings.HasPrefix(got, `Found 3 memories for "migration rollback":`) || strings.Contains(got, "Facts") || strings.Contains(got, "Files (") {
		t.Errorf("unexpected output:\n%s", got)
	}
}

func TestSearchMemories_FactsOnlyNoFiles(t *testing.T) {
	fact := factHit(memFactValid, "Migrations run on startup", true, `["main"]`, `null`, `[]`, factSource("migrations.md", 4, memVerA))
	text := searchMemoriesText(t, factsBody("hybrid", fact, false, nil, false), "migrations")
	if !strings.Contains(text, "Facts (1) for \"migrations\":") {
		t.Errorf("missing facts section:\n%s", text)
	}
	if strings.Contains(text, "No memories match") || strings.Contains(text, "Files (") {
		t.Errorf("no file section expected:\n%s", text)
	}
}

func TestSearchMemories_ContradictedWithoutReplacement(t *testing.T) {
	fact := factHit(memFactInvalid, "Postgres runs on 5432", false, `[]`, factSource("db-setup.md", 1, memVerA), `[]`, factSource("notes.md", 3, memVerC))
	text := searchMemoriesText(t, factsBody("hybrid", fact, false, nil, false), "postgres")
	if !strings.Contains(text, "   contradicted by db-setup.md v1\n") {
		t.Errorf("output missing the contradicted line:\n%s", text)
	}
	if strings.Contains(text, "replaced by") {
		t.Errorf("no replaced-by line expected:\n%s", text)
	}
}

func TestSearchMemories_FactSourcesCapped(t *testing.T) {
	var sources []string
	for i := 1; i <= 5; i++ {
		sources = append(sources, factSource("s"+strconv.Itoa(i)+".md", i, memVerA))
	}
	fact := factHit(memFactValid, "Migrations run on startup", true, `["main"]`, `null`, `[]`, strings.Join(sources, ","))
	text := searchMemoriesText(t, factsBody("hybrid", fact, false, nil, false), "migrations")
	want := "   stated in: s3.md v3 (version_id: " + memVerA + "), s4.md v4 (version_id: " + memVerA + "), s5.md v5 (version_id: " + memVerA + ") · and 2 more\n"
	if !strings.Contains(text, want) {
		t.Errorf("output missing %q:\n%s", want, text)
	}
	if strings.Contains(text, "s2.md") {
		t.Errorf("only the last three sources should be listed:\n%s", text)
	}
}

func TestSearchMemories_FactsTruncated(t *testing.T) {
	fact := factHit(memFactValid, "Migrations run on startup", true, `["main"]`, `null`, `[]`, factSource("migrations.md", 4, memVerA))
	text := searchMemoriesText(t, factsBody("hybrid", fact, true, nil, false), "migrations")
	if !strings.Contains(text, "More facts exist; narrow the query or raise limit (max 50).\n") {
		t.Errorf("output missing the facts truncation line:\n%s", text)
	}
}

func TestSearchMemories_ValidFactWithoutCurrentInIsHistorical(t *testing.T) {
	fact := factHit(memFactValid, "Migrations run on startup", true, `[]`, `null`, `[]`, factSource("migrations.md", 4, memVerA))
	text := searchMemoriesText(t, factsBody("hybrid", fact, false, nil, false), "migrations")
	if !strings.Contains(text, "· historical ·") {
		t.Errorf("output missing the historical location:\n%s", text)
	}
	if strings.Contains(text, "current in") {
		t.Errorf("a fact in no file must not say current in:\n%s", text)
	}
}

func TestSearchMemories_InvalidFactStillCurrent(t *testing.T) {
	fact := factHit(memFactInvalid, "Postgres runs on 5432", false, `["a.md"]`, factSource("db-setup.md", 2, memVerB), `[]`, factSource("a.md", 1, memVerA))
	text := searchMemoriesText(t, factsBody("hybrid", fact, false, nil, false), "postgres")
	if !strings.Contains(text, "· current in a.md ·") {
		t.Errorf("output missing the live location:\n%s", text)
	}
	if strings.Contains(text, "historical") {
		t.Errorf("a fact a live file still states is not historical:\n%s", text)
	}
}

func TestSearchMemories_InvalidWithoutInvalidatorOrReplacement(t *testing.T) {
	fact := factHit(memFactInvalid, "Postgres runs on 5432", false, `[]`, `null`, `[]`, factSource("a.md", 1, memVerA))
	text := searchMemoriesText(t, factsBody("hybrid", fact, false, nil, false), "postgres")
	if !strings.Contains(text, "1. ✗ no longer valid · Postgres runs on 5432\n") {
		t.Errorf("output missing the fact:\n%s", text)
	}
	if strings.Contains(text, "replaced by") || strings.Contains(text, "contradicted by") {
		t.Errorf("no replaced-by or contradicted-by line expected:\n%s", text)
	}
}
