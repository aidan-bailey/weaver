---
status: approved
date: 2026-11-30
---

# Loom agent sessions on work items (v1)

A member clicks **Start agent** on a work item. Weaver starts a [loom](https://github.com/aidan-bailey/loom)
session in the loom workspace mapped to one of the item's repositories. Its prompt carries the item's
display ID, title and description, and the agent has Weaver's MCP server with a key minted for this
session alone. An **Agent** tab on the item shows the session's state and conversation, and lets members
answer the agent's questions and reply, using components ported from loom's web app.

Loom and Weaver run on the same machine. This spec covers both sides: section 1 is the API loom adds,
which is built and specified in loom's own repository; the rest is Weaver.

## Decisions

| Topic | Decision |
|---|---|
| Direction | Weaver pushes: the button calls loom's create endpoint. Loom's issue watcher is GitHub-only, with no tracker interface, and is not used. |
| Transport | Loom's `/api/v1` handlers served on a new **integration listener** that takes a bearer token. Not the daemon's unix socket (internal protocol; a newer daemon refuses an older client), not the phone app's listener (device cookie, Origin guard, loopback only). |
| Topology | Same machine. The API and worker containers reach loom at `host.docker.internal` (`extra_hosts: host-gateway`); `make dev` reaches `127.0.0.1`. `LOOM_URL` covers both. |
| State | Relay on demand plus a 30 s periodic sync. Loom's per-session streams later replace the polling, behind one frontend hook. |
| Repo → workspace | Mapped by hand: `source_repositories.loom_workspace` holds a loom workspace **name**. Loom's workspace IDs hash the config dir and hold only while loom serves the workspace, and loom exposes no git remote to match on. |
| Agent identity | A bot: an ordinary Weaver user, named by `LOOM_AGENT_USER`, that an admin creates and adds to projects as a member. |
| Credentials | One read+write key per session, minted for the bot with a 30-day backstop expiry, sent to loom in the create request's `mcp_servers`. Loom writes it to a 0600 file and adds `--mcp-config`. Weaver revokes the key when the session ends. |
| Prompt | A fixed template embedded in the API, plus optional extra instructions typed in the Start dialog. |
| Sessions per item | At most one active session (partial unique index). |
| UI reuse | Loom's conversation components are copied into Weaver and rewired. Loom's pages send `frame-ancestors 'none'` and no CORS headers, and its UI is not a package. |
| Live updates | Polling, as everywhere in Weaver: 5 s while the Agent tab is open on a live session, 30 s for the header badge. |

Out of scope for v1: archiving chats into Weaver; killing the session when the item is completed or
cancelled; pause, resume and kill from Weaver; flow tracking; per-session streams; the diff view, the
terminal and subagent drill-down; per-project prompt templates; choosing model, effort, permission mode
or account at start (the loom workspace's defaults apply); more than one session per item; the agent
changing the item's status or fields; project- or tool-scoped keys; key rotation past 30 days; loom on
another machine; loom pulling work from Weaver. Section 11 lists how each later item builds on v1.

## 1. Loom's integration API (prerequisite, loom repository)

Built first, with its own spec and plan in loom's repository. Weaver depends on exactly this contract.

**Listener.** Off by default; enabled with a command such as `loom integration enable --listen <addr>`,
kept apart from the phone app's listener. It authenticates only `Authorization: Bearer <token>`: no
cookie and no Origin check, since a browser never attaches a bearer token on its own. It may bind a
non-loopback address (for example the Docker bridge, `172.17.0.1:7421`) as well as `127.0.0.1`; loom
warns when it is not loopback. Plain HTTP; the traffic stays on the machine.

**Tokens.** `loom integration token add|list|revoke <name>`. A token is shown once and stored as a hash,
as device tokens are. A missing or unknown token is 401.

**Routes.** The existing handlers and JSON, so `/api/v1`'s append-only rule (`internal/web/api.fields`)
covers them:

| Route | | |
|---|---|---|
| `GET /api/v1/workspaces` | new | The registered workspaces: `[{name, label}]`. |
| `POST /api/v1/sessions` | extended | `workspace` may be a registered workspace **name**, resolved and loaded as `loom session -w <name>` does. New optional `mcp_servers`: `{<name>: {command, args?, env?}}`. Answers 201 `{id, notices}` as today. |
| `GET /api/v1/sessions/{id}` | new | The `Session` object the stream carries (`status`, `group`, `verdict`, `wait`, `asks`, `last_message`, `title`, `branch`, …). |
| `GET /api/v1/sessions/{id}/turns` | existing | Pages of turns (`before`, `after`, `conversation`). |
| `POST /api/v1/sessions/{id}/send` | existing | `{text}`. |
| `POST /api/v1/sessions/{id}/asks/{ask}/answer` | existing | `AnswerBody`. |
| `POST /api/v1/sessions/{id}/pause`, `/resume`, `/kill` | existing | Exposed now; Weaver uses them later. |

An unknown session is 404.

**`mcp_servers`.** Loom writes the map as an MCP config file, mode 0600, in the session's state dir, and
appends `--mcp-config <file>` to the Claude command. Loom's own `--settings` hooks are untouched (a
program that passes its own `--settings` loses loom's status hooks, so the config must not travel that
way). The file is deleted when the session is killed. Loom never logs the map.

**Loom-side tests.** Bearer auth and 401; a non-loopback bind allowed on the integration listener and
still refused on the phone listener; `GET /sessions/{id}` and `GET /workspaces`; create by workspace
name; the `mcp_servers` file (mode, flag, deletion on kill); `api.fields` updated.

**Later.** `GET /api/v1/sessions/{id}/stream`: SSE of that one session's record and turn changes.

## 2. Configuration

Read from env by both the server and the worker, in `api/internal/config/loom.go`, as
`config/github_app.go` does for the GitHub App:

| Env var | Meaning |
|---|---|
| `LOOM_URL` | Base URL of loom's integration listener: `http://host.docker.internal:7421` in compose, `http://127.0.0.1:7421` under `make dev`. Setting it enables the integration. |
| `LOOM_TOKEN` / `LOOM_TOKEN_FILE` | Loom's integration token; exactly one. |
| `LOOM_AGENT_USER` | The bot user's email. |
| `LOOM_AGENT_WEAVER_URL` | Weaver's URL as the agent's MCP server on the host reaches it, for example `http://localhost:8080`; passed as `WEAVER_URL`. |
| `LOOM_AGENT_MCP_COMMAND` | The MCP server command on the loom host; default `weaver-mcp`. It must be on the loom daemon's `PATH`. |
| `LOOM_WEB_URL` | Optional: loom's web app origin, for an **Open in loom** link. |

None set: the integration is off (`nil` config). `LOOM_URL` without a token, `LOOM_AGENT_USER` or
`LOOM_AGENT_WEAVER_URL`, or any `LOOM_*` var without `LOOM_URL`, is a startup error. Both a token and
a token file is a startup error.

`docker-compose.yml` gives the `api` and `worker` services
`extra_hosts: ["host.docker.internal:host-gateway"]`, and `.env.template` lists the vars, commented out.

## 3. Data model

One migration (`make migrate-new name=create_loom_sessions`).

`source_repositories` gains `loom_workspace TEXT NULL`: the loom workspace name for the repository.

`loom_sessions`:

| Column | Type | |
|---|---|---|
| `id` | `UUID PK` | |
| `work_item_id` | `UUID NOT NULL` → `work_items` `ON DELETE CASCADE` | |
| `source_repository_id` | `UUID NULL` → `source_repositories` `ON DELETE SET NULL` | |
| `loom_workspace` | `TEXT NOT NULL` | Copied at start. |
| `loom_session_id` | `BIGINT NULL` | Loom's ID (53 bits, `core/ids.go`); null while starting. |
| `title` | `TEXT NOT NULL` | The loom title sent. |
| `started_by` | `UUID NULL` → `users` `ON DELETE SET NULL` | |
| `api_key_id` | `UUID NULL` → `api_keys` `ON DELETE SET NULL` | The minted key; null once revoked. |
| `status` | `TEXT NOT NULL` | `starting`, else loom's `SessionStatus` as last seen. |
| `session_group` | `TEXT NULL` | Loom's `group`: `needs_you`, `your_turn`, `working`, `paused`. |
| `verdict` | `TEXT NULL` | Loom's `verdict`: `needs_you`, `done`, `waiting`, `stopped`. |
| `wait_reason` | `TEXT NULL` | Loom's `wait.reason`. |
| `synced_at` | `TIMESTAMPTZ NULL` | |
| `sync_error` | `TEXT NULL` | An error key: `loom_unreachable` or `loom_unauthorized`. |
| `ended_at` | `TIMESTAMPTZ NULL` | Set once loom no longer has the session, or Weaver gave it up. |
| `created_at`, `updated_at` | `TIMESTAMPTZ NOT NULL` | UTC. |

`CREATE UNIQUE INDEX loom_sessions_active ON loom_sessions (work_item_id) WHERE ended_at IS NULL`.
Work items are soft-deleted (`deleted_at`), so the cascade fires only on a hard delete; section 5 ends a
deleted item's session.

## 4. Loom client: `api/internal/loom`

A `Client` interface and an HTTP implementation, built from the config, with a 15 s timeout (60 s for
create, which returns once the session runs). The base URL is the config's, so E2E points it at a stub.

| Method | Calls | Returns |
|---|---|---|
| `Workspaces(ctx)` | `GET /workspaces` | `[]Workspace{Name, Label}` |
| `Create(ctx, CreateRequest)` | `POST /sessions` | loom session ID |
| `Session(ctx, id)` | `GET /sessions/{id}` | the raw JSON, and the parsed `status`, `group`, `verdict`, `wait.reason` |
| `Turns(ctx, id, query)` | `GET /sessions/{id}/turns` | the raw JSON |
| `Send(ctx, id, body)` | `POST /sessions/{id}/send` | — |
| `Answer(ctx, id, ask, body)` | `POST /sessions/{id}/asks/{ask}/answer` | — |
| `Kill(ctx, id)` | `POST /sessions/{id}/kill` | — (v1 uses it only to undo a failed start) |

`CreateRequest` is `{Workspace, Title, Prompt, MCPServers}`. Relayed bodies and answers stay raw JSON, so
Weaver never reshapes loom's types.

Errors: `ErrUnreachable` (dial failure, timeout, 5xx), `ErrUnauthorized` (401), `ErrNotFound` (404), and
`*RejectedError{Status, Message}` for 400 and 409, carrying loom's error text. The client never logs a
request body or the token.

## 5. Service: `AgentSessionService` (`api/internal/service/agent_session.go`)

### Start

`Start(ctx, info, projectKey, itemNumber, {SourceRepositoryID?, Instructions?})`, for owners, admins and
members of the project:

1. Check: the integration is on; the repository is linked to the item (when omitted, the item's single
   linked repository that has a `loom_workspace`); it has a `loom_workspace`; the bot user exists, is
   active, and is an owner, admin or member of the project; `Instructions` is at most 8 KiB.
2. Insert the row with `status = 'starting'`. A unique violation on `loom_sessions_active` is
   `agent_session_active`.
3. Mint the key: `AuthService.CreateAPIKey(ctx, botID, "loom "+displayID, ["read","write"], now+30d)`,
   and store its `api_key_id` on the row at once, so a later failure or a crash can still revoke it. A
   session that outlives the 30 days loses Weaver access.
4. Render the title and prompt; call `Create` with `mcp_servers`:
   `{"weaver": {"command": LOOM_AGENT_MCP_COMMAND, "env": {"WEAVER_URL": LOOM_AGENT_WEAVER_URL,
   "WEAVER_API_KEY": <key>, "WEAVER_NAMESPACE": <item's namespace slug>}}}`.
5. Store `loom_session_id` on the row. Create answers only the ID, so `status` stays `starting` until
   the next `Get` or sync reads loom's.

On failure: after 2, delete the row; after 3, also revoke the key (`AuthService.DeleteAPIKey`); if 5
fails after loom created the session, also kill it through `Kill` (best effort, logged).

### Title

`[<display ID>] <item title>`, cut to loom's `MaxTitleWidth` of 32 display columns (East Asian wide
runes count 2) with a trailing `…`. The display ID leads, so a cut never reaches it, and titles stay
unique within a loom workspace.

