# Mid-turn Messages and Interrupt Spike Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Answer ADEVT-612's six questions about Claude Code's raw stream-json protocol from recorded runs, and commit the fixtures and the write-up batch 3 designs from.

**Architecture:** A throwaway harness outside the repository starts the real `claude` CLI with the runner's flags and writes each stdin line when a named stdout event arrives. Each task records its runs, scrubs the chosen ones into fixtures, and writes its part of `SPIKE.md`. Nothing in the worktree is edited by a task: the task leaves its files in an `out/` directory and the controller copies and commits them.

**Tech Stack:** Claude Code CLI (2.1.355 on the host, 2.1.334 from npm), two small stdio MCP servers, `jq`.

**Spec:** `docs/superpowers/specs/2026-12-22-claude-code-midturn-interrupt-spike-design.md`

## Global Constraints

- **Serves ADEVT-612.** Commit prefix `[ADEVT-612]`. No `Co-Authored-By` trailer.
- **Work only under** `/tmp/epic-runner-adevt-608/spike/` (`harness/`, `runs/`, `out/`, `NOTES.md`). Read the repository at `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-608-dock-chats-immedia_18f38a390dec4d5b`; never write, stage or commit there: another agent is building in it. Never touch the loom repository or any other checkout.
- **The CLI's flags** are the runner's (`ClaudeArgs`, `api/internal/assistant/runner/args.go`), with the spike's additions: `-p --input-format stream-json --output-format stream-json --verbose --include-partial-messages --tools "" --strict-mcp-config --mcp-config <file> --allowedTools mcp__probe__read_thing --permission-prompt-tool mcp__assistant__approve --system-prompt <a short fixed prompt> --model haiku --setting-sources ""`. A probe that needs another flag (`--replay-user-messages`) says so in `SPIKE.md`.
- **A clean environment:** start the CLI with only `PATH`, `HOME`, `CLAUDE_CONFIG_DIR` (its value in the task's own shell), `DISABLE_AUTOUPDATER=1` and `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, from an empty working directory under `runs/`. No API key. Never print, copy or commit anything from `CLAUDE_CONFIG_DIR`.
- **A user line** is exactly `{"type":"user","message":{"role":"user","content":"<text>"}}` plus a newline, unless the probe is about another field.
- **Budget:** at most 80 model turns across both tasks, each a short prompt. Count them in `NOTES.md`. At 80, stop and report.
- **Every probe runs three times.** The fixture is one run; `SPIKE.md` says where the runs differed.
- **A fixture is stdout only,** one JSON object per line, scrubbed: hook lines dropped; the `system/init` line cut to the keys `turn_text.jsonl` keeps (`type, subtype, cwd, session_id, tools, mcp_servers, model, permissionMode, apiKeySource, claude_code_version, uuid`); `cwd` set to `/home/assistant/work/00000000-0000-0000-0000-000000000001`; email `admin@example.com`; the organisation's id and name as the existing fixtures have them; `credential_expires_at` replaced with `2099-01-01T00:00:00Z`.
- **`SPIKE.md` states only what a recorded run shows,** and names the fixture and the stdin lines for each statement. What the docs say and no run confirmed is marked "not confirmed".
- No Go code, no test, no change outside `api/internal/assistant/runner/testdata/`.

## Review Focus

- A statement in `SPIKE.md` that no line of its fixture supports. Each task's last step lists, per statement, the fixture line numbers that show it.
- A "mid-turn" line that in fact arrived after the turn's `result` (timing luck). Each mid-turn fixture's side log must show the stdin line written before the `result` line's arrival time.
- An account detail in a fixture: the home directory, the scratch path, an email address, an organisation name, a credential expiry. The scrub check in each task must find none.
- A fixture `parseFixture` cannot load: a line that is not one JSON object, a blank line, a line over 4 MiB.
- This machine leaking into a run: a `system/init` line that lists a tool, MCP server, plugin or hook beyond `probe` and `assistant`.

---

### Task 1: The harness, and a message written mid-turn (ADEVT-612, questions 1, 5 and 6)

**Files (all under `/tmp/epic-runner-adevt-608/spike/`):**
- Create: `harness/` (the driver and the two MCP servers), `NOTES.md`, `runs/<probe>/<n>/{stdout.jsonl,stdin.log,mcp.log}`
- Create: `out/turn_midturn_tool.jsonl`, `out/turn_midturn_text.jsonl`, `out/turn_midturn_replay.jsonl`, `out/SPIKE.md`

**Interfaces (what Task 2 relies on):**
- `harness/run <scenario> <run-dir>`: starts the CLI as the Global Constraints say, plays the scenario, and leaves `stdout.jsonl` (raw, each line prefixed in a side file `stdout.times` with its arrival time in ms), `stdin.log` (each line written, its time, and the number of the stdout line it followed) and `mcp.log` (each MCP call's start, end and cancellation with times).
- A scenario is a list of steps "when stdout shows X, write line Y" and "release the approval"; `NOTES.md` documents the scenario format with one example.
- MCP server `probe`: `read_thing` (allowlisted; argument `delay_seconds`, sleeps that long, returns a short string) and `write_thing` (not allowlisted, so it asks for approval). MCP server `assistant`: `approve`, which answers `{"behavior":"allow","updatedInput":<input>}` only when the harness releases it (a file the scenario creates), and logs a `notifications/cancelled` it receives.
- `harness/scrub <stdout.jsonl> <out-file>`: applies the fixture rules of the Global Constraints.
- `NOTES.md`: the turn count, each run with what it showed, and anything tried that did not work.

- [ ] **Step 1: Build the harness** in any language already on this machine (Node or Go; no new global installs). Read `api/internal/assistant/runner/args.go` for the flags and `api/internal/assistant/runner/approve.go` for the approval tool's arguments and reply.
- [ ] **Step 2: Smoke run.** Scenario: one user line "Say hi in three words." Expected: `system/init` first, with `claude_code_version` 2.1.355, `mcp_servers` exactly `probe` and `assistant`, `tools` only `mcp__probe__*`; one `result` with `subtype` `success`. If the output has the shape of `testdata/turn_not_signed_in.jsonl`, stop and report BLOCKED (the account is not signed in). If `init` lists anything else, fix the environment before going on.
- [ ] **Step 3: Question 1, during a tool call.** Line 1 asks for `read_thing` with `delay_seconds: 8` and then a one-sentence summary. When the `tool_use` for it shows, write line 2 ("Also tell me the capital of France."). Record: where line 2 is read (before or after the tool result, in the same turn or a new one), whether `system/init` repeats, how many `result` lines come and each one's `queued_turn_count`, `result_index`, `begun_message_ids`, `num_turns`.
- [ ] **Step 4: Question 1, during text streaming.** Line 1 asks for a 150-word paragraph (no tool). After the third text delta, write line 2. Record the same things.
- [ ] **Step 5: Question 5.** Repeat Step 3 with a `priority` field on line 2's object, with each value the installed CLI accepts (find them in the installed CLI package or the Agent SDK's source on this machine; record where you found them). Record whether any value defers line 2 until after line 1's `result`. A fixture (`out/turn_midturn_priority.jsonl`) only if one does.
- [ ] **Step 6: Question 6.** Repeat Step 3 with a `uuid` on each user line, then with `--replay-user-messages`, then with both. Record which stdout lines carry a line's uuid, and whether `begun_message_ids` names them. Save the most telling run as `out/turn_midturn_replay.jsonl`.
- [ ] **Step 7: Scrub and check.** Scrub the chosen runs into `out/`. Then, for every file in `out/*.jsonl`: `jq -e 'type=="object"' <file> >/dev/null` exits 0; `grep -c '^$' <file>` is 0; `grep -nE '/tmp/|/home/|/tb/|@|expires' <file>` shows only `/home/assistant/work/…`, `admin@example.com` and the placeholder expiry. Expected: clean.
- [ ] **Step 8: Write `out/SPIKE.md`:** a copy of `api/internal/assistant/runner/testdata/SPIKE.md` with a new section `## Mid-turn messages and interrupt (2026-12-22, \`2.1.355\`)` after the `claude auth status` section, holding the harness in five lines, then `### A message written mid-turn` (question 1), `### Holding a message until the turn ends` (question 5) and `### Which output answers which message` (question 6); and one row per new fixture in the `## Fixtures` table. In `NOTES.md`, list for each statement the fixture and line numbers that show it.
- [ ] **Step 9: Hand over.** Report the files in `out/`. The controller copies `out/*.jsonl` and `out/SPIKE.md` to `api/internal/assistant/runner/testdata/` and commits `[ADEVT-612] Spike: a message written mid-turn on Claude Code's stream-json`.

---

### Task 2: Interrupt, the fallback, the pinned version, and the verdicts (ADEVT-612, questions 2, 3 and 4)

**Files (all under `/tmp/epic-runner-adevt-608/spike/`):**
- Modify: `harness/` (interrupt steps in a scenario), `NOTES.md`, `out/SPIKE.md`
- Create: `out/turn_interrupt_text.jsonl`, `out/turn_interrupt_tool.jsonl`, `out/turn_interrupt_approval.jsonl`, `out/turn_interrupt_queued.jsonl`, `out/turn_interrupt_cancel_queued.jsonl`

**Interfaces:**
- Consumes: Task 1's `harness/run`, `harness/scrub`, the scenario format and `NOTES.md`. `out/SPIKE.md` starts as the committed `testdata/SPIKE.md` (Task 1's section is in it).

