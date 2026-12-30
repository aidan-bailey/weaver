# Claude Code headless spike (2026-12-02)

Recorded with `claude --version` → `2.1.334 (Claude Code)`, flags as in the plan's Global Constraints
(with a `probe` MCP server, tools `read_thing` and `write_thing`, standing in for `weaver`). Fixtures
here are the raw stdout of those runs, with hook lines dropped, the `system/init` line cut to the keys
below, and local paths and account details replaced.

## Gating (all confirmed)

- `--tools ""`: `system/init.tools` lists only MCP tools (`mcp__probe__read_thing`,
  `mcp__probe__write_thing`); asked to run `ls`, the model answered "NO SHELL".
- `--strict-mcp-config`: `system/init.mcp_servers` is exactly `probe` and `assistant`, both
  `connected`. The permission prompt tool (`mcp__assistant__approve`) is not offered to the model.
- An allowlisted tool (`read_thing`) runs without calling `approve`.
- A non-allowlisted tool (`write_thing`) calls `approve` first, with arguments
  `{"tool_name":"mcp__probe__write_thing","input":{…},"tool_use_id":"toolu_…"}`, and waits: an
  approval held for 8 s delayed the tool by 8 s.
- Allow reply `{"behavior":"allow","updatedInput":<input>}` runs the tool; deny reply
  `{"behavior":"deny","message":"denied by spike"}` reaches the model as a `tool_result` with
  `"is_error":true` and `"content":"denied by spike"` (a string, not an array), and the model
  reported the refusal.
- `--resume <session_id>` from a new process continues the conversation and keeps the same
  `session_id`. In 2.1.334 it also worked from a different cwd; the runner keeps a fixed per-user cwd
  anyway.

Decision: the primary design stands; the proxy fallback is not needed.

## System prompt: replace, not append (2026-12-08, `2.1.337`)

The runner passes Weaver's prompt with `--system-prompt`, where the runs above used
`--append-system-prompt`. Checked by hand with `claude -p --model haiku --tools ""
--strict-mcp-config --setting-sources ""` in an empty directory, not with the runner's full flag
set, and with no fixture:

- Under `--system-prompt` the model still knew today's date and its working directory, as it did
  under `--append-system-prompt`: replacing the default prompt doesn't cost the assistant the date.
- A conversation keeps the prompt it started with. Started with a prompt that said to end replies
  with ALPHA, then resumed (`--resume`) with one that said BETA, it still ended with ALPHA; resumed
  again with `--append-system-prompt` saying GAMMA, ALPHA again. This is `--system-prompt-snapshot`,
  on by default: the prompt is recorded on the first request and resent on every resume until the
  conversation compacts. A changed template, or the change of flag itself, reaches only new
  conversations.

## Line shapes the parser relies on

- `{"type":"system","subtype":"init","session_id":…}` starts **every turn** in a multi-turn process
  (same `session_id` each time): emit `session` only when the id changes.
- `{"type":"system","subtype":"status",…}` and `{"type":"rate_limit_event",…}`: ignore.
- `{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":…}}}`:
  text deltas. Other `stream_event`s (message_start/stop, content_block_start/stop, thinking deltas):
  ignore.
- `{"type":"assistant","message":{"content":[…]}}`: one block per line; `text` blocks carry the full
  text of the block (emit `text_done`), `tool_use` blocks carry `id`, `name`, `input` (emit
  `tool_started`), `thinking` blocks: ignore.
- `{"type":"assistant","error":"authentication_failed","message":{"content":[{"type":"text","text":"Not logged in · Please run /login"}]}}`:
  an assistant line with a top-level `error` is an error, not a reply (`turn_not_signed_in.jsonl`).
- `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":…,"is_error":…,"content":…}]}}`:
  emit `tool_finished`; `content` is an array of text blocks or a string.
- `{"type":"result","subtype":"success","is_error":…,"result":…}` ends each turn. A failed turn can
  still have `subtype:"success"` with `is_error:true`, `api_error` (e.g. `no_credential`) and
  `terminal_reason:"api_error"`.

## `claude auth status`

Prints JSON by default: `auth_status.json` (`"loggedIn":true`, exit 0) and
`auth_status_signed_out.json` (`"loggedIn":false`, `"authMethod":"none"`, exit 1). `claude --version`
prints `2.1.334 (Claude Code)`.

## Mid-turn messages and interrupt (2026-12-22, `2.1.355`)

- **Version:** every run here is on 2.1.355, except those under "On 2.1.334", the version the image pins
  (`docker/Dockerfile.assistant`), and under "Four arrangements for the assistant's send modes" (2.1.358),
  and the runs under "Kill and resume" that name their versions. What the runner should do is under "Verdicts".
- A script started `claude` with the runner's flags plus `--model haiku --setting-sources ""`, a one-sentence
  `--system-prompt` and `--allowedTools mcp__probe__read_thing`, in an empty directory with a clean environment.