### Prompt

`api/internal/service/agent_prompt.tmpl`, embedded with `embed` and rendered with `text/template`:

- The item: display ID, title, type, its Weaver URL, the repository's `full_name` and default branch, and
  the description.
- How to work: read the item and its latest comments with the `weaver` MCP (`get_work_item`,
  `list_comments`) first; comment on the item with a short plan when starting and with a summary, the
  branch and any PR when finished; ask questions in the session; prefix every commit with
  `[<display ID>]`; never change the item's status, assignee or fields.
- The extra instructions, under their own heading, when given.

The rendered prompt stays within loom's 64 KiB: only the description is cut, with a line telling the
agent to read the full text with `get_work_item` (the rest, with instructions capped at 8 KiB, always
fits).

### Relay

`Get`, `Turns`, `Send` and `Answer` resolve the item's active session (else the latest ended one, for
`Get`). Reads need owner, admin, member or viewer; `Send` and `Answer` need owner, admin or member. The
customer role sees no agent session.

- `Get` returns the row and, for an active row, loom's session JSON, also updating the row's `status`,
  `session_group`, `verdict` and `wait_reason`. Loom unreachable or unauthorized: the row with
  `loom: null` and `loom_error`, so the tab shows the last known state. `ErrNotFound`: `end` the row and
  return it with `loom: null`.
