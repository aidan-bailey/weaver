# Feed "Need yous" Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The Feed lists every agent session waiting on the user (needs-you or done) on items assigned to them, across every namespace and project. The user can answer each one there, and a live badge on the Feed nav item shows how many are waiting.

**Architecture:**
- A new user-level endpoint, `GET /api/v1/user/agent-sessions/needs-you`, lists rows from `loom_sessions` joined to item, project, namespace, repository and the user's project role. It never calls loom.
- The web app polls that list every 30 s for both the Feed section and the nav badge.
- Each Feed entry reads its item's existing `GET …/agent-session` (a live loom read) every 5 s, renders the Agent tab's `NeedsYou` / `ReplyBox` components, and refreshes the list when it stops waiting.

**Tech Stack:** Go 1.25 (chi, database/sql, Postgres), React + TypeScript (TanStack Query, react-i18next, Tailwind), Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-03-feed-need-yous-design.md`

## Global Constraints

- A row is **waiting on the user** when it isn't ended and either `session_group = 'needs_you'`, or `session_group = 'your_turn'` with `verdict = 'done'`. One definition, on both sides (SQL and `isWaitingOnUser` in TS).
- **Scope:** only work items whose `assignee_id` is the user. The user must also be in `project_members` with a role in `agentReadRoles` (owner, admin, member, viewer). Customers are excluded. A system admin gets no wider view.
- `can_answer` is true when the role is in `agentWriteRoles` (owner, admin, member).
- **Order:** needs-you rows first, then done; within each, newest `created_at` first.
- The **Approve** button sends exactly the text `Approve` through the existing send endpoint.
- **Plan approval** (a permission ask with `tool === 'ExitPlanMode'`): Allow becomes "Approve plan" and Deny becomes "Reply with changes". It still sends `{allow: false, message}`. This applies in the Agent tab too.
- No breaking API change: existing endpoints, function signatures and query keys keep working. New parameters are optional.
- Project keys are unique per namespace only. Every per-item request from the Feed goes through `nsPrefix(slug)`, and every Feed query key carries the namespace slug.
- `Send` and `Answer` in `AgentSessionService` stay unchanged.
- **Times:** UTC on the wire, formatted in the browser (`formatRelativeTime` from `@/utils/duration`).
- **Commits** start with `[ADEVT-82]` and carry no `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage by path; never `git add -A` or `.`.
- **Builds and tests** run through `loom job run -d "<what>" -- <cmd>` (or `loom job submit`). Here mise is absent, so the pinned toolchain comes from `nix develop -c …`.
- **i18n:** every new key goes in `web/src/i18n/en.json` and all eight other locales (`ar de es fr ja ko pt zh`), translated. `web/src/i18n/i18n.test.ts` fails on a missing key or on an untranslated English copy outside its allowlist.
- `web/src/utils/*.ts` helpers that Vitest imports must not import `@/api/client` (it touches `localStorage` at import time). Use `import type` for API types.

## Review Focus

1. **The same project key in two namespaces** (both have `WEB-1` waiting). Each entry must read and answer its own session. Pinned by `agentSessionQueryKey` tests (Task 3) and by `nsPrefix(slug)` in the paths.
2. **Loom unreachable or slow.** The entry stays, shows the stored `wait_reason` and a note, offers no controls, and never hides because loom failed. Pinned by `stillWaiting` / `entryBody` tests (Task 3).
3. **An assigned viewer.** The entry shows, but with no answer controls. Pinned by the handler test (`can_answer: false`, Task 2) and the `entryBody` test (Task 3).
4. **A plain "Your turn" or a working session on an assigned item** never appears, and a done one does. Pinned by the query shape test (Task 1), `isWaitingOnUser` tests (Task 3) and the E2E (Task 6).
5. **An ask already answered elsewhere** (loom 409 `agent_session_ask_closed`). The existing `Asks` error shows, the view refetches, and the entry hides once loom's group moves on. Covered by existing `Asks` behaviour plus `stillWaiting` (Task 3). No new test beyond the helper's.

---

### Task 1: Store and service: the user's waiting sessions

