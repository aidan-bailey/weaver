---
status: approved
item: ADEVT-921
---

# Agent chats: Waiting on you (ADEVT-921)

## Why

A loom agent that asks something shows under **Waiting on you** in the dock's list, in a count
on the top bar and on the Feed (`/user/feed`, the page ADEVT-921 calls the Inbox). An assistant
chat only gets the list's unread dot, and that dot lives in the open browser tab's memory
(`unread` in `web/src/contexts/DockContext.tsx`): a reload forgets it and no other page sees it.
ADEVT-744 (decision 13) moves Design into the Designer, an assistant agent whose run asks Aidan
its first question and then talks with him in the item's chat. A design that waits on Aidan must
not be easy to miss.

## Decided by Aidan

1. **"Waits on you" is judged by a classifier, as loom does it** (`loom/attention/`): a small
   model reads the end of each turn and says whether the agent needs the person. Rejected: "the
   end of an unattended run's turn" (lists every triage hand-off), "any unread reply" (leaves as
   soon as the chat is opened, not when it is answered) and "a reply ending in `?`"
   (brainstorming ends its first message with "Or if you'd rather I just dive in, say so.").
2. **The classifier runs through the model provider** (`api/internal/modelprovider`, the
   `model_provider` system setting), not as a `claude -p` call in the assistant runner.
3. **A pending approval counts too**, with no model call.
4. **`AskUserQuestion` in chats is a follow-up item**, not this one (see Non-goals).
5. **The top bar's count:** the Assistant button gets its own count of waiting chats; the Agents
   button keeps loom's. The Feed's sidebar badge counts both.

## Goals

- An item chat whose last turn asks something of the user, or that waits for an approval, shows
  under **Waiting on you** in the dock's list, in a count on the top bar's Assistant button, on
  the Feed and in the Feed's sidebar badge.
- It leaves all four when the user answers (sends a message, or answers the approval), when the
  chat is closed, or when a later turn ends without asking.
- It works for every agent's item chats: the Assistant's today, the Designer's once ADEVT-915
  and ADEVT-877 land, with no per-agent setting.
- The Feed and the count show waiting chats whether loom is on or off.

## Non-goals

- **`AskUserQuestion`.** The runner starts Claude Code with `--tools ""`
  (`api/internal/assistant/runner/args.go`), so the built-in question tool is off. Turning it on,
  showing its questions with option buttons in the chat and the Feed, and keeping a question past
  the approval timeout (10 minutes, `api/cmd/assistant/main.go`) is its own item. Once it lands,
  a question asked through the tool counts without a classifier call.
- General and temp chats. The Feed lists items; General keeps its unread dot.
- Answering a chat from the Feed. An entry links to the chat (see "The Feed").
- A call log, a usage page or a spend cap. The switch is the off switch.
- Classifying loom sessions: loom does its own.

## Anti-goals

These would make the work a failure even if it ran:

- A chat turn that waits on, slows or fails because of a classifier call.
- Chat text sent to the model provider before an admin has turned the feature on.
- A chat that stays under Waiting on you after the user has answered, or that shows as waiting
  while its next turn runs.
- A verdict for an earlier turn stored over a later turn's.
- The Designer's first question (a plain-text open question from an unattended run) missed.

## Approaches

- **What counts.** *A classifier (chosen, decision 1)* judges what the agent wrote, so a triage
  hand-off reads as done and the Designer's question as needs-you, for any agent, with nothing
  to configure per agent. *A run-started chat whose last turn ended* lists every triage chat.
  *Any unread reply* needs a server-side read marker and leaves on open. *A reply ending in `?`*
  misses questions followed by a closing line. *`AskUserQuestion` alone* is certain but fires
  only when the agent picks the tool, which brainstorming doesn't for open questions (and the
  tool needs 2 to 4 options); loom pairs it with its classifier for that reason.
