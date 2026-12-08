# Agents dock Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move a work item's agent chat out of the item page's Agent tab into an app-wide Agents dock, a column beside any page with a strip of your agents. Clicking a chip opens that agent's item beside its chat.

**Architecture:**
- **API.** One new endpoint, `GET /api/v1/user/agent-sessions`: the needs-you query without its group and close filters, sorted for the strip.
- **Provider.** An `AgentDockProvider`, mounted in `AppShell`, holds:
  - the open state and its preference;
  - the one-dock-at-a-time rule with the assistant;
  - which item the dock is on;
  - the reply drafts.
- **Three container-agnostic parts**, the room left for a later workspace page:
  - `useMyAgentSessions`;
  - `AgentSessionList`, the strip;
  - `AgentSessionPane`, `AgentTab` reworked. It's addressed by namespace, project key and item number, and sends every request to that namespace.

**Tech Stack:** Go (chi, `database/sql`), React 19 + TypeScript, TanStack Query v5, react-router, i18next (9 locales), Tailwind, Vitest (no DOM), Playwright with the loom stub.

**Spec:** `docs/superpowers/specs/2026-12-08-agents-dock-design.md` (approved). Read it with this plan; the plan does not repeat its reasons.

## Global Constraints

- **Loom is optional.** With `loom_enabled` off there's no button and no dock, and `?tab=agent` does nothing. A customer-only user (`isCustomerOnly`, `web/src/utils/sidebarNav.ts`) gets none of it either.
- **No breaking API change.** The only API change is the new endpoint.
- **`web/CLAUDE.md` rules:**
  - every new string in `web/src/i18n/en.json` and all 8 other locale files, translated, with `{{var}}` placeholders kept;
  - no native `title` tooltips;
  - never a `<Modal>` over a `<Modal>`;
  - `overflow-x-clip`, never `overflow-hidden`, near sticky chrome;
  - read a mutation's result with `mutateAsync` where it can run twice;
  - unit-test only pure, client-free modules.
- **Preferences:** `agent_dock_open` (boolean) and `agent_dock_width` (number), saved like `assistant_open` and `assistant_width`.
- **Dock width:** 420 px by default, 320 px minimum, at most 60% of the viewport. Reuse `web/src/utils/assistantWidth.ts` unchanged.
- **Polling:**
  - the shown agent's session view: every 5 s while the dock is open (`AGENT_POLL_OPEN_MS`);
  - `GET /user/agent-sessions`: every 30 s, only while the dock is open;
  - the top-bar count: the existing `useNeedsYouCount` query;
  - with the dock closed, nothing new polls.
- **User-facing names:**
  - the dock's title: "Agents";
  - the top-bar toggle's accessible name: "Agents panel";
  - the empty strip's text: "No agents are running for you. Start one from an item assigned to you."
- **Shortcut:** `Ctrl+;` (`Cmd+;` on macOS) toggles the dock, works from inputs, and is listed in the shortcuts dialog.
- **The item page and the sticky chrome stay sticky.** That covers the top bar, the desktop sidebars, and the item page's header and properties panel (`test/e2e/tests/navigation/sticky-chrome.spec.ts`).
- **Commits:**
  - prefix every message with `[ADEVT-405]`;
  - stage by path (`git add <paths>`), never `-a`, `-A` or `.`;
  - never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- **Toolchain:** mise isn't installed on this machine, so run Go, npm and make through `nix develop -c …`.
- **Builds and tests go through loom's queue**, in the foreground: `loom job run -d "<what>" -- nix develop -c sh -c '<cmd>'`.
- **Run `npm ci` once** before the first web check: `cd web && npm ci`, through the same wrapper.
- **E2E, one spec:** follow `docs/claude/e2e-one-spec-docker.md`, using a compose project of your own (`-p weaver-e2e-adevt405`).
- **E2E, the full suite:** `loom job submit --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`.
- **Never run `npm ci` (or `make test`) while an E2E image is building.** The build copies `web/node_modules`.

## Review Focus

1. **A session that ends while the dock shows it** (closed elsewhere, or loom lost it). The pane shows the ended state, and the strip drops the chip at once rather than after 30 s. Test: the `rowOutOfDate` ended and replaced cases (Task 3).
2. **Two items with the same project key and number in different namespaces.** Only the right chip is highlighted, and the pane's requests go to the item's own namespace. Tests: the `sameDockItem` and `paneNamespace` cases (Task 3), and `agents-dock-namespace.spec.ts` (Task 8).
3. **The dock opens before the namespace list has loaded** (the active namespace is still unknown). The pane's requests still go to the item's namespace, never to whatever `nsPrefix()` holds. Test: `paneNamespace('default', undefined)` returns `'default'` (Task 3).
4. **An unsaved comment on the item page when a chip is clicked.** The navigation guard's "Unsaved comment" dialog asks first, and "Keep editing" stays on the page. Test: case 2 in `agents-dock.spec.ts` (Task 8).
5. **Loom off, or a customer-only user.** There's no button, no dock and no shortcut, and `?tab=agent` is cleared with no effect. Test: the `dockAvailable` cases (Task 3).

## Decisions this plan adds (for the user to check)

1. **The shortcut is `Ctrl+;`.** It's free in `useKeyboardShortcut`'s callers and sits beside the assistant's `Ctrl+.`.
2. **Off an item page, the dock stays on the last item it showed**, including an item it fell back to as the first chip. A new agent that sorts ahead never swaps the pane under you.
3. **When the shown agent's live read disagrees with its row in the strip, the dock refreshes the strip and the needs-you count**, as the Feed entry does today. Chips and the badge catch up in seconds, not 30 s, and the strip needs no live status of its own.
4. **While a session is live, "Earlier sessions (N)" swaps the pane body to the archives**, hiding the conversation without unmounting it. "Back to the chat" swaps back.
5. **The pane allows Start and Close for a global admin or an owner, admin or member role.** This is the API's write roles. The item page today counts any role but viewer, which would include customer.
6. **The one-dock-at-a-time check is E2E-tested in `test/e2e/tests/admin/assistant.spec.ts`.** That's the only spec where the assistant is on, and it runs as its own admin.

---

### Task 1: API: `GET /api/v1/user/agent-sessions`

**Files:**
- Modify: `api/internal/repository/loom_session.go` (`needsYouForUserQuery` and `NeedsYouForUser`, about lines 538–600)
- Test: `api/internal/repository/loom_session_test.go`
- Modify: `api/internal/service/agent_session.go` (the `AgentSessionRepository` interface, about lines 47–70; `ListNeedsYou`, about line 758)
- Test: `api/internal/service/agent_session_test.go` (the `asFakeSessions` fake; beside `TestAgentSessionService_ListNeedsYou`)
- Modify: `api/internal/handler/agent_session.go` (`ListNeedsYou`, about line 245)
- Test: `api/internal/handler/agent_session_test.go` (the `ashSessions` fake, line 83; the `serve` router, about lines 386–401; beside `TestAgentSessionHandler_ListNeedsYou`)
- Modify: `api/cmd/server/main.go:707`

**Interfaces:**
- Produces:
  - `(*LoomSessionRepository).ActiveForUser(ctx context.Context, userID uuid.UUID) ([]model.NeedsYouLoomSession, error)`
  - `AgentSessionRepository.ActiveForUser` (same signature)
  - `(*AgentSessionService).ListMine(ctx context.Context, info *model.AuthInfo) ([]model.NeedsYouLoomSession, error)`
  - `(*AgentSessionHandler).ListMine(w, r)`, routed as `GET /user/agent-sessions`
  - Each row is the needs-you row JSON (`needsYouAgentSessionResponse`).

