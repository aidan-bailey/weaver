---
status: draft
date: 2026-12-02
---

# AI assistant panel (v1)

A docked panel on the right of every Weaver page, opened from a ✦ button in the top bar, where the
signed-in user chats with a general-purpose Weaver assistant. Behind it runs Claude Code in headless
mode, with Weaver's MCP server as its only tools, acting as that user. It knows which page the user is
on, reads freely, and asks in the panel before it changes anything. An admin switches it on as an
integration in System Settings → Integrations.

## Intent

The owner wants to work with Weaver's own data by talking to it ("summarise this board", "close this
and note it was fixed by the redirect change", "what's blocking this milestone") from wherever they are
in the app, without leaving the page. It does not do coding work, needs no repository, and is entirely
separate from the loom agent sessions on work items (`docs/superpowers/specs/2026-11-30-loom-integration-design.md`),
which stay as they are.

Today the instance has one user, the owner, who wants the assistant to run on their own Claude
subscription.

## Goals

- One assistant, reachable from every page inside the app shell, that keeps its conversation across
  page changes and reloads.
- It acts as the signed-in user, with exactly that user's Weaver permissions.
- It knows the page in view (namespace, project, item, board or list with filters, milestone, queue,
  saved search) and fetches details itself through MCP tools.
- Reads run at once; every create, update and delete waits for an Approve or Deny click in the panel,
  with "Approve all for this chat".
- Runs on the owner's Claude subscription, signed in through Anthropic's own flow, with Weaver never
  holding the credential.
- An admin switches it on and sees whether Claude Code is signed in, on the Integrations page.

## Non-goals (v1)

- An Anthropic API key mode, and opening the assistant to non-admin users (they come together; §7).
- Chat history: past conversations, titles, a list. v1 has one running conversation per user and a
  "New chat" button.
