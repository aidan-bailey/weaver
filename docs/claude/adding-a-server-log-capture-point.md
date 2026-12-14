# Adding a server log capture point

**Symptom:** something Weaver did on its own (a transition action, a session step, an assistant run, a retry) is missing from the Logs page, appears twice for one outcome, shows under no namespace, or carries text it should not.

**Cause:** an API call and a task run are captured for you (`middleware.Logging`, `Dispatcher.record`, `Scheduler.execute`), but an action is captured only where its code calls `recordActivity` (`api/internal/service/server_log_recorder.go`). A new action that does not call it leaves no trace, and nothing fails.

**Rule:** record each outcome of an action once, where its state change commits, through a nil-safe recorder in the service's `Deps`, with identifiers, names from a fixed set and an error key, and no text.

## When an action needs an entry

When Weaver does something with no request from a person behind it, or something a request sets off that a person would later ask "what happened?" about: a transition action, a step of an agent session's life, an assistant run, a queued start, a comment posted for a run. An API call needs nothing: `Logging` records it. A worker task needs nothing: the dispatcher and scheduler record each delivery and run, but not the per-item steps inside one, which are separate actions and need their own entries.

## Procedure

1. **Give the service an optional recorder.** Add `Log ActivityRecorder // optional: gets one server log entry per …` to the service's `Deps` struct (examples: `QueuedStartDeps.Log`, `TransitionOutputDeps.Log`, `AgentSessionDeps.Log` in `api/internal/service/`). Leave it nil in tests that do not care: `recordActivity` returns at once for a nil recorder, so existing tests pass unchanged.
2. **Build the entry from what the code already holds.** Start with `actionEntry(name, trigger)` (kind `action`, outcome `ok`, actor `system`), then set the IDs in hand: `WorkItemID`, `ProjectID`, `SessionID` or `ConversationID`, `UserID`. Never query the database for an entry, and never set `NamespaceID`, `NamespaceSlug`, `ItemDisplayID` or `UserEmail`: `serverlog.Resolver` looks those up in the pipeline, off your path, and it leaves an entry with no namespace when it cannot establish one. For a call a person made, `actorFromInfo(e, info)` sets the actor, user and key fields.
3. **Choose the fields.** `Name` is a dotted name from a fixed set, `<area>.<step>` (`session.close_requested`, `queued_start.dropped`, `transition.start_session`), never one built from user input. `Trigger` says what caused it: `ServerLogTriggerRequest` (a person's request), `…Transition` (a move's action), `…QueuedStart` (the worker retrying a queued start), `…Schedule` (a periodic task's step), `…Event` or `…Startup`. `Outcome` is `ok` unless it failed; `withOutcome(e, err)` sets the outcome and, for an error with a key, `ErrorKey`, and `withErrorKey(e, "<key>")` sets a key you name. `Metadata` holds small extras (from and to, a run ID, a step name), never text.
4. **Record once per outcome.** Call `recordActivity(ctx, s.log, e)` after the state change has committed, so a step that is retried records only the attempt that took effect, and a refusal that changed nothing records nothing when the code treats it as "nothing happened" (a prompt loom could not take records no entry; the one that is sent does). One outcome is one entry: where two paths reach the same ending, pick the one place that sees every ending and record there (`QueuedStartService.drop` says which ends of a queued start record elsewhere).
5. **Keep text out.** An entry carries identifiers, names from fixed sets, outcomes and error keys, never a prompt, an answer, tool input, a rendered template, an error's message or its `reason_params` (an error's parameter map can hold loom's rejection text). Take the key with `model.ErrorKey(err)`, as `withOutcome` does.
6. **Wire it in each `main`.** In `api/cmd/server/main.go` and, when the service is also built in the worker, `api/cmd/worker/main.go`, add `Log: activityLog,` to the `Deps` literal, where the neighbouring services have it. Pass the pipeline itself: a nil `*serverlog.Pipeline` stored in the interface field is not a nil recorder, and `recordActivity` would call it.
7. **Test it** in the service's own package, with `fakeActivity` (`api/internal/service/server_log_recorder_test.go`): set `Log` to it, drive the action once per outcome (ok, each error key, a retry), and assert `act.only(t, "<name>")` for the entry's name, trigger, outcome, error key and IDs. Run the text through `assertEntryHasNoText(t, e, "SECRET …")` with a secret planted in the input and the error. Keep a case where `Log` is nil and the action still works (`TestAgentSession_NoRecorderRecordsNothing` is the model).

## Traps

- **A second entry for one outcome.** The log is for finding what happened; two rows for one thing read as two things. Before adding a call, grep the action's path for `recordActivity` and `createTransitionActionEvent`: the latter already records every transition action's outcome.
- **A name built from data.** `Name` is what the page searches and groups by; a name carrying an ID or a title is a new name per row.
- **A namespace you set yourself.** An entry's namespace decides which admins see it. Set the item or project and let the resolver say.

## What the gates won't tell you

`make test-api` passes with an action that records nothing, two entries, or an entry that holds text: only a test that drives the action with a `fakeActivity` and plants a secret in its input catches them. The Logs page shows what was recorded, so a missing entry is found only by someone who looks for it.