**Files:**
- Modify: `api/internal/model/loom_session.go` (after `ActiveLoomSession`)
- Modify: `api/internal/repository/loom_session.go` (after `ActiveForProject`)
- Modify: `api/internal/repository/loom_session_test.go`
- Modify: `api/internal/service/agent_session.go` (interface `AgentSessionRepository`; new method after `ListActiveForProject`)
- Modify: `api/internal/service/agent_session_test.go` (fake `asFakeSessions`; new test after `TestAgentSessionService_ListActiveForProject`)
- Modify: `api/internal/handler/agent_session_test.go` (fake `ashSessions` gains the method so the package compiles; Task 2 uses it)

**Interfaces:**
- Produces:
  - `model.NeedsYouLoomSession`:
    ```go
    // NeedsYouLoomSession is a session waiting on its item's assignee (needs-you or done),
    // with what the Feed shows from its item, project, namespace and repository, and
    // the assignee's project role.
    type NeedsYouLoomSession struct {
        ActiveLoomSession
        ProjectKey    string
        ProjectName   string
        NamespaceSlug string
        NamespaceName string // namespaces.display_name
        Role          string // the user's project role
    }
    ```
  - `func (r *LoomSessionRepository) NeedsYouForUser(ctx context.Context, userID uuid.UUID) ([]model.NeedsYouLoomSession, error)`
  - `AgentSessionRepository` gains `NeedsYouForUser(ctx context.Context, userID uuid.UUID) ([]model.NeedsYouLoomSession, error)`
  - `func (s *AgentSessionService) ListNeedsYou(ctx context.Context, info *model.AuthInfo) ([]model.NeedsYouLoomSession, error)`
  - `func CanAnswerAgent(role string) bool` (service package, exported: true when `role` is in `agentWriteRoles`)

- [ ] **Step 1: Write the failing query shape test** `TestNeedsYouForUserQuery_Shape` in `api/internal/repository/loom_session_test.go`, in the style of `TestActiveForProjectQuery_Shape`. It asserts `needsYouForUserQuery` contains each of:
  - `"ls.ended_at IS NULL"`
  - `"w.assignee_id = $1"`
  - `"JOIN project_members pm ON pm.project_id = p.id AND pm.user_id = $1"`
  - `"pm.role IN ('owner', 'admin', 'member', 'viewer')"`
  - `"w.deleted_at IS NULL"`
  - `"p.deleted_at IS NULL"`
  - `"JOIN namespaces ns ON ns.id = p.namespace_id"`
  - `"LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL"`
  - `"(ls.session_group = 'needs_you' OR (ls.session_group = 'your_turn' AND ls.verdict = 'done'))"`
  - `"ORDER BY (ls.session_group = 'needs_you') DESC, ls.created_at DESC"`

  Go tests never reach Postgres, so the E2E in Task 6 runs this SQL for real. Say so in the test's comment.

- [ ] **Step 2: Write the failing service test** `TestAgentSessionService_ListNeedsYou`:
  - The fake `asFakeSessions` gets a `needsYou []model.NeedsYouLoomSession` field and a `needsYouUser uuid.UUID` field it records. `NeedsYouForUser` stores `userID` and returns `needsYou`.
  - With loom on, a user `info` returns the fake's rows unchanged, and the fake recorded `info.UserID`.
  - `nil` info returns `model.ErrForbidden`, and so does `&model.AuthInfo{UserID: …, KeyType: model.KeyTypeSystem}`.
  - With loom off (build the service from `e.deps(nil)`), the result is an empty non-nil slice, and the fake was never called (`needsYouUser == uuid.Nil`).
  - `CanAnswerAgent`: `owner`, `admin`, `member` → true; `viewer`, `customer`, `""` → false.

  Add the same method to `ashSessions` in `api/internal/handler/agent_session_test.go` (returning a `needsYou` field) so the handler package compiles.

- [ ] **Step 3: Run them to verify they fail**

  Run: `loom job run -d "ADEVT-82 task 1 red" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ ./internal/service/ -run "NeedsYou" -race'`
  Expected: build failure (`needsYouForUserQuery`, `NeedsYouForUser`, `ListNeedsYou`, `CanAnswerAgent` undefined).

