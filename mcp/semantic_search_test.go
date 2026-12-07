package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/server"
)

// searchHit is one result in a /api/v1/search fixture.
type searchHit map[string]any

func workItemHit(id, key string, number int, status string, score float64, snippet, link string) searchHit {
	return searchHit{"entity_type": "work_item", "entity_id": id, "project_key": key, "item_number": number,
		"namespace_slug": "acme", "status": status, "score": score, "snippet": snippet, "url": link}
}

// searchFixture is a /api/v1/search response body.
type searchFixture struct {
	fts               []searchHit
	semantic          []searchHit
	semanticAvailable bool
	semanticStatus    string
	status            int    // 0 means 200
	errorBody         string // sent instead of data when status >= 400
}

// searchServer answers /api/v1/search with the fixture and records each
// request's query string.
func searchServer(t *testing.T, f searchFixture) *[]url.Values {
	t.Helper()
	var seen []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search" {
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		seen = append(seen, r.URL.Query())
		w.Header().Set("Content-Type", "application/json")
		if f.status >= 400 {
			w.WriteHeader(f.status)
			fmt.Fprint(w, f.errorBody)
			return
		}
		status := f.semanticStatus
		if status == "" {
			status = "complete"
		}
		orEmpty := func(h []searchHit) []searchHit {
			if h == nil {
				return []searchHit{}
			}
			return h
		}
		body := map[string]any{"data": map[string]any{
			"query": r.URL.Query().Get("q"),
			"fts":   map[string]any{"results": orEmpty(f.fts), "total": len(f.fts)},
			"semantic": map[string]any{"results": orEmpty(f.semantic), "total": len(f.semantic),
				"available": f.semanticAvailable, "status": status},
		}}
		json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	useServerURL(t, srv.URL)
	return &seen
}

func runSemanticSearch(t *testing.T, args map[string]any) (string, bool) {
	t.Helper()
	result, err := handleSemanticSearch(context.Background(), toolRequest(args))
	if err != nil {
		t.Fatalf("handler returned error: %v", err)
	}
	return resultText(t, result), result.IsError
}

// section returns the text after the first occurrence of heading, or "" when
// heading is absent.
func section(text, heading string) string {
	i := strings.Index(text, heading)
	if i < 0 {
		return ""
	}
	return text[i+len(heading):]
}

