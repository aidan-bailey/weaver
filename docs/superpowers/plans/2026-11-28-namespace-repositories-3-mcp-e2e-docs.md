# Namespace Source Repositories, Part 3: MCP, E2E and Docs Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let MCP agents list a project's repositories and link or unlink items. Cover the whole user flow end to end in Playwright, and bring the docs and the API's `CLAUDE.md` up to date.

**Architecture:**
- Three new MCP tools, plus two new parameters on existing tools, call the Part 1 endpoints through `mcp/client.go`.
- Two E2E specs cover the UI. One runs in the parallel `chromium` project (project assignment, item link, activity, filter, create form). The other runs in the serial `namespace` project (Namespace Settings tab and System Settings page).

**Tech Stack:** Go + mark3labs/mcp-go, Playwright.

**Prerequisites:** Parts 1 and 2 are merged in this branch.

---

## Repo rules that apply to every task

- `mcp/CLAUDE.md`:
  - Item tools take a `display_id` and resolve it with `getClientForDisplayID`, returning its `prompt` when one comes back.
  - Tool tests point the tools at an `httptest` server through the `useServer` harness and never call `t.Parallel()` (the harness uses `t.Setenv`).
  - Run `make test-mcp` alongside `make test-api`.
- `mcpb/manifest.json` has `"tools_generated": true` and no per-tool list, so no bundle edit is needed.
- `test/e2e/CLAUDE.md`:
  - Take users and projects from the `testUser`/`testProject` fixtures, and set up other data through `test/e2e/lib/api.ts`.
  - Drive through the UI only the flow under test.
  - Find fields with `getByLabel(…, { exact: true })`.
  - A path containing `namespace` runs in the serial `namespace` project.
  - Run the full suite with `make test-e2e`.
- The E2E stack has no route to GitHub, so specs use **generic** URLs (`https://git.example.test/...`). These are stored as `unsupported` and the worker never touches them, which keeps the specs deterministic.
- Never add a `Co-Authored-By` trailer; commits have no `[KEY-N]` prefix.

## File map

| File | Responsibility |
|---|---|
| `mcp/client.go` | `SourceRepo` type, `ListProjectRepos`, `LinkItemRepo`, `UnlinkItemRepo`, new params |
| `mcp/tools.go` | three tool definitions and handlers, `repositories` / `repository_ids` params |
| `mcp/main.go` | tool registration |
| `mcp/tools_test.go` | `useServerURL` harness split |
| `mcp/tools_repo_test.go` | repository tool tests |
| `test/e2e/lib/api.ts` | repository helpers |
| `test/e2e/tests/workitems/repositories.spec.ts` | project, item, activity, filter and create-form flow |
| `test/e2e/tests/projects/namespace-repositories.spec.ts` | Namespace Settings tab and System Settings page |
| `docs/ARCHITECTURE.md`, `docs/claude/adding-an-event.md`, `api/CLAUDE.md`, `RELEASE_NOTES.md` | docs |

---

### Task 1: MCP client

**Files:**
- Modify: `mcp/client.go`:
  - `ListWorkItemsParams` (line ~304)
  - `ListWorkItems` (line ~315)
  - `CreateWorkItemParams` (line ~383)
  - new code after `ListRelations` (line ~643)

- [ ] **Step 1: Add the params.** In `ListWorkItemsParams`, after `Milestones []string`, add:

```go
	Repositories []string
```

In `ListWorkItems`, after the `milestones` block:

```go
	if len(params.Repositories) > 0 {
		q.Set("repositories", strings.Join(params.Repositories, ","))
	}
```

In `CreateWorkItemParams`, after `DueDate`:

```go
	RepositoryIDs []string `json:"repository_ids,omitempty"`
```

- [ ] **Step 2: Add the type and calls** after `ListRelations`:

