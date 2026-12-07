---
status: draft
item: ADEVT-288
---

# The assistant builds agentic workflows

## Why

Agentic actions (ADEVT-117/118) make a workflow transition start, prompt or end an agent session
when a person moves a work item across it. Setting one up means picking a type and session policy,
choosing context fields and writing a prompt template, for every transition that should do
something. That's slow, and it's easy to get wrong. ADEVT-288 lets an admin hand the job to the
Weaver assistant. The assistant can draft or improve one action's prompt, or propose actions for
the whole workflow. Nothing is saved until the admin approves each change in the assistant panel.
It is part of ADEVT-116 (agentic workflows).

## Goals

- From the agentic actions page (`/admin/workflows/:workflowId/actions`) an admin can ask the
  assistant about that workflow without typing IDs: the assistant is told which workflow is open.
- The assistant can read a system-wide workflow's statuses, transitions and actions, and the rules
  an action must follow.
- The assistant can create, update, disable, enable, delete and reorder actions. Each change waits
  for Approve or Deny, and its approval card shows what is being saved, in words the admin can
  check: the transition by status names, the settings, the full prompt, and for an update what
  changes.
- The server stays the judge of what is valid. Its keyed errors reach the model so it can correct
  itself.
- The guidance on how to design a workflow lives in a built-in global skill, `/agentic-workflow`,
  which admins can edit. The actions page has buttons that open the panel with a `/agentic-workflow`
  request filled in.

## Non-goals

- Editing workflow statuses or transitions through the assistant. Those edits can drop actions.
- Previewing a rendered prompt against a real work item (a possible follow-up:
  `preview_transition_prompt` on the ADEVT-121 renderer).
- Namespace- or project-scoped actions.
- The assistant running actions itself.
- Making the admin form (`web/src/utils/transitionActions.ts`) read the new options endpoint
  instead of its own copy. That's a reasonable follow-up, not this item.

## Anti-goals

- **An admin approving something they can't read.** A card that truncates the prompt, or names the
  transition only by UUID, defeats the approval step.
- **A card that trusts the model's description of the change.** Status names and the current
  action come from the API, never from text the model wrote into the tool call.
- **A third hand-kept copy of the action rules.** The rules live in `api/internal/model/transition_action.go`,
  in `allowedSessionPolicies` and in the web form's copy. The MCP server must not add another.
- **Guidance in the system prompt.** It goes in the skill, where admins can change it.

## Constraints from the repo

- `assistant.Event` (`api/internal/assistant/types.go`) changes together with
  `web/src/api/assistantTypes.ts` and `test/e2e/stubs/assistant/server.mjs`. Nothing compiles
  across the three (`api/CLAUDE.md`).
- Any change to the placeholder list, the context fields, the policy pairs or the prompt grammar
  must also change `web/src/utils/transitionActions.ts` (`api/CLAUDE.md`). This design adds the MCP
  tool descriptions' one-sentence grammar summary to that set (see §2).
- A user-facing validation error is a `model.NewKeyedError` with an `errors.<key>` in all nine
  locales. No new keys are expected. If one is added, it goes in every locale file.
- Every new UI string goes in `web/src/i18n/en.json` and the other eight locale files
  (`web/src/i18n/i18n.test.ts` enforces it).
- A tool test runs the handler against an `httptest` API through `useServer` (`mcp/CLAUDE.md`). An
  MCP tool changes with the API it calls, and `make test-mcp` runs with `make test-api`.
- Web unit tests cover pure modules only, with no DOM. UI behaviour is tested by E2E.
- Migrations are numbered. The next free number on `main` today is `000079`. If another branch
  takes it first, renumber at merge.
- The assistant and the transition-action API are both admin-only, so no new permission checks are
  needed. The new options endpoint sits under the admin router as well.

## Approaches

**Approval cards** (the main choice):

1. **The panel renders the card from the tool's input. Chosen by the admin.** The runner adds the
   tool call's input to the `approval_requested` event. The panel draws a dedicated card for each
   transition-action tool, and it looks up the transition's status names and the current action
   through the admin API. That gives status names, the full prompt and a diff, all from the
   server's data. It costs a new event field across Go, TypeScript and the stub, and the input is
   stored in the transcript.
