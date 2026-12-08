# Account Picker in the Start Agent Dialog Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let the member starting an agent pick which of loom's Claude accounts the session runs on, from a dropdown showing each account's 5-hour and weekly usage.

**Architecture:** Weaver's loom client gains `LaunchDefaults` (loom's `GET /api/v1/launch-defaults?workspace=<name>`) and `CreateRequest.Account`. A new item-scoped route resolves the item's repository's loom workspace exactly as Start does and relays the four picker fields. `StartAgentModal` fetches them per repository and shows a native `Select` when loom lists two or more accounts; the choice travels as `account` on the start body into loom's create request.

**Tech Stack:** Go (chi, zerolog), React + TanStack Query + i18next, Vitest, Playwright, the Node loom stub.

**Spec:** `docs/superpowers/specs/2026-12-08-agent-account-picker-design.md`

## Global Constraints

- Commit messages start with `[ADEVT-403]`; never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- Stage and commit by path (`git add <paths>`, `git commit -- <paths>`), never `git add -A`/`.`/`commit -a`.
- Run Go and npm through `nix develop -c …` (mise is not installed on this machine), and run builds and tests through `loom job run -d "<what>" -- <cmd>` **in the foreground**.
- Workflow `start_session` actions stay on the workspace default: `api/internal/service/agent_session_transition.go` is not edited, and its start never sets `Account`.
- `account` is left out of loom's create request (`omitempty`) whenever the picker is hidden.
- Every UI string goes in `web/src/i18n/en.json` and all eight other locale files (`ar de es fr ja ko pt zh`), keeping `{{var}}` placeholders; the `i18n completeness` suite enforces it, including "untranslated" values, so translate each.
- Every new user-facing error key gets `errors.<key>` in all nine locale files.
- Only `web/src/utils/*.ts` gets Vitest tests (no DOM); keep that module free of `@/api/client` imports (type-only imports are fine).

## Review Focus

1. **Loom lists no accounts or no usage** (a non-Claude workspace answers `accounts: []`; JSON `null` slices) → the picker hides and nothing throws. Pinned in Task 1 (`TestLaunchDefaults_NullSlicesAreEmpty`) and Task 3 (`agentAccountChoices` cases).
2. **Loom's default is not in `accounts`** (a registry that failed to load keeps a named account) → the first listed account is preselected, and no option is marked default. Pinned in Task 3.
3. **A window whose `resets_at` has passed** → shows `reset`, not the old share. Pinned in Task 3.
4. **The chosen account isn't offered by the newly selected repository's workspace** → the selection falls back to that workspace's preselect. Pinned in Task 3 (`agentSelectedAccount`).
5. **A loom older than ADEVT-402** answers 404 for `launch-defaults` → Weaver answers 503 `loom_launch_defaults_unsupported` (a warning, not a 500), the picker hides, and Start still works. Pinned in Task 2.

---

### Task 1: Loom client: `LaunchDefaults` and `CreateRequest.Account`

**Files:**
- Modify: `api/internal/loom/client.go` (types beside `CreateRequest`; method after `Workspaces`)
- Test: `api/internal/loom/client_test.go`

**Interfaces:**
- Produces:
  - `CreateRequest.Account string` with tag `json:"account,omitempty"`.
  - `type UsageWindow struct { Pct float64 \`json:"pct"\`; ResetsAt string \`json:"resets_at"\` }`
  - `type AccountUsage struct { Account string \`json:"account"\`; Plan string \`json:"plan"\`; FiveHour *UsageWindow \`json:"five_hour"\`; SevenDay *UsageWindow \`json:"seven_day"\`; At string \`json:"at"\` }`
  - `type LaunchDefaults struct { Account string \`json:"account"\`; Accounts []string \`json:"accounts"\`; Usage []AccountUsage \`json:"usage"\`; UsageStaleAfterS int \`json:"usage_stale_after_s"\` }`
  - `func (c *Client) LaunchDefaults(ctx context.Context, workspace string) (LaunchDefaults, error)`

- [ ] **Step 1: Write the failing tests** in `client_test.go`, using the existing `newStub`/`on` helpers:

```go
func TestLaunchDefaults(t *testing.T) {
	s, c := newStub(t)
	s.on(http.MethodGet, "/api/v1/launch-defaults", 200, `{"account":"work","accounts":["default","work"],
		"model":"opus","models":["opus"],"usage":[{"account":"work","plan":"max","five_hour":{"pct":42.4,"resets_at":"2026-12-08T15:00:00Z"},
		"seven_day":null,"at":"2026-12-08T12:00:00Z"}],"usage_stale_after_s":240}`)
	got, err := c.LaunchDefaults(context.Background(), "my ws")
	if err != nil {
		t.Fatal(err)
	}
	if s.lastQuery.Get("workspace") != "my ws" || s.lastAuth != "Bearer secret" {
		t.Fatalf("query %v auth %q", s.lastQuery, s.lastAuth)
	}
	if got.Account != "work" || strings.Join(got.Accounts, ",") != "default,work" || got.UsageStaleAfterS != 240 ||
		len(got.Usage) != 1 || got.Usage[0].FiveHour == nil || got.Usage[0].FiveHour.Pct != 42.4 ||
		got.Usage[0].FiveHour.ResetsAt != "2026-12-08T15:00:00Z" || got.Usage[0].SevenDay != nil || got.Usage[0].At != "2026-12-08T12:00:00Z" {
		t.Fatalf("got %+v", got)
	}
}

func TestLaunchDefaults_NullSlicesAreEmpty(t *testing.T) {
	s, c := newStub(t)
	s.on(http.MethodGet, "/api/v1/launch-defaults", 200, `{"account":"","accounts":null,"usage":null,"usage_stale_after_s":240}`)
	got, err := c.LaunchDefaults(context.Background(), "ws")
	if err != nil || got.Accounts == nil || got.Usage == nil || len(got.Accounts)+len(got.Usage) != 0 {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestLaunchDefaults_ErrorMapping(t *testing.T) {
	s, c := newStub(t)
	// No route registered: the stub answers 404, as a loom older than ADEVT-402 does.
	if _, err := c.LaunchDefaults(context.Background(), "ws"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404: %v", err)
	}
	s.on(http.MethodGet, "/api/v1/launch-defaults", 400, `{"error":"workspace: no such workspace"}`)
	var rej *RejectedError
	if _, err := c.LaunchDefaults(context.Background(), "ws"); !errors.As(err, &rej) || rej.Message != "workspace: no such workspace" {
		t.Fatalf("400: %v", err)
	}
}
```

Extend `TestCreate` (or add `TestCreate_Account`): with `Account: "work"` the body has `"account":"work"`; with `Account: ""` the body has no `"account"` key (`strings.Contains(s.lastBody, "account")` is false).

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "loom client tests" -- nix develop -c sh -c 'cd api && go test ./internal/loom/... -race -run "LaunchDefaults|Create"'`
Expected: FAIL to compile (`c.LaunchDefaults undefined`, `unknown field Account`).

- [ ] **Step 3: Implement** the types and `LaunchDefaults` in `client.go`: `c.do(ctx, c.http, http.MethodGet, "/launch-defaults", url.Values{"workspace": {workspace}}, nil)`, decode into `LaunchDefaults` (unknown fields ignored), wrap a decode error as `fmt.Errorf("decoding loom launch defaults: %w", err)`, and replace a nil `Accounts`/`Usage` with an empty slice (as `Chats` does). Doc comments: the struct is "the part of GET /launch-defaults the Start dialog's account picker reads"; `At` is RFC 3339; a nil window is one loom did not report.

- [ ] **Step 4: Run the tests to see them pass**

Run: the Step 2 command, then `loom job run -d "loom pkg tests" -- nix develop -c sh -c 'cd api && go test ./internal/loom/... -race -cover'`
Expected: PASS, coverage ≥ 80%.

- [ ] **Step 5: Commit**

```bash
git add api/internal/loom/client.go api/internal/loom/client_test.go
git commit -m "[ADEVT-403] Loom client: launch defaults and the create request's account" -- api/internal/loom/client.go api/internal/loom/client_test.go
```

---

### Task 2: API: launch options route and the start's account

**Files:**
- Modify: `api/internal/service/agent_session.go` (`LoomClient` interface ~line 94; error constructors ~line 266; `StartAgentInput` ~line 418; `Start`'s `loom.Create` call; new `LaunchOptions` method after `Start`)
- Modify: `api/internal/handler/agent_session.go` (`startAgentSessionRequest` line 183; `Start` line 277; new `LaunchOptions` handler)
- Modify: `api/cmd/server/main.go` (agent-session subrouter, beside `r.Get("/turns", agentSessions.Turns)` ~line 1021)
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json` (`errors.loom_launch_defaults_unsupported`)
- Modify: `docs/ARCHITECTURE.md` (the `AgentSessionService` bullet ~line 310: one sentence on the picker route and `account`)
- Test: `api/internal/service/agent_session_test.go`, `api/internal/handler/agent_session_test.go`