- [ ] **Step 1: Write the failing repository shape test**

Go tests never reach Postgres here, so the query text is the contract, as for needs-you.

```go
// activeForUserQuery runs only against Postgres. This pins what the Agents
// dock's strip relies on: the user's active sessions on items assigned to
// them, closing ones kept, in projects they can read, waiting-on-you first,
// then oldest first.
func TestActiveForUserQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"ls.ended_at IS NULL",
		"w.assignee_id = $1",
		"JOIN project_members pm ON pm.project_id = p.id AND pm.user_id = $1",
		"pm.role IN ('owner', 'admin', 'member', 'viewer')",
		"w.deleted_at IS NULL",
		"p.deleted_at IS NULL",
		"JOIN namespaces ns ON ns.id = p.namespace_id",
		"LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL",
		"ORDER BY COALESCE(ls.session_group = 'needs_you', false) DESC, " +
			"COALESCE(ls.session_group = 'your_turn' AND ls.verdict = 'done', false) DESC, ls.created_at ASC, ls.id ASC",
	} {
		if !strings.Contains(activeForUserQuery, want) {
			t.Errorf("activeForUserQuery lacks %q", want)
		}
	}
	for _, unwanted := range []string{"close_requested_at IS NULL", "ls.session_group = 'needs_you' OR"} {
		if strings.Contains(activeForUserQuery, unwanted) {
			t.Errorf("activeForUserQuery has %q", unwanted)
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail to compile**

Run: `loom job run -d "ADEVT-405 repo test" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -run "ActiveForUser|NeedsYou" -race'`
Expected: FAIL, `undefined: activeForUserQuery`.

- [ ] **Step 3: Implement `activeForUserQuery` and `ActiveForUser`**

1. Move the shared `SELECT … FROM … WHERE` of `needsYouForUserQuery` into one string, `assignedActiveSessionsSelect`. That's everything from `SELECT` through `pm.role IN (…)`, minus `ls.close_requested_at IS NULL`.
2. Build `needsYouForUserQuery` as that string plus its close filter, its group filter and its `ORDER BY`. Its text must still contain every string `TestNeedsYouForUserQuery_Shape` and `TestNeedsYouQuery_SkipsClosing` look for.
3. Build `activeForUserQuery` as that string plus the `ORDER BY` in the test.
4. Give it a doc comment saying why `COALESCE` is there: `DESC` sorts NULLs first in Postgres, and a starting session has no group.
5. Move the scan loop of `NeedsYouForUser` into `queryUserSessions(ctx, query, what string, userID uuid.UUID)`, and call it from both methods. Wrap errors with `fmt.Errorf("listing the user's agent sessions: %w", err)` (the `what` text).

- [ ] **Step 4: Write the failing service test**

Beside `TestAgentSessionService_ListNeedsYou`, and modelled on it:
- add `mine []model.NeedsYouLoomSession` and `mineUser uuid.UUID` to `asFakeSessions`;
- its `ActiveForUser` records the user and returns `mine`.

```go
func TestAgentSessionService_ListMine(t *testing.T) {
	// e := newASEnv(t); want := two rows (a member's, a viewer's); e.sessions.mine = want
	// rows, err := e.svc.ListMine(ctx, e.user(model.ProjectRoleMember))
	//   → err == nil, reflect.DeepEqual(rows, want), e.sessions.mineUser == info.UserID
	// ListMine(ctx, nil) → errors.Is(err, model.ErrForbidden)
	// ListMine(ctx, &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeSystem}) → ErrForbidden
	// loom off (NewAgentSessionService(e.deps(nil))): rows != nil && len(rows) == 0, and mineUser stays uuid.Nil
}
```

- [ ] **Step 5: Implement `AgentSessionRepository.ActiveForUser` and `ListMine`**

`ListMine` is `ListNeedsYou` calling `ActiveForUser`:
- it refuses a nil or system-key caller with `model.ErrForbidden`;
- it returns `[]model.NeedsYouLoomSession{}` while `!s.Enabled()`, without reading the store;
- it wraps errors with `"listing the user's agent sessions: %w"`.

Its doc comment says it never calls loom.

- [ ] **Step 6: Write the failing handler test**

Add `mine []model.NeedsYouLoomSession` to `ashSessions` and its `ActiveForUser`, and add `r.Get("/user/agent-sessions", e.h.ListMine)` to `serve`.

```go
func TestAgentSessionHandler_ListMine(t *testing.T) {
	const path = "/user/agent-sessions"
	e := newASHEnv(t, true)
	user := e.user("")
	// empty: 200 with [] (not null)
	// anonymous (info nil): 401
	// system key (&model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeSystem}): 403
	// e.sessions.mine = [a working member row (ID first), a needs-you viewer row (ID second)]
	//   → 200, two rows, in the fake's order (rows[0]["id"] == first.ID.String()): the handler never re-sorts
	//   → rows[0]: project_key, project_name, namespace_slug, namespace_name, item_number, can_answer == true
	//   → rows[1]: can_answer == false, session_group == "needs_you"
	// loom off (newASHEnv(t, false), same rows): 200 with []
}
```

- [ ] **Step 7: Implement `ListMine` and route it**

- `ListNeedsYou` and `ListMine` share one helper: `listUserSessions(w, r, list func(context.Context, *model.AuthInfo) ([]model.NeedsYouLoomSession, error), failMsg string)`. ListMine's message is `"failed to list agent sessions"`.
- Doc comment: `// ListMine handles GET /api/v1/user/agent-sessions: the caller's active agent sessions across their projects, for the Agents dock.`
- Route it in `api/cmd/server/main.go`, beside the needs-you route:

```go
// User's agent sessions (the Agents dock) and the ones waiting on them (Feed)
r.Get("/user/agent-sessions", agentSessions.ListMine)
r.Get("/user/agent-sessions/needs-you", agentSessions.ListNeedsYou)
```

- [ ] **Step 8: Run the three packages' tests and see them pass**

Run: `loom job run -d "ADEVT-405 api tests" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ ./internal/service/ ./internal/handler/ -race -cover'`
Expected: PASS, with each package's coverage at least what `main` has.

- [ ] **Step 9: Commit**

```bash
git add api/internal/repository/loom_session.go api/internal/repository/loom_session_test.go api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go api/cmd/server/main.go
git commit -m "[ADEVT-405] API: list the user's active agent sessions for the Agents dock"
```

---

### Task 2: Web data layer: a namespace through the agent hooks, and `useMyAgentSessions`

Every hook and API function the pane uses gets an optional trailing `namespace?: string`. Without one they behave exactly as today: same URL (`nsPrefix()`), same query key. With one, the URL is `nsPrefix(namespace)`, and the key is the un-namespaced key under `['namespaces', namespace]`, as `agentSessionQueryKey` does today.

**Files:**
- Create: `web/src/utils/namespacedKey.ts`, `web/src/utils/namespacedKey.test.ts`
- Modify: `web/src/utils/agentSession.ts` (`agentSessionQueryKey` uses `namespacedKey`)
- Modify: `web/src/api/agentSessions.ts`, `web/src/hooks/useAgentSession.ts`
- Modify: `web/src/api/workitems.ts` (`getWorkItem`, `splitWorkItem`), `web/src/hooks/useWorkItems.ts` (`useWorkItem`, `useSplitWorkItem`)
- Modify: `web/src/api/repositories.ts` (`listItemRepos`), `web/src/hooks/useRepositories.ts` (`itemReposKey`, `useItemRepos`)

