---
item: personal/ADEVT-752
repository: aidan-bailey/weaver
commit: af0b0a9
path: docs/superpowers/specs/2026-12-15-implement-review-stages-design.md
---

# Implement and Review stages: design

## Why

Dev Workflow (ADEVT-744) runs an agent for each stage. Triage, Design and Plan already start theirs (ADEVT-750, ADEVT-751, ADEVT-952), but no move into Implement and no move out of Review has an action, so the flow stops after Plan. This item gives the eight Implement and Review moves their actions, and the instructions those actions carry, so an item can go Plan → Implement → Review → Done with one loom session building and reviewing it and one pull request carrying the work.

It also adds the two small Weaver features the actions need: a start that continues the item's earlier branch, and a start-session action that carries a Weaver skill.

## Goals

- Every move into Implement (from Plan, Design, Open, Triage or Backlog) ends any loom session on the item and starts a new one that:
  - commits the newest `spec.md` and `plan.md`;
  - checks the plan against the code;
  - builds;
  - opens the Weaver pull request;
  - posts a hand-off.
- After a park or a move back, the new Implement session continues the item's earlier branch, so one item has one branch and one pull request.
- Submit for Review gets a second opinion on the whole branch from a reviewer on a different model, and posts its findings.
- Request Changes hands the same session the user's comments as its next task.
- Approve ends the session.
- Implement's instructions live in one place: a Weaver skill, until the loom agents of ADEVT-950 replace it.

## Non-goals

- The end actions on moves back, parks and cancels, and their final prompt: ADEVT-753.
- Showing the final checks' progress on the pull request: ADEVT-1391. This item only decides when Implement opens the pull request.
- Resuming a paused session before its final prompt: ADEVT-872.
- Merging from Weaver: ADEVT-1141.
- Continuing a branch from the hand Start dialog, or from a pull request outside this flow: ADEVT-1144.
- Loom agents (a named Implementer or Reviewer with its own settings): ADEVT-950.
- Any change in loom.

## Anti-goals

These would make it a failure even if it technically worked:

- **Two pull requests for one item's work.** For example, a fresh branch after a move back, with the old pull request left open.
- **Implement merging locally, or opening a forge pull request.** The loom skills' `finishing-a-development-branch` menu offers both.
- **A busy `main` stopping almost every Implement at the plan check.**
- **Review changing code.** Review only reports; fixes go through Request Changes.
- **An agent changing the item's status, assignee or other fields.**

## Constraints (from the code, at `af0b0a9`)

### Loom

These are from loom's `docs/specs/web-api.md` and `USAGE.md`, at `fdc4fab`.

- `POST /api/v1/sessions` takes an optional `branch`: an existing branch, local or on origin, fetched first. The session starts on it instead of cutting a new one.
- With a branch, loom answers:
  - 400 for a bad name, or a branch it can't find anywhere;
  - 409 for the base branch, or a branch checked out elsewhere or diverged;
  - 502 for a failed fetch.
- Such a session's diff, and Land's comparison, start where the branch leaves the base. Land refuses a branch that shares no history with the base.
- Kill deletes the local branch a session created. Loom pushes after every commit, so origin keeps the branch.

### Weaver: starting sessions

- `loom.CreateRequest` (`api/internal/loom/client.go`) has no `branch` field.
- `createInLoom` (`api/internal/service/agent_session.go`) builds the request.
- `storeBranch` keeps the first branch loom reports for a session row. A continued session reports the same name, so nothing changes there.
- `LoomSessionRepository.ListBranchedForItem` (`api/internal/repository/loom_session.go`) already lists an item's sessions that have a branch and a repository, newest first.
- A transition start goes `ApplyTransitionAction` → `startForTransition` → `start`, with `StartAgentInput` (`agent_session.go`).
- A start that loom couldn't confirm is queued (`newQueuedStart`, `agent_session_queued_start.go`). The queued row stores the rendered prompt and the action's switches.
- `allow_home_repo` is the model for a new start-session switch: migration `000091_home_repository`, the CHECK, the queued row, the handler, MCP, the web form, i18n and `docs/ARCHITECTURE.md`. Its design says it "travels every path `post_output_as_comment` travels".

