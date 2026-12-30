# A message sent while the assistant replies

**Symptom:** a message sent to the assistant is read twice, shows twice (a waiting row beside its bubble), stays waiting for ever, or reads "Not delivered" though it was read. Or a chat never goes idle, or a Stop cuts the wrong turn.

**Cause:** three parties know a part of where a message is. The API keeps the waiting messages in a table, the runner knows what it wrote to Claude Code, and Claude Code says when it has read a line. Any answer between them can be lost, and any of them can restart.

A *line* is one user message written to a `claude` process, with an id of its own.

**Rule:** a waiting message loses its line id only when the runner says `cancelled` of that line, and one that has a line id is never written under another. Claude Code ignores the id of a line whose turn is over, in a resumed process too, so the same id twice is safe and two ids are not: the model reads the message twice, and a write tool may run twice. When in doubt, keep the id and ask the runner.

What Claude Code does with a line is recorded in `api/internal/assistant/runner/testdata/SPIKE.md`, "Mid-turn messages and interrupt". The other chat in the dock follows other rules: [`agent-chat-sends.md`](agent-chat-sends.md).

## The message's states

A message sent with no turn running is a turn of its own: a transcript row, stored before the runner is called and taken out again if the send fails. Without a `mode` it is refused while a turn runs (`assistant_turn_in_flight`). With a mode it waits, as a row of `assistant_waiting_messages`:

| State | Meaning | What moves it on |
|---|---|---|
| `held` | In the API's list only | A delivery (`markHanded`) picks it with `nextWaiting` and makes it `handed`, or the person cancels it |
| `handed` | Given a line id and written, or about to be; not read yet | The runner's `line` event: `started` makes it a transcript row (`TakeWaiting`), `cancelled` sends it back to `held` after a now's interrupt, else to `failed` (`settleDropped`) |
| `failed` | Its process ended first, or the runner refused it | **Retry** (`RetryWaiting`) or **Dismiss** (`CancelWaiting`) |

- **Claude Code has at most one line it has not started.** Everything else waits in the API, where it can still be cancelled and reordered.
- **`nextWaiting` is the one rule for who goes next:** nothing while a line is unread, then the first row that may go. A next step waits for an open approval, a `when_finished` for a free process.
- **A held row with a line id may have been written.** It goes before all others, the view shows it as `handed`, and it can't be cancelled.
- **Every change to the list is made under the chat's view lock and ends in `publishWaiting`.** Start a delivery after anything that may let a message go. When a step fails, call `deliverLater`: it tries again in 5 s and asks the runner first. A message no event will move, with neither call made, waits for ever.
- **Two functions write a waiting message, both holding the conv lock:** `deliverLocked`, and `sendLocked` for a Retry in an idle chat and a now after a kill. In the second, `storeTurn` keeps the line id the row has.

## The line id

- **It is not the message's id,** because the two can have to part. After a drop the same process ignores the old line id without a word, so Weaver gives that message a new one. After a Retry the message must keep the old one.
- **The runner remembers the lines a chat was given,** across the chat's processes (`lineList` in `api/internal/assistant/runner/lines.go`): every unfinished one and the last 50 finished. It never writes one of them again, and answers with the line's state instead. `GET /v1/conversations/{conversation}/lines/{line}` asks about one.
- **State `""` means that this runner doesn't know the line:** it was never given, it was still queued when its process ended, or it was given before the runner restarted or more than 50 finished lines ago. That is no proof that it was not read, so the message keeps its id. Only `unread` takes it as one, for a `handed` row and a runner that has not restarted since.
- **The runner is asked about the line** before a Retry (`checkUnwritten`) and after a Retry that got no answer (`followDoubt`), both through `followLine`. If it has the line, nothing is sent: the message is followed as if its send had been answered, and a Retry answers 409 `assistant_message_not_waiting`. If the line was `cancelled`, the message loses the id and a Retry sends it.
- **After an interrupt that ended in a kill, `unread` asks about it first.** A dropped line is sent again, under a new id, and so is a `handed` one that the same runner doesn't know, under its own. Any other reads failed, and its Retry asks about it first.
- **A delivery that failed,** refused or not answered, asks for the runner's list of processes instead (`writeFailed`): with the line on it the events tell the rest. If the process is there without the line, the message is held and written again under the same id, or fails if the runner refused it (`assistant.IsRefusal`). If the process is gone, its messages fail, unless events of it are still to come: then those decide.
- **`assistant.Answered` tells a refusal from a lost answer.** After a timeout or a 5xx the request may still arrive.

