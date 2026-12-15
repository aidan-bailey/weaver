# Open a pull request from an agent session — design

ADEVT-1140, a sub-item of ADEVT-1126 (Weaver: pull requests). Written 2026-12-15. It builds on ADEVT-1139 (`docs/superpowers/specs/2026-12-15-pull-requests-design.md`), which made the pull request entity, its API and pages, and the item's Open dialog.

## Intent

Today an agent's finished work reaches its item as free text: the prompt says to finish with "a summary, your branch and any pull request" (`api/internal/service/agent_prompt.tmpl`). ADEVT-1126 makes Weaver's own pull request the record and the review of a session's work. This item gives a session two ways to get one, and shows it where the session is watched:

1. **The agent opens its own** through an MCP tool, when it finishes implementing.
2. **A person opens one** from the Agents workspace, for a session that didn't.

**When a pull request opens (decided by Aidan).** The session opens its own pull request at the end of implementation: after its last commit and before its summary.
- A session that only triages, designs, plans or answers a question opens none.
- The agent judges from its own work whether it has finished implementing.
- A session paused for an approval hasn't finished.

## Goals

- Have the prompt tell the agent to open a pull request with the tool when it finishes implementing, and to name it in its summary.
- Give the agent an MCP tool that opens a pull request for its own session's branch, with a title and description it writes.
- From the Agents workspace's Changes tab, open a pull request for the session's branch, with the session already chosen.
- Show the session's pull request in the Agents workspace, beside loom's "GitHub PR #N".

## Non-goals

