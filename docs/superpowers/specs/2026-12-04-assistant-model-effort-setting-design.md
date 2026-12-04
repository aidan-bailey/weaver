---
status: approved
item: ADEVT-132
---

# Assistant model and effort as a system setting

## Intent

Admins can set the AI assistant's reasoning effort, and optionally its model, from System
Settings → Features, without editing `.env` and restarting the `assistant` container. New
assistant sessions use the configured values; with nothing configured, the runner's `.env`
values apply (`ASSISTANT_MODEL`/`ASSISTANT_EFFORT`, default `opus` at `medium`).

## Goals, non-goals

- Goal: an effort picker and a model field on the AI assistant card (`/admin/features`).
- Goal: a new `claude` process (a new chat, or one resumed after its idle stop) starts with the
  configured model and effort.
- Non-goal (owner's decision): chats with a running process keep the effort they started with;
  saving the setting restarts nothing.
- Non-goal: per-chat or per-user effort; a picker in the assistant panel.

## Approaches

1. **Send the setting with the turn (chosen).** The setting lives in `system_settings`; the API
   puts `model` and `effort` in every `assistant.TurnRequest`, and the runner uses them only when
   the turn starts a process, as it already does with `system_prompt`. Survives runner restarts,
   needs no new runner route, and mixed versions degrade to the `.env` values (an older runner
   ignores the fields; a newer runner treats empty fields as unset).
2. Push the setting to the runner on save. Rejected: the runner holds it in memory and forgets it
   on restart, the API must re-push it, and a save fails while the runner is down.
3. The runner reads the setting from Weaver. Rejected: the runner has no admin credential, only a
   per-user key while a chat runs.

## Design

- **Settings.** Two keys, each a JSON string: `assistant_model` and `assistant_effort`
  (`model.SettingAssistantModel`, `model.SettingAssistantEffort`). Unset (no row) means the
  runner's default; the card's "Default" choice deletes the row.
- **Shared validation.** The effort list (`low`, `medium`, `high`, `xhigh`, `max`) and the model
  name pattern move from `api/internal/assistant/runner/args.go` to `api/internal/assistant`, so
  the runner and the API check against one definition. `runner.LoadModelSettings` keeps its
  behaviour on top of them.
- **Saving.** `SystemSettingService.Set` checks both keys: the value must be a JSON string, the
  effort one of the list, the model matching the pattern. A bad value is a keyed validation
  error (`assistant_effort_invalid`, `assistant_model_invalid`), translated in every locale.
- **Sending.** `AssistantService.Send` reads both settings on every turn and sets
  `TurnRequest.Model`/`Effort` (`json:"model,omitempty"`, `json:"effort,omitempty"`). A missing
  row sends empty; a read error or a stored value that fails validation logs a warning and sends
  empty, so a broken setting falls back to the default instead of breaking the chat.
- **Runner.** `Manager.start` passes the request's model and effort to `ClaudeArgs`, each falling
  back to `Config.Model`/`Effort` when empty. The turn route rejects a value that fails
  validation with 400 (`bad_model` / `bad_effort`): the values become argv, so the runner checks
  them itself rather than trusting the caller.
- **Status.** `AssistantStatusView` keeps `model`/`effort` as the runner's `.env` values and adds
  `model_setting`/`effort_setting` (empty when unset). The card's info line shows the effective
  pair: the setting if set, else the runner's value.
- **Card.** Below the status line, when the assistant is configured:
  ```
  Effort  [ Default (medium) ▾ ]      Model  [ opus________ ] [Save]
  ```
  The effort select saves on change (Default deletes the row). The model field's placeholder is
  the runner's model; Save is enabled when the text differs from the stored value, and saving an
  empty field deletes the row. Both disable while a save is pending and when the assistant is not
  configured. Errors show through `getLocalizedError`.
- **Docs.** `docs/ARCHITECTURE.md` (AI assistant), `.env.template` and `MANUAL_INSTALL.md` say
  the Features card overrides the `.env` values for new sessions.

## Tests

- `api/internal/assistant`: the shared validators.
- Handler: `PUT` of each key with a bad value answers 400 with its error key, and a good value
  saves (`api/internal/handler/system_setting_test.go`).
- Service: `Send` puts the settings in the `TurnRequest`; unset, unreadable and invalid settings
  send empty; `Status` reports the settings.
- Runner: a request's model and effort override the config, empty falls back, and the turn route
  rejects bad values.
- E2E (`test/e2e/tests/admin/assistant.spec.ts`): pick an effort on the card, send a message, and
  the stub's recorded turn carries it; the stub records `model`/`effort`.

## Left to the builder

Component layout and copy beyond the sketch; test file placement within the packages above.