func TestSemanticSearch_BothSections(t *testing.T) {
	searchServer(t, searchFixture{
		semanticAvailable: true,
		semantic: []searchHit{
			workItemHit("w1", "TF", 5, "in_progress", 0.8123, "Login fails on Safari", "https://w.example.com/acme/projects/TF/items/5"),
			{"entity_type": "comment", "entity_id": "c1", "project_key": "TF", "item_number": 5, "score": 0.7,
				"snippet": "Repro: sign in twice", "url": "https://w.example.com/acme/projects/TF/items/5?tab=comments&highlight=c1"},
		},
		fts: []searchHit{
			workItemHit("w1", "TF", 5, "in_progress", 0.1, "Login fails on Safari", "https://w.example.com/acme/projects/TF/items/5"),
			{"entity_type": "milestone", "entity_id": "m1", "project_key": "TF", "score": 0.1,
				"snippet": "Login revamp", "url": "https://w.example.com/acme/projects/TF/milestones/m1"},
		},
	})

	text, isErr := runSemanticSearch(t, map[string]any{"query": "login"})
	if isErr {
		t.Fatalf("unexpected error: %s", text)
	}
	for _, want := range []string{
		`Semantic matches for "login" (2):`,
		"1. TF-5 · in_progress · score 0.81",
		"   Login fails on Safari",
		"   https://w.example.com/acme/projects/TF/items/5\n",
		"2. comment on TF-5 · score 0.70",
		"Keyword matches the semantic search missed (1):",
		"1. milestone in TF\n",
		"   https://w.example.com/acme/projects/TF/milestones/m1",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
	if kw := section(text, "Keyword matches the semantic search missed (1):"); strings.Contains(kw, "TF-5") {
		t.Errorf("keyword section repeats a semantic hit:\n%s", kw)
	}
}

func TestSemanticSearch_SemanticEmptyKeywordHits(t *testing.T) {
	searchServer(t, searchFixture{
		semanticAvailable: true,
		fts:               []searchHit{workItemHit("w1", "TF", 5, "todo", 0.1, "Login", "u")},
	})
	text, _ := runSemanticSearch(t, map[string]any{"query": "TF-5"})
	if !strings.Contains(text, `No semantic matches for "TF-5".`) || !strings.Contains(text, "Keyword matches the semantic search missed (1):") {
		t.Errorf("unexpected output:\n%s", text)
	}
}

func TestSemanticSearch_FallbackTurnedOff(t *testing.T) {
	searchServer(t, searchFixture{
		semanticAvailable: false,
		fts:               []searchHit{workItemHit("w1", "TF", 5, "todo", 0.1, "Login", "u")},
	})
	text, isErr := runSemanticSearch(t, map[string]any{"query": "login"})
	if isErr {
		t.Fatalf("unexpected error: %s", text)
	}
	for _, want := range []string{
		`Semantic search is turned off, so these are keyword matches for "login" (1):`,
		"1. TF-5 · todo\n",
		"Keyword search can't find projects, comments or attachments.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "score") {
		t.Errorf("keyword hits must not show a score:\n%s", text)
	}
}

func TestSemanticSearch_FallbackError(t *testing.T) {
	for _, tc := range []struct {
		types   string
		wantMsg string // "" means no can't-find line
	}{
		{"work_item,comment", "Keyword search can't find comments."},
		{"work_item", ""},
		{"project,attachment", "Keyword search can't find projects or attachments."},
	} {
		t.Run(tc.types, func(t *testing.T) {
			searchServer(t, searchFixture{
				semanticAvailable: true,
				semanticStatus:    "error",
				fts:               []searchHit{workItemHit("w1", "TF", 5, "todo", 0.1, "Login", "u")},
			})
			text, _ := runSemanticSearch(t, map[string]any{"query": "login", "entity_types": tc.types})
			if !strings.Contains(text, `Semantic search is unavailable right now, so these are keyword matches for "login" (1):`) {
				t.Errorf("unexpected header:\n%s", text)
			}
			if tc.wantMsg == "" {
				if strings.Contains(text, "can't find") {
					t.Errorf("unexpected can't-find line:\n%s", text)
				}
			} else if !strings.Contains(text, tc.wantMsg) {
				t.Errorf("output missing %q:\n%s", tc.wantMsg, text)
			}
		})
	}
}

func TestSemanticSearch_FallbackNoHits(t *testing.T) {
	searchServer(t, searchFixture{semanticAvailable: false})
	text, _ := runSemanticSearch(t, map[string]any{"query": "zzz"})
	if !strings.Contains(text, `Semantic search is turned off, and keyword search found no matches for "zzz".`) {
		t.Errorf("unexpected output:\n%s", text)
	}
}

func TestSemanticSearch_NoResults(t *testing.T) {
	searchServer(t, searchFixture{semanticAvailable: true})
	text, isErr := runSemanticSearch(t, map[string]any{"query": "x"})
	if isErr || strings.TrimSpace(text) != `No results for "x".` {
		t.Errorf("unexpected output (error=%v):\n%s", isErr, text)
	}
}

func TestSemanticSearch_ForwardsFilters(t *testing.T) {
	seen := searchServer(t, searchFixture{semanticAvailable: true})
	runSemanticSearch(t, map[string]any{"query": "login", "entity_types": "work_item", "project": "TF", "namespace": "acme", "limit": float64(5)})
	if len(*seen) != 1 {
		t.Fatalf("expected one request, got %d", len(*seen))
	}
	q := (*seen)[0]
	for k, want := range map[string]string{"q": "login", "entity_type": "work_item", "project": "TF", "namespace": "acme", "limit": "5"} {
		if got := q.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}

	// No filters: everything the user can see, whatever namespace the session
	// has selected (useServerURL pins activeNamespace to "default").
	seen = searchServer(t, searchFixture{semanticAvailable: true})
	runSemanticSearch(t, map[string]any{"query": "login"})
	q = (*seen)[0]
	if q.Get("limit") != "10" {
		t.Errorf("limit = %q, want 10", q.Get("limit"))
	}
	for _, k := range []string{"namespace", "project", "entity_type"} {
		if q.Has(k) {
			t.Errorf("unexpected %s=%q", k, q.Get(k))
		}
	}
}

func TestSemanticSearch_NamespaceDMapsToDefault(t *testing.T) {
	seen := searchServer(t, searchFixture{semanticAvailable: true})
	runSemanticSearch(t, map[string]any{"query": "login", "namespace": " d "})
	if got := (*seen)[0].Get("namespace"); got != "default" {
		t.Errorf("namespace = %q, want default", got)
	}
}

func TestSemanticSearch_RequiresQuery(t *testing.T) {
	seen := searchServer(t, searchFixture{semanticAvailable: true})
	text, isErr := runSemanticSearch(t, map[string]any{"query": "   "})
	if !isErr || !strings.Contains(text, "query is required") {
		t.Errorf("expected a query-required error, got (error=%v) %s", isErr, text)
	}
	if len(*seen) != 0 {
		t.Errorf("expected no request, got %d", len(*seen))
	}
}

func TestSemanticSearch_EntityTypes(t *testing.T) {
	seen := searchServer(t, searchFixture{semanticAvailable: true})
	runSemanticSearch(t, map[string]any{"query": "login", "entity_types": " Work_Item, comment ,"})
	if got := (*seen)[0].Get("entity_type"); got != "work_item,comment" {
		t.Errorf("entity_type = %q, want work_item,comment", got)
	}

	seen = searchServer(t, searchFixture{semanticAvailable: true})
	text, isErr := runSemanticSearch(t, map[string]any{"query": "login", "entity_types": "ticket"})
	if !isErr || !strings.Contains(text, `Unknown entity type "ticket". Use one of: work_item, project, milestone, queue, team, comment, attachment.`) {
		t.Errorf("expected an unknown-type error, got (error=%v) %s", isErr, text)
	}
	if len(*seen) != 0 {
		t.Errorf("expected no request, got %d", len(*seen))
	}
}

func TestSemanticSearch_SnippetCollapsedAndTruncated(t *testing.T) {
	searchServer(t, searchFixture{
		semanticAvailable: true,
		semantic: []searchHit{
			workItemHit("w1", "TF", 1, "", 0.9, "line one\n\n  line two", "u1"),
			workItemHit("w2", "TF", 2, "", 0.8, strings.Repeat("é", 300), "u2"),
		},
	})
	text, _ := runSemanticSearch(t, map[string]any{"query": "x"})
	if !strings.Contains(text, "\n   line one line two\n") {
		t.Errorf("snippet not collapsed:\n%s", text)
	}
	if !strings.Contains(text, "\n   "+strings.Repeat("é", 200)+"…\n") || strings.Contains(text, strings.Repeat("é", 201)) {
		t.Errorf("snippet not cut at 200 runes:\n%s", text)
	}
}

func TestSemanticSearch_SectionsCappedAtLimit(t *testing.T) {
	var hits []searchHit
	for i := 1; i <= 6; i++ {
		hits = append(hits, workItemHit(fmt.Sprintf("w%d", i), "TF", i, "todo", 0.1, "hit", "u"))
	}
	searchServer(t, searchFixture{semanticAvailable: false, fts: hits})
	text, _ := runSemanticSearch(t, map[string]any{"query": "x", "limit": float64(2)})
	if !strings.Contains(text, "\n1. TF-1") || !strings.Contains(text, "\n2. TF-2") || strings.Contains(text, "\n3. ") {
		t.Errorf("expected exactly two results:\n%s", text)
	}
	if !strings.Contains(text, "keyword matches for \"x\" (2):") {
		t.Errorf("expected the header to count the shown results:\n%s", text)
	}

	seen := searchServer(t, searchFixture{semanticAvailable: true})
	runSemanticSearch(t, map[string]any{"query": "x", "limit": float64(500)})
	if got := (*seen)[0].Get("limit"); got != "100" {
		t.Errorf("limit = %q, want 100", got)
	}
}

func TestSemanticSearch_NoURLLine(t *testing.T) {
	searchServer(t, searchFixture{
		semanticAvailable: true,
		semantic: []searchHit{
			{"entity_type": "project", "entity_id": "p1", "score": 0.9, "snippet": "Global thing"},
			workItemHit("w2", "TF", 2, "", 0.8, "Second", "https://w.example.com/acme/projects/TF/items/2"),
		},
	})
	text, _ := runSemanticSearch(t, map[string]any{"query": "x"})
	first := section(text, "1. ")
	first = first[:strings.Index(first, "\n2. ")]
	for _, line := range strings.Split(first, "\n")[1:] {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "   http") {
			t.Errorf("unexpected line %q in a result without a url:\n%s", line, text)
		}
	}
}

