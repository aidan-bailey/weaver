# The Companion's Mockup on the Agents Workspace: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** While the shown agent's brainstorm companion has a current screen, the Agents workspace page (`/user/agents`) shows it in a sandboxed frame beside the chat, and the user can widen it.

**Architecture:** Weaver's API relays loom's page read as JSON (`{screen, changed, html}`). The web app learns that a screen exists from the session view it already polls (`view.loom.mockup`), reads the page only when the screen changes or the user reloads, and draws it in `<iframe sandbox="allow-scripts" srcdoc>` with loom's content policy prepended as a `<meta>` tag. A pure module owns the policy, the frame's props, the query key and the layout decision.

**Tech Stack:** Go (chi, `httptest`), React + TypeScript (TanStack Query, Tailwind v4, react-i18next), Vitest (no DOM), Playwright against the Node loom stub.

**Spec:** `docs/superpowers/specs/2026-12-11-agents-workspace-mockup-design.md`. Read it first; this plan argues from it.

## Global Constraints

- Prefix every commit message with `[ADEVT-748]`. Never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage and commit by path.
- Run Go, Node and npm through a `make` target or `mise exec -- <cmd>` (root `CLAUDE.md`).
- The frame's sandbox is exactly `allow-scripts`. No blob URL, no `allow-same-origin`, no other sandbox token, no `allow` attribute.
- The content policy, verbatim: `default-src 'none'; script-src 'unsafe-inline' https:; style-src 'unsafe-inline' https:; img-src data: https:; font-src data: https:; connect-src 'none'; form-action 'none'; base-uri 'none'`
- The mockup relay never calls `relayError`: a loom 404 must not end the session's row.
- No change to `api/internal/middleware/security.go` or `docker/nginx.conf`.
- No new poll: the page read has no refetch interval, and runs only while a frame is on screen.
- The page's query key is not under `agentSessionQueryKey`'s prefix.
- Every request and query key of a component that can show another namespace's item goes through `paneNamespace` (`web/src/utils/agentDock.ts`).
- Every new string is in all ten locale files (`web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json` and any other the directory holds), flat keys. No native `title` tooltips: use `Tooltip` (`web/src/components/ui/Tooltip.tsx`).
- No ancestor of the top bar or a sidebar gets `overflow-hidden` or `overflow-auto`.
- Pure modules only under Vitest, free of `@/api/client` (type-only imports are fine).
- No new lines in `api/CLAUDE.md` or `web/CLAUDE.md` (both are at their size budgets); the rules go in the guide of Task 5.
- The dock's use of `AgentSessionPane` is unchanged.

## Review Focus

Each line's test is in the task named.

1. **A page that is a bare fragment (no doctype, no `<html>`) or carries its own `<meta>` policy or `<base>`:** it is still bound by Weaver's policy. Task 3, E2E test 3 runs the probe for a full document and for a fragment.
2. **A page whose HTML holds `"`, `&` and `</iframe>`:** the frame shows it intact and the app around it is unharmed. Task 3, E2E test 2's page holds all three.
3. **A loom that sends no `mockup` field, an empty `screen`, or a stale `mockup` on an ended session:** no column and no button. Task 2, `mockupOf` cases.
4. **Switching agents while a mockup shows:** one agent's page never shows under another's name. Task 2, `agentMockupQueryKey` differs by item, namespace and `changed`.
5. **A page at loom's 1 MiB cap:** it arrives whole. Task 1, the client test's large-body case.

---

### Task 1: The API relay

**Files:**
- Modify: `api/internal/loom/client.go`, `api/internal/loom/client_test.go`
- Modify: `api/internal/service/agent_session.go` (the `LoomClient` interface, the keyed error, `Mockup`)
- Modify: `api/internal/handler/agent_session.go`, `api/internal/handler/agent_session_test.go`
- Modify: `api/cmd/server/main.go` (the route, beside `/turns`)
- Modify: every test fake that implements `service.LoomClient` (`asFakeLoom` in `api/internal/service/agent_session_test.go`, `toFakeLoom` in `api/internal/service/transition_output_test.go`, `ashLoom` in the handler test, and any other the compiler names)
- Modify: `web/src/i18n/*.json` (one key)

**Interfaces:**
- Produces: `GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session/mockup` answering `{"data": {"screen": string, "changed": string, "html": string}}`; error key `agent_mockup_unavailable` (404).