2. A longer text summary from the runner, with `Summarize` printing several lines. It's smaller,
   but the runner has no database, so the card would show UUIDs instead of status names and could
   never show a diff. Rejected.
3. Display labels supplied by the model (a `transition_label` argument). The card would trust the
   model's text, which breaks an anti-goal. Dropped.

**Where the action rules come from** (my call; the item left it open):

1. **Serve them from the API. Chosen.** A new read endpoint returns the type → policies pairs, the
   context fields, the placeholders and the prompt limit, built from the Go values. `get_workflow`
   includes them in its result, so the model reads the live rules and the MCP server keeps no copy.
2. Pin a copy in the tool descriptions with a test. Rejected: `mcp/` is a separate Go module and
   can't import `api/internal/model`, so the test would have to read Go source as text.

## Design

### 1. API: the action rules

`GET /api/v1/admin/workflows/transition-action-options` (static segment, registered next to
`/statuses`, so chi matches it before `/{workflowId}`). Admin-only through the existing
`RequireAdmin`. A `TransitionActionService` method builds the response from
`model.TransitionActionContextFields`, `model.TransitionActionPlaceholders`, `allowedSessionPolicies`
and `maxTransitionActionPromptLength`, with no second list:

```json
{ "data": {
  "action_types": [
    { "type": "start_session",  "session_policies": ["new", "reuse_or_new"], "prompt_required": true },
    { "type": "prompt_session", "session_policies": ["reuse", "reuse_or_new"], "prompt_required": true },
    { "type": "end_session",    "session_policies": ["end"], "prompt_required": false }
  ],
  "context_fields": ["title", "description", "comments", "repositories", "relations", "labels", "sub_items"],
  "placeholders": ["title", "…", "url"],
  "prompt_max_length": 20000
} }
```

Action types come out in a fixed order (start, prompt, end), not in map order. No Go value holds
`prompt_required` yet: the rule is inline in `normalizeAndValidate` (every type but `end_session`
needs a prompt). My call: pull it into one helper that both `normalizeAndValidate` and the options
method call, so the rule still has a single source. A handler test sends the request through a chi
router, and a test pins that the payload matches the Go values.

### 2. MCP tools (`mcp/`)

Read tools, added to `assistant.ReadOnlyTools` (`api/internal/assistant/types.go`). Their names
start with `get_`/`list_`, so `assistantEventChangesData` already treats them as reads:

| Tool | Calls | Returns (markdown text, like the other tools) |
|---|---|---|
| `list_workflows` | `GET /admin/workflows` (existing `ListWorkflows`) | each system-wide workflow: name, ID, default flag, statuses (name, display name, category) |
| `get_workflow` `(workflow_id)` | `GET /admin/workflows/{id}`, then `GET …/transitions/{tid}/actions` per transition, then the options endpoint | name, ID, scope; statuses; each transition (ID, `From display name (name) → To …`) with its actions in order (ID, position, type, policy, enabled, post-output flag, context fields, **full prompt**); then a "Rules" section from the options endpoint |
| `list_transition_actions` `(workflow_id, transition_id)` | `GET …/actions` | that transition's actions in order, full prompts |

For a project-scoped workflow (`project_id` set), `get_workflow` returns the workflow and says that
actions can't attach to it. It doesn't fetch actions, since the API would refuse.

Write tools, which go through approval because they aren't on the allowlist:

| Tool | Calls | Arguments |
|---|---|---|
| `create_transition_action` | `POST …/actions` | `workflow_id`, `transition_id`, `action_type`, `session_policy?` (the server defaults it: `end` for `end_session`, else `reuse_or_new`), `prompt?`, `context_fields?`, `post_output_as_comment?`, `enabled?` |
| `update_transition_action` | `PATCH …/actions/{action_id}` | `workflow_id`, `transition_id`, `action_id`, then any of the create fields. Only the arguments given are sent: `"prompt": ""` clears the prompt, `"context_fields": []` clears the fields, `"enabled": false` disables |
| `delete_transition_action` | `DELETE …/actions/{action_id}` | `workflow_id`, `transition_id`, `action_id` |
| `reorder_transition_actions` | `PUT …/actions/order` | `workflow_id`, `transition_id`, `action_ids` (every action of the transition, in the new order) |