- [ ] **Step 4: Implement**
  - Add `model.NeedsYouLoomSession`.
  - In the repository, add `needsYouForUserQuery`: `SELECT ` + `qualifiedLoomSessionColumns` + `, w.item_number, w.title, sr.name, sr.full_name, p.key, p.name, ns.slug, ns.display_name, pm.role FROM loom_sessions ls JOIN work_items w … JOIN projects p … JOIN namespaces ns … JOIN project_members pm … LEFT JOIN source_repositories sr … WHERE …`, with the clauses the shape test pins.
  - Scan it with a scanner like `activeLoomSessionScanner`, appending the five extra columns.
  - `NeedsYouForUser` wraps errors as `"listing the user's waiting loom sessions: %w"`.
  - `ListNeedsYou` refuses a nil or system-key `info` with `model.ErrForbidden`, returns `[]model.NeedsYouLoomSession{}` while `!s.Enabled()`, and otherwise returns the repository's rows, wrapping errors as `"listing the user's waiting agent sessions: %w"`.
  - Doc comments say it never calls loom.

- [ ] **Step 5: Run them to verify they pass**

  Run: `loom job run -d "ADEVT-82 task 1 green" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ ./internal/service/ ./internal/handler/ -race'`
  Expected: PASS.

- [ ] **Step 6: Commit**

  ```bash
  git add api/internal/model/loom_session.go api/internal/repository/loom_session.go api/internal/repository/loom_session_test.go api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/handler/agent_session_test.go
  git commit -m "[ADEVT-82] List the agent sessions waiting on a user across their projects"
  ```

### Task 2: Handler and route: `GET /user/agent-sessions/needs-you`

**Files:**
- Modify: `api/internal/handler/agent_session.go` (response type and handler after `ListActive`)
- Modify: `api/internal/handler/agent_session_test.go` (route in `serve`; new test after `TestAgentSessionHandler_ListActive`)
- Modify: `api/cmd/server/main.go` (beside the `/user/inbox` route group)

**Interfaces:**
- Consumes: `AgentSessionService.ListNeedsYou`, `model.NeedsYouLoomSession`, `service.CanAnswerAgent` (Task 1).
- Produces, over HTTP, `GET /api/v1/user/agent-sessions/needs-you`. It returns `{"data": [row…]}`, where each row is every `activeAgentSessionResponse` field plus:
  ```
  project_key: string, project_name: string, namespace_slug: string,
  namespace_name: string, can_answer: boolean
  ```
- Go: `type needsYouAgentSessionResponse struct { activeAgentSessionResponse; ProjectKey … }`, `func toNeedsYouAgentSessionResponse(s *model.NeedsYouLoomSession) needsYouAgentSessionResponse`, `func (h *AgentSessionHandler) ListNeedsYou(w http.ResponseWriter, r *http.Request)`.

- [ ] **Step 1: Write the failing test** `TestAgentSessionHandler_ListNeedsYou`. Register `r.Get("/user/agent-sessions/needs-you", e.h.ListNeedsYou)` in `ashEnv.serve`. Set the fake's `needsYou` to two rows:
  - a member's needs-you row (`Role: "member"`, `ProjectKey: "PROJ"`, `ProjectName: "Project"`, `NamespaceSlug: "acme"`, `NamespaceName: "Acme"`, `ItemNumber: 23`, `RepoFullName: "acme/weaver"`);
  - a viewer's done row (`Role: "viewer"`, `SessionGroup: "your_turn"`, `Verdict: "done"`, no repository).

  Assert:
  - `200` and both rows in order.
  - Row 0 has `project_key == "PROJ"`, `namespace_slug == "acme"`, `namespace_name == "Acme"`, `project_name == "Project"`, `item_number == 23`, `repository_name == "acme/weaver"` and `can_answer == true`.
  - Row 1 has `can_answer == false` and `repository_name` present and `null`.
  - An empty fake gives `[]`, not `null`.
  - An anonymous request gives `401`.
  - With loom off (`newASHEnv(t, false)`), the result is `200` with `[]`.

- [ ] **Step 2: Run it to verify it fails**

  Run: `loom job run -d "ADEVT-82 task 2 red" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run TestAgentSessionHandler_ListNeedsYou -race'`
  Expected: build failure (`ListNeedsYou` undefined).