### Weaver: pull requests

- A Weaver pull request follows its `head_branch` through the mirror, whichever session pushes to it.
- `session_id` is the session that opened it. Index `pull_requests_one_open_per_session` allows one open pull request per session.
- `PullRequestService.OpenForAgentSession` (`pull_request.go`): when the calling session already has an open pull request, it returns that one with `AlreadyOpen` set, rather than an error.
- `PullRequestFilter` has no head-branch filter.
- `PullRequestMirror` has `Exists(repoID)` and `Resolve(ctx, repoID, ref)`, and is nil when mirroring is off.

### Weaver: actions and skills

- `workflow_transition_actions.skill_name` exists. The `workflow_transition_actions_type_policy` CHECK (last set in `000104_run_agent.up.sql`) requires `skill_name IS NULL` for `start_session`.
- `validateTransitionActionRun` (`transition_action.go`) refuses a skill on any type but `run_agent` (`transition_action_skill_unsupported`).
- Assistant skills are stored in Weaver with versions. They are scoped global, namespace, project or personal, and their body is at most 16,384 bytes (`assistant_skill.go`).
- `AssistantSkillService.Find(ctx, info, namespace, projectKey, personal, name)` resolves one with its body.
- `RenderTransitionPrompt` (`transition_prompt.go`) renders an action's prompt and fits it to `agentMaxTransitionPrompt` (48 KiB). It drops the oldest comments first, then cuts the description.
- An action's own prompt is at most 20,000 characters, and loom's whole prompt at most 64 KiB.
- `agent_prompt.tmpl` puts the action's prompt under `## Task`. It already tells the session to:
  - read the item;
  - comment a short plan when it starts;
  - open a pull request with `open_pull_request` when it finishes implementing;
  - comment a summary with its branch and pull request;
  - prefix commits with `[KEY-N]`;
  - never change status.
- An `end_session` with no session is a no-op (`requestTransitionClose`).
- ADEVT-746 lets [`end_session`, `start_session` `new`] on one move start once the close is done.
- `prompt_session` `reuse` fails with no session, and resumes a paused one first (`resumeForPrompt`).
- A paused session's final prompt is skipped (ADEVT-872).

### Loom's build skills

These are in `flow/superpowers` in loom.

- Both `subagent-driven-development` and `executing-plans` end the same way:
  1. a whole-branch review by `superpowers:code-reviewer`, on Opus;
  2. one round of fixes;
  3. `superpowers:finishing-a-development-branch`, which asks merge locally, push and open a forge pull request, or keep the branch.
- `superpowers:code-reviewer` (`flow/superpowers/agents/code-reviewer.md`) is read-only and pinned to `opus` at `effort: high`. A dispatch can name another model.
- `review-package [-C DIR] PLAN_FILE BASE HEAD [OUTFILE]` (`skills/subagent-driven-development/scripts/review-package`) writes the commits, the stat and the diff to one file. `PLAN_FILE` must exist.
- A session's subagents run Claude models only.

### The plan's head

From ADEVT-952, `api/internal/assistant/planner_instructions.txt`:

- `**Item:**`
- `` **Planned against:** `owner/repo` `branch` at `commit` ``
- `` **Spec:** `spec.md`, attachment `<id>` ``
- `**Execution:** Subagent-driven | Native: <reason>`

The "For agentic workers" line names `superpowers:subagent-driven-development` or `superpowers:executing-plans`. A spec from the Designer starts with a head whose `path:` names where it is committed. The repository's convention pairs `docs/superpowers/specs/<date>-<topic>-design.md` with `docs/superpowers/plans/<date>-<topic>.md`.

## Approaches considered

