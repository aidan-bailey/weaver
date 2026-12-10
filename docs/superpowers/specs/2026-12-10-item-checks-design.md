---
status: approved
item: ADEVT-597
---

# Item checks: flag work items that repeat, contradict or overtake each other

Decisions marked **(call)** were made by the designer and not by the owner. The owner can
overrule any of them; everything else is the owner's decision, taken in the item's agent chat.

## 1. Intent

A project's tracker grows faster than anyone can hold in their head, and several coding agents
file and work items at once. Items start to disagree: two ask for the same work, one still
states a plan that a later item changed, two open items want opposite things. Nobody is told.
ADEVT-568 is an item filed by hand only to say that ADEVT-563's description had gone stale.

With this feature Weaver checks each open item against the items nearest to it and stores what
it finds. A person sees the findings on the item, and an agent is told about them before it
starts work, so the way forward is settled before work is repeated or built on a wrong premise.

The item first proposed doing this with Graphiti, the fact graph Weaver keeps for repository
memories. A spike (§5) showed a cheaper check does the job better. Graphiti is not used.

## 2. Goals

1. With the feature on, every open item (status category `todo` or `in_progress`) is checked
   a few minutes after it, or an item near it, changes. With it off, nothing is checked and no
   item text leaves the installation.
2. A check stores findings of five kinds (§7.4), each naming the other item, quoting a
   statement from each side and giving a reason.
3. Findings show on the item page, in the MCP tool `get_items`, and in the starting prompt
   Weaver gives a Loom agent. The items list can be filtered to items that have findings.
4. A finding goes away by itself once the texts no longer show it. A person can dismiss one,
   and a dismissed finding does not come back for that pair of items and kind.
5. The model provider's API key is stored in Weaver, encrypted, and managed on the System
   Settings page.
6. An item write is never slowed and never fails because of a check, the embedder or the
   model provider.

## 3. Non-goals

- A fact graph for work items, and any use of the Graphiti service or FalkorDB.
- Drafting the fix. Weaver names the problem; a person or an agent edits the item.
- Findings between items of different projects.
- Checking done or cancelled items as subjects. They are still read as candidates.
- Checking items against the repository's docs or code. ADEVT-568's case, a description that
  contradicts a design doc, stays out of reach.
- Model providers other than the Anthropic API **(call)**. The setting names its provider so
  another can be added.
- Moving the assistant's key (`ASSISTANT_ANTHROPIC_API_KEY`) or Graphiti's (`LLM_API_KEY`)
  onto the stored setting **(call)**. The owner is rethinking ADEVT-561's ruling that Weaver
  never stores an Anthropic key; each of those keys is read by another container, so moving
  it is a follow-up item of its own.
- A per-project switch. Weaver has no per-project settings today.
- A spend cap or usage page. Turning the feature off is the off switch.
- An MCP tool that dismisses a finding **(call)**: an agent that fixes the text clears the
  finding the normal way, and a wrong finding is a person's to dismiss.
- The filter on the watchlist and queue pages **(call)**.

## 4. Anti-goals

These would make the work a failure even if it ran:

- An item or comment write that waits on, or fails because of, a check.
- Item text sent to a model provider without an admin having turned the feature on.
- A dismissed finding that comes back, or one finding shown twice because each of two items
  reported it.
- A parent and its sub-items, or two items already joined by a relation, flagged as
  duplicates of each other.
- A finding that outlives its cause: the description was fixed, or the other item deleted,
  and the finding still shows.
- The API key readable through any API response or log line.
- Finding text treated as instructions. It quotes item text, which any member, and in a
  helpdesk project a customer, can write.

## 5. What the spike settled

One run on 2026-12-10 over 80 real ADEVT items (33 done, 47 open, 102 comments), both
detectors on Claude Haiku 5.5. The numbers and the findings are in ADEVT-597's comments.

