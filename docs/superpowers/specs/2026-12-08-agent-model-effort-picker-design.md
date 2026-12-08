---
status: approved
item: ADEVT-42
---

# Model and effort pickers in the Start agent dialog

## Intent

A member starting an agent on a work item picks the Claude model and effort
level the session runs with, so a simple item can run on a cheaper or faster
model and a hard one on a stronger model, and sees on the running session
what it runs with. Today loom's workspace settings always apply. (The owner
didn't give the reason; matching the model to the job is my reading.)

## Goals

- The Start dialog offers a Model picker and an Effort picker, with loom's
  workspace defaults preselected, so Start works without touching them.
- The chosen values reach loom's create request as `model` and `effort`.
- The agent pane's header shows the model and effort the session was started
  with.

## Non-goals

- The branch prefix (in the item's title): loom's integration API takes none
  on create, so it waits on a loom change. The owner set it aside.
- Permission mode, which `launch-defaults` also returns.
- Workflow `start_session` actions: they keep the workspace defaults, store
  no model or effort, and show none (as they keep the default account).
- Showing the model and effort on the Agents page, the Feed or archives
  (the API sends them with every session; the UI shows them in the pane only).

## Anti-goals

- A start that fails because the options could not load. A picker hides
  when loom offers no choices or the call fails, and the start then leaves
  that value out so loom uses its default, as the Account picker does.
- A header that claims a model the session may not have: when Weaver sent
  no value it shows nothing.

## Constraints

- Loom already does its half (ADEVT-402): `GET /launch-defaults` returns
  `model`, `models`, `effort`, `efforts` beside the account fields, and
  `POST /sessions` takes `model` and `effort`, answering 400 for a value
  outside its lists (surfacing as the existing `loom_rejected` error).
- Loom's lists are `config.ClaudeModelAliases()` (`default`, `sonnet`,
  `opus`, `fable`, `haiku`) and `config.ClaudeEfforts` (`default`, `low`,
  `medium`, `high`, `xhigh`, `max`). `default` passes no flag, so Claude
  Code's own setting applies; an unset workspace setting reads `default`.
- Loom's Session object reports `account` and `branch` but no model or
  effort, so Weaver stores what it sent.
- The browser can't call loom; Weaver serves the options (the existing
  launch-options route).
- Additive API changes only: new optional request fields, new response
  fields.

## Approaches

- **A: two dropdowns side by side, always shown, below Account (picked).**
  The choice is in view before Start, matching the Repository and Account
  selects; one more row in the dialog.
- **B: a collapsed "Launch options: opus · high" line that expands into the
  dropdowns.** The dialog stays as short as today, but the choice is hidden
  unless opened, easy to miss when picking the model is why you're there.

The owner picked A. Storage has one sensible way: loom reports neither value
back, so Weaver records what it sent on its session row.

## Design

- **Loom client** (`api/internal/loom/client.go`): `LaunchDefaults` also
  decodes `model`, `models`, `effort`, `efforts` (nil lists become empty);
  `CreateRequest` gains `Model` and `Effort`, both `omitempty`.
- **Migration**: `loom_sessions` gains nullable `model` and `effort` text
  columns; `model.LoomSession` and the repository read and write them.
- **Service**: `StartAgentInput` gains `Model` and `Effort`, trimmed and
  length-capped (a validation error over the cap; loom checks membership).
  Start stores them on the row it records first (null when empty) and puts
  them in the create request. `LaunchOptions` is unchanged: it returns the
  wider `loom.LaunchDefaults`.
- **Handler**: the start body gains `model` and `effort`; the session
  response gains `model` and `effort` (null when not sent); the
  launch-options response gains the four loom fields.
- **Web**: `StartAgentModal` shows Model and Effort selects in one row below
  Account. Each shows when loom's list is non-empty, preselects loom's
  default (the list's first entry when the default isn't listed), and marks
  it `(default)` as the account picker does. The `default` value reads
  "Claude decides". While a picker shows, its selection is always sent,
  the default included. The pane header shows the stored values beside the
  branch, `default` as "Claude decides", and nothing for a null value.
- **E2E**: the loom stub's `launch-defaults` returns loom's real lists and
  non-`default` defaults, and records each create's `model` and `effort`. A
  spec starts with a changed model and effort, checks they reached loom and
  that the pane shows them.

## Left to the builder

- Helper, query and i18n key names (every locale), the length cap, and the
  header's exact wording.
- Whether the selects share a two-column grid or a flex row, provided they
  stay side by side at the dialog's width.

## My calls

- "Claude decides" for `default`, and `(default)` for loom's workspace
  default, so the two never read "default (default)".
- A workspace whose program isn't Claude still shows the pickers (loom
  returns its lists whatever the program and ignores them at launch);
  Weaver can't tell the program from `launch-defaults`.