**Interfaces:**
- Produces:
  - `namespacedKey(key: readonly unknown[], namespace?: string): unknown[]`
  - `type MyAgentSession = NeedsYouSession` and `listMyAgentSessions(): Promise<MyAgentSession[]>` (GET `/user/agent-sessions`, not namespaced), in `web/src/api/agentSessions.ts`
  - `MY_AGENTS_KEY = ['user', 'agent-sessions', 'mine']` and `useMyAgentSessions(enabled: boolean)`. It's polled every `AGENT_POLL_IDLE_MS` while enabled; the caller folds the loom check into `enabled`.
- Produces, a trailing optional `namespace` on these API functions: `startAgentSession`, `closeAgentSession`, `copyAgentNow`, `skipAgentWrapUp`, `listAgentArchives`, `getArchivedChat`, `archiveZipURL`, `getAgentTurns`, `getWorkItem(pk, n, namespace?)`, `splitWorkItem(pk, n, items, namespace?)`, `listItemRepos(pk, n, namespace?)`.
- Produces, the same on these hooks: `useStartAgentSession(pk, n, namespace?)`, `useCloseAgentSession(pk, n, namespace?)`, `useCopyAgentNow(pk, n, namespace?)`, `useSkipAgentWrapUp(pk, n, namespace?)`, `useAgentArchives(pk, n, enabled, endedAt?, namespace?)`, `useArchivedChat(pk, n, sessionId, chatId, namespace?)`, `useAgentTurns(pk, n, live, namespace?)`, `useWorkItem(pk, n, namespace?)`, `useSplitWorkItem(pk, n, namespace?)`, `useItemRepos(pk, n, namespace?)`.

- [ ] **Step 1: Write the failing test**

```ts
import { describe, expect, it } from 'vitest'
import { namespacedKey } from './namespacedKey'

describe('namespacedKey', () => {
  it('leaves the key alone without a namespace', () => {
    expect(namespacedKey(['projects', 'P', 'items', 3])).toEqual(['projects', 'P', 'items', 3])
    expect(namespacedKey(['projects', 'P'], '')).toEqual(['projects', 'P'])
  })
  it('puts the key under the namespace', () => {
    expect(namespacedKey(['projects', 'P', 'items', 3], 'acme')).toEqual(['namespaces', 'acme', 'projects', 'P', 'items', 3])
  })
})
```

- [ ] **Step 2: Run it and see it fail**

Run: `loom job run -d "ADEVT-405 web unit" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/namespacedKey.test.ts src/utils/agentSession.test.ts'`
Expected: FAIL, cannot resolve `./namespacedKey`.

- [ ] **Step 3: Implement `namespacedKey` and thread the namespace through**

- **`namespacedKey`** returns a new array either way.
- **Keys.** `agentSessionQueryKey(pk, n, ns)` becomes `namespacedKey([...], ns)`. `useWorkItem`'s and `itemReposKey`'s keys go through `namespacedKey` too.
- **Invalidations.** `useInvalidateAgentSession(pk, n, namespace?)` (internal) invalidates:
  - `agentSessionQueryKey(pk, n, namespace)`;
  - `['projects', pk, 'agent-sessions']`;
  - `NEEDS_YOU_KEY`;
  - `MY_AGENTS_KEY`.
- **After a start**, `useStartAgentSession` also invalidates `namespacedKey(['projects', pk, 'items'], namespace)`.
- **After a split**, `useSplitWorkItem` invalidates the same items key.
- **Comment.** `useAgentSession`'s doc comment no longer names the Agent tab: "polled fast while the Agents dock shows it (`tabOpen`), slowly otherwise".

- [ ] **Step 4: Run the unit tests, lint and typecheck**