- [ ] **Step 1: Write the failing client test** in `api/internal/loom/client_test.go`, in the style of `TestTurnsSendAnswerKill` (`newStub`, `s.on`):

```go
func TestMockup(t *testing.T) {
	s, c := newStub(t)
	page := `{"screen":"layout.html","changed":"2026-12-11T10:00:00Z","html":"` + strings.Repeat("x", 1<<20) + `"}`
	s.on("GET", "/api/v1/sessions/7/mockup/page", 200, page)
	raw, err := c.Mockup(context.Background(), 7)
	if err != nil || string(raw) != page {
		t.Fatalf("mockup: %d bytes, %v", len(raw), err)
	}
	s.on("GET", "/api/v1/sessions/8/mockup/page", 409, `{"error":"no brainstorm companion is running in this session's worktree"}`)
	var rej *RejectedError
	if _, err := c.Mockup(context.Background(), 8); !errors.As(err, &rej) || rej.Status != 409 || !strings.Contains(rej.Message, "no brainstorm companion") {
		t.Fatalf("409: %v", err)
	}
	s.on("GET", "/api/v1/sessions/9/mockup/page", 404, `{"error":"not found"}`)
	if _, err := c.Mockup(context.Background(), 9); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404: %v", err)
	}
	s.on("GET", "/api/v1/sessions/10/mockup/page", 504, ``)
	if _, err := c.Mockup(context.Background(), 10); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("504: %v", err)
	}
}
```

- [ ] **Step 2: Run it.** `cd api && mise exec -- go test ./internal/loom/ -run TestMockup -race`. Expected: FAIL, `c.Mockup undefined`.

- [ ] **Step 3: Implement `func (c *Client) Mockup(ctx context.Context, id int64) (json.RawMessage, error)`** in `client.go`: a `GET` of `sessionPath(id, mockupPagePath)` through `c.do` on `c.http`, with `const mockupPagePath = "/mockup/page"` and a comment that the path is loom's to name.

- [ ] **Step 4: Run it.** Same command. Expected: PASS.

- [ ] **Step 5: Write the failing handler tests** in `api/internal/handler/agent_session_test.go`. Give `ashLoom` the fields `mockupRaw string` and `mockupErr error` and the method `Mockup(context.Context, int64) (json.RawMessage, error)` returning them; register `r.Get("/mockup", e.h.Mockup)` beside `/turns` in the test router. Tests (use `e.startAgent`, `e.serve`, `ashErrorKey`, `srData`, `e.onlyRow` as the neighbours do):

  - `TestAgentSessionHandler_Mockup`: before a start, a viewer's `GET ashBase+"/mockup"` is 404 `agent_session_not_found`. After `e.startAgent(t)` with `e.loom.mockupRaw = `{"screen":"layout.html","changed":"2026-12-11T10:00:00Z","html":"<h2>hi</h2>"}``, a viewer's GET is 200 and `data.screen == "layout.html"`, `data.html == "<h2>hi</h2>"`. A user with no project role gets the status the `/turns` route gives that user (assert the two are equal).
  - `TestAgentSessionHandler_Mockup_LoomErrors`, a table over `mockupErr`: `&loom.RejectedError{Status: 409, Message: "no brainstorm companion is running in this session's worktree"}` → 409, key `loom_rejected`, body contains the message; `loom.ErrUnreachable` → 503, key `loom_unreachable`; `loom.ErrUnauthorized` → the status and key the `/turns` route gives for it.
  - `TestAgentSessionHandler_Mockup_Loom404LeavesTheSessionLive`: with `mockupErr = loom.ErrNotFound`, the GET is 404 with key `agent_mockup_unavailable`; then `e.onlyRow(t).EndedAt == nil`, and `GET ashBase+"/"` is 200 with `data.session.ended_at` null.

- [ ] **Step 6: Run them.** `cd api && mise exec -- go test ./internal/handler/ -run 'TestAgentSessionHandler_Mockup' -race`. Expected: FAIL to compile (`e.h.Mockup` undefined).

