# Agents workspace Changes view Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Relay loom's session diff through Weaver's API and show it on the Agents workspace in a side panel with Changes and Mockup tabs.

**Architecture:** A new relay, `GET …/agent-session/diff`, passes loom's `Patch` JSON through unchanged. Like `/mockup`, it never ends the row on a loom 404. On the web:
- two pure modules hold the diff helpers (`agentChanges.ts`) and the panel's state rules (`agentPanel.ts`);
- a hook (`useWorkspacePanel`) applies those rules to the session view the page already polls;
- the mockup column becomes `AgentSidePanel`, whose Changes tab (`AgentChanges`) draws loom's hunks as text.

**Tech Stack:** Go (chi, `httptest`), React 19 + TanStack Query 5.90 + i18next, Vitest (no DOM), Playwright against the loom stub (`test/e2e/stubs/loom/server.mjs`).

**Spec:** `docs/superpowers/specs/2026-12-12-agents-workspace-changes-design.md` (approved). Read it with this plan: it carries the why and the anti-goals.

## Global Constraints

- Edit only under `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-685-weaver-changes-vie_18f070f08e608e98`.
- Commit messages start with `[ADEVT-685]`. Never add a `Co-Authored-By` trailer (root `CLAUDE.md`). Stage by path, never `git add -A` or `git add .`.
- **Toolchain.** mise is not installed; run Go, npm and make through `nix develop -c`.
- **Heavy commands go through loom's queue, in the foreground:** `loom job run -d "<what>" --mem <N> -- <cmd>`.

  | Command | Flags |
  |---|---|
  | Go package tests, one Vitest file | `--mem 3` |
  | `make test-web` | `--mem 4` |
  | `make test` | `--mem 4`, with `GOFLAGS=-p=2` |
  | targeted E2E stack | `--mem 4` |
  | `make test-e2e` | `--lock weaver-e2e --mem 4` |
- If `web/node_modules` is missing, run `loom job run -d "npm ci" --mem 3 --io -- nix develop -c sh -c 'cd web && npm ci'` once before any Vitest run. Never run it while a Docker build is copying `web/`.
- **Error keys:** `agent_diff_unavailable` (`model.ErrNotFound`, "loom can't serve this session's diff") and `agent_diff_unreadable` (`model.ErrUnavailable`, "loom's diff is too large to read"), each also as `errors.<key>` in every locale file.
- **The diff query** is rooted at `['agent-diff', projectKey, itemNumber]` through `namespacedKey`, never under `projects` or `agentSessionQueryKey`. Its options:
  - `staleTime: Infinity`, `retry: false`, `refetchInterval: false`;
  - `refetchOnWindowFocus: false`, `refetchOnReconnect: false`;
  - `refetchOnMount: 'always'`.
- Every request and query key of the panel takes the item's namespace through `paneNamespace` (`web/src/utils/agentDock.ts`).
- Every diff line, path and hunk header reaches the DOM as a React text child: never as raw HTML (no inner-HTML prop) and never through Markdown.
- **Strings:**
  - every UI string goes in `web/src/i18n/en.json`, and translated in every other locale file in `web/src/i18n/`;
  - plurals use `_one`/`_other` only, as `memories.diff.unchanged` does;
  - no native `title`: icon buttons use `Tooltip` (`@/components/ui/Tooltip`) and an `aria-label`, as `AgentMockup.tsx` does.
- The mockup frame is drawn only through `mockupFrameProps` and is never mounted inside a hidden container.
- Nothing logs the diff. No new interval poll. No new `CLAUDE.md` rule lines.
- **Pinned accessible names (E2E depends on them):**

  | Element | Name |
  |---|---|
  | the region | "Agent panel" |
  | the Mockup tab | "Mockup", or "Mockup new" while the dot shows |
  | the Changes tab | "Changes" then the counts, e.g. "Changes +42 −7"; just "Changes" at zero |
  | the panel's buttons | "Reload the mockup", "Reload the changes", "Widen the panel", "Hide the panel", "Show chat" |
  | the header's buttons | "Mockup" (or "Mockup new"), and "Changes …" |

  Counts render `+N` and `−N` (U+2212), each only while above 0.
- The disk under `/tb` runs nearly full: tear down a targeted E2E stack with `down -v --rmi local --remove-orphans` when done.

## Review Focus

1. **Loom sends `null` for empty slices** (`files`, `hunks`, `lines`, `cut`).
   - Expected: "No changes" or "No text changes", never a throw.
   - Owner: Task 2's `patchTotals`, `fileNote` and `initialOpenFiles` cases, and Task 4's rendering.
2. **A newer loom sends a status letter or `omitted` value this build doesn't know** (`T`, `size`).
   - Expected: the letter is drawn as sent, muted, with no status word, and the note reads "Not shown (size)."
   - Owner: Task 2 (`statusKey('T')` is null; `fileNote` gives `other`).
3. **A 2,000-byte line or a deep path.**
   - Expected: the line scrolls inside the file's box, the page never scrolls sideways, and a cut line ends in "…".
   - Owner: Task 6, test 3.
4. **An older loom whose session object has no `diff`.**
   - Expected: the counts read as 0, the tab and button say "Changes", and the panel doesn't open by itself.
   - Owner: Task 2 (`diffSignal`) and Task 3 (`panelFacts`).
5. **Diff text that looks like HTML** (`+<b>bold</b>`).
   - Expected: it shows literally and creates no element.
   - Owner: Task 6, test 2.

---

### Task 1: The relay

**Files:**
- Modify: `api/internal/loom/client.go` (errors block at :33, beside `Mockup` at :286-298)
- Test: `api/internal/loom/client_test.go` (beside `TestMockup` at :241)
- Modify: `api/internal/service/agent_session.go` (`LoomClient` at :98, error constructors beside `errAgentMockupUnavailable` at :353, method beside `Mockup` at :1087)
- Modify: `api/internal/service/agent_session_test.go:560` (`asFakeLoom` gains `Diff`)
- Modify: `api/internal/handler/agent_session.go` (beside `Mockup` at :414)
- Modify: `api/cmd/server/main.go:1125` (`r.Get("/diff", agentSessions.Diff)` after `/mockup`)
- Test: `api/internal/handler/agent_session_test.go` (`ashLoom` at :293; `serve` at :467; new tests after the mockup tests at :1775)
- Modify: every `web/src/i18n/*.json` (two error keys beside `errors.agent_mockup_unavailable`)
- Modify: `docs/ARCHITECTURE.md:643` (relay list)