func TestSemanticSearch_APIError(t *testing.T) {
	searchServer(t, searchFixture{
		status:    http.StatusForbidden,
		errorBody: `{"error":{"code":"FORBIDDEN","message":"namespace not found or not accessible"}}`,
	})
	text, isErr := runSemanticSearch(t, map[string]any{"query": "x", "namespace": "secret"})
	if !isErr || !strings.Contains(text, "Search failed:") || !strings.Contains(text, "namespace not found or not accessible") {
		t.Errorf("expected the API error, got (error=%v) %s", isErr, text)
	}
}

// Only Weaver's assistant gets semantic_search: the runner sets
// WEAVER_ASSISTANT=1, and every other client (Claude Code sessions, loom
// agents, the MCPB bundle) runs the server without it.
func TestNewServer_SemanticSearchOnlyForAssistant(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "WEAVER_ASSISTANT" {
				return v
			}
			return ""
		}
	}
	external := newServer(env(""))
	assistant := newServer(env("1"))
	other := newServer(env("true"))

	if external.GetTool("semantic_search") != nil {
		t.Error("external clients must not get semantic_search")
	}
	if assistant.GetTool("semantic_search") == nil {
		t.Error("the assistant must get semantic_search")
	}
	if other.GetTool("semantic_search") != nil {
		t.Error(`only WEAVER_ASSISTANT=1 enables semantic_search, not "true"`)
	}
	for name, s := range map[string]interface {
		GetTool(string) *server.ServerTool
	}{"external": external, "assistant": assistant, "other": other} {
		if s.GetTool("get_work_item") == nil {
			t.Errorf("%s server misses get_work_item", name)
		}
	}
	if got, want := len(assistant.ListTools()), len(external.ListTools())+1; got != want {
		t.Errorf("assistant server has %d tools, want %d", got, want)
	}
}