**Continuing an earlier branch.**
- *Picked:* Weaver passes the item's last branch to loom. One branch and one pull request. It needs a small Weaver change, which ADEVT-1144 can reuse.
- *Rejected:* instructions only, where a new branch merges the old one. That makes a second pull request, and the old one has to be closed by hand.

**Where Implement's instructions live.**
- *Picked:* one Weaver skill, `implement`, which start-session actions learn to carry. You can edit it without a deploy, and earlier versions are kept. Temporary, until ADEVT-950's loom agents.
- *Rejected:*
  - an embedded file in Weaver's code (every edit needs a deploy);
  - five copies in the action prompts (they drift apart);
  - a loom skill (it would put Weaver's tools and flow in loom's repository).

**The review.**
- *Picked:* both reviews. Implement keeps loom's closing Opus review and its round of fixes. Review is a second opinion on a different model, and only reports.
- *Rejected:* moving the one whole-branch review to Review (Implement skipping it).

**Packaging.**
- *Picked:* one item, the Weaver change first, then the setup (the skill and the eight actions) once it's deployed.
- *Rejected:* splitting the code into its own item.

## Decisions made with Aidan

1. Weaver passes the branch to loom. You keep one branch and one pull request, and closing the pull request means "start fresh".
2. The existing pull request moves to the continuing session, and the session's prompt names it.
3. Implement keeps loom's closing review and fixes. Review runs a second, independent reviewer on a different model, reports only, and fixes nothing.
4. Implement's instructions are one Weaver skill until the loom agents (ADEVT-950) exist.
5. Implement's flow: commit the documents, check the plan, build, open the pull request before the final checks, then hand off after them. Approve ends the session, and you land from the Agents workspace before Approve.
6. One item: the Weaver change, then the setup.

Everything marked *(my call)* below is the Designer's, for Aidan to check.

## Design

### Part A. Weaver: a start that continues the item's branch

**The switch.** Add `continue_branch` to start-session actions. It is off by default, and it travels every path `allow_home_repo` travels:

- **Model:** `TransitionAction.ContinueBranch` (`json:"continue_branch"`), plus the create and update inputs (`*bool`; nil keeps the value).
- **Validation:** refuse it on any type but `start_session`, with a keyed error such as `transition_action_continue_branch_type`. As with `allow_home_repo`, a patch that changes the type and turns the switch off in the same request is accepted.
- **Repository:** the columns and queries in `api/internal/repository/transition_action.go`.
- **Handler:** the JSON in `api/internal/handler/transition_action.go`.
- **Queued starts:** the queued-start row and its upsert (`agent_session_queued_starts.continue_branch`). The worker's start passes it on.
- **MCP:** `save_transition_actions` (its schema, its parsing in `mcp/workflow_actions.go` and its summary line) and `get_workflows`' output.
- **Web:**
  - `transitionActionTypes.ts`;
  - the form in `TransitionActionFormModal.tsx` (a switch with a hint, shown for `start_session`);
  - a badge in `TransitionActionRow.tsx`;
  - the assistant's approval card (`TransitionActionApproval.tsx`, `transitionActionApproval.ts`);
  - strings in every locale file.
- **Docs:** `docs/ARCHITECTURE.md`'s transition-actions bullet.

**Migration.** Use the next free number; `000111` is the last on `main`. It:

- adds `workflow_transition_actions.continue_branch BOOLEAN NOT NULL DEFAULT false` with `CHECK (NOT continue_branch OR action_type = 'start_session')`;
- adds `agent_session_queued_starts.continue_branch BOOLEAN NOT NULL DEFAULT false`;
- also carries Part B's constraint change.

The down migration reverses both.