**Interfaces:**
- Produces:
  - `loom.ErrInvalidBody` (error);
  - `func (c *loom.Client) Diff(ctx context.Context, id int64) (json.RawMessage, error)`;
  - `LoomClient.Diff`, same signature;
  - `func (s *AgentSessionService) Diff(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (json.RawMessage, error)`;
  - `func (h *AgentSessionHandler) Diff(w http.ResponseWriter, r *http.Request)`;
  - the route `GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session/diff`, answering `{"data": <loom's Patch>}`.

- [ ] **Step 1: Write the failing client test**

```go
func TestDiff(t *testing.T) {
	s, c := newStub(t)
	patch := `{"base":"6aebaa2","files":[{"path":"a.go","old_path":"","status":"M","binary":false,"added":1,"removed":0,"hunks":[{"header":"@@ -1 +1,2 @@","lines":[" a","+b"],"cut":null}],"omitted":""}]}`
	s.on("GET", "/api/v1/sessions/7/diff", 200, patch)
	raw, err := c.Diff(context.Background(), 7)
	if err != nil || string(raw) != patch {
		t.Fatalf("diff: %q, %v", raw, err)
	}
	s.on("GET", "/api/v1/sessions/8/diff", 409, `{"error":"the worktree is gone"}`)
	var rej *RejectedError
	if _, err := c.Diff(context.Background(), 8); !errors.As(err, &rej) || rej.Status != 409 || rej.Message != "the worktree is gone" {
		t.Fatalf("409: %v", err)
	}
	s.on("GET", "/api/v1/sessions/9/diff", 404, `{"error":"not found"}`)
	if _, err := c.Diff(context.Background(), 9); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404: %v", err)
	}
	s.on("GET", "/api/v1/sessions/10/diff", 504, ``)
	if _, err := c.Diff(context.Background(), 10); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("504: %v", err)
	}
	// A body cut short (maxBody) is never relayed.
	s.on("GET", "/api/v1/sessions/11/diff", 200, `{"base":"6aebaa2","files":[{"path":"a.go"`)
	if raw, err := c.Diff(context.Background(), 11); !errors.Is(err, ErrInvalidBody) || raw != nil {
		t.Fatalf("cut body: %q, %v", raw, err)
	}
}
```

- [ ] **Step 2: Write the failing handler tests**, modelled on the three mockup tests.
  - **Fake and router:** `ashLoom` gains `diffRaw string; diffErr error` and a `Diff` that returns them; `serve` registers `r.Get("/diff", e.h.Diff)`.
  - **`TestAgentSessionHandler_Diff`:**
    - before `startAgent`, a viewer gets `agent_session_not_found` (404);
    - after it, with `e.loom.diffRaw = ashPatch` (a `const ashPatch` holding the same JSON as `TestDiff`'s `patch`), a viewer gets 200, and `srData` decodes `{base, files}` with `base == "6aebaa2"` and `files[0].path == "a.go"`;
    - a stranger (`e.user("")`) gets the same status `/turns` gives them, never 200.
  - **`TestAgentSessionHandler_Diff_LoomErrors`:** the mockup table's rows with `diffErr` in place of `mockupErr`, plus `{"unreadable", fmt.Errorf("%w: GET /sessions/1/diff", loom.ErrInvalidBody), http.StatusServiceUnavailable, "agent_diff_unreadable"}`. The rejected row's message is `"the worktree is gone"`, and it must be in the body.
  - **`TestAgentSessionHandler_Diff_Loom404LeavesTheSessionLive`:** with `diffErr = loom.ErrNotFound`:
    - the answer is 404 `agent_diff_unavailable`;
    - `e.onlyRow(t).EndedAt == nil`;
    - `GET ashBase+"/"` still answers 200 with `session.ended_at == nil`.

- [ ] **Step 3: Run them to verify they fail**

Run: `loom job run -d "relay tests (red)" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/loom/... ./internal/handler/... -run "TestDiff|TestAgentSessionHandler_Diff" -race'`
Expected: a compile failure. `c.Diff`, `ErrInvalidBody` and `e.h.Diff` are undefined.

- [ ] **Step 4: Implement the client.**
  - Add `ErrInvalidBody = errors.New("loom's answer could not be read")` to the errors block. Its comment: a 2xx body that isn't valid JSON, such as one cut at `maxBody`.
  - Add `diffPath = "/diff"` beside `mockupPagePath`.
  - `Diff` calls `c.do(ctx, c.http, http.MethodGet, sessionPath(id, diffPath), nil, nil)`. When `!json.Valid(data)`, it returns `fmt.Errorf("%w: GET %s", ErrInvalidBody, sessionPath(id, diffPath))`.

- [ ] **Step 5: Implement the service.**
  - Add `Diff` to `LoomClient`, and a one-line `Diff` to `asFakeLoom` that returns `nil, nil`.
  - Add `errAgentDiffUnavailable()` and `errAgentDiffUnreadable()`, with the keys and sentinels from Global Constraints.
  - `AgentSessionService.Diff` follows `Mockup`'s shape:
    - it gets the row with `s.active(ctx, info, projectKey, itemNumber, agentReadRoles)`, then calls `s.loom.Diff`;
    - `loom.ErrNotFound` maps to `errAgentDiffUnavailable()`, `loom.ErrInvalidBody` to `errAgentDiffUnreadable()`, and anything else goes through `loomError(err)`;
    - it never calls `relayError`, and its doc comment says why, as `Mockup`'s does.

- [ ] **Step 6: Implement the handler and route.**
  - `AgentSessionHandler.Diff` follows `Mockup`'s shape, with the log message `"failed to read agent session diff"` and `writeData(w, http.StatusOK, raw)`.
  - Register `r.Get("/diff", agentSessions.Diff)` after `/mockup` in `api/cmd/server/main.go`.

- [ ] **Step 7: Add the error strings.** In `en.json`:
  - `"errors.agent_diff_unavailable": "Loom can't serve this session's changes."`
  - `"errors.agent_diff_unreadable": "This session's changes are too large for Weaver to read."`

  Add a translation of each to every other locale file, in the same place.

- [ ] **Step 8: Run the tests to verify they pass**

Run: `loom job run -d "relay tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/loom/... ./internal/service/... ./internal/handler/... -race -cover'`
Expected: PASS. Coverage of `internal/loom` and `internal/handler` is no lower than before.

Run: `loom job run -d "i18n suite" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/i18n/i18n.test.ts'`
Expected: PASS.

- [ ] **Step 9: Document the relay.** In `docs/ARCHITECTURE.md`, add a bullet after the `/mockup` one for `…/agent-session/diff` (`AgentSessionHandler.Diff`):
  - it relays loom's `GET /sessions/{id}/diff` (`{base, files}`) unchanged;
  - a loom 404 becomes `agent_diff_unavailable` and never ends the row;
  - a body that isn't valid JSON (cut at the client's 8 MiB cap) becomes `agent_diff_unreadable`.

- [ ] **Step 10: Commit**

```bash
git add api/internal/loom/client.go api/internal/loom/client_test.go api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go api/cmd/server/main.go web/src/i18n/*.json docs/ARCHITECTURE.md
git commit -m "[ADEVT-685] API: relay a session's diff from loom"
```

---

### Task 2: Diff helpers

**Files:**
- Modify: `web/src/api/loomTypes.ts`
- Create: `web/src/utils/agentChanges.ts` (client-free: type imports only from `@/api/*`)
- Test: `web/src/utils/agentChanges.test.ts`

**Interfaces:**
- Produces, in `loomTypes.ts`:
  - `Session.diff?: { added: number; removed: number }`
  - `export interface Hunk { header: string; lines: string[] | null; cut: number[] | null }`
  - `export interface PatchFile { path: string; old_path: string; status: string; binary: boolean; added: number; removed: number; hunks: Hunk[] | null; omitted: string }`
  - `export interface Patch { base: string; files: PatchFile[] | null }`
- Produces, in `agentChanges.ts`:
  - `agentDiffQueryKey(projectKey: string, itemNumber: number, namespace?: string): unknown[]`
  - `splitPath(path: string): { name: string; dir: string }`
  - `fileSubline(file: PatchFile): { kind: 'from'; path: string } | { kind: 'dir'; dir: string }`
  - `type FileNote = { kind: 'lines'; lines: number } | { kind: 'budget' } | { kind: 'other'; reason: string } | { kind: 'binary' } | { kind: 'empty' }`
  - `fileNote(file: PatchFile): FileNote | null`
  - `patchTotals(files: PatchFile[] | null): { files: number; added: number; removed: number }`
  - `type LineKind = 'add' | 'del' | 'meta' | 'context'`
  - `lineKind(line: string): LineKind`
  - `hunkHeaderParts(header: string): { range: string; rest: string } | null`
  - `statusKey(status: string): string | null`
  - `shortBase(base: string): string`
  - `initialOpenFiles(patch: Patch): Set<string>`
  - `interface DiffSignal { status: string; added: number; removed: number }`
  - `diffSignal(loom: Session): DiffSignal`
  - `diffReadDue(prev: DiffSignal | null, next: DiffSignal): boolean`

- [ ] **Step 1: Write the failing tests** in `agentChanges.test.ts`, with this builder:

```ts
const file = (over: Partial<PatchFile> = {}): PatchFile => ({
  path: 'api/internal/x.go', old_path: '', status: 'M', binary: false, added: 2, removed: 1,
  hunks: [{ header: '@@ -1,2 +1,3 @@ func X', lines: [' a', '+b', '-c'], cut: null }], omitted: '', ...over,
})
```

  The cases, as `expect(...)` assertions with these exact values:

  - **`agentDiffQueryKey('ADEVT', 685)`:**
    - equals `['agent-diff', 'ADEVT', 685]`;
    - `key[0]` isn't `'projects'`, and the key doesn't start with `agentSessionQueryKey('ADEVT', 685)`;
    - with `'acme'`, equals `['namespaces', 'acme', 'agent-diff', 'ADEVT', 685]`.
  - **`splitPath`:**
    - `'api/internal/x.go'` gives `{ name: 'x.go', dir: 'api/internal/' }`;
    - `'Makefile'` gives `{ name: 'Makefile', dir: './' }`.
  - **`fileSubline`:**
    - `R` with `old_path: 'a/old.go'` gives `{ kind: 'from', path: 'a/old.go' }`, and `C` likewise;
    - `R` with `old_path: ''` gives `{ kind: 'dir', dir: 'api/internal/' }`;
    - `M` with a stray `old_path` gives `kind: 'dir'`.
  - **`fileNote`:**
    - `file()` gives `null`;
    - `{ omitted: 'lines', added: 5000, removed: 104, hunks: null }` gives `{ kind: 'lines', lines: 5104 }`;
    - `{ omitted: 'budget', hunks: null }` gives `{ kind: 'budget' }`, and so does `{ omitted: 'budget', binary: true, hunks: null }` (omitted wins);
    - `{ omitted: 'size', hunks: null }` gives `{ kind: 'other', reason: 'size' }`;
    - `{ binary: true, hunks: null, added: 0, removed: 0 }` gives `{ kind: 'binary' }`;
    - `hunks: null` and `hunks: []` give `{ kind: 'empty' }`.
  - **`patchTotals`:**
    - `null` gives `{ files: 0, added: 0, removed: 0 }`;
    - `[file(), file({ added: 5, removed: 0 })]` gives `{ files: 2, added: 7, removed: 1 }`.
  - **`lineKind`:** `'+x'` is `add`, `'-x'` is `del`, `'\\ No newline at end of file'` is `meta`, and `' x'` and `''` are `context`.
  - **`hunkHeaderParts`:**
    - `'@@ -401,6 +401,19 @@ func Turns'` gives `{ range: '@@ -401,6 +401,19 @@', rest: ' func Turns' }`;
    - `'garbage'` gives `null`.
  - **`statusKey`:**
    - `A`, `M`, `D`, `R` and `C` give `'agentChanges.status.added'`, `'agentChanges.status.modified'`, `'agentChanges.status.deleted'`, `'agentChanges.status.renamed'` and `'agentChanges.status.copied'`;
    - `'T'` gives `null`.
  - **`shortBase`:** `'0123456789abcdef'` gives `'0123456'`, and `''` gives `''`.
  - **`initialOpenFiles`:** one file gives `new Set(['api/internal/x.go'])`; two files, or `files: null`, give an empty set.
  - **`diffSignal`:** a `Session` with no `diff` and status `Ready` gives `{ status: 'Ready', added: 0, removed: 0 }`.
  - **`diffReadDue`:**
    - false when `prev` is null (the mount read is the query's own);
    - true when `added` or `removed` changes;
    - true for `Running` to `Ready`, and for `Running` to `Paused`;
    - false for `Ready` to `Running`;
    - false for an identical signal, `Running` or `Ready`.

- [ ] **Step 2: Run them to verify they fail**

Run: `loom job run -d "agentChanges vitest (red)" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentChanges.test.ts'`
Expected: FAIL. The module doesn't exist.

- [ ] **Step 3: Add the types to `loomTypes.ts` and implement `agentChanges.ts`.**
  - `fileNote` checks, in order: `omitted === 'lines'`, `omitted === 'budget'`, any other non-empty `omitted`, `binary`, then no hunks.
  - `diffReadDue` is true when `prev` is non-null and either a count differs, or `prev.status === 'Running'` and `next.status !== 'Running'`.
  - A header comment says the module is client-free and reads loom's `Patch` (loom `docs/specs/web-api.md`).

- [ ] **Step 4: Run them to verify they pass**

Run: `loom job run -d "agentChanges vitest" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentChanges.test.ts'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/api/loomTypes.ts web/src/utils/agentChanges.ts web/src/utils/agentChanges.test.ts
git commit -m "[ADEVT-685] Web: diff helpers for the Changes view"
```

---

### Task 3: The panel's rules

**Files:**
- Create: `web/src/utils/agentPanel.ts` (client-free)
- Test: `web/src/utils/agentPanel.test.ts`

**Interfaces:**
- Consumes: `mockupOf(view)` (`web/src/utils/agentMockup.ts`), `AgentSessionView` (`@/api/agentSessions`), and `Mockup` and `Session` (`@/api/loomTypes`).
- Produces:
  - `type PanelTab = 'mockup' | 'changes'`
  - `interface HeldView { itemKey: string; view: AgentSessionView }`
  - `holdView(prev: HeldView | null, itemKey: string | null, view: AgentSessionView | null | undefined): HeldView | null`
  - `interface PanelFacts { loom: Session | null; mockup: Mockup | null; added: number; removed: number }`
  - `panelFacts(held: HeldView | null): PanelFacts`
  - `mockupAppeared(prev: HeldView | null, next: HeldView | null): boolean`
  - `mockupWent(prev: HeldView | null, next: HeldView | null): boolean`
  - `panelTabs(facts: PanelFacts): PanelTab[]`
  - `interface PanelChoice { open: 'opened' | 'hidden' | null; pick: PanelTab | null }`
  - `const NO_CHOICE: PanelChoice` (`{ open: null, pick: null }`)
  - `selectedTab(tabs: PanelTab[], pick: PanelTab | null): PanelTab | null`
  - `panelOpen(choice: PanelChoice, facts: PanelFacts): boolean`
  - `afterMockupAppeared(choice: PanelChoice): PanelChoice`
  - `type PanelForm = 'none' | 'beside' | 'widened' | 'buttons'`
  - `panelForm(hasPanel: boolean, open: boolean, xl: boolean, widened: boolean): PanelForm`
  - `keepWidened(widenedFor: string | null, itemKey: string | null, hasPanel: boolean): string | null`

- [ ] **Step 1: Write the failing tests.** Copy the `row` and `loom` builders from `agentMockup.test.ts`, and add:

```ts
const v = (o: { mockup?: Mockup | null; diff?: { added: number; removed: number }; ended?: boolean; noLoom?: boolean } = {}): AgentSessionView => ({
  session: row({ ended_at: o.ended ? '2026-12-12T00:00:00Z' : null }),
  loom: o.noLoom || o.ended ? null : loom({ mockup: o.mockup ?? null, diff: o.diff }),
})
const M: Mockup = { screen: 'layout.html', changed: 't1', fresh: true }
```

  The cases:
  - **`holdView`:**
    - a null `itemKey` gives `null`;
    - a view with `loom` gives `{ itemKey: 'd/A-1', view }`;
    - the same view object again returns `prev` itself (`toBe`);
    - for the same item, a view with no `loom` (a blip) or `undefined` (loading) returns `prev` itself;
    - for another item, `undefined` or a no-`loom` view gives `null`;
    - an ended view is held, so `panelFacts` then has `loom: null`.
  - **`panelFacts`:**
    - `null` gives `{ loom: null, mockup: null, added: 0, removed: 0 }`;
    - a held live view with `diff: { added: 3, removed: 1 }` and `M` gives those values;
    - a view with no `diff` gives zeros.
  - **`mockupAppeared`:**
    - true for the same item going from no mockup to `M`;
    - false when `prev` is null (an item's first view);
    - false when `prev` is another item's;
    - false for `M` to `M` with a new `changed`.
  - **`mockupWent`:** true for the same item going from `M` to none; false across items; false for none to none.
  - **`panelTabs`:** no `loom` gives `[]`; a mockup gives `['mockup', 'changes']`; otherwise `['changes']`.
  - **`selectedTab`:**
    - `[]` gives `null`;
    - a pick that is in `tabs` is returned;
    - pick `'mockup'` with tabs `['changes']` gives `'changes'`;
    - no pick gives `'mockup'` when there is a mockup, else `'changes'`.
  - **`panelOpen`:**
    - with `NO_CHOICE`, true with a mockup, with `added > 0` or with `removed > 0`, and false at zero with no mockup;
    - `hidden` with counts gives false;
    - `opened` at zero gives true.
  - **`afterMockupAppeared`:**
    - `{ open: 'hidden', pick: 'changes' }` gives `{ open: null, pick: null }`;
    - `{ open: 'opened', pick: 'changes' }` gives `{ open: 'opened', pick: null }`.
  - **`panelForm`:**
    - `hasPanel` false gives `'none'`;
    - widened gives `'widened'`, at xl and below it;
    - at xl, open gives `'beside'` and closed gives `'buttons'`;
    - below xl, open gives `'buttons'`.
  - **`keepWidened`:** kept for the same item with a panel; `null` for another item, with no panel, or from `null`.

- [ ] **Step 2: Run them to verify they fail**

Run: `loom job run -d "agentPanel vitest (red)" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentPanel.test.ts'`
Expected: FAIL. The module doesn't exist.

- [ ] **Step 3: Implement `agentPanel.ts`.**
  - `panelFacts` reads `held.view`:
    - `loom` is `held.view.loom` when the session isn't ended, else `null`;
    - `mockup` is `mockupOf(held.view)`;
    - the counts come from `loom.diff`, defaulting to 0.
  - `mockupAppeared` and `mockupWent` compare `panelFacts(prev).mockup` with `panelFacts(next).mockup`, only when both `prev` and `next` are non-null and `prev.itemKey === next.itemKey`.
  - Doc comments state the rules in the spec's words. "Appears" uses the spec's definition: "two views of the same item, both carrying `loom`".

- [ ] **Step 4: Run them to verify they pass**

Run: `loom job run -d "agentPanel vitest" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentPanel.test.ts'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/agentPanel.ts web/src/utils/agentPanel.test.ts
git commit -m "[ADEVT-685] Web: the side panel's state rules"
```

---

### Task 4: The Changes tab's body

**Files:**
- Modify: `web/src/api/agentSessions.ts` (beside `getAgentMockup` at :293)
- Modify: `web/src/hooks/useAgentSession.ts` (beside `useAgentMockup` at :245)
- Create: `web/src/components/agent/ChangeCounts.tsx`
- Create: `web/src/components/agent/AgentChanges.tsx`
- Modify: every `web/src/i18n/*.json`

**Interfaces:**
- Consumes: Task 2's helpers and types.
- Produces:
  - `getAgentDiff(projectKey: string, itemNumber: number, namespace?: string): Promise<Patch>`: `GET ${sessionPath(...)}/diff`, returning `res.data.data`;
  - `useAgentDiff(projectKey: string, itemNumber: number, namespace?: string)`: a `useQuery` with the key and options from Global Constraints;
  - `ChangeCounts({ added, removed, className }: { added: number; removed: number; className?: string })`;
  - `AgentChanges({ item, signal }: { item: DockItem; signal: DiffSignal })`.

- [ ] **Step 1: Add the strings** to `en.json`, translated in every other locale file:

```json
"agentChanges.label": "Changes",
"agentChanges.reload": "Reload the changes",
"agentChanges.files_one": "{{count}} file",
"agentChanges.files_other": "{{count}} files",
"agentChanges.since": "since {{base}}",
"agentChanges.from": "from {{path}}",
"agentChanges.binary": "binary",
"agentChanges.status.added": "Added",
"agentChanges.status.modified": "Modified",
"agentChanges.status.deleted": "Deleted",
"agentChanges.status.renamed": "Renamed",
"agentChanges.status.copied": "Copied",
"agentChanges.note.lines": "Too long to show here ({{lines}} changed lines).",
"agentChanges.note.budget": "Not shown: the whole diff is over 1 MiB.",
"agentChanges.note.other": "Not shown ({{reason}}).",
"agentChanges.note.binary": "Binary file.",
"agentChanges.note.empty": "No text changes.",
"agentChanges.none": "No changes.",
"agentChanges.noneSince": "No changes since {{base}}.",
"agentChanges.loadFailed": "Couldn't load the changes.",
"agentChanges.refreshFailed": "Couldn't refresh the changes: {{reason}}"
```

- [ ] **Step 2: Implement `getAgentDiff` and `useAgentDiff`.** The hook's doc comment says two things: it has no `enabled` flag (it reads while its component is mounted), and why its key sits outside `projects`.

- [ ] **Step 3: Implement `ChangeCounts`.**
  - It renders `+{added}` in green while `added > 0`, and `−{removed}` in red while `removed > 0`, with a space between them when both show.
  - It renders nothing at zero.
  - Use the colours of `MemoryDiffView`'s summary.

- [ ] **Step 4: Implement `AgentChanges`.**
  - **Reading the diff:**
    - `useAgentDiff(item.projectKey, item.itemNumber, paneNamespace(item.namespace, activeNamespace?.slug))`;
    - keep the last `signal` in a ref; an effect calls `refetch()` when `diffReadDue(prev, signal)`, then stores `signal`.
  - **Open files:** `useState<Set<string> | null>`, seeded from `initialOpenFiles` the first time data arrives, then kept by path. The panel keys this component by item, so it resets on a switch.
  - **Loading and errors:**
    - no data while fetching: a `Spinner`;
    - no data after an error: `getLocalizedError(error, t, 'agentChanges.loadFailed')` in `ERROR_TEXT`;
    - data and an error: above the diff, `t('agentChanges.refreshFailed', { reason: getLocalizedError(error, t, 'agentChanges.loadFailed') })`.
  - **The summary line:** `t('agentChanges.files', { count })`, `ChangeCounts` of `patchTotals`, and `t('agentChanges.since', { base: shortBase(base) })` when `base` isn't empty.
  - **No files:** `agentChanges.noneSince` with the short base, or `agentChanges.none` with an empty base.
  - **Each file** is a `<button type="button" aria-expanded>` row containing:
    - the status letter, `aria-hidden`, coloured for `A`, `D` and `R`/`C` and muted otherwise;
    - an `sr-only` status word, `t(statusKey(...))`, only when `statusKey` isn't null;
    - the name in mono, with `agentChanges.from` or the folder under it;
    - on the right, `ChangeCounts`, or `agentChanges.binary` for a binary file.
  - **An open file with a `fileNote`** shows `agentChanges.note.<kind>`: `lines` takes `{ lines }` and `other` takes `{ reason }`.
  - **An open file without one** shows one box: `overflow-x-auto`, with a `w-max min-w-full` inner box, mono, and lines that never wrap.
    - Each hunk starts with its header: `hunkHeaderParts`' `range` set apart in indigo, then `rest` muted.
    - Then each line, as a text child, tinted by `lineKind`: `MemoryDiffView`'s add and del colours, and `meta` muted.
    - A line whose index is in `cut` ends with a muted `…`.

- [ ] **Step 5: Run the web gate**

Run: `loom job run -d "test-web" --mem 4 -- nix develop -c make test-web`
Expected: PASS (eslint, Vitest including i18n completeness, `tsc -b`, `vite build`).

- [ ] **Step 6: Commit**

```bash
git add web/src/api/agentSessions.ts web/src/hooks/useAgentSession.ts web/src/components/agent/ChangeCounts.tsx web/src/components/agent/AgentChanges.tsx web/src/i18n/*.json
git commit -m "[ADEVT-685] Web: the Changes tab's file list and hunks"
```

---

### Task 5: The side panel on the Agents workspace

**Files:**
- Create: `web/src/hooks/useWorkspacePanel.ts`
- Create: `web/src/components/agent/AgentSidePanel.tsx`
- Modify: `web/src/components/agent/AgentMockup.tsx` (becomes `AgentMockupBody`, without the strip)
- Modify: `web/src/components/agent/AgentItemHeader.tsx` (`mockupButton` becomes `panelButtons`)
- Modify: `web/src/pages/AgentWorkspacePage.tsx`
- Modify: `web/src/utils/agentMockup.ts` and `web/src/utils/agentMockup.test.ts` (remove `MockupForm`, `mockupForm`, `nextWidenedFor` and their tests; keep `mockupOf` and the frame helpers)
- Modify: every `web/src/i18n/*.json`
- Modify: `test/e2e/tests/workitems/agents-workspace-mockup.spec.ts` (locators only)
- Modify: `docs/ARCHITECTURE.md:646-648`

**Interfaces:**
- Consumes: Task 3's rules, Task 4's `AgentChanges` and `ChangeCounts`, Task 2's `diffSignal` and `agentDiffQueryKey`, and `agentMockupQueryKey`.
- Produces:
  - `useWorkspacePanel(itemKey: string | null, view: AgentSessionView | null | undefined, xl: boolean): WorkspacePanel`, where `WorkspacePanel = { facts: PanelFacts; tabs: PanelTab[]; tab: PanelTab | null; form: PanelForm; selectTab(tab: PanelTab): void; hide(): void; openFrom(tab: PanelTab): void; widen(): void; showChat(): void }`;
  - `AgentSidePanel(props: { item: DockItem; facts: PanelFacts; tabs: PanelTab[]; tab: PanelTab; onSelectTab(tab: PanelTab): void; widened: boolean; onToggleWidened(): void; onHide?: () => void; className?: string })`;
  - `AgentMockupBody({ item, mockup }: { item: DockItem; mockup: Mockup })`;
  - `AgentItemHeader`'s new prop `panelButtons?: { mockup: Mockup | null; added: number; removed: number; onOpen(tab: PanelTab): void }`.

- [ ] **Step 1: Update the mockup spec's locators first**, so it states the new markup. Change no assertion.
  - `columnOf` becomes `page.getByRole('region', { name: 'Agent panel', exact: true })`.
  - `'Widen the mockup'` becomes `'Widen the panel'` everywhere it appears.

- [ ] **Step 2: Add the strings.**
  - Add to `en.json`: `"agentPanel.label": "Agent panel"`, `"agentPanel.widen": "Widen the panel"`, `"agentPanel.hide": "Hide the panel"`. Add translations to every other locale file.
  - Remove `agentMockup.widen` from every locale file.

- [ ] **Step 3: Implement `useWorkspacePanel`.**
  - **State:** `held: HeldView | null`, `choices: Record<string, PanelChoice>` and `widenedFor: string | null`.
  - **Order of operations.** This ordering is the part the rules don't fix:

```ts
const next = holdView(held, itemKey, view)
const facts = panelFacts(next)
const tabs = panelTabs(facts)
const choice = (itemKey && choices[itemKey]) || NO_CHOICE
useEffect(() => {
  if (next === held) return
  if (itemKey && mockupAppeared(held, next)) setChoices((c) => ({ ...c, [itemKey]: afterMockupAppeared(c[itemKey] ?? NO_CHOICE) }))
  if (mockupWent(held, next) && selectedTab(panelTabs(panelFacts(held)), choice.pick) === 'mockup') setWidenedFor(null)
  setHeld(next)
}, [next, held, itemKey, choice.pick])
const kept = keepWidened(widenedFor, itemKey, tabs.length > 0) // synced back into state in an effect, as the page does today
```

  - **It returns** `tab = selectedTab(tabs, choice.pick)` and `form = panelForm(tabs.length > 0, panelOpen(choice, facts), xl, kept !== null)`.
  - **Actions:**
    - `selectTab` sets the item's `pick`;
    - `hide` sets `open: 'hidden'`;
    - `openFrom(tab)` sets `{ open: 'opened', pick: tab }`, and below xl also sets `widenedFor = itemKey`;
    - `widen` sets `widenedFor = itemKey`;
    - `showChat` sets `widenedFor` to `null`.

- [ ] **Step 4: Split `AgentMockup` into `AgentMockupBody`.**
  - It keeps the screen name and relative age line, the spinner, the error and the frame. Its query is unchanged.
  - The strip, the reload button and the widen button move to `AgentSidePanel`.

- [ ] **Step 5: Implement `AgentSidePanel`.**
  - **The region:** `<section aria-label={t('agentPanel.label')}>`.
  - **The tabs:** a `role="tablist"`, named by `agentPanel.label`, of `role="tab"` buttons with `aria-selected`, `aria-controls` and roving `tabIndex`. ArrowLeft and ArrowRight move and select.
    - The Mockup tab reads `agentMockup.label`. While another tab is selected and `facts.mockup.fresh`, it shows the header's dot and an `sr-only` `agentMockup.fresh`.
    - The Changes tab reads `agentChanges.label`, then `ChangeCounts` of `facts.added` and `facts.removed`.
  - **The strip's buttons, after the tabs:**
    - Reload, named by `agentMockup.reload` or `agentChanges.reload` for the selected tab. It calls `queryClient.refetchQueries({ queryKey, exact: true })`, with `agentMockupQueryKey(projectKey, itemNumber, mockup.screen, mockup.changed, ns)` or `agentDiffQueryKey(projectKey, itemNumber, ns)`, `ns` from `paneNamespace`.
    - Widen (`agentPanel.widen`), or "Show chat" (`agentMockup.showChat`) while widened.
    - Hide (`agentPanel.hide`), only when `onHide` is given.
  - **The tab panel:** `role="tabpanel"`, `aria-labelledby` the tab, `min-h-0 flex-1`. Only the selected tab's body is mounted:
    - Mockup: `<AgentMockupBody item mockup={facts.mockup} />`;
    - Changes: `<AgentChanges item signal={diffSignal(facts.loom)} />`, inside `overflow-y-auto overscroll-contain`.

- [ ] **Step 6: Change `AgentItemHeader`.** Replace `mockupButton` with `panelButtons`. Keep the `ml-auto` placement rule for the first button.
  - While `mockup` is non-null, a "Mockup" button with the fresh dot and `sr-only` "new" as today. It calls `onOpen('mockup')`.
  - A "Changes" button with `ChangeCounts`. It calls `onOpen('changes')`.

- [ ] **Step 7: Wire `AgentWorkspacePage`.** Replace `mockupOf`, `widenedFor`, `nextWidenedFor` and `mockupForm` with `const panel = useWorkspacePanel(itemKey, view, isXl)`.
  - When `panel.form === 'buttons'`, the header gets `panelButtons`.
  - When `panel.form === 'widened' && panel.tab`, the pane's `cover` is an `AgentSidePanel` with `widened` and `onToggleWidened={panel.showChat}`.
  - When `panel.form === 'beside' && panel.tab`, the third column is an `AgentSidePanel` with `widened={false}`, `onToggleWidened={panel.widen}`, `onHide={panel.hide}` and today's column classes.
  - Key both panels by `itemKey`, and update the page's doc comment.

- [ ] **Step 8: Remove the old helpers.** Delete `MockupForm`, `mockupForm` and `nextWidenedFor` from `agentMockup.ts`, and their `describe` blocks from `agentMockup.test.ts`.

- [ ] **Step 9: Document the panel.** In `docs/ARCHITECTURE.md`, the sentence about the workspace's third column (:646-648) now describes `AgentSidePanel`:
  - a side panel with Changes and Mockup tabs, which widens over the turn list;
  - behind header buttons below `xl`;
  - its rules live in `web/src/utils/agentPanel.ts`.

- [ ] **Step 10: Run the web gate**

Run: `loom job run -d "test-web" --mem 4 -- nix develop -c make test-web`
Expected: PASS.

- [ ] **Step 11: Run the mockup spec in a targeted E2E stack.**
  - Follow `docs/claude/e2e-one-spec-docker.md`, with the project name `weaver-e2e-adevt685` and the auth dir `/tmp/e2e-auth-adevt685`.
  - Run it as a script through `loom job run -d "mockup e2e" --mem 4 -- sh -c '…'`.
  - The spec is `tests/workitems/agents-workspace-mockup.spec.ts`.

  Expected: every test passes. Leave the stack up for Task 6, or tear it down with `down -v --rmi local --remove-orphans`.

- [ ] **Step 12: Commit**

```bash
git add web/src/hooks/useWorkspacePanel.ts web/src/components/agent/AgentSidePanel.tsx web/src/components/agent/AgentMockup.tsx web/src/components/agent/AgentItemHeader.tsx web/src/pages/AgentWorkspacePage.tsx web/src/utils/agentMockup.ts web/src/utils/agentMockup.test.ts web/src/i18n/*.json test/e2e/tests/workitems/agents-workspace-mockup.spec.ts docs/ARCHITECTURE.md
git commit -m "[ADEVT-685] Web: the Agents workspace's side panel with Changes and Mockup tabs"
```

---

### Task 6: E2E for the Changes view

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs` (header comment, `create`, `view` at :131, a hook beside `stubMockup`, a route beside `/mockup/page` at :339)
- Modify: `test/e2e/lib/loom.ts` (beside `setStubMockup` at :99)
- Create: `test/e2e/tests/workitems/agents-workspace-changes.spec.ts`

**Interfaces:**
- Consumes: the pinned accessible names, and the mockup spec's `FIRST_TURN` text and `withAgent` pattern.
- Produces:
  - `setStubDiff(request: APIRequestContext, id: number, patch: { base?: string; files?: unknown[]; refuse?: string }): Promise<void>`;
  - `clearStubDiff(request: APIRequestContext, id: number): Promise<void>`;
  - `STUB_BASE = '0123456789abcdef0123456789abcdef01234567'`, exported from `test/e2e/lib/loom.ts`, and the stub's default.

- [ ] **Step 1: Give the stub a patch per session.**
  - `PUT /__stub/sessions/{id}/diff` (no auth) takes `{base?, files?, refuse?}` and stores `{ base: base ?? STUB_BASE, files: files ?? [], refuse: refuse ?? '' }`. `DELETE` clears it.
  - `view(s)` adds `diff: { added, removed }`, summed over the stored files (zeros with none).
  - `GET /api/v1/sessions/{id}/diff` answers 409 `{error: refuse}` when `refuse` is set, else 200 `{base, files}`. With nothing stored, that is `{ base: STUB_BASE, files: [] }`.
  - Describe these in the header comment, as the mockup hook is described.
  - Add `setStubDiff` and `clearStubDiff` to `lib/loom.ts`. Like `setStubMockup`, they throw on a non-2xx answer.

- [ ] **Step 2: Write the spec.**
  - **Setup:**
    - `test.use({ viewport: { width: 1440, height: 900 } })`;
    - every test sets `test.setTimeout(90_000)`, more where it waits on several polls;
    - `panelOf = page.getByRole('region', { name: 'Agent panel', exact: true })`;
    - `isDiffGet = r => r.method() === 'GET' && new URL(r.url()).pathname.endsWith('/agent-session/diff')`;
    - a file builder, `f(path, over)`, gives `{ path, old_path: '', status: 'M', binary: false, added, removed, hunks, omitted: '' }`, with `added` and `removed` counted from the `+` and `-` lines of the hunks it is given.

  1. **No changes, then the header opens the panel.**
     - Arm the session GET's response before `goto` and await it.
     - The panel has count 0, and `getByRole('button', { name: 'Changes', exact: true })` is visible.
     - Click it: the panel is visible and shows "No changes since 0123456.", and the conversation (`FIRST_TURN`) is still visible.
  2. **Changes open the panel by themselves.**
     - Before `goto`, set two files:
       - `api/internal/handler/agent_session.go`, with one hunk `@@ -401,6 +401,8 @@ func Turns` and lines `[' }', '+func Diff() {}', '+<b>bold</b>', '-// old']`;
       - `web/src/x.tsx`, status `A`, with `['+a']`.
     - The panel is visible, the tab named `Changes +3 −1` is selected, and the panel shows "2 files" and "since 0123456". `FIRST_TURN` is visible.
     - Click the `agent_session.go` row. Then:
       - its `aria-expanded` is `true`;
       - the text `+<b>bold</b>` is visible exactly;
       - `panelOf.locator('b')` has count 0.
  3. **Left-out hunks say why.**
     - Files:
       - `web/package-lock.json`, `omitted: 'lines'`, `added: 9104`, `hunks: null`;
       - `test/e2e/fixtures.json`, `omitted: 'budget'`, `added: 12`, `hunks: null`;
       - `web/public/logo.png`, `binary: true`, zero counts, `hunks: null`;
       - `long.txt`, with one hunk holding the single line `'+' + 'x'.repeat(1999)` and `cut: [0]`.
     - Open each in turn. They show, in order:
       - "Too long to show here (9104 changed lines).";
       - "Not shown: the whole diff is over 1 MiB.";
       - "Binary file.";
       - a line ending in "…".
     - Then `page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)` is `true`.
  4. **New counts re-read without a reload, and the open file stays open.**
     - Open `agent_session.go`.
     - Arm `page.waitForRequest(isDiffGet)`, then set a patch whose file adds the line `+second`.
     - Await the request (20 s). `+second` is visible, and the row is still `aria-expanded="true"`.
     - Arm again and click "Reload the changes": a request is sent.
  5. **Hide holds across agents.**
     - Set up two agents as `startTwoAgents` does in `agents-workspace.spec.ts`, each with a patch.
     - Hide on A: the panel has count 0, and the header's Changes button is visible.
     - Click B's rail row (`getByTestId('agent-workspace-row')` filtered by its display ID): B's panel is visible.
     - Back on A, the panel still has count 0, and the header's Changes button opens it.
  6. **A mockup takes the tab, and a pick holds.**
     - With a patch showing, `setStubMockup`: the "Mockup" tab is selected, and both tabs are present.
     - Click the Changes tab: the diff shows.
     - `setStubMockup` again with a new screen: Changes stays selected, and the tab `Mockup new` is visible.
     - `clearStubMockup`: the Mockup tab goes, and Changes stays.
  7. **Widen keeps the draft.**
     - Fill the Reply box, then click "Widen the panel". `FIRST_TURN` is hidden, the Changes tab panel is visible, and the Reply box still holds the text.
     - Click "Show chat": `FIRST_TURN` is visible again.
  8. **Below xl.**
     - Call `page.setViewportSize({ width: 1024, height: 768 })` before `goto`, with a patch set.
     - No panel shows, and the button matching `/^Changes/` is visible.
     - Click it: the panel is visible and `FIRST_TURN` is hidden.
  9. **A refused read.**
     - `setStubDiff` with `refuse: 'the worktree is gone'` and one file.
     - The panel shows text containing "the worktree is gone", and the "Reload the changes" button is visible.
  10. **A reply that leaves the session Ready reads no diff.**
      - Collect diff GETs from before `goto`, and record the count once the diff shows.
      - Send a reply through the UI, then await the next session GET response and 2 s more. The count is unchanged.
      - Watch the test fail once: temporarily make the diff key start with `agentSessionQueryKey(...)`, then restore it.
  11. **A busy turn reads once, when it ends.**
      - With a patch showing, record the count.
      - `sendAgentReply(..., '[e2e] busy')`, then await a session GET response whose JSON has `data.loom.status === 'Running'`. The count is unchanged.
      - `sendAgentReply(..., 'done')`, then await one with `data.loom.status === 'Ready'`.
      - `expect.poll` the count to equal the recorded count + 1, and check it still does 2 s later.

- [ ] **Step 3: Run the specs against the stack.**
  - Restart the stub with `$C restart loom-stub`, and rebuild Playwright with `$C build playwright`.
  - Run `tests/workitems/agents-workspace-changes.spec.ts` and `tests/workitems/agents-workspace-mockup.spec.ts`, the same way as Task 5 Step 11, through `loom job run --mem 4`.

  Expected: all pass. For a failure, read `test-results/<test>/error-context.md`, and fix the cause in the UI or the stub, never by loosening an assertion.

- [ ] **Step 4: Tear the stack down** with `$C down -v --rmi local --remove-orphans`. Remove `test/e2e/test-results` and `playwright-report` the way the guide says.

- [ ] **Step 5: Commit**

```bash
git add test/e2e/stubs/loom/server.mjs test/e2e/lib/loom.ts test/e2e/tests/workitems/agents-workspace-changes.spec.ts
git commit -m "[ADEVT-685] E2E: the Agents workspace's Changes view"
```

---

### Final gates

- [ ] **Unit and lint:** `loom job run -d "make test" --mem 4 -- env GOFLAGS=-p=2 nix develop -c make test`
  Expected: PASS (API, MCP, web, docs lint, CI lint).
- [ ] **E2E:** `loom job run -d "make test-e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`
  Expected: PASS. If a spec this branch didn't touch fails, compare against `main` before saying the failure was already there.
- [ ] **By hand, against the real loom (the user's check):** a session with a renamed file, a binary file and a lockfile-sized change, on `/user/agents`. This is the spec's last check.