## Stop, and a message sent now

- **Stop** is a plain interrupt. The chat and its process stay, a handed line starts by itself, and held ones follow.
- **A now is an interrupt, then the line** (`goNow`), not Claude Code's `"priority":"now"`, which had the model call the stopped tool again. The message goes first on the list, and `cancel_queued` drops a line that is already handed, whose message is held again.
- **No line is written while an interrupt is out** (`interrupting`), and one now interrupts once. A second interrupt would stop the message's own turn.
- **The runner waits for the opening line to start before it interrupts,** since an interrupt before that drops the line too. If Claude Code does not answer, the runner kills the process, and `sendAfterKill` sends the now message as a turn on a new one.
- **An approval card is closed after the stopped `result`, never before the interrupt is written.** Closing it answers Claude Code with a refusal, and the turn would carry on.
- **A run's turn can't be steered.** `can_steer` is false in the view, and a send with a mode, Stop, Send now and Retry answer `assistant_steer_unavailable`. So does a chat on an older runner, which has no `steer` in its live list (`checkSteer`). While the runner does not answer, `can_steer` is false too, but a send with a mode, Send now and Retry answer `assistant_runner_unreachable`.

## The two snapshot events

`user_message` (a stored message) and `waiting` (the whole list, and whether the chat is busy) come from the API, not the runner, and have no sequence number.

- **They can arrive twice.** The hub (`subscribe` in `api/internal/service/assistant_hub.go`) replays one by its place in the ring: unless a numbered event the tab already has follows it. So applying one twice must change nothing, and a `user_message` the tab already shows still says that its turn runs: a `waiting` from before it, replayed first, can have said idle. An event that adds to something needs a number.
- **`user_message` names the row it was, in `waiting_id`.** The browser drops the row and adds the bubble in one step. Without the field both show until the next `waiting`.
- **`assistant.Event`, `web/src/api/assistantTypes.ts` and the assistant stub change together.** Nothing compiles across them.

## What frees a chat

- **`turn_done` ends a turn, not the work.** With `busy` another line follows. The chat is free after a `turn_done` without it, or after `idle`, which the runner sends when a dropped line leaves the process free.
- **The API keeps the turn in flight for a message that goes next** (`keepsTurn`), so no tab reads the chat as idle in between. If that message is cancelled, `publishWaiting` ends the turn.
- **A line that was over before the API asked about it** keeps the turn until its events are handled (`awaitLine`). Otherwise the end of its turn, read late, ends the next one.
- **What happens once per turn may belong in `freeProcess`:** the judgement of an item chat and the end of a run happen when the process is free, not at each `turn_done`.

## A restart, a crash, a closed chat

- **Whatever sends to a chat, delivers to it, retries a message or stops a chat for the cap calls `catchUp` first, holding the conv lock** (`api/internal/service/assistant_resume.go`), and decides nothing if that fails. A new API process knows nothing of a chat until then: a send would skip the events it missed, and a delivery would fail the messages of a process that runs. The API's start does it for each chat the runner has (`ResumeConsumers`, tried again by `ResumeUntilReachable` until it works); a request that comes sooner does it for its own. Stop, Send now, Cancel, New chat and Close don't call it: before the chat is taken up, Stop answers that nothing was interrupted, and Send now only puts the message first.
- **Until `Recover` has settled the runs, a request does not take up a chat with a turn in flight.** The turn may be a run's, which no message may enter. The request answers 409 `assistant_turn_in_flight`.
- **Waiting messages outlive the API, not the chat's process.** If it still runs, `catchUp` follows it from the last recorded event. If it ended or crashed, the runner restarted, or a changed setting stopped it, they fail and keep their line ids.
- **New chat and close** stop the process, then delete the waiting messages. If it can't be stopped, the chat keeps them, unless its agent was deleted and the runner is out of reach: then the chat closes anyway (`closeConv`).