**The start.** `StartAgentInput` gains `ContinueBranch`. `startForTransition` and the queued start pass it from the action. Hand starts never set it *(my call: continuing from the Start dialog or a pull request is ADEVT-1144's)*. When it is set, after `pickRepo` has chosen the repository, the start picks the branch:

1. **The session:** the item's newest session with a branch in the picked repository (`ListBranchedForItem`, newest first, filtered by `SourceRepositoryID`). With none, cut a new branch as today.
2. **Its pull requests:** that branch's pull requests in that repository (by `head_branch`). If any is merged, or one is closed and none is open, cut a new branch. Closing the pull request is how the user says "start fresh". This needs a store lookup by repository and head branch; the builder names it.
3. **The mirror:** when mirroring is on and the mirror doesn't have the branch (for example, it was deleted after landing), cut a new branch. When mirroring is off, skip this check *(my call)*.
4. **Otherwise,** send the branch to loom: `loom.CreateRequest` gains `Branch string` (`json:"branch,omitempty"`), and `createInLoom` fills it.

**A refusal.** A 400, 409 or 502 from loom for the branch fails the start the way any refused create does today, with loom's words in the move's warning. It never falls back to a new branch *(my call: a quiet fallback is the two-pull-request outcome this design rules out)*.

**The pull request moves to the new session.** Once loom has accepted the create (for a queued start, once it's confirmed), set the open pull request's `session_id` to the new session. Then the session's `open_pull_request` answers with it (`AlreadyOpen`), and the pull request page shows the live session. A failed start leaves it where it was. No pull request event is recorded for the move *(my call)*.

**The prompt.** `agent_prompt.tmpl` gains a section, rendered only when continuing, after the repository line. The builder words it; it says:

- the branch the session continues, which earlier sessions of the item pushed;
- that its diff against the base includes their commits;
- when there is one, the pull request's number and link, now this session's, so `open_pull_request` returns it rather than opening another.

### Part B. Weaver: a skill on a start-session action

- **The constraint.** The migration replaces `workflow_transition_actions_type_policy` so that `start_session` may carry `skill_name`. Its prompt is still required. `prompt_session` and `end_session` still may not carry one. The down migration first clears `skill_name` on `start_session` rows.
- **Validation.** `validateTransitionActionRun` accepts `SkillName` on `start_session`, with the same name pattern. `transition_action_skill_unsupported` stays for the other session types.
- **Rendering.** For a `start_session` that names a skill, the renderer resolves it as the mover would invoke it in the item's project: `AssistantSkillService.Find` with the mover, the item's namespace slug and project key, and `personal` false, so personal skills never apply *(my call)*.
  - The task becomes the rendered action prompt, a blank line, then the skill's body.
  - The body is instructions, not item data, so it isn't wrapped as `<work_item_data>`.
  - The whole counts against `agentMaxTransitionPrompt`.
  - A queued start stores the rendered text, so a later edit to the skill doesn't change a start already queued.
- **A missing skill.** A skill that isn't found fails the action with a keyed error (such as `transition_action_skill_not_found`), shown as the move's warning.
- **Web and MCP.** The action form shows the skill picker for `start_session` too, and `save_transition_actions` accepts `skill_name` on it.

### Part C. The `implement` skill (set up after the deploy)

**Where it lives.** A Weaver assistant skill named `implement`, scoped to the ADEVT project *(my call: Dev Workflow is ADEVT's only)*. Its description says it is Dev Workflow's Implement stage, for loom sessions only, not for the assistant chat. Its body fits in 16,384 bytes. The builder writes the text, and it must say the following, in this order.

**0. Read.** Read the item with `get_items` (comments, attachments, repositories). Attachments are listed oldest first, so the newest `spec.md` and `plan.md` are the last listed. When the prompt says the session continues a branch, also read the latest Implement and Review hand-offs and the comments after them. The start comment the session prompt asks for names what it builds from: the spec and plan attachment IDs, and the execution choice.

**1. Commit the documents.** This is the branch's first commit in this session, `[KEY-N] Spec and plan`, made with `download_attachment`.
- **The spec** goes to the `path:` its head names. With no head (the Planner's copy of a description), it goes to `docs/superpowers/specs/<today>-<kebab-case title>-design.md`.
- **The plan** goes to `docs/superpowers/plans/<the spec file's name without -design>.md`. Its `**Spec:**` line is rewritten to name the committed spec path (and keep its attachment ID).
- **On a continued branch,** commit an attachment only if it is newer than the one the latest Implement hand-off names as committed. Otherwise the repository copy stays the master.
- **A stale plan.** When the plan's `**Spec:**` names an attachment other than the newest `spec.md`, the plan was written for an older spec. Neither commit nor follow it; build without a plan, and say so in the hand-off *(my call: a move from Design straight to Implement means "small enough to build without a plan")*.
- **With neither document** (the description is the requirement), commit nothing.

**2. Check the plan** (only with a plan).
- **The repository:** the repository in `**Planned against:**` must be this session's. If not, stop.
- **What to check:** collect what the plan names:
  - every file under **Files:** (Create, Modify, Test);
  - the symbols and signatures in its **Interfaces** and steps;
  - the commands in its **Run:** lines.
- **What changed:** `git diff --name-only <planned commit> HEAD` limited to those files. Those files get the close read. If the planned commit isn't in the repository, treat every named file as changed.
- **Stop when something the plan relies on is false now:**
  - a file it modifies or tests is missing;
  - a file it creates already exists;
  - a symbol it uses is missing, or its signature differs from what the plan says;
  - a line range it modifies no longer holds the code it describes;
  - a command, script or make target it runs doesn't exist.
- **Not a stop:** commits since the planned commit that leave all of that true.
- **On a stop:** post one comment, **Implement stopped: the plan doesn't match the code**. It lists each mismatch (what the plan says, what the code has, with file, line and the commit read) and suggests Back to Plan. The documents commit stays pushed for the Planner to read. Then end the turn without building.

**3. Build.**
- **With a plan:** follow the skill its **Execution:** line names, with one override. Where the skill says to use `superpowers:finishing-a-development-branch`, don't. Never merge locally, and never open a forge pull request or use a forge CLI; steps 4 to 6 replace it. Keep the skill's closing review and its one round of fixes as written.
- **Without a plan:** build test-first from the spec (or, with no spec, the description), committing as you go. Then run the same closing review: `superpowers:code-reviewer` on Opus over the whole branch, against the spec or the description. Use the review package (`review-package <committed spec path> <merge base> HEAD`), or the plain commit range when there is no spec file. Follow it with one round of fixes, as `executing-plans`' Final Review describes *(my call: every Implement ends the same way)*.

**4. Open the pull request** once the build and the closing review's fixes are committed and pushed, before the final checks *(as ADEVT-1391 wants)*. Use `open_pull_request` with:
- a short title;
- a description of what changed, how it was tested so far, and which final checks are still running.

On a continued branch it returns the existing pull request; keep it. The pull request isn't updated afterwards: the results go in the hand-off *(my call: the agent has no update tool, and ADEVT-1391 will show the checks on the pull request)*.

**5. Run the final checks** the repository's `CLAUDE.md` and guides name (for Weaver, `make test`, `make test-db` and the full E2E, per ADEVT-1391). Fix failures and run them again.

**6. Post the hand-off.** This is the summary comment the session prompt asks for; post one, not two. **Implement hand-off**:
- the branch, the pull request (link) and the head commit;
- the committed documents: paths and attachment IDs;
- the plan check: passed, and which named files had changed since the planned commit;
- what was built, and the execution choice;
- the tests and final checks, with their results;
- the closing review: its findings, what was fixed, and what was deferred or set aside;
- the decisions made along the way (the skills' "Rulings I made");
- anything done differently from the plan;
- the next move: Submit for Review.

**Always:** never change the item's status, assignee or other fields; ask questions in the session.

### Part D. The eight actions (set up after the deploy)

Dev Workflow `3914f1c9-8f4d-43db-9a5c-4962e963eccb` lives in Weaver's database. The actions are added through the assistant's `save_transition_actions` or the workflow editor, once Part A and Part B are deployed and the `implement` skill exists.

On every one of the eight actions, `post_output_as_comment` and `allow_home_repo` are off. With `post_output_as_comment` off, the session asks its questions in the session and posts its own comments. With `allow_home_repo` off, Implement keeps to items with exactly one linked repository (ADEVT-744 decision 8).

**Into Implement.** Five moves, each with the same two actions:

| Move | Name | Transition |
|---|---|---|
| Plan → Implement | Approve Plan | `74d64bde-dda7-4146-b0fd-661025169c08` |
| Design → Implement | Approve Spec and Implement | `83865352-e00b-41df-91ea-e25493256513` |
| Open → Implement | Implement | `9d97afbd-add0-479a-882f-910df3fb15f2` |
| Triage → Implement | Implement | `9b6e340f-0f13-4d54-9792-5d8a530a8385` |
| Backlog → Implement | Implement | `99dd814d-a363-46c9-8669-0d5941f80dfa` |

1. **`end_session`**, with a final prompt saying: a new session will continue your branch; commit any uncommitted work with a `[{{display_id}}]` message and push the branch; post no comment *(my call: Weaver finds the branch from the session row, so no comment is needed; ADEVT-753 may align this with its own final prompt)*.
2. **`start_session`**, policy `new`, skill `implement`, `continue_branch` on, with this prompt:

   ```
   Moved from {{from_status}} to {{to_status}}.
   ```

**Implement → Review** (Submit for Review, `b1fc58fc-cc55-4937-894d-a72a71179c4c`). A `prompt_session`, policy `reuse`. Its prompt says:

- Moved from {{from_status}} to {{to_status}}: the Review stage. Get a second opinion on the whole branch, and change no code.
- Uncommitted changes in the worktree are reported in the hand-off, not committed.
- Take the merge base with the default branch. Build the review package with `review-package <committed plan path, else spec path> <merge base> HEAD`. With neither document, give the reviewer the commit range.
- Dispatch `superpowers:code-reviewer` with the model named explicitly as **Sonnet** (the agent's pinned effort, high, stays) *(my call: a different model catches different things; Haiku is too light for a whole branch)*. Give it:
  - what was built (from the latest Implement hand-off);
  - the committed spec and plan paths, and the plan's Review Focus section verbatim if it has one;
  - the package path;
  - the latest Implement hand-off's list of decisions.
- Don't give it the closing review's findings, so its view stays independent.
- On a later round (a Review hand-off already exists), also give it the previous Review hand-off's findings, so it checks each was dealt with.
- When it returns, mark each finding the latest Implement hand-off's closing review had already raised.
- Post one comment, **Review hand-off**:
  - the pull request (link), and the branch and head commit reviewed;
  - the reviewer and its model;
  - its verdict;
  - the findings by severity, each with file and line, what is wrong, why it matters and the fix, marked where Implement's review had raised it too;
  - its "Declined to judge" list;
  - on a later round, each previous finding: dealt with or not;
  - the next move: Approve (after landing the branch from the Agents workspace), or Request Changes, naming the findings worth fixing.
- Fix nothing, open nothing, and change no status.

**Review → Implement** (Request Changes, `7639cdd7-a8fe-4a6b-87f7-0f1d85ad4bf6`). A `prompt_session`, policy `reuse`, with `{{comments}}` in its prompt. Its prompt says:

- Moved from {{from_status}} to {{to_status}}: changes requested.
- Your task is the comments posted after your latest Review hand-off (below). Where one names review findings, fix those findings.
- Fix test-first, and commit with the `[KEY-N]` prefix.
- Run the repository's final checks again before the hand-off *(my call: Approve and the land rely on a green branch)*.
- No closing review in this round.
- When a request needs a change to the spec or plan, don't build it. Say so in the hand-off and suggest Back to Design or Back to Plan *(my call)*.
- Post **Implement hand-off (changes)**: each request and what changed for it, the test and check results, and the next move, Submit for Review.

**Review → Done** (Approve, `0c67d2d6-a02f-4857-a225-2b30372d0404`). An `end_session`, with a final prompt saying:

- Moved from {{from_status}} to {{to_status}}: approved.
- Check whether the branch's head is on the local base branch (`git merge-base --is-ancestor HEAD <base>`; loom's land fast-forwards that ref).
- If it isn't, comment once on {{display_id}} that the item was approved before its branch landed, naming the branch and its head.
- Otherwise post nothing, and change nothing.

The user lands from the Agents workspace before Approve, because today's land needs the session alive (ADEVT-1141). Known limit: on a paused session the final prompt is skipped (ADEVT-872).

## Tests

**Service** (`agent_session_test.go`, `agent_session_transition_test.go`, queued-start tests):

- With `ContinueBranch`, the start sends the newest same-repository session's branch to loom, and ignores a newer session in another repository.
- It cuts a new branch:
  - when there is no such session;
  - when the branch's pull request is merged;
  - when a pull request is closed and none is open;
  - when the mirror lacks the branch.
- With mirroring off, it sends the branch.
- A loom 409 or 400 for the branch fails the start, with no second create.
- After a successful create, the open pull request's `session_id` is the new session. After a failed one, it is unchanged.
- The prompt has the continuing section, naming the pull request, only when continuing.
- A queued start keeps `continue_branch` through a retry and passes it to the worker's start.
- Without the switch, nothing changes: no `branch` is sent.

**Actions** (`transition_action_test.go`):

- `continue_branch` is accepted on `start_session` and refused on the other types.
- `skill_name` is accepted on `start_session` and refused on `prompt_session` and `end_session`.
- Patches behave as they do for `allow_home_repo`.

**Rendering:**

- A start-session skill's body follows the rendered prompt.
- A missing skill is a keyed error.
- A personal skill of the same name isn't used.
- The combined text is fitted to `agentMaxTransitionPrompt`.

**Migration** (DB test):

- The new CHECKs hold.
- A `start_session` row with `skill_name` is accepted, and a `prompt_session` one is refused.
- Up, then down, then up again succeeds.

**Handler, MCP and web:**

- The same cases `allow_home_repo` has for `continue_branch`: echo, parse, refusal on the wrong type, approval card.
- The skill picker shows for `start_session`.

**Loom client:** `branch` is sent only when set.

**E2E:**

- The loom stub's created shape (`test/e2e/lib/loom.ts`) records `branch`.
- A case in `transition-actions-trigger.spec.ts`: a second start with `continue_branch` sends the first session's branch, and the item's pull request moves to the new session.

**Manual, after the setup:** the done-when below.

## Done when

- A test item goes Plan → Implement → Review → Implement → Review → Done in one Implement/Review session, with one pull request.
- After a move back and a new Implement, the item keeps the same branch and the same pull request.
- An Implement started on a plan whose named files no longer match the code stops with the mismatch comment.

## Left to the builder

- The migration number, the store method names, and the error keys' exact names.
- Where the pull request's move to the new session sits: after the create, or at the queued start's confirmation.
- How the mirror check resolves the branch (`Resolve` with the branch's ref, or similar), and how the start service gets the mirror (as `PullRequestService` does, nil when mirroring is off).
- The exact wording of the template section, the switch's label and hint in every locale, the `implement` skill's text and the three Review prompts, within the requirements above.
- Whether the hand-off headings are bold lines or headings.

## Calls the Designer made

Marked *(my call)* above:

- Hand starts don't continue branches; that's ADEVT-1144's.
- Mirroring off: the branch is sent unchecked.
- No fallback to a new branch when loom refuses the branch.
- No pull request event when the pull request moves to the new session.
- Skills resolve as the mover would invoke them in the item's project, never personal skills.
- The `implement` skill is scoped to ADEVT.
- A plan written for an older spec is ignored, and Implement builds from the spec.
- Without a plan, Implement still runs the closing Opus review and fixes.
- The pull request isn't updated after the final checks; the results go in the hand-off.
- The end before each Implement start asks for a commit and a push, and no comment.
- Review's reviewer is Sonnet, at the agent's high effort.
- Request Changes reruns the final checks, with no closing review, and sends spec- or plan-level requests back to Design or Plan.
