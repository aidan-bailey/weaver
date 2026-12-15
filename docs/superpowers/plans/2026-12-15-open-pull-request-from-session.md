# Open a Pull Request from an Agent Session Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An agent session opens its own Weaver pull request when it finishes implementing, through a new MCP tool. A person can open one from the Agents workspace's Changes tab, and the workspace shows the session's pull request.

**Architecture:**
- A new API route, `POST /api/v1/user/agent-pull-request`, opens a pull request for whichever live session holds the calling API key. It reuses `PullRequestService.Open`'s checks through a shared step.
- The agent-only MCP tool `open_pull_request` calls that route.
- The agent prompt tells the agent to use it at the end of implementation.
- The item's session view (`AgentSessionView`) gains the session's pull request, which the web app draws in the session header and on the Changes tab. The Changes tab reuses the item's Open dialog with the session fixed.

**Tech Stack:** Go (chi, `database/sql`, zerolog), the mcp-go module in `mcp/`, React with TanStack Query and i18next, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-15-open-pull-request-from-session-design.md`

## Global Constraints

- **Worktree only.** Edit files only under `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-1140-weaver-open-a-pul_18f1681995d4a2d9`, never the main checkout.
- **Commits.**
  - Prefix every message with `[ADEVT-1140]`.
  - Never add a `Co-Authored-By` trailer. The repo's commit-msg hook that rejects one isn't installed in loom worktrees.
  - Stage by path (`git add <paths>`), never `-A` or `.`.
- **Toolchain.** mise is not installed on this machine, so run Go, npm and make through `nix develop -c …`.
- **Heavy commands** (compiling, tests, lint, typecheck) go through loom's queue in the foreground:
  - Go: `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/<pkg>/ -run <Regex> -race'`.
  - Web: `--mem 4`.
  - E2E: `--lock weaver-e2e --mem 4`, with `--workers=2`.
- **Errors.**
  - User-facing errors are `model.NewKeyedError(...)` keys. This plan adds **no new error key**: it reuses `agent_env_session_not_found` and ADEVT-1139's `pull_request_*` keys.
  - Wrap every returned error with `fmt.Errorf("...: %w", err)`.
- **Layering.** Keep `handler → service → repository`, and declare each interface in `service`, where it is consumed.
- **Strings.** Every UI string goes in `web/src/i18n/en.json` and all nine other locale files (ar, de, es, fr, ja, ko, pt, zh), translated, with `{{number}}` kept.
- **API contract** (the MCP tool decodes these names):
  - the new route answers the project route's pull request detail JSON plus `already_open` (bool) and `url` (string, `""` when the server has no base URL);
  - the status is 201 when it opened one and 200 when one was already open;
  - the session view gains `pull_request: {repository_id, repository_name, number, state, title} | null`.
- **Tool.** It is named `open_pull_request`, with kind `write`, in the `agent` set only.
- **Prompt line** (spec §3), verbatim except for polish that keeps every clause: "When you finish implementing, commit everything, then open a pull request for your branch with open_pull_request: a short title, and a description of what changed and how you tested it. Open none when you changed no code: triage, a design or plan waiting for approval, or an answered question."

## Review Focus

1. **The key of a session that has ended.** `ended_at` is set, so the route must answer the keyed 404 `agent_env_session_not_found`, never open a pull request (Task 1, `TestPullRequestService_OpenForAgentSession_NotASessionKey`).
2. **A project in a namespace other than the default.** The returned `url` must use that namespace's slug, not `d` (Task 1, `TestPullRequestService_OpenForAgentSession_URLUsesTheNamespace`).
3. **A worktree with only untracked files.** The tool must not warn about uncommitted changes (Task 3, `TestOpenPullRequest_UntrackedFilesAreNotUncommitted`).
4. **A session whose pull request was closed.** The Changes tab must offer Open again, and the header must read "(closed)" (Task 5, `openPullOffered` cases).
5. **Two opens racing for one session** (the agent and a person at once). The loser of the agent route gets the winner's pull request with `already_open: true` (Task 1, `TestPullRequestService_OpenForAgentSession_LostRaceReturnsTheWinner`).

---

### Task 1: API — open a pull request for the calling key's session

**Files:**
- Modify: `api/internal/repository/loom_session.go`, `api/internal/repository/loom_session_test.go`
- Modify: `api/internal/weburl/weburl.go`, `api/internal/weburl/weburl_test.go`
- Modify: `api/internal/service/pull_request.go`, `api/internal/service/pull_request_test.go`
- Modify: `api/internal/handler/pull_request.go`, `api/internal/handler/pull_request_test.go`
- Modify: `api/cmd/server/main.go` (`pullRequestDeps` near line 349; the route beside `r.Get("/user/"+handler.PathAgentEnv, agentEnv.Session)` near line 940)