| Finding | Consequence here |
|---|---|
| Graphiti, with each description and each item's comments as an episode: 1,932 model calls, about $0.88, 29 minutes. Of 51 facts it invalidated across items, about 8 were real. Most false flags were true statements a later item restated. | No graph (§6.1). |
| Graphiti has no finding for "the same work" or "two open items that conflict". | The check asks about whole items. |
| One model call per item, given the item and its 5 nearest items by the stored embeddings: 80 calls, about $0.20, under 5 minutes at 4 in parallel. 72 findings; about 15 of the 18 high-confidence ones were real, and the medium ones were mixed but held the only duplicate found and most of the overlaps. | The check is this call. High and medium findings are kept, low ones dropped (§7.4). |
| The first prompt told the model an empty answer was expected and that follow-ups are normal. It found nothing in three known cases. The second prompt, which says a statement is stale even when the other item is a deliberate follow-up, found them. | The prompt starts from the second version (§7.3). |
| The most reliable kind, 8 of the 18 high-confidence findings, was a description its own comments contradict. | A fifth kind, `self_stale` **(call)**. |
| Most noise was done items whose descriptions later work overtook. | Only open items are subjects. |
| ADEVT-18's stale statement was caused by ADEVT-231, which was not among its 5 nearest items. The check reached it through ADEVT-90 instead. | Accepted: a pair that is not near as whole items can be missed. |
| A check averaged about 9,700 input and 2,900 output tokens, about $0.0025, and took about 14 seconds. | A backfill of 500 open items is about $1.25 and half an hour. One call can pass the worker's 30-second ack wait, so the queue is Postgres (§7.1). |

The precision figures are the designer's reading of one run, not a measured benchmark.

## 6. Approaches

### 6.1 How items are compared (the owner chose the first)

| Approach | Trade-off |
|---|---|
| **A built-in check of each item against its nearest items** (chosen) | No new service: it reuses the embeddings semantic search already stores. It misses pairs that are not near each other as whole items. |
| A scheduled agent session that sweeps open items and comments on them | No product code, but nothing is shown when an agent picks an item up, and it is the owner's tooling, not a Weaver feature. |
| Graphiti for work items, as the item first proposed | Reuses the memory pipeline, but §5: four times the cost, mostly false flags, and no way to say two items are the same work. |

### 6.2 Where the model call runs (the owner chose the second)

| Approach | Trade-off |
|---|---|
| A new route on the Graphiti service | Smallest build, since that service already holds a key and a provider switch. The check would work only where Graphiti and FalkorDB run, though it uses no graph. |
| **A model client in the Go worker** (chosen) | The check needs only semantic search. Go gains its first model client and a new dependency. |

### 6.3 Where the key lives (the owner chose the second)

| Approach | Trade-off |
|---|---|
| The worker's environment, reusing `LLM_API_KEY` | Nothing new to store, and ADEVT-561's rule holds. Changing the key means editing `.env` and restarting. |
| **A system setting, encrypted in the database** (chosen) | Managed where the switch is, no restart. Weaver now stores an Anthropic key, which ADEVT-561 decided against for the assistant; the owner is rethinking that ruling. |

The stored key follows the SMTP password, the one secret Weaver stores today, and does not
wait for ADEVT-562's secret store **(call)**: that store is for secrets injected into agent
sessions and its design is not settled.

## 7. Design

### 7.1 When a check runs