// The endpoint rejects a query over 200 bytes with an opaque 500, so the tool
// refuses it first with a message the assistant can act on.
func TestSemanticSearch_QueryTooLong(t *testing.T) {
	for _, tc := range []struct {
		name  string
		query string
	}{
		{"ascii", strings.Repeat("a", 201)},
		{"multibyte counts bytes", strings.Repeat("é", 101)}, // 202 bytes
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen := searchServer(t, searchFixture{semanticAvailable: true})
			text, isErr := runSemanticSearch(t, map[string]any{"query": tc.query})
			if !isErr || !strings.Contains(text, "query is too long") || !strings.Contains(text, "at most 200") {
				t.Errorf("expected a too-long error, got (error=%v) %s", isErr, text)
			}
			if len(*seen) != 0 {
				t.Errorf("expected no request, got %d", len(*seen))
			}
		})
	}

	seen := searchServer(t, searchFixture{semanticAvailable: true})
	if _, isErr := runSemanticSearch(t, map[string]any{"query": strings.Repeat("a", 200)}); isErr || len(*seen) != 1 {
		t.Errorf("a 200-byte query must be sent (error=%v, requests=%d)", isErr, len(*seen))
	}
}

// Project keys repeat across namespaces and `project` alone takes the first
// match, so the tool tells the assistant to pass namespace with it.
func TestSemanticSearchTool_ProjectNeedsNamespaceHint(t *testing.T) {
	props := semanticSearchTool().InputSchema.Properties
	desc, _ := props["project"].(map[string]any)["description"].(string)
	if !strings.Contains(desc, "pass namespace too") {
		t.Errorf("project description %q does not tell the assistant to pass namespace", desc)
	}
	query, _ := props["query"].(map[string]any)["description"].(string)
	if !strings.Contains(query, "200 bytes") {
		t.Errorf("query description %q does not state the length limit", query)
	}
}

// The endpoint lists keyword hits grouped by source (work items, then teams,
// queues, milestones), so capping that list would drop every other type
// whenever `limit` work items match. Keyword hits are interleaved by type first.
func TestSemanticSearch_KeywordHitsInterleavedByType(t *testing.T) {
	fts := []searchHit{
		workItemHit("w1", "TF", 1, "todo", 0.1, "Q3 release", "u"),
		workItemHit("w2", "TF", 2, "todo", 0.1, "Q3 release", "u"),
		workItemHit("w3", "TF", 3, "todo", 0.1, "Q3 release", "u"),
		workItemHit("w4", "TF", 4, "todo", 0.1, "Q3 release", "u"),
		{"entity_type": "team", "entity_id": "t1", "project_key": "TF", "snippet": "Q3 release crew", "url": "u"},
		{"entity_type": "milestone", "entity_id": "m1", "project_key": "TF", "snippet": "Q3 release", "url": "u"},
	}
	for _, tc := range []struct {
		name     string
		semantic bool
		heading  string
	}{
		{"fallback", false, `keyword matches for "q3" (3):`},
		{"missed by semantic", true, "Keyword matches the semantic search missed (3):"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			searchServer(t, searchFixture{semanticAvailable: tc.semantic, fts: fts})
			text, _ := runSemanticSearch(t, map[string]any{"query": "q3", "limit": float64(3)})
			kw := section(text, tc.heading)
			for _, want := range []string{"\n1. TF-1 · todo\n", "\n2. team in TF\n", "\n3. milestone in TF\n"} {
				if !strings.Contains(kw, want) {
					t.Errorf("keyword section missing %q:\n%s", want, text)
				}
			}
			if strings.Contains(kw, "TF-2") {
				t.Errorf("expected work items to give up slots to other types:\n%s", text)
			}
		})
	}
}