- `ErrNotFound` from loom on `Turns`, `Send` or `Answer`: `end` the row and answer `agent_session_gone`.
- `Turns` passes `before`, `after` and `conversation` through; never `agent`.

### Ending

`end(row)` sets `ended_at` and revokes the key, idempotently. `EndForItem` is called by
`WorkItemService.Delete`; the loom session keeps running, without Weaver access.

## 6. Worker: `loom.sync`

A `PeriodicTask` every 30 s, registered in `api/cmd/worker/main.go` when the integration is on. For
each row with `ended_at IS NULL`:

- `loom_session_id` set: `Session` → update `status`, `session_group`, `verdict`, `wait_reason`,
  `synced_at`, clear `sync_error`. `ErrNotFound` → `end`. `ErrUnreachable` / `ErrUnauthorized` → set
  `sync_error`, keep the rest.
- `loom_session_id` null and `created_at` over 5 minutes ago (a server that died mid-start) → `end`,
  which revokes the key if step 3 stored one. Any loom session it created runs on without Weaver access.

## 7. API

Under `/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session` (`handler.PathAgentSession`):

| Method | Path | Roles | |
|---|---|---|---|
| `GET` | `/` | owner, admin, member, viewer | `{session, loom, loom_error?}`; 404 `agent_session_not_found` when the item never had one |
| `POST` | `/` | owner, admin, member | Start: `{source_repository_id?, instructions?}` → 201 `{session}` |
| `GET` | `/turns` | owner, admin, member, viewer | Loom's `Turns` JSON |
| `POST` | `/send` | owner, admin, member | `{text}` |
| `POST` | `/asks/{ask}/answer` | owner, admin, member | Loom's `AnswerBody` |

