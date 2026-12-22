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

- **Version:** every run here is on 2.1.355. The image pins 2.1.334 (`docker/Dockerfile.assistant`), and nothing in the
  three subsections below was run on it.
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
- `now` during text was not tried.

### Which output answers which message

Give the line a top-level `uuid`. Below, `1111…` is the first line's and `2222…` is F's.

- **With a `uuid`, the CLI reports each line's life**, with no extra flag:
  `{"type":"command_lifecycle","command_uuid":"2222…","state":…}` is `queued` as soon as the line is written, `started` when a
  turn takes it in, and `completed` when it is answered. A line whose turn `now` stopped ends `cancelled` instead.
- **Each `result` lists the lines it answers** in `user_message_uuids`, and the first of them in `user_message_uuid`:

  | F | Fixture | First `result` | Second `result` | Order after F's `queued` |
  |---|---|---|---|---|
  | no `priority`, at the `tool_use` line | `turn_midturn_uuid.jsonl` | `1111…`, `2222…` | none | `tool_result`, F `started`, F `completed`, `result`, first `completed` |
  | no `priority`, during text (one run) | `turn_midturn_uuid_text.jsonl` | `1111…` | `2222…` | `result`, first `completed`, F `started`, `result`, F `completed` |
  | `later`, mid-call (one run) | `turn_midturn_uuid_later.jsonl` | `1111…` | `2222…` | `tool_result`, `result`, first `completed`, F `started`, `result`, F `completed` |
  | `now`, mid-call (one run) | `turn_midturn_uuid_now.jsonl` | `1111…` (stopped) | `2222…` | error `tool_result`, `result`, first `cancelled`, F `started`, `result`, F `completed` |

- In the `now` run the second `result` lists F alone, though its text also answers the first line.
- `begun_message_ids` names no line: it holds the API message ids of the turn's model replies, those of its `message_start`
  lines.
- The last `command_lifecycle` line comes **after** the `result`, so a `result` isn't always a turn's last stdout line. Only a
  line that joined a running turn had its `completed` before the `result`.
- A `system/status` line lists the lines taken in so far in `user_message_uuids`. A turn's first `message_start` and the first
  reply's `assistant` lines carried the uuid of the line that started it, except an `assistant` line after that reply's first.
  Later replies' `message_start` and `assistant` lines carry neither field.
- `system/thinking_tokens` lines carry `user_message_uuid` with the first line's uuid only, even after F has joined
  (`turn_midturn_uuid.jsonl`): that field would credit the joint answer to the first line alone.
- **`--replay-user-messages` adds an echo of each line**, `{"type":"user",…,"isReplay":true}`, with the line's own `uuid`
  and `content` as a string (`turn_midturn_replay.jsonl`: a `uuid` on both lines, F at the `tool_use` line, and the flag).
  F's echo comes when the turn takes it in, just before its `started`, not when it is written.
- With the flag and no `uuid` on the lines, the echoes came with a uuid the CLI made up, and there was no
  `command_lifecycle` line and no `user_message_uuids` on the `result` (no fixture).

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
