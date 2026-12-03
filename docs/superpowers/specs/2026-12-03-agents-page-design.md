---
status: approved
item: ADEVT-44
---

# Agents page (ADEVT-44)

## Intent

A project member wants to see, in one place, which agents are running in the project right now:
which item each works on, in which repository, what state it is in and since when, and jump
straight to its conversation. Today an agent's state shows only on its own item (header badge,
Agent tab) and as a pill on List and Board rows (ADEVT-41).

## Goals

- An **Agents** entry in the project section of the left sidebar, between Repositories and Queues,
  and in the Cmd/Ctrl+K palette.
- The page lists the project's active agent sessions (not ended), newest first, each showing the
  work item (display ID and title), repository, status and when it started.
- Each row links to the work item's Agent tab (`items/:num?tab=agent`), the session view.
- The list follows sessions starting and finishing without a reload.

## Non-goals

- Ended sessions or a session history.
- A namespace-wide or cross-project list.
- Acting on a session from the page (reply, answer, stop).

## Constraints

- Session rows change only when the worker's `loom.sync` task reads loom (every 30 s), so the page
  reads Weaver's rows and never calls loom.
- Viewer access and up, as for `GET …/agent-sessions`.
- The Agent tab and the List/Board indicator hide while loom is off; so does the nav entry.
- No breaking change: the existing `GET …/agent-sessions` keeps its shape.

## Approaches

1. **New endpoint returning enriched active rows (picked).** `GET /{ns}/projects/{key}/agent-sessions/active`
   joins `loom_sessions` to `work_items` (not deleted, in the project) and `source_repositories`, filters
   `ended_at IS NULL`, and returns each session with the item's number and title and the repository's
   display name. One request renders the page.
2. **Frontend join over the existing endpoint.** Filter `GET …/agent-sessions` to active rows, then look
   up each item and repository by ID. The rows carry only UUIDs and items are addressed by number, so
   this costs a request per item. Rejected.
3. **Query parameter on the existing endpoint** (`?active=true` plus extra fields). Mixes two shapes
   behind one path and grows the List/Board payload. Rejected.

## Design

- **API:** `LoomSessionRepository.ActiveForProject(ctx, projectID)` returns `model.ActiveLoomSession`
  (the `LoomSession` plus `ItemNumber`, `ItemTitle`, `RepoName`, `RepoFullName`), newest first.
  `AgentSessionService.ListActiveForProject` checks `agentReadRoles`. `AgentSessionHandler.ListActive`
  returns `agentSessionResponse` fields plus `item_number`, `item_title`, `repository_name`
  (full name when set, else name; null when the repository is gone).
- **Web:** `projectNavItems` gains an `agentsEnabled` flag that adds `{base}/agents` (lucide `Bot`) after
  Repositories; `AppSidebar` and the navigation catalog pass `loom_enabled`. `ProjectAgentsPage` renders a
  table (Work item / Repository / Status / Started), using `AgentStatusBadge` and a relative time with an
  absolute-time tooltip; an empty state when nothing is active, and a note when loom is off. The query
  polls every `AGENT_POLL_IDLE_MS` (30 s) and is invalidated when an agent starts. `agents` joins the
  sections carried across a project switch.
- **Tests:** repository, service and handler tests; Vitest for pure helpers and the nav builder; an E2E
  spec against the loom stub (start, listed, link opens the Agent tab, ended session drops off).

## Left to the builder

Column widths, mobile layout (cards vs a scrolling table), and the exact empty-state copy.