## The browser

The server's list is the truth. The browser only covers a send until its answer or its event comes (`PendingSend`). The rules are pure, in `web/src/utils/assistantTranscript.ts`, `web/src/utils/assistantWaiting.ts` and `web/src/utils/assistantBox.ts`: put a change there, with a Vitest case. Don't reuse `web/src/utils/agentSends.ts`, which reconciles loom's list with the browser's memory.

- **An unanswered send is matched to its entry by text and mode,** a guess that the answer or `waiting_id` corrects. Never remove an entry on a text match.
- **Stop stays disabled until the stopped turn's end is seen** (`stopEnded`). The interrupt's answer can come first, and a second Stop then cuts the next turn.
- **`can_steer` is read with the chat, not streamed.** A run that starts later is known by the `run` in its `user_message`, which locks the box (`adoptUserMessage`). `rereadAfter` reads the chat again when a turn that could not be steered ends.
- **One send goes at a time:** the box stays open, but Enter does nothing until the last send is answered, and the box says "Sending…". In a chat that can be steered it locks only until a new chat's first message is sent and the chat is read; `BeforeLock` (`web/src/components/chat/MessageField.tsx`) notes the focus before the field is disabled, since an effect is too late in Chromium 145.

## Trying it against the stub

`test/e2e/stubs/assistant/server.mjs` stands in for the runner, so the API, its table and its events are real. Run `test/e2e/tests/admin/assistant-steer.spec.ts` (project `admin-assistant-steer`) as [`e2e-one-spec-docker.md`](e2e-one-spec-docker.md) says. The stub's header comment lists every control; `test/e2e/lib/assistant.ts` has helpers for them.

| Control | What the stub does |
|---|---|
| a message with `hold tool` | Keeps its tool call open until `/__stub/release` (`releaseStubRuns`). A message sent meanwhile waits |
| `/__stub/hold-reply` | Holds the next turn's reply, until the same release |
| a message with `close` | Asks for an approval, which holds next steps back |
| `/__stub/crash?conversation=<id>` | Ends the chat's process. The lines it had not read are forgotten |
| `/__stub/lose-answer` | Takes the next message and cuts the connection instead of answering |
| `/__stub/steer` with `{on:false}` | Plays an older runner: the box locks, with no menu and no Stop. A page sees it when it loads the chat |
| `/__stub/lines?conversation=<id>` | Lists the lines the chat was given, each with its state |

- **Assert what was read from `/__stub/lines`, not from the page.** Two entries with one text are a message written twice.
- **Wait for the end of a turn with `untilIdle`.** An enabled box says nothing, since it no longer locks.
- The stub never plays an interrupt that ends in a kill, nor `idle`.

## Symptoms, and where to look

- **A message stays waiting.** Read its row's state first, then its line's in the runner's `GET /v1/conversations`.
  - `handed`, and the line is `queued`: Claude Code has it. A next step is read after the tool that runs, however long that takes.
  - `held`: the reply still runs (a `when_finished`), an approval is open (a next step), an interrupt is out, a row in doubt goes first, or the runner does not answer. A failed step logs one of these: "asking the runner before a waiting message goes", "handing over a waiting assistant message", "handing a waiting message to the assistant runner", "following a waiting assistant message in doubt", "interrupting the assistant for a waiting message", "listing waiting assistant messages", "settling the waiting assistant messages".
  - Nothing logged, and none of these holds: look for a change that starts no delivery.