Run: `loom job run -d "ADEVT-405 web checks" -- nix develop -c sh -c 'cd web && npx vitest run src/utils && npm run lint && npm run typecheck'`
Expected: PASS. Every existing caller compiles unchanged, because every new parameter is optional.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/namespacedKey.ts web/src/utils/namespacedKey.test.ts web/src/utils/agentSession.ts web/src/api/agentSessions.ts web/src/hooks/useAgentSession.ts web/src/api/workitems.ts web/src/hooks/useWorkItems.ts web/src/api/repositories.ts web/src/hooks/useRepositories.ts
git commit -m "[ADEVT-405] Web: address agent, item and repository reads by namespace; list the user's agents"
```

---

### Task 3: The dock's rules, pure: `web/src/utils/agentDock.ts`

The module must stay client-free. It may import only types from `@/api/*`, plus `@/utils/assistantContext`, `@/utils/assistantTabs`, `@/utils/needsYou` and `@/utils/sidebarNav`, all of which are client-free.

**Files:**
- Create: `web/src/utils/agentDock.ts`
- Test: `web/src/utils/agentDock.test.ts`

**Interfaces:**
- Consumes:
  - `MyAgentSession`, `AgentSessionView` (types);
  - `pageContextFromLocation` and `routeItem`, for the item route parse;
  - `isWaitingOnUser` (`web/src/utils/needsYou.ts`);
  - `isCustomerOnly` and `NavUser` (`web/src/utils/sidebarNav.ts`).
- Produces:

```ts
export interface DockItem { namespace: string; projectKey: string; itemNumber: number }
export type DockOpen = { agents: boolean; assistant: boolean }
export const AGENT_DOCK_OPEN_PREF = 'agent_dock_open'
export const AGENT_DOCK_WIDTH_PREF = 'agent_dock_width'
export function dockAvailable(loomEnabled: boolean, user: NavUser | null | undefined): boolean
export function dockItemFromPath(pathname: string): DockItem | null
export function sameDockItem(a: DockItem | null | undefined, b: DockItem | null | undefined): boolean
export function dockItemOfRow(row: Pick<MyAgentSession, 'namespace_slug' | 'project_key' | 'item_number'>): DockItem
export function resolveDockItem(route: DockItem | null, last: DockItem | null, rows: MyAgentSession[] | undefined): DockItem | null
export function paneNamespace(itemNamespace: string, activeNamespace: string | undefined): string | undefined
export function resolveDocks(prev: DockOpen | null, next: DockOpen): 'agents' | 'assistant' | null
export function agentRoleCanManage(role: string | null | undefined, globalAdmin: boolean): boolean
export function rowOutOfDate(row: MyAgentSession | undefined, view: AgentSessionView | null | undefined): boolean
export function spansNamespaces(rows: Pick<MyAgentSession, 'namespace_slug'>[]): boolean
```

- [ ] **Step 1: Write the failing tests**

Build rows with a `row(over: Partial<MyAgentSession>): MyAgentSession` helper (a cast), and views with `view(session, loom?)`.

```ts
describe('dockAvailable', () => {
  // false: loom off; no user; a customer-only user (portal_projects.length === total_project_count > 0)
  // true: a member; a global admin whose only projects are portal projects
})
describe('dockItemFromPath', () => {
  // '/d/projects/PROJ/items/12' → { namespace: 'default', projectKey: 'PROJ', itemNumber: 12 }
  // '/acme/projects/PROJ/items/3' → { namespace: 'acme', projectKey: 'PROJ', itemNumber: 3 }
  // null for '/d/projects/PROJ/items', '/d/projects/PROJ/board', '/user/feed', '/'
})
describe('sameDockItem', () => {
  // true for equal fields; false when only the namespace differs; false when either side is null/undefined
})
describe('resolveDockItem', () => {
  // the route item wins over a last item and the rows
  // off an item page: the last item, even when it has no row
  // no last item: dockItemOfRow(rows[0])
  // no last item and rows [] or undefined: null
})
describe('paneNamespace', () => {
  // ('acme', 'acme') → undefined   (the active namespace: share the page's cache entries)
  // ('acme', 'default') → 'acme'
  // ('default', 'default') → undefined
  // ('default', undefined) → 'default'   (namespaces not loaded yet: be explicit)
})
describe('resolveDocks', () => {
  // null whenever next is not both open: ({agents:true,assistant:false}), ({false,true}), ({false,false}), any prev
  // prev {agents:false, assistant:true} → next both → 'assistant'   (Agents just opened)
  // prev {agents:true, assistant:false} → next both → 'agents'      (the assistant just opened)
  // prev null, or {false,false} → next both → 'assistant'           (both at once, on load: Agents wins)
})
describe('agentRoleCanManage', () => {
  // true: 'owner', 'admin', 'member'; any role (even undefined) with globalAdmin
  // false: 'viewer', 'customer', null, undefined
})
describe('rowOutOfDate', () => {
  // false: no row; no view; a view without loom whose session is the row's
  // true: the view's session ended; the view's session.id differs from the row's id
  // true: row needs_you, live loom group 'your_turn' with verdict null
  // false: row needs_you, live loom group 'needs_you'
  // true: row group 'working', live 'your_turn' with verdict 'done'
})
describe('spansNamespaces', () => {
  // false: [] and two rows in 'default'; true: a 'default' row and an 'acme' row
})
```

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "ADEVT-405 dock rules" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentDock.test.ts'`
Expected: FAIL, cannot resolve `./agentDock`.

- [ ] **Step 3: Implement the module**

- **`dockItemFromPath`** is `routeItem(pageContextFromLocation(pathname, '', {}))`, mapped to a `DockItem`. That parse already turns the `d` segment into `default`.
- **`resolveDockItem`** returns `route ?? last ?? (rows?.[0] ? dockItemOfRow(rows[0]) : null)`.
- **`rowOutOfDate`** compares the row with the live view:
  - an ended view, or a different session, means true;
  - otherwise compare `isWaitingOnUser(row)` with `isWaitingOnUser({ session_group: view.loom.group, verdict: view.loom.verdict ?? null })` when `view.loom` is set;
  - false without loom.
- **Comments.** Every export gets a one-line doc comment naming the spec rule it implements.

- [ ] **Step 4: Run them and see them pass**

Run: the Step 2 command. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/agentDock.ts web/src/utils/agentDock.test.ts
git commit -m "[ADEVT-405] Web: the Agents dock's rules (which item, which namespace, one dock at a time)"
```

---

### Task 4: `AgentDockProvider` and `useAgentDock`

**Files:**
- Create: `web/src/contexts/agentDockContext.ts`, which holds `createContext` and the value type, as `assistantPanelContext.ts` does
- Create: `web/src/contexts/AgentDockContext.tsx`, the provider
- Create: `web/src/hooks/useAgentDock.ts`, which returns a closed default outside the provider, as `useAssistantPanel` does
- Modify: `web/src/components/AppShell.tsx`, to mount the provider: `<AssistantProvider><AgentDockProvider><AppShellContent /></AgentDockProvider></AssistantProvider>`

**Interfaces:**
- Consumes: Task 3's module; `useMyAgentSessions`, `useLoomSettings` (Task 2); `useAssistantPanel`; `usePreference`/`useSetPreference`; `useAuth`; `useLocation`.
- Produces:

```ts
export interface AgentDockContextValue {
  /** Loom is on and the user isn't customer-only (dockAvailable). */
  available: boolean
  open: boolean
  /** Shows or hides the dock and saves agent_dock_open. */
  setOpen: (open: boolean) => void
  toggle: () => void
  /** The item the dock is on (resolveDockItem), null when there is none. */
  item: DockItem | null
  /** The user's agents in the server's order; undefined until loaded, and while the dock is closed. */
  mine: MyAgentSession[] | undefined
  /** The strip's load error, while it has no data. */
  mineError: unknown
  /** The kept reply draft for a Weaver agent session ID; '' when none. */
  getDraft: (sessionId: string) => string
  /** Keeps (or, for '', forgets) a reply draft until a reload. */
  saveDraft: (sessionId: string, text: string) => void
}
```

The closed default has `available: false`, `open: false`, `item: null`, `mine: undefined`, `mineError: null`, no-op setters, and a `getDraft` that returns `''`.

- [ ] **Step 1: Implement the provider**

- **Open state.** `open = available && (openLocal ?? openPref === true)`. `setOpen` sets `openLocal` and saves `AGENT_DOCK_OPEN_PREF`. This mirrors `AssistantProvider`.
- **One dock at a time.**
  - Keep a `useRef<DockOpen | null>(null)` of the previous pair.
  - In a `useLayoutEffect` on `[open, assistant.open]`, call `resolveDocks(prev, next)` and store `next`.
  - `'assistant'` → `assistant.setOpen(false)`; `'agents'` → `setOpen(false)`.
  - It's a layout effect so the closed dock never paints.
- **Which item.**
  - `route = dockItemFromPath(location.pathname)`, memoised on the pathname.
  - `last` is state.
  - `item = resolveDockItem(route, last, mine)`.
  - An effect sets `last` to `item` whenever `item` is non-null and `!sameDockItem(item, last)`.
- **Strip data.** `mine` comes from `useMyAgentSessions(available && open)`. `mineError` is set only while there's no data.
- **Drafts.**
  - `useRef(new Map<string, string>())`.
  - `getDraft` and `saveDraft` are `useCallback` with `[]`, so they're stable.
  - `saveDraft(id, '')` deletes the entry.
- **Memoise the context value.**

- [ ] **Step 2: Run lint and typecheck**

Run: `loom job run -d "ADEVT-405 web checks" -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck'`
Expected: PASS. The app behaves as before: nothing reads the provider yet.

- [ ] **Step 3: Commit**

```bash
git add web/src/contexts/agentDockContext.ts web/src/contexts/AgentDockContext.tsx web/src/hooks/useAgentDock.ts web/src/components/AppShell.tsx
git commit -m "[ADEVT-405] Web: the Agents dock's provider (open state, one dock at a time, item, drafts)"
```

---

### Task 5: `AgentSessionPane`, and a namespace through the agent components

**Files:**
- Create: `web/src/components/agent/AgentSessionPane.tsx`. It starts from `AgentTab.tsx`, which stays until Task 7 deletes it.
- Modify: `web/src/components/agent/AgentConversation.tsx`, `ReplyBox.tsx`, `AgentClosing.tsx`, `AgentArchives.tsx`, `CloseAgentModal.tsx`, `StartAgentModal.tsx`, `SplitWorkItemModal.tsx`
- Modify: `web/src/i18n/*.json` (9 files)

**Interfaces:**
- Consumes: Task 2's namespaced hooks; `paneNamespace` and `agentRoleCanManage` (Task 3); `useAgentDock().getDraft`/`saveDraft` (Task 4); `useNamespaceContext().activeNamespace?.slug`; `useMembers(pk, ns)`; `useAuth`.
- Produces:
  - `AgentSessionPane({ namespace, projectKey, itemNumber }: { namespace: string; projectKey: string; itemNumber: number }): ReactElement`. `namespace` is the item's real slug, always.
  - `ReplyBox` gains `initialText?: string` and `onTextChange?: (text: string) => void`.
  - `AgentConversation` gains `namespace?: string` and `replyDraft?: { initialText: string; onTextChange: (text: string) => void }`, which it passes to `ReplyBox`.
  - `AgentClosing`, `AgentArchives`, `CloseAgentModal`, `StartAgentModal` and `SplitWorkItemModal` each gain `namespace?: string`.