**Interfaces:**
- Consumes: Task 1's `loom.LaunchDefaults`, `(*loom.Client).LaunchDefaults`, `loom.CreateRequest.Account`.
- Produces:
  - `LoomClient` gains `LaunchDefaults(ctx context.Context, workspace string) (loom.LaunchDefaults, error)`.
  - `StartAgentInput.Account string`: loom's name for the account, `""` for the workspace default.
  - `func (s *AgentSessionService) LaunchOptions(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, repoID *uuid.UUID) (loom.LaunchDefaults, error)`
  - `func errLoomLaunchDefaultsUnsupported() error` → `model.NewKeyedError(model.ErrUnavailable, "loom_launch_defaults_unsupported", "this loom does not serve launch defaults to Weaver; update loom", nil)`
  - Route `GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session/launch-options?source_repository_id=<uuid>` → 200 `{"data":{"account","accounts","usage","usage_stale_after_s"}}`.
  - Start body field `account` (string, optional).

- [ ] **Step 1: Write the failing service tests** in `agent_session_test.go`. Give `asFakeLoom` fields `launch loom.LaunchDefaults`, `launchErr error`, `launchWorkspaces []string` and a `LaunchDefaults` method recording the workspace and returning `f.launch, f.launchErr`. Tests:
  - `TestAgentLaunchOptions_Success`: a member (not the assignee) gets `f.launch` back, and the fake saw workspace `"weaver"`; with `repoID = &e.repo.ID` the same.
  - `TestAgentLaunchOptions_Access`: viewer → `model.ErrForbidden`; non-member → `model.ErrNotFound`; system key → `model.ErrForbidden`; loom not configured (`NewAgentSessionService(e.deps(nil))`) → key `loom_not_configured`.
  - `TestAgentLaunchOptions_Repository`: an unlinked `repoID` → key `agent_repo_not_linked`; the link's `LoomWorkspace = nil` → key `agent_repo_no_workspace`; two links → key `agent_multiple_repos`; in each case the fake saw no call.
  - `TestAgentLaunchOptions_LoomErrors`: `loom.ErrUnreachable` → key `loom_unreachable`; `loom.ErrNotFound` → key `loom_launch_defaults_unsupported` and `errors.Is(err, model.ErrUnavailable)`; `&loom.RejectedError{Status: 400, Message: "workspace: no such workspace"}` → key `loom_rejected`.
  - `TestAgentStart_Account`: `Start(…, StartAgentInput{Account: "  work  "})` → `e.loom.created[0].Account == "work"`; a plain `StartAgentInput{}` start → `Account == ""`.
  - In the existing transition-start test (`TestAgentStart_TransitionPrompt`), assert `e.loom.created[0].Account == ""`.

- [ ] **Step 2: Write the failing handler tests** in `handler/agent_session_test.go`. Give `ashLoom` fields `launch loom.LaunchDefaults`, `launchErr error`, `created []loom.CreateRequest`; make `Create` append the request; add `LaunchDefaults`. Add `r.Get("/launch-options", e.h.LaunchOptions)` to `serve`'s agent-session route. Test `TestAgentSessionHandler_LaunchOptions`:
  - member, `GET ashBase+"/launch-options?source_repository_id="+e.repo.ID.String()` with `e.loom.launch = loom.LaunchDefaults{Account: "work", Accounts: []string{"default", "work"}, Usage: []loom.AccountUsage{{Account: "work", FiveHour: &loom.UsageWindow{Pct: 42}, At: "2026-12-08T12:00:00Z"}}, UsageStaleAfterS: 240}` → 200, and `data.account == "work"`, `data.accounts == ["default","work"]`, `data.usage[0].five_hour.pct == 42`, `data.usage[0].seven_day == nil`, `data.usage_stale_after_s == 240`;
  - no query → 200 (the single linked repository);
  - `?source_repository_id=nope` → 400;
  - viewer → 403;
  - `e.loom.launchErr = loom.ErrNotFound` → 503 with error key `loom_launch_defaults_unsupported`; `loom.ErrUnreachable` → 503 `loom_unreachable`.
  - Test `TestAgentSessionHandler_StartSendsAccount`: a starter POSTs `{"account":"work"}` → 201 and `e.loom.created[0].Account == "work"`; a fresh env POSTing `{}` → `Account == ""`.