- It wrote the second stdin line when a named stdout line came, or a set time after `read_thing`'s MCP server logged the
  call's start. `read_thing` took a `delay_seconds` argument, so a call could be held open.
- A probe ran three times unless its bullet says "one run"; a fixture is one of the runs, and differences are noted.
- Fixtures are scrubbed as above, with `rate_limit_info` cut to its `status` and `credential_expires_at` a placeholder.

The stdin lines, each `{"type":"user","message":{"role":"user","content":…}}` with the extra fields a probe names:

- **T**, the first line of the tool probes: "Call read_thing with delay_seconds 8. Then summarize what it says in one sentence."
- **P**, the first line of the text probes: "Write one paragraph of 150 words about rivers. Do not call a tool."
- **F**, the mid-turn line: "Also tell me the capital of France."

F was written at one of three points: **mid-call**, about 2 s after `read_thing` started; **at the `tool_use` line**, before the
server logged the call's start; or **during text**, after the third `text_delta`.

### A message written mid-turn

- **Mid-call, the line joins the running turn at its next step** (`turn_midturn_tool.jsonl`; T, then F). The call ran its
  full 8 s (the server's log), its `tool_result` came, and the model's next reply answered both lines. One `system/init`,
  one `result`: `num_turns` 2, `result_index` 0, `queued_turn_count` 0, and two `begun_message_ids`. Written at the
  `tool_use` line, 6 to 18 ms before the call started, F did the same in three more runs.
- **During the turn's last text, the line waits and starts a turn of its own** (`turn_midturn_text.jsonl`; P, then F). The
  paragraph finished untouched and its `result` came (`result_index` 0, `num_turns` 1); then, with nothing more written, a
  second `system/init` with the same `session_id`, the answer to F, and a second `result` (`result_index` 1,
  `num_turns` 1).
- **During text that a tool call follows, the line joins the turn** (one run, `turn_midturn_text_then_tool.jsonl`; the first
  line asked for a 100-word paragraph, then `read_thing`, then a summary). The paragraph finished, the tool ran, and the
  reply after its `tool_result` answered both lines, with one `result`.
- So one line can end in a `result` shared with the line before it, or in its own. Inferred from these arrangements, not
  shown for others: it joins if the turn makes another model request after the line arrives, and otherwise gets its own turn.
- `queued_turn_count` was 0 on the first `result` of `turn_midturn_text.jsonl` although F was waiting: it doesn't
  tell a reader that another turn follows.
- Without a `uuid` or `--replay-user-messages`, no stdout line says that F arrived or was read.

### Holding a message until the turn ends

The user line takes a top-level `priority`: `now`, `next` or `later` (the type `SDKUserMessage` in the Agent
SDK's `sdk.d.ts`, 0.3.195). The same type has `shouldQuery`: false is documented to add the line to the conversation
without starting a turn (not confirmed).

- **`"priority":"later"` holds the line until the turn ends** (`turn_midturn_priority.jsonl`; T, then F at the `tool_use`
  line). The model's reply after the `tool_result` summarized the tool alone, the `result` came (`result_index` 0), then a
  second `system/init`, the answer to F, and a second `result` (`result_index` 1). `queued_turn_count` was 0 on the
  first. Mid-call it did the same (one run, `turn_midturn_uuid_later.jsonl`). Not tried during text.
- **`"priority":"next"` behaves as no `priority`** (no fixture; T, then F at the `tool_use` line, the only point tried): F
  joined the turn after the tool result, with one `result`, as in `turn_midturn_tool.jsonl`.
- **`"priority":"now"` mid-call stops the running turn and starts one for the line** (`turn_midturn_now.jsonl`; T, then F).
  - The MCP server got `notifications/cancelled` for the call 9 to 33 ms after F was written, about 2 s into its 8 s, and
    logged no end for it.
  - On stdout the call got a `tool_result` with `"is_error":true` ("The tool call was interrupted before a result was
    received. It may or may not have completed on the server…"), and the turn a `result` with `subtype` `success`,
    `is_error` false, `result` empty and `terminal_reason` `aborted_tools`. Its `num_turns` is 2 with one
    `begun_message_ids` entry, so `num_turns` doesn't count the model's replies there.
  - Then came a second `system/init` and a new turn. In all three runs it called `read_thing` again, let it finish, and
    answered both lines in one text: the stopped request was picked up again, and its tool ran a second time.
- **`"priority":"now"` at the `tool_use` line had two outcomes.** It raced the end of the model's reply:
  - In one run the call had started 2 ms after F was written and was cancelled 4 ms later; the rest was as mid-call.
  - In two runs the reply had not closed (`turn_midturn_now_streaming.jsonl`): `terminal_reason` was `aborted_streaming` and
    `read_thing` was never called. Its `tool_result` read "The user doesn't want to take this action right now. STOP what
    you are doing…". The new turn answered F, did not call the tool again, and told the user that the `read_thing` call
    "was declined" (in the other run, "was refused"): the model took the interruption for the user's refusal.
- **`"priority":"now"` during text stops the reply** (one run, `turn_midturn_now_text.jsonl`; P, then F, both with a `uuid`).
  The text so far came as an `assistant` line with `"aborted":true`; the `result` says `success`, `is_error` false and
  `aborted_streaming`, with the cut text in `result`; and a new turn answered F alone, without taking up the paragraph again.

### Which output answers which message

Give the line a top-level `uuid`. Below, `1111…` is the first line's and `2222…` is F's.

- **With a `uuid`, the CLI reports each line's life**, with no extra flag:
  `{"type":"command_lifecycle","command_uuid":"2222…","state":…}` is `queued` as soon as the line is written, `started` when a
  turn takes it in, and `completed` when it is answered. A line whose turn `now` or an interrupt
  stopped, or whose turn failed for want of a credential, ends `cancelled` instead, and one that `cancel_queued` dropped goes from `queued` to `cancelled` with no `started`.
- **Each `result` lists the lines its turn took in** in `user_message_uuids`, and the first of them in `user_message_uuid`. Those
  are the lines it answers unless the turn was stopped:

  | F | Fixture | First `result` | Second `result` | Order after F's `queued` |
  |---|---|---|---|---|
  | no `priority`, at the `tool_use` line | `turn_midturn_uuid.jsonl` | `1111…`, `2222…` | none | `tool_result`, F `started`, F `completed`, `result`, first `completed` |
  | no `priority`, during text (one run) | `turn_midturn_uuid_text.jsonl` | `1111…` | `2222…` | `result`, first `completed`, F `started`, `result`, F `completed` |
  | `later`, mid-call (one run) | `turn_midturn_uuid_later.jsonl` | `1111…` | `2222…` | `tool_result`, `result`, first `completed`, F `started`, `result`, F `completed` |
  | `now`, mid-call (one run) | `turn_midturn_uuid_now.jsonl` | `1111…` (stopped) | `2222…` | error `tool_result`, `result`, first `cancelled`, F `started`, `result`, F `completed` |

- In the `now` run the stopped `result` lists the first line, which it did not answer, and the second `result` lists F alone, though
  its text also answers the first line.
- `begun_message_ids` names no line: it holds the API message ids of the turn's model replies, those of its `message_start`
  lines.
- The last `command_lifecycle` line comes **after** the `result`, so a `result` isn't always a turn's last stdout line. Only a
  line that joined a running turn had its `completed` before the `result`.
- A `system/status` line lists the lines taken in so far in the current turn in `user_message_uuids`. A turn's first
  `message_start` and the first reply's `assistant` lines carried the uuid of the line that started it, except an `assistant`
  line after that reply's first. Later replies' `message_start` and `assistant` lines carry neither field.
- `system/thinking_tokens` lines carry `user_message_uuid` with the first line's uuid only, even after F has joined
  (`turn_midturn_uuid.jsonl`): that field would credit the joint answer to the first line alone.
- **`--replay-user-messages` adds an echo of each line**, `{"type":"user",…,"isReplay":true}`, with the line's own `uuid`
  and `content` as a string (`turn_midturn_replay.jsonl`: a `uuid` on both lines, F at the `tool_use` line, and the flag).
  F's echo comes when the turn takes it in, just before its `started`, not when it is written.
- With the flag and no `uuid` on the lines, the echoes came with a uuid the CLI made up, and there was no
  `command_lifecycle` line and no `user_message_uuids` on the `result` (no fixture).

### Interrupt

The interrupt is a stdin line of its own, **I**:
`{"type":"control_request","request_id":"spike-1","request":{"subtype":"interrupt"}}`. It was the first shape tried and was
answered in every run. The user lines around it carry a `uuid`: `1111…` the first, `2222…` F, `3333…` a third.

- **During text, it ends the turn and keeps the process** (`turn_interrupt_text.jsonl`; P, I after the third `text_delta`, F
  1.5 s after the `result`). After I came, in this order:
  1. `{"type":"control_response","response":{"subtype":"success","request_id":"spike-1","response":{"still_queued":[]}}}`;
  2. an `assistant` line with the text so far, equal to the deltas sent, with `"aborted":true` and `stop_reason` null (it can end
     mid-word);
  3. a `user` line with the text block "[Request interrupted by user]";
  4. a `result` with `subtype` **`error_during_execution`**, **`is_error` true**, no `result` field, an `errors` list and
     `terminal_reason` `aborted_streaming`;
  5. `command_lifecycle` `cancelled` for the first line, with `"idle":true`.
- **The next user line is accepted.** F got a second `system/init` with the same `session_id`, its answer and its `result`
  (`result_index` 1). In the fixture that answer also says the last reply "was cut off after one sentence": the cut text stays in
  the conversation. The two other runs answered F alone.
- **During a tool call, it cancels the call** (`turn_interrupt_tool.jsonl`; T, I mid-call, F after the `result`). The MCP server got
  `notifications/cancelled` with the `result`, about 2 s into the 8 s, and logged no end. The call's `tool_result` has
  `is_error` true and says the user "doesn't want to proceed with this tool use", then corrects itself: "this call was stopped
  while running, not refused before it ran. It may have run in part or in full". Then "[Request interrupted by user for tool
  use]", and a `result` as above with `terminal_reason` `aborted_tools`.
- **After an interrupt mid-call the model left the stopped request alone.** In all fifteen runs where a line followed an interrupted
  `read_thing` (after the `result`, already waiting, or in the interrupt's own write), its turn did not call the tool again. After an
  interrupt before the first text it did take the request up again (three of three, "Four arrangements"). After `now` it did, in all five
  mid-call runs (one of them on 2.1.334).
- **It is quick:** the `control_response` came 1 to 18 ms after I and the `result` 3 to 28 ms after it. In two runs that started
  side by side they took 340 and 395 ms, and 349 and 407 ms.
- **With no turn running it does nothing** (one run, `turn_interrupt_idle.jsonl`; I 0.5 s after a `result`). The same `success`
  response came, no `result` followed, and the next user line ran normally.

### Interrupt while an approval waits

`turn_interrupt_approval.jsonl`; the first line is `Call write_thing with text "x". Then say done.`, I came about 2 s after `approve`
was called, which was never answered; then F.

- **`approve` is cancelled:** its MCP server got `notifications/cancelled` (reason "AbortError: remote-cancel") with the
  `result`. `write_thing` never ran (the server's log).
- stdout shows what an interrupted tool call shows, but the `tool_result` lacks the "stopped while running" correction, and the
  `result` lists the call in `permission_denials`.
- F was accepted and answered, and the write was not asked for again.
- **`"priority":"now"` there does the same to `approve`** (one run, `turn_midturn_now_approval.jsonl`): the `tool_result` is
  "Permission prompt was aborted.", the `result` says `success` and `aborted_tools`, and F's turn answered F, said the write
  "didn't go through" and did not ask again.

### Interrupt with a message waiting

T, F mid-call, and I 0.5 s after F's `queued` line.

- **A plain interrupt lets the waiting line run** (`turn_interrupt_queued.jsonl`). The `control_response` lists it:
  `"still_queued":["2222…"]`. The `result` came, the first line's `cancelled` (without `idle`), and F's `started` at once, in a
  turn of its own. With `"priority":"later"` on F it was the same (one run, no fixture).
- **`"cancel_queued":true` in `request` drops it** (`turn_interrupt_cancel_queued.jsonl`). F's `command_lifecycle` `cancelled` came
  just before the `control_response`, which says `"still_queued":[],"cancelled":["2222…"]`. F never ran, and a third
  line ("Say hi in three words.") was answered alone. With `"priority":"later"` on F it was the same (one run, no fixture).
- `queued_turn_count` was 0 on the stopped `result` in both.
- The CLI's own text says both lists name only lines that carry a `uuid` (not confirmed).

### Kill and resume

P, and SIGKILL after the third `text_delta`; then a new process with `--resume <session_id>` in the same directory and the line
"What did you last write?" (`turn_interrupt_kill_resumed.jsonl` is the second process).

- **The new `system/init` came 185 to 338 ms after the kill**, with the same `session_id`; the reply's first text 2.2 to 2.5 s
  after the kill. The starting script's own time is in those figures.
- **The model no longer knew the cut text.** In all three runs it said its last reply was "No response requested.", words that no
  stdout line of the first process holds, and offered to write the paragraph. This rests on its replies: the saved conversation was
  not read.
- The killed process wrote no `result`.

What becomes of the killed process's lines (2026-12-30, 2.1.358 and the image's 2.1.334; no fixtures). These runs had no account and no tools:
a fake API on localhost never answered the first turn, the process was killed, and the resumed one got an answer to each request.

- **A line that was `queued` and not `started` at the kill is not run by the resumed process.** A new line was written to it, and only that one
  got a `command_lifecycle`; the waiting line's text was in none of the requests to the model. Ten runs: a plain line (three on
  2.1.358, two on 2.1.334) and one with `"priority":"later"` (the same).
- **Its `uuid` still works.** The line that had only been queued, written again to the resumed process with its own `uuid`, ran: `queued`,
  `started`, `completed`, and a request with its text (two runs on each version).
- **A line whose turn the kill cut runs again when it is written again with its `uuid`**, with the same three states and a request with its text
  (one run on each version). A line whose turn was over is ignored (below).
- Not run: a line waiting during a tool call; a kill while an interrupt was unanswered.

What becomes of a line that is over, written again with its `uuid` (the same day, versions and set-up, but the fake API answered the first
turn, except where a line was dropped; no fixtures). Two runs of each case on each version, all alike. In each, a line with a new `uuid` was
written afterwards and answered, so silence was not a hung process.

- **A line that had `completed`, to the same process: ignored.** No `command_lifecycle`, no `result` and no request to the model in 5 s
  (four runs).
- **The same to a process started with `--resume`: reported, not run.** One `command_lifecycle` `completed`, with no `queued` or `started`, no
  `result` and no request, whether the first process had exited by itself (four runs) or been killed (four runs).
- **A line that `cancel_queued` had dropped, to a resumed process: it runs.** `queued`, `started`, `completed`, a `result`, and a request with
  its text (four runs; the first process had exited by itself). The process that dropped it ignores it ("Four arrangements"). So a drop is
  forgotten with the process, and a line whose turn was over is not.

### On 2.1.334

`npm install @anthropic-ai/claude-code@2.1.334` into a scratch directory; it started and printed 2.1.334. One run each:

| Probe | Fixture | Against 2.1.355 |
|---|---|---|
| F mid-call, and during text, no `uuid` | none | the same |
| both lines with a `uuid`, F at the `tool_use` line | `turn_midturn_uuid_2_1_334.jsonl` | the same |
| `"priority":"later"`, mid-call | `turn_midturn_uuid_later_2_1_334.jsonl` | the same |
| `"priority":"now"`, mid-call | `turn_midturn_uuid_now_2_1_334.jsonl` | the same, `read_thing` called again included |
| I during text; I while an approval waits | none | the same |
| I with `cancel_queued`, F waiting mid-call | `turn_interrupt_cancel_queued_2_1_334.jsonl` | the same |

- "The same" means the same kinds of line, the same outcome and the same values in the fields named above. Three differences
  showed, and no verdict rests on them: on 2.1.334 a stopped call's `tool_result_meta` lacks `call_ended`, a `tool_use` block's
  `assistant` line lacks `wire_tool_inputs`, and a few lines around an aborted reply swap places.
- The raw `system/init` (the scrub cuts it) has a `capabilities` list; both versions list `interrupt_receipt_v1`,
  `interrupt_cancel_queued_v1` and `msg_lifecycle_v1`.
- Not run on 2.1.334: a plain interrupt mid-call, with or without a line waiting; an interrupt with no turn running; `now` during
  text or an approval; and what a resumed model knows of the cut text ("Kill and resume" has the runs about lines).

### Four arrangements for the assistant's send modes

Recorded 2026-12-30 on **2.1.358**, with the flags, tools and lines above. The signed-in runs used Haiku. F is written with a `uuid`, as
is every user line. "Signed out" means an empty `CLAUDE_CONFIG_DIR`, where a turn fails before it reaches a model.

**Stop before the first text** (`turn_interrupt_before_text.jsonl`; a small sum to work out, I 100 ms after the reply's thinking block
opened, F 1.5 s after the `result`; two runs).

- It is an ordinary stop: the `success` response with `"still_queued":[]`, "[Request interrupted by user]", a `result` with
  `error_during_execution`, `is_error` true and `aborted_streaming` that lists the first line, then that line's `cancelled` with
  `"idle":true`. No `assistant` line comes for the stopped turn. The process took F.
- I written at the `system/status` `requesting` line, before any `message_start`, did the same, with `begun_message_ids` empty (one run,
  no fixture).
- **The model then took the stopped request up again.** In all three of these runs the next turn did what the stopped line had asked as
  well as what the new line asked: it gave the sum and then the capital, or wrote the paragraph and then called the tool. Its `result`
  lists the new line alone.
- In one more run I came just after the first `text_delta`, too late for this arrangement. It ended as during text, and F was
  answered alone.

**Interrupt, then a line** (T, I mid-call).

- **I and F in one write** (`turn_interrupt_then_line.jsonl`; three runs). The response says `"still_queued":[]`, and F's `queued` comes
  right after it. Then the stopped `result` (`aborted_tools`, the first line only), the first line's `cancelled` without `idle`, and F's
  `started`, in a turn of its own with its own `result`.
- **F as soon as the stopped `result` was read** (`turn_interrupt_line_after_result.jsonl`; two runs, one of them the end of the
  `requesting` run above). F was written before the first line's `cancelled` had been read. The outcome was the same.
- F was answered in all five, and `read_thing` was not called again in any.

**`cancel_queued`, then the dropped line again** (`turn_interrupt_requeue.jsonl`; T, F mid-call, I with `cancel_queued` 0.5 s after F's
`queued`, F again after the stopped `result`).

- **With the same `uuid` the line is ignored, with no output at all** (three runs). F was dropped as above. Written again it got no
  `command_lifecycle`, no turn and no `result` in the 4 s watched, whether it went out at the `result` (two runs) or 1.5 s later (one).
- **With a new `uuid` it is read once.** The same text under a new `uuid` was answered in a turn of its own: in the same process after
  the 4 s of silence (two runs; the fixture is one, where nothing between lines 22 and 23 shows the ignored line), and written at the
  `result` instead of the old one (one run, no fixture).
- The same signed out, one run each on 2.1.334, 2.1.355 and 2.1.358: a dropped line written again with its `uuid` was ignored, and so was a
  line whose turn had failed. A new `uuid` was taken each time (no fixtures).
- **A resumed process knows the `uuid` of a line whose turn was over** (one run, signed out, no fixture), but runs one that was dropped, was
  only queued at a kill, or whose turn a kill cut ("Kill and resume"). A line whose turn had failed, written with its `uuid` to
  a new process started with `--resume`, got a single `command_lifecycle` `completed`, with no `queued`, no `started`, no turn and no
  `result`. That `completed` doesn't mean the line was answered.
- `cancel_queued` written together with the first line and F drops both: both ended `cancelled` with no `started`, the response lists both
  in `cancelled`, and no `result` came (signed out, one run on each of the three versions, no fixture).

**A line whose turn fails** (`turn_uuid_not_signed_in.jsonl`; signed out, F 1.5 s after the first `result`; three runs, and the same in one
run on 2.1.334 and three on 2.1.355).

- The line is `queued`, `started`, and after the `result` **`cancelled`** with `"idle":true`: the state a stopped line ends in. The
  `result` has `subtype` `success`, `is_error` true, `terminal_reason` `api_error`, `api_error` `no_credential`, and lists the line in
  `user_message_uuids`. So `terminal_reason`, not the lifecycle, tells a failed turn from a stopped one.
- The process took F, which failed the same way. With F already waiting when the first turn failed, F started by itself (one run on
  2.1.355, one on 2.1.358, no fixture).
- The process exited with code 1 when stdin was closed after a turn that had failed or been stopped, and 0 after one that had completed.

**Timing:** in the twelve signed-in runs the `control_response` came 1 to 7 ms after I, and the `result` 3 to 13 ms after it.

**Not confirmed:**

- The signed-in arrangements on 2.1.334, the version the image pins: only the signed-out runs named above used it.
- Whether the runner's own model also takes a request stopped before its first text up again.
- Other failures than a missing credential: a usage limit, an overload, a dropped connection.
- How long a process remembers a `uuid`.
- An interrupt before the opening line has `started`, without `cancel_queued`.

### Verdicts

All four are a **go, and the pin need not move**: each mode's line and both interrupt lines behaved on 2.1.334 as on 2.1.355, in one
run per arrangement, with the gaps listed above. Every run used Haiku; what a model *says or does* after a stop (calling a tool
again, mentioning the cut reply) is not confirmed for the model the runner uses. The points about Weaver's code are read from it,
not run.

**For all four:**

- Write every user line with a `uuid` that Weaver keeps with the message, and follow each line by its `command_lifecycle`:
  `queued`, `started`, then `completed` or `cancelled`. A line dropped by `cancel_queued` gets no `started`.
- What a line's own `uuid` does when it is written again depends on how the line ended. Its turn is over: it is not read again, neither by the
  same process, which says nothing, nor by a resumed one, which reports `completed` with no turn. It was dropped: the same process ignores it, so
  it needs a new `uuid` there, and a resumed one runs it. A killed process had only queued it, or the kill cut its turn: a resumed one runs it.
- A `result` ends one turn, not the conversation's work: another line may be waiting, and `queued_turn_count` doesn't say so.
  `Manager`'s single `inFlight` flag, cleared on the first `result`, can't carry this.
- Inferred: the process is free when every line written has reached `completed` or `cancelled`. Every line with a `uuid` did in these
  runs, except where the process was killed. With a `uuid` and no credential, a failed turn's line ended `cancelled`
  after its `result` (`turn_uuid_not_signed_in.jsonl`); what it reports after a usage limit or another API error is unknown. Don't rely on every line reaching one of the two states: a runner that
  waits only for them could stay busy forever.
- Inferred, a likely way out: also release a line on the `result` that lists it in `user_message_uuids`. Every line that was
  `started` here was listed in one, except where the process was killed, and
  `turn_uuid_not_signed_in.jsonl` shows a failed turn whose `result` lists its line (`is_error` true, `terminal_reason` `api_error`).
- Read `terminal_reason` before `is_error`. `aborted_streaming` and `aborted_tools` are stops, whatever `subtype` and `is_error`
  say; today's `Parser` would report an interrupt's `result` as `turn_failed`.
- **Close the waiting approval card yourself** on Stop and on `now`. The CLI cancels its `approve` call, but `mcp-go` v0.44.0, which
  serves it in the runner, has no handler for `notifications/cancelled` and the runner adds none, so the card
  would stay until it is answered, `ApprovalTimeout` passes or the process ends.
- **Close it after the stopped `result`, not before** (or with the kill, if it comes to that). Write the interrupt or the `now` line
  first. Closing the card
  (`cancelPending`) answers `approve` with a deny, and `Manager.Stop` does that before its kill. Before an interrupt, the deny could
  reach the CLI first, as an ordinary refusal, and the turn would carry on until the interrupt is read. Not confirmed: an answer
  that reaches the CLI after it cancelled the call, whether from closing the card or from the user; no run answered `approve`
  then.

**Next step: go.**

- Write: `{"type":"user","message":{"role":"user","content":"…"},"uuid":"…"}`. Tried mid-call, at the `tool_use` line, during
  text, and with no turn running.
- Read: `started` says a turn took it in. In the runs that was after the `tool_result`, with no new `system/init` and one `result`
  that lists both lines, or else after the `result`, in a turn of the line's own. Which of the two is inferred, as above: it joins if
  the running turn makes another model request.
- Weaver: show the message as waiting until `started`; one reply can answer two messages.
- Not confirmed: a line written while an approval waits; two or more lines waiting at once.

**Now: go.**

- Write: the same line with `"priority":"now"`.
- Read: a `result` with `aborted_streaming` or `aborted_tools` that lists the stopped line, its `cancelled`, the new line's
  `started`, `system/init`, and later the new line's `result`. During text the stopped `result` says `success` and holds the cut
  text (one run, `turn_midturn_now_text.jsonl`).
- What became of the stopped request differed by where `now` came:

  | `now` written | Stopped `result` | The new turn | Runs | Fixture |
  |---|---|---|---|---|
  | with `read_thing` running when the turn stopped | `aborted_tools` | called it again and answered both lines | five mid-call; one at the `tool_use` line, whose call started 2 ms after `now` was written | `turn_midturn_now.jsonl`, `turn_midturn_uuid_now.jsonl`, `turn_midturn_uuid_now_2_1_334.jsonl` |
  | at the `tool_use` line, the call never started | `aborted_streaming` | answered F, and did not call it | two | `turn_midturn_now_streaming.jsonl` |
  | during text | `aborted_streaming` | answered F alone | one | `turn_midturn_now_text.jsonl` |
  | while an approval waited | `aborted_tools` | answered F, and did not ask for the write again | one | `turn_midturn_now_approval.jsonl` |

- Weaver: mark the earlier message as stopped, keep its partial text, and don't promise that its request is carried on or that it is
  dropped. **A stopped tool may run a second time**, as `read_thing` did; a write cut off *while it ran* was not tried.
- The alternative is a plain line, then a plain interrupt. Mid-call, the only place tried, the line ran next and `read_thing` was not
  called again (four runs, `turn_interrupt_queued.jsonl`). Recommended: `now`, as one line can't be separated from its stop.
- Not confirmed: a second `now` while the first one's turn runs, or `now` with other lines waiting. Until tried, refuse or hold a
  second `now` until the first has `completed` or been `cancelled`. Also `now` before the turn's first output (the model thinking, or
  a new process starting), and `now` after a waiting line has joined the running turn.

**When finished: go.**

- Write: the same line with `"priority":"later"`.
- Read: the running turn's `result`, its line's `completed`, then this line's `started` and a new `system/init`.
- Weaver: with one message waiting, the CLI keeps it until the turn ends, and Weaver need not. It must hold the message itself if
  the user can edit or withdraw it while it waits, or if it must outlive the process: a control request `cancel_async_message` with
  a `message_uuid` is in the SDK's types, but not confirmed. A waiting line dies with its process ("Kill and resume").
- Not confirmed: two or more waiting lines and their order (Weaver would have to hold all but one to be sure of it), `later` during
  text, and `later` while an approval waits.

**Stop: go, with the interrupt, not with `now` and not with a kill.**

- Write, with no message waiting, the plain interrupt:
  `{"type":"control_request","request_id":"<fresh id>","request":{"subtype":"interrupt"}}`. It ran three times each during text,
  mid-call and while an approval waited, and on 2.1.334 once during text and once while an approval waited.
- Write, with a message waiting, the same with `"cancel_queued":true` in `request`. It ran mid-call with one line waiting: four times,
  one of them with `later`, and once on 2.1.334. Without it the waiting message starts the moment the turn stops, which is not what a
  Stop button promises.
- Read: the `control_response` with that `request_id`; with `cancel_queued`, `cancelled` names the messages that were dropped (a plain
  interrupt's response has no `cancelled`: read that as none). Then the running turn's `result` with `aborted_streaming` or
  `aborted_tools`, and the `cancelled` of the one line that turn had taken in. In the one run where the turn had already ended (a
  plain interrupt, 0.5 s after the `result`), the response came and **no `result` followed**: don't wait for one without a limit.
- Weaver: show the turn as stopped, not failed; keep the partial text; give the dropped messages back to the user or mark them
  not sent, and write one again only under a new `uuid`. The process and the session stay, so the next message needs no resume.
- Keep the kill as the fallback when no `control_response` comes within a few seconds (the slowest took 395 ms). After it, the
  resumed model no longer knew the cut text (three runs).
- `now` can't be Stop: it needs a message, and it started a turn in every run.
- Not confirmed: `cancel_queued` with nothing waiting, during text, while an approval waits, or with no turn running. A Stop can meet
  the first when the waiting message starts just before it. Also a Stop while a write runs, and with two or more messages waiting.
- A Stop before the turn's first text works as one during text ("Four arrangements"), but the next turn may also do what the stopped
  message asked. Not confirmed: a Stop while a new process is still starting; and a Stop after a waiting line has joined the turn,
  where it is unknown whether both lines end `cancelled`.

### For the runner's design (read from the code, not run)

Read in `manager.go`, as it is on 2026-12-22:

- **A line accepted mid-turn would skip the check of what the process runs on.** `retireStale` restarts a process whose credential,
  Context7 value or tool set differs from the request's, but returns early while `inFlight` is set, and `Send` then refuses the
  turn. Once `Send` accepts it, a message that asks for another one would run on the old process.
- **The first `result` arms the idle timer.** `read` clears `inFlight` and calls `armIdle` on it, though another line may be running.
  If that line's turn outlasts `IdleTimeout` with no approval pending, the timer stops the process in the middle of it. A crash in
  that turn would not be reported either, as `read` reports one only while `inFlight` is set.
- **"Approve for this chat" would survive a Stop.** `approveAll` is reset only when the process exits. Today's Stop ends the process;
  an interrupt doesn't. Decide which is wanted.

## Fixtures

| File | Run |
|---|---|
| `turn_text.jsonl` | "say hi in three words" |
| `turn_tool_read.jsonl` | one `read_thing` call |
| `turn_tool_approved.jsonl` | one `write_thing` call, approved |
| `turn_tool_denied.jsonl` | one `write_thing` call, denied |
| `turn_multi.jsonl` | three turns in one process: read, approved write, refused shell |
| `turn_not_signed_in.jsonl` | a turn with no credential |
| `turn_midturn_tool.jsonl` | a second line written 2 s into a `read_thing` call |
| `turn_midturn_text.jsonl` | a second line written while the turn's last text streams |
| `turn_midturn_text_then_tool.jsonl` | a second line written while text streams, before a `read_thing` call |
| `turn_midturn_priority.jsonl` | a second line with `"priority":"later"`, written at the `tool_use` line |
| `turn_midturn_now.jsonl` | a second line with `"priority":"now"`, written 2 s into a `read_thing` call |
| `turn_midturn_now_streaming.jsonl` | the same, written at the `tool_use` line, before the reply closed |
| `turn_midturn_uuid.jsonl` | both lines with a `uuid`, the second written at the `tool_use` line |
| `turn_midturn_uuid_text.jsonl` | both lines with a `uuid`, the second written while the turn's last text streams |
| `turn_midturn_uuid_later.jsonl` | both lines with a `uuid`, the second with `"priority":"later"`, 2 s into the call |
| `turn_midturn_uuid_now.jsonl` | both lines with a `uuid`, the second with `"priority":"now"`, 2 s into the call |
| `turn_midturn_replay.jsonl` | as `turn_midturn_uuid.jsonl`, under `--replay-user-messages` |
| `turn_midturn_now_text.jsonl` | both lines with a `uuid`, the second with `"priority":"now"`, while text streams |
| `turn_midturn_now_approval.jsonl` | the same, while `approve` waits for a `write_thing` call |
| `turn_interrupt_text.jsonl` | an interrupt while text streams, then a new line |
| `turn_interrupt_tool.jsonl` | an interrupt 2 s into a `read_thing` call, then a new line |
| `turn_interrupt_approval.jsonl` | an interrupt while `approve` waits for a `write_thing` call, then a new line |
| `turn_interrupt_queued.jsonl` | an interrupt mid-call with a second line waiting |
| `turn_interrupt_cancel_queued.jsonl` | the same with `"cancel_queued":true`, then a third line |
| `turn_interrupt_idle.jsonl` | an interrupt after the turn's `result`, then a new line |
| `turn_interrupt_kill_resumed.jsonl` | the process that resumed a conversation killed while text streamed |
| `turn_midturn_uuid_2_1_334.jsonl` | as `turn_midturn_uuid.jsonl`, on 2.1.334 |
| `turn_midturn_uuid_later_2_1_334.jsonl` | as `turn_midturn_uuid_later.jsonl`, on 2.1.334 |
| `turn_midturn_uuid_now_2_1_334.jsonl` | as `turn_midturn_uuid_now.jsonl`, on 2.1.334 |
| `turn_interrupt_cancel_queued_2_1_334.jsonl` | as `turn_interrupt_cancel_queued.jsonl`, on 2.1.334 |
| `turn_interrupt_before_text.jsonl` | an interrupt while the model is thinking, before any text, then a new line (2.1.358) |
| `turn_interrupt_then_line.jsonl` | an interrupt mid-call and a new line in one write (2.1.358) |
| `turn_interrupt_line_after_result.jsonl` | an interrupt mid-call, then a new line at the stopped `result` (2.1.358) |
| `turn_interrupt_requeue.jsonl` | `cancel_queued` drops a waiting line; it is written again with its `uuid` (ignored), then with a new one (2.1.358) |
| `turn_uuid_not_signed_in.jsonl` | two lines with a `uuid`, no credential (2.1.358) |