**Interfaces:**
- Produces:
  - `func (r *LoomSessionRepository) ActiveByAPIKey(ctx context.Context, keyID uuid.UUID) (*model.LoomSession, error)`. It returns `model.ErrNotFound` when no active session in a live project holds the key.
  - `PullRequestSessions` gains `ActiveByAPIKey(ctx context.Context, keyID uuid.UUID) (*model.LoomSession, error)`.
  - `type PullRequestProjects interface { GetByKey(ctx context.Context, key string) (*model.Project, error); GetByID(ctx context.Context, id uuid.UUID) (*model.Project, error); ResolveNamespacesByIDs(ctx context.Context, projectIDs []uuid.UUID) (map[uuid.UUID]model.ProjectNamespaceInfo, error) }` replaces `SourceRepoProjectLookup` as the type of `PullRequestDeps.Projects`.
  - `PullRequestDeps.BaseURL string`.
  - `func weburl.PullRequest(baseURL, namespaceSlug, projectKey string, repoID uuid.UUID, number int) string`.
  - `type AgentPullRequestInput struct { Title, Description string }`.
  - `type AgentPullRequest struct { Detail *PullRequestDetail; AlreadyOpen bool; URL string }`.
  - `func (s *PullRequestService) OpenForAgentSession(ctx context.Context, info *model.AuthInfo, in AgentPullRequestInput) (*AgentPullRequest, error)`.
  - `func (h *PullRequestHandler) OpenForAgentSession(w http.ResponseWriter, r *http.Request)`.
  - The route `POST /api/v1/user/agent-pull-request`, with the constant `handler.PathAgentPullRequest = "agent-pull-request"`.

- [ ] **Step 1: Write the failing repository, weburl and service tests**
  - `TestActiveByAPIKeyQuery_Shape` (`loom_session_test.go`). Model it on `TestLatestForProjectQuery_Shape`, asserting the constant `activeByAPIKeyQuery` contains each of: `api_key_id = $1`, `ended_at IS NULL`, `deleted_at IS NULL`.
  - `TestPullRequest` (`weburl_test.go`):
    - `weburl.PullRequest("https://w.example", "", "PROJ", id, 3)` equals `"https://w.example/d/projects/PROJ/pull-requests/"+id.String()+"/3"`;
    - with slug `"acme"`, it equals `".../acme/projects/PROJ/pull-requests/<id>/3"`.
  - Service tests (`pull_request_test.go`). Extend the fixture:
    - `prSessions.byKey map[uuid.UUID]uuid.UUID` (key ID → session ID), and `ActiveByAPIKey` answering only sessions with `EndedAt == nil`;
    - `prProjects` gains `GetByID` and `ResolveNamespacesByIDs` (a settable `slug string`);
    - the fixture passes `BaseURL: "https://w.example"`;
    - `fx.bot` is an `AuthInfo{UserID: <member>, KeyType: model.KeyTypeUser, KeyID: <new>}` whose key maps to `fx.session`.
  - The service tests:
    - `TestPullRequestService_OpenForAgentSession_Opens`. `AlreadyOpen == false`, `Detail.AuthorID == fx.bot.UserID`, `Detail.SessionID == fx.session.ID`, `Detail.Title == "Add it"` (from `"  Add it "`), and `URL == "https://w.example/d/projects/PROJ/pull-requests/<repo>/1"`.
    - `TestPullRequestService_OpenForAgentSession_AlreadyOpenReturnsItUnchanged`. Seed an open pull request for `fx.session` titled "kept". Expect `AlreadyOpen == true`, `Detail.Title == "kept"`, and no new row (`len(fx.store.prs)` unchanged).
    - `TestPullRequestService_OpenForAgentSession_LostRaceReturnsTheWinner`. Add `prStore.onCreate func(s *prStore)`, which `Create` calls before it returns `createErr`. Set `fx.store.createErr = model.ErrAlreadyExists` and an `onCreate` that appends an open row for `fx.session` (the winner). The pre-check missed it, `Create` fails, and the re-read finds it, so expect `AlreadyOpen == true` and the winner's number. With no `onCreate`, expect the key `pull_request_already_open`.
    - `TestPullRequestService_OpenForAgentSession_NotASessionKey`, table: nil info; a login (`KeyType` `""`); a system key; a user key mapped to no session; a key whose session has `EndedAt` set. Each gives `errors.Is(err, model.ErrNotFound)` and `keyOf(t, err) == "agent_env_session_not_found"`.
    - `TestPullRequestService_OpenForAgentSession_SharesOpensRefusals`, table:
      - blank title gives `pull_request_title_required`;
      - no branch gives `pull_request_no_branch`;
      - unassigned repository gives `pull_request_no_repository`;
      - branch on base gives `pull_request_already_on_base`;
      - a bot whose project role is now viewer gives `model.ErrForbidden`.
    - `TestPullRequestService_OpenForAgentSession_URLUsesTheNamespace`. `slug = "acme"`, so `URL` contains `/acme/projects/PROJ/`. With `BaseURL` `""`, `URL == ""`.
    - The existing `TestPullRequestService_Open_*` and `TestPullRequestService_Roles` stay green, unchanged.