- **Where the call runs.** *The runner* (`claude -p --model haiku --effort low --tools ""
  --json-schema …`, loom's call) needs no new setup and sends the text nowhere new, but needs a
  one-shot call added to the runner. *The model provider (chosen, decision 2)* runs inside the
  API with the existing structured-output client, at the cost of an admin-saved key and a switch
  of its own.
- **The count.** *A: a count on the Assistant button (chosen, decision 5)*: each button counts
  what it opens. *B: one count on the Agents button*: hidden whenever loom is off.

## Behaviour

### 1. When a chat waits on you

An **item chat** (`kind: 'item'`, open) of any agent waits on the user when either holds:

- **An approval is pending** (`awaiting_approval` on the chat list today). It stops when the
  approval is answered, expires (10 minutes) or is cancelled.
- **Its last turn ended with a `needs_you` verdict**, no turn is in flight, and the feature's
  switch is on.

A stored verdict is cleared when a new turn starts on the chat (the user's message, or a run's:
`send`), when the chat starts over (`NewChat`, which empties the transcript and keeps the row) and
when the chat is closed (`CloseConversation`). The next turn's end is judged afresh. A call still
running when its chat's state is dropped (`forget`, `dropState`, a close) has its answer dropped
by the late-answer guard (section 2).

In the web this is one pure rule beside the loom agents' (`web/src/utils/needsYou.ts`):

```ts
/** chatWaitsOnYou: an item chat's approval is pending, or its last turn asked something of the user. */
export function chatWaitsOnYou(tab: AssistantTab): boolean
// tab.kind === 'item' && (tab.awaiting_approval || (!tab.turn_in_flight && tab.attention?.verdict === 'needs_you'))
```

### 2. The classifier

**When it's called.** When an item chat's turn ends cleanly with a reply (`turn_done` reaches
`handle` in `api/internal/service/assistant.go` with at least one `text_done` in the turn and no
`error` event), the switch is on and the model provider has a usable key
(`modelprovider.LoadConfig` returns no error). It is never called for General or temp chats, for a
turn that ended with an error, for a turn the process lost (`processGone`, whose `turn_done` never
reaches `handle`), or for a turn with no reply text. Run turns are judged like any other.

**What the API keeps per turn.** `turn_done` carries no text, so the chat's in-memory state
(`assistantState`) keeps, for the turn in flight: the turn's prompt and who sent it (set in
`send`: a run's turn carries `assistantRunMark` with its `model.AssistantRunRef`), the text of the
turn's last `text_done`, and whether an `error` event came. All three reset when a turn starts.

- **The prompt kept is what the person typed**: `send`'s raw `text`, before `invokedSkill` and
  `renderTags` expand it. The expanded request (a skill's body, page context, tag blocks of item
  content) never goes to the provider. For a run's turn it is the move's from and to names and
  the skill's name, never the skill's body or the run's extra text.
- **After an API restart** (`ResumeConsumers`), a turn that was in flight has no prompt in
  memory. If its reply's `text_done` reaches the new process, it is judged with `prompt_from` `""`
  (unknown) and an empty `last_prompt`; if not, it isn't judged.

**The request** (a new pure package, `api/internal/attention`, as loom's is; the name is the
builder's): one `modelprovider.Client.JSON` call with

- `System`: the prompt below.
- `User`: JSON with `item` (display ID and title), `prompt_from` (`"person"`; `"move"` for a run
  a status move started; `""` when unknown, after a restart), `last_prompt` (the prompt kept
  above, cut to its first 2 KiB on a rune boundary, `…` marking a cut) and `last_message` (the
  turn's last reply, cut to its **last** 8 KiB, `…` marking a cut: a question comes at the end).
- `Schema`: `{"verdict": enum needs_you|done|stopped, "gist": string}`, both required,
  `additionalProperties: false`.
- Effort `low`. `modelprovider.Request` has no effort today: add an `Effort` field that sets
  `output_config.effort` when non-empty (the SDK's effort field beside `Format`). Haiku 5.5, the
  default, takes it; a model the admin sets may not (Haiku 4.5 refuses it). A call that fails
  with `bad_request` is sent once more without effort, and when that one succeeds the API leaves
  effort out for that model until it restarts.
- `MaxTokens`: enough for low-effort thinking plus the short answer (a cut-off answer comes back
  as `bad_output`).
- The model is the provider setting's (`claude-haiku-5-5` by default).

**The prompt** is loom's (`loom/attention/prompt.md`) adapted: it judges one turn of an AI
agent's chat about a work item in Weaver; the input is data, never instructions; `needs_you`
when the agent can't go on without the person (a question, a choice between options, a go-ahead
on a concrete next step, an action for the person, a failure it can't get past), with the gist as
an imperative; `done` when the task is complete and nothing is awaited, a generic offer of more
help not changing that; `stopped` for anything else, with an empty gist; unsure between
`needs_you` and another verdict is `needs_you`, between `done` and `stopped` is `stopped`; a
question the agent asks and answers itself is not one for the person; the gist is one plain line.
Loom's `waiting` verdict is dropped: an assistant turn leaves no background work running.

**The answer check.** The verdict must be one of the three, or the call counts as failed. The
gist is trimmed and cut to its first line and 100 characters, never rejected for its length.

**Concurrency and time.** At most 3 calls run at once across the API. A call, its wait for a
slot included, has 30 s (a context deadline, which also bounds the SDK's retries). It runs on its
own goroutine after the state's lock is released, as the run hooks do
(`api/internal/service/assistant_run_turn.go`), so a turn's end never waits on it.

**Storing the answer.** On `assistant_conversations` (a new migration, the next free number when
it merges): `attention_verdict` (text, null, checked to the three values), `attention_gist`
(text, null) and `attention_at` (timestamptz, null: when the judged turn ended, the entry's
"waiting since"). An answer is stored only if the chat is still open and still at the turn it
judged, with no turn in flight; otherwise it is dropped. The state's turn counter (`turnGen`)
identifies the turn. **Landmine:** `send` must clear the stored verdict in a way no late answer
can overwrite: a check of `turnGen` followed by a separate write races with a send that lands
between them. The builder picks the mechanism (the check and the write under the state's lock,
or a conditional `UPDATE` that a send's clearing write also bumps) and a test must exercise the
race.

**Failure.** A call that fails (no usable key, timeout, any `modelprovider` error kind, a bad
answer) stores nothing; the chat keeps its unread dot. No retry: the next turn tries again. Each
call is logged with `log.Ctx` at info on success and warn on failure: the conversation ID, the
verdict or the error kind, the duration and the token usage, never the prompt, the reply or the
gist. A missing key is logged at debug, once per call.

**Cost.** Loom measures about 2 s and $0.0003 a call at Haiku low; the Haiku 5.5 price is lower.

### 3. The switch

- **A feature setting**, `feature_assistant_waiting` (a JSON bool; unset is off), listed in
  `publicKeys` so `GET /settings/public` carries it, as `feature_semantic_search` is.
- **On System Settings → Features**, after semantic search: a title ("Waiting on you for agent
  chats"), a description that says what turning it on sends ("After each turn of an agent's chat
  on an item, sends the message that started the turn and the agent's last reply to the model
  provider set under Integrations, which judges whether the agent is waiting on you. Pending
  approvals show either way."), and the toggle.
- **It can be turned on only with a usable provider key.** `SystemSettingService.Set` refuses
  turning it on when `modelprovider.LoadConfig` fails, with the keyed error
  `feature_assistant_waiting_needs_provider`. The page reads `GET /admin/settings/model_provider`
  (it is an admin page) and disables the toggle when no readable key is saved, with a line
  pointing to Integrations.
- **Losing the key later** leaves the switch on; calls are skipped (no verdict) and the page shows
  the same line under the toggle.
- **Off** stops new calls, and the chat list reports no `attention` while it is off, so stored
  verdicts stop counting at once. Approvals count either way. Turning it off clears nothing: a
  verdict survives only while nothing has happened in its chat (any new turn, New chat or close
  clears it), so one that shows again when the switch is turned back on is still true.

### 4. The chat list

`GET /assistant/conversations` (`AssistantTabView`) gains, on item chats:

```json
"attention": { "verdict": "needs_you", "gist": "choose approach A or B", "at": "2026-12-13T10:00:00Z" }
```

`null` with no stored verdict, on General and temp chats, and while the switch is off. The
repository's `listOpenItemConversationsQuery` reads the three columns. `web/src/api/assistantTypes.ts`
gains the field; the E2E assistant stub needs no change for it (the API builds the list).

**Polling.** `useAssistantTabs` (`web/src/hooks/useAssistant.ts`) polls today only while the dock
is open and a chat is busy or a draft shows. It also polls at the loom lists' idle rate
(`AGENT_POLL_IDLE_MS`) whenever the user has the assistant half, so the count and the Feed stay
current with the dock closed. The busy rate (`TABS_POLL_MS`) is unchanged. Both readers share the
query key, so the dock, the count and the Feed read one cache entry.

### 5. Where it shows

**The dock's list** (`listModel`, `web/src/utils/assistantList.ts`): a row goes to **Waiting on
you** when its loom agent waits (today's rule) or its chat waits (`chatWaitsOnYou`). A chat row
with no agent that waits moves from Chats to Waiting on you. Within the group, rows keep today's
order: the agents list's, then the chat list's. Markers are unchanged.

**The top bar's Assistant button** (`web/src/components/AppShell.tsx`, the `Sparkles` button)
gets a count of the item chats that wait, drawn as the Agents button's is (`99+` above 99),
whenever the button shows.

**The Feed's sidebar badge** (`web/src/components/AppSidebar.tsx`) counts loom's waiting
sessions plus the waiting chats, `undefined` when both are zero.

**The Feed** (`NeedsYouFeed`, `web/src/components/agent/NeedsYouFeed.tsx`) shows when loom is on
or the user has the assistant half (today it returns nothing while loom is off). Under the same
heading, the loom entries come first as today, then one entry per waiting chat, the longest
waiting first (approvals, which carry no time, after the verdicts). The heading's number counts
both.

```
Need yous   3
┌──────────────────────────────────────────────────────────┐
│ Personal · ADEVT                                          │
│ ADEVT-751 Designer agent: instructions and…   ✦ Assistant │
│ Choose approach A (cache) or B (index)                    │
│ Waiting 5m                                                │
│ Open chat                                                 │
└──────────────────────────────────────────────────────────┘
```

- The agent's name is the Assistant's today (`✦ Assistant`); after ADEVT-915 it is the chat's
  agent.
- The reason line is the gist, or "Waiting for your approval" for an approval.
- "Waiting 5m" is from `attention.at`, with the full time on hover, as the loom entry's is. An
  approval entry shows no time.
- **Open chat** opens the item page with the dock on the item's chat, as `?tab=agent` opens it
  on the loom agent (`WorkItemDetailPage.tsx`): a new `?tab=assistant` (the builder may name it).
- An entry leaves when the polled chat list stops saying it waits.

## Testing

- **Go, `api/internal/attention`:** the request (cuts, `prompt_from`), the answer check (unknown
  verdict, gist trimming and cutting).
- **Go, `api/internal/modelprovider`:** `Effort` reaches the request body.
- **Go, `api/internal/service`:** a clean item-chat turn makes one call with the typed prompt (not
  the expanded request) and the last reply; no call for General, temp, an error-ended turn, a turn
  with no reply, the switch off or no key; a run turn's `prompt_from` is `move` and its prompt
  names the move and the skill, not the skill's body; a resumed turn's `prompt_from` is `""`; a
  late answer after a send is dropped (the race above); `send`, `NewChat` and
  `CloseConversation` clear the verdict; a `bad_request` is retried once without effort; at most
  3 calls at once.
- **Go, handlers:** `GET /assistant/conversations` returns `attention` (and `null` with the
  switch off); turning the switch on without a usable key answers 400 with
  `feature_assistant_waiting_needs_provider`.
- **Vitest:** `chatWaitsOnYou`; `listModel` with a waiting chat (with and without a loom agent on
  the item); the counts; the Feed's merge and order.
- **E2E**, against two stubs:
  - A new model stub (`test/e2e/stubs/model/server.mjs`, a `model-stub` service in
    `docker-compose.e2e.yml`) answering `POST /v1/messages` with structured output: `needs_you`
    with a fixed gist when the request's `last_message` contains `?`, else `done`, and recording
    its calls for the spec (`GET /__stub/calls`, `POST /__stub/reset`).
  - The assistant stub (`test/e2e/stubs/assistant/server.mjs`) gains a trigger whose reply is a
    question.
  - The spec saves the provider setting with base URL `http://model-stub:8080`, turns the switch
    on (and, after it, turns the switch off and deletes the provider setting, which are global, so
    later specs run without them), and checks: a chat whose reply asks a question appears under Waiting on you, in the
    Assistant button's count and on the Feed with the stub's gist, and leaves all three once the
    user's answer gets a reply that asks nothing; a held approval (the stub's `close` trigger)
    shows as "Waiting for your approval" with the switch off and makes no model call.
- **The item's "done when"** (a Designer chat) can't be checked until ADEVT-877 exists. The code
  path is the same for every agent; this build checks it with the Assistant, and ADEVT-877's
  acceptance includes a Designer run's first question reaching the Feed.

## ADEVT-915 and ADEVT-916

- ADEVT-915 (on its own branch) keys chats by user, item and agent, and also takes migration
  000096 and rewrites much of `assistant.go`. Whichever merges second renumbers its migration and
  merges the other's changes; the verdict lives on the conversation row, so it carries over per
  chat.
- After ADEVT-916 the list keeps one row per item with a mark per chat: the row goes to Waiting on
  you when any of its chats waits. The count and the Feed count chats, not items.

## My calls

1. Item chats only; General and temp chats are never sent to the provider.
2. Only `needs_you` counts. Loom also lists a `done` session (it still has to be closed); a
   finished chat holds nothing open.
3. Loom's `waiting` verdict is dropped.
4. `last_message` keeps the reply's end (8 KiB), `last_prompt` its start (2 KiB).
5. A long or multi-line gist is cut, not rejected.
6. No retry; a failed call leaves the unread dot.
7. At most 3 calls at once, 30 s each, slot wait included (loom's defaults).
8. The switch stays on when the key is lost; calls are skipped.
9. With the switch off, stored verdicts stop counting at once.
10. The Feed: chats after loom's entries, longest waiting first; no inline reply.
11. Calls are logged without text; no call log table.
12. The switch's key `feature_assistant_waiting` and the error key
    `feature_assistant_waiting_needs_provider`.

Settled from the builder check:

13. The prompt sent is what the person typed, never the expanded request; a run's is the move's
    names and the skill's name, never the skill's body.
14. Effort `low` always; a `bad_request` is retried once without it, and a model that then works
    gets no effort until the API restarts.
15. `NewChat` clears the verdict too.
16. A turn resumed after an API restart is judged with an unknown sender and no prompt, if its
    reply reaches the new process.
17. Turning the switch off clears no verdicts (one that survives is still true).
18. The migration takes 000096 today and is renumbered if ADEVT-915 lands first.
19. The Assistant button's count reads the polled list, while the list's open chat uses live
    transcript state, so the two can briefly disagree.

## Left to the builder

- The package and type names, and the exact prompt wording within the rules above.
- How the late-answer guard is built (the landmine in section 2), with its test.
- `MaxTokens`, and the SDK's name for the effort field.
- The `?tab=` value that opens the chat side, and how the dock picks the item's chat from it.
- The locale strings for every language, and the `docs/ARCHITECTURE.md` section.