Also:

- `GET /namespaces/{slug}/loom/workspaces` (namespace owners and admins): loom's workspaces, for the repo
  settings dropdown.
- `PATCH /namespaces/{slug}/repositories/{repoId}` accepts `loom_workspace` (string, or null to clear).
- `GET /settings/public` gains `loom_enabled`.
- `GET /admin/loom` (`middleware.RequireAdmin`): `{configured, reachable, agent_user: {email, found,
  active}, error?}`.

All additive; nothing existing changes shape.

### New error keys

| Key | Status | When |
|---|---|---|
| `loom_not_configured` | 503 | The integration is off. |
| `loom_unreachable` | 503 | `ErrUnreachable`. Also a `sync_error` value, so never renamed. |
| `loom_unauthorized` | 503 | `ErrUnauthorized`. Also a `sync_error` value, so never renamed. |
| `loom_rejected` | 400 / 409 | Loom refused a create or send; `params.message` is loom's text. |
| `agent_session_not_found` | 404 | The item has no session. |
| `agent_session_gone` | 404 | Loom no longer has the session. |
| `agent_session_active` | 409 | Start while a session is active. |
| `agent_session_ask_closed` | 409 | Loom refused an answer (another answered it first, or the ask closed); `params.message`. |
| `agent_repo_not_linked` | 422 | The repository is not linked to the item, or none was given and the item has no single candidate. |
| `agent_repo_no_workspace` | 422 | The repository has no `loom_workspace`. |
| `agent_instructions_too_long` | 400 | `instructions` over 8 KiB. |
| `agent_user_missing` | 409 | The bot user does not exist or is inactive. |
| `agent_user_not_member` | 409 | The bot is not an owner, admin or member of the project. |

## 8. Frontend

Shown only when `loom_enabled`.

- **Header** (`WorkItemDetailPage.tsx`, desktop and mobile action clusters): `AgentButton`. No active
  session and a member role: **Start agent**, opening the Start dialog. An active session: a badge from
  `session_group` (working, needs you, your turn, paused; `verdict = done` shows done), or ended, or a
  sync-error badge; it opens the Agent tab.