- **The queue is a Postgres table, one row per work item**, with when the item is due, a
  lease, an attempt count, the time of the next attempt, and a hash of the last model input.
  A periodic worker task claims due rows under a time budget, a few at a time **(call: at
  most 4 at once, the spike's figure)**. It follows the memory graph's queue
  (`api/internal/service/memory_graph.go`): a lease keeps two worker replicas off one item,
  and the task is always scheduled and asks the switch before each claim.
- **An item becomes due after its embedding is written**, not when the item is written. The
  worker's `embed.index` task (`api/internal/workers/embed_index.go`) marks the item due once
  it has indexed a work item, or a comment's item once it has indexed a comment. The check
  searches by the stored embedding, so this order means it never searches with a stale one,
  and it covers every write path that already publishes `embed.index`. Deleting a comment
  marks its item due the same way.
- **A change to an item also marks due its 5 nearest open items, and every open item that
  has a finding naming it** **(call)**. A decision recorded on one item is what makes its
  neighbour stale: ADEVT-526's landing decision made ADEVT-519 stale. And an edit that removes
  a problem can move the item's embedding away from the item holding the finding, so nearness
  alone would leave that finding standing.
- **A relation added or removed, and a parent set or removed, mark both ends due.** These
  writes publish no `embed.index`, so they publish a small event of their own that a worker
  task turns into the same marking. The service only publishes, best effort, as it does for
  `embed.index`.
- **Due means "not before"**: 2 minutes after the latest change, and never more than 10
  minutes after the first unhandled one **(call)**, so a burst of edits is one check.
- **A check whose model input is unchanged makes no call.** The task builds the input (§7.3),
  hashes it together with the system prompt and the model's name, and when the hash matches
  the last check's, records the item as checked. The input holds every status, so a neighbour
  finishing changes the hash; an edit to a field the input does not hold does not. This is
  also why findings never flicker: the same input is never asked twice.
- **A new prompt or model does not by itself mark anything due** **(call)**. An upgrade that
  revises the prompt re-checks items as they next change, and an admin can mark every open
  item due from the settings card (§7.6) when the revision should apply at once.
- **Turning the feature on marks every open item due** (the backfill). Turning it off leaves
  the rows and findings in place and hides the findings (§7.5); turning it on again re-marks
  every open item.
- **An item that is done, cancelled or deleted is not a subject.** When an item reaches one
  of those states it stops reporting its findings (§7.4), and deleting an item also deletes
  every finding that names it. Reopening an item marks it due.

### 7.2 What it is compared with

The 5 nearest `work_item` rows in the `embeddings` table by cosine distance to the subject's
own stored vector, in the same project, any status, not deleted, not the subject. There is no
similarity floor **(call: the spike used none)**. This is a new repository query: semantic
search today takes a query vector and an access filter built from a caller, and has no
"nearest to this item" form. The check runs as the system, inside one project, so it needs no
caller.

An item with no embedding yet stays due and is tried again later without spending an attempt.
An item with no candidates and no comments is recorded as checked with no call.

### 7.3 The model call

- **Client.** A small Go package wraps the official Anthropic Go SDK behind an interface with
  one method, "check this item", so tests and the E2E stack use a fake. The response is
  structured output validated in Go. The plan confirms the SDK's binding for that from the
  SDK's documentation; the spike used the Python SDK.
- **Model.** `claude-haiku-5-5` by default, set in the model provider setting (§7.6).
- **Input.** A fixed system prompt, then the subject and each candidate rendered the same
  way: display ID, type, status, created and resolved dates, title, parent, relations, the
  description, and the comments oldest first. Internal comments are included. The caps are
  the spike's: 9,000 characters of description and 14,000 of comments for the subject, 6,000
  and 6,000 for a candidate. When comments pass the cap the newest are kept **(call: the
  spike kept the oldest; decisions are in the newest)**.
- **The system prompt** is the spike's second version, in the ADEVT-597 spike comment's
  terms: the five kinds defined in a sentence each; a parent and its sub-items, and items
  joined by a listed relation, are not duplicates or overlaps of each other; being about the
  same feature is not a problem; a statement is stale even when the other item is a deliberate
  follow-up, the test being whether someone reading the item today would be misled.
- **Output.** A list of findings: the other item's number, the kind, a statement from the
  subject, a statement from the other item, an explanation, and a confidence of high, medium
  or low.
- **Validation.** A finding is dropped when its other item is not a candidate (or, for
  `self_stale`, not the subject), when its kind is unknown, or when its confidence is low.
  Statements and the explanation are cut to 500 characters each. Two findings with the same
  other item and kind keep the more confident one.
- **The link rule is enforced in Go, not left to the prompt** **(call)**. A `duplicate` or
  `overlap` finding is dropped when one item is the other's parent, or the two are joined
  directly by a relation of any type. Siblings under one parent are not exempt: two sub-items
  can repeat each other. `conflict`, `stale` and `self_stale` are never dropped by this rule:
  ADEVT-527 blocks ADEVT-519, and their conflict is the finding the feature exists for. So
  linking two items is how a person says "these are meant to overlap", and since a relation
  or parent change marks both ends due (§7.1), the finding clears at the next check.
- **Failures.** A refusal, an invalid answer or a too-large input spends an attempt, with
  the memory graph's backoff (1 minute, 5 minutes, 30 minutes, 2 hours, then the item is left
  until it next changes). A rejected key, a rate limit or an unreachable provider ends the
  tick, spends no attempt, and is recorded so the settings card can show the feature as
  paused and why.