- [ ] **Step 3: Implement** `ListNeedsYou` like `ListActive`: 401 without auth info, service errors through `handleAgentSessionError(w, r, err, "failed to list waiting agent sessions")`, then `writeData(w, http.StatusOK, out)` with `out := make([]needsYouAgentSessionResponse, 0, len(rows))`. The response builder reuses `toActiveAgentSessionResponse(&s.ActiveLoomSession)`. Register `r.Get("/user/agent-sessions/needs-you", agentSessions.ListNeedsYou)` in `api/cmd/server/main.go` right after the `/user/inbox` route block, under a `// User's waiting agent sessions (Feed)` comment.

- [ ] **Step 4: Run the handler and service packages**

  Run: `loom job run -d "ADEVT-82 task 2 green" -- nix develop -c sh -c 'cd api && go build ./... && go test ./internal/handler/ ./internal/service/ -race -cover'`
  Expected: PASS, and coverage for both packages stays at or above what it was before.

- [ ] **Step 5: Commit**

  ```bash
  git add api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go api/cmd/server/main.go
  git commit -m "[ADEVT-82] Serve the user's waiting agent sessions at /user/agent-sessions/needs-you"
  ```

### Task 3: Web data layer: namespaced calls, the needs-you query, helpers, badge

**Files:**
- Modify: `web/src/api/agentSessions.ts`
- Modify: `web/src/hooks/useAgentSession.ts`
- Modify: `web/src/utils/agentSession.ts` and `web/src/utils/agentSession.test.ts` (query key builder)
- Create: `web/src/utils/needsYou.ts`, `web/src/utils/needsYou.test.ts`
- Modify: `web/src/components/AppSidebar.tsx` (Feed badge)

**Interfaces:**
- Consumes: the endpoint from Task 2.
- Produces:
  - `web/src/api/agentSessions.ts`:
    - `export interface NeedsYouSession extends ActiveAgentSession { project_key: string; project_name: string; namespace_slug: string; namespace_name: string; can_answer: boolean }`
    - `export async function listNeedsYou(): Promise<NeedsYouSession[]>` (GET `/user/agent-sessions/needs-you`, not namespaced; `?? []`)
    - `getAgentSession(projectKey, itemNumber, namespace?: string)`
    - `sendAgentReply(projectKey, itemNumber, text, namespace?: string)`
    - `answerAgentAsk(projectKey, itemNumber, ask, body, namespace?: string)`
    - `sessionPath(projectKey, itemNumber, namespace?)` uses `nsPrefix(namespace)`.
  - `web/src/utils/agentSession.ts`: `export function agentSessionQueryKey(projectKey: string, itemNumber: number, namespace?: string): unknown[]`. Without a namespace it returns exactly today's `['projects', projectKey, 'items', itemNumber, 'agent-session']`. With one, it returns `['namespaces', namespace, 'projects', projectKey, 'items', itemNumber, 'agent-session']`.
  - `web/src/hooks/useAgentSession.ts`:
    - `useAgentSession(projectKey, itemNumber, opts: { enabled: boolean; tabOpen: boolean; namespace?: string })`
    - `useSendAgentReply(projectKey, itemNumber, namespace?: string)`
    - `useAnswerAgentAsk(projectKey, itemNumber, namespace?: string)` (both invalidate `agentSessionQueryKey(projectKey, itemNumber, namespace)`)
    - `export const NEEDS_YOU_KEY = ['user', 'agent-sessions', 'needs-you']`
    - `useNeedsYou()` (enabled while `useLoomSettings().enabled`, `refetchInterval: AGENT_POLL_IDLE_MS`)
    - `useNeedsYouCount(): number | undefined` (same key and fn, `select: needsYouBadge`)
    - `useStartAgentSession` additionally invalidates `NEEDS_YOU_KEY`.
  - `web/src/utils/needsYou.ts` (type-only imports from `@/api/agentSessions` and `@/api/loomTypes`; `toUrlSegment` from `@/utils/namespaceUrl`):
    - `isWaitingOnUser(s: { session_group: string | null; verdict: string | null; ended_at?: string | null }): boolean`
    - `stillWaiting(view: AgentSessionView | null | undefined): boolean`. It is false only when `view.session.ended_at` is set, or `view.loom` is present and `!isWaitingOnUser({ session_group: view.loom.group, verdict: view.loom.verdict ?? null })`. Otherwise it's true, including no view yet, `loom_error`, or `loom === null`.
    - `type EntryBody = 'loading' | 'unreachable' | 'readOnly' | 'asks' | 'reply'`
    - `entryBody(view: AgentSessionView | null | undefined, canAnswer: boolean): EntryBody`, in this order: no view → `loading`; `view.loom` null → `unreachable`; `!canAnswer` → `readOnly`; `(view.loom.asks ?? []).length > 0` → `asks`; otherwise `reply`.
    - `entryReason(row: NeedsYouSession, loom: Session | null): string`. The first non-empty of: `loom.wait.reason`, `loom.gist`, `loom.last_message`, `row.wait_reason`, else `''`.
    - `itemAgentTabPath(namespaceSlug: string, projectKey: string, itemNumber: number): string`, which returns `/${toUrlSegment(slug)}/projects/${key}/items/${n}?tab=agent`.
    - `needsYouBadge(rows: unknown[] | undefined): number | undefined` (length when > 0, else `undefined`).
    - `export const APPROVE_TEXT = 'Approve'`

