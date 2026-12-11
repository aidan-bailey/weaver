# Assistant runs: the approval rule and a run's lifecycle

**Symptom.** A run (a `run_assistant_skill` transition action) refuses a call or a field a skill needs, with a refusal chip in the item's chat and the skill's hand-off saying so; a run that sits `running` until the timeout, or ends as `failed` with `chat_stopped`; two writers that both seem to end one run; a "Refused" card that the panel's user can click.

**Cause.** A run has nobody to approve its calls, so `assistant.DecideUnattended` (`api/internal/assistant/unattended.go`) answers each `approval_requested` event of its turn from allowlists: a tool or field not listed is refused. The allowlists name the tools and fields of `mcp/`, a separate Go module, so nothing compiles between the two. The run's state also has two writers that can race (the timeout and the turn-end hook).

**Rule.** Classify every new `update_items` or `create_items` field and every new write or delete tool of the `assistant` set in `DecideUnattended`, and keep a run's terminal write conditional.

## Classifying a new tool or field

1. Add the tool to `mcp/toolset.json` or the field to the tool's input schema (`mcp/tool_update_items.go`, `mcp/tool_create_items.go`).
2. `TestDecideUnattended_ClassifiesEveryAssistantWriteTool`, `TestDecideUnattended_ClassifiesEveryUpdateItemsField` and `TestDecideUnattended_ClassifiesEveryCreateItemsField` (`api/internal/assistant/unattended_test.go`) now fail, naming it. They read the `mcp/` files from disk.
3. Classify it in `unattendedTools` (a tool: allowed, refused or inspected), or in `updateItemsFields` / `createItemsFields` (a field a run may set), or leave it out of both to keep refusing it. `status`, `assignee` and `due_date` stay in `unattendedForbiddenFields`: a run never changes who owns an item, when it is due or how far it has got. Add a row to the table in `api/internal/assistant/unattended_test.go`.
4. A new refusal reason (not a new field or tool, which reuse `fields`, `unknown_field` and `tool`) is a `RunRefused*` constant with its key under `assistant.autoApproval.reasons` in every locale.

Traps:
- `schemaProperties` reads the schema source with a regexp for lines that start `"name":{`. Reformatting a schema file fails the test with "found no schema property"; reformat back or update the regexp.
- A nested property that starts a line (as `target` does under `create_items`' `relations`) must be listed as nested in the test, or it fails as an unclassified field.
- A field refused as unknown stops the skill using it with no error to the mover: the model reads the refusal and says so in its hand-off, and the run is `done`. The classification tests are the only thing that notices.

## A run's lifecycle

- `AssistantRunService` (`api/internal/service/assistant_run.go`) queues and dispatches; `AssistantService.StartRun` (`api/internal/service/assistant_run_turn.go`) sends the turn; the consumer in `api/internal/service/assistant.go` (`handle`) answers the approvals and, at the turn's end, calls `RunTurnEnded`.
- The conversation's state carries a run mark (run ID and turn generation), set before `SendTurn`. `handle` decides an approval as the run's only while the mark's generation is the state's and a turn is in flight. `AssistantService.Answer` answers `assistant_approval_gone` to the panel whenever the chat carries a mark, in flight or not: `Recover` reattaches a mark before `ResumeConsumers` marks its turn in flight, and an answer in that gap would reach the run's process. A mark that is lost (New chat, Close, the assistant switched off, an idle stop) ends the run with `chat_stopped`.
- **The first terminal write wins.** The timeout (`endOverdue`), the turn-end hook (`RunTurnEnded`), a start failure and `Recover` all end a run with `WHERE state = 'running'` (`EndRunning`) or `'queued'` (`EndQueued`), and each acts and notes the failure only when its write changed the row. The timeout marks the run `failed` first and stops the process second: the stop makes the runner end the turn, the hook then finds the row no longer `running` and leaves it. Ending a run in two steps (mark, then note) from a new path without the conditional write double-posts the failure comment or overwrites `done` with `failed`.
- A run is marked `running` just before its turn is sent, so a second pass cannot send it too. Any other start error ends it `failed` with the failure note. A run whose chat or runner cannot take the turn (busy chat, runner unreachable, full live-chat cap) goes back to `queued` and is tried on a later pass, and an unreachable runner ends the pass there, so an outage does not reopen every queued run's chat each pass; `Requeue` answers a conflict when a newer move queued the same action meanwhile, and the old run is then `cancelled`.
- The hooks run on their own goroutines, holding no lock: `RunTurnEnded` stops the process, whose exit event the calling consumer must still read. It stops an idle chat even when its own write changed nothing (the run failed to start after its turn was sent, or timed out), or the process holds one of the mover's live chats until the runner's idle stop.
- Specs: `test/e2e/tests/admin/assistant-runs.spec.ts` runs the whole path against the stub runner (`test/e2e/stubs/assistant/server.mjs`: a skill named `stub-run` asks approval for three calls, `stub-run-fail` ends its turn with an error).
