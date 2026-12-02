---
status: draft
date: 2026-12-02
---

# One repository per agent session: block multi-repo starts and split the item

Work item: ADEVT-36 (parent ADEVT-33, Loom Integration).

## Intent

A loom agent session runs in one repository's worktree. It can commit to that repository only. Today a work item linked to several repositories can still start a session: the Start dialog (`web/src/components/agent/StartAgentModal.tsx`) lets the user pick one linked repository, and `AgentSessionService.pickRepo` (`api/internal/service/agent_session.go`) accepts any linked repository named in the request. The agent then works in one repository and quietly ignores the rest of the item's scope.

This change makes the rule explicit. One work item gets one repository, and one session works in it. Work that touches several repositories becomes several work items, one per repository. Each new item blocks the original, which stays as the umbrella that tracks the whole piece of work.

## Goals

1. **Block the start.** Starting an agent session is refused, in the API and in the web app, when the work item is linked to more than one repository. The UI says why.
2. **Offer the split.** When a start is blocked, the UI offers to split the item into one work item per linked repository.
3. **Link the split.** Each new item **blocks** the original (a `blocks` relation, source = new item, target = original). The repository links move from the original to the new items. The original ends with no linked repository.
4. **Start each part.** Each new item has exactly one repository, so it can start its own agent session.
5. **Agents can split too.** The split is one API call, also exposed as an MCP tool.

Acceptance criteria (from ADEVT-36):
- Starting an agent session is blocked when the work item is linked to more than one repository, and the UI explains why.
- The user is prompted to split the work into dependent work items, each linked to a single repo.
- The split items are linked to the original with dependency (blocks / blocked by) relations.
- Each split item can start its own agent session.

## Non-goals

- Ordering between the new items (for example "api blocks web"). Users add those links afterwards with the existing relation list.
- Blocked badges, ready filters, cycle checks and unblock notifications. The "blocking issues" work (branch `aidanb/blocking-issues`, design `docs/superpowers/specs/2026-12-02-blocking-dependencies-design.md` on that branch) builds them on the same `blocks` rows. Once it lands, the umbrella shows Blocked until every part is done, with nothing more needed here.
- Splitting an item that is linked to zero or one repository.
- Choosing a subset of repositories to split. Every linked repository gets an item. A user who wants fewer unlinks the extra repositories first.
- Changing how sub-items work. The split creates dependency links, not parent/child links.

## Anti-goals

These would count as a failure even if every feature works:
- A breaking change to the Start endpoint. The `source_repository_id` field stays accepted (see Start rule).
- A failed split that leaves a half-split state behind without saying so. A split either completes, or undoes what it did, or (if the undo itself fails) returns an error that says the item may be partly split.
- A new item that a later agent session can't start because a field copied from the original is invalid for the new item.

## Approaches considered

| Approach | Trade-off |
|---|---|
| **A split endpoint (chosen)** | `POST /api/v1/{ns}/projects/{projectKey}/items/{itemNumber}/split` does the whole split server-side, with compensation on failure. It has handler tests, and the MCP server calls it as one tool. More backend code. |
| Web dialog only | The dialog calls the existing endpoints in sequence (create with `repository_ids`, create relation, unlink repository). No API change, but a mid-way failure leaves a half-split item for the user to fix. The logic is tested only through E2E, and MCP agents have to repeat the steps by hand. |

The owner chose **the split endpoint**.

For what happens to the original, the owner chose **the umbrella**: the new items block it, and its repository links move to them. The alternatives were to keep the links on the original as well (the same repository on two items), or to keep one repository on the original and split off only the others.

## Design

### Start rule (`AgentSessionService.Start` / `pickRepo`)

- Count **every** linked repository, with or without a loom workspace. If the item has more than one, `Start` returns a new keyed error before it does anything else that has side effects:
  `model.NewKeyedError(model.ErrUnprocessable, "agent_multiple_repos", "this work item is linked to more than one repository; split it into one work item per repository", map[string]string{"count": "<n>"})`.
  This check runs whether or not `source_repository_id` is set.
- With exactly one linked repository, behaviour is unchanged. `source_repository_id` is still accepted. If it names that repository, the start goes ahead. If it names anything else, the start fails with the existing `agent_repo_not_linked`. A repository without a workspace still fails with `agent_repo_no_workspace`.
- With zero linked repositories, behaviour is unchanged (`agent_repo_not_linked`).
- The check runs at start only. A live session whose item gains a second repository keeps running.
- `errors.agent_multiple_repos` is added to `web/src/i18n/en.json` and every other locale, with the `{{count}}` placeholder.

### Split service (`WorkItemService.Split`, new, in `api/internal/service/workitem_split.go`)

Input: the caller, the project key, the item number, and a list of `{SourceRepositoryID uuid.UUID, Title string}`.