- [ ] **Step 3: Run them to see them fail**

Run: `loom job run -d "agent session tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/... ./internal/handler/... -race -run "AgentLaunchOptions|AgentStart|AgentSessionHandler"'`
Expected: FAIL to compile (`LaunchOptions` undefined, `Account` unknown field).

- [ ] **Step 4: Implement**
  - Service `LaunchOptions`: `!s.Enabled()` → `errLoomNotConfigured()`; `s.itemFor(ctx, info, projectKey, itemNumber, agentWriteRoles)` (no assignee check: who may read the options isn't who may start); `s.pickRepo(ctx, project, item, repoID)`; `s.loom.LaunchDefaults(ctx, *repo.LoomWorkspace)`; on error, `loom.ErrNotFound` → `errLoomLaunchDefaultsUnsupported()` (comment: a loom older than launch-defaults on the integration listener answers 404), else `loomError(err)`.
  - `Start`: `Account: strings.TrimSpace(in.Account)` in the `loom.CreateRequest`. Update `StartAgentInput`'s doc comment to name the account.
  - Handler: `startAgentSessionRequest.Account string \`json:"account"\``, copied into `StartAgentInput.Account`. `LaunchOptions` handler: `agentRequest`, then an optional `source_repository_id` query value parsed with `parseOptionalUUID(w, &v, "invalid source_repository_id")` when non-empty, then `writeData(w, http.StatusOK, opts)`; errors through `handleAgentSessionError(w, r, err, "failed to read loom launch defaults")`. Doc comment: `// LaunchOptions handles GET …/agent-session/launch-options`.
  - Route in `main.go`: `r.Get("/launch-options", agentSessions.LaunchOptions)`.
  - i18n: `"errors.loom_launch_defaults_unsupported": "This loom can't list its accounts for Weaver. Update loom."` in `en.json`, translated in the other eight, placed beside the other `errors.loom_*` keys.
  - ARCHITECTURE.md: one sentence in the `AgentSessionService` bullet: the Start dialog reads loom's accounts and usage through `…/agent-session/launch-options` (loom's `launch-defaults` for the repository's workspace), and a start may name an `account`; workflow starts never do.

- [ ] **Step 5: Run the tests to see them pass**

Run: the Step 3 command, then `loom job run -d "api service+handler tests" -- nix develop -c sh -c 'cd api && go vet ./... && go test ./internal/service/... ./internal/handler/... ./internal/loom/... -race -cover'`
Expected: PASS; service and handler coverage not lower than before.

- [ ] **Step 6: Commit**

```bash
git add api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go api/cmd/server/main.go docs/ARCHITECTURE.md web/src/i18n/*.json
git commit -m "[ADEVT-403] API: launch options route and the start's account" -- api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go api/cmd/server/main.go docs/ARCHITECTURE.md web/src/i18n
```

---

### Task 3: Web: the Account select in `StartAgentModal`

**Files:**
- Modify: `web/src/api/agentSessions.ts` (types; `StartAgentInput.account`; fetch function)
- Modify: `web/src/hooks/useAgentSession.ts` (query hook)
- Modify: `web/src/utils/agentSession.ts` (pure helpers)
- Modify: `web/src/components/agent/StartAgentModal.tsx`
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`
- Test: `web/src/utils/agentSession.test.ts`

**Interfaces:**
- Consumes: Task 2's route and its response shape.
- Produces:
  - `agentSessions.ts`: `interface AgentUsageWindow { pct: number; resets_at: string }`, `interface AgentAccountUsage { account: string; plan: string; five_hour: AgentUsageWindow | null; seven_day: AgentUsageWindow | null; at: string }`, `interface AgentLaunchOptions { account: string; accounts: string[]; usage: AgentAccountUsage[]; usage_stale_after_s: number }`, `StartAgentInput.account?: string`, `getAgentLaunchOptions(projectKey: string, itemNumber: number, repoId: string, namespace?: string): Promise<AgentLaunchOptions>` (GET `${sessionPath(...)}/launch-options` with `params: { source_repository_id: repoId }`).
  - `useAgentSession.ts`: `useAgentLaunchOptions(projectKey: string, itemNumber: number, repoId: string, namespace?: string)` — `useQuery` with key `[...agentSessionQueryKey(projectKey, itemNumber, namespace), 'launch-options', repoId]`, `enabled: repoId !== ''`, `retry: false`.
  - `agentSession.ts`:
    - `interface AgentAccountOption { name: string; isDefault: boolean; usage: AgentAccountUsage | undefined; stale: boolean }`
    - `interface AgentAccountChoices { options: AgentAccountOption[]; preselect: string }`
    - `agentAccountChoices(opts: AgentLaunchOptions | undefined, now: number): AgentAccountChoices | null` — null when `opts` is undefined or lists fewer than two accounts; options in `accounts` order; `isDefault` is `name === opts.account`; `usage` is the entry whose `account === name`; `preselect` is `opts.account` when listed, else `accounts[0]`.
    - `agentSelectedAccount(choices: AgentAccountChoices | null, chosen: string): string` — `''` for null choices; `chosen` when an option has that name; else `choices.preselect`.
    - `usageStale(at: string, staleAfterS: number, now: number): boolean` — false when `staleAfterS <= 0` or `at` doesn't parse; else `now - Date.parse(at) >= staleAfterS * 1000`.
    - `agentAccountLabel(option: AgentAccountOption, t: TFunction, now: number): string` — the parts joined with `' · '`: the name (`t('agent.accountDefault', { name })` when default, else the name); then `t('agent.accountWindow5h', { share })` for a non-null `five_hour` and `t('agent.accountWindow7d', { share })` for a non-null `seven_day`, where `share` is `t('agent.accountWindowReset')` once `Date.parse(resets_at) <= now`, else `` `${Math.round(pct)}%` ``; when no window part was added, `t('agent.accountNoUsage')`; otherwise `t('agent.accountStale')` last when `option.stale`.

- [ ] **Step 1: Write the failing Vitest cases** in `agentSession.test.ts` (fake `t` as in `memoryActor.test.ts`, returning English for the keys used). With `NOW = Date.parse('2026-12-08T12:00:00Z')`:
  - `agentAccountChoices(undefined, NOW)` → `null`; one account → `null`; `accounts: []` → `null`.
  - `{account: 'work', accounts: ['default','work','spare'], usage: [entry('work'), entry('default', {at: '2026-12-08T11:00:00Z'})], usage_stale_after_s: 240}` → names `['default','work','spare']`, `isDefault` only on `work`, `preselect: 'work'`, `default.stale === true`, `work.stale === false`, `spare.usage === undefined` and `spare.stale === false`.
  - `account: 'gone'` not in `accounts` → `preselect === accounts[0]` and no option `isDefault`.
  - `agentSelectedAccount(null, 'work') === ''`; with choices above, `'spare'` → `'spare'`, `'other'` → `'work'`, `''` → `'work'`.
  - `usageStale`: 240 s old with bound 240 → true; 239 s → false; bound 0 → false; `'nope'` → false.
  - `agentAccountLabel`: default with `five_hour {pct: 42.4}`, `seven_day {pct: 18}` (resets in the future) → `'work (default) · 5h 42% · 7d 18%'`; stale non-default with only `seven_day {pct: 64}` → `'default · 7d 64% · stale'`; `five_hour` with `resets_at` one minute before NOW → `'… · 5h reset · …'`; no usage → `'spare · no usage yet'`; usage with both windows null and stale → `'spare · no usage yet'`.

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "web vitest agentSession" -- nix develop -c sh -c 'cd web && npm ci && npx vitest run src/utils/agentSession.test.ts'`
Expected: FAIL (`agentAccountChoices` is not exported).

- [ ] **Step 3: Implement** the types, fetch, hook and helpers above, then the modal:
  - `const launch = useAgentLaunchOptions(projectKey, itemNumber, selected, namespace)`; `const accounts = agentAccountChoices(launch.data, launch.dataUpdatedAt)` (the fetch time stands in for "now": `Date.now()` in render trips `react-hooks/purity`); `const [account, setAccount] = useState('')`; `const selectedAccount = agentSelectedAccount(accounts, account)`.
  - Render, after the Repository select and only when `accounts` is non-null: `<Select label={t('agent.account')} value={selectedAccount} onChange={(e) => setAccount(e.target.value)}>` with one `<option value={o.name}>{agentAccountLabel(o, t, launch.dataUpdatedAt)}</option>` per option. Nothing renders while loading or on error; the hook stays in `StartAgentModal`, which never unmounts on the query's error.
  - `submit` adds `account: selectedAccount || undefined` to the `mutateAsync` input.
  - i18n keys in `en.json` (after `agent.repositoryNoWorkspace`), translated in the other eight: `"agent.account": "Account"`, `"agent.accountDefault": "{{name}} (default)"`, `"agent.accountWindow5h": "5h {{share}}"`, `"agent.accountWindow7d": "7d {{share}}"`, `"agent.accountWindowReset": "reset"`, `"agent.accountStale": "stale"`, `"agent.accountNoUsage": "no usage yet"`.

- [ ] **Step 4: Run the gates**

Run: `loom job run -d "web lint, typecheck, vitest" -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`
Expected: PASS, including `i18n completeness`.

- [ ] **Step 5: Commit**

```bash
git add web/src/api/agentSessions.ts web/src/hooks/useAgentSession.ts web/src/utils/agentSession.ts web/src/utils/agentSession.test.ts web/src/components/agent/StartAgentModal.tsx web/src/i18n/*.json
git commit -m "[ADEVT-403] Start agent dialog: pick the loom account" -- web/src/api/agentSessions.ts web/src/hooks/useAgentSession.ts web/src/utils/agentSession.ts web/src/utils/agentSession.test.ts web/src/components/agent/StartAgentModal.tsx web/src/i18n
```

---

### Task 4: E2E: the stub serves accounts, and the chosen one reaches loom

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs` (header comment; `ACCOUNTS`; `launchDefaults`; `create`'s account check)
- Modify: `test/e2e/lib/loom.ts` (`StubSession.created.account?: string`)
- Modify: `test/e2e/tests/workitems/agent-session.spec.ts` (the first test)

**Interfaces:**
- Consumes: Tasks 2 and 3 end to end.
- Produces: stub route `GET /api/v1/launch-defaults?workspace=<name>` answering `{account: 'default', accounts: ['default', 'work'], models: [], permission_modes: [], efforts: [], model: '', permission_mode: '', effort: '', usage: [...], usage_stale_after_s: 240}`, 400 `{error: 'workspace: no such workspace'}` for an unknown name. `usage` is computed per request: `default` with `five_hour {pct: 42, resets_at: <now + 2h>}`, `seven_day {pct: 18, resets_at: <now + 3d>}`, `at: <now>`; `work` with `five_hour {pct: 91, resets_at: <now + 1h>}`, `seven_day {pct: 64, resets_at: <now + 2d>}`, `at: <now − 1h>` (so it is stale). Create answers 400 `{error: 'account "<name>" is not registered'}` for a non-empty `account` outside `ACCOUNTS`.

- [ ] **Step 1: Extend the first test** (`start an agent, answer its question, …`): after the Repository assertion, `const account = dialog.getByRole('combobox', { name: 'Account', exact: true })`; `await expect(account).toHaveValue('default')`; `await expect(account.locator('option')).toHaveText(['default (default) · 5h 42% · 7d 18%', 'work · 5h 91% · 7d 64% · stale'])`; `await account.selectOption('work')`. After the existing `sent` checks: `expect(sent!.created.account).toBe('work')`.

- [ ] **Step 2: Implement the stub and the type** as the Interfaces block says; route it beside `GET /api/v1/workspaces`, after the bearer check (as loom's integration listener does). Add a line to the header comment.

- [ ] **Step 3: Run the spec in its own stack** (procedure: `docs/claude/e2e-one-spec-docker.md`, compose project `weaver-e2e-adevt403`), through one foreground `loom job run --mem 4 -d "e2e agent-session spec" -- sh -c '<the procedure's build, up, setup, chromium-setup, then --project=chromium --no-deps tests/workitems/agent-session.spec.ts, then down>'`.
Expected: every test in `agent-session.spec.ts` passes. Then run `tests/workitems/agents-dock.spec.ts` and `tests/workitems/transition-actions-trigger.spec.ts` the same way (they start agents through the dialog or a workflow) — expected PASS.

- [ ] **Step 4: Commit**

```bash
git add test/e2e/stubs/loom/server.mjs test/e2e/lib/loom.ts test/e2e/tests/workitems/agent-session.spec.ts
git commit -m "[ADEVT-403] E2E: the Start dialog's account reaches loom" -- test/e2e/stubs/loom/server.mjs test/e2e/lib/loom.ts test/e2e/tests/workitems/agent-session.spec.ts
```

---

### Final gates

- `loom job run -d "make test" -- nix develop -c make test` → PASS (`test-api`, `test-mcp`, `test-web`, `lint-docs`, `lint-ci`).
- `loom job submit --lock weaver-e2e --mem 4 -d "full e2e" -- nix develop -c make test-e2e` → PASS.