- Coding, files, shell, web access: every Claude Code built-in tool is off.
- Selected text, form drafts or screenshots as context.
- Slash commands, model or effort choice in the panel (Claude Code's defaults apply).
- Anything to do with loom.

## Anti-goals (failure even if it works)

- The assistant can see or do anything the signed-in user cannot.
- A change lands without the user's click (outside "Approve all for this chat").
- Weaver stores, receives or relays a Claude.ai credential or sign-in code.
- The owner's subscription serves another person's chats.
- A user's Weaver key outlives the chat process it was minted for.

## Constraints

- **Anthropic's terms** (Claude Code legal and compliance page; Agent SDK overview). Third-party apps
  may not offer Claude.ai login, may not collect, store or intermediate Claude.ai credentials, and may
  not route requests through a Free/Pro/Max plan on behalf of their users; products built on the Agent
  SDK must use API keys. Hence: Claude Code CLI (not the Agent SDK), signed in by the operator in the
  container through Anthropic's flow, admins only.
- Claude Code headless flags this design relies on (CLI reference): `-p`, `--input-format stream-json`,
  `--output-format stream-json` (with `--verbose`), `--tools ""` (built-ins off), `--strict-mcp-config`,
  `--mcp-config`, `--allowedTools` / `--disallowedTools`, `--permission-prompt-tool mcp__<server>__<tool>`
  (v2.1.199+), `--resume <session-id>`, `--append-system-prompt`, and `claude auth status` for sign-in
  state.
- Repo rules (root `CLAUDE.md`): times in UTC; no breaking API changes; test at the entry point the
  client hits; 80% package coverage; toolchain versions only through `mise.toml`; a new string in every
  locale (`web/src/i18n/*.json`).

## Approaches

Considered:

| | Approach | Trade-off |
|---|---|---|
| **Chosen** | **Separate `assistant` container** running the `claude` CLI, driven by a small Go runner; the API is the only door. | One more image to build and release. The API image stays free of Node, an API restart does not cut off a reply, and Claude Code never shares a container with the API's database password and encryption keys. |
| Rejected | Spawn `claude` inside the API container. | Fewer moving parts, but every install's API image carries Node, a deploy kills replies in progress, and the agent sits beside the API's secrets. |
| Rejected | Agent SDK (TypeScript) sidecar. | Cleaner approval callback and typed messages, but the SDK's terms require API-key auth, and the owner wants their subscription. |
| Rejected (UI) | A real terminal (xterm.js over a pty) showing the Claude Code TUI. | Cramped in a side panel, unlike Weaver, item links can't navigate in-app, and page context has to be typed. The owner chose a Weaver-styled chat. |
| Rejected (UI) | An overlay panel. | Covers the item sidebar and the board's last columns while the user says "update this". Kept only as the narrow-screen fallback. |

## Decisions

| Topic | Decision |
|---|---|
| Panel | Docked right column (~420 px) that narrows the page; overlay with a shadow below 1024 px viewport width. Open state persists across navigation and reload (a user preference). ✦ button in the top bar of `AppShell`, plus a keyboard shortcut registered through `KeyboardShortcutContext`. |
| Rendering | Weaver-styled chat: user and assistant bubbles, markdown (reuse or adapt `web/src/components/agent/LoomMarkdown.tsx`), compact tool cards ("✓ get_work_item TF-141"), approval cards. Same-origin links navigate in-app. Assistant text streams in. |
| Who sees it | System admins only (`global_role = admin`), and only while the integration is on and the runner is configured. Non-admins never see the button, and the API refuses them (403). |
| Identity in Weaver | Acts as the signed-in user: the API mints a read+write API key for that user when it starts a chat process and revokes it when the process ends. |
| Claude sign-in | The operator signs Claude Code in inside the `assistant` container (`docker compose exec assistant claude auth login`, or `/login` in `claude`), or sets `CLAUDE_CODE_OAUTH_TOKEN` (from `claude setup-token`) in `.env`. Credentials live in the container's volume or env. Weaver has no field, endpoint or table for them. |
| Tools | `--tools ""`, `--strict-mcp-config`, `--mcp-config` loading `weaver-mcp` (as server `weaver`) and the runner's approval server (as `assistant`); `--disallowedTools` for `mcp__weaver__login`, `mcp__weaver__logout`. |
| Approvals | `--allowedTools` lists Weaver's read-only tools; every other Weaver tool goes to `--permission-prompt-tool mcp__assistant__approve`, which blocks until the panel answers. "Approve all for this chat" makes the runner answer allow for the rest of that `claude` process's life: it lives in runner memory and resets on idle stop, crash, runner restart and New chat, so a resumed chat asks again *(owner's decision)*. |
| Conversations | One running conversation per user. Its Claude session ID and its display transcript are stored in Weaver's database. "New chat" clears both and starts fresh. |
| Page context | The frontend sends a structured context object with each message; the API turns it into a short preamble prepended to the user turn. The transcript shows the user's text, not the preamble. A chip above the input shows the context, with × to drop it for that message. |
| Transport | Browser ⇄ API: REST for sending and answering, SSE (as `api/internal/handler/search.go` already does) for the live stream. API ⇄ runner: HTTP on the Compose network with a shared bearer token. |
| Enable switch | Env says *where* the runner is (`ASSISTANT_URL`, `ASSISTANT_TOKEN`); a system setting says whether it is *on* (`assistant_enabled`). Both are needed. |

## 1. The `assistant` service

A new Compose service, `assistant`, under a Compose profile (`assistant`) so installs that don't use it
don't run it. It is on the Compose network only, never on a host port.

**Image** (`docker/Dockerfile.assistant`): a Go build stage builds the runner and `weaver-mcp` (from
`mcp/`); the final stage is a Node base with the `claude` CLI installed at a pinned version, a non-root
user, and a volume for that user's Claude config dir (so a `/login` survives restarts). The Node and
Claude Code versions are pinned in `mise.toml` and checked by `scripts/check-toolchain.sh`, like every
other toolchain pin. The image is built and published by CI beside the others.

**The runner** (a new Go binary; its location — a `cmd/` under `api/` or its own module — is the
builder's call, following how `mcp/` is laid out if it becomes a module). It:

- Serves an internal HTTP API to the Weaver API, authenticated by `ASSISTANT_TOKEN`:
  - `GET /status` → Claude Code version and sign-in state (from `claude auth status`), and whether it
    is reachable at all.
  - `POST /conversations/{user}/turns` → send one user turn (text with preamble already applied, plus
    the Weaver key and the Claude session ID to resume, if any). Starts the user's `claude` process if
    none is running.
  - `GET /conversations/{user}/events` → a stream of that conversation's events (below).
  - `POST /conversations/{user}/approvals/{id}` → allow or deny, optionally "for the rest of this chat".
  - `DELETE /conversations/{user}` → stop the process (New chat, or disable).
- Keeps at most one `claude` process per user, started with the flags in Decisions, the user's Weaver
  key and `WEAVER_URL` (the API on the Compose network) in `weaver-mcp`'s env, and `--resume` when a
  session ID is given. Multi-turn input goes in over `stream-json` stdin.
- Stops a process after an idle timeout (15 min, builder may tune), and reports the exit so the API
  revokes the key. The next turn resumes from the stored session ID.
- Provides the approval MCP server: the runner binary run in a stdio MCP mode (`assistant mcp-approve`
  or similar) that Claude Code loads as server `assistant`; its `approve` tool calls back to the runner
  over a local socket, the runner emits an `approval_requested` event and waits for the answer.
- Normalises Claude Code's `stream-json` output into its own small event set, so the API and frontend
  never depend on Claude Code's internal message shapes beyond the runner:
  `session` (Claude session ID), `text_delta`, `text_done`, `tool_started`, `tool_finished` (name,
  short args summary, ok/error), `approval_requested` (id, tool, human summary of the change),
  `approval_resolved`, `turn_done`, `error` (with a code: `not_signed_in`, `usage_limit`,
  `claude_crashed`, `mcp_unavailable`, …).

The runner holds no database connection and no Weaver secrets beyond the per-chat key it is handed.

**Event delivery and replay** *(builder-check settlement)*. Every event carries a per-conversation
sequence number. The runner keeps the events of the current turn plus the last finished turn in memory
and serves `GET /conversations/{user}/events?after=<seq>` from that buffer, then live. `GET /conversations`
lists the users with a live process and their latest sequence number.

**Approval timeout** *(builder-check settlement)*. An unanswered approval fails closed: after 10 minutes
the runner answers deny with the reason "no answer from the user", emits `approval_resolved` (outcome
`timed_out`), and the model sees a denial. The idle timer does not run while an approval is pending.

**Gating fallback** *(builder-check settlement)*. The plan's first task is a spike against the pinned
`claude` CLI confirming, in `-p` multi-turn stream-json mode, that `--tools ""` leaves no built-ins,
`--strict-mcp-config` loads nothing else, and a non-allowlisted MCP tool goes to the prompt tool and
waits. If any of these fails, the gate moves into the runner instead: the runner launches `weaver-mcp`
behind its own MCP proxy (`assistant` server) that exposes the same tools and itself requests approval
for non-read tools before forwarding. Same events, same UI; the build stops and asks only if neither
works.

## 2. API

**Config** (`api/internal/config/`, beside `loom.go`): `ASSISTANT_URL` and `ASSISTANT_TOKEN` (or
`ASSISTANT_TOKEN_FILE`), validated together like `LoadLoom`. Unset means the feature is unavailable.

**System setting** `assistant_enabled` (bool, admin-set). `GET /api/v1/settings/public` gains
`assistant_available` (env configured **and** setting on), as it does `loom_enabled`.

**Tables** (one migration):

- `assistant_conversations`: `user_id` (PK, FK users), `claude_session_id` (nullable), `api_key_id`
  (nullable, the live process's key), `created_at`, `updated_at`.
- `assistant_messages`: `id` (UUIDv7), `user_id`, `role` (`user` | `assistant` | `tool` | `approval` |
  `error`), `content` (JSONB: text, tool name and summary, approval summary and outcome),
  `created_at`. The display transcript, in Weaver's own format. New chat deletes the user's rows.

**Endpoints** (all require a system admin and `assistant_available`; non-admins get 403, unavailable
gets 409 `assistant_unavailable`):

| Method & path | Does |
|---|---|
| `GET /api/v1/assistant/status` | Runner reachable, Claude signed in, version. Also used by the Integrations card. |
| `GET /api/v1/assistant/conversation` | The stored transcript (cursor-paginated, newest last) and whether a turn is in flight. |
| `POST /api/v1/assistant/conversation/messages` | `{ text, context? }` → applies the preamble, mints the key if no live process, forwards to the runner, stores the user message. 409 while a turn is in flight. |
| `GET /api/v1/assistant/conversation/stream` | SSE relaying the runner's events; the API also persists finished events into `assistant_messages`. |
| `POST /api/v1/assistant/conversation/approvals/{id}` | `{ allow: bool, for_chat?: bool }` → forwarded to the runner. |
| `DELETE /api/v1/assistant/conversation` | New chat: stop the process, revoke the key, clear session ID and transcript. |
| `PUT /api/v1/admin/settings/assistant_enabled` | Via the existing settings handler. Turning it off stops every process and revokes their keys. |

**Background consumer** *(builder-check settlement)*. Persistence and key revocation never depend on a
browser. While a user has a live process, the API runs one background goroutine that subscribes to the
runner's events for that user (from the last sequence number it stored), writes finished events
(`text_done`, `tool_finished`, `approval_requested`/`approval_resolved`, `error`) into
`assistant_messages`, and acts on process exit (revoke the key, clear `api_key_id`). Browser SSE
connections fan out from that consumer, not from separate runner subscriptions. On API startup it calls
the runner's `GET /conversations` and resumes a consumer for each live process after its stored
sequence number. `GET …/conversation` returns the stored transcript plus, for an in-flight turn, the
text streamed so far and the sequence number to open the SSE stream `after`, so a reload sees the
partial reply and continues it.

**Namespace** *(builder-check settlement)*. Each process starts with `WEAVER_NAMESPACE` set to the
namespace in the context of the turn that starts it. The preamble always names the page's namespace,
and the system prompt tells the model to call `set_namespace` when the page's namespace differs from
the one it last set, before reading or changing anything there. No process restart on navigation.

**Keys.** Minted through `AuthService.CreateAPIKey` for the user, named so the user can recognise it in
their API keys list (e.g. "AI assistant (automatic)"), permissions `read` + `write`, a short backstop
expiry (24 h), stored on `assistant_conversations.api_key_id` at once so a crash can still revoke it.
Revoked when the runner reports the process exited, on New chat, on disable, and by a worker sweep
that revokes the key on any `assistant_conversations` row whose `api_key_id` is set but whose user has
no live process in the runner's `GET /conversations` (same pattern as the loom sync task in
`api/internal/workers/`). Keys are identified only through `assistant_conversations.api_key_id`, never
by name *(builder-check settlement)*; minting a new key for a conversation revokes any key still on its
row first.

**Preamble.** A short block before the user's text, e.g.
`[Weaver page: namespace "acme", project TF, work item TF-141 (/acme/projects/TF/items/141)]`. Built
server-side from the structured context so the frontend can't inject arbitrary instructions in the
preamble's voice; unknown fields are dropped. For a saved search the context carries only its ID; the
API loads it (checking the user can see it) and writes its name and actual filters into the preamble,
and for a board or list it writes the active filters, phrased as the parameters `list_work_items`
takes, so the model can reproduce the view. No new MCP tools in v1 *(owner's decision)*.

**System prompt** (`--append-system-prompt`, an embedded template like `agent_prompt.tmpl`): it is
Weaver's assistant for {user name}; it works only through the Weaver tools; it should link work items
as markdown links to their Weaver URLs ({base URL}); the page preamble describes what the user is
looking at; it should ask before bulk changes and summarise what it changed.

## 3. Frontend

- **`AssistantPanel`** mounted in `AppShell` beside `<Outlet/>` as a flex sibling, so the page narrows
  when it is open; below 1024 px it renders as a fixed overlay with a shadow. Width ~420 px.
- **Header**: "✦ Assistant", New chat, close ×.
- **Transcript**: loaded from `GET …/conversation`, then live from the SSE stream (one EventSource,
  opened only while the panel is open). Assistant text renders as markdown; links to Weaver's origin
  use the router; tool cards are one line; approval cards show the summary with Approve, Deny and
  "Approve all for this chat", and collapse to their outcome once answered.
- **Context chip**: derived from the current route and search params by a pure helper (unit-tested
  with Vitest): namespace, `projectKey`, and the sub-route (item number, board or list with filters,
  milestone, queue, saved search, settings pages as just "project settings"). × drops it for the next
  message only.
- **Input**: multiline, Enter sends, Shift+Enter newline; disabled while a turn is in flight, with a
  Stop button only if the runner supports interrupting (builder's call; not required).
- **States**: integration off or unavailable → no ✦ button; Claude not signed in → panel shows the
  sign-in command for the admin; runner unreachable, usage limit, crash → an inline error row with
  Retry.
- **Integrations card** (`web/src/pages/SystemIntegrationsPage.tsx`, beside `LoomCard`): on/off
  switch, runner reachable, Claude Code signed in (with the exact `docker compose exec` command when
  not), version. Shows "not configured" when `ASSISTANT_URL` is unset.
- Every new string in every locale file.

## 4. Docs and setup

- `README.md` / `MANUAL_INSTALL.md`: enable the `assistant` profile, set `ASSISTANT_TOKEN`, sign Claude
  Code in, flip the switch; the note that subscription use is for the admin's own use only.
- `docs/ARCHITECTURE.md`: an "AI assistant" section beside "Loom agent sessions".
- `.env.template`: the new variables, commented.

## 5. Testing

- Runner: Go tests against a fake `claude` executable (a script emitting recorded `stream-json`
  lines, and calling the approval tool) covering a plain turn, a tool call, an approval allow, deny
  and approve-all, resume, idle stop, crash, and not-signed-in.
- API: handler tests through chi with an `httptest` runner: admin-only, unavailable, in-flight 409,
  preamble building and field dropping, key minting and revocation on every path, New chat, disable.
- Frontend: Vitest for the route → context helper and the event → transcript reducer.
- E2E: a runner stub (like `test/e2e/stubs/loom/server.mjs`) behind the API: open the panel, send a
  message on an item page and see the stub received the item context, approve a change, New chat,
  and a non-admin never sees the button.

## 6. Left to the builder

- Where the runner's code lives (a binary under `api/cmd/` or its own module) and its package layout.
- The exact read-only tool list for `--allowedTools` (from `mcp/tools.go`; `download_attachment`
  writes into the runner's filesystem — decide whether it is a read).
- The keyboard shortcut, the panel's exact width, and whether the panel can be resized.
- Whether assistant text streams token by token (`--include-partial-messages`) or per message.
- The idle timeout and the key's backstop expiry within the bounds above.
- Interrupt/Stop support.

## 7. Later

| Item | Builds on |
|---|---|
| API-key mode and non-admin users | A key entered in the Integrations card (encrypted like the SMTP password), passed to the runner as `ANTHROPIC_API_KEY`; the admin-only gate becomes "everyone" or a user list. |
| Chat history | `assistant_conversations` gains an `id` and stops being one per user; `assistant_messages` keys on it. |
| Selected text as context | A field in the context object. |
| Saved-search and board MCP tools | `mcp/` read tools; the preamble expansion stays as the page context. |
| Per-user own key | A user preference holding their key, used instead of the instance's. |
