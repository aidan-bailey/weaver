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

- A script started `claude` with the runner's flags plus `--model haiku --setting-sources ""`, a one-sentence
  `--system-prompt` and `--allowedTools mcp__probe__read_thing`, in an empty directory with a clean environment.
- It read stdout line by line and wrote the second stdin line when a named stdout line came.
- `read_thing` took a `delay_seconds` argument, so a tool call could be held open.
- Every probe ran three times; a fixture is one of the three, and differences are noted.
- Fixtures are scrubbed as above, with `rate_limit_info` cut to its `status` and `credential_expires_at` a placeholder.

The stdin lines, each `{"type":"user","message":{"role":"user","content":…}}` with the extra fields a probe names:

- **T** (first line of the tool probes): "Call read_thing with delay_seconds 8. Then summarize what it says in one sentence."
- **P** (first line of the text probe): "Write one paragraph of 150 words about rivers. Do not call a tool."
- **F** (the mid-turn line): "Also tell me the capital of France."

### A message written mid-turn

- **While a tool runs, the line joins the running turn at its next step** (`turn_midturn_tool.jsonl`; T, then F
  when the `tool_use` line came, 6 to 18 ms before the tool server logged the call's start). The call ran its full
  8 s (the server's log), its `tool_result` came, and the model's next reply answered both lines.
  One `system/init`, one `result`: `num_turns` 2, `result_index` 0, `queued_turn_count` 0, and two
  `begun_message_ids`. The same in all three runs.
- **While the turn's last text streams, the line waits and starts a turn of its own** (`turn_midturn_text.jsonl`;
  P, then F after the third `text_delta`). The paragraph finished untouched and its `result` came
  (`result_index` 0, `num_turns` 1); then, with nothing more written, a second `system/init` with the same
  `session_id`, the answer to F, and a second `result` (`result_index` 1, `num_turns` 1). The same in all three runs.
- So one line can end in one `result` shared with the line before it, or in its own. Which one depends on whether
  the turn makes another model request after the line arrives, and the writer can't know that when it writes.
- `queued_turn_count` was 0 on the first `result` of `turn_midturn_text.jsonl` although F was waiting: it doesn't
  tell a reader that another turn follows.
- Without a `uuid` or `--replay-user-messages`, no stdout line says that F arrived or was read.

### Holding a message until the turn ends

The user line takes a top-level `priority`: `now`, `next` or `later` (the type `SDKUserMessage` in the Agent
SDK's `sdk.d.ts`, 0.3.195). All three were tried on F, written when T's `tool_use` line came. The same type has
`shouldQuery`: false is documented to add the line to the conversation without starting a turn (not confirmed).

- **`"priority":"later"` holds the line until the turn ends** (`turn_midturn_priority.jsonl`). The model's reply after
  the `tool_result` summarized the tool alone, the `result` came (`result_index` 0), then a second `system/init`, the
  answer to F, and a second `result` (`result_index` 1). `queued_turn_count` was 0 on the first. The same in all
  three runs.
- **`"priority":"next"` behaves as no `priority`**: F joined the turn after the tool result, with one `result`, as in
  `turn_midturn_tool.jsonl`. Three runs, no fixture of their own.
- **`"priority":"now"` stops the running turn and starts one for the line** (`turn_midturn_now.jsonl`). Within a few
  milliseconds the open call got a `tool_result` with `"is_error":true` and the turn ended with a `result` whose
  `subtype` is `success` and `is_error` is false, with `result` empty and `terminal_reason` `aborted_tools`. Then a
  second `system/init`, a turn that answers F, and a second `result`. In this run the new turn also called
  `read_thing` again and finished T's request. The tool's MCP server got `notifications/cancelled` for the
  stopped call (the server's log).
  - The other two runs differed. F reached the CLI before the model's reply had closed: `terminal_reason` was
    `aborted_streaming`, `read_thing` was never called, its `tool_result` read "The user doesn't want to take this
    action right now. STOP what you are doing…", and the new turn answered F and did not call the tool again.
  - `now` while text streams was not tried.

### Which output answers which message

Give the line a top-level `uuid`. Below, `1111…` is the first line's and `2222…` the second's; the lines are T
and F, F written when the `tool_use` line came.

- **With a `uuid`, the CLI reports each line's life** (`turn_midturn_uuid.jsonl`, no extra flag):
  `{"type":"command_lifecycle","command_uuid":"2222…","state":…}` with `queued` as soon as it is written, `started`
  when the turn takes it in (here after the `tool_result`), and `completed` when it is answered.
- **The `result` names the lines it answers** in `user_message_uuids` (both here) and the first of them in
  `user_message_uuid`. `begun_message_ids` doesn't: it holds the API message ids of the turn's model replies, those of
  its `message_start` lines.
- The first line's `completed` comes **after** the `result`, so a `result` isn't always a turn's last stdout line;
  F's came before it.
- Before F is taken in, the first `system/status`, `message_start` and `assistant` lines carry `user_message_uuids` with
  the first line's uuid. The `system/status` after F's `started` lists both. The text line that answers both carries neither
  field.
- **`--replay-user-messages` adds an echo of each line**, `{"type":"user",…,"isReplay":true}`, with the line's own `uuid`
  and `content` as a string (`turn_midturn_replay.jsonl`: a `uuid` on both lines, and the flag). F's echo comes when the
  turn takes it in, just before its `started`, not when it is written.
- With the flag and no `uuid` on the lines, the echoes came with a uuid the CLI made up, and there was no
  `command_lifecycle` line and no `user_message_uuids` on the `result` (three runs, no fixture).
- The order of these lines was the same in all three runs of each probe. F's `queued` fell two to five lines after the
  `tool_use` line, among the lines that close that reply.

## Fixtures

| File | Run |
|---|---|
| `turn_text.jsonl` | "say hi in three words" |
| `turn_tool_read.jsonl` | one `read_thing` call |
| `turn_tool_approved.jsonl` | one `write_thing` call, approved |
| `turn_tool_denied.jsonl` | one `write_thing` call, denied |
| `turn_multi.jsonl` | three turns in one process: read, approved write, refused shell |
| `turn_not_signed_in.jsonl` | a turn with no credential |
| `turn_midturn_tool.jsonl` | a second line written while `read_thing` runs |
| `turn_midturn_text.jsonl` | a second line written while the reply streams |
| `turn_midturn_priority.jsonl` | the same as `turn_midturn_tool.jsonl`, the second line with `"priority":"later"` |
| `turn_midturn_now.jsonl` | the same, the second line with `"priority":"now"` |
| `turn_midturn_uuid.jsonl` | the same, both lines with a `uuid` |
| `turn_midturn_replay.jsonl` | the same, both lines with a `uuid`, under `--replay-user-messages` |
