---
status: approved
item: ADEVT-403 (parent ADEVT-370)
---

# Account picker in the Start agent dialog

## Intent

A member starting an agent on a work item picks which of loom's Claude
accounts the session runs on, seeing each account's 5-hour and weekly
plan usage, so they can start on an account with headroom. Today loom's
workspace default always applies. Loom's half (ADEVT-402) is merged:
`GET /api/v1/launch-defaults?workspace=<name>` is on the integration
listener and returns `account` (the default), `accounts`, `usage` and
`usage_stale_after_s`.

## Goals

- The dialog offers loom's accounts for the workspace of the item's
  repository, the default preselected, each with its usage; a stale sample
  is marked.
- The chosen account reaches loom's create request as `account`.

## Non-goals

- Workflow `start_session` actions: they keep the workspace default
  (`agent_session_transition.go` never sets the account).
- Model, permission mode or effort choices, which `launch-defaults` also
  returns.

## Anti-goals

- A start that fails because the picker could not load. The picker hides
  with fewer than two accounts or when the call fails, and the start then
  leaves `account` out so loom uses its default.

## Constraints

- The browser can't call loom: loom's integration token stays on the
  server, so Weaver serves the options.
- Loom's create answers 400 for an unregistered account; that surfaces in
  the dialog as the existing `loom_rejected` error.
- A loom older than ADEVT-402 refuses `launch-defaults`; that is the
  "call fails" case and hides the picker.

## Approaches

- **A: a native dropdown (picked).** Matches the Repository select above
  it, keyboard-native and compact; options are text only, so usage shows
  as `work (default) · 5h 42% · 7d 18%` and staleness as a word.
- **B: a radio list with usage bars.** Easier to compare headroom, with
  amber for a hot window and greyed stale samples; more vertical space and
  a new pattern in the dialog.

The owner picked A.

## Design

- `loom.Client`: `CreateRequest.Account` (`json:"account,omitempty"`) and
  `LaunchDefaults(ctx, workspace)`, which decodes `account`, `accounts`,
  `usage` (`account`, `plan`, `five_hour`/`seven_day` as `{pct, resets_at}`
  or null, `at`) and `usage_stale_after_s`, and nothing else.
- Service: `AgentSessionService.LaunchOptions(ctx, info, projectKey,
  itemNumber, repoID)`: requires owner/admin/member (not the assignee),
  resolves the workspace with `pickRepo` as Start does, calls loom, and
  maps loom errors through `loomError`, except a 404 (a loom older than
  ADEVT-402), which is a 503 `loom_launch_defaults_unsupported` rather than
  a 500 (builder's call). `StartAgentInput.Account`
  (trimmed) goes into the create request.
- Route: `GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session/launch-options?source_repository_id=<uuid>`,
  answering `{account, accounts, usage, usage_stale_after_s}`; the start
  body gains `account`.
- Web: `StartAgentModal` fetches the options keyed on the selected
  repository. With two or more accounts it shows an Account select, loom's
  default preselected (the first account if the default isn't listed);
  each option reads `<name>[ (default)] · 5h <pct> · 7d <pct>[ · stale]`,
  `reset` for a window whose reset time has passed, a null window left
  out, and `no usage yet` for an account with no sample. A sample is stale
  once it is at least `usage_stale_after_s` old. While the picker shows,
  the selected account is always sent, the default included.

## Left to the builder

- Names of the helpers and query key; the i18n key names (added to every
  locale).
- The E2E loom stub gains `launch-defaults` and records each create's
  `account`, so a spec can check the account reached loom.