### 7.4 Findings

The kinds:

| Kind | Meaning | Direction |
|---|---|---|
| `duplicate` | Both ask for substantially the same work. | both ways |
| `overlap` | Part of one item's work is also asked for by the other. | both ways |
| `conflict` | Neither is done, and they want things that cannot both hold. | both ways |
| `stale` | The subject states or assumes something that the other item's decision or work made untrue. | subject only |
| `self_stale` | The subject's description contradicts a decision its own comments record. | subject only |

- **One finding is one row.** A subject-only finding is keyed by the subject, the other item
  and the kind. A both-ways finding is keyed by the pair and the kind, whichever side reported
  it, and holds one statement per item, so neither page has to flip a "here" and a "there".
  A row also holds the explanation, the confidence, which of its items' latest checks
  reported it, and whether it is open or dismissed, by whom and when.
- **A check owns what its subject reports.** Applying a result, in one transaction: each
  returned finding is inserted or updated, with its text and confidence taken from this
  check, and marked as reported by the subject; a finding the subject reported before and
  does not report now loses that mark. An open finding that no item reports is deleted. A
  dismissed finding stays, dismissed, whether or not anyone reports it, so the same pair and
  kind cannot come back.
- **An item that stops being open** loses its mark on every finding, by the same rule: a
  both-ways finding the other item still reports stays, and the rest are deleted.
- **An item shows the findings it is part of** while it is open: those it is the subject of,
  and both-ways findings that name it. A done or cancelled item shows none.