- [ ] **Step 7: Implement.**
  - `LoomClient` gains `Mockup(ctx context.Context, id int64) (json.RawMessage, error)`; add the method to every fake the compiler names (return `nil, nil`).
  - `func errAgentMockupUnavailable() error`: `model.NewKeyedError(model.ErrNotFound, "agent_mockup_unavailable", "loom can't serve this session's mockup", nil)`.
  - `func (s *AgentSessionService) Mockup(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (json.RawMessage, error)`: `s.active(ctx, info, projectKey, itemNumber, agentReadRoles)`, then `s.loom.Mockup`. On `loom.ErrNotFound` return `errAgentMockupUnavailable()`; any other error through `loomError`. It must not call `relayError`, `end` or `endGone`; say why in the doc comment (the 404 may be a loom without the route).
  - `func (h *AgentSessionHandler) Mockup(w http.ResponseWriter, r *http.Request)`, shaped as `Turns`: `agentRequest`, the service call, `handleAgentSessionError(w, r, err, "failed to read agent session mockup")`, `writeData(w, http.StatusOK, raw)`. Nothing logs the body.
  - `r.Get("/mockup", agentSessions.Mockup)` after `/turns` in `api/cmd/server/main.go`.
  - `"errors.agent_mockup_unavailable": "Loom can't serve this session's mockup."` in `en.json`, translated in every other locale file.

- [ ] **Step 8: Run.** `cd api && mise exec -- go test ./internal/loom/... ./internal/service/... ./internal/handler/... -race` and `cd web && npx vitest run src/i18n/i18n.test.ts`. Expected: PASS.

- [ ] **Step 9: Commit** the files above: `[ADEVT-748] API: relay the companion's page (agent-session/mockup)`.

---

### Task 2: The frame's pure module

**Files:**
- Create: `web/src/utils/agentMockup.ts`, `web/src/utils/agentMockup.test.ts`
- Modify: `web/src/api/loomTypes.ts`, `web/src/hooks/useMediaQuery.ts`

