---
status: approved
item: ADEVT-747
---

# Home repository: agent sessions on items with no repository or several

## Intent

An agent session works in one repository, and today `pickRepo`
(`api/internal/service/agent_session.go`) refuses a session unless the item has exactly one
linked repository with a loom workspace. ADEVT-744's Triage stage has to run on exactly the
items that rule refuses: an item with no repository (linking one is Triage's job) and an item
with several (splitting it is Triage's job). Design runs on them too.

This item gives each project an optional **home repository**. A session on an item with no
linked repository, or with two or more, runs there when the start allows it, and its prompt
lists the item's linked repositories, which the agent reads with `read_code` and
`search_code` (both already in the `agent` MCP toolset, `mcp/toolset.json`).

## Decisions (Aidan, 2026-12-11)

1. Weaver enforces Implement's one repository, not the Implement prompt: a per-action switch,
   off by default, so every existing action keeps today's behaviour and no session starts only
   to refuse.
2. Hand starts fall back too: the Start dialog runs a session in the home repository.

## Goals

- An owner or admin sets and clears a project's home repository on the Repositories tab of
  project settings. It can name only a repository assigned to the project.
- Unassigning the home repository, deleting it, or moving the project to another namespace
  clears the setting.
- A `start_session` transition action with **may run in the home repository** on starts a
  session in the home repository on an item with no linked repository or with several.
  With the switch off (the default), the start is refused as today.
- A hand start (the Start dialog, or any `POST` to the start endpoint) always falls back.
  The dialog names the home repository as where the session runs; for an item with several
  repositories it still offers Split.
- The session's prompt names the home repository as where it runs and lists the item's
  linked repositories, or says it has none.
- With no home repository set, every start on such an item is refused exactly as today.

## Non-goals

- Epics (ADEVT-755).
- An item with exactly one linked repository: unchanged, including the refusal when that
  repository has no loom workspace. The home repository is never used for it.
- The stage prompts' text (ADEVT-750 to ADEVT-753), and turning the switch on in Dev
  Workflow's actions (ADEVT-750, ADEVT-751).
- An MCP tool to set the home repository, or showing it in `get_projects`.
- The switch on `prompt_session` actions. A `prompt_session` with `reuse_or_new` that has to
  start a session still needs exactly one repository.

## Anti-goals

- An existing workflow action that starts running in a repository nobody chose. The switch
  defaults to off and the migration sets it off on every existing row.
- The Start dialog showing one repository and the session starting in another. The server
  resolves the repository once, the same way for the dialog and the start.

## Approaches considered

Storage of the setting:

- **A column on `projects` with a composite foreign key to the assignment (chosen).**
  `projects.home_source_repository_id` with `FOREIGN KEY (id, home_source_repository_id)
  REFERENCES project_source_repositories (project_id, source_repository_id) ON DELETE SET
  NULL (home_source_repository_id)`. The database enforces "assigned to this project", and
  every path that deletes the assignment row (`UnassignRepo`, `MoveProject`'s
  `clearProjectRepoAssignmentsQuery`) clears the setting with no new code. Postgres 15 added
  the column list on `SET NULL`; the image is `pgvector/pgvector:pg16`. Without the list,
  Postgres would null `projects.id` too and fail.
- A flag on `project_source_repositories` with a partial unique index per project. Also
  self-clearing, but every read of the setting joins the assignments, and setting it takes
  two statements (clear the old flag, set the new) to dodge the immediate unique check.
- A plain column with checks in the service and explicit clears in each op. Every future
  path that removes an assignment must remember to clear it.

Where the dialog learns the repository: `LaunchOptions` returns the repository it resolved
(chosen), rather than the browser recomputing the fallback from the project's setting and the
item's links, which would be a second copy of `pickRepo`'s rules.

Setting it: a dedicated endpoint (chosen) rather than two more positional parameters on
`ProjectService.Update`, whose signature already carries a value and a clear flag per field.

## Design

### Data (one migration)

- `projects.home_source_repository_id UUID NULL` with the composite foreign key above.
  `project_source_repositories` already has `PRIMARY KEY (project_id, source_repository_id)`,
  which the key references.
- `workflow_transition_actions.allow_home_repo BOOLEAN NOT NULL DEFAULT false`, with
  `CHECK (NOT allow_home_repo OR action_type = 'start_session')`.
- The down migration drops both columns (the key and check go with them).

`DeleteRepo` (`api/internal/repository/label_reach.go`) only soft-deletes the repository, so
the assignment row and the key survive. It clears the setting itself, in its transaction:
`UPDATE projects SET home_source_repository_id = NULL, updated_at = now() WHERE
home_source_repository_id = $1`. Reads of the home repository still skip a soft-deleted
repository.

### Setting the home repository

- `PUT …/projects/{projectKey}/home-repository`, body `{"source_repository_id": "<uuid>"}` or
  `{"source_repository_id": null}` to clear. It returns the project.
- `ProjectService.SetHomeRepo(ctx, info, projectKey, repoID *uuid.UUID)`: project owner or
  admin. A non-nil ID must name a live repository assigned to the project, else the keyed
  error `project_home_repo_not_assigned` (422). The write is one `UPDATE`; a foreign-key
  violation from a concurrent unassign maps to the same error.
- The project response gains `home_source_repository_id` (omitted when unset), so the
  settings tab and any client can read it.

### Resolving the repository

`pickRepo(ctx, project, item, id, allowHome)` returns the repository, whether it is the home
fallback, and the item's linked repositories:

| Linked repositories | `allowHome` and a home repository set | Result |
|---|---|---|
| exactly one | any | unchanged: that repository; `agent_repo_not_linked` when `id` names another; `agent_repo_no_workspace` without a workspace |
| none | no | `agent_repo_not_linked` (as today) |
| two or more | no | `agent_multiple_repos` (as today) |
| none, or two or more | yes | the home repository; `agent_repo_no_workspace` without a workspace; `agent_repo_not_home` when `id` names another repository |

`agent_repo_not_home` is a new keyed error (422): the client expected another repository,
most likely because the home repository changed after the dialog opened.

- `Start` takes `StartAgentInput.AllowHomeRepo`. The hand-start handler sets it to true.
- `startForTransition` sets it from the action's `AllowHomeRepo`, which `ApplyTransitionAction`
  passes through. ADEVT-746 queues a `start_session` that finds the item's session closing in
  a new table, `agent_session_queued_starts`, whose row snapshots the start's inputs for a
  worker task to pass to `Start`. Agreed with that session: whichever branch merges second
  adds `allow_home_repo BOOLEAN NOT NULL DEFAULT false` to that table, sets it from
  `action.AllowHomeRepo` where the queued row is written, passes it as
  `StartAgentInput.AllowHomeRepo` in the worker's `Start` call, and renumbers its own
  migration (both branches take 000090). ADEVT-746 merged first, so this branch's migration is
  000091 and adds the queued-start column.
- `LaunchOptions` resolves with `allowHome` true (it serves the hand-start dialog only) and
  returns the result in a new `repository` field: `id`, `name`, `full_name`, `home` (bool),
  built through a response struct that names its fields, never by encoding
  `model.SourceRepo`.
- The session row's `source_repository_id` and `loom_workspace` are the home repository's.

### The prompt

`agent_prompt.tmpl`, when the session runs in the home repository:

- The Repository line ends with ", the project's home repository".
- A `## Repositories` section after the description says the session runs in the home
  repository because the item is linked to no repository, or to N, and lists the linked ones
  (full name and default branch), to be read with the weaver MCP tools `read_code` and
  `search_code`. With none linked, it says so.

A session in the item's one linked repository gets the same prompt as today, byte for byte.

### The per-action switch

`allow_home_repo` travels every path `post_output_as_comment` travels: the model, the
repository scan and writes, service validation (refused on any type but `start_session`, with
a keyed validation error), the admin API, the `save_transition_actions` MCP tool's schema and
`get_workflows` output, `web/src/api/transitionActionTypes.ts`, the admin action form, the
action row, and the assistant's proposal-approval view.

### The web

- **Repositories tab** (`ProjectRepositoriesTab`): a "Home repository" select over the
  project's assigned repositories plus None, shown to owners and admins, saving on change.
  A hint says what it does. Others see the current home repository as text. Unassigning a
  repository refetches the project, so a cleared setting shows at once.
- **Action form**: a "May run in the home repository" checkbox, shown for `start_session`,
  with a hint that an Implement-like action should leave it off. The row shows a small badge
  when it is on.
- **Start dialog** (`StartAgentModal`): with exactly one linked repository, unchanged.
  With none or several, it asks `LaunchOptions` with no repository:
  - Answered with a `home` repository: the usual form, headed by "Runs in
    &lt;repository&gt;, the project's home repository." With several linked repositories it
    lists them and keeps a "Split into N items" button. Start sends the resolved repository's
    ID, so a home repository changed in the meantime is refused, not silently used.
  - Refused with `agent_repo_not_linked` or `agent_multiple_repos`: today's views ("no
    repositories" text; the Split screen).
  - Any other failure: the localized error, and Start disabled. (Today a failed
    `LaunchOptions` only hides the pickers; in the fallback the dialog cannot know the
    repository without it.)

### Strings

New error keys `agent_repo_not_home`, `project_home_repo_not_assigned` and the
action-validation key, plus the UI strings, in `web/src/i18n/en.json` and every other locale.

## Tests

- Service: the `pickRepo` table above; `Start`'s prompt and session row in the fallback;
  `ApplyTransitionAction` with the switch on and off on items with none and two repositories;
  `SetHomeRepo` roles, refusals and clear.
- Handlers (the entry point a client hits): the home-repository endpoint (set, clear,
  unassigned repository refused, member refused); a hand start and `LaunchOptions` on items
  with none and two repositories, with and without a home repository; saving an action with
  the switch, and its refusal on another type.
- Repository: `DeleteRepo` clears the setting; a `TestDB_*` test (`make test-db`) that
  unassigning and moving the project null the column through the key, and the queries
  checked through `scripts/pg-scratch.sh`.
- The prompt's golden test, for the home fallback with none and with two linked
  repositories, and unchanged for one.
- MCP: `save_transition_actions` sends the field; `get_workflows` prints it.
- Web (Vitest): the dialog's mode helper and the action form's rule.
- E2E against the loom stub, one spec per acceptance criterion group: setting and clearing
  the home repository and the unassign clearing it; hand starts on both items naming the home
  repository, with Split offered for two; transition starts with the switch on (prompt
  checked through the stub) and off; refusals with no home repository.

## Calls made in writing this up (not discussed)

- "Live" means not soft-deleted. An archived repository (`source_repositories.archived`) can
  be the home repository; it still needs a loom workspace for a session to start.
- A linked repository without a default branch is listed by name alone, as the Repository
  line already does.

## Left to the builder

- Exact UI strings and hint wording, within the meaning above.
- The keyed error name for the switch on a non-`start_session` action, following the
  existing action-validation keys.
- Whether the `Repositories` prompt section sits before or after `## Labels`.