- Review (ADEVT-1145), merge (ADEVT-1141), and continuing a pull request whose session closed (ADEVT-1144).
- Branches without a session, and GitHub pull requests (ADEVT-1126's Out of scope).
- Any change to transition actions, including a new action type. See Approaches.
- A safety net for an agent that forgets, such as the close-time wrap-up asking for a pull request. The Changes tab's button covers that case.
- Showing pull requests on the earlier-sessions list (`AgentArchives`). It keeps showing loom's GitHub PR only.

## Anti-goals

- **The agent must never open a pull request for any branch but its own.** The tool takes no session, item or branch argument, and the server picks the session from the calling key.
- **Never open a second pull request for a session that has one open.** The tool and the Changes tab both show the open one instead.
- **Never hard-code a status name.** Workflows are user-defined. The trigger is a configured transition action, never a check for a status called "Review".

## Approaches

The question was when a pull request opens. Aidan settled it in this session, changing his mind once:

- **The agent opens its own at the end of implementation (chosen).** The prompt says so, and the agent writes a title and a description of what changed and how it was tested, which is what makes the pull request worth reviewing.
  - The pull request exists as soon as the work is done, with nothing for a person to do.
  - The costs: it rests on the agent following its prompt, and on the agent judging that it has finished implementing. A session that forgets is covered by the Changes tab's button.
- **The Implementing → Review move, through a `prompt_session` action with the `reuse` policy (chosen first, then replaced).** It is the person's signal that the work is ready. But the pull request waits on a status move and on the agent's next turn, it fails once the session has ended, and it needs workflow configuration.
- **The Review move, through a new `open_pull_request` action type that opens it in Weaver.** It is immediate and works after the session has ended. But the description is empty because nothing wrote one, and the admin form, `promptGrammarSentence` (`mcp/workflow_actions.go`), `web/src/utils/transitionActions.ts` and the unattended-run classification would all change.
- **Only when asked.** It opens no stray pull requests, but most work keeps arriving as free text.

## Design

### 1. API: open a pull request for the calling key's session

**Route.** `POST /api/v1/user/agent-pull-request`, in the `/user/` group of `api/cmd/server/main.go`, beside `GET /user/agent-env`. Body: `{"title": "...", "description": "..."}`.

**Who may call it.** Only a user API key that an active loom session holds, found by `loom_sessions.api_key_id` as `AgentEnvRepository.SessionByAPIKey` finds it (`api/internal/repository/agent_env.go`). Anything else gets the keyed 404 `agent_env_session_not_found`, worded "this key doesn't belong to a running agent session". That covers a login, a system key, another user's key and a key whose session has ended. The key already has a translation.

**Permission.** No new rule. A session can't start unless the agent bot is an owner, admin or member of the project (`resolveAgentUser`, `api/internal/service/agent_session.go`). So the bot passes `PullRequestService`'s write check like any member. If the bot has since lost its role, the call gets the same answer as any non-member.

**Author.** The bot, whose key made the call (my call). It is truthful, since the agent opened it. The pull request page already shows the session, and through it who started it. It also keeps a later "can't approve your own pull request" rule from locking out the person who started the session.

**Service.** `PullRequestService` gains a method that opens for the caller's own session, sharing every check `Open` makes:
- the session's item belongs to the project;
- the session has a branch;
- the repository is assigned to the project;
- the base is known;
- the branch isn't already on the base.

`Open` resolves the project from a key in the URL, but this route has none. Factor `Open`'s body into a step that takes an already-resolved project and session. `Open` and the new method both call it.

**Finding the session (my call).** `PullRequestService` gets the session itself, through a new consumer-side interface in `service` with one method: the active session that holds a key ID. The handler only passes the auth info, per `api/CLAUDE.md`'s layering rule, and doesn't call `AgentEnvService` first. The query is `SessionByAPIKey`'s (`api/internal/repository/agent_env.go`): by `api_key_id`, active session, live project. Reuse it, or add a sibling that returns the session row, whichever fits the repositories. A deleted project gets the same keyed 404 as an ended session.

**The role check (my call).** Split `access` into a step that resolves the project by key and a by-project check that keeps every branch it has today: a system key is refused, a system admin passes, members are checked by role. `Open`, `load` and the new method all use the by-project check.

**Already open.** The shared step keeps returning `pullRequestAlreadyOpen()`'s keyed 409, so the project route is unchanged. The new method recognizes that error, reads the session's open pull request with `OpenForSession`, and returns it unchanged with `already_open: true` and status 200. This also covers losing a race to `Create`'s unique index, which `Create` reports as `model.ErrAlreadyExists` and the shared step maps to the same 409. If the re-read finds none, because it was closed in between, the method returns the 409 as it is.

The pull request's title and description are left alone, because a person may have edited them. A session whose only pull requests are closed or merged gets a new one, as `Open` allows.

**Answer.** One response struct that embeds the project route's detail response (`toPullRequestResponse`, `api/internal/handler/pull_request.go`) and adds two fields. The MCP tool decodes these names, so they are a contract:
- `already_open` (bool);
- `url`, the pull request page's web link. Add `weburl.PullRequest(baseURL, namespaceSlug, projectKey, repoID, number)` beside `weburl.WorkItem` (`api/internal/weburl/weburl.go`), giving `{base}/{segment}/projects/{KEY}/pull-requests/{repoId}/{number}`, which `pullRequestPath` in `web/src/utils/pullRequests.ts` matches. `PullRequestDeps` gains `BaseURL` (`cfg.BaseURL`, as other services get it in `api/cmd/server/main.go`) and a namespace resolver for the project's slug: `ResolveNamespacesByIDs`, which `AgentSessionService.namespaceSlug` uses.

The detail already carries `head_commit`, the mirror's tip, and `session.head`, loom's last report of the branch head. The tool uses both.

**A branch the mirror hasn't caught up with.** Unchanged from `Open`. If the mirror lacks the branch, the pull request opens anyway with the session's head and asks for a sync. The pull request follows the branch as loom pushes and the mirror syncs. Opening early loses nothing.

### 2. MCP tool: `open_pull_request`

- **Registration.** In `mcp/toolset.json` first: kind `write`, sets `["agent"]` only. Keys in the other sets don't belong to a session, so the tool could only fail there. It is in no runner set, so `DecideUnattended` is unaffected. Follow `docs/claude/adding-an-mcp-tool.md`.
- **Parameters.** `title` (required) and `description` (Markdown). No reference argument: the target is the server's choice.
- **Single target.** `mcp/CLAUDE.md`'s rule on lists says `show_screen` is "the one deliberate exception". Change that rule to name `open_pull_request` as well, with the reason: one session, one branch, no target to list.
- **Description.** Within `maxDefinitionBytes` (`mcp/server_test.go`); shorten other descriptions if needed. It says the tool opens a pull request for this session's branch onto the repository's default branch, for use when the agent finishes implementing, or when asked. Commit everything first. The description should say what changed and how it was tested. If one is already open, the tool returns it unchanged.
- **Local check (my call).** Before the request, the tool reads the worktree's git state the way `mcp/agent_env.go` runs git: `git status --porcelain --untracked-files=no` and `git rev-parse HEAD`, bounded by a context. Failing to read either is not an error, and the tool says nothing about it.
- **Result text.** One of "Opened pull request #N: <title>" or "Pull request #N is already open (left unchanged): <title>", then:
  - the link;
  - the head the pull request shows;
  - if the local `HEAD` differs from the pull request's head: "Your branch is at <short>; the pull request shows it once loom pushes it and Weaver's mirror syncs";
  - if there are uncommitted tracked changes: "N files have uncommitted changes, which the pull request doesn't include: commit them".
- **Errors.** The API's keyed messages pass through as the tool's error text: no branch yet, already on base, no repository, base unknown, not a session's key.
- **Docs.** Do what `docs/claude/adding-an-mcp-tool.md` lists for a new tool: `docs/ARCHITECTURE.md`, the tool count in `README.md` and `RELEASE_NOTES.md`. If the new description overflows the size budget, the builder decides which other descriptions to shorten.
- **Deploy.** Update the host's `weaver-mcp` binary after merge. Loom runs that binary and no image build replaces it (`mcp/CLAUDE.md`).

### 3. The agent prompt

In `api/internal/service/agent_prompt.tmpl`, a new line in the "How to work" list comes just before the finish lines, so the agent opens the pull request before it writes its summary. It says, in words the builder may polish:

> When you finish implementing, commit everything, then open a pull request for your branch with open_pull_request: a short title, and a description of what changed and how you tested it. Open none when you changed no code: triage, a design or plan waiting for approval, or an answered question.

Both finish lines, the `PostOutput` branch and the other one, change "any pull request" to "your pull request, if you opened one". In the `PostOutput` branch the reply is the output Weaver posts, so the pull request must already be open when the agent replies, and the line order gives that. The prompt must name `open_pull_request` and keep both branches in step.

Update `api/internal/service/testdata/agent_prompt.golden` and the assertions in `agent_prompt_test.go` that check both lines. `TestPromptTools_AgentTextsNameAgentTools` passes once the tool is in the agent set.

### 4. The session's pull request in the Agents workspace

- **Data.** `AgentSessionView` (`api/internal/service/agent_session.go`) gains `PullRequest`, the session's pull request: its open one, else its newest of any state, else none. It is serialized as `pull_request: {repository_id, repository_name, number, state, title}` or `null`.
  - The view is what the workspace polls, so a pull request the agent opens shows on the next poll with no new query.
  - It needs one store read per view, by session ID. Add a store method for "open first, else newest" and check its query with `scripts/pg-scratch.sh`.
  - One helper fills it on every view the service returns, not only `Get`'s. `toAgentSessionViewResponse` serializes the Get, Start, Send and Close answers alike, so a view that skipped the read would claim "no pull request". Row lists such as `ListMine`, the rail and the feed don't carry it.
  - For an item whose latest session has ended, the view shows that session's pull request. That is intended.
  - A failed read is logged and leaves `pull_request` null, so the view never fails over it.
  - `AgentSessionService` reaches the store through a consumer-side interface, per `api/CLAUDE.md`.
- **Header.** In `AgentSessionPane`, beside `AgentPR` ("GitHub PR #N"), add a link reading "Pull request #N" to the pull request page (`pullRequestPath`). A closed or merged one reads "Pull request #N (closed)" or "(merged)". All strings go in `en.json` and every locale.

### 5. "Open pull request" on the Changes tab

- **Where.** In `AgentChanges`, beside Land, in both places Land renders: the legacy-push row and the push-status row.
- **When it is offered.**
  - The person can manage the session: `canManage && roleKnown`, as Land requires.
  - The session isn't closing.
  - The session has a branch.
  - The view's `pull_request` is null or not `open`.
  - Loom reports commits ahead (`facts.ahead > 0`). If `ahead` is unknown (null), the button still shows, and the server's "already on base" answers.
- **Once one is open.** The button becomes a link to it, "Pull request #N".
- **The dialog.** Reuse `OpenPullRequestModal` with the session fixed: a new optional prop hides the session picker, sends that session's ID, and doesn't run the `OpenableSessions` query. The title is prefilled with the item's title, as the item's dialog does, and the description starts empty.
  - In the workspace, a successful open closes the dialog and stays put instead of going to the pull request page. It invalidates the session view so the header link appears.
  - The keyed 409 `pull_request_already_open` counts as success (my call). The view was stale, and someone or the agent opened one meanwhile, so the dialog closes and invalidates the view the same way.
  - Every other keyed error, `pull_request_no_branch` included, shows in the dialog through `getLocalizedError`.
- **Namespaces.** The workspace can show another namespace's item, so the dialog's requests and its invalidations must carry the item's real slug through `paneNamespace` (`web/CLAUDE.md`). The pull request hooks in `web/src/hooks/usePullRequests.ts` take no namespace today. Give the ones the dialog uses an optional namespace, as `useAgentSession` takes one. When it is omitted they fall back to the active namespace, so the item page's dialog behaves as it does today.
- **Busy state.** While an open is in flight the button is disabled, and the dialog can't be dismissed, as the dialog already does.

### 6. Sessions already running

The prompt is rendered when a session starts, so sessions running at deploy keep the old text and open no pull request on their own. Their pull requests are opened from the Changes tab. Once the host's `weaver-mcp` binary is updated, a running session's server picks up the new tool only when loom restarts it. Nothing is built for these sessions.

## Tests

- **API.** A handler test that sends the new request (the repository rule: test at the entry point). It covers each of these, through a wired chi router:
  - success;
  - already open (200, unchanged);
  - a login, a system key and an ended session's key (the keyed 404);
  - the keyed 409s.

  Service tests cover the shared open step, both callers, and the race on `Create`. The new store queries are checked against Postgres with `scripts/pg-scratch.sh`.
- **View.** A service test that `AgentSessionView.PullRequest` picks the open one over a newer closed one, and is null when the read fails.
- **MCP.** Tool tests with `newFakeAPI` and `runTool` (`mcp/testkit_test.go`):
  - opened;
  - already open;
  - an API error passed through;
  - the head-differs and uncommitted lines, against a temporary git repository.

  `TestToolDefinitions_FitTheSizeTarget` and the toolset consistency tests stay green.
- **Prompt.** The golden file and `agent_prompt_test.go`.
- **Web.** Unit tests for any pure helper, such as when the button is offered. An E2E spec for the UI flow against the loom stub: the Changes tab opens a pull request for the session, and the header then links it. Extend an existing agents workspace spec where one fits.

## Left to the builder

- The route's exact path and handler file, the store method's name, and the `weburl` helper's name.
- The exact prompt and tool wording, within the constraints above.
- Whether the "open first, else newest" read is one query or two.
- The E2E spec's file.

## My calls, for Aidan to check

1. "The end of implementation" is the agent's judgement. A session that only triages, designs, plans or answers a question opens none, and a session paused for an approval hasn't finished.
2. The bot is the author of a pull request the agent opens, not the person who started the session.
3. The tool finds its session from its key, through a new `/user/` route. No session ID is passed to the MCP server.
4. Already open: return it unchanged, never refuse and never overwrite.
5. When the mirror is behind, open anyway. The tool's answer says when the local `HEAD` or uncommitted files aren't in the pull request yet.
6. The tool is in the `agent` set only.
7. The workspace dialog prefills the item's title and an empty description, and stays in the workspace after opening.
8. The session's pull request shows in the session header next to "GitHub PR #N", and as the Changes tab's link once open. It is not shown on the earlier-sessions list.
9. In the workspace dialog, a 409 "already open" counts as success: the dialog closes, and the link shows.
10. `PullRequestService` finds the key's session itself and resolves the link's namespace and base URL through new dependencies. `access` splits into a key lookup and a by-project check.