- [ ] **Step 2: Run them and see them fail** (it doesn't compile: `ActiveByAPIKey`, `weburl.PullRequest` and `OpenForAgentSession` are undefined).

Run: `cd api && go test ./internal/repository/ ./internal/weburl/ ./internal/service/ -run 'TestActiveByAPIKeyQuery_Shape|TestPullRequest$|TestPullRequestService_OpenForAgentSession' -race`
Expected: FAIL (build errors naming those symbols).

- [ ] **Step 3: Implement**
  - **`activeByAPIKeyQuery` and `ActiveByAPIKey`.** `SELECT `+loomSessionColumns+` FROM loom_sessions WHERE api_key_id = $1 AND ended_at IS NULL AND EXISTS (SELECT 1 FROM work_items w JOIN projects p ON p.id = w.project_id AND p.deleted_at IS NULL WHERE w.id = loom_sessions.work_item_id AND w.deleted_at IS NULL)`. The columns are unprefixed, so the subquery avoids an ambiguous join. Map `sql.ErrNoRows` to `model.ErrNotFound`.
  - **`weburl.PullRequest`** builds `Project(...) + "/pull-requests/<repoID>/<number>"`.
  - **Split `access`** into the key lookup and `func (s *PullRequestService) accessProject(ctx context.Context, info *model.AuthInfo, project *model.Project, write bool) (string, error)`, which holds every branch `access` has after `GetByKey`: system key, global admin, membership and role. `access` keeps refusing a nil or system key before the lookup.
  - **Move `Open`'s body** from the session's item lookup down to `return s.get(...)` into `func (s *PullRequestService) openSession(ctx context.Context, info *model.AuthInfo, project *model.Project, sess *model.LoomSession, title, description string) (*PullRequestDetail, error)`. Its title is already validated. `Open` keeps its order: access, then validation, then the session lookup, then `openSession`.
  - **`OpenForAgentSession`**:
    1. Refuse `info == nil`, `info.KeyType != model.KeyTypeUser` or `info.KeyID == uuid.Nil` with `agentEnvSessionNotFound()`.
    2. `ActiveByAPIKey(info.KeyID)`. `ErrNotFound` gives `agentEnvSessionNotFound()`.
    3. `items.GetByID(sess.WorkItemID)`, then `projects.GetByID(item.ProjectID)`. `ErrNotFound` gives `model.ErrNotFound`.
    4. `accessProject(..., true)`.
    5. Validate the title and description.
    6. `openSession`.
    7. On an error whose `model.ErrorKey` is `pull_request_already_open`, call `OpenForSession(sess.ID)`. If found, answer `s.detail(...)` with `AlreadyOpen: true`. If not found, return the original error.
    8. Set `URL` only when `s.baseURL != ""`. The slug comes from `ResolveNamespacesByIDs`; on a failure, log a warning and leave `URL` as `""`.
  - **Handler.** `OpenForAgentSession` decodes `{"title","description"}`. A bad body gives 400 `invalid request body`. It calls the service and sends errors through `handlePullRequestError`. It writes `agentPullRequestResponse{pullRequestResponse; AlreadyOpen bool `json:"already_open"`; URL string `json:"url"`}` with 201, or 200 when `AlreadyOpen`.
  - **Wiring.** In `main.go`, set `BaseURL: cfg.BaseURL` in `pullRequestDeps`, and add `r.Post("/user/"+handler.PathAgentPullRequest, pullRequests.OpenForAgentSession)` beside the agent-env route.

- [ ] **Step 4: Write the handler tests** (`pull_request_test.go`)
  - `prhSessions` gains `ActiveByAPIKey` over a `byKey` map.
  - `newPRHEnv` mounts `r.Post("/api/v1/user/"+PathAgentPullRequest, h.OpenForAgentSession)` on the same router, and passes `BaseURL: "https://w.example"`.
  - `TestPullRequestHandler_OpenForAgentSession_201ThenAlreadyOpen200`. A member user's key mapped to `e.session`, with `{"title":"T","description":"D"}`:
    - the first call gives 201, `data.number == 1`, `data.already_open == false`, `data.url` ending `/pull-requests/<repo>/1`, `data.author.id` the key's user;
    - the second call gives 200, `data.already_open == true`, `data.number == 1`.
  - `TestPullRequestHandler_OpenForAgentSession_NotASessionKeyIs404`. A login and an unmapped key each give 404 with `error_key == "agent_env_session_not_found"`.
  - `TestPullRequestHandler_OpenForAgentSession_BadBodyIs400`, with the body `"{"`.

- [ ] **Step 5: Run the tests and see them pass**

Run: `cd api && go test ./internal/repository/ ./internal/weburl/ ./internal/service/ ./internal/handler/ -run 'TestActiveByAPIKeyQuery_Shape|TestPullRequest|OpenForAgentSession' -race`
Expected: PASS. Then run `cd api && go build ./... && go vet ./internal/...`: no output.

- [ ] **Step 6: Check the new query against Postgres.** Follow `docs/claude/checking-sql-against-postgres.md`: run `scripts/pg-scratch.sh`, then `PREPARE q(uuid) AS <activeByAPIKeyQuery>; EXECUTE q('00000000-0000-0000-0000-000000000000');`. Expected: 0 rows, no error.

- [ ] **Step 7: Commit**

```bash
git add api/internal/repository/loom_session.go api/internal/repository/loom_session_test.go api/internal/weburl/weburl.go api/internal/weburl/weburl_test.go api/internal/service/pull_request.go api/internal/service/pull_request_test.go api/internal/handler/pull_request.go api/internal/handler/pull_request_test.go api/cmd/server/main.go
git commit -m "[ADEVT-1140] API: open a pull request for the calling key's own session"
```

### Task 2: API — the session view carries its pull request

**Files:**
- Modify: `api/internal/repository/pull_request.go`, `api/internal/repository/pull_request_test.go`
- Modify: `api/internal/service/agent_session.go` (deps, interface and `Get` near line 1293), `api/internal/service/agent_session_close.go` (the four `&AgentSessionView{Session: row}` returns at lines 75, 90, 110 and 130), and the tests `api/internal/service/agent_session_test.go` and `agent_session_close_test.go`
- Modify: `api/internal/handler/agent_session.go` (`agentSessionViewResponse` and `toAgentSessionViewResponse` near line 211), `api/internal/handler/agent_session_test.go`
- Modify: `api/cmd/server/main.go` (`agentDeps` near line 449)

**Interfaces:**
- Consumes: `model.PullRequest` (it has `RepositoryName`).
- Produces:
  - `const latestPullRequestForSessionQuery` and `func (r *PullRequestRepository) LatestForSession(ctx context.Context, sessionID uuid.UUID) (*model.PullRequest, error)`. It returns `model.ErrNotFound` when there is none.
  - `type AgentSessionPullRequests interface { LatestForSession(ctx context.Context, sessionID uuid.UUID) (*model.PullRequest, error) }`.
  - `AgentSessionDeps.PullRequests AgentSessionPullRequests`. A nil value means no field is filled.
  - `AgentSessionView.PullRequest *model.PullRequest`.
  - `func (s *AgentSessionService) withPullRequest(ctx context.Context, view *AgentSessionView) *AgentSessionView`.
  - JSON `pull_request` on the view: `{repository_id, repository_name, number, state, title}` or `null`.

- [ ] **Step 1: Write the failing tests**
  - `TestLatestPullRequestForSessionQuery_Shape`. The query contains `pr.session_id = $1`, `ORDER BY (pr.state = 'open') DESC, pr.created_at DESC, pr.id DESC` and `LIMIT 1`.
  - `TestAgentSessionService_Get_CarriesThePullRequest`. The fake store answers the session's pull request, and `view.PullRequest.Number` equals it.
  - `TestAgentSessionService_Get_PullRequestReadFailureLeavesItNil`. The store errors, `Get` returns no error, and `view.PullRequest == nil`.
  - `TestAgentSessionService_Close_CarriesThePullRequest`, the same for `Close`'s view.
  - `TestAgentSessionHandler_Get_PullRequestField`. The JSON has `data.pull_request.number`, `.state`, `.repository_name`; with none, `data.pull_request` is JSON `null`, not absent.

- [ ] **Step 2: Run them and see them fail**

Run: `cd api && go test ./internal/repository/ ./internal/service/ ./internal/handler/ -run 'TestLatestPullRequestForSessionQuery_Shape|CarriesThePullRequest|PullRequestReadFailure|PullRequestField' -race`
Expected: FAIL (undefined symbols).

- [ ] **Step 3: Implement**
  - **The query.** `SELECT `+pullRequestColumns+` `+pullRequestFrom+` WHERE pr.session_id = $1 ORDER BY (pr.state = 'open') DESC, pr.created_at DESC, pr.id DESC LIMIT 1`. It uses `scanPullRequest`, as `OpenForSession` does.
  - **`withPullRequest`** does nothing when `view.Session == nil` or the dependency is nil. Otherwise it reads `LatestForSession(view.Session.ID)`:
    - `ErrNotFound` leaves the field nil;
    - any other error is logged with `log.Ctx(ctx).Warn()` and also leaves it nil.
  - **Call sites.** Call `withPullRequest` on every `AgentSessionView` the service returns: each return of `Get` after the view is built, and the four in `agent_session_close.go`.
  - **Wiring.** In `main.go`, set `PullRequests: repository.NewPullRequestRepository(db)` in `agentDeps`.
  - **Handler.** `agentSessionViewResponse` gains `PullRequest *agentSessionPullRequestResponse `json:"pull_request"`` (no `omitempty`).

- [ ] **Step 4: Run the tests and see them pass**, the same command plus the whole agent session suites: `-run 'AgentSession|LatestPullRequest'`. Expected: PASS.

- [ ] **Step 5: Check the query against Postgres** with `scripts/pg-scratch.sh` and `PREPARE`/`EXECUTE`, as in Task 1 Step 6. Expected: 0 rows, no error.

- [ ] **Step 6: Commit**

```bash
git add api/internal/repository/pull_request.go api/internal/repository/pull_request_test.go api/internal/service/agent_session.go api/internal/service/agent_session_close.go api/internal/service/agent_session_test.go api/internal/service/agent_session_close_test.go api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go api/cmd/server/main.go
git commit -m "[ADEVT-1140] API: the agent session view carries the session's pull request"
```

### Task 3: MCP — the `open_pull_request` tool

**Files:**
- Modify: `mcp/toolset.json` (add `{"name": "open_pull_request", "kind": "write", "sets": ["agent"]}`, first)
- Create: `mcp/tool_open_pull_request.go`, `mcp/tool_open_pull_request_test.go`
- Modify: `mcp/main.go` (`toolImpls`), `mcp/client.go` (client method), `mcp/server_test.go` if its per-set tool lists name the agent set's tools (around line 170)
- Modify: `mcp/CLAUDE.md` (the lists rule, line 11), `docs/ARCHITECTURE.md` (where agent-set MCP tools are described, near the `write_env_file` text around line 1121), `RELEASE_NOTES.md` (one bullet under `# Unreleased` → `## New Features`, covering this whole item, with "Rebuild the `weaver-mcp` binary on the loom host")

**Interfaces:**
- Consumes: Task 1's route and its JSON: the pull request detail fields `number`, `title`, `head_commit`, `opened_commit` and `repository.name`, plus `already_open` and `url`.
- Produces:
  - `type AgentPullRequest struct { Number int `json:"number"`; Title string `json:"title"`; HeadCommit *string `json:"head_commit"`; OpenedCommit *string `json:"opened_commit"`; AlreadyOpen bool `json:"already_open"`; URL string `json:"url"` }`.
  - `func (c *Client) OpenAgentPullRequest(ctx context.Context, title, description string) (*AgentPullRequest, error)`.
  - `func openPullRequestTool(string) mcp.Tool` and `func handleOpenPullRequest(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error)`.
  - `func worktreeState(ctx context.Context, dir string) (head string, uncommitted int, ok bool)`.

- [ ] **Step 1: Write the failing tests** with `newFakeAPI` and `runTool`. Never call `t.Parallel()`. Each test `t.Chdir`s into a temp git repository made with `git init`, one commit and a known HEAD, so `worktreeState` reads it.
  - `TestOpenPullRequest_PostsAndNamesIt`. The fake gives 201 with `{number: 4, title: "T", head_commit: <the repo's HEAD>, already_open: false, url: "https://w.example/d/projects/P/pull-requests/r/4"}`. Assert:
    - the body sent is `{"title":"T","description":"D"}`;
    - the text contains "Opened pull request #4: T" and the URL;
    - the text has no "Your branch is at" line and no "uncommitted".
  - `TestOpenPullRequest_AlreadyOpenSaysUnchanged`. 200 with `already_open: true`, so the text contains "already open (left unchanged)".
  - `TestOpenPullRequest_HeadBehindSaysSo`. `head_commit` is another hash, so the text contains "Your branch is at <HEAD[:7]>".
  - `TestOpenPullRequest_UncommittedTrackedFilesWarn`. Modify a tracked file, so the text contains "1 file has uncommitted changes".
  - `TestOpenPullRequest_UntrackedFilesAreNotUncommitted`. Add an untracked file, so there is no "uncommitted" in the text.
  - `TestOpenPullRequest_PassesTheAPIError`. The fake gives 409 with `error_key` `pull_request_already_on_base`, so `isErr` holds and the text contains `pull_request_already_on_base`.
  - `TestOpenPullRequest_RefusesUnknownKeysAndBlankTitle`. `{"title":"T","item":"X"}` and `{"title":"  "}` each give `isErr` and no request (`api.requests()` empty).

- [ ] **Step 2: Run them and see them fail**

Run: `cd mcp && go test ./ -run 'TestOpenPullRequest|TestToolSpecs_Consistent|TestToolImpls_MatchToolsetJSON' -race`
Expected: FAIL. `TestToolImpls_MatchToolsetJSON` reports `open_pull_request` without an impl, and the rest don't compile.

- [ ] **Step 3: Implement**
  - **Model.** `tool_show_screen.go` is the single-target model: `checkKeys(args, []string{"title", "description"}, "", "open_pull_request")`, `BindArguments`, a blank title refused before any request, `apiClient()`, then `c.OpenAgentPullRequest`. Every failure is `mcp.NewToolResultError(err.Error()), nil`.
  - **`worktreeState`** uses `gitOutput` (`mcp/agent_env.go:148`) on `os.Getwd()` under `context.WithTimeout(ctx, 5*time.Second)`. It runs `rev-parse HEAD`, and `status --porcelain --untracked-files=no`, counting non-empty lines. Any failure gives `ok == false`, and the tool then prints neither line.
  - **Result lines,** in order:
    1. `Opened pull request #N: <title>` or `Pull request #N is already open (left unchanged): <title>`.
    2. The URL, when not `""`.
    3. `It shows <short head>`, where the head is `head_commit`, else `opened_commit`.
    4. When the local HEAD differs: `Your branch is at <HEAD[:7]>; the pull request shows it once loom pushes it and Weaver's mirror syncs.`
    5. When `uncommitted > 0`: `N file(s) have uncommitted changes, which the pull request doesn't include: commit them.`
  - **Description** (keep it short): "Open a Weaver pull request for this session's branch onto the repository's default branch. Use it when you finish implementing, or when asked; commit everything first. title: short; description: Markdown, what changed and how you tested it. If one is already open, it is returned unchanged."
  - **Rule text.** In `mcp/CLAUDE.md` line 11, change "`show_screen` is the one deliberate exception, a single screen per call (`mcp/tool_show_screen.go`)" to name both: "`show_screen` (a single screen per call, `mcp/tool_show_screen.go`) and `open_pull_request` (the session's own branch, `mcp/tool_open_pull_request.go`) are the deliberate exceptions".
  - **Docs.** Add the ARCHITECTURE.md sentence and the RELEASE_NOTES.md bullet. Leave `README.md`'s "27 tools" alone: the tool is not in the `full` set.

- [ ] **Step 4: Run all the MCP tests and see them pass**

Run: `cd mcp && go test ./... -race`
Expected: PASS, including `TestToolDefinitions_FitTheSizeTarget` (`maxDefinitionBytes = 28200`). If that one fails, shorten this tool's description first, then the longest agent-set descriptions.

- [ ] **Step 5: Run the API's toolset tests**, which read `mcp/toolset.json`.

Run: `cd api && go test ./internal/assistant/ ./internal/service/ -run 'TestToolSets_|TestPromptTools_|TestDecideUnattended_' -race`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add mcp/toolset.json mcp/tool_open_pull_request.go mcp/tool_open_pull_request_test.go mcp/main.go mcp/client.go mcp/server_test.go mcp/CLAUDE.md docs/ARCHITECTURE.md RELEASE_NOTES.md
git commit -m "[ADEVT-1140] MCP: open_pull_request opens the session's own pull request"
```

### Task 4: The agent prompt

**Files:**
- Modify: `api/internal/service/agent_prompt.tmpl` (lines 57-62), `api/internal/service/agent_prompt_test.go` (lines 175 and 197), `api/internal/service/testdata/agent_prompt.golden`

**Interfaces:**
- Consumes: the tool name `open_pull_request` in the agent set (Task 3).

- [ ] **Step 1: Update the tests first**
  - In `TestRenderAgentPrompt_PostOutput`, the expected lines become "...with a summary, your branch and your pull request, if you opened one. Weaver posts your reply..." (PostOutput) and "- When you finish, comment on PROJ-23 with a summary, your branch and your pull request, if you opened one.\n" (the other).
  - Add an assertion in both branches: the output contains the Global Constraints prompt line, and its index is less than the finish line's index.

- [ ] **Step 2: Run them and see them fail**

Run: `cd api && go test ./internal/service/ -run 'TestRenderAgentPrompt' -race`
Expected: FAIL on the PostOutput test.

- [ ] **Step 3: Edit the template.** Add the prompt line as a list item just before the `{{- if .PostOutput}}` that holds the finish lines. Then change both finish lines' "any pull request" to "your pull request, if you opened one".

- [ ] **Step 4: Regenerate the golden file and run the tests**

Run: `cd api && go test ./internal/service/ -run TestRenderAgentPrompt_Golden -update`, then `cd api && go test ./internal/service/ -run 'TestRenderAgentPrompt|TestPromptTools_' -race`
Expected: PASS. Then `git diff api/internal/service/testdata/agent_prompt.golden` shows only the new line and the changed finish line.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/agent_prompt.tmpl api/internal/service/agent_prompt_test.go api/internal/service/testdata/agent_prompt.golden
git commit -m "[ADEVT-1140] Agent prompt: open a pull request when you finish implementing"
```

### Task 5: Web — the Agents workspace opens and shows the session's pull request

**Files:**
- Modify: `web/src/api/agentSessions.ts` (`AgentSessionView` gains `pull_request?: AgentSessionPullRequest | null`, plus the new interface)
- Modify: `web/src/api/pullRequests.ts` (`pullsPath`, `openPullRequest` and `listOpenableSessions` take `namespace?: string` through `nsPrefix(namespace)`)
- Modify: `web/src/hooks/usePullRequests.ts` (`useOpenPullRequest` and `useOpenableSessions` take an optional namespace; keys widen through `namespacedKey` only when one is given)
- Modify: `web/src/components/pullRequests/OpenPullRequestModal.tsx`
- Create: `web/src/utils/agentPullRequest.ts`, `web/src/utils/agentPullRequest.test.ts`
- Modify: `web/src/utils/agentPanel.ts` (`PanelFacts` gains `sessionId: string | null` and `pullRequest: AgentSessionPullRequest | null`), `web/src/utils/agentPanel.test.ts`
- Modify: `web/src/components/agent/AgentWhereabouts.tsx` (`AgentPullRequestLink`), `AgentSessionPane.tsx` (the header, line 130), `AgentChanges.tsx`, `AgentSidePanel.tsx` (pass the new facts and an `itemTitle: string` prop, line 202)
- Modify: `web/src/pages/AgentWorkspacePage.tsx`. Both `AgentSidePanel` renders (near lines 133 and 167) pass `itemTitle={rows?.find((r) => sameDockItem(dockItemOfRow(r), shown))?.item_title ?? ''}`, the value `AgentItemHeader`'s `rowTitle` already gets at line 107. The `DockItem` has no title.
- Modify: `web/src/i18n/en.json` and the nine other locale files

**Interfaces:**
- Consumes: Task 2's `pull_request` JSON. ADEVT-1139's `pullRequestPath(projectBase, repoId, number)` and `invalidateItemPullRequests`.
- Produces:
  - `export interface AgentSessionPullRequest { repository_id: string; repository_name: string; number: number; state: PullRequestState; title: string }`.
  - `export function openPullOffered(a: { canManage: boolean; roleKnown: boolean; closing: boolean; branch: string; ahead: number | null; pullRequest: AgentSessionPullRequest | null }): boolean`.
  - `export function pullRequestLabelKey(state: PullRequestState): 'agent.pullRequest' | 'agent.pullRequestClosed' | 'agent.pullRequestMerged'`.
  - `OpenPullRequestModal` gains the props `session?: { id: string; label: string }`, `namespace?: string` and `onOpened?: () => void`.
  - New i18n keys (no other new ones):
    - `agent.pullRequest`: "Pull request #{{number}}"
    - `agent.pullRequestClosed`: "Pull request #{{number}} (closed)"
    - `agent.pullRequestMerged`: "Pull request #{{number}} (merged)"
    - `agentChanges.openPullRequest`: "Open pull request"

- [ ] **Step 1: Write the failing unit tests**
  - `agentPullRequest.test.ts`, for `openPullOffered`:
    - true for `{canManage: true, roleKnown: true, closing: false, branch: 'b', ahead: 2, pullRequest: null}`;
    - false for each of: `canManage` false; `roleKnown` false; `closing` true; `branch` `''`; `ahead` 0;
    - true for `ahead: null`;
    - false with an `open` pull request;
    - **true** with a `closed` one and with a `merged` one.
  - `pullRequestLabelKey`: `'open'` gives `agent.pullRequest`, `'closed'` gives `agent.pullRequestClosed`, and `'merged'` gives `agent.pullRequestMerged`.
  - `agentPanel.test.ts`: `panelFacts` carries `sessionId` and `pullRequest` from the held view, and gives `null` for both when nothing is held.

- [ ] **Step 2: Run them and see them fail**

Run: `cd web && npx vitest run src/utils/agentPullRequest.test.ts src/utils/agentPanel.test.ts`
Expected: FAIL (module not found, or the fields are missing).

- [ ] **Step 3: Implement**
  - **`agentPullRequest.ts`** is client-free, so Vitest can import it.
  - **`panelFacts`** fills the two fields from `held.view.session?.id` and `held.view.pull_request ?? null`.
  - **`AgentPullRequestLink`** (`{pr, projectBase}`) renders a react-router `Link` to `pullRequestPath(projectBase, pr.repository_id, pr.number)`, with the text `t(pullRequestLabelKey(pr.state), {number})`, in `AgentPR`'s classes.
  - **Header.** `AgentSessionPane` renders the link after `AgentPR` when `view.pull_request` is set. The project base comes from `paneNamespace` and `toUrlSegment`, as the pane builds other item links.
  - **`AgentChanges`** gains the props `sessionId` and `pullRequest`. Beside `landButton` in both rows:
    - when `pullRequest?.state === 'open'`, it shows the link;
    - otherwise, when `openPullOffered(...)` holds, it shows a secondary `Button` with the text `agentChanges.openPullRequest`, which opens `OpenPullRequestModal`;
    - the button is disabled while `busy`.

    Pass the modal `projectKey`, `itemNumber`, `defaultTitle={itemTitle}` (from `AgentSidePanel`), `namespace={ns}`, `session={{id: sessionId, label: branch}}` and an `onOpened` that invalidates `agentSessionQueryKey(projectKey, itemNumber, ns)`.
  - **`OpenPullRequestModal`**:
    - with `session` set, it skips `useOpenableSessions` (`enabled: false`), renders no `Select` and sends `session.id`;
    - after a success it calls `onOpened` and `onClose` instead of navigating, when `onOpened` is given;
    - when `getErrorKey(err)` (`web/src/utils/apiError.ts:42`) is `pull_request_already_open` and `onOpened` is given, it treats the error as a success: `onOpened`, then `onClose`;
    - with no `session` and no `onOpened`, it behaves exactly as today;
    - it keeps `dismissable={!opening}`.
  - **Locales.** Add the four keys to `en.json` and translate them in all nine other locales.

- [ ] **Step 4: Run the unit tests, lint and typecheck**

Run: `cd web && npx vitest run && npm run lint && npm run typecheck`
Expected: PASS, including the `i18n completeness` suite.

- [ ] **Step 5: Commit**

```bash
git add web/src/api/agentSessions.ts web/src/api/pullRequests.ts web/src/hooks/usePullRequests.ts web/src/components/pullRequests/OpenPullRequestModal.tsx web/src/utils/agentPullRequest.ts web/src/utils/agentPullRequest.test.ts web/src/utils/agentPanel.ts web/src/utils/agentPanel.test.ts web/src/components/agent/AgentWhereabouts.tsx web/src/components/agent/AgentSessionPane.tsx web/src/components/agent/AgentChanges.tsx web/src/components/agent/AgentSidePanel.tsx web/src/pages/AgentWorkspacePage.tsx web/src/i18n/*.json
git commit -m "[ADEVT-1140] Agents workspace: open the session's pull request from Changes, and show it"
```

### Task 6: E2E — open from the Changes tab, then see it in the header

**Files:**
- Create: `test/e2e/tests/workitems/agents-workspace-pull-request.spec.ts`

**Interfaces:**
- Consumes:
  - `setUpPullRequestItem` (`test/e2e/lib/loom.ts:505`), whose branch is `PULL_BRANCH` (`e2e/pull-work`), one commit ahead of main in the `pulls.git` mirror;
  - `startAgentAndWait`, `loomSessionId`, and `setStubWhereabouts(req, id, {head, ahead})` (`lib/loom.ts:306`);
  - `setStubDiff(req, id, {head, files, uncommitted})` (`:210`), which opens the side panel at xl;
  - the page `/user/agents/d/<KEY>-<n>` at a 1440x900 viewport, as `tests/workitems/agents-workspace-push.spec.ts` uses.

- [ ] **Step 1: Write the spec.** Model the setup on `tests/workitems/pull-requests.spec.ts:30-103` (`setUpStartedItem`) and the push spec's `withAgent`. Call `test.setTimeout(120_000)` for the mirror sync.
  - `open a pull request from the Changes tab`:
    1. Set the whereabouts to `{head: STUB_HEAD, ahead: 1}` and a one-file diff.
    2. Open the workspace page and the Changes tab, then click `getByRole('button', {name: 'Open pull request', exact: true})`.
    3. In `getByRole('dialog')`: there is no Session combobox (`getByLabel('Session', {exact: true})` has count 0), and the Title textbox is prefilled with the item title.
    4. Submit. The dialog closes and the URL is unchanged (still `/user/agents/...`).
    5. The header shows `getByRole('link', {name: 'Pull request #1', exact: true})` with an `href` ending `/pull-requests/<repo.id>/1`, and the Changes tab shows the same link where the button was.
  - `the Changes tab offers no Open while one is open`. Open one through the API (`openThroughApi`'s request shape: POST `/default/projects/<KEY>/pull-requests` with `{session_id, title, description}`), reload, and expect the button to have count 0 and the link to be visible. Arm `waitForResponse` on the agent-session GET before the absence assertion.

- [ ] **Step 2: Run the spec in a private Docker stack.** Follow `docs/claude/e2e-one-spec-docker.md`'s procedure, with the project `weaver-e2e-adevt1140` and the auth directory `/tmp/e2e-auth-adevt1140`.
  - Put the procedure in a script in a scratch directory outside the worktree, starting `#!/usr/bin/env bash`: this machine has no `/bin/bash`.
  - Pass `--workers=2` to the chromium run.
  - Get `npm run typecheck` green first, and run nothing with `npm ci` in the worktree during the build.

Run: `loom job run -d "E2E agents workspace pull request" --mem 4 -- <script>`
Expected: both tests pass. The stack is torn down with `down -v` at the end.

- [ ] **Step 3: Commit**

```bash
git add test/e2e/tests/workitems/agents-workspace-pull-request.spec.ts
git commit -m "[ADEVT-1140] E2E: open the session's pull request from the Agents workspace"
```

### Final gate

- [ ] Run `make test` (`test-api`, `test-mcp`, `test-web`, `lint-docs`, `lint-ci`) through loom, with `GOFLAGS=-p=2 --mem 4`. Expected: PASS.
- [ ] Run `make lint-docs` on its own if `mcp/CLAUDE.md` changed its byte headroom. Expected: PASS.
- [ ] Run the full E2E suite: `loom job run -d "E2E full" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`. Expected: PASS, or only failures that also fail on `main`, each named in the final report.