```go
// SourceRepo is a source repository as the API returns it.
type SourceRepo struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	URL           string  `json:"url"`
	Provider      string  `json:"provider"`
	Description   *string `json:"description"`
	DefaultBranch *string `json:"default_branch"`
	Visibility    *string `json:"visibility"`
	Archived      *bool   `json:"archived"`
	SyncStatus    string  `json:"sync_status"`
	Assigned      *bool   `json:"assigned,omitempty"` // set on a work item's links only
}

func (c *Client) ListProjectRepos(projectKey string) ([]SourceRepo, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/repositories", url.PathEscape(projectKey))
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var repos []SourceRepo
	if err := json.Unmarshal(resp.Data, &repos); err != nil {
		return nil, fmt.Errorf("decode repositories: %w", err)
	}
	return repos, nil
}

func (c *Client) LinkItemRepo(projectKey string, itemNumber int, repoID string) (*SourceRepo, error) {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/repositories", url.PathEscape(projectKey), itemNumber)
	data, err := c.doRequest("POST", path, map[string]string{"repository_id": repoID})
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var repo SourceRepo
	if err := json.Unmarshal(resp.Data, &repo); err != nil {
		return nil, fmt.Errorf("decode repository: %w", err)
	}
	return &repo, nil
}

func (c *Client) UnlinkItemRepo(projectKey string, itemNumber int, repoID string) error {
	path := fmt.Sprintf("/api/v1"+c.nsPrefix()+"/projects/%s/items/%d/repositories/%s",
		url.PathEscape(projectKey), itemNumber, url.PathEscape(repoID))
	_, err := c.doRequest("DELETE", path, nil)
	return err
}
```

- [ ] **Step 3: Build**

Run: `cd mcp && mise exec -- go build ./...`
Expected: no output.

- [ ] **Step 4: Commit**

```bash
git add mcp/client.go
git commit -m "Add source repository calls to the MCP client"
```

---

### Task 2: MCP tools

**Files:**
- Modify: `mcp/tools_test.go` (`useServer`, lines ~84-91)
- Create: `mcp/tools_repo_test.go`
- Modify: `mcp/tools.go`:
  - `listWorkItemsTool` and `handleListWorkItems`
  - `createWorkItemTool` and `handleCreateWorkItem`
  - new tools after `handleListRelations` (line ~828)
- Modify: `mcp/main.go` (the `// Activity / relation tools` group, lines ~32-36)

- [ ] **Step 1: Split the harness** so tests can point at any server. In `mcp/tools_test.go`, replace `useServer` with:

```go
// useServer points the tools at srv and pins the namespace so getClientForDisplayID
// resolves without a search round trip.
func useServer(t *testing.T, srv *relationServer) {
	t.Helper()
	useServerURL(t, srv.URL)
}

// useServerURL is useServer for any test server.
func useServerURL(t *testing.T, serverURL string) {
	t.Helper()
	t.Setenv("WEAVER_URL", serverURL)
	t.Setenv("WEAVER_API_KEY", "wvk_test")
	previous := activeNamespace
	activeNamespace = "default"
	t.Cleanup(func() { activeNamespace = previous })
}
```

- [ ] **Step 2: Write the failing tests** in `mcp/tools_repo_test.go`:

```go
package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var repoBranch = "main"

var reposFixture = []SourceRepo{{
	ID:            "0198f1a0-3333-7000-8000-000000000003",
	Name:          "acme/api",
	URL:           "https://github.com/acme/api",
	Provider:      "github",
	DefaultBranch: &repoBranch,
	SyncStatus:    "ok",
}}

// repoServer serves project TF's repositories, TF-141's links and TF's item
// list, recording what the tools send.
type repoServer struct {
	*httptest.Server
	linked    []string
	unlinked  []string
	listQuery string
}

func newRepoServer(t *testing.T) *repoServer {
	t.Helper()
	rs := &repoServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/default/projects/TF/repositories", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		writeData(t, w, reposFixture)
	})
	links := "/api/v1/default/projects/TF/items/141/repositories"
	mux.HandleFunc(links, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			RepositoryID string `json:"repository_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode link body: %v", err)
		}
		rs.linked = append(rs.linked, body.RepositoryID)
		writeData(t, w, reposFixture[0])
	})
	mux.HandleFunc(links+"/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		rs.unlinked = append(rs.unlinked, strings.TrimPrefix(r.URL.Path, links+"/"))
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/v1/default/projects/TF/items", func(w http.ResponseWriter, r *http.Request) {
		rs.listQuery = r.URL.RawQuery
		writeData(t, w, []any{})
	})
	rs.Server = httptest.NewServer(mux)
	t.Cleanup(rs.Close)
	return rs
}

