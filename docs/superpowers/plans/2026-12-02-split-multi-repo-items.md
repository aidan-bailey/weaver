# Block multi-repo agent starts and split the item — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Refuse to start an agent session on a work item linked to more than one repository, and let the user split that item into one item per repository. Each new item blocks the original and can start its own session.

**Architecture:** A new check in `AgentSessionService.Start` refuses multi-repo items. A new `WorkItemService.Split` creates the items through the normal create path, adds `blocks` relations and moves the repository links, undoing its steps if one fails. It is exposed as `POST …/items/{n}/split` and as the MCP tool `split_work_item`. The web Start dialog shows a blocked state that opens a split dialog.

**Tech Stack:** Go (chi, in-package fakes, `httptest`), React + TanStack Query + i18next, Vitest (no DOM), the Go MCP server (`mark3labs/mcp-go`), Playwright with the loom stub.

**Spec:** `docs/superpowers/specs/2026-12-02-split-multi-repo-items-design.md`

## Global Constraints

- Every commit message starts with `[ADEVT-36]` and has no `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- Run Go and npm through `nix develop -c` (mise is absent on this machine), e.g. `nix develop -c bash -c 'cd api && go test ./internal/service/... -run X -race'`. Submit builds and test runs through `loom job run -d "<what>" -- <cmd>`.
- Every new error is `model.NewKeyedError(sentinel, "<key>", "<english>", params)`. Every key gets `errors.<key>` in `web/src/i18n/en.json` **and** the other eight locale files (`ar de es fr ja ko pt zh`), keeping `{{placeholders}}`. The locale files use flat dotted keys (`"agent.startTitle"`, `"errors.agent_repo_not_linked"`).
- New error keys and sentinels (exact):
  - `agent_multiple_repos`: `ErrUnprocessable`, params `{"count": "<n>"}`
  - `work_item_split_needs_repos`: `ErrUnprocessable`
  - `work_item_split_repo_unassigned`: `ErrUnprocessable`, params `{"name": "<repo>"}`
  - `work_item_split_repos_mismatch`: `ErrValidation`
  - `work_item_split_link_failed`: `ErrConflict`
  - `work_item_split_incomplete`: `ErrConflict`
- HTTP mapping: `ErrUnprocessable` → 422, `ErrValidation` → 400, `ErrConflict` → 409, all through `writeErrorFromService`.
- Byte limits: `model.MaxWorkItemTitleLen = 500`, `model.MaxWorkItemDescriptionLen = 100_000`. Truncation is in bytes, at a rune boundary.
- A repository's display name is `full_name` when it is set and non-empty, else `name`.
- Default split title: `<original title> (<repo>)`. Description: `Split from <DISPLAY-ID> for <repo>.`, then if the original has a description, `\n\n` and the original description.
- Never serialize `model.SourceRepo` directly; never add JSON tags to it.
- Web: every UI string comes from `t()`; API errors are shown with `getLocalizedError(err, t, 'fallback.key')`; a module a Vitest test imports must not import `@/api/client`. Run `npm run lint` in `web/` before finishing.

## Review Focus

1. **A title near 500 bytes or with multibyte characters.** The default title must fit in 500 bytes, keep the ` (<repo>)` suffix whole, and never split a rune. Task 2 tests a 498-byte title and a title of `é`s; Task 5 tests the same on the web side.
2. **A linked repository without `full_name`.** The title and description fall back to `name`. Task 2 and Task 5 test it.
3. **An original with no description.** The new description is the single `Split from …` line, with no trailing blank lines. Task 2 tests it.
4. **A stale or hand-written request:** a duplicated repository ID, a missing linked repository, or an extra one. Each is `work_item_split_repos_mismatch`. Task 2 tests all three.
5. **One linked repository with no loom workspace and one with.** Start is still blocked (the count is over every link), and the dialog shows the blocked state, not the old select. Task 1 and Task 5 test it.

---

### Task 1: Block Start on multi-repo items

**Files:**
- Modify: `api/internal/service/agent_session.go` (`pickRepo`, new `errAgentMultipleRepos`)
- Modify: `api/internal/service/agent_session_test.go` (`TestAgentStart_RepositoryChoice`, new test)
- Modify: `api/internal/handler/agent_session_test.go` (`newASHEnv`, new test)
- Modify: `web/src/i18n/*.json` (`errors.agent_multiple_repos`)
- Modify: `docs/ARCHITECTURE.md` ("Loom agent sessions" section)

**Interfaces:**
- Produces: error key `agent_multiple_repos` (`ErrUnprocessable`, param `count`).

- [ ] **Step 1: Write the failing service test** `TestAgentStart_MultipleRepos` in `agent_session_test.go`:
  - Build `newASEnv(t)`, append a second link (`second := e.repo; second.ID = uuid.New()`) **without** a workspace, and call `Start` with no `SourceRepositoryID` and then with `&e.repo.ID`.
  - Both calls must return `asKey(err) == "agent_multiple_repos"` and `errors.Is(err, model.ErrUnprocessable)`.
  - Assert nothing was written: `len(e.sessions.rows) == 0`, no key minted and no loom create. Read `asFakeKeys` and `asFakeLoom`'s recorded state the way `TestAgentStart_Rollback` does.
  - Repeat with both links having workspaces.
  - Remove the last block of `TestAgentStart_RepositoryChoice` (the "two candidates" cases): that behaviour is gone.
- [ ] **Step 2: Run it and see it fail.** `cd api && go test ./internal/service/ -run 'TestAgentStart_' -race`. Expected: FAIL on `agent_multiple_repos`.
- [ ] **Step 3: Implement.** In `pickRepo`, right after listing links: `if len(links) > 1 { return nil, errAgentMultipleRepos(len(links)) }`. Add `errAgentMultipleRepos(n int) error` next to the other `errAgent*` constructors with message `"this work item is linked to more than one repository; split it into one work item per repository"` and params `{"count": fmt.Sprint(n)}`. `pickRepo` already runs before the row is created, so nothing else moves. Update `StartAgentInput`'s and `pickRepo`'s doc comments: the item must have exactly one linked repository.
- [ ] **Step 4: Handler test** `TestAgentSessionHandler_StartMultipleRepos` in `api/internal/handler/agent_session_test.go`:
  - Give `newASHEnv` a variadic `extra ...model.SourceRepo`, appended to the `ashLinks` slice. Existing callers are unchanged.
  - `POST ashBase` with `{}` as a member on an env with one extra repository returns 422 and `ashErrorKey(t, w) == "agent_multiple_repos"`.
- [ ] **Step 5: Locales.** Add `errors.agent_multiple_repos` to `en.json`: `"An agent works in one repository, and this item is linked to {{count}}. Split it into one work item per repository."` Add a translation to each other locale, keeping `{{count}}`.
- [ ] **Step 6: Docs.** In `docs/ARCHITECTURE.md` "Loom agent sessions", add one bullet: a start needs exactly one linked repository (`agent_multiple_repos` otherwise), and `POST …/items/{itemNumber}/split` splits a multi-repo item (`WorkItemService.Split`, `api/internal/service/workitem_split.go`).
- [ ] **Step 7: Run.** `cd api && go test ./internal/service/ ./internal/handler/ -run 'AgentS' -race`, and `cd web && npx vitest run src/i18n`. Expected: PASS.
- [ ] **Step 8: Commit.** `git add` the files above, then `git commit -m "[ADEVT-36] Refuse to start an agent on an item linked to more than one repository"`.

### Task 2: `WorkItemService.Split`

**Files:**
- Create: `api/internal/service/workitem_split.go`
- Create: `api/internal/service/workitem_split_test.go`
- Modify: `api/internal/service/workitem_test.go` (failure hooks on `mockRelationRepo` and `mockWorkItemRepo`)
- Modify: `api/internal/service/workitem_source_repo_test.go` (failure hooks on `srFakeLinks`)

**Interfaces:**
- Consumes: `createWorkItem`, `CreateRelation`, `DeleteRelation`, `Delete`, `UnlinkItemRepo`, `LinkItemRepo`, `itemForRepoLinks`, `attachRepoSummaries` (all on `*WorkItemService`).
- Produces:
  ```go
  type SplitEntry struct {
      SourceRepositoryID uuid.UUID
      Title              string // blank → default title
  }
  func (s *WorkItemService) Split(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, entries []SplitEntry) ([]model.WorkItem, error)
  func splitTitle(original, repo string) string        // default title, ≤ MaxWorkItemTitleLen bytes
  func splitDescription(displayID, repo string, original *string) string
  func repoDisplayName(r *model.SourceRepo) string      // full_name if non-empty, else name
  ```

- [ ] **Step 1: Add the test hooks.**
  - `mockRelationRepo.createErr error`, returned first in `Create` when set.
  - `mockWorkItemRepo.createErrOn int`: when > 0, the `createErrOn`-th call to `Create` (counting from 1, all projects) returns `errors.New("insert failed")`. Count calls in a new field `creates int`. Tests set it relative to the count after setup: `e.s.itemRepo.createErrOn = e.s.itemRepo.creates + 2` fails the split's second create.
  - `srFakeLinks.unlinkErrOn int`: the Nth `Unlink` call (from 1) returns `errors.New("unlink failed")`. Count calls in `unlinks int`.
  - `srFakeLinks.linkErr error`: returned first by `Link`. Change `LinkMany` to insert into the map directly instead of calling `Link`, so `linkErr` hits only a direct link (the compensating re-link), not a create's links. `linkManyErr` already exists.
- [ ] **Step 2: Write the failing tests** in `workitem_split_test.go`. Build on `newSRItemEnv(t)`. Add a helper `splitEnv(t, n int)` that adds `n-1` more assigned repositories and creates an original item (type `bug`, priority `high`, labels `["x"]`, a milestone, an assignee member, a parent item, description `"Do it."`) linked to all `n`. Tests:
  - `TestSplit_Success`: with 2 repos, one titled `"API part"` and one blank:
    - It returns 2 items in request order, each with `Repositories` holding exactly its repository.
    - The blank one's title is `"<title> (acme/web)"`.
    - Type, priority, labels, milestone, assignee and parent are copied.
    - The description is `"Split from TEST-1 for acme/api.\n\nDo it."`.
    - The relation repo holds 2 `blocks` relations (source = new item, target = original).
    - `e.links.ListByWorkItem(original)` is empty.
  - `TestSplit_Validation`, table-driven, asserting the key and that the item, relation and link counts are unchanged:
    - 1 linked repo → `work_item_split_needs_repos`.
    - Missing, extra and duplicated repo IDs → `work_item_split_repos_mismatch`.
    - One link unassigned (`e.assignments` unassign) → `work_item_split_repo_unassigned`, with param `name` equal to that repository's name.
    - A 501-byte explicit title → `ErrValidation`.
    - A viewer → `ErrForbidden`.
  - `TestSplit_CompensatesCreateFailure`: `createErrOn = creates + 2`. It returns an error that wraps the insert failure (not `work_item_split_incomplete`). The first new item is soft-deleted, there are no relations, and the original still has both links.
  - `TestSplit_CompensatesLinkFailure`: `linkManyErr` set. It returns `work_item_split_link_failed`, the created item is deleted, and the original keeps its links.
  - `TestSplit_CompensatesRelationFailure`: `createErr` set on the relation repo. Both new items are deleted and the original keeps its links.
  - `TestSplit_CompensatesUnlinkFailure`: `unlinkErrOn = 2`. The original's links are all restored, the relations are gone and the new items are deleted.
  - `TestSplit_UndoFailureIsIncomplete`: `unlinkErrOn = 2` and `linkErr` set, so re-linking the first repository fails. It returns `work_item_split_incomplete` (`ErrConflict`).
  - `TestSplitTitle`:
    - `splitTitle("Fix it", "acme/api") == "Fix it (acme/api)"`.
    - A 498-byte ASCII title gives a result of exactly 500 bytes that ends in ` (acme/api)`.
    - A title of 300 `é` (600 bytes) gives `utf8.ValidString` true, ≤ 500 bytes, and the suffix intact.
  - `TestSplitDescription`:
    - With a nil description, and with a blank one, the result is `"Split from TEST-1 for acme/api."`.
    - With a 100 000-byte original, the result is ≤ 100 000 bytes and `utf8.ValidString`.
  - `TestRepoDisplayName`: `full_name` nil, `""` and set.
- [ ] **Step 3: Run them and see them fail.** `cd api && go test ./internal/service/ -run 'TestSplit|TestRepoDisplayName' -race`. Expected: FAIL to compile (`Split` undefined).
- [ ] **Step 4: Implement `workitem_split.go`.**
  - **Validation:**
    - Resolve the project and item with `itemForRepoLinks(ctx, info, projectKey, itemNumber, true)`.
    - List links with `s.repoLinks.ListByWorkItem`.
    - Validate in the spec's order: needs repos, then mismatch (build a set from the entries; reject duplicates, missing and extra), then unassigned, then titles.
  - **Building each new item:** build a `CreateWorkItemInput` per entry from the original's fields:
    - `Type`, `Priority`, `Visibility`, `AssigneeID`, `MilestoneID`, `QueueID`, `Labels`, `Complexity`, `CustomFields`, `ParentID`;
    - `Title` (explicit or `splitTitle`);
    - `Description` (`splitDescription`);
    - `RepositoryIDs: []uuid.UUID{repoID}`.
  - **Writes, in order:**
    1. For each entry: `s.Create(ctx, info, projectKey, input)`. Then `s.repoLinks.ListByWorkItem(newItem.ID, project.ID)`; if the repository is missing, fail with `work_item_split_link_failed`.
    2. For each new item: `s.CreateRelation(ctx, info, projectKey, newItem.ItemNumber, CreateRelationInput{TargetDisplayID: "<KEY>-<n>", RelationType: model.RelationBlocks})`, keeping the relation ID.
    3. For each repo: `s.UnlinkItemRepo(ctx, info, projectKey, itemNumber, repoID)`.
  - **Undo:** keep an undo stack of closures, pushing one after each successful write (Delete for an item, `DeleteRelation` for a relation, `LinkItemRepo` for an unlink). On failure, run the stack in reverse. Log each undo error with `log.Ctx(ctx).Error()` and the IDs. If any undo failed, return `work_item_split_incomplete`; otherwise return `fmt.Errorf("splitting work item: %w", err)`.
  - **Output:** on success, `s.attachRepoSummaries(ctx, items)` and return.
  - **Truncation:**
    - `splitTitle` cuts the original title to `MaxWorkItemTitleLen - len(suffix)` bytes, backing up to a rune start (`utf8.RuneStart`).
    - `splitDescription` cuts the original description the same way against `MaxWorkItemDescriptionLen - len(header) - 2`.
- [ ] **Step 5: Run.** `cd api && go test ./internal/service/ -race -cover`. Expected: PASS, with the package still ≥ 80%.
- [ ] **Step 6: Commit.** `git add` the four files, then `git commit -m "[ADEVT-36] Add WorkItemService.Split: one item per repository, blocking the original"`.

### Task 3: Split endpoint

**Files:**
- Create: `api/internal/handler/workitem_split.go`
- Create: `api/internal/handler/workitem_split_test.go`
- Modify: `api/internal/handler/workitem.go` (`handleWorkItemError`: `ErrUnprocessable` case)
- Modify: `api/internal/handler/paths.go` (`PathSplit = "split"`)
- Modify: `api/cmd/server/main.go` (route `r.Post("/"+handler.PathSplit, items.Split)` in the `{itemNumber}` group, beside the relations route)
- Modify: `web/src/i18n/*.json` (the five `errors.work_item_split_*` keys)

**Interfaces:**
- Consumes: `WorkItemService.Split`, `SplitEntry`.
- Produces: `func (h *WorkItemHandler) Split(w http.ResponseWriter, r *http.Request)`.
  - Request: `{"items":[{"source_repository_id":"<uuid>","title":"<optional>"}]}`.
  - Response: `201 {"data":{"items":[workItemResponse…]}}`, each built with `toWorkItemResponse(&item, projectKey, h.baseURL, chi.URLParam(r, "namespace"))`.

- [ ] **Step 1: Write the failing handler tests** in `workitem_split_test.go`. Reuse `newSRItemHandlerEnv` (from `workitem_source_repo_test.go`), add a second assigned repository, and link both to the env's item. Wire a chi router with `/{namespace}/projects/{projectKey}/items/{itemNumber}/split`. Tests:
  - `TestSplitHandler_Success`: returns 201; `data.items` has 2 entries, each with one entry in `repositories`; `GET` relations on the original lists 2 `blocks` rows whose `source_display_id` values are the new items.
  - `TestSplitHandler_Errors`, table-driven:
    - malformed JSON → 400;
    - a non-UUID `source_repository_id` → 400;
    - an item with 1 repo → 422 with `error_key` `work_item_split_needs_repos`;
    - a mismatched set → 400 `work_item_split_repos_mismatch`;
    - a viewer → 403;
    - no auth → 401.
- [ ] **Step 2: Run them and see them fail.** `cd api && go test ./internal/handler/ -run TestSplitHandler -race`. Expected: FAIL to compile.
- [ ] **Step 3: Implement.**
  - **Handler:** follow `CreateRelation`'s shape: auth, the item number, decode, `uuid.Parse` each ID (400 `"invalid source_repository_id"`), call `Split`, and send errors to `handleWorkItemError(w, r, err, "failed to split work item")`.
  - **Error mapper:** add `if errors.Is(err, model.ErrUnprocessable) { writeErrorFromService(w, http.StatusUnprocessableEntity, CodeValidationError, err); return }` to `handleWorkItemError`, before the `ErrValidation` case.
  - **Route:** add the path constant and the route.
- [ ] **Step 4: Locales.** In `en.json`:
  - `errors.work_item_split_needs_repos`: "Only an item linked to two or more repositories can be split."
  - `errors.work_item_split_repo_unassigned`: "{{name}} is no longer assigned to this project. Unlink it or assign it again, then split."
  - `errors.work_item_split_repos_mismatch`: "This item's repositories changed. Reload and try again."
  - `errors.work_item_split_link_failed`: "A new item couldn't be linked to its repository, so the split was undone."
  - `errors.work_item_split_incomplete`: "The split failed and couldn't be fully undone. Check this item's relations and repositories."

  Translate each into every other locale.
- [ ] **Step 5: Run.** `cd api && go test ./internal/handler/ -race -cover && go build ./...`, and `cd web && npx vitest run src/i18n`. Expected: PASS.
- [ ] **Step 6: Commit.** `git add` the files above, then `git commit -m "[ADEVT-36] Expose the split as POST /items/{n}/split"`.

### Task 4: MCP `split_work_item`

**Files:**
- Modify: `mcp/client.go` (`SourceRepo.FullName`, `ListItemRepos`, `SplitWorkItem`)
- Modify: `mcp/tools.go` (`splitWorkItemTool`, `handleSplitWorkItem`)
- Modify: `mcp/main.go` (`s.AddTool(splitWorkItemTool(), handleSplitWorkItem)`)
- Modify: `mcp/tools_repo_test.go`

**Interfaces:**
- Consumes: the endpoint from Task 3, and `GET …/items/{n}/repositories`.
- Produces:
  ```go
  FullName *string `json:"full_name"` // on SourceRepo
  func (c *Client) ListItemRepos(projectKey string, itemNumber int) ([]SourceRepo, error)
  type SplitItemInput struct { SourceRepositoryID string `json:"source_repository_id"`; Title string `json:"title,omitempty"` }
  func (c *Client) SplitWorkItem(projectKey string, itemNumber int, items []SplitItemInput) ([]WorkItem, error)
  ```
  - Tool `split_work_item`: `display_id` (required) and `titles` (optional object: a repository's name or full name → title).

- [ ] **Step 1: Write the failing test.** Extend `newRepoServer`: a `GET` on the item's links path returns two repositories (one with `full_name`), and a `POST /api/v1/default/projects/TF/items/141/split` records its body and returns two items (`TF-142`, `TF-143`). Then `TestSplitWorkItemSendsEveryLinkedRepo`:
  - Call the handler with `titles: {"acme/web": "Web part"}`.
  - The recorded body lists both repository IDs in link order, with `title` `"Web part"` on the matching one and omitted on the other.
  - The output text contains `TF-142` and `TF-143` and both repository names.
  - Use `useServer` per `mcp/CLAUDE.md`.
- [ ] **Step 2: Run it and see it fail.** `nix develop -c bash -c 'cd mcp && go test ./... -run TestSplitWorkItem -race'`. Expected: FAIL to compile.
- [ ] **Step 3: Implement.**
  - Resolve with `getClientForDisplayID`, and return `prompt` first if it is non-empty.
  - Match a `titles` key against `Name`, then against `FullName`.
  - Write the description: "Split a work item linked to several repositories into one work item per repository. Each new item blocks the original and takes its repository, so each can start its own agent session."
  - Output one line per item: `<display_id>  <title>  (<repo>)`.
- [ ] **Step 4: Run.** `cd mcp && go test ./... -race`. Expected: PASS.
- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-36] Add the split_work_item MCP tool"` with those four files.

### Task 5: Web data layer and pure helpers

**Files:**
- Modify: `web/src/api/workitems.ts` (`splitWorkItem`)
- Modify: `web/src/hooks/useWorkItems.ts` (`useSplitWorkItem`)
- Modify: `web/src/utils/agentSession.ts` (`agentStartBlocked`, `repoDisplayName`, `defaultSplitTitle`)
- Modify: `web/src/utils/agentSession.test.ts`

**Interfaces:**
- Produces:
  ```ts
  export interface SplitItemInput { source_repository_id: string; title?: string }
  export async function splitWorkItem(projectKey: string, itemNumber: number, items: SplitItemInput[]): Promise<WorkItem[]>
  export function useSplitWorkItem(projectKey: string, itemNumber: number) // useMutation<WorkItem[], unknown, SplitItemInput[]>
  export function agentStartBlocked(repos: WorkItemRepo[]): boolean         // repos.length > 1
  export function repoDisplayName(r: { name: string; full_name: string | null }): string
  export function defaultSplitTitle(title: string, repoName: string): string // ≤ 500 UTF-8 bytes
  ```

- [ ] **Step 1: Write the failing tests** in `agentSession.test.ts`:
  - `agentStartBlocked`: false for 0 and 1 repos; true for 2, including when one has no `loom_workspace`.
  - `repoDisplayName`: `full_name` null, `''` and set.
  - `defaultSplitTitle`:
    - `('Fix it', 'acme/api')` gives `'Fix it (acme/api)'`.
    - A 498-char ASCII title gives exactly 500 bytes (`new TextEncoder().encode(r).length`) ending in ` (acme/api)`.
    - `'é'.repeat(300)` gives ≤ 500 bytes, no U+FFFD when round-tripped through `TextDecoder`, and the suffix intact.
- [ ] **Step 2: Run them and see them fail.** `cd web && npx vitest run src/utils/agentSession.test.ts`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - **`defaultSplitTitle`:** must match the server's `splitTitle`. Trim code points from the end of the title until the bytes fit.
  - **`splitWorkItem`:** posts to `${nsPrefix()}/projects/${projectKey}/items/${itemNumber}/split` and returns `res.data.data.items`.
  - **`useSplitWorkItem`:** on success, invalidates `['projects', projectKey, 'items']` (which covers the item, its relations and its repositories by prefix) and `agentSessionKey(projectKey, itemNumber)`.
  - **Keep the test client-free:** `agentSession.ts` must stay free of `@/api/client` (it imports types only).
- [ ] **Step 4: Run.** `cd web && npx vitest run && npm run typecheck`. Expected: PASS.
- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-36] Add the web split call and the blocked-start helpers"` with those four files.

### Task 6: Start dialog blocked state and split dialog

**Files:**
- Modify: `web/src/components/agent/StartAgentModal.tsx`
- Create: `web/src/components/agent/SplitWorkItemModal.tsx`
- Modify: `web/src/components/agent/AgentButton.tsx`, `web/src/components/agent/AgentTab.tsx` (only if they need the item's title for the split dialog; see Step 1)
- Modify: `web/src/i18n/*.json`

**Interfaces:**
- Consumes: `useItemRepos`, `useWorkItem`, `useSplitWorkItem`, `agentStartBlocked`, `repoDisplayName`, `defaultSplitTitle`, `useNamespacePath`.
- Produces: `SplitWorkItemModal({ projectKey, itemNumber, displayId, onClose }: { projectKey: string; itemNumber: number; displayId: string; onClose: () => void })`.

- [ ] **Step 1: Blocked state in `StartAgentModal`.**
  - When `agentStartBlocked(repos ?? [])`, render instead of the form:
    - a paragraph with `t('agent.multiRepoExplain', { count: repos.length })`;
    - a list of `repoDisplayName(r)`;
    - `t('agent.multiRepoSplitHint')`;
    - buttons **Cancel** (`common.cancel`) and **Split into N items** (`t('agent.splitInto', { count })`).
  - The split button sets local state that renders `SplitWorkItemModal` in place of the Start modal (same `onClose`).
  - The modal title stays `agent.startTitle`.
  - Read the item's title through `useWorkItem(projectKey, itemNumber)` inside `SplitWorkItemModal`, so the callers' props stay unchanged.
- [ ] **Step 2: `SplitWorkItemModal`.**
  - **While editing:**
    - Title `t('agent.splitTitle', { displayId })`.
    - One row per linked repository: the repository's display name and an `Input` labelled `t('agent.splitItemTitle', { repo })`, prefilled with `defaultSplitTitle(item.title, repoDisplayName(r))`.
    - The note `t('agent.splitNote')`.
    - An error line through `getLocalizedError(err, t, 'agent.splitFailed')`.
    - **Cancel** and **Split**, disabled while pending. Split sends every row; an unchanged title is sent anyway, since the server accepts it.
  - **On success:**
    - Replace the body with `t('agent.splitDone', { count })`.
    - List each new item as a `Link` to `p(\`/projects/${projectKey}/items/${n}\`)`, showing its display ID and title.
    - Show a **Done** button that calls `onClose`.
- [ ] **Step 3: Locales.** Add to `en.json`, then translate each into every other locale, keeping placeholders and `_one`/`_other` pairs:

  | Key | English |
  |---|---|
  | `agent.multiRepoExplain_one` | "An agent works in one repository. This item is linked to {{count}}." |
  | `agent.multiRepoExplain_other` | "An agent works in one repository, and this item is linked to {{count}}." |
  | `agent.multiRepoSplitHint` | "Split it into one work item per repository. Each new item blocks this one, and each can start its own agent." |
  | `agent.splitInto_one` / `agent.splitInto_other` | "Split into {{count}} item" / "Split into {{count}} items" |
  | `agent.splitTitle` | "Split {{displayId}}" |
  | `agent.splitItemTitle` | "Title for {{repo}}" |
  | `agent.splitNote` | "Each new item blocks this one and takes its repository. This item keeps no repository." |
  | `agent.split` | "Split" |
  | `agent.splitDone_one` / `agent.splitDone_other` | "Created {{count}} item:" / "Created {{count}} items:" |
  | `agent.splitFailed` | "The item couldn't be split." |
  | `common.done` | "Done" (only if it doesn't exist already) |
- [ ] **Step 4: Run.** `cd web && npm run lint && npm run typecheck && npx vitest run`. Expected: PASS.
- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-36] Explain a blocked start and split the item from the Start dialog"` with the files above.

### Task 7: E2E: block, split, start a part

**Files:**
- Modify: `test/e2e/tests/workitems/agent-session.spec.ts`
- Modify: `test/e2e/lib/api.ts` (`listRelations`, `listItemRepositories`, if they don't exist)

**Interfaces:**
- Consumes: the UI strings from Task 6 and the endpoint from Task 3.
- Produces:
  ```ts
  listRelations(request, token, projectKey, itemNumber): Promise<{ source_display_id: string; target_display_id: string; relation_type: string }[]>
  listItemRepositories(request, token, projectKey, itemNumber): Promise<{ id: string }[]>
  ```

- [ ] **Step 1: Write the test** `'a multi-repo item is blocked, splits into one item per repo, and a part starts an agent'`:
  - **Setup:** reuse `setUp`, then create, map (`LOOM_WORKSPACE`), assign and link a second repository.
  - **Blocked state:**
    - Open the item and click **Start agent**.
    - Expect the text `This item is linked to 2` and both repository names.
    - The `Repository` combobox is absent.
  - **Split:**
    - Click **Split into 2 items** and change the first title to `API part`.
    - Click **Split** and expect `Created 2 items:` with two links.
  - **Check through the API:**
    - The original has 0 repositories.
    - Its relations hold 2 rows with `relation_type` `blocks`, whose `target_display_id` is the original.
    - Each new item has exactly one repository.
  - **Start a part:**
    - Click the first link and then **Start agent**.
    - The Repository combobox shows that repository, and **Start agent** succeeds (the dialog closes and the stub records a session whose title starts with the new display ID).
  - **Cleanup:** follow the existing tests' cleanup in `finally`.
- [ ] **Step 2: Run it.** Use the dev-server path for one spec (`docs/claude/e2e-dev-server.md`), or submit `make test-e2e` as a loom job. Expected: PASS, and the other agent-session tests still PASS.
- [ ] **Step 3: Commit.** `git commit -m "[ADEVT-36] Cover the blocked start and split end to end"` with those files.