- **Restoring.** A dismissed finding can be restored, for a mis-click **(call)**.
- **History.** Dismissing and restoring record an event on the item (`finding_dismissed`,
  `finding_restored`, internal visibility, with the kind and the other item's display ID), as
  `relation_added` does. Findings appearing and clearing are not recorded.

### 7.5 Where findings show

**The API.** Under the item's routes, which customers cannot reach: list an item's findings
(open ones, and dismissed ones when asked), dismiss one, restore one. Dismiss and restore need
the role that creating a relation needs (owner, admin or member). Item responses gain a count
of the open findings the item shows (§7.4), and the items lists gain a filter for items whose
count is not zero; both are additions, and no existing parameter changes. With the feature off
the list is empty, the count is zero and the filter matches nothing. A finding's other item is always in the same
project, so a caller who can read the subject can read it.

**The item page.** A section between the sub-items and the tabs, shown only when the item has
findings:

```
Possible problems (2)
 ⚠ Conflict with ADEVT-527 · Weaver: Changes, Plan and Jobs views…   backlog
   Here:  "A flow gate can be answered and the branch pushed from Weaver"
   There: "Out of scope: answering flow gates from Weaver"
   ADEVT-519 requires answering a flow gate from Weaver; ADEVT-527 puts it out of scope.
   [Dismiss]
 ⚠ Stale since ADEVT-526 · Loom: serve session routes…               done
   Here:  "Open decision: landing on main needs either a new loom route…"
   There: "Landing-on-main decision (owner, 2026-12-10): loom lands locally"
   [Dismiss]
 1 dismissed · Show
```

The other item's title links to it. A medium-confidence finding is marked as less certain.
Finding text is rendered as plain text. Dismiss shows only to someone who can edit the item.
The exact look is the builder's, within the page's existing components.

**The items lists.** A "has problems" filter and a mark on rows that have open findings. The
filter goes everywhere `docs/claude/adding-a-work-item-filter.md` requires, saved searches
included, and also on the global Items page and in the MCP tool `find_items` **(call)**, so
an agent can ask which items have problems.

**`get_items`.** A `problems` section, in the default set, printed only when the item has
open findings: one entry per finding with the kind, the other item's display ID and title,
the explanation and the two statements. It joins the other sections, which the tool's size
budget keeps or drops together.

**The agent's starting prompt** (`api/internal/service/agent_prompt.tmpl`). A "Possible
problems" section, only when there are open findings: at most 5, most confident first, one
line each with the kind, the other item's display ID and title and the explanation. It says
that Weaver's automatic check produced them and may be wrong, that the agent should read the
other item before relying on one, and that when one is right and changes what should be
built, it should ask in its session before going on. The prompt cuts nothing but the
description, so the section is bounded where it is built, and its text goes through the same
neutralising as label text does.

### 7.6 The switch and the model provider setting

- **Model provider.** A system setting holding the provider (`anthropic`), the model, an
  optional base URL and the API key. The key is encrypted with the existing
  `crypto.Encryptor` and handled as the SMTP password is
  (`api/internal/handler/system_setting.go`): a read returns a mask in its place, and a write
  that sends the mask or nothing keeps the stored key. Admins only. The base URL exists so
  the E2E stack can point the client at a stub; an operator can also use it for a gateway.
- **Only the setting's own routes read and write it** **(call)**. The generic admin settings
  routes return any setting's stored value and accept any value, which today exposes the
  SMTP password's ciphertext and would let a plaintext key be stored. For this setting the
  generic list and read return the key masked, and the generic write refuses it.
- **The switch.** A feature setting, off by default, on System Settings → Features beside
  semantic search. It can be turned on only when semantic search is on and a key is saved,
  and it says what turning it on sends: the title, description and comments, internal ones
  included, of every open item and its nearest items in every project, to the model
  provider. Attachments are never sent. Like the semantic search setting, whether it is on is
  readable by any signed-in user, so the web can hide the section.
- **Losing a prerequisite turns the feature off** **(call)**. Turning semantic search off
  turns this switch off with it, since embeddings then stop being written and findings could
  no longer clear. The key cannot be removed while the switch is on. So the feature is on,
  off, or on and paused by the provider (§7.3); while paused, findings still show and items
  stay due.
- **The card** also shows the paused state and its reason, how many items are waiting, and a
  "Check all again" action that marks every open item due (§7.1).

### 7.7 Docs

`docs/ARCHITECTURE.md` gains a section on the check. `MANUAL_INSTALL.md` says how to set the
key and what the switch sends. `RELEASE_NOTES.md` gets an entry. The events and the periodic
task follow `docs/claude/INDEX.md`'s guides for adding them.

## 8. Testing

- Go: the queue and the apply rules against a fake model client, including the unchanged
  input, the mirror and dismissal rules, each failure class, and the backfill; handler tests
  for every route, since a request can reach each rule; the prompt's golden file.
- MCP: `get_items` with and without findings, and under the size budget.
- Web: Vitest for the helpers; E2E for the settings card, a finding appearing on an item,
  dismissing and restoring it, and the list filter, against a stub of the model API.
- **Acceptance on real data, by the owner, after the merge.** It is not a task in any plan:
  it sends real item text to the provider and needs the live key. Turn the feature on for the
  live ADEVT project and let it backfill. The spike's findings that still hold should appear, among them
  the ADEVT-519 and ADEVT-527 conflict, ADEVT-506 against ADEVT-588, and ADEVT-523 against
  ADEVT-564. The owner reads the first results and decides whether medium-confidence findings
  stay visible.

## 9. Left to the builder

- Table, column, event, task and route names, and the migrations.
- The periodic task's interval, time budget and lease length, within §7.1.
- The Go package layout for the model client, and the SDK calls for structured output.
- The web components, the strings in every locale, and the mark on list rows.
- How the work splits into plans. A sensible order: the model provider setting and client;
  the queue, the check and its storage; the API; the web; `get_items` and the agent prompt;
  E2E and docs.