- [ ] **Step 1: Thread the namespace through the components**

- **Hooks.** Each component passes its `namespace` to every hook from Task 2 that it calls. `AgentConversation` passes it to `useAgentTurns`, `NeedsYou` and `ReplyBox`. `StartAgentModal` passes it to `SplitWorkItemModal`.
- **Split links.** When `namespace` is set, `SplitWorkItemModal` links the created items with `itemPath(namespace, pk, n)` (`web/src/utils/globalView.ts`). Otherwise it keeps `p(…)`.
- **Archive zip.** `AgentArchives` builds the zip URL with `archiveZipURL(pk, n, sessionId, namespace)`.

- [ ] **Step 2: Fill the column, and keep drafts in `ReplyBox`**

- **`AgentConversation`'s layout:**
  - the `<section>` becomes `flex min-h-0 flex-1 flex-col gap-3`;
  - the scroll box loses `max-h-[60vh]` and becomes `min-h-0 flex-1 overflow-y-auto pr-1`;
  - "follow the newest turn when at the bottom" stays as it is.
- **`ReplyBox`'s draft:**
  - start from `useState(initialText ?? '')`, and call `onTextChange?.(next)` on every change;
  - submit with `await send.mutateAsync(reply)` in a try/catch;
  - on success, `setText('')` and `onTextChange?.('')`. The draft clears even if the box unmounted mid-send.
  - on failure, set the localized error and keep the draft.
- **The Feed** passes no draft props, so its boxes keep local state, as today.

- [ ] **Step 3: Build the pane from `AgentTab`**

- **Reads.**
  - `ns = paneNamespace(namespace, activeNamespace?.slug)`;
  - `useAgentSession(pk, n, { enabled: loomEnabled, tabOpen: true, namespace: ns })`;
  - `useAgentArchives(pk, n, loomEnabled, view?.session.ended_at, ns)`;
  - `useWorkItem(pk, n, ns)`;
  - `useMembers(pk, ns)`.
- **Permissions.**
  - `canManage = agentRoleCanManage(myRole, user?.global_role === 'admin')`;
  - `isAssignee = agentStartableBy(item?.assignee_id, user?.id)`;
  - `displayId = item?.display_id ?? \`${pk}-${n}\``.
- **States.** Keep every state `AgentTab` shows: no view, live, ended, the loom error, closing, and waiting for loom. Pass `ns` to every child.
- **Drafts.** Pass `replyDraft={{ initialText: getDraft(view.session.id), onTextChange: (t) => saveDraft(view.session.id, t) }}` to `AgentConversation`.
- **Layout.**
  - The root is `flex min-h-0 flex-1 flex-col gap-3`.
  - The header row wraps (`flex flex-wrap items-center gap-2`).
  - An ended or empty pane scrolls in one `min-h-0 flex-1 overflow-y-auto` body, with the archives listed below the ended text.
- **Earlier sessions while live.** With archives, the header row gets a ghost button `t('agentDock.earlier', { count })` with `aria-expanded`.
  - When expanded, the conversation's wrapper gets `hidden` (it stays mounted), and `AgentArchives` fills a `min-h-0 flex-1 overflow-y-auto` body.
  - The button then reads `t('agentDock.backToChat')`.

- [ ] **Step 4: Add the strings to all 9 locales**

`en.json`: `"agentDock.earlier": "Earlier sessions ({{count}})"`, `"agentDock.backToChat": "Back to the chat"`. Translate both in `ar`, `de`, `es`, `fr`, `ja`, `ko`, `pt` and `zh`, keeping `{{count}}`.

- [ ] **Step 5: Run lint, typecheck and the i18n suite**

Run: `loom job run -d "ADEVT-405 web checks" -- nix develop -c sh -c 'cd web && npx vitest run src/i18n src/utils && npm run lint && npm run typecheck'`
Expected: PASS. Until Task 7, the Agent tab still renders through `AgentTab` with the uncapped conversation; nothing ships between the two tasks.

- [ ] **Step 6: Commit**

```bash
git add web/src/components/agent/AgentSessionPane.tsx web/src/components/agent/AgentConversation.tsx web/src/components/agent/ReplyBox.tsx web/src/components/agent/AgentClosing.tsx web/src/components/agent/AgentArchives.tsx web/src/components/agent/CloseAgentModal.tsx web/src/components/agent/StartAgentModal.tsx web/src/components/agent/SplitWorkItemModal.tsx web/src/i18n/*.json
git commit -m "[ADEVT-405] Web: AgentSessionPane, a full-height agent chat addressed by namespace, with kept reply drafts"
```

---

### Task 6: The dock: frame, strip, top-bar button and shortcut