- [ ] **Step 1: Write the failing tests**

  `web/src/utils/needsYou.test.ts`:
  - **`isWaitingOnUser`:**
    - `{needs_you, null}` → true
    - `{your_turn, 'done'}` → true
    - `{your_turn, 'waiting'}`, `{your_turn, null}`, `{working, null}`, `{paused, null}`, `{null, null}` → false
    - `{needs_you, null, ended_at: '2026-12-03T00:00:00Z'}` → false
  - **`stillWaiting`:**
    - `undefined` → true
    - a view with `loom: null, loom_error: 'loom_unreachable'` and a `needs_you` row → true
    - a view whose loom is `{group: 'working'}` → false
    - a view whose loom is `{group: 'your_turn', verdict: 'done'}` → true
    - a view whose row has `ended_at` set → false
  - **`entryBody`:**
    - `undefined` → `'loading'`
    - `loom: null` → `'unreachable'`
    - loom with asks and `canAnswer=false` → `'readOnly'`
    - loom with one ask and `canAnswer=true` → `'asks'`
    - loom with `asks: null` → `'reply'`
  - **`entryReason`:**
    - `wait.reason 'Claude asked a question'` wins
    - empty reason with `gist 'Opened PR #12'` → the gist
    - empty reason and gist with `last_message 'All done'` → `'All done'`
    - `loom: null` with row `wait_reason 'stored'` → `'stored'`
  - **`itemAgentTabPath`:** `('default','WEB',3)` → `'/d/projects/WEB/items/3?tab=agent'`, and `('acme','WEB',3)` → `'/acme/projects/WEB/items/3?tab=agent'`.
  - **`needsYouBadge`:** `undefined` → `undefined`, `[]` → `undefined`, `[{},{}]` → `2`.

  `web/src/utils/agentSession.test.ts`:
  - `agentSessionQueryKey('WEB', 1)` equals `['projects','WEB','items',1,'agent-session']`.
  - The keys for `('WEB', 1, 'acme')` and `('WEB', 1, 'beta')` differ from each other and from the un-namespaced key.

  Build the `Session` fixtures with only the fields the helpers read, cast with `as Session`.

- [ ] **Step 2: Run them to verify they fail**

  Run: `loom job run -d "ADEVT-82 task 3 red" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/needsYou.test.ts src/utils/agentSession.test.ts'`
  Expected: FAIL (module `./needsYou` not found, `agentSessionQueryKey` not exported).

- [ ] **Step 3: Implement** the helpers, API functions and hooks as listed in Interfaces. Replace `agentSessionKey` in the hooks file with `agentSessionQueryKey`. In `AppSidebar.tsx`, call `useNeedsYouCount()` and give the `'/user/feed'` item `badge: needsYouCount` in the same `userNavItems(t).map` that sets the Inbox badge.

- [ ] **Step 4: Run tests, lint and typecheck**

  Run: `loom job run -d "ADEVT-82 task 3 green" -- nix develop -c sh -c 'cd web && npx vitest run && npm run lint && npm run typecheck'`
  Expected: PASS with no lint errors.

