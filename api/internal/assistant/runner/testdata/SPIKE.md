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

## Fixtures

| File | Run |
|---|---|
| `turn_text.jsonl` | "say hi in three words" |
| `turn_tool_read.jsonl` | one `read_thing` call |
| `turn_tool_approved.jsonl` | one `write_thing` call, approved |
| `turn_tool_denied.jsonl` | one `write_thing` call, denied |
| `turn_multi.jsonl` | three turns in one process: read, approved write, refused shell |
| `turn_not_signed_in.jsonl` | a turn with no credential |