Validation, in order. Each failure is a keyed error and nothing is written:
1. The caller holds owner, admin or member in the project (the same roles as `Create`). Otherwise `ErrForbidden`, or `ErrNotFound` for a non-member, as `Create` does.
2. The item exists and is not soft-deleted.
3. The item has at least two linked repositories. Otherwise `ErrUnprocessable`, key `work_item_split_needs_repos`.
4. The request lists every linked repository exactly once and nothing else. Otherwise `ErrValidation`, key `work_item_split_repos_mismatch`. The web client always sends the full set. The rule keeps a stale client (one that loaded the links before another user changed them) from splitting the wrong set.
5. Every linked repository is still assigned to the project (`WorkItemSourceRepo.Assigned`). A link to an unassigned repository can't be created on a new item: `createWorkItem` refuses it through `assignedRepo`, and the compensating re-link would refuse it too. So an unassigned link fails up front with `ErrUnprocessable`, key `work_item_split_repo_unassigned`, param `name` (the first such repository's `full_name` or `name`). The user unlinks it, or has it re-assigned to the project, and splits again. The Start check still counts unassigned links: the item still names that repository as part of its scope.
6. Each title, when given, passes `validateWorkItemTitle`. An empty or blank title is replaced by the default title (below) before validation.

Each new item is built from the original:
- **Copied:** type, priority, visibility, assignee, milestone, queue, labels, complexity, custom fields, and the original's parent (so the parts are siblings under the same parent, if any). A copied field the create path would now refuse is dropped instead of failing the split (found in the final review): an assignee who left the project or became a viewer or customer, a complexity the project no longer allows, and a parent in another project where the caller can't add items.
- **Not copied:** status (the new item gets its type's initial status, as any create does), due date, watchers, attachments, comments, time entries, sub-items.
- **Title:** the request's title, or by default `<original title> (<repo>)`, where `<repo>` is the repository's `full_name` if set, else its `name`. If the default would exceed the title length limit (counted in bytes, as `validateWorkItemTitle` does), the original title is truncated to fit, at a rune boundary, keeping the suffix.
- **Description:** a first line `Split from <DISPLAY-ID> for <repo>.`, a blank line, then the original description if it has one. If the result would exceed the description limit (in bytes), the original description is truncated to fit, at a rune boundary.
- **Repository:** exactly the one repository from its request entry.

Order of writes:
1. For each entry, create the item through the same create path `Create` uses (`createWorkItem` with the computed input and `RepositoryIDs` holding the one repository), so numbering, events, notifications, SLA and indexing behave as for any create. `linkReposOnCreate` only logs a failed link and still returns the item, so after each create, Split lists the new item's links and treats a missing repository as a failure of this step (keyed `ErrConflict`, `work_item_split_link_failed`), which triggers compensation. The shared create path is not changed.
2. For each new item, create the relation *new item blocks original* through `CreateRelation` (`relation_type = "blocks"`, called on the new item with the original as target).
3. Unlink every repository from the original (the same path as `DELETE /items/{n}/repositories/{linkId}`).

Compensation, if any step fails:
- Undo what came before it in reverse: re-link the repositories already unlinked from the original, delete the relations already created, soft-delete the items already created (through the normal delete path, so their events and index entries behave as for any delete).
- If the undo succeeds, return the original error, wrapped with context.
- If an undo step fails, log it with `log.Ctx(ctx)` and the IDs involved, and return `ErrConflict` with key `work_item_split_incomplete`, so the user knows the item may be partly split and can check its relations and repositories.

Once validation passes, the writes and their undo run on a context the client can't cancel (`context.WithoutCancel`), so a disconnect can't stop the split between a committed insert and the step that records its undo.

No transaction: the services don't share one today, and creating an item goes through events and indexing that a rollback wouldn't undo either.

A live agent session on the original (possible only for sessions started before this change) does not block the split. The session keeps its own repository and workspace.

Side effects that compensation does not undo are accepted: notifications already sent for a new item (creation, and assignment through the copied assignee), the item numbers it used, and the activity events of the creates, links and deletes. Failures should be rare, and each is visible in the activity log.

Concurrent splits of the same item are not locked against. The web dialog disables Split while the request is pending. After one split completes, a second fails validation, because the original has no repositories left. Two splits that truly overlap can create duplicate items; that is accepted and visible.

Output: the created items, in the request's order, each enriched with its repository summaries (as `Get` does through `attachRepoSummaries`) so the response matches `GET /items/{n}`.

### HTTP

- `POST /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/split`, routed next to the other item sub-routes in `api/cmd/server/main.go`, with a path constant in `api/internal/handler/paths.go`.
- Request: `{"items": [{"source_repository_id": "<uuid>", "title": "<optional>"}]}`. A malformed body or UUID returns 400 like the other handlers.
- Response: `201` with `{"data": {"items": [<work item response>…]}}`, each item shaped by the same response function as `GET /items/{n}`.
- Status codes: `ErrUnprocessable` → 422 (`work_item_split_needs_repos`, `work_item_split_repo_unassigned`), `ErrValidation` → 400 (`work_item_split_repos_mismatch`, title errors), `ErrConflict` → 409 (`work_item_split_link_failed`, `work_item_split_incomplete`), with the key and params in the body as other keyed errors carry them. The work item handlers' error mapper (`handleWorkItemError`) has no `ErrUnprocessable` case today, so it gains one mapping to 422.
- Every new error key gets `errors.<key>` in `en.json` and every other locale.

### MCP (`mcp/`)

- A new tool `split_work_item` with `display_id` and an optional `titles` map (repository name or full name → title). The tool lists the item's linked repositories through a new MCP client method over the existing `GET …/items/{n}/repositories` (which returns `full_name`), builds the request with every one of them, and prints each new item's display ID, title and repository.
- The MCPB manifest sets `tools_generated: true`, so it needs no change.

### Web

- **Data layer.** `splitWorkItem(projectKey, itemNumber, items)` in `web/src/api/workitems.ts` and a `useSplitWorkItem` mutation in `web/src/hooks/useWorkItems.ts`. On success it invalidates the item, its relations, its repositories, its agent session view and the work item lists.
- **Start dialog.** `StartAgentModal` reads the item's linked repositories (it already does, through `useItemRepos`). When there are two or more, it shows the blocked state instead of the repository select and instructions:
  - an explanation: an agent session works in one repository, this item is linked to N, and splitting it creates one work item per repository that blocks this one;
  - the list of linked repositories;
  - buttons **Cancel** and **Split into N items**. The second opens the split dialog in place of the Start dialog.
  The pure decision (blocked or not) goes in `web/src/utils/agentSession.ts` with a unit test.
- **Split dialog** (`web/src/components/agent/SplitWorkItemModal.tsx`, new):
  - one row per linked repository: the repository's name and an editable title field prefilled with the default title. The default-title function is pure, in `web/src/utils/agentSession.ts`, with a unit test, and matches the server's rule.
  - a line saying each new item will block this one and take its repository, and that this item will keep no repository.
  - **Cancel** and **Split**. Errors show through `getLocalizedError`.
  - On success, the dialog shows the new items' display IDs as links to their pages and a **Done** button. Each new item starts its own session from its own page.
- The header's Start agent button and the Agent tab's Start button stay as they are. Both open `StartAgentModal`, which shows the blocked state when it applies.
- Every new string goes in `en.json` and every other locale.

### Tests

- **Service tests** (`api/internal/service/agent_session_test.go`): Start refuses two linked repositories (with and without workspaces, with and without `source_repository_id`); one repository still starts; the refusal happens before any row, key or loom call.
- **Handler tests** (`api/internal/handler/agent_session_test.go`): `POST …/agent-session` on a two-repo item returns 422 with `agent_multiple_repos`.
- **Split handler tests** (a new `api/internal/handler/workitem_split_test.go`): a successful split (items created, fields copied, titles defaulted and overridden, relations `blocks` new → original, original left with no repositories); fewer than two repos; a mismatched repository set; a viewer forbidden; a malformed body.
- **Split service tests**: compensation after a create fails, after a relation fails and after an unlink fails, each undoing the earlier steps; a failed undo returns `work_item_split_incomplete`; title and description truncation.
- **MCP test**: the tool builds the full repository set and prints the new items.
- **Web unit tests**: the blocked decision and the default title.
- **E2E** (`test/e2e/tests/workitems/agent-session.spec.ts`, with the existing loom stub): link two repositories, open Start agent, see the explanation, split, see the two new items with one repository each and a `blocks` relation to the original, open one and start its session.

## Owner's decisions

- The original becomes the umbrella: the new items block it and take its repository links.
- The split is a server-side endpoint, also exposed through MCP.
- Build on the existing `blocks` relations; the blocking-dependencies work adds badges and unblocking on top.

## Calls made in this design (not raised with the owner)

- The start check counts every linked repository, including ones without a loom workspace.
- Every linked repository gets an item; there is no partial split.
- The request must list exactly the linked repositories (protects against stale clients).
- The fields copied to new items, the default title `<title> (<repo>)` and the description prefix.
- The new items share the original's parent.
- No transaction; compensation instead, with `work_item_split_incomplete` if the undo fails.
- A live session on the original doesn't block a split.
- A link to a repository no longer assigned to the project refuses the split up front (`work_item_split_repo_unassigned`), but still counts toward the Start block.
- Split checks each new item's repository link itself instead of changing the shared create path, which only logs a failed link.
- No lock against concurrent splits; notifications and item numbers from a compensated split stay spent.
- The work item error mapper gains `ErrUnprocessable` → 422.
- The split response attaches repository summaries; the MCP client gains a list-item-repositories method.
- The split happens from the Start dialog only. There is no separate Split action in the item's menu.

## Left to the builder

- The exact component layout and wording of the explanation, within the strings above.
- Whether `Split` reuses `createWorkItem` directly or a small wrapper, as long as numbering, events and indexing match a normal create.
- The MCP tool's output formatting.