- The update tool must tell an omitted argument from an empty one (check the argument map for the
  key), because the PATCH treats them differently. Clearing the prompt only succeeds on an
  `end_session` action. On the other types the server answers `transition_action_prompt_required`,
  and that keyed error is the whole check: the tool and the card don't repeat it.
- The descriptions say what the tools are for and point at `get_workflow` for the rules ("call
  get_workflow first; its Rules section lists the valid types, policies, context fields and
  placeholders"). They don't list the values. They do carry one sentence on the grammar:
  `{{name}}` inserts a placeholder, and `\{{`/`\}}` write a literal `{{`/`}}`. (The item said a
  literal `{{` can't be escaped. That's out of date: `tokenizePromptTemplate` supports the escapes.)
  Add `mcp/tools.go` to the `api/CLAUDE.md` rule on changing the grammar together.
- **Errors:** an API error becomes a tool error (`mcp.NewToolResultError`) whose text includes the
  `error_key` and `params` as well as the message, e.g.
  `transition_action_policy_mismatch: … (type=start_session, policy=reuse)`. Today `doRequest`
  keeps only `message`. Read `error_key`/`params` from the error body, at least on the paths these
  tools use.
- Tests cover each tool through `useServer`: argument parsing (including omitted vs empty on
  update), the request path and body sent, the result text, and an error that keeps its key.

### 3. Approval events carry the tool's input

- `assistant.Event` gets `Input json.RawMessage \`json:"input,omitempty"\``, set only on
  `approval_requested`. `Manager.RequestApproval` already has the input. It's attached for every
  approval, not only these tools, so later cards can use it, and it's left out when it is over
  128 KiB (a 20,000-character prompt is at most 80 KB in UTF-8; the approval socket already caps
  requests at 1 MiB). The one-line `Summary` stays as it is.
- The API stores it with the approval message: `assistant.go`'s `handle` adds `"input"` to the
  approval content, next to `summary`. The conversation view returns stored content as it is.
- Web: `AssistantEvent.input?: unknown` and `TranscriptItem.input?: unknown`, filled from the live
  event (`applyAssistantEvent`) and from stored content (`itemFromMessage`).
- Stub: `askApproval` takes an `input` and emits it.

### 4. Approval cards in the panel

`ApprovalCard` keeps its frame (border, Approve / Deny / Approve all) and picks a body by
`item.tool`. The four transition-action tools get a `TransitionActionApproval` body, and every
other tool keeps today's summary line. Once answered, every card collapses to today's one-line
summary and outcome.

A pure module (`web/src/utils/transitionActionApproval.ts`, unit-tested) turns `(tool, input,
current action list)` into a view model. The card component fetches the data it needs with the
existing hooks: `useWorkflow(workflow_id)` for statuses and transitions, and the transition's action
list (`transitionActionsKey`), which is shared with the actions page's cache.

| Change | Card shows |
|---|---|
| create | "New action on *From → To*" with the workflow name; type and policy (translated labels as the form uses them); context fields; enabled; post output as comment; the full prompt |
| update | "Change the *type* action on *From → To*": each changed setting as old → new; the prompt as a line diff (`diff` package, already a web dependency) when it changes, or "Prompt cleared" when the input sends `""` |
| update with only `enabled: false` | "Switch off the *type* action on *From → To*". It stays configured and can be switched back on. |
| update with only `enabled: true` | "Switch on the *type* action on *From → To*" |
| delete | "Delete the *type* action on *From → To*", plus the first ~300 characters of its prompt |
| reorder | "Reorder the actions on *From → To*": the new order as a numbered list of type plus the start of each prompt |

- Prompts over ~12 lines start collapsed, with an Expand toggle, and render as preformatted text
  (React escapes it; it is never rendered as markdown or HTML).
- **Fallbacks.** While the lookup is loading, or if it fails, the card still shows what the input
  holds, with the transition as its ID, and the buttons stay usable. If the input is missing or
  unparseable (an older transcript, or an input over the cap), the card shows the summary line.
  An update or delete whose action no longer exists says so.
- "Approve all in this chat" keeps working as today. The skill asks for a yes on the plan first
  (§7).

### 5. Page context for the actions page

- **Web:** `pageContextFromLocation` maps `/admin/workflows/:id/actions` to
  `{ page: 'workflow_actions', workflow_id: id, path }`, checked before the `GLOBAL_SECTIONS` early
  return. `AssistantPage` gains `'workflow_actions'` and `AssistantPageContext` gains
  `workflow_id?`. Unit tests in `assistantContext.test.ts`.
- **Chip:** on that page the context chip reads "Agentic actions · *workflow name*" (translated),
  with the name from `useWorkflow`, the same query the page already runs. Today `contextLabel`
  returns null without a project, so the panel computes this label.
- **API:** `model.AssistantPageContext` gains `WorkflowID string \`json:"workflow_id,omitempty"\``,
  and the page list comment gains `workflow_actions`. `validatePageContext` keeps it only when it
  parses as a UUID (`validUUID`), as it does for milestone and queue IDs. `preambleFor` loads the
  workflow through a new small interface the service declares (a `GetByID`). `PreambleRefs` gains
  the workflow. `preamblePage` renders:
  - found, system-wide: `agentic actions for workflow "<name>" (<id>) (<base>/admin/workflows/<id>/actions)`;
  - found, project-scoped: the same, plus `(project workflow: actions can't attach to it)`;
  - not found, or the lookup failed: `agentic actions for workflow <id>`.
  The name goes through `cleanText`. Tests sit beside `assistant_preamble_test.go`.

### 6. Entry points on the actions page

- **Opening the panel with a draft.** The assistant panel context gains
  `openWithDraft(text: string)`. It opens the panel, selects the General tab (only General sends
  the page context), and puts `text` in the input with the cursor at the end. It doesn't send:
  the admin edits and sends. If General is mid-turn, the text waits in the input as usual.
- **Buttons**, shown only when `available` (admin and `assistant_available`), and not on a
  project-scoped workflow:
  - **Suggest a workflow** in the page header: `/agentic-workflow suggest agentic actions for the
    transitions of this workflow`.
  - **Draft with assistant** on a transition with no actions: `/agentic-workflow draft an action
    for the <From → To> transition`.
  - **Ask assistant** on each saved action row: `/agentic-workflow improve the prompt of the <type>
    action on <From → To> (action <id>)`. My call: the ID is in the prefill, so the assistant finds
    the right action when a transition has several. The admin never types it.
- The prefill text after the command is a translated string. The `/agentic-workflow` token is
  never translated.
- My call: if `agentic-workflow` isn't among the skills in effect (an admin deleted or renamed it),
  the buttons prefill the same request without the `/agentic-workflow ` token. The button still
  works, just without the skill's guidance.
- New strings (three button labels, three prefill templates, the chip label, the card texts) go in
  all nine locales.

### 7. The built-in `/agentic-workflow` skill

Migration `000079_seed_agentic_workflow_skill` (up and down), following `/new-item` in
`000076_create_assistant_skills.up.sql`. It inserts a global skill `agentic-workflow` at version 1,
with `created_by` NULL and one `assistant_skill_versions` row with `edited_by` NULL, so the UI shows
"Weaver". The down migration deletes the skill (its versions, then the skill) only if it is still
at version 1, so an edited skill survives a rollback. Description: `Draft agentic actions and
prompts for a workflow's transitions`.

Body:

```markdown
Help an admin set up the agentic actions on a system-wide workflow: what runs when someone moves a
work item across a transition. Every change you make waits for the admin's approval.

1. Work out the workflow: the one in the page context (the agentic actions page names it), or the
   one the admin names. Otherwise call `list_workflows` and ask which. Actions attach only to
   system-wide workflows: if it belongs to a project, say so and stop.
2. Call `get_workflow` before suggesting anything. It returns the statuses, the transitions with
   their IDs, each transition's actions, and the valid action types, session policies, context
   fields and placeholders. Use only what it lists.
3. To propose actions for the whole workflow, first show the plan as a table: transition, action
   type, session policy, context fields, and a one-line summary of the prompt. Change nothing until
   the admin says yes. Then make the changes one at a time, so each gets its own approval.
4. To write or improve one action's prompt, show the new prompt in full and say what changed and
   why before you update it.
5. Follow how work moves: start a session where work begins (e.g. Open → In Progress), prompt that
   session as work moves on (In Progress → In Review), and end it where work finishes
   (In Review → Done). Prefer `reuse_or_new` for moves backwards (In Review → In Progress), so the
   rework prompt still runs if the session has ended. Point out transitions that skip a step
   (Open → Done): they need their own action, or nothing runs.
6. Keep prompts focused. A `{{placeholder}}` puts a field in the prompt's text; a ticked context
   field is appended under "Work item context" instead, so don't do both for one field. Tick only
   what the agent needs: a long description or comment thread can make the prompt too large to send
   (`transition_action_prompt_too_large`). A start_session action already shows the title and
   description. At most one action per transition can post its output as a comment.
7. If the server rejects a change (an unknown placeholder, a policy that doesn't fit the type, a
   prompt over the limit), fix it and try again. If you can't, tell the admin why.
8. When the admin wants an action gone but might want it back, offer to switch it off
   (`enabled: false`) instead of deleting it.
9. Finish with a short summary of what changed, and link the workflow's agentic actions page when
   the page context gives its address.
```

A migration test isn't the pattern here (`/new-item` has none). E2E covers the skill existing after
migrating and being invoked (§8).

### 8. E2E

The stub (`test/e2e/stubs/assistant/server.mjs`) gains a scripted path, triggered by words in what
the person typed (after the skill block and page context are stripped, as today):

- It reads the workflow ID from the turn's page-context block, finds a transition with
  `GET /api/v1/admin/workflows/{id}` using the conversation's Weaver key, and asks approval for
  `create_transition_action` with a real input (`input` on the event). If allowed, it `POST`s that
  input to the API and replies. If denied, it replies without writing.
- A second trigger asks approval for `update_transition_action` on an existing action with a new
  prompt, and applies it if allowed.

A new spec, `test/e2e/tests/admin/assistant-agentic-workflow.spec.ts`:

- The `/agentic-workflow` skill is listed among the global skills after migrating.
- On the actions page, **Suggest a workflow** opens the panel with the prefilled
  `/agentic-workflow …` text, and the chip names the workflow. After sending, `/__stub/turns` shows
  the preamble line naming the workflow and the skill block.
- The create card shows the status names, the type, policy and full prompt. Deny leaves the
  transition without actions. Approve, and the action appears on the page without a reload.
- The update card shows the prompt diff. Approve, and the row shows the new prompt.
- **Ask assistant** on an action and **Draft with assistant** on an empty transition prefill their
  texts.

Use the existing assistant spec's setup (enable the assistant, admin login) and the
transition-actions spec's workflow fixtures.

### 9. Docs

- `docs/ARCHITECTURE.md`: under "AI assistant", say that approval events carry the tool input and
  that the panel renders dedicated cards for transition-action tools. Under "Transition actions",
  add the options endpoint, the MCP tools, the `workflow_actions` page context and the
  `/agentic-workflow` skill.
- `api/CLAUDE.md`: add `mcp/tools.go`'s grammar sentence to the grammar-change rule (§2).

## Left to the builder

- How `doRequest` exposes `error_key`/`params` (a richer error type or a formatted string), as long
  as existing tools' error text doesn't regress.
- `get_workflow`'s exact markdown layout.
- The card's layout and component split, within the content in §4.
- How `openWithDraft` reaches `AssistantInput`'s text state.
- The stub's trigger words and how the spec seeds its workflow.
- Whether `Summarize` gains `action_id` as an identifying key for a tidier collapsed line.

## Acceptance (from the item)

- From the actions page the admin drafts or improves a prompt without typing IDs.
- The assistant reads a system workflow's statuses, transitions and actions.
- It proposes a full workflow as a table and changes nothing before a yes.
- It creates, updates, disables, deletes and reorders actions, each behind a card showing §4's
  details. Deny changes nothing.
- Invalid input comes back as a keyed tool error, and the model corrects it.
- Project-scoped workflows are refused (`transition_action_project_workflow`, and `get_workflow`
  says so).
- `/agentic-workflow` exists after migrating, the entry points invoke it, and an admin can edit it.
- The three ADEVT-116 example transitions (Open → In Progress, In Progress → In Review, In Review →
  Done) can be set up end to end. This is checked by hand with the real assistant, since the stub
  only scripts turns.
