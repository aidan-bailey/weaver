# Assistant Semantic Search Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give Weaver's assistant (global and item-bound chats) an MCP tool, `semantic_search`, that runs `/api/v1/search` and returns semantic hits plus the keyword hits they missed, with web links, falling back to labelled keyword hits when semantic search is off or failing.

**Architecture:** The endpoint gains a `namespace` param (narrowing through the existing `SearchFilter.ProjectIDs`) and a web `url` on every result (built from `BASE_URL`, customer projects routed to `/support/N`). The MCP server gets a client method that reads both response sections and a new tool, registered only when the runner sets `WEAVER_ASSISTANT=1`. The tool joins `assistant.ReadOnlyTools`.

**Tech Stack:** Go (chi, `httptest`), mark3labs/mcp-go v0.44.0.

**Spec:** `docs/superpowers/specs/2026-12-07-assistant-semantic-search-design.md`

## Global Constraints

- Prefix every commit message with `[ADEVT-369]`. Never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- Stage and commit by path only (`git add <paths>`, `git commit -- <paths>`), never `-a`, `-A` or `.`.
- Run Go through the pinned toolchain via loom's queue, in the foreground: `loom job run -d "<what>" -- nix develop -c sh -c 'cd api && go test ./internal/handler/... -race -run <Name>'` (mise is not installed on this machine). `mcp/` is a separate module: `cd mcp && go test ./... -race`.
- The endpoint changes are additive: an existing call with neither `namespace` nor `url` reading must behave exactly as today (palette, `Client.Search`, display-ID resolution).
- A `namespace` that resolves to no projects must end the request with 403, never fall through to an unscoped search (`resolveAccess` treats an empty `ProjectIDs` as "no narrowing").
- 403 message for namespaces: `namespace not found or not accessible`, identical whether the namespace exists or not.
- Tool name `semantic_search`; params `query` (required), `entity_types`, `project`, `namespace`, `limit` (default 10, clamped to 100); the seven types are `work_item`, `project`, `milestone`, `queue`, `team`, `comment`, `attachment`.
- Keyword search covers only `work_item`, `team`, `queue`, `milestone`; in fallback the tool names the requested types it can't return.
- Wrap returned errors with context (`fmt.Errorf("...: %w", err)`); log only through `log.Ctx(ctx)`.

## Review Focus