- [ ] **Step 1: Question 2, the interrupt line.** During a streamed 150-word paragraph, write `{"type":"control_request","request_id":"spike-1","request":{"subtype":"interrupt"}}`. If no `control_response` comes, find the shape the Agent SDK writes (its transport source on this machine or in the installed CLI package) and try that; record every shape tried in `NOTES.md`. Record every stdout line after the interrupt: the `control_response`, the `result` (its `subtype`, `is_error`, `terminal_reason`), anything else. Then write a new user line and record whether a turn runs.
- [ ] **Step 2: Question 2, during a tool call.** The same during `read_thing` with `delay_seconds: 8`. Record also what `mcp.log` shows for the call (finished, or cancelled and when).
- [ ] **Step 3: Question 3.** Line 1 asks for `write_thing`. When `approve` is called (`mcp.log`), interrupt without releasing the approval. Record what `approve` sees (a cancellation, or nothing), what stdout shows, whether the tool ran, and whether a new user line is accepted.
- [ ] **Step 4: Question 4.** During `read_thing` with `delay_seconds: 8`, write a second user line, then the interrupt. Record whether the second line runs as the next turn. Repeat with `"cancel_queued": true` in the interrupt's `request` and record whether it is dropped.
- [ ] **Step 5: The fallback.** During a streamed paragraph, kill the process. Start a new one with `--resume <session_id>` and ask "What did you last write?". Record the time from the kill to the new `system/init`, and whether the cut text is in the resumed conversation.
- [ ] **Step 6: The pinned version.** `npm install --prefix /tmp/epic-runner-adevt-608/spike/cli-2.1.334 @anthropic-ai/claude-code@2.1.334` (through `nix develop -c` from the repository if `npm` is not on `PATH`; an install into the scratch directory only). If it starts (`<prefix>/node_modules/.bin/claude --version` prints 2.1.334), re-run Task 1's Step 3 and this task's Step 1 on it, once each, and record what differs. If it does not start on this machine, record the error and go on.
- [ ] **Step 7: Scrub and check,** as Task 1's Step 7, for the new files.
- [ ] **Step 8: Finish `out/SPIKE.md`:** in the same section, `### Interrupt` (question 2), `### Interrupt while an approval waits` (3), `### Interrupt with a message waiting` (4), `### Kill and resume`, `### On 2.1.334`, and `### Verdicts`: a go or no-go for next step, now, when finished and Stop, each with what the runner must do (which line to write, which stdout line ends what, what Weaver must hold itself). Add the fixtures' rows. In `NOTES.md`, list for each statement the fixture and line numbers that show it.
- [ ] **Step 9: Hand over.** The controller copies and commits `[ADEVT-612] Spike: interrupt, kill and resume, and the verdicts for the assistant's send modes`.
