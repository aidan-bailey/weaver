---
status: approved
item: ADEVT-686
---

# A Push action for agent sessions (ADEVT-686)

## Intent

ADEVT-527 lets the owner read, push and land an agent's work without leaving the item. Land
(ADEVT-687) is built. This item relays loom's `POST /sessions/{id}/push` through Weaver's API and
adds a Push button beside Land on the Agents workspace's Changes tab.

## Decisions

- **Set by Land, which went first** (`docs/superpowers/specs/2026-12-13-agent-session-land-design.md`):
  - owner, admin and member may push (`agentWriteRoles`);
  - a loom 404 never ends the session's row;
  - the button sits on the Changes tab's summary line.
- **Push waits for the agent's turn to end** (owner, 2026-12-13, option B). Loom accepts a push
  mid-turn and commits whatever is in the worktree first, so a push then would snapshot work in
  progress under the agent. Weaver disables the button while the agent works. Option A, always
  offered with a warning, was dropped.

## What loom's push does

Read in loom's `core/github.go` (`pushInst`) and `session/git/worktree_git.go` (`PushChanges`):

- When the worktree is dirty, loom runs `git add .` and commits as
  `[loom] update from '<title>' on <date>` with `--no-verify`.
- It pushes the branch with `gh repo sync --source -b <branch>`, falling back to
  `git push -u origin <branch>`, then runs `gh repo sync -b <branch>`.
- It runs `gh browse --branch` on loom's host, which opens a browser tab there. Its failure is only
  logged.
- Its answer is `{notices}`, each notice `{text, error, at}`. It names no commit.
- **Refusals** are 409 with loom's words:
  - a workspace terminal;
  - a `Loading` or `Deleting` session;
  - any failure of the commit or push (`gh` missing, a rejected push).
- **Accepted:** a `Running` session (mid-turn) and a `Paused` one.
- **Past 30 s** a token gets 503 while the push carries on.
- **No guard against a second push** while one runs: a repeat may meet git's index lock and be
  refused with loom's words, which is harmless.

## Goals

- Weaver's API relays a live session's push and answers loom's `{notices}` unchanged.
- The Changes tab has a Push button with a confirm step. Its outcome shows in the tab: the push, with
  loom's notices, or loom's refusal in its own words.
- A push whose answer never arrives reads as "not confirmed, it may still be running, try again".

## Non-goals

- An API-side refusal of a push while the agent works. The gate is the UI's. The agent can push from
  its own shell anyway, and the stored session state may be a poll old.
- Push in the dock, on the item page's Agent tab, or as an MCP tool.
- Changing loom's `gh browse`. That is loom's behaviour; file a loom item if it matters.
- Recording where the work went (ADEVT-688).
- Weaver storing anything about a push.

## Anti-goals

- A live session's row ended because loom answered 404 to the push.
- A refusal reworded or summarised.
- An outcome lost because the owner switched tab, widened the panel, dismissed the dialog or switched
  agent while the push ran.
- A push and a land of the same agent running at once from Weaver.

## Design

### API

`POST /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session/push`

- **Body:** none. The handler does not read one.
- **Who:** project owner, admin and member (`agentWriteRoles`). A closing session answers
  `agent_session_closing`, as Land does.
- **200:** `{"data": <loom's answer, unchanged>}`.
- **Loom's client:** `Client.Push(ctx, id)` posts with no body, under the same 45 s timeout as Land,
  past loom's 30 s wait. A body that is not valid JSON is `ErrInvalidBody`.
- **Errors**, as Land's with the push's own keys:

  | Loom answers | Weaver answers |
  |---|---|
  | 409, 400 | the same status, `loom_rejected` with loom's words |
  | 503 or another 5xx, a timeout or a dropped connection after one was made, a 2xx body that isn't valid JSON | 503 `agent_push_unconfirmed` (new): "Loom didn't confirm the push. It may still be running: try again in a minute." |
  | 404 | 404 `agent_push_unavailable` (new); the row is never ended, so no `relayError` |
  | no connection (`loom.ErrNotSent`) | `loom_unreachable` |
  | 401 | `loom_unauthorized` |