1. The assistant passes `namespace=d` (copied from a link, where the default namespace's segment is `d`) or a slug in another case (`Personal`): the tool should search the default namespace / match case-insensitively, not answer 403. Tests: Task 1 (`TestSearchService_ResolveNamespaceScope` case-insensitive row), Task 3 (`TestSemanticSearch_NamespaceDMapsToDefault`).
2. A whitespace-only `query`: the tool should refuse it itself, not send `q=%20%20` (which the endpoint accepts and searches). Test: Task 3 (`TestSemanticSearch_RequiresQuery`).
3. `entity_types` written loosely (`Work_Item, comment`): normalised to lowercase and trimmed, while a real typo (`ticket`) is refused with the valid list. Test: Task 3 (`TestSemanticSearch_EntityTypes`).
4. Long or multi-line snippets (attachment text, comment bodies, non-ASCII): collapsed to one line and cut at 200 runes without splitting a character. Test: Task 3 (`TestSemanticSearch_SnippetCollapsedAndTruncated`).
5. Keyword hits beyond `limit`: the endpoint applies `limit` to each of its four keyword sources, so one response can hold 4×`limit`; the tool must cap each section at `limit`. Test: Task 3 (`TestSemanticSearch_SectionsCappedAtLimit`).

---

### Task 1: `namespace` filter on `/api/v1/search`

**Files:**
- Modify: `api/internal/service/search.go` (`ResolveProjectScope`, new `ResolveNamespaceScope`)
- Modify: `api/internal/handler/search.go:58-122` (`Search`)
- Test: `api/internal/service/search_test.go`, `api/internal/handler/search_test.go`

**Interfaces:**
- Produces: `func (s *SearchService) ResolveNamespaceScope(ctx context.Context, info *model.AuthInfo, namespaceSlug string) ([]uuid.UUID, error)`. It returns the project IDs of every membership (any role, customers included) whose `NamespaceSlug` equals the slug, compared with `strings.EqualFold` after `strings.TrimSpace`. An empty slug gives `model.ErrValidation`. No match gives `fmt.Errorf("namespace %q is not accessible: %w", slug, model.ErrForbidden)`. A membership-listing failure is wrapped and never reported as forbidden.
- Produces: `func (s *SearchService) ResolveProjectScope(ctx context.Context, info *model.AuthInfo, projectKey, namespaceSlug string) (uuid.UUID, error)`. With `namespaceSlug == ""` it behaves exactly as today. Otherwise it considers only memberships in that namespace (`EqualFold`).

- [ ] **Step 1: Write the failing service tests** in `api/internal/service/search_test.go`, reusing `newScopeTestService` and `membershipWithKey` (set `NamespaceSlug` on the returned value):

```go
func TestSearchService_ResolveNamespaceScope(t *testing.T) {
	a1, a2, b1, cust := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	inNS := func(id uuid.UUID, key, role, ns string) model.ProjectMemberWithProject {
		m := membershipWithKey(id, key, role)
		m.NamespaceSlug = ns
		return m
	}
	memberships := []model.ProjectMemberWithProject{
		inNS(a1, "A1", model.ProjectRoleMember, "acme"),
		inNS(a2, "A2", model.ProjectRoleOwner, "acme"),
		inNS(cust, "CU", model.ProjectRoleCustomer, "acme"),
		inNS(b1, "B1", model.ProjectRoleMember, "default"),
	}
	tests := []struct {
		name    string
		slug    string
		want    []uuid.UUID
		wantErr error
	}{
		{name: "every membership in the namespace, customers included", slug: "acme", want: []uuid.UUID{a1, a2, cust}},
		{name: "case-insensitive and trimmed", slug: "  ACME ", want: []uuid.UUID{a1, a2, cust}},
		{name: "default namespace", slug: "default", want: []uuid.UUID{b1}},
		{name: "empty slug", slug: "  ", wantErr: model.ErrValidation},
		{name: "no visible projects", slug: "secret", wantErr: model.ErrForbidden},
	}
	// for each: got, err := svc.ResolveNamespaceScope(ctx, info, tc.slug);
	// errors.Is(err, tc.wantErr) when set, else slices.Equal(got, tc.want)
}
```

Also: `TestSearchService_ResolveNamespaceScope_MembershipError` (membership repo errors → non-nil error, `!errors.Is(err, model.ErrForbidden)`), and add rows to `TestSearchService_ResolveProjectScope` covering namespaces. The memberships `TF` in `acme` and `TF` in `default` (two IDs) give: key `TF` with namespace `default` → the default one; key `TF` with namespace `acme` → the acme one; key `TF` with namespace `other` → `ErrForbidden`. Existing rows pass `""` as the namespace.

- [ ] **Step 2: Write the failing handler tests** in `api/internal/handler/search_test.go`, reusing `newScopedSearchHandler`, `scopedMembership` (set `NamespaceSlug`) and `doSearch`:
  - `TestSearchHandler_NamespaceScope`: memberships `A1`/`acme`, `B1`/`default`; `GET /search?q=login&namespace=acme` → 200, `mocks.workItems.lastAccess.FullProjectIDs == [a1]`, `mocks.teams.lastProjectIDs == [a1]`.
  - `TestSearchHandler_NamespaceScopeSemanticIncludesProjects`: with an embed server (as in `TestSearchHandler_ProjectScopeSemanticCarveOut`), `namespace=acme` → `mocks.embeddings.lastAccess.FullProjectIDs == [a1]` and `lastFilter.ScopeProjectID == nil`. Projects of other namespaces are narrowed away through the access set.
  - `TestSearchHandler_NamespaceScopeForbidden`: `namespace=secret` → 403, the body contains `namespace not found or not accessible`, and neither `mocks.workItems.lastAccess` nor `mocks.teams.lastProjectIDs` was touched (zero value), which proves no unscoped search ran. Repeat with `Accept: text/event-stream`: 403, a JSON Content-Type, no `event:` in the body.
  - `TestSearchHandler_ProjectWithinNamespace`: memberships `TF`/`acme` (id `x`) and `TF`/`default` (id `y`); `project=TF&namespace=acme` → `lastAccess.FullProjectIDs == [x]`; `project=TF&namespace=default` → `[y]`; `project=A1&namespace=default` with `A1` only in `acme` → 403 `project not found or not accessible`.

- [ ] **Step 3: Run the tests and confirm they fail**

Run: `loom job run -d "ADEVT-369 search tests (red)" -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/handler/ -race -run "ResolveNamespaceScope|ResolveProjectScope|NamespaceScope|ProjectWithinNamespace"'`
Expected: a compile failure (`ResolveNamespaceScope` undefined, wrong argument count to `ResolveProjectScope`).

- [ ] **Step 4: Implement** `ResolveNamespaceScope` and the namespace argument of `ResolveProjectScope` in `api/internal/service/search.go`. Then in `Search` (`api/internal/handler/search.go`), read `namespace` (trimmed) before `project`. When set, call `ResolveNamespaceScope` and set `filter.ProjectIDs`. Map `ErrForbidden`/`ErrNotFound` to 403 `CodeForbidden` `namespace not found or not accessible`, and anything else to a logged 500 `search failed`, mirroring the project branch. Pass the slug to `ResolveProjectScope`. Extend the doc comment on `Search` with the `namespace` param: it narrows every type, `project` included, and with it `project` resolves inside the namespace.

- [ ] **Step 5: Run the tests and confirm they pass**

Run: `loom job run -d "ADEVT-369 search tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/handler/ -race -run "Search"'`
Expected: PASS, the pre-existing search tests included.

- [ ] **Step 6: Commit**

```bash
git add api/internal/service/search.go api/internal/service/search_test.go api/internal/handler/search.go api/internal/handler/search_test.go
git commit -m "[ADEVT-369] Search endpoint: namespace filter" -- api/internal/service/search.go api/internal/service/search_test.go api/internal/handler/search.go api/internal/handler/search_test.go
```

---

### Task 2: Web `url` on every search result

**Files:**
- Modify: `api/internal/model/embedding.go` (`SearchResult`)
- Modify: `api/internal/weburl/weburl.go`, Test: `api/internal/weburl/weburl_test.go`
- Modify: `api/internal/service/search.go` (mark customer results), Test: `api/internal/service/search_test.go`
- Modify: `api/internal/handler/search.go` (`NewSearchHandler`, `enrichResourcePaths` → `enrichResults`), Test: `api/internal/handler/search_test.go`
- Modify: `api/cmd/server/main.go:595`
- Modify: `docs/ARCHITECTURE.md` ("Semantic search" section)

**Interfaces:**
- Consumes: Task 1's handler.
- Produces: `model.SearchResult` gains `URL string \`json:"url,omitempty"\`` and `CustomerProject bool \`json:"-"\`` (the result is in a project where the caller holds the customer role).
- Produces: `func SupportTicket(baseURL, namespaceSlug, projectKey string, itemNumber int) string` in `weburl`, giving `Project(...) + "/support/" + N`.
- Produces: `func NewSearchHandler(search *service.SearchService, baseURL string) *SearchHandler`; `func enrichResults(results []model.SearchResult, baseURL string)` sets `ResourcePath` exactly as today and `URL` from `func resultURL(baseURL string, r model.SearchResult) string`.
- Produces (JSON contract Task 3 reads): every result in `fts.results` and `semantic.results` may carry `url`.

- [ ] **Step 1: Write the failing tests**
  - `weburl_test.go` `TestSupportTicket`: `("https://w.example.com", "default", "TF", 7)` → `https://w.example.com/d/projects/TF/support/7`; `("https://w.example.com", "acme", "TF", 7)` → `https://w.example.com/acme/projects/TF/support/7`.
  - `search_test.go` (service) `TestSearchService_MarksCustomerResults`: memberships `CU` (customer, id `c`) and `OWN` (owner, id `o`); the work-item FTS mock returns one hit in each project (`ProjectID` set). After `SearchFTS`, the `c` hit has `CustomerProject == true` and the `o` hit `false`. Same assertion for `SearchSemantic`, with an embed `httptest` server returning `{"embeddings":[[0.1,0.2,0.3]]}` as the handler tests do.
  - `search_test.go` (handler) `TestSearchHandler_ResultURLs`, table-driven over `resultURL("https://w.example.com", r)`, with `id := uuid.MustParse("11111111-1111-1111-1111-111111111111")`, `n := 5`, namespace `acme`, key `TF`:

| `r` | want |
|---|---|
| work_item, item 5 | `https://w.example.com/acme/projects/TF/items/5` |
| comment, item 5 | `https://w.example.com/acme/projects/TF/items/5?tab=comments&highlight=11111111-1111-1111-1111-111111111111` |
| attachment, item 5 | `…/items/5?tab=attachments&highlight=11111111-…` |
| project | `https://w.example.com/acme/projects/TF` |
| milestone | `https://w.example.com/acme/projects/TF/milestones/11111111-…` |
| queue | `https://w.example.com/acme/projects/TF/queues/11111111-…/items` |
| team | `https://w.example.com/acme/projects/TF/teams/11111111-…` |
| work_item, item 5, `CustomerProject` | `https://w.example.com/acme/projects/TF/support/5` |
| comment, item 5, `CustomerProject` | `…/acme/projects/TF/support/5` |
| attachment, item 5, `CustomerProject` | `…/acme/projects/TF/support/5` |
| work_item, namespace `""` | `https://w.example.com/d/projects/TF/items/5` |
| work_item, no item number | `""` |
| milestone, no project key | `""` |
| unknown type `"memory"` | `""` |

  - `TestSearchHandler_JSONIncludesURL`: through `doSearch` with the FTS mock returning a work item (`ProjectKey "TF"`, `ItemNumber 5`, `NamespaceSlug "acme"`), decode `data.fts.results[0].url` == `https://weaver.example.com/acme/projects/TF/items/5`, where the test helpers now build handlers with `NewSearchHandler(svc, "https://weaver.example.com")`. Also assert the raw body has no `"CustomerProject"` / `"customer_project"` key.

- [ ] **Step 2: Run them and confirm they fail**

Run: `loom job run -d "ADEVT-369 url tests (red)" -- nix develop -c sh -c 'cd api && go test ./internal/weburl/ ./internal/service/ ./internal/handler/ -race -run "SupportTicket|MarksCustomer|ResultURLs|IncludesURL"'`
Expected: compile failure (`SupportTicket`, `URL`, `CustomerProject`, `resultURL` undefined).

- [ ] **Step 3: Implement.** Add the two fields, `weburl.SupportTicket`, and a helper in the service, `markCustomerResults(results []model.SearchResult, access model.SearchAccess)`. It sets `CustomerProject` when `ProjectID` is in `access.CustomerProjectIDs`. Call it on the results at the end of both `SearchFTS` and `SearchSemantic`, using the unscoped `access`. Implement `resultURL` from `weburl.WorkItem`, `weburl.Project` and `weburl.SupportTicket` per the table: customer routing applies to work items, comments and attachments only, and a missing key or item number gives `""`. Rename `enrichResourcePaths` to `enrichResults(results, h.baseURL)` at all four call sites, store `baseURL` on the handler, update both test constructors (`newTestSearchHandler`, `newScopedSearchHandler`), and pass `cfg.BaseURL` in `api/cmd/server/main.go`.

- [ ] **Step 4: Update `docs/ARCHITECTURE.md`**, "Semantic search" section. Add one bullet or sentence saying that `GET /api/v1/search` takes `q`, `entity_type`, `project`, `namespace` and `limit`. `project` leaves `project` rows global (the palette relies on it). `namespace` narrows every type to the caller's memberships there, and with it `project` resolves inside it. A scope that resolves to nothing is a 403. Every result carries a web `url`, with work items, comments and attachments in a customer project linking to `/support/N`. Only full-text covers `work_item`, `team`, `queue` and `milestone`.

- [ ] **Step 5: Run the tests and confirm they pass**

Run: `loom job run -d "ADEVT-369 api tests" -- nix develop -c sh -c 'cd api && go build ./... && go test ./internal/weburl/ ./internal/service/ ./internal/handler/ -race'`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add api/internal/model/embedding.go api/internal/weburl/weburl.go api/internal/weburl/weburl_test.go api/internal/service/search.go api/internal/service/search_test.go api/internal/handler/search.go api/internal/handler/search_test.go api/cmd/server/main.go docs/ARCHITECTURE.md
git commit -m "[ADEVT-369] Search endpoint: web url on every result" -- <same paths>
```

---

### Task 3: `semantic_search` MCP tool

**Files:**
- Modify: `mcp/client.go:215-350` (`SearchResult`, `Search`, new `SearchAll`)
- Create: `mcp/semantic_search.go` (tool definition, handler, formatting)
- Test: `mcp/semantic_search_test.go`

**Interfaces:**
- Consumes: Task 1's `namespace` param and Task 2's `url` field, over HTTP.
- Produces in `mcp/client.go`:

```go
// SearchParams are the /api/v1/search query parameters; zero values are omitted.
type SearchParams struct {
	Query, EntityTypes, Project, Namespace string // EntityTypes comma-separated
	Limit                                  int
}

// SearchSection is the fts or semantic half of a /api/v1/search response.
type SearchSection struct {
	Results   []SearchResult `json:"results"`
	Available bool           `json:"available"` // semantic only
	Status    string         `json:"status"`    // semantic only: "complete" or "error"
}

type SearchResponse struct {
	FTS      SearchSection `json:"fts"`
	Semantic SearchSection `json:"semantic"`
}

func (c *Client) SearchAll(p SearchParams) (*SearchResponse, error)
```

  `SearchResult` gains `URL string \`json:"url,omitempty"\`` and `Status string \`json:"status,omitempty"\``. `Client.Search(query, entityType string, limit int)` keeps its signature and returns `SearchAll(...).FTS.Results`.
- Produces in `mcp/semantic_search.go`: `func semanticSearchTool() mcp.Tool` and `func handleSemanticSearch(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error)`. Task 4 registers these.

Tool copy (exact):
- Description: `Search Weaver by meaning across the work items, projects, milestones, queues, teams, comments and attachments you can access, with the same search as the Ctrl+K palette. Returns semantic matches first, then keyword matches the semantic search missed, each with a link. If semantic search is off or unavailable, returns keyword matches only and says so. Searches every namespace unless you pass namespace or project; the namespace chosen with set_namespace does not apply.`
- `query` (required): `What to look for, in natural language or keywords`
- `entity_types`: `Comma-separated types to return: work_item, project, milestone, queue, team, comment, attachment (default: all)`
- `project`: `Project key; narrows every type except project to this project`
- `namespace`: `Namespace slug; narrows every type, projects included, to this namespace`
- `limit`: `Most results per section (default 10, max 100)`

Behaviour:
- `query` is trimmed. If it's empty, return the tool error `query is required`.
- `entity_types` is split on commas, each part trimmed and lowercased, and empty parts dropped. A part outside the seven types returns the tool error `Unknown entity type "<t>". Use one of: work_item, project, milestone, queue, team, comment, attachment.` The normalised list is sent comma-joined.
- `namespace` is trimmed, and `d` becomes `default` (links use `d` for the default namespace).
- `limit` defaults to 10 when ≤ 0 and is clamped to 100. It goes to the endpoint, and each output section is capped at it.
- An API error returns the tool error `Search failed: <err>`.
- **Semantic mode** (`semantic.available && semantic.status != "error"`): the header is `Semantic matches for "<q>" (<n>):`, or `No semantic matches for "<q>".` when there are none. Then come the keyword hits whose `entity_type:entity_id` isn't among the semantic hits, under `Keyword matches the semantic search missed (<m>):`, with the section omitted when m is 0. When both are empty, the whole output is `No results for "<q>".`
- **Fallback mode:** the header is `Semantic search is turned off, so these are keyword matches for "<q>" (<m>):` when `!available`, or `Semantic search is unavailable right now, so these are keyword matches for "<q>" (<m>):` when `status == "error"`. With no hits, it reads `Semantic search is turned off, and keyword search found no matches for "<q>".` (or `…unavailable right now, and keyword search found…`). If any requested types (all seven when none were given) are among `project`, `comment` and `attachment`, a final line follows: `Keyword search can't find <list>.`, the list in the order project, comment, attachment, joined with `, ` and a final ` or ` (`projects, comments or attachments`, `comments or attachments`, `projects`).
- **Each result** is numbered within its section: `<i>. <label>`, then ` · <status>` for a work item with a status, then ` · score <%.2f>` in the semantic section. Labels: work_item `KEY-N`; comment `comment on KEY-N`; attachment `attachment on KEY-N`; project `project KEY`; milestone, queue and team `<type> in KEY`. Next comes a snippet line, indented three spaces: whitespace collapsed with `strings.Fields`, cut at 200 runes with `…` appended when cut, and omitted when empty. Last comes a URL line, indented three spaces, omitted when `url` is empty.

- [ ] **Step 1: Write the failing tests** in `mcp/semantic_search_test.go`. Each test starts an `httptest.Server` that records the request's query string and answers `/api/v1/search` with a fixture `{"data":{"query":…,"fts":{…},"semantic":{…}}}`, and calls `useServerURL(t, srv.URL)`, `handleSemanticSearch(ctx, toolRequest(args))` and `resultText`:
  - `TestSemanticSearch_BothSections`: semantic has a work item (`TF`, 5, status `in_progress`, score 0.8123, url U1) and a comment; FTS has the same work item plus a milestone (url U3). The output contains `Semantic matches for "login" (2):`, `1. TF-5 · in_progress · score 0.81`, U1, `comment on TF-5`, then `Keyword matches the semantic search missed (1):` and `1. milestone in TF`. `TF-5` appears exactly once in the keyword section.
  - `TestSemanticSearch_FallbackTurnedOff`: `semantic.available=false` → `Semantic search is turned off, so these are keyword matches` and `Keyword search can't find projects, comments or attachments.`
  - `TestSemanticSearch_FallbackError`: `available=true,status="error"` → `Semantic search is unavailable right now, so these are keyword matches`. With `entity_types: "work_item,comment"` the last line is `Keyword search can't find comments.`; with `entity_types: "work_item"` there is no `can't find` line.
  - `TestSemanticSearch_NoResults`: semantic available, both empty → exactly `No results for "x".` (trimmed).
  - `TestSemanticSearch_ForwardsFilters`: args `entity_types "work_item"`, `project "TF"`, `namespace "acme"`, `limit 5` → the recorded query has `q=login`, `entity_type=work_item`, `project=TF`, `namespace=acme`, `limit=5`. With no filters, it has only `q` and `limit=10`, and no `namespace` even though `useServerURL` pinned `activeNamespace` to `default`.
  - `TestSemanticSearch_NamespaceDMapsToDefault`: `namespace "d"` → recorded `namespace=default`.
  - `TestSemanticSearch_RequiresQuery`: `query "   "` → `result.IsError`, the text contains `query is required`, and the server saw no request.
  - `TestSemanticSearch_EntityTypes`: `" Work_Item, comment ,"` → recorded `entity_type=work_item,comment`; `"ticket"` → `IsError` with the text containing `Unknown entity type "ticket"`, and no request.
  - `TestSemanticSearch_SnippetCollapsedAndTruncated`: a semantic hit whose snippet is `"line one\n\n  line two"` prints `   line one line two`. A hit whose snippet is 300 × `é` prints exactly 200 `é` followed by `…`.
  - `TestSemanticSearch_SectionsCappedAtLimit`: `limit 2`, semantic unavailable, and FTS returns 6 work items → the output holds `1.` and `2.` and no `3.`; `limit 500` → recorded `limit=100`.
  - `TestSemanticSearch_NoURLLine`: a hit with no `url` → no line between it and the next numbered line is blank or starts with `   http`.
  - `TestSemanticSearch_APIError`: the server answers 403 `{"error":{"code":"FORBIDDEN","message":"namespace not found or not accessible"}}` → `IsError`, the text contains `Search failed:` and `namespace not found or not accessible`.

- [ ] **Step 2: Run them and confirm they fail**

Run: `loom job run -d "ADEVT-369 mcp tests (red)" -- nix develop -c sh -c 'cd mcp && go test ./... -race -run SemanticSearch'`
Expected: compile failure (`handleSemanticSearch` undefined).

- [ ] **Step 3: Implement** `SearchParams`, `SearchSection`, `SearchResponse` and `SearchAll` in `mcp/client.go`, and reimplement `Search` through `SearchAll`. Write `mcp/semantic_search.go` per the behaviour above, using `getClient()`. The endpoint ignores the client's namespace, so `activeNamespace` must not leak into the request.

- [ ] **Step 4: Run the module's tests and confirm they pass**

Run: `loom job run -d "ADEVT-369 mcp tests" -- nix develop -c sh -c 'cd mcp && go vet ./... && go test ./... -race'`
Expected: PASS, the display-ID resolution tests that go through `Client.Search` included.

- [ ] **Step 5: Commit**

```bash
git add mcp/client.go mcp/semantic_search.go mcp/semantic_search_test.go
git commit -m "[ADEVT-369] MCP: semantic_search tool" -- mcp/client.go mcp/semantic_search.go mcp/semantic_search_test.go
```

---

### Task 4: Only the assistant gets the tool

**Files:**
- Modify: `mcp/main.go` (extract `newServer`)
- Test: `mcp/semantic_search_test.go`
- Modify: `api/internal/assistant/runner/args.go:111-127` (`MCPConfigJSON`), Test: `api/internal/assistant/runner/args_test.go`
- Modify: `api/internal/assistant/types.go:118-129` (`ReadOnlyTools`)
- Modify: `docs/ARCHITECTURE.md` ("AI assistant" section, the code-tools bullet)

**Interfaces:**
- Consumes: Task 3's `semanticSearchTool`, `handleSemanticSearch`.
- Produces: `func newServer(getenv func(string) string) *server.MCPServer` in `mcp/main.go`. It registers every tool `main` registers today, and `semantic_search` only when `getenv("WEAVER_ASSISTANT") == "1"`. `main` becomes `server.ServeStdio(newServer(os.Getenv))` plus the existing error exit.
- Produces: the `weaver` server's env in `MCPConfigJSON` gains `"WEAVER_ASSISTANT": "1"`.

- [ ] **Step 1: Write the failing tests**
  - `mcp/semantic_search_test.go` `TestNewServer_SemanticSearchOnlyForAssistant`: `newServer(func(string) string { return "" }).GetTool("semantic_search") == nil`; with `getenv` returning `"1"` for `WEAVER_ASSISTANT`, `GetTool("semantic_search") != nil`; with `"true"`, nil. In all three cases `GetTool("get_work_item") != nil`, and the tool counts differ by exactly one between the `""` and `"1"` servers (`len(ListTools())`).
  - `args_test.go`: extend `TestMCPConfigJSON` with `w.Env["WEAVER_ASSISTANT"] != "1"` → fail, and assert the `assistant` server's env has no `WEAVER_ASSISTANT`. Add `TestReadOnlyTools_IncludeSemanticSearch`: `slices.Contains(assistant.ReadOnlyTools, "semantic_search")`.

- [ ] **Step 2: Run them and confirm they fail**

Run: `loom job run -d "ADEVT-369 gate tests (red)" -- nix develop -c sh -c 'cd mcp && go test ./... -race -run NewServer; cd ../api && go test ./internal/assistant/runner/ -race -run "MCPConfigJSON|SemanticSearch"'`
Expected: compile failure in `mcp` (`newServer` undefined), and FAIL in runner.

- [ ] **Step 3: Implement** `newServer`, the env entry, and `"semantic_search"` in `ReadOnlyTools`, next to `"search_memories", "read_memory"`.

- [ ] **Step 4: Update `docs/ARCHITECTURE.md`**, "AI assistant" section: name `semantic_search` (`mcp/semantic_search.go`) among the read-only tools in the code-tools bullet. Say the runner sets `WEAVER_ASSISTANT=1` in the Weaver MCP server's env and the server registers `semantic_search` only then, so Claude Code sessions, loom agents and the MCPB bundle don't see it.

- [ ] **Step 5: Run the tests and confirm they pass**

Run: `loom job run -d "ADEVT-369 gate tests" -- nix develop -c sh -c 'cd mcp && go test ./... -race && cd ../api && go test ./internal/assistant/... -race'`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add mcp/main.go mcp/semantic_search_test.go api/internal/assistant/runner/args.go api/internal/assistant/runner/args_test.go api/internal/assistant/types.go docs/ARCHITECTURE.md
git commit -m "[ADEVT-369] Register semantic_search only for the assistant" -- <same paths>
```

---

## Final gates

Run: `loom job run -d "ADEVT-369 final gates" -- nix develop -c sh -c 'make test-api && make test-mcp && make lint-docs'`
Expected: all PASS; coverage for `internal/handler`, `internal/service`, `internal/weburl` and `mcp` doesn't drop below 80%.
