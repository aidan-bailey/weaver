# Starting an agent: assignee only, and the item moves to in progress

Work item: ADEVT-102. Size: a small change.

## Intent

Whoever starts an agent session on a work item owns that item, and the item shows that work has started. No one has to set either by hand. The Feed's "needs you" list shows only sessions on items assigned to the user, so requiring the starter to be the assignee also means they always see their agent's questions there.

## Behaviour

- **Only the assignee can start a session.** `AgentSessionService.Start` (`api/internal/service/agent_session.go`) refuses a start when the item's assignee is not the caller. This includes an unassigned item, and applies to every role (owner and admin too). It refuses before anything is recorded, with a new keyed error `agent_not_assignee` (`model.ErrForbidden` → 403, English: "only the item's assignee can start an agent; assign it to yourself first"). Add `errors.agent_not_assignee` to `web/src/i18n/en.json` and every other locale file.
- **No auto-assign.** Starting never changes the assignee.
- **The item moves to in progress on start.** After loom accepts the session (once `SetLoomSessionID` succeeds), Start moves the item, acting as the starter, through `WorkItemService.Update`, so history events, watcher notifications, SLA tracking and resolved-at handling happen exactly as for a manual edit:
  - The status's category is `todo`: move to the first status (by workflow position) whose category is `in_progress` and that the workflow allows from the current status (`ValidateTransition`). If none is allowed, leave the status as it is and log a warning.
  - The category is already `in_progress`, or is `done` or `cancelled`: leave the status alone.
  - The move is best-effort: if it fails, log it and still return the started session.
- **Closing, sending and answering are unchanged.** The assignee rule gates Start only; close, Copy now and Skip wrap-up keep the existing role check.
- **The agent prompt is unchanged.** Its "never change the item's status" rule stays, because Weaver makes the move, not the agent.

## Web app

- The Start agent buttons (the header `AgentButton`, plus `AgentTab`'s Start and Start again) are offered only when the item is assigned to the current user. An editor looking at an item that isn't theirs sees a short translated hint ("Assign this item to yourself to start an agent") where the button would be. Close and the other session controls keep using `canEdit`.
- After a successful start, the work item's query is invalidated too, so the new status shows without a reload.

## Approaches considered

- **Weaver moves the item in the API's Start, after loom accepts (picked).** One place, enforced for every client (web, MCP, scripts). A rare failed move leaves a running agent on a to-do item, fixed by hand.
- Move the item before asking loom, undoing it on failure: rejected. The undo leaves extra history, and watchers may already have been notified of a change that gets rolled back.
- Web app only: rejected. MCP and script starts would skip it, the assignee rule wouldn't be enforced, and business rules belong in `service`.
- Auto-assigning the starter, or reassigning from someone else: dropped at the user's direction in favour of requiring the assignee.
- Having the Claude agent move the status through MCP: rejected by the user. It's slower, depends on the agent obeying, and would need a carve-out in the prompt.

## Builder's calls

- How Start reaches `WorkItemService.Update`: a narrow consumer-side interface on `AgentSessionDeps`, set by a setter in `api/cmd/server/main.go`. `WorkItemService` already holds the agent-session service through `SetAgentSessions`, so a constructor dependency would form a cycle. Choosing the in-progress status needs the workflow's statuses and transitions; put that lookup where it fits best, for example a small `WorkItemService` method such as `StartProgress` that wraps `Update`.
- Tests: service tests for the refusal (unassigned, assigned to another), the to-do → in-progress move, no move from in-progress/done/cancelled, no allowed transition, and a failed move still returning the session. Also a handler test for the 403 and `error_key`. E2E: the existing agent specs (`test/e2e/tests/workitems/agent-session.spec.ts`, `agent-close.spec.ts`, `agents-page.spec.ts`, `feed-need-yous.spec.ts`, `test/e2e/tests/projects/memories.spec.ts`) must assign the item to the starter first, and a new check covers the status move and the hint on an item that isn't yours.
- Update `docs/ARCHITECTURE.md`'s Loom agent sessions section with the assignee rule and the status move.