- [ ] **Step 5: Commit**

  ```bash
  git add web/src/api/agentSessions.ts web/src/hooks/useAgentSession.ts web/src/utils/agentSession.ts web/src/utils/agentSession.test.ts web/src/utils/needsYou.ts web/src/utils/needsYou.test.ts web/src/components/AppSidebar.tsx
  git commit -m "[ADEVT-82] Query the user's waiting agent sessions and badge the Feed nav item"
  ```

### Task 4: Agent components take a namespace; plan approval labels

**Files:**
- Modify: `web/src/components/agent/NeedsYou.tsx`, `web/src/components/agent/Asks.tsx`, `web/src/components/agent/ReplyBox.tsx`
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`

**Interfaces:**
- Consumes: `useSendAgentReply(…, namespace?)` and `useAnswerAgentAsk(…, namespace?)` (Task 3).
- Produces: `NeedsYou`, `Asks` and `ReplyBox` accept an optional `namespace?: string` prop. `Asks`'s `ItemRef` gains `namespace?: string`, and `NeedsYou` passes it to `Asks`. With no namespace, behaviour is unchanged.
- New i18n keys (en copy fixed here):
  - `"agent.ask.approvePlan": "Approve plan"`
  - `"agent.ask.requestChanges": "Reply with changes…"`
  - `"agent.ask.requestChangesTitle": "Reply with changes"`
  - `"agent.ask.requestChangesBody": "Claude keeps planning and revises the plan with your notes."`
  - `"agent.ask.requestChangesField": "What to change in the plan"`
  - `"agent.ask.requestChangesAction": "Send changes"`

- [ ] **Step 1: Write the failing test.** Add `isPlanApproval(ask: Ask): boolean` (true when `ask.kind === 'permission' && ask.tool === 'ExitPlanMode'`) to `web/src/utils/loomAsks.ts`. In `web/src/utils/loomAsks.test.ts`, assert:
  - true for `{kind:'permission', tool:'ExitPlanMode'}`;
  - false for `{kind:'permission', tool:'Bash'}`;
  - false for `{kind:'question'}`.

- [ ] **Step 2: Run it to verify it fails**

  Run: `loom job run -d "ADEVT-82 task 4 red" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/loomAsks.test.ts'`
  Expected: FAIL (`isPlanApproval` not exported).

- [ ] **Step 3: Implement**
  - Thread `namespace` through the three components into their hooks.
  - In `PermissionAsk`, when `isPlanApproval(ask)`, the Allow button reads `agent.ask.approvePlan` and the Deny button reads `agent.ask.requestChanges`.
  - `AskCard`'s deny modal uses the `requestChanges*` title, body, field and action keys for a plan approval, and the existing `deny*` keys otherwise. Drop `destructive` for the plan case.
  - Add the six keys to all nine locale files, translated.

- [ ] **Step 4: Run tests, lint and typecheck**

  Run: `loom job run -d "ADEVT-82 task 4 green" -- nix develop -c sh -c 'cd web && npx vitest run && npm run lint && npm run typecheck'`
  Expected: PASS, including `i18n completeness`.

- [ ] **Step 5: Commit**

  ```bash
  git add web/src/components/agent/NeedsYou.tsx web/src/components/agent/Asks.tsx web/src/components/agent/ReplyBox.tsx web/src/utils/loomAsks.ts web/src/utils/loomAsks.test.ts web/src/i18n/*.json
  git commit -m "[ADEVT-82] Let agent ask components answer in any namespace; label plan approvals"
  ```

### Task 5: The Feed's Need yous section

