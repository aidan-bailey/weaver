---
status: approved
item: ADEVT-608
---

# Spike: mid-turn messages and interrupt on Claude Code's raw stream-json protocol

Batch 2 of ADEVT-608: ADEVT-612, alone. The item lists six questions and its acceptance criteria;
this document fixes how the spike is run and what it hands to batch 3 (ADEVT-613, 614, 622). A
choice the owner made is marked **Decided**; one made here is marked **Call**, with what it costs
if wrong.

## Why

The assistant's runner starts one `claude -p` process per conversation and writes user turns to its
stdin as JSON lines (`api/internal/assistant/runner/args.go`). Today it refuses a second message
while a turn runs (`Manager.Send` returns `ErrTurnInFlight`), ends a turn on any `result` line, and
stops a turn only by killing the process. Batch 3 wants three send modes and a Stop in the
assistant. What Claude Code does with a line written mid-turn, and how an interrupt looks on raw
stdin, is known only from the Agent SDK's docs. Batch 3's design needs it from recorded runs.

## Goals

- Each of the item's six questions answered from recorded runs of the real CLI.
- Fixtures that batch 3's parser tests can load as they are.
- A go or no-go for each mode (next step, now, when finished), and for Stop, with what the runner
  must do for each go.

## Non-goals

- No change to the runner, the parser, the API or the web. No Go code is committed.
- No bump of the pinned CLI version (`docker/Dockerfile.assistant`).

## Anti-goals

- An answer taken from the docs, or from one lucky run.
- A fixture that holds a local path, an email address, an organisation name or a credential.

## Constraints

- **Decided (2026-12-22):** the spike runs the real Claude Code on this machine, a few dozen short
  Haiku turns on the owner's logged-in account. No API key is used.
- The harness is throwaway and lives in a scratch directory outside the repository. Only
  `SPIKE.md` and the fixtures are committed.
- `make lint-docs` skips `testdata/`, so nothing checks `SPIKE.md` but its reader.

## Approaches

1. **A scripted harness drives the CLI (chosen).** A script starts `claude` with the runner's flags,
   reads stdout line by line, and writes each stdin line when a named stdout event arrives ("after
   the first `tool_use`", "after the third text delta"). Every run can be repeated with the same
   timing, and the script is the record of what was sent when.
2. **Runs driven by hand**, as the 2026-12-08 system-prompt check was. Quick, but a line cannot be
   placed inside a two-second tool call reliably, and no run can be repeated.
3. **Through Weaver's runner**, patched to write mid-turn. It tests the real path, but it builds
   the feature before the protocol is known, in code batch 3 will rewrite.

The first is the only one that can tell behaviour from timing.

## The harness

- **Flags:** the runner's exact list (`ClaudeArgs`), with `--model haiku`, `--setting-sources ""`
  and an empty working directory, started with a clean environment (`PATH`, `HOME`,
  `CLAUDE_CONFIG_DIR`, `DISABLE_AUTOUPDATER=1`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`), so
  no hook, plugin or setting of this machine reaches a run.
- **Two MCP servers,** as in the first spike: `probe` with `read_thing` (allowlisted; takes a delay
  in seconds, so a tool call can be held open) and `write_thing` (needs approval); `assistant` with
  `approve`, which waits until the harness releases it. Both log when a call starts, ends and is
  cancelled, so the spike sees whether an interrupt cancels a waiting MCP call.
- **Each run records** raw stdout with arrival times, and a side log of every stdin line with the
  stdout line it followed.
- **Call: versions.** The host CLI is 2.1.355; the image pins 2.1.334. Every probe runs on 2.1.355.
  The mid-turn and interrupt probes (questions 1 and 2) run again on 2.1.334, installed with npm
  into the scratch directory, if it starts on this machine. `SPIKE.md` says which answers hold at
  the pin and whether batch 3 must move it. Cost if wrong: batch 3's design opens with the pin
  question unanswered.
- **Call: each probe runs three times.** The fixture is one run; `SPIKE.md` notes where runs
  differed.

## Probes

| # | Question | Run | Fixture |
|---|---|---|---|
| 1 | A user line mid-turn | written during a held `read_thing`; written during text streaming | `turn_midturn_tool.jsonl`, `turn_midturn_text.jsonl` |
| 2 | Interrupt | the stdin line (candidates tried until one is answered), during streaming and during a tool call; then a new user line | `turn_interrupt_text.jsonl`, `turn_interrupt_tool.jsonl` |
| 3 | Interrupt while `approve` waits | what the MCP call sees, what the model is told | `turn_interrupt_approval.jsonl` |
| 4 | Interrupt with a line waiting | with and without `cancel_queued` | `turn_interrupt_queued.jsonl`, `turn_interrupt_cancel_queued.jsonl` |
| 5 | Can Claude Code hold a line until the turn ends? | the user line's `priority` field and any other field the CLI accepts | a fixture only if one defers |
| 6 | Which output answers which line? | a `uuid` on the user line, `--replay-user-messages`, and the `result` line's `begun_message_ids`, `result_index` and `queued_turn_count` | `turn_midturn_replay.jsonl` |

For each run `SPIKE.md` records: where the line was read, whether `system/init` repeats, how many
`result` lines came and what each carries, and whether the next line was accepted.

**Call: one more run, the fallback.** Kill the process mid-turn and start again with `--resume`:
how long it takes and whether the cut turn's text is kept. It is what Stop does if the interrupt
is a no-go, and a baseline if it is a go. Cost if wrong: a few turns.

## Fixtures

Stdout only, so `parseFixture` loads them. Scrubbed as the existing ones are: hook lines dropped,
the `system/init` line cut to the keys `turn_text.jsonl` keeps, local paths, email and organisation
replaced with the placeholders already in use. **Call:** `credential_expires_at` is also replaced
in the new fixtures. Before the commit, a search of the new files for the home directory, the
scratch path, the account's email and organisation must find nothing.

A fixture no test reads is accepted here (`turn_tool_approved.jsonl` is one already); batch 3's
parser tests take them up.

## What is written

- A new section in `api/internal/assistant/runner/testdata/SPIKE.md`, dated, with the versions:
  the six answers, each naming its fixture and the stdin lines sent; the fallback run; a go or
  no-go for next step, now, when finished and Stop, each with what the runner must do.
- A comment on ADEVT-608 and on ADEVT-613 saying what the findings change in the backend item.

## Left to the builder

The harness's language, the prompts, and fixture names beyond the two prefixes the item fixes
(`turn_midturn_*`, `turn_interrupt_*`).

## If the protocol says no

A no-go is a result. If no stdin line interrupts a turn, or a mid-turn line is never read before
the turn ends, `SPIKE.md` records what was tried, and batch 3's design starts from the fallback run
above (kill and resume) and from Weaver holding the message itself.