func TestListProjectRepositoriesShowsIDs(t *testing.T) {
	srv := newRepoServer(t)
	useServerURL(t, srv.URL)

	result, err := handleListProjectRepositories(context.Background(), toolRequest(map[string]any{"project": "TF"}))
	if err != nil {
		t.Fatalf("handleListProjectRepositories: %v", err)
	}
	text := resultText(t, result)
	for _, want := range []string{reposFixture[0].ID, "acme/api", "https://github.com/acme/api", "main"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}

func TestLinkRepositorySendsTheID(t *testing.T) {
	srv := newRepoServer(t)
	useServerURL(t, srv.URL)

	result, err := handleLinkRepository(context.Background(), toolRequest(map[string]any{
		"display_id": "TF-141", "repository_id": reposFixture[0].ID,
	}))
	if err != nil {
		t.Fatalf("handleLinkRepository: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, result))
	}
	if len(srv.linked) != 1 || srv.linked[0] != reposFixture[0].ID {
		t.Fatalf("linked %v", srv.linked)
	}
}

func TestUnlinkRepositoryByID(t *testing.T) {
	srv := newRepoServer(t)
	useServerURL(t, srv.URL)

	result, err := handleUnlinkRepository(context.Background(), toolRequest(map[string]any{
		"display_id": "TF-141", "repository_id": reposFixture[0].ID,
	}))
	if err != nil {
		t.Fatalf("handleUnlinkRepository: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, result))
	}
	if len(srv.unlinked) != 1 || srv.unlinked[0] != reposFixture[0].ID {
		t.Fatalf("unlinked %v", srv.unlinked)
	}
}

func TestListWorkItemsPassesRepositories(t *testing.T) {
	srv := newRepoServer(t)
	useServerURL(t, srv.URL)

	result, err := handleListWorkItems(context.Background(), toolRequest(map[string]any{
		"project": "TF", "repositories": []any{reposFixture[0].ID, "none"},
	}))
	if err != nil {
		t.Fatalf("handleListWorkItems: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, result))
	}
	if !strings.Contains(srv.listQuery, "repositories="+reposFixture[0].ID+"%2Cnone") {
		t.Fatalf("query = %q", srv.listQuery)
	}
}

func TestCreateWorkItemParamsCarryRepositoryIDs(t *testing.T) {
	with, _ := json.Marshal(CreateWorkItemParams{Title: "x", RepositoryIDs: []string{"r1"}})
	if !strings.Contains(string(with), `"repository_ids":["r1"]`) {
		t.Fatalf("body = %s", with)
	}
	without, _ := json.Marshal(CreateWorkItemParams{Title: "x"})
	if strings.Contains(string(without), "repository_ids") {
		t.Fatalf("empty repository_ids must be omitted: %s", without)
	}
}
```

- [ ] **Step 3: Run them to make sure they fail**

Run: `cd mcp && mise exec -- go test ./... -run 'Repositor' -v`
Expected: FAIL (build error: `undefined: handleListProjectRepositories`).

- [ ] **Step 4: Extend the existing tools** in `mcp/tools.go`. In `listWorkItemsTool`, after the `milestone` param:

```go
		mcp.WithArray("repositories", mcp.WithStringItems(), mcp.Description("Filter by linked repository UUIDs (from list_project_repositories). Use ['none'] for items with no linked repository.")),
```

In `handleListWorkItems`'s `ListWorkItemsParams{…}`, after `Milestones:`:

```go
		Repositories: request.GetStringSlice("repositories", nil),
```

In `createWorkItemTool`, after the `due_date` param:

```go
		mcp.WithArray("repository_ids", mcp.WithStringItems(), mcp.Description("Repository UUIDs to link (from list_project_repositories); each must be assigned to the project")),
```

In `handleCreateWorkItem`'s `CreateWorkItemParams{…}`, after `Labels:`:

```go
		RepositoryIDs: request.GetStringSlice("repository_ids", nil),
```

- [ ] **Step 5: Add the new tools** after `handleListRelations`:

```go
func listProjectRepositoriesTool() mcp.Tool {
	return mcp.NewTool("list_project_repositories",
		mcp.WithDescription("List the source repositories assigned to a project. Use their IDs with link_repository, unlink_repository, create_work_item (repository_ids) and list_work_items (repositories)."),
		mcp.WithString("project", mcp.Required(), mcp.Description("Project key, e.g. TF")),
	)
}

func linkRepositoryTool() mcp.Tool {
	return mcp.NewTool("link_repository",
		mcp.WithDescription("Link a work item to a source repository assigned to its project (see list_project_repositories). Linking an already linked repository is harmless."),
		mcp.WithString("display_id", mcp.Required(), mcp.Description("Work item display ID, e.g. TF-141")),
		mcp.WithString("repository_id", mcp.Required(), mcp.Description("Repository UUID from list_project_repositories")),
	)
}

func unlinkRepositoryTool() mcp.Tool {
	return mcp.NewTool("unlink_repository",
		mcp.WithDescription("Remove a repository link from a work item."),
		mcp.WithString("display_id", mcp.Required(), mcp.Description("Work item display ID, e.g. TF-141")),
		mcp.WithString("repository_id", mcp.Required(), mcp.Description("Repository UUID")),
	)
}

func handleListProjectRepositories(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	client, err := getClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	project, err := request.RequireString("project")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	repos, err := client.ListProjectRepos(project)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to list repositories: %v", err)), nil
	}
	if len(repos) == 0 {
		return mcp.NewToolResultText(fmt.Sprintf(
			"No repositories are assigned to %s. A project owner or admin assigns them in Project Settings → Repositories.", project)), nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Repositories assigned to %s (%d):\n\n", project, len(repos))
	for _, r := range repos {
		fmt.Fprintf(&sb, "- **%s** %s [id: %s]", r.Name, r.URL, r.ID)
		if r.DefaultBranch != nil {
			fmt.Fprintf(&sb, " branch: %s", *r.DefaultBranch)
		}
		if r.Archived != nil && *r.Archived {
			sb.WriteString(" (archived)")
		}
		sb.WriteString("\n")
	}
	return mcp.NewToolResultText(sb.String()), nil
}

func handleLinkRepository(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	displayID, err := request.RequireString("display_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	repoID, err := request.RequireString("repository_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	client, projectKey, itemNumber, prompt, err := getClientForDisplayID(displayID)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if prompt != "" {
		return mcp.NewToolResultText(prompt), nil
	}

	repo, err := client.LinkItemRepo(projectKey, itemNumber, repoID)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to link repository: %v", err)), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("Linked %s to %s (%s)", displayID, repo.Name, repo.URL)), nil
}

func handleUnlinkRepository(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	displayID, err := request.RequireString("display_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	repoID, err := request.RequireString("repository_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	client, projectKey, itemNumber, prompt, err := getClientForDisplayID(displayID)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if prompt != "" {
		return mcp.NewToolResultText(prompt), nil
	}

	if err := client.UnlinkItemRepo(projectKey, itemNumber, repoID); err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to unlink repository: %v", err)), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("Unlinked repository %s from %s", repoID, displayID)), nil
}
```

- [ ] **Step 6: Register them** in `mcp/main.go`, after `s.AddTool(listRelationsTool(), handleListRelations)`:

```go

	// Source repository tools
	s.AddTool(listProjectRepositoriesTool(), handleListProjectRepositories)
	s.AddTool(linkRepositoryTool(), handleLinkRepository)
	s.AddTool(unlinkRepositoryTool(), handleUnlinkRepository)
```

- [ ] **Step 7: Run the MCP suite**

Run: `make test-mcp`
Expected: PASS. That includes the existing relation tests, which now go through `useServerURL`.

- [ ] **Step 8: Commit**

```bash
git add mcp/
git commit -m "Add source repository MCP tools"
```

---

### Task 3: E2E API helpers

**Files:**
- Modify: `test/e2e/lib/api.ts` (append after the namespace helpers, around line ~1300)

- [ ] **Step 1: Append the helpers**

```ts
// --- Source repositories ---

export interface SourceRepoResponse {
  id: string;
  name: string;
  url: string;
  provider: string;
  sync_status: string;
}

export async function createNamespaceRepository(
  request: APIRequestContext,
  token: string,
  slug: string,
  data: { url: string; name?: string },
): Promise<SourceRepoResponse> {
  const res = await request.post(`${BASE_URL}/api/v1/namespaces/${slug}/repositories`, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  if (!res.ok()) throw new Error(`Create repository failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}

export async function deleteNamespaceRepository(
  request: APIRequestContext,
  token: string,
  slug: string,
  repoId: string,
): Promise<void> {
  const res = await request.delete(`${BASE_URL}/api/v1/namespaces/${slug}/repositories/${repoId}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok() && res.status() !== 404) throw new Error(`Delete repository failed (${res.status()}): ${await res.text()}`);
}

export async function assignProjectRepository(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  repoId: string,
  namespace = 'default',
): Promise<void> {
  const res = await request.post(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/repositories`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { repository_id: repoId },
  });
  if (!res.ok()) throw new Error(`Assign repository failed (${res.status()}): ${await res.text()}`);
}

export async function listWorkItemRepositories(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  itemNumber: number,
  namespace = 'default',
): Promise<(SourceRepoResponse & { assigned: boolean })[]> {
  const res = await request.get(`${BASE_URL}/api/v1/${namespace}/projects/${projectKey}/items/${itemNumber}/repositories`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok()) throw new Error(`List item repositories failed (${res.status()}): ${await res.text()}`);
  const body = await res.json();
  return body.data;
}
```

Also widen `createWorkItem`'s `data` parameter type (line ~168) so specs can create linked items. Append `repository_ids?: string[]` to the object type: `{ title: string; type: string; …; queue_id?: string; repository_ids?: string[] }`.

- [ ] **Step 2: Typecheck the E2E package**

Run: `cd test/e2e && mise exec -- npx tsc --noEmit`
Expected: exit 0. If the package has no `tsconfig.json`, run `mise exec -- npx playwright test --list` instead. It compiles every spec and must list them without errors.

- [ ] **Step 3: Commit**

```bash
git add test/e2e/lib/api.ts
git commit -m "Add repository helpers to the E2E API library"
```

---

### Task 4: E2E: project assignment, item link, activity, filter, create form

**Files:**
- Create: `test/e2e/tests/workitems/repositories.spec.ts`

The path contains no `namespace`, so this runs in the parallel `chromium` project. Each test registers its own uniquely named repository in the default namespace catalog with the admin token, which is the setup data, and deletes it afterwards.

- [ ] **Step 1: Write the spec**

```ts
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

async function dismissWelcomeModal(page: import('@playwright/test').Page) {
  const welcomeHeading = page.getByRole('heading', { name: 'Welcome' });
  if (await welcomeHeading.isVisible({ timeout: 2000 }).catch(() => false)) {
    await page.keyboard.press('Escape');
    await expect(welcomeHeading).not.toBeVisible({ timeout: 3000 });
  }
}

/** A generic (non-GitHub) repository: stored as "unsupported", never synced. */
async function registerRepo(request: import('@playwright/test').APIRequestContext) {
  const suffix = randomUUID().slice(0, 8);
  return api.createNamespaceRepository(request, getAdminToken(), 'default', {
    url: `https://git.example.test/e2e/${suffix}`,
    name: `e2e-repo-${suffix}`,
  });
}

test.describe('Source repositories', () => {
  test('assign in Project Settings, link on an item, see it in Activity, filter by it', async ({ page, request, testUser, testProject }) => {
    const repo = await registerRepo(request);
    try {
      const linked = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Touches the repo', type: 'task' });
      await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Touches nothing', type: 'task' });

      // Project Settings → Repositories: assign from the catalog.
      await page.goto(`/d/projects/${testProject.key}/settings?tab=repositories`);
      await dismissWelcomeModal(page);
      await page.getByLabel('Repository to assign', { exact: true }).selectOption({ label: repo.name });
      await page.getByRole('button', { name: 'Assign', exact: true }).click();
      await expect(page.getByRole('link', { name: repo.name })).toBeVisible({ timeout: 10000 });

      // Work item → Repositories tab: link it.
      await page.goto(`/d/projects/${testProject.key}/items/${linked.item_number}`);
      await dismissWelcomeModal(page);
      await page.getByRole('button', { name: 'Repositories', exact: true }).click();
      await page.getByLabel('Repository to link', { exact: true }).selectOption({ label: repo.name });
      await page.getByRole('button', { name: 'Link', exact: true }).click();
      await expect(page.getByRole('link', { name: repo.name })).toBeVisible({ timeout: 10000 });

      // Activity records the link.
      await page.getByRole('button', { name: 'Activity', exact: true }).click();
      await expect(page.getByText('linked repository')).toBeVisible({ timeout: 10000 });
      await expect(page.getByRole('link', { name: repo.name })).toBeVisible();

      // List filter: only the linked item remains.
      await page.goto(`/d/projects/${testProject.key}/items`);
      const table = page.getByRole('table');
      await expect(table.getByText('Touches nothing')).toBeVisible({ timeout: 10000 });
      const filterBtn = page.getByRole('button', { name: /^Repository/ });
      await filterBtn.click();
      await page.getByRole('checkbox', { name: repo.name }).check();
      await filterBtn.click();
      await expect(table.getByText('Touches the repo')).toBeVisible({ timeout: 10000 });
      await expect(table.getByText('Touches nothing')).not.toBeVisible({ timeout: 5000 });
      // The filter is in the URL, so it survives a reload.
      await expect.poll(() => new URL(page.url()).searchParams.get('repositories')).toBe(repo.id);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('unassigning keeps existing links, which can still be removed', async ({ page, request, testUser, testProject }) => {
    const repo = await registerRepo(request);
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      const item = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Linked at creation', type: 'task', repository_ids: [repo.id],
      });

      // Unassign through the UI.
      await page.goto(`/d/projects/${testProject.key}/settings?tab=repositories`);
      await dismissWelcomeModal(page);
      await page.getByRole('button', { name: 'Unassign', exact: true }).click();
      await expect(page.getByText('No repositories are assigned to this project.')).toBeVisible({ timeout: 10000 });

      // The link remains, marked as unassigned, and can be removed.
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}?tab=repositories`);
      await expect(page.getByText('Not assigned to this project')).toBeVisible({ timeout: 10000 });
      await page.getByRole('button', { name: 'Remove', exact: true }).click();
      await expect(page.getByText('No linked repositories.')).toBeVisible({ timeout: 10000 });
      expect(await api.listWorkItemRepositories(request, testUser.token, testProject.key, item.item_number)).toEqual([]);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('the create modal links the chosen repositories', async ({ page, request, testUser, testProject }) => {
    const repo = await registerRepo(request);
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);

      await page.setViewportSize({ width: 1440, height: 900 });
      await page.goto('/user/inbox');
      await page.waitForLoadState('networkidle');
      await page.getByRole('button', { name: 'New Item', exact: true }).click();
      const dialog = page.getByRole('dialog').first();
      await dialog.getByRole('button', { name: /Select project/ }).click();
      await page.getByRole('button', { name: new RegExp(testProject.key) }).first().click();
      await dialog.locator('select#type').selectOption('task');
      await dialog.locator('input#title').fill('Created with a repo');

      const reposBtn = dialog.getByRole('button', { name: /^Select repositories/ });
      await reposBtn.click();
      await page.getByRole('checkbox', { name: repo.name }).check();
      await reposBtn.click();
      await page.keyboard.press('ControlOrMeta+Enter');
      await expect(dialog).not.toBeVisible({ timeout: 10000 });

      const items = await api.listWorkItems(request, testUser.token, testProject.key);
      const created = items.data.find((i) => i.title === 'Created with a repo');
      expect(created).toBeTruthy();
      const links = await api.listWorkItemRepositories(request, testUser.token, testProject.key, created!.item_number);
      expect(links.map((l) => l.id)).toEqual([repo.id]);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
```

`getAdminToken` is exported from `test/e2e/lib/fixtures.ts` alongside `test` and `expect`.

- [ ] **Step 2: Run it against the dev server** (targeted spec; the full suite goes through Docker in Task 6). See `docs/claude/e2e-dev-server.md`.

Run: `make dev`, then `cd test/e2e && BASE_URL=http://localhost:5173 mise exec -- npx playwright test tests/workitems/repositories.spec.ts --project=chromium`
Expected: 3 passed.

- [ ] **Step 3: Commit**

```bash
git add test/e2e/tests/workitems/repositories.spec.ts test/e2e/lib/api.ts
git commit -m "Add E2E coverage for repository assignment, links and filters"
```

---

### Task 5: E2E: catalog management UIs

**Files:**
- Create: `test/e2e/tests/projects/namespace-repositories.spec.ts`

The path contains `namespace`, so this runs in the serial `namespace` project. The structure (admin storage state, `enableNamespaces` in `beforeEach`, unique slugs) copies `test/e2e/tests/projects/namespace-settings-tabs.spec.ts`.

- [ ] **Step 1: Write the spec**

```ts
import { test as base, expect } from '../../lib/fixtures';
import { getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

base.describe.configure({ mode: 'serial' });

const test = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      origins: [
        {
          origin: process.env.BASE_URL || 'http://localhost:5173',
          localStorage: [{ name: 'weaver_token', value: getAdminToken() }],
        },
      ],
    };
    await use(state as any);
  },
});

function uniqueSlug() {
  return `ns-repos-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 5)}`;
}

/** Adds a repository through the catalog's modal. */
async function addRepo(page: import('@playwright/test').Page, url: string) {
  await page.getByRole('button', { name: 'Add repository', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Repository URL', { exact: true }).fill(url);
  await dialog.getByRole('button', { name: 'Save', exact: true }).click();
  return dialog;
}

test.describe('Repository catalog', () => {
  test.beforeEach(async ({ request }) => {
    await api.enableNamespaces(request, getAdminToken());
  });

  test('Namespace Settings → Repositories adds, rejects a duplicate, and deletes', async ({ page, request }) => {
    const adminToken = getAdminToken();
    const slug = uniqueSlug();
    await api.createNamespace(request, adminToken, slug, 'Repos NS');
    try {
      await page.goto(`/${slug}/settings`);
      await page.waitForLoadState('networkidle');
      await page.getByRole('button', { name: 'Repositories', exact: true }).click();
      await expect.poll(() => new URL(page.url()).searchParams.get('tab')).toBe('repositories');

      const dialog = await addRepo(page, 'git.example.test/acme/widgets.git');
      await expect(dialog).not.toBeVisible({ timeout: 10000 });
      // Normalized: https scheme, no .git, default name from the path.
      await expect(page.getByRole('link', { name: 'acme/widgets' })).toHaveAttribute('href', 'https://git.example.test/acme/widgets');
      await expect(page.getByText('No metadata')).toBeVisible();

      const dup = await addRepo(page, 'https://git.example.test/acme/widgets');
      await expect(dup.getByText('is already registered in this namespace')).toBeVisible({ timeout: 10000 });
      await dup.getByRole('button', { name: 'Cancel', exact: true }).click();

      await page.getByRole('button', { name: 'Delete repository', exact: true }).click();
      await page.getByRole('dialog').getByRole('button', { name: 'Delete', exact: true }).click();
      await expect(page.getByText('No repositories yet.')).toBeVisible({ timeout: 10000 });
    } finally {
      await api.deleteNamespace(request, adminToken, slug);
    }
  });

  test('System Settings → Repositories manages the default namespace catalog', async ({ page, request }) => {
    const url = `https://git.example.test/system/${Date.now().toString(36)}`;
    await page.goto('/admin/repositories');
    await page.waitForLoadState('networkidle');

    const dialog = await addRepo(page, url);
    await expect(dialog).not.toBeVisible({ timeout: 10000 });
    const name = new URL(url).pathname.slice(1);
    await expect(page.getByRole('link', { name })).toBeVisible();

    const repos = await (await request.get(`${process.env.BASE_URL || 'http://localhost:5173'}/api/v1/namespaces/default/repositories`, {
      headers: { Authorization: `Bearer ${getAdminToken()}` },
    })).json();
    const created = repos.data.find((r: { url: string }) => r.url === url);
    expect(created).toBeTruthy();
    await api.deleteNamespaceRepository(request, getAdminToken(), 'default', created.id);
  });
});
```

If several catalog rows are on screen in the System Settings test (other specs' repos in the default catalog), the delete-by-button flow is ambiguous. That is why that test deletes through the API, scoped to its own URL.

- [ ] **Step 2: Run it against the dev server**

Run: `cd test/e2e && BASE_URL=http://localhost:5173 mise exec -- npx playwright test tests/projects/namespace-repositories.spec.ts --project=namespace`
Expected: 2 passed.

- [ ] **Step 3: Commit**

```bash
git add test/e2e/tests/projects/namespace-repositories.spec.ts
git commit -m "Add E2E coverage for repository catalog management"
```

---

### Task 6: Docs, the API rule, and the full gates

**Files:**
- Modify: `docs/ARCHITECTURE.md` (the "Async events" section, lines ~38-48; add a section after "Semantic search")
- Modify: `docs/claude/adding-an-event.md` (the periodic task list, line ~20)
- Modify: `api/CLAUDE.md` (`### Data and identity`)
- Modify: `RELEASE_NOTES.md`

- [ ] **Step 1: Architecture.** In `docs/ARCHITECTURE.md`, change the periodic task sentence to:

```markdown
- The `Scheduler` runs `PeriodicTask`s on intervals (`stats.summarize`, `sla.monitor`,
  `oncall.rotation`, `token.cleanup`, `repository.refresh`).
```

Add this section after "### Semantic search":

```markdown
### Source repositories

Namespaces keep a catalog of source repositories (`source_repositories`). Projects choose
which catalog repositories they use (`project_source_repositories`), and work items link to
0..* of their project's repositories (`work_item_source_repositories`). The pieces:

- `api/internal/vcs` normalizes URLs and picks the provider: `github` for github.com,
  `generic` (never synced) otherwise. `api/internal/vcs/github` fetches metadata from the
  GitHub REST API.
- Registering a repository, changing its token or asking for a refresh marks it `pending`
  and publishes `repository.sync` with only its ID.
- The worker's `RepoSyncTask` decrypts the optional per-repository token (`crypto.Encryptor`),
  fetches, and records `sync_status`, `sync_error` (an `errors.*` key) and `last_synced_at`.
  Not-found, auth and rate-limit failures are recorded and acknowledged. Other failures are
  recorded and redelivered.
- `repository.refresh` re-syncs up to 50 GitHub repositories every `REPO_SYNC_INTERVAL`
  (default 1h): those synced more than 24 h ago, or pending for over 10 minutes. It stops at
  the first rate limit.
- Without NATS, repositories stay `pending`.
- The default namespace's catalog is managed from System Settings → Repositories, and other
  namespaces' from Namespace Settings → Repositories.
```

- [ ] **Step 2: Event guide.** In `docs/claude/adding-an-event.md`, add `repository.refresh` to the periodic task list on line ~20, matching the architecture sentence.

- [ ] **Step 3: API rule.** Check the headroom first: `cd tools && mise exec -- go run ./claudemd -root .. -v`. Then add this to `api/CLAUDE.md` under `### Data and identity`, after the bcrypt/SHA-256 rule:

```markdown
- **Serialize a source repository only through `toSourceRepoResponse` (`api/internal/handler/source_repo.go`), and never add JSON tags to `model.SourceRepo`.** The struct carries the encrypted access token, and a tagged field ships it in every response that encodes the model. **Convention** — a credential in API responses and MCP output.
```

If `api/CLAUDE.md` has no headroom, the root `CLAUDE.md` rule ("move context into a guide rather than raise a budget") applies. Shorten the rule's why-clause instead of raising the budget.

- [ ] **Step 4: Release notes.** Add a "Source repositories" entry to `RELEASE_NOTES.md` in the file's existing format, under its newest unreleased heading. If no unreleased heading exists, add one in that same format. The entry says:
  - namespaces can register repositories (GitHub metadata synced, optional encrypted token);
  - projects choose their repositories;
  - work items link to repositories, from the item's Repositories tab, the create form and MCP;
  - the work item list filters by repository;
  - operators can tune `REPO_SYNC_INTERVAL`.

- [ ] **Step 5: Run every gate**

Run: `make test`
Expected: `test-api`, `test-mcp`, `test-web`, `lint-docs` and `lint-ci` all PASS.

Run: `cd web && mise exec -- npm run lint`
Expected: exit 0.

Run: `make test-e2e`
Expected: the full Docker suite passes, including the updated `settings-tabs.spec.ts` and both new specs.

- [ ] **Step 6: Commit**

```bash
git add docs/ARCHITECTURE.md docs/claude/adding-an-event.md api/CLAUDE.md RELEASE_NOTES.md
git commit -m "Document source repositories"
```

- [ ] **Step 7: Lessons check** (root `CLAUDE.md`, "Updating docs/claude/"). If a step in Parts 1–3 took a wrong turn that a future session would avoid with a note, add or extend a guide under `docs/claude/`, list it in `docs/claude/INDEX.md`, and commit it with this work. One example is the typed `SavedSearchFilters` struct silently dropping a new filter. If nothing qualifies, skip this step.