**Files:**
- Create: `web/src/components/agent/NeedsYouFeed.tsx` (exports `NeedsYouFeed` and the per-entry `NeedsYouFeedEntry`)
- Modify: `web/src/pages/InboxPage.tsx` (`FeedPage`)
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`

**Interfaces:**
- Consumes:
  - `useNeedsYou`, `NEEDS_YOU_KEY`, `useAgentSession(…, {namespace})`, `useSendAgentReply(…, namespace)`, `useLoomSettings` (Task 3)
  - `stillWaiting`, `entryBody`, `entryReason`, `itemAgentTabPath`, `APPROVE_TEXT` (Task 3)
  - `NeedsYou` and `ReplyBox` with `namespace` (Task 4)
  - `AgentStatusBadge`, `formatRelativeTime`
- Produces: `export function NeedsYouFeed(): ReactElement | null`. It renders nothing while loom is off.
- DOM hooks for the E2E: the section is `<section aria-labelledby=…>` with an `<h2>` reading `feed.needsYou.title`, and each entry is `data-testid="needs-you-entry"`.
- New i18n keys (en copy fixed here):
  - `"feed.needsYou.title": "Need yous"`
  - `"feed.needsYou.empty": "No agents are waiting on you."`
  - `"feed.needsYou.waiting": "Waiting {{when}}"`
  - `"feed.needsYou.unreachable": "Can't reach loom right now; this is the last known state."`
  - `"feed.needsYou.readOnly": "You can view this session but not answer it."`
  - `"feed.needsYou.approve": "Approve"`
  - `"feed.needsYou.openSession": "Open session"`
  - `"feed.needsYou.failed": "Couldn't load the agents waiting on you."`

- [ ] **Step 1: Implement `NeedsYouFeedEntry({ row }: { row: NeedsYouSession })`**
  - **Live read:** `useAgentSession(row.project_key, row.item_number, { enabled: true, tabOpen: true, namespace: row.namespace_slug })`.
  - **Hiding:** compute `waiting = stillWaiting(view)`. When it turns false, a `useEffect` calls `queryClient.invalidateQueries({ queryKey: NEEDS_YOU_KEY })` and the entry returns `null`.
  - **Header:**
    - `row.namespace_name` · `row.project_key`;
    - a `Link` to `itemAgentTabPath(row.namespace_slug, row.project_key, row.item_number)` reading `{project_key}-{item_number} {item_title}`;
    - `row.repository_name ?? '—'`;
    - `AgentStatusBadge` for `view?.session ?? row`;
    - `feed.needsYou.waiting` with `formatRelativeTime(view.loom.since)` (title = the absolute local time), or `—` without a loom `since`.
  - **Body**, switched on `entryBody(view, row.can_answer)`:
    - `loading`: `entryReason(row, null)`.
    - `unreachable`: the reason plus `feed.needsYou.unreachable`.
    - `readOnly`: `entryReason(row, view.loom)` plus `feed.needsYou.readOnly`.
    - `asks`: `<NeedsYou projectKey itemNumber session={view.loom} namespace={row.namespace_slug} />`.
    - `reply`: the reason, an Approve `Button` that sends `APPROVE_TEXT` through `useSendAgentReply(row.project_key, row.item_number, row.namespace_slug)` (disabled while pending; errors through `getLocalizedError(err, t, 'agent.reply.failed')`), and `<ReplyBox … namespace={row.namespace_slug} />`.
  - **Link:** a `feed.needsYou.openSession` link to the same path.

- [ ] **Step 2: Implement `NeedsYouFeed()`**
  - It returns `null` while loom is off.
  - Otherwise: the `<h2>` with the row count beside it, then a `Spinner` while loading, `feed.needsYou.failed` on error, `feed.needsYou.empty` for zero rows, else one `NeedsYouFeedEntry` per row keyed by `row.id`, in server order.
  - In `FeedPage`, render `<NeedsYouFeed />` above the existing placeholder, inside a vertical stack.
  - Add the eight keys to all nine locale files, translated.

- [ ] **Step 3: Run tests, lint, typecheck and build**

  Run: `loom job run -d "ADEVT-82 task 5" -- nix develop -c make test-web`
  Expected: PASS (eslint, Vitest including `i18n completeness`, `tsc -b && vite build`).

- [ ] **Step 4: Commit**

  ```bash
  git add web/src/components/agent/NeedsYouFeed.tsx web/src/pages/InboxPage.tsx web/src/i18n/*.json
  git commit -m "[ADEVT-82] Show and answer agent Need yous on the Feed"
  ```

### Task 6: E2E against the loom stub, and docs

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs` (the `reply` function and the header comment)
- Create: `test/e2e/tests/workitems/feed-need-yous.spec.ts`
- Modify: `docs/ARCHITECTURE.md` (the "Loom agent sessions" section)

**Interfaces:**
- Consumes: the Feed UI (Task 5) and the endpoint (Task 2).
- Produces: in the stub, a reply whose trimmed text is exactly `[e2e] finish` makes the session `status: 'Ready'`, `group: 'your_turn'`, `verdict: 'done'`, `lastMessage: 'Finished: PR is up'`. Every other reply behaves as today.

- [ ] **Step 1: Change the stub** as above, and add a line to its header comment.

- [ ] **Step 2: Write the spec** `feed-need-yous.spec.ts`, reusing `setUp` from `agents-page.spec.ts` (copy it; it isn't exported) but create the item with `assignee_id: testUser.id`. A second item, `Unassigned work`, has no assignee and links the same repository. Steps:
  1. **Start both.** Start agents on both items through the API and poll each `GET …/agent-session` until `session_group === 'needs_you'`, like `agents-page.spec.ts`.
  2. **Open the Feed** with `page.goto('/user/feed')`. `getByTestId('needs-you-entry')` has count 1 (timeout 45000).
  3. **Entry contents.** It contains `Default` (the default namespace's display name; read it from `GET /api/v1/namespaces` if it differs), `testProject.key`, `${key}-${n}`, `Fix login redirect`, `repo.name`, `Needs you` and `Which approach should I take?`. It does not contain `Unassigned work`.
  4. **Badge.** The Feed nav link (`getByRole('link', { name: /Feed/ })`, visible) contains `1`.
  5. **Answer.** Pick `Small fix` and click `Answer`. The entry count goes to 0 (timeout 20000), and the Feed link no longer contains a count (timeout 45000).
  6. **Done.** POST `{text: '[e2e] finish'}` to the assigned item's `…/agent-session/send`, and poll the session until `verdict === 'done'`. Reload the Feed. The entry shows `Done` and `Finished: PR is up`.
  7. **Approve.** Click `Approve`, then `expect.poll` on `GET ${LOOM_STUB_URL}/__stub/sessions` until that session's `replies` includes `'Approve'`. The entry stays (the stub stays done).
  8. **Link.** Clicking the entry's item link lands on `?tab=agent`.

  `test.setTimeout(180000)`. A `finally` deletes the repository, as in `agents-page.spec.ts`.

- [ ] **Step 3: Run the spec in its own Docker stack**, following `docs/claude/e2e-one-spec-docker.md`, with `-p weaver-e2e-adevt82` and `tests/workitems/feed-need-yous.spec.ts`:

  Run: `loom job run -d "ADEVT-82 e2e feed" -- sh -c '<the procedure's commands>'`
  Expected: `1 passed`.

- [ ] **Step 4: Update `docs/ARCHITECTURE.md`.** Add a bullet after the `…/agent-sessions/active` one. It covers:
  - `GET /user/agent-sessions/needs-you` (`AgentSessionService.ListNeedsYou`) returns the active sessions waiting on the user (`needs_you`, or `your_turn` with verdict `done`) on items assigned to them, in projects where they hold a read role, across namespaces;
  - it never calls loom;
  - the Feed polls it every 30 s and the nav badge shares the query;
  - each Feed entry reads its item's session live (5 s) and refreshes the list once loom shows it no longer waiting, because `Send` and `Answer` don't store state.

- [ ] **Step 5: Run the docs lint**

  Run: `loom job run -d "ADEVT-82 lint-docs" -- nix develop -c make lint-docs`
  Expected: PASS.

- [ ] **Step 6: Commit**

  ```bash
  git add test/e2e/stubs/loom/server.mjs test/e2e/tests/workitems/feed-need-yous.spec.ts docs/ARCHITECTURE.md
  git commit -m "[ADEVT-82] E2E the Feed's Need yous against the loom stub; document the endpoint"
  ```

### Final gate

- [ ] Run: `loom job submit -d "ADEVT-82 make test" -- nix develop -c make test`. Expected: PASS.
- [ ] Run: `loom job submit -d "ADEVT-82 make test-e2e" --lock weaver-e2e -- nix develop -c make test-e2e`. Expected: no failures.