**Files:**
- Create: `web/src/components/ui/dockFrame.ts`. It holds `DOCK_ASIDE_CLASS`, the assistant aside's classes with `--dock-w` in place of `--assistant-w`, and `dockWidthStyle(width: number): CSSProperties`.
- Create: `web/src/hooks/useDockWidth.ts`. It holds `useDockWidth(prefKey: string): { width: number; onResize: (w: number) => void; onCommit: (w: number) => void; onReset: () => void }`, moved out of `AssistantPanel` (its `widthPref`/`localWidth`/`saveWidth` lines).
- Modify: `web/src/components/assistant/AssistantPanel.tsx` (use both), `web/src/components/assistant/AssistantResizeHandle.tsx` (optional `label` and `testId` props, defaulting to today's `t('assistant.resize')` and `assistant-resize`)
- Create: `web/src/components/agent/AgentSessionList.tsx`, `web/src/components/agent/AgentDock.tsx`
- Modify: `web/src/components/AppShell.tsx`, `web/src/components/KeyboardShortcutsModal.tsx`, `web/src/i18n/*.json` (9 files), `web/src/i18n/i18n.test.ts` (`SAME_VALUE_ALLOWED`)

**Interfaces:**
- Consumes: `useAgentDock` (Task 4); `AgentSessionPane` (Task 5); `useNeedsYouCount`, `useAgentSession`, `MY_AGENTS_KEY`, `NEEDS_YOU_KEY`; `rowOutOfDate`, `sameDockItem`, `dockItemOfRow`, `paneNamespace`, `spansNamespaces`, `AGENT_DOCK_WIDTH_PREF` (Task 3); `agentBadge`, `AGENT_BADGE_COLOR`; `itemPath`; `useNavigationGuard`; `useNamespaceContext`.
- Produces:
  - `AgentSessionList({ rows, current, onPick }: { rows: MyAgentSession[]; current: DockItem | null; onPick: (row: MyAgentSession) => void }): ReactElement`
  - `AgentDock(): ReactElement`
  - The top-bar toggle: `data-testid="agent-dock-toggle"`.
  - The aside: `data-testid="agent-dock"`.

- [ ] **Step 1: Share the frame with the assistant**

1. Move `AssistantPanel`'s `<aside>` classes into `DOCK_ASIDE_CLASS`, renaming the variable to `--dock-w`.
2. Move its width state into `useDockWidth('assistant_width')`.
3. The assistant renders as before.

- [ ] **Step 2: Build `AgentSessionList`**

- **Structure.** `<nav aria-label={t('agentDock.yourAgents')}>` around a `<ul className="flex gap-1 overflow-x-auto …">`, one `<li className="group/chip relative flex shrink-0">` per row, in the given order.
- **The link.**
  - `href={itemPath(row.namespace_slug, row.project_key, row.item_number)}`;
  - a plain left click calls `preventDefault()` and `onPick(row)`; a modified click (middle, Ctrl or Cmd) keeps the browser's default;
  - content: a dot `<span aria-hidden className={DOT[AGENT_BADGE_COLOR[agentBadge(row)]]}>` and the display ID `\`${row.project_key}-${row.item_number}\``;
  - `aria-current="true"` and a ring when `sameDockItem(dockItemOfRow(row), current)`;
  - `aria-describedby` pointing at the tooltip, so its accessible name is the display ID alone.
- **Dot colours.** A local map from the Badge colour to a background class: `gray→bg-gray-400`, `blue→bg-blue-500`, `green→bg-green-500`, `yellow→bg-yellow-500`, `red→bg-red-500`, `indigo→bg-indigo-500`.
- **The tooltip** is a sibling `<span id=…>`, `fixed`, not absolute: the strip scrolls. Copy the fixed-tooltip pattern and its comment from `web/src/components/assistant/AssistantTabs.tsx`. Its lines are:
  - `row.item_title`;
  - `t(\`agent.status.${agentBadge(row)}\`)`;
  - `row.namespace_name`, only when `spansNamespaces(rows)`.

- [ ] **Step 3: Build `AgentDock`**

- **The aside:** `<aside aria-label={t('agentDock.title')} className={DOCK_ASIDE_CLASS} style={dockWidthStyle(width)} data-testid="agent-dock">`, with `useDockWidth(AGENT_DOCK_WIDTH_PREF)`.
- **The resize handle:** `AssistantResizeHandle` with `label={t('agentDock.resize')}` and `testId="agent-dock-resize"`.
- **The header:**
  - a `Bot` icon (`aria-hidden`);
  - an `<h2>` reading `t('agentDock.title')`;
  - a close button with `aria-label={t('agentDock.close')}` that calls `setOpen(false)`.
- **The strip.** `AgentSessionList` renders when `mine` has rows, with `onPick={(r) => guardedNavigate(itemPath(r.namespace_slug, r.project_key, r.item_number))}`. The dock stays open after a pick, at every width.
- **The body:**
  - with `item`: `<AgentSessionPane key={\`${item.namespace}/${item.projectKey}-${item.itemNumber}\`} namespace={item.namespace} projectKey={item.projectKey} itemNumber={item.itemNumber} />`;
  - with no item and `mine` loaded empty: `t('agentDock.empty')`;
  - with `mineError` and no data: `getLocalizedError(mineError, t, 'agentDock.loadFailed')`;
  - otherwise: `<Spinner />`.
- **Refresh the lists when the shown agent's row is out of date:**
  - `row = mine?.find((r) => sameDockItem(dockItemOfRow(r), item))`;
  - read `useAgentSession(item?.projectKey ?? '', item?.itemNumber ?? 0, { enabled: !!item, tabOpen: true, namespace: item ? paneNamespace(item.namespace, activeSlug) : undefined })`, the pane's own cache entry, so no extra request. `activeSlug` is `useNamespaceContext().activeNamespace?.slug`;
  - `stale = rowOutOfDate(row, view)`;
  - an effect on `[stale]` invalidates `MY_AGENTS_KEY` and `NEEDS_YOU_KEY` when `stale` turns true.

- [ ] **Step 4: Wire the top bar, the shortcut and the shortcuts dialog**

In `AppShellContent`:
- **The button.** `const agentDock = useAgentDock()`. When `agentDock.available`, render a button left of the assistant's `Sparkles` button:
  - `onClick={agentDock.toggle}`;
  - `aria-label={t('agentDock.toggle')}`, `aria-pressed={agentDock.open}`, `data-testid="agent-dock-toggle"`;
  - the assistant button's pressed and idle classes, plus `relative`;
  - a `Bot` icon.
- **The badge.** It reads `useNeedsYouCount()`. It copies the Inbox badge's `<span>` and `99+` cap, and is hidden when undefined.
- **The shortcut.** `useKeyboardShortcut({ key: ';', ctrlKey: true, allowInInput: true }, agentDock.toggle, agentDock.available)`.
- **The layout.** The row beside `<main>` renders `{agentDock.open ? <AgentDock /> : assistantAvailable && assistantOpen && <AssistantPanel />}`.
- **The shortcuts dialog.** In `KeyboardShortcutsModal`, after the assistant's entry: `{ keys: ['Ctrl', ';'], label: t('shortcuts.general.toggleAgents') }`.

- [ ] **Step 5: Add the strings to all 9 locales**

`en.json`:
- `"agentDock.title": "Agents"`
- `"agentDock.toggle": "Agents panel"`
- `"agentDock.close": "Close the Agents panel"`
- `"agentDock.resize": "Resize the Agents panel"`
- `"agentDock.yourAgents": "Your agents"`
- `"agentDock.empty": "No agents are running for you. Start one from an item assigned to you."`
- `"agentDock.loadFailed": "Couldn't load your agents."`
- `"shortcuts.general.toggleAgents": "Open or close the Agents panel"`

Translate them all. Add `'agentDock.title'` to `SAME_VALUE_ALLOWED` with the comment `// "Agents" is the French word too`, as `sidebar.agents` has.

- [ ] **Step 6: Run lint, typecheck and the unit suites**

Run: `loom job run -d "ADEVT-405 web checks" -- nix develop -c sh -c 'cd web && npx vitest run && npm run lint && npm run typecheck'`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add web/src/components/ui/dockFrame.ts web/src/hooks/useDockWidth.ts web/src/components/assistant/AssistantPanel.tsx web/src/components/assistant/AssistantResizeHandle.tsx web/src/components/agent/AgentSessionList.tsx web/src/components/agent/AgentDock.tsx web/src/components/AppShell.tsx web/src/components/KeyboardShortcutsModal.tsx web/src/i18n/*.json web/src/i18n/i18n.test.ts
git commit -m "[ADEVT-405] Web: the Agents dock beside any page, with your agents, a top-bar count and Ctrl+;"
```

---

### Task 7: The item page: the Agent tab goes; its ways in open the dock

**Files:**
- Modify: `web/src/pages/WorkItemDetailPage.tsx`:
  - the `Tab` union, line 64;
  - the `initialTab` list, lines 186–193;
  - the tabs array, lines 372–381;
  - the two `AgentButton`s, lines 413 and 514;
  - the `AgentTab` render, line 750, and its import.
- Delete: `web/src/components/agent/AgentTab.tsx` (`git rm`)
- Modify: `web/src/components/agent/AgentButton.tsx`, `web/src/utils/agentSession.ts`, `web/src/utils/needsYou.ts` (comments)
- Modify: `web/src/i18n/*.json` (remove `tabs.agent` from all 9), `web/src/i18n/i18n.test.ts` (remove `'tabs.agent'` from `SAME_VALUE_ALLOWED`)

**Interfaces:**
- Consumes: `useAgentDock().available` and `.setOpen` (Task 4).

- [ ] **Step 1: Remove the tab and open the dock instead**

- **The tab.** `'agent'` leaves the `Tab` union, the `initialTab` allow-list and the tabs array. The `AgentTab` render and import go. Drop `loomEnabled` if nothing else reads it (lint will say).
- **The header controls.** Both `AgentButton`s get `onOpen={() => agentDock.setOpen(true)}`.
- **`?tab=agent`:**
  - capture `const openDockFromLink = useRef(searchParams.get('tab') === 'agent')` on the first render, before the existing mount effect clears the parameters;
  - an effect on `[agentDock.available, agentDock.setOpen]` calls `setOpen(true)` once, the first time `available` is true, then clears the ref;
  - it carries the comment: `// ?tab=agent predates the Agents dock: the Agents pages and the Feed link here with it, and it opens the dock.`
- **Loom off or customer-only.** The parameter is still cleared by the existing mount effect, and nothing opens.

- [ ] **Step 2: Update the comments that name the Agent tab**

- `AgentButton`'s `onOpen`: "Opens the item's agent in the Agents dock."
- `agentSession.ts`:
  - the `AgentBadge` comment: "the header badge and the Agents dock";
  - the poll intervals: "the Agents dock open on a live session, and otherwise (the header badge)".
- `needsYou.ts` `itemAgentTabPath`: "The work item page with `?tab=agent`, which opens the Agents dock on it."

- [ ] **Step 3: Remove `tabs.agent`**

Remove it from all 9 locale files and from `SAME_VALUE_ALLOWED`.

- [ ] **Step 4: Run lint, typecheck and the unit suites**

Run: `loom job run -d "ADEVT-405 web checks" -- nix develop -c sh -c 'cd web && npx vitest run && npm run lint && npm run typecheck'`
Expected: PASS. `grep -rn "AgentTab\|tabs\.agent" web/src` finds nothing.

- [ ] **Step 5: Commit**

```bash
git add web/src/pages/WorkItemDetailPage.tsx web/src/components/agent/AgentTab.tsx web/src/components/agent/AgentButton.tsx web/src/utils/agentSession.ts web/src/utils/needsYou.ts web/src/i18n/*.json web/src/i18n/i18n.test.ts
git commit -m "[ADEVT-405] Web: drop the item page's Agent tab; its badge, Start and ?tab=agent open the Agents dock"
```

---

### Task 8: E2E

Locators used throughout:
- the dock: `page.getByRole('complementary', { name: 'Agents', exact: true })`;
- the toggle: `page.getByRole('button', { name: 'Agents panel', exact: true })`, or `getByTestId('agent-dock-toggle')` for its badge;
- a chip: `dock.getByRole('link', { name: displayId, exact: true })`;
- the reply box: `dock.getByRole('textbox', { name: 'Reply', exact: true })`;
- the needs-you box: `dock.getByRole('region', { name: 'Needs you', exact: true })`;
- the stub's first turn: `'I read the item and have a question before I start.'`;
- its question: `'Which approach should I take?'`, with the radio `'Small fix'` and the button `'Answer'`.

To start an agent, POST `…/agent-session` as `testUser`. Then `expect.poll` the `GET …/agent-session` until `session_group` is `'needs_you'`, as `feed-need-yous.spec.ts` does. That read stores the row, so the lists are fresh.

**Files:**
- Modify: `test/e2e/lib/loom.ts`: `setUpAgentItem(request, testUser, project: { key: string }, namespace = 'default')`. It uses `api.addMemberInNamespace`, and the namespace for the repository create, update and assign and the item create, and returns `namespace` too. Existing callers are unchanged.
- Modify: `test/e2e/tests/workitems/agent-session.spec.ts` (lines 23, 203–206, 223), `agent-close.spec.ts` (lines 19, 85), `agents-page.spec.ts` (lines 28, 60–63), `feed-need-yous.spec.ts` (lines 101–103)
- Create: `test/e2e/tests/workitems/agents-dock.spec.ts`, `test/e2e/tests/workitems/agents-dock-namespace.spec.ts` (it has `namespace` in its name, so it runs in the `namespace` project, before `namespace-toggle`)
- Modify: `test/e2e/tests/admin/assistant.spec.ts`. `freshChat` also sets `agent_dock_open` to false; add one test.
- Modify: `test/e2e/tests/navigation/sticky-chrome.spec.ts`. Add one test to "Sticky work item header and attributes panel".

- [ ] **Step 1: Update the four specs that used the tab**

- **`agent-session.spec.ts`:**
  - line 23's comment becomes "Start opens the Agents dock on the waiting session";
  - lines 203–206: click `'Agents panel'` instead of the `Agent` button, and keep the assertions; the hint count of 2 is the header's plus the dock pane's;
  - line 223 (the viewer): click `'Agents panel'`, then expect the dock's `'No agent has worked on this item yet.'` and no `'Start agent'` button.
- **`agent-close.spec.ts`:** lines 19 and 85 click `'Agents panel'`.
- **`agents-page.spec.ts` and `feed-need-yous.spec.ts`:**
  - before clicking, assert the link's `href` ends `/items/<n>?tab=agent`;
  - after clicking, assert `toHaveURL(/\/items\/<n>$/)` (the page clears the parameter), and the dock visible with the first turn in it;
  - fix the test title and comment to say "opens the Agents dock".

- [ ] **Step 2: Write `agents-dock.spec.ts`**

- **"one click from the Agents page shows the description beside the agent's chat"** (viewport 1440×900):
  1. `setUpAgentItem`, then `api.updateWorkItem(… { description: 'Dock check: the description sits beside the chat.' })`.
  2. Start the agent and wait for `needs_you`.
  3. Go to `/d/projects/<key>/agents` and click the row's link.
  4. Expect the dock visible, with the first turn and the question in it.
  5. Expect the description text and the reply box both `toBeInViewport()`, and `window.scrollY` to be 0.
- **"hopping between agents keeps a typed reply, and an unsaved comment asks first"**:
  1. Make two items (`setUpAgentItem`, then a second `api.createWorkItem` with the same repository and `assignee_id: testUser.id`). Start A, then B, and wait for both.
  2. On A's page, click `'Agents panel'`. Expect two chips, A's with `aria-current="true"`.
  3. Fill A's reply box with `'draft for A'`. Click B's chip.
  4. Expect `toHaveURL(/\/items\/<B>$/)`, B's chip current, and B's reply box empty.
  5. Click A's chip. Expect A's reply box `toHaveValue('draft for A')`.
  6. Click `'Send'`, then hop to B and back. A's box is empty.
  7. On B's page, type in the comment box (`page.getByPlaceholder(/^Add a comment/)`) and click A's chip. The unnamed dialog shows the heading `'Unsaved comment'`.
  8. Click `'Keep editing'`. Expect the URL still B's.
- **"the top-bar count follows the agents waiting on you"**:
  1. Start two agents and wait for both. Go to `/d/projects`.
  2. Expect `getByTestId('agent-dock-toggle')` `toContainText('2')`, with a 45 s timeout.
  3. Open the dock. It shows the first chip's agent (A, started first).
  4. Answer its question in the dock. Expect the badge `toHaveText('1')` within 45 s.
- **"the button, the close button and Ctrl+; toggle the dock, from inside the reply box too"**:
  1. One agent; on its item page, `'Agents panel'` has `aria-pressed="false"`.
  2. Click it: the dock shows, `aria-pressed="true"`. Click `'Close the Agents panel'`: it hides.
  3. `page.keyboard.press('Control+;')`: it shows.
  4. Focus the reply box and press `Control+;`: it hides.
- **"on a phone the dock opens from the item header and stays open after a hop"** (viewport 390×844):
  1. Two agents. On A's page, click the header badge `page.getByRole('button', { name: 'Needs you', exact: true }).filter({ visible: true })`.
  2. The dock shows, covering the page.
  3. Click B's chip. Expect B's URL and the dock still visible with B's first turn.
  4. Close it. B's title heading is visible.
- **"?tab=agent opens the dock, even after you closed it"**:
  1. One agent. `goto(<item>?tab=agent)`.
  2. Expect the dock visible, `toHaveURL(/\/items\/<n>$/)`, and the comment box visible (Comments is the tab).
  3. Close the dock and reload: it stays closed.
  4. `goto(<item>?tab=agent)` again: it opens. Reload: it's still open.

Each test deletes its repository in `finally`, as `agent-session.spec.ts` does.

- [ ] **Step 3: Write `agents-dock-namespace.spec.ts`**

"an agent in another namespace, shown from a page in the default namespace, reads and writes in its own namespace". Set up as `test/e2e/tests/navigation/search-modal-namespace.spec.ts` does, and clean up the same way:
1. `enableNamespaces`, then `createNamespace(admin, slug, …)`, then `addNamespaceMember(admin, slug, testUser.id, 'member')`.
2. `api.createProject(…, slug)`, then `setUpAgentItem(request, testUser, { key }, slug)`.
3. Start the agent at `/api/v1/<slug>/projects/…` and wait for `needs_you`.
4. `goto('/d/projects')` and open the dock. The strip shows the chip, and the pane shows the first turn; with no last item, the first chip is shown.
5. Arm `page.waitForRequest((r) => r.method() === 'POST' && r.url().includes(\`/api/v1/${slug}/projects/${key}/items/${n}/agent-session/send\`))`, fill the reply box, click `'Send'`, and await it.
6. Do the same for `…/agent-session/close`: click `'Close session'` in the dock, then the dialog's `'Close session'`.

- [ ] **Step 4: Add the one-dock-at-a-time test to `test/e2e/tests/admin/assistant.spec.ts`**

"the Agents dock and the assistant never show together; on load, Agents wins":
1. `await freshChat(request)` (now also closing the dock), then `goto('/user/inbox')`.
2. Click `assistant-toggle`: `assistant-panel` is visible.
3. Click `'Agents panel'`: `agent-dock` is visible, `assistant-panel` is hidden, and `assistant-toggle` has `aria-pressed="false"`.
4. Click `assistant-toggle`: the panel shows and the dock hides.
5. `api.setPreference` both `assistant_open` and `agent_dock_open` true, then reload: the dock shows and the panel doesn't.
6. Reload again: the panel is still hidden, so `assistant_open` was written false.

- [ ] **Step 5: Add the sticky-chrome test**

"with the Agents dock open, the header, the attributes panel and the dock stay in view":
1. `await api.setPreference(request, testUser.token, 'agent_dock_open', true)`, then `openLongWorkItem` and `scrollDown`.
2. Expect the title in the viewport and topmost, and the Properties panel in the viewport.
3. Expect the dock in the viewport, with its top at or below the top bar's bottom and its bottom ≤ 600.

- [ ] **Step 6: Run the touched specs in Docker and see them pass**

Follow `docs/claude/e2e-one-spec-docker.md`, with the compose project `weaver-e2e-adevt405`, run through `loom job run`.

The `chromium` project runs:
- `tests/workitems/agents-dock.spec.ts`
- `tests/workitems/agent-session.spec.ts`
- `tests/workitems/agent-close.spec.ts`
- `tests/workitems/agents-page.spec.ts`
- `tests/workitems/feed-need-yous.spec.ts`
- `tests/navigation/sticky-chrome.spec.ts`

The `namespace` project runs `tests/workitems/agents-dock-namespace.spec.ts`.

The `admin` project runs `tests/admin/assistant.spec.ts`.

Expected: all pass. The guide notes that `agent-session.spec.ts`'s first test flakes on a fresh stack on `main` too; re-run it before blaming the change.

- [ ] **Step 7: Commit**

```bash
git add test/e2e/lib/loom.ts test/e2e/tests/workitems/agent-session.spec.ts test/e2e/tests/workitems/agent-close.spec.ts test/e2e/tests/workitems/agents-page.spec.ts test/e2e/tests/workitems/feed-need-yous.spec.ts test/e2e/tests/workitems/agents-dock.spec.ts test/e2e/tests/workitems/agents-dock-namespace.spec.ts test/e2e/tests/admin/assistant.spec.ts test/e2e/tests/navigation/sticky-chrome.spec.ts
git commit -m "[ADEVT-405] E2E: the Agents dock (hop, drafts, count, toggle, phone, ?tab=agent, namespaces, one dock)"
```

---

### Task 9: Wording and docs, then the full gates

**Files:**
- Modify: `api/internal/service/agent_prompt.tmpl` (lines 20 and 22), `api/internal/service/testdata/agent_prompt.golden` (line 15), `api/internal/service/agent_prompt_test.go` (line 171)
- Modify: `api/internal/service/transition_output_reply.go` (line 17), `api/internal/service/transition_output_reply_test.go` (line 148)
- Modify: `README.md` (line 86), `docs/ARCHITECTURE.md` (lines 306 and 411, and the endpoint list near line 348)

- [ ] **Step 1: Change the agent-facing wording**

- **The prompt.** In the template, the golden file and the test, "on the item's Agent tab in Weaver" becomes "in the item's agent chat in Weaver".
- **The cut note.** `outputCutNote` becomes `"_(Cut to fit. The full reply is in the item's agent chat.)_"`, and so does the test's `note` constant. Comments already posted keep the old text.
- **Run the service tests.**
  - Command: `loom job run -d "ADEVT-405 service tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race'`
  - Expected: PASS.

- [ ] **Step 2: Update the README and ARCHITECTURE**

- **README line 86:** "…then answer its questions and reply in the Agents panel, beside any page".
- **ARCHITECTURE line 306:** "the item's Agent tab shows it" becomes "the Agents dock (`web/src/components/agent/AgentDock.tsx`) shows it beside any page".
- **A new bullet after the needs-you one:**
  - `GET /user/agent-sessions` (`AgentSessionService.ListMine`) returns the caller's active sessions on items assigned to them, closing ones included, across namespaces, in the dock strip's order.
  - The order is waiting on you first, then oldest first.
  - The dock polls it every 30 s while open, and refreshes it and the needs-you list when the shown session's live read disagrees with its row.
- **The polling line (411):** "5 s for the session the Agents dock shows while it is open, 30 s otherwise (the item header's badge, the dock's strip, the Feed)".

- [ ] **Step 3: Run the full gates**

- **Command:** `loom job run -d "ADEVT-405 make test" -- nix develop -c make test`. It runs `test-api`, `test-mcp`, `test-web`, `lint-docs` and `lint-ci`.
- **Expected:** PASS. `lint-docs` resolves the new ARCHITECTURE paths.
- **Then the E2E suite**, never alongside the step above: `loom job submit -d "ADEVT-405 e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`. Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add api/internal/service/agent_prompt.tmpl api/internal/service/testdata/agent_prompt.golden api/internal/service/agent_prompt_test.go api/internal/service/transition_output_reply.go api/internal/service/transition_output_reply_test.go README.md docs/ARCHITECTURE.md
git commit -m "[ADEVT-405] Point agents and docs at the agent chat, not the Agent tab"
```

- [ ] **Step 5: Record what a future session needs**

Per the root `CLAUDE.md` ("Updating docs/claude/"): if the work taught a lesson no rule holds, write a guide in `docs/claude/`, list it in `docs/claude/INDEX.md`, and commit it.

A likely one: a component that can show another namespace's item must address every request by that namespace, and widen its cache keys only when the namespace isn't the active one (`paneNamespace`). Otherwise `syncFromUrl`'s reset of `['projects', …]` keys and the header's invalidations miss each other.