- **A message shows twice.** Reload. If one goes, it was the browser: a `user_message` without `waiting_id`, or a text match. If both stay:
  - A bubble and a "Not delivered" row: a send failed, and `unsend` could not take its bubble out. The log says "deleting an assistant message whose send failed". A restart of the API in the middle of a Retry shows the same until its start deletes the row, which the stored message names in `waiting_id` (`clearSent`).
  - Two bubbles: a Retry of such a row, or a message written under two ids, which breaks the rule above. The stub's `/__stub/lines` tells them apart. A real install can't: the runner's list has no text, and a transcript row no line id.
- **A chat never goes idle.** The runner's `GET /v1/conversations` lists each process with its lines. A line that is neither `ended` nor `cancelled` keeps it busy. If all are over, the API holds the turn: look at `keepsTurn` and `awaitLine`.

Known and accepted:

- **"Not delivered" on a message that was read.** Its process ended while the API was down or before the API heard of it, a database query failed, or a request reached the runner long after its caller gave up. A Retry then sends nothing and moves the message to the transcript.
- **A message in the transcript that was never sent, with no Retry.** The API died after storing it and before asking the runner, in a plain send or a Retry.
- **A Retry has a message read again** if the runner restarted in the middle of the reply to it: the runner's memory is gone, and Claude Code reads a line whose turn was cut once more.
- **After the runner restarts,** rows can wait up to about 30 s before they read failed: the API's pause between two attempts to reach it.
- **After a Stop before the first word,** the next reply may also do what the stopped message asked. The message stays in Claude Code's conversation. Nothing in Weaver sends it again.
- **A message sent in an idle chat whose answer is lost** (a timeout, a 5xx) is taken out of the transcript and its words go back into the box, though the runner may have the line and Claude Code may carry it out. If the chat's process was already running, the reply is still stored and shown, with no question above it. If the send was to start the process, nobody follows it. Sending the words again is then a second message.
- **A now while a process takes over 10 s to start** (`StartWait` in `api/internal/assistant/runner/interrupt.go`) kills it. The message that opened the turn is then never read: it stays in the transcript above "Stopped". Read from the code, not seen.

## What the gates won't tell you

- **After a change to this code, run the random-order test with many seeds.** `TestAssistant_NoMessageIsReadTwice` loses answers, kills processes and restarts the runner and the API in random order. A normal run takes 1,000 seeds, and some broken rules first fail after tens of thousands. From `api/`, with the pinned Go: `WEAVER_SIM_SEEDS=300000 go test ./internal/service -run NoMessageIsReadTwice` (about three minutes). `WEAVER_SIM_SEED=<n>` runs one; add `-count=50`, since a seed fixes the steps and not how goroutines interleave.
- **That test simulates the runner and Claude Code** (`simRunner`). A change to `lineList` or `Manager.Send` must be made there too, and in the stub. The real runner has its own tests, such as `TestManager_LineAcrossProcesses`.
- **No test kills the real API container.** After a change to the start-up in `api/cmd/server/main.go`, kill it and start it again by hand, with a message waiting behind a long tool.
- **Some rules only targeted tests hold,** in `api/internal/service/assistant_follow_test.go`: that a Retry asks first, that a delivery heeds the state it is answered, and that an older process's exit does not end the consumer.
- **A fake runner's `Stop` must end the process in its `Live` list too,** as `ahtRunner` (`api/internal/handler/assistant_test.go`) does; the real one waits for the exit. A process left there lets a delivery queued behind a close take the chat up again, and a test fails now and then.
- **The hooks and components have no unit test,** since Vitest here has no DOM. Only E2E sees `useAssistantConversation`, `useAssistantWaiting` and the focus.
- **A new version of Claude Code can change what it does with a line id it has seen.** Every test stays green. Repeat the runs in `api/internal/assistant/runner/testdata/SPIKE.md` when the pin in `docker/Dockerfile.assistant` moves.