- Nothing is stored and no event is published.

### Web

- **The button** sits beside Land at the right of the Changes tab's summary line.
  - **Shown** when Land is shown (`landOffered`: files, not closing, a user who manages the agent,
    role known).
  - **Disabled while the agent works**, which is loom's session `group` being `working` or its status being `Prompting` (a question or permission dialog open mid-turn). The
    disabled button carries a tooltip (the repo's `Tooltip` component, as the side panel's icon
    buttons use, never `title`) saying Push waits for the agent's turn to end.
  - **One action at a time:** while a push or a land of this agent runs, both buttons are disabled.
- **The confirm dialog** (`Modal`, Cancel and Push) says what loom does: it commits every
  uncommitted change in the session's worktree, skipping commit hooks, then pushes the session's
  branch to origin.
  - Its Push button is disabled while the push runs, and while the agent works, with the same line,
    in case a turn starts while the dialog is open.
  - While the push runs, a line says it can take up to a minute. Dismissing the dialog doesn't stop
    the push. When the request settles, the dialog closes.
- **The outcome line** sits at the top of the tab's body, beside Land's. Each action's last outcome
  shows, whatever the file list holds.
  - **Pushed:** a green check and "Pushed `<branch>` to origin." The branch is loom's session
    `branch`; an empty one reads "Pushed the session's branch to origin."
  - **Notices:** loom's notices are drawn as Land draws them.
  - **Failure:** an alert line through `getLocalizedError`. A refusal reads "Loom refused the
    request: …" with loom's words, and an unconfirmed push gives the try-again text above.
- After any push settles the diff is re-read, since loom commits before it pushes and a refused or unconfirmed push may still have moved the head; after an answer the session view is invalidated as well.
- **The state** (running, and the last outcome) is held above the side panel, per agent, for the
  page's life, as Land's is.
  - The per-agent state and in-flight machinery in `useAgentLand` and `web/src/utils/agentLand.ts`
    become generic over the outcome, and Land and Push both use them. Land's behaviour does not
    change, and its E2E spec guards the refactor.
  - The push outcome's parsing is a pure helper.
- New strings go in every locale.

### Tests

- **Handler tests** (`api/internal/handler/agent_session_test.go`, through a chi router):
  - the answer is relayed unchanged;
  - a 409 carries loom's words;
  - a 503 and a dropped connection are `agent_push_unconfirmed`;
  - a 404 is `agent_push_unavailable` and leaves the session live;
  - a viewer is 403;
  - a closing session is refused.
- **Loom client tests:** the method, path and empty body, each status mapping, and that the 45 s
  client is the one used.
- **Loom stub** (`test/e2e/stubs/loom/server.mjs`):
  - serves `POST /api/v1/sessions/{id}/push`;
  - a `__stub` hook sets a refusal, a delay, notices or a 503, and lists the pushes received;
  - a way to put a session's `group` at `working`, if it has none.
- **E2E** (`test/e2e/tests/workitems/agents-workspace-push.spec.ts`):
  - a push shows its outcome with the branch and notices;
  - a refusal shows loom's words;
  - a 503 shows the unconfirmed text;
  - Push is disabled while the agent works and enabled once it doesn't;
  - a viewer sees no Push;
  - the outcome survives a tab switch.
- **Unit tests** for the pure helpers.

### Docs

- `docs/ARCHITECTURE.md` gains the route beside the land relay's entry, among the relays a 404 never
  ends.
- The stub's header comment gains its new routes.

## Left to the builder

- Where the shared per-agent action state lives, and its names.
- Whether push and land share one 45 s `http.Client` in `api/internal/loom` or each has its own.
- The exact copy, within the meanings above.