- **Start dialog** (`<Modal>`): a repository select over the item's linked repositories, those without a
  loom workspace disabled with a hint, preselected when one qualifies; an optional instructions
  `<textarea>`; errors through `getLocalizedError`.
- **Agent tab**, beside the existing tabs: an empty state with Start; an active session's header
  (status, branch, **Open in loom** when `LOOM_WEB_URL` is set, linking to loom's session route, or the
  app's root if loom has none), the needs-you banner and asks, the conversation, the reply box; an ended
  session's last state with Start again. A `loom_error` shows a banner over the last known state.
- **Data**: `useAgentSession` (refetch 5 s while the tab is open on a live session, else 30 s), `useAgentTurns`
  (5 s while live), and mutations for start, send and answer that refetch on success and on
  `agent_session_ask_closed`. These hooks are the only seam a per-session stream replaces.
- **Ported components** in `web/src/components/agent/`, each headed
  `// Ported from loom internal/web/ui/src/<path> @ <commit>`: `TurnList`, `Markdown`, `Asks`, `NeedsYou`,
  `ReplyBox`, `Conversation`. Rewired to Weaver's `Button` and `Badge`, plain `<textarea>`, `<details>`
  for Base UI's collapsible, TanStack mutations with inline errors (Weaver has no toasts), component
  state for drafts (no zustand), scroll-to-bottom on new turns while keeping the position when paging
  back, and plain text for the subagent link. The loom types they use are copied into
  `web/src/api/loomTypes.ts` with the same header. No new npm dependencies.
- **Strings**: every string in `web/src/i18n/en.json` and every other locale file.
- **Repository settings** (`components/repositories/`): a **Loom workspace** select for namespace owners
  and admins, from `GET /namespaces/{slug}/loom/workspaces`.
- **Admin** (`SystemIntegrationsPage.tsx`): a read-only Loom card from `GET /admin/loom`.

## 9. Docs

- `docs/ARCHITECTURE.md`: a Loom integration section (the listener, the relay, the sync task, the
  minted keys).
- `README.md`: setup — enable loom's integration listener and add a token, create the bot user and add it
  to projects, install `weaver-mcp` on the host, set the env vars, map repositories to workspaces.
- `.env.template`: the `LOOM_*` vars, commented out.

## 10. Tests

At the entry points, with each package at 80% or more:

- **Loom client** against an `httptest` server: the bearer header, request and response shapes, and each
  error mapping in section 4.
- **Service**: start, with a rollback at each failure point (row deleted, key revoked, loom session
  killed); two starts racing on `loom_sessions_active`; the bot checks; the prompt against a golden file;
  title cuts with wide runes; the 64 KiB description cut; `ErrNotFound` ending the row; `EndForItem`.
- **Handlers**: each endpoint's roles (a viewer reads but cannot start, send or answer; a customer gets
  nothing), each error key, the API responses in the usual `data` envelope, and the relay passing
  loom's JSON through unchanged.
- **Sync task**: an update; `ErrNotFound` → ended and revoked; unreachable → `sync_error`; a stale
  `starting` row ended.
- **Config**: off, complete, and each partial set.
- **Migration**: up and down.
- **Vitest** (no DOM): the badge mapping, and the ported answer-body builders.
- **E2E** with a loom stub (`test/e2e/stubs/loom/server.mjs`), as `test/e2e/stubs/github/server.mjs`
  stubs GitHub: map a repository to a workspace, start an agent, see the conversation, answer an ask,
  reply; a viewer sees no Start button.

## 11. Later

| Item | Builds on |
|---|---|
| Per-session streams | Loom's `GET /sessions/{id}/stream`; `useAgentSession` and `useAgentTurns` switch from polling to an EventSource. |
| Archive chats | Before ending a session, page through `Turns` and store them (a table or an attachment). Kill removes the worktree, and loom's own chat archive has no API. |
| Kill on complete or cancel | A new event published on every status change into a done or cancelled category (`notification.status_change` publishes only when the item has an assignee other than the actor); a handler archives, kills through loom, and ends the row. |
| Pause, resume, kill | Loom's routes are already on the integration listener. |
| Flow progress | Loom's `GET /sessions/{id}/flow`. |
| The agent changing item fields | Project- or tool-scoped keys first. |