**Interfaces:**
- Produces, from `web/src/api/loomTypes.ts`: `interface Mockup { screen: string; changed: string; fresh: boolean }` and `Session.mockup?: Mockup | null`.
- Produces, from `web/src/hooks/useMediaQuery.ts`: `export const XL_MEDIA_QUERY = '(min-width: 80rem)'` (Tailwind's `xl`).
- Produces, from `web/src/utils/agentMockup.ts`:
  - `MOCKUP_CSP: string`
  - `mockupSrcdoc(html: string): string`
  - `mockupFrameProps(html: string): { sandbox: 'allow-scripts'; srcDoc: string; referrerPolicy: 'no-referrer' }`
  - `agentMockupQueryKey(projectKey: string, itemNumber: number, changed: string, namespace?: string): unknown[]`
  - `mockupOf(view: AgentSessionView | null | undefined): Mockup | null`
  - `type MockupForm = 'none' | 'beside' | 'widened' | 'button'`
  - `mockupForm(hasMockup: boolean, xl: boolean, widened: boolean): MockupForm`
  - `nextWidenedFor(widenedFor: string | null, itemKey: string | null, hasMockup: boolean): string | null`

- [ ] **Step 1: Write the failing tests** in `agentMockup.test.ts` (build views with the helpers `web/src/utils/agentSession.test.ts` uses for an `AgentSessionView`):

```ts
const CSP = "default-src 'none'; script-src 'unsafe-inline' https:; style-src 'unsafe-inline' https:; img-src data: https:; font-src data: https:; connect-src 'none'; form-action 'none'; base-uri 'none'"
const PAGE = '<!DOCTYPE html><html><head><title>x</title></head><body>"a" & </iframe><script>1</script></body></html>'

it('pins the policy', () => expect(MOCKUP_CSP).toBe(CSP))
it('prepends the policy tag and leaves the page byte for byte', () => {
  const doc = mockupSrcdoc(PAGE)
  expect(doc.startsWith(`<meta http-equiv="Content-Security-Policy" content="${CSP}">`)).toBe(true)
  expect(doc.endsWith(PAGE)).toBe(true)
  expect(doc.length).toBe(`<meta http-equiv="Content-Security-Policy" content="${CSP}">`.length + PAGE.length)
})
it('grants the frame scripts and nothing else', () => {
  expect(mockupFrameProps(PAGE)).toEqual({ sandbox: 'allow-scripts', srcDoc: mockupSrcdoc(PAGE), referrerPolicy: 'no-referrer' })
})
it('keys the page outside the session key and apart for every item, namespace and screen', () => {
  const key = agentMockupQueryKey('ADEVT', 748, 't1')
  expect(key).toEqual(['projects', 'ADEVT', 'items', 748, 'agent-mockup', 't1'])
  expect(agentMockupQueryKey('ADEVT', 748, 't1', 'acme')).toEqual(['namespaces', 'acme', ...key])
  const session = agentSessionQueryKey('ADEVT', 748)
  expect(key.slice(0, session.length)).not.toEqual(session)
  expect(agentMockupQueryKey('ADEVT', 749, 't1')).not.toEqual(key)
  expect(agentMockupQueryKey('ADEVT', 748, 't2')).not.toEqual(key)
})
```

  `mockupOf` cases: `null` and `undefined` views → `null`; a live view whose `loom.mockup` is `{screen: 'layout.html', changed: 't1', fresh: true}` → that object; `loom: null` → `null`; `loom.mockup` `undefined` → `null`; `null` → `null`; `screen: ''` → `null`; the same mockup on a view whose session has `ended_at` set → `null`.

  `mockupForm` table: `(false, true, false)` → `'none'`; `(false, true, true)` → `'none'`; `(true, true, false)` → `'beside'`; `(true, true, true)` → `'widened'`; `(true, false, false)` → `'button'`; `(true, false, true)` → `'widened'`.

  `nextWidenedFor` table: `('d/ADEVT-748', 'd/ADEVT-748', true)` → `'d/ADEVT-748'`; `('d/ADEVT-748', 'd/ADEVT-749', true)` → `null` (the agent changed); `('d/ADEVT-748', 'd/ADEVT-748', false)` → `null` (the mockup went); `('d/ADEVT-748', null, true)` → `null`; `(null, 'd/ADEVT-748', true)` → `null`.

- [ ] **Step 2: Run.** `cd web && npx vitest run src/utils/agentMockup.test.ts`. Expected: FAIL, module not found.

- [ ] **Step 3: Implement** the module and the two type/const additions. `mockupOf` uses `isLive` from `@/utils/agentSession`. `mockupForm`: no mockup is `'none'`, then widened is `'widened'`, then `xl` is `'beside'`, else `'button'`. The module's doc comment says session-written HTML is drawn only through `mockupFrameProps` and points at `docs/claude/session-written-html.md`.

- [ ] **Step 4: Run.** The same command, then `cd web && npm run typecheck`. Expected: PASS.

- [ ] **Step 5: Commit:** `[ADEVT-748] Web: the mockup frame's policy, props, key and layout rules`.

---

### Task 3: The mockup beside the chat

**Files:**
- Modify: `web/src/api/agentSessions.ts`, `web/src/hooks/useAgentSession.ts`
- Create: `web/src/components/agent/AgentMockup.tsx`
- Modify: `web/src/pages/AgentWorkspacePage.tsx`, `web/src/i18n/*.json`
- Modify: `test/e2e/stubs/loom/server.mjs`, `test/e2e/lib/loom.ts`
- Create: `test/e2e/tests/workitems/agents-workspace-mockup.spec.ts`

**Interfaces:**
- Consumes: Task 1's route; Task 2's `Mockup`, `mockupOf`, `mockupForm`, `mockupFrameProps`, `agentMockupQueryKey`, `XL_MEDIA_QUERY`.
- Produces:
  - `interface MockupPage { screen: string; changed: string; html: string }` and `getAgentMockup(projectKey: string, itemNumber: number, namespace?: string): Promise<MockupPage>` (`${sessionPath(…)}/mockup`, as `getAgentTurns`).
  - `useAgentMockup(projectKey: string, itemNumber: number, opts: { changed: string; namespace?: string })`: `useQuery` on `agentMockupQueryKey`, with `staleTime: Infinity`, `retry: false`, `refetchInterval: false`, `refetchOnWindowFocus: false`, `refetchOnReconnect: false`. It has no `enabled` flag: it runs while its component is mounted, and the component mounts only while a frame shows.
  - `AgentMockup` with props `{ item: DockItem; mockup: Mockup; className?: string }` (Task 4 adds two props). A `<section aria-label={t('agentMockup.label')}>` holding the strip and the frame.
  - Stub hooks (no auth, as `/__stub/sessions`): `PUT /__stub/sessions/{id}/mockup` with `{screen: string, html: string, refuse?: string}` sets the session's mockup with `changed: now()`; `DELETE` clears it. `view(s).mockup` is `{screen, changed, fresh: true}` or `null`. `GET /api/v1/sessions/{id}/mockup/page` answers 200 `{screen, changed, html}`, or 409 `{error}` with `refuse` when set, else with `no brainstorm companion is running in this session's worktree` when there is none.
  - In `test/e2e/lib/loom.ts`: `loomSessionId(request, testUser, projectKey, itemNumber): Promise<number>` (reads `data.session.loom_session_id` from the item's agent session), `setStubMockup(request, id, mockup: { screen: string; html: string; refuse?: string }): Promise<void>` and `clearStubMockup(request, id): Promise<void>`.

- [ ] **Step 1: Extend the stub and the helpers** as the Interfaces block says.

- [ ] **Step 2: Write the failing spec**, modelled on `test/e2e/tests/workitems/agents-workspace.spec.ts` (`setUpAgentItem`, `startAgentAndWait`, a `testUser` page). Every test sets `page.setViewportSize({ width: 1440, height: 900 })` and its own `test.setTimeout(60_000)`: the column follows the 5 s session poll. Locators: `page.getByRole('region', { name: 'Mockup', exact: true })` for the column and `column.frameLocator('iframe')` for the page. The stub's pages:

```ts
const PROBE = `<p id="probe"></p><script>(async () => {
  const out = []
  try { localStorage.getItem('x'); out.push('storage=READABLE') } catch { out.push('storage=blocked') }
  try { void parent.document.title; out.push('parent=READABLE') } catch { out.push('parent=blocked') }
  try { await fetch(PROBE_URL, { mode: 'no-cors' }); out.push('fetch=ALLOWED') } catch { out.push('fetch=blocked') }
  document.getElementById('probe').textContent = out.join(' ')
})()</script>`
const fullPage = (heading: string) => `<!DOCTYPE html><html><head><title>t</title></head><body><h2>${heading}</h2><p>"quoted" &amp; </p><!-- </iframe> -->${PROBE}</body></html>`
const fragment = (heading: string) => `<h2>${heading}</h2>${PROBE}`
```

  (`PROBE_URL` is replaced with `${BASE_URL}/api/v1/user/agent-sessions?probe=1`; `no-cors` makes the fetch resolve unless the policy blocks it, so a rejection proves the policy and not CORS.)

  1. `with no companion, the workspace has no mockup`: arm `waitForResponse` on the item's `GET …/agent-session` before the `goto`, then the column and the header's "Mockup" button have count 0.
  2. `a companion's screen shows beside the chat`: `setStubMockup(…, { screen: 'layout.html', html: fullPage('Which layout works better?') })`; the column becomes visible with the text `layout.html`; the frame shows the heading and `"quoted" &`; the pane's reply box and the first turn's text are still visible.
  3. `the page is sandboxed and bound by the policy`: the iframe's `sandbox` attribute is exactly `allow-scripts`; `#probe` reads `storage=blocked parent=blocked fetch=blocked`; a `page.on('request')` collector registered before the `goto` saw no URL containing `probe=1`. Then `setStubMockup` with `fragment('A fragment')` and the same three probe results. Watch this test fail once with the policy tag removed from `mockupSrcdoc` (`fetch=ALLOWED`), then restore it.
  4. `a new screen replaces the old one, and reload reads again`: a second `setStubMockup` (`screen: 'layout-v2.html'`, a new heading) shows the new name and heading with no navigation (`page.url()` unchanged, a marker set on `window` survives); then clicking `column.getByRole('button', { name: 'Reload the mockup', exact: true })` sends one `GET …/agent-session/mockup` (`waitForRequest`).
  8. `a refused read says why`: `setStubMockup(…, { screen: 'layout.html', html: '', refuse: 'the companion answered something that is not its page' })`; the column shows that reason and the reload button, and has no iframe.
  9. `a reply reads no new page`: with the mockup showing, register a request collector for `…/agent-session/mockup`, send a reply through the reply box, wait for the reply's turn to show, wait a bounded 2 s, and expect the collector empty.

- [ ] **Step 3: Run the spec and watch it fail** in the Docker stack, by `docs/claude/e2e-one-spec-docker.md` (`--project=chromium --no-deps tests/workitems/agents-workspace-mockup.spec.ts`). Expected: test 1 passes; the rest FAIL on the missing column.

- [ ] **Step 4: Implement the web side.**
  - `getAgentMockup` and `useAgentMockup`.
  - `AgentMockup`: resolves `ns` with `paneNamespace(item.namespace, activeNamespace?.slug)`, calls `useAgentMockup(item.projectKey, item.itemNumber, { changed: mockup.changed, namespace: ns })`. The strip: `t('agentMockup.label')`, `mockup.screen`, `formatRelativeTime(mockup.changed)` (`web/src/utils/duration.ts`), and a reload icon button (lucide `RotateCw`, `aria-label={t('agentMockup.reload')}`, wrapped in `Tooltip`) calling `refetch()`. Below it, filling the rest of the height (`min-h-0 flex-1`): a `Spinner` while loading or refetching with no data; on error `getLocalizedError(error, t, 'agentMockup.loadFailed')` in `ERROR_TEXT`; else `<iframe {...mockupFrameProps(data.html)} key={mockup.changed} title={t('agentMockup.frameTitle', { screen: mockup.screen })} className="h-full w-full border-0 bg-white" />`.
  - `AgentWorkspacePage`: read the shown agent's view with `useAgentSession(shown?.projectKey ?? '', shown?.itemNumber ?? 0, { enabled: available && chatColumn, tabOpen: true, namespace: ns })` (the hook is off for an empty key), where `ns` is `paneNamespace(shown.namespace, activeNamespace?.slug)` as in the pane, so the two share one query and one request. `const mockup = mockupOf(view)`, `const xl = useMediaQuery(XL_MEDIA_QUERY)`, `const form = mockupForm(mockup !== null, xl, false)`. When `form === 'beside'`, render `<AgentMockup item={shown} mockup={mockup} className="flex min-w-0 flex-1 flex-col border-l pl-4 …" />` as a third child of the page's flex row, after the chat column (both are `flex-1`, so they share the width equally).
  - Strings in every locale file: `agentMockup.label` "Mockup", `agentMockup.frameTitle` "Mockup: {{screen}}", `agentMockup.reload` "Reload the mockup", `agentMockup.loadFailed` "Couldn't load the mockup."

- [ ] **Step 5: Run.** `cd web && npm run lint && npm run typecheck && npx vitest run`, then rebuild `web` and `playwright` in the stack, restart `loom-stub`, and run the spec. Expected: tests 1 to 4, 8 and 9 PASS. Also run `tests/workitems/agents-workspace.spec.ts`: PASS, unchanged.

- [ ] **Step 6: Commit:** `[ADEVT-748] Agents workspace: the companion's screen beside the chat`.

---

### Task 4: Widening, and the button below `xl`

**Files:**
- Modify: `web/src/components/agent/AgentMockup.tsx`, `web/src/components/agent/AgentConversation.tsx`, `web/src/components/agent/AgentSessionPane.tsx`, `web/src/components/agent/AgentItemHeader.tsx`, `web/src/pages/AgentWorkspacePage.tsx`, `web/src/i18n/*.json`
- Modify: `test/e2e/tests/workitems/agents-workspace-mockup.spec.ts`

**Interfaces:**
- Consumes: Task 2's `mockupForm`, `nextWidenedFor`; Task 3's `AgentMockup`.
- Produces:
  - `AgentMockup` gains `widened: boolean` and `onToggleWidened: () => void`: the strip shows a button after reload, an icon button (lucide `Maximize2`, `aria-label={t('agentMockup.widen')}`, in `Tooltip`) when not widened, and a text button `t('agentMockup.showChat')` when widened.
  - `AgentConversation` and `AgentSessionPane` each gain `cover?: ReactNode`. With a cover, the conversation's turn-list `div` gets `hidden` (it stays mounted) and the cover renders in its place, above the `fieldset` with the asks and the reply box. The pane passes its `cover` to `AgentConversation` only; with no live conversation the cover doesn't show.
  - `AgentItemHeader` gains `mockupButton?: { fresh: boolean; onClick: () => void }`: a button labelled `t('agentMockup.label')` left of "Open item", with a small accent dot (`aria-hidden`) while `fresh`.

- [ ] **Step 1: Add the failing tests** to the spec:
  5. `widening gives the mockup the conversation's place`: at 1440px with a mockup, type `half a thought` in the reply box, click "Widen the mockup". The Mockup region is still visible, the first turn's text is hidden (`toBeHidden`, it is still attached), the reply box is visible and still holds `half a thought`, and the frame shows the heading. "Show chat" brings the turn back and the column returns beside the chat.
  6. `below xl a button opens the mockup`: at 1024×768 with a mockup, there is one "Mockup" button in the item header and no mockup region; clicking it shows the region with the frame, hides the turn and keeps the reply box; "Show chat" returns to the chat and the button.
  7. `when the screen goes, the chat comes back`: at 1440px, widen, then `clearStubMockup`; the region goes and the first turn is visible. Then `setStubMockup` again: the region shows beside the chat with the turn still visible (not widened).

- [ ] **Step 2: Run the spec.** Expected: 5, 6 and 7 FAIL (no widen button, no header button).

- [ ] **Step 3: Implement.**
  - The props above.
  - `AgentWorkspacePage`: `const itemKey = shown ? `${shown.namespace}/${shown.projectKey}-${shown.itemNumber}` : null`; state `widenedFor: string | null`; `const kept = nextWidenedFor(widenedFor, itemKey, mockup !== null)`, and an effect that stores `kept` when it differs from `widenedFor` (as the page does for `kept`/`nextKept`). `const form = mockupForm(mockup !== null, xl, kept !== null)`.
  - `'beside'`: Task 3's third column, now with `widened={false}` and `onToggleWidened={() => setWidenedFor(itemKey)}`.
  - `'widened'`: no third column; the pane gets `cover={<AgentMockup item={shown} mockup={mockup} widened onToggleWidened={() => setWidenedFor(null)} className="flex min-h-0 flex-1 flex-col" />}`.
  - `'button'`: `AgentItemHeader` gets `mockupButton={{ fresh: mockup.fresh, onClick: () => setWidenedFor(itemKey) }}`.
  - Strings in every locale file: `agentMockup.widen` "Widen the mockup", `agentMockup.showChat` "Show chat".

- [ ] **Step 4: Run.** `cd web && npm run lint && npm run typecheck && npx vitest run`, rebuild `web` and `playwright`, run the mockup spec, `agents-workspace.spec.ts`, and the dock's spec (`grep -l "getByRole('complementary', { name: 'Agents'" test/e2e/tests -r` names it). Expected: all PASS.

- [ ] **Step 5: Commit:** `[ADEVT-748] Agents workspace: widen the mockup, and a button for it below xl`.

---

### Task 5: Docs, and the whole suite

**Files:**
- Create: `docs/claude/session-written-html.md`
- Modify: `docs/claude/INDEX.md`, `docs/ARCHITECTURE.md` (Loom agent sessions)

- [ ] **Step 1: Write the guide**, in the shape of its neighbours in `docs/claude/` (symptom, cause, rule, traps), covering:
  - HTML a session wrote is drawn only through `mockupFrameProps` (`web/src/utils/agentMockup.ts`); why a blob URL, `allow-same-origin`, another sandbox token or a frame without the policy tag hands the viewer's token (localStorage) to that page; that an `srcdoc` frame inherits the app's own content policy, which the app's HTML doesn't set, so the limits travel in the `<meta>` tag. Enforced by `agentMockup.test.ts` and the spec's sandbox test.
  - A relay of a loom route that an older loom lacks must not go through `relayError`: that loom answers 404, which `relayError` reads as "session gone" and ends the row. Enforced for the mockup by `TestAgentSessionHandler_Mockup_Loom404LeavesTheSessionLive`.
  - The page's query key stays outside `agentSessionQueryKey`'s prefix, which every agent mutation invalidates.
- [ ] **Step 2: List it** in `docs/claude/INDEX.md`, and in `docs/ARCHITECTURE.md` add `/mockup` to the relay's routes with the two facts that differ (a 404 never ends the row; the web draws the HTML sandboxed from a string) and the workspace's third column.
- [ ] **Step 3: Run** `make lint-docs`. Expected: PASS.
- [ ] **Step 4: Run** `make test`, then `make test-e2e`. Expected: PASS.
- [ ] **Step 5: Commit:** `[ADEVT-748] Docs: session-written HTML and the mockup relay`.
- [ ] **Step 6 (waits on the loom item):** once loom serves `GET /api/v1/sessions/{id}/mockup/page` on its integration listener, match the path and body if loom's differ, then check by hand: a real brainstorm with the companion running shows its screen on the workspace, in Chromium and Firefox.
