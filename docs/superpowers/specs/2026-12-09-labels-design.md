---
status: approved
date: 2026-12-09
item: ADEVT-6
---

# Labels as records, at four scopes (ADEVT-6)

## Intent

Labels today are free text on each work item. Nothing says what a label means, two spellings of one
label are two labels, and nothing but a text box shows them. This change makes a label a record with
a name, a colour and a description, defined once and shown the same way wherever it appears, as
GitHub does, and lets a label be defined at one of four levels:

- **Global**: available on every item.
- **Namespace**: available on every item in the namespace's projects.
- **Project**: available on that project's items.
- **Repository**: available on items linked to that repository.

The owner wants repository labels for one thing in particular: **naming the areas of a repository
that an item may change** (`api`, `web`, `migrations` on the Weaver repository). The areas belong to
the repository, so they follow it into every project it is assigned to, and an agent working on the
item is told them. In this epic that is guidance only. Holding an agent to those areas is ADEVT-483.

## Today

- `work_items.labels` is a `TEXT[]` with a GIN index
  (`api/internal/database/migrations/000004_create_work_items.up.sql`). The API checks only a count
  (50) and a length (100 bytes): no trimming, no case folding, no de-duplication.
- The web app edits labels as comma-separated text in two inputs (`WorkItemForm.tsx`,
  `DetailSidebar.tsx`). No list row, board card or item header shows them. The only pills are the
  milestone dashboard's "by label" breakdown.
- `GET …/items?label=a,b` means "has all of these", matched exactly. No filter control uses it; the
  global items page reads it from a hand-typed URL. Saved searches have no label field.
- A change writes one `labels_updated` event with the old and new lists joined by commas.
- Other readers of the array: the semantic-search indexer (`indexer.go`), transition-action prompts
  (`{{labels}}` in `transition_prompt.go`), work-item split (labels are copied to the children),
  the assistant's item tags, milestone stats (`by_label`), the dev seed, and the MCP tools
  `create_work_item`, `update_work_item`, `get_work_item` and `list_work_items`.
- The agent session prompt (`agent_prompt.tmpl`) does not mention labels.

## Goals

- A label has one name, colour and description wherever it appears; renaming or recolouring it
  changes every item that carries it.
- An item offers and shows only labels that reach it, including those of every repository linked
  to it.
- A name can't be taken twice where the two labels would reach the same item, except that two
  repositories may share a name (see The duplicate rule).
- Only the admins of a level manage its labels; any member who can edit an item applies them.
- People can pick labels from a searchable, keyboard-driven list, add or remove them on many items
  at once, see `labeled` and `unlabeled` in the activity log, and filter lists and boards by "all
  of", "any of" and "none of".
- Existing labels survive as project labels, still attached to their items.
- The assistant and agents can list labels and apply them by name.

## Non-goals

- Path patterns on repository labels, or any check of what an agent edits (ADEVT-483).
- Syncing labels with GitHub or any other host.
- Managing labels (create, edit, delete) through MCP. The assistant lists and applies.
- A label filter control on the global items page, the watchlist or queue pages. Their API accepts
  the new parameters; only the project list and board get the control.
- `label:` qualifiers in the search box (`search_qualifiers.go`).
- Labels in the customer portal. Customers neither see nor set them, as today.
- A wizard that resolves clashes. A clash is an error that says what to rename.

## Anti-goals

- A typo that mints a label. Labels are created only on purpose.
- An item that shows two chips a person can't tell apart.
- A label that outlives its reach: an item carrying a label from a repository it is no longer
  linked to, or from a namespace its project has left.
- A request that worked yesterday failing for a reason its error doesn't name.

## Constraints

- **The item API's `labels` field keeps working** for the web app, `mcp/`, the MCPB bundle and
  scripts: a list of names in requests and responses. The one behaviour change, agreed with the
  owner, is that an unknown name is rejected. `?label=` is deprecated the way `assignee` and
  `milestone` were: kept, logged, and a 400 when sent with its replacement.
- Every user-facing string exists in all nine locales (`web/src/i18n/`), and every keyed error has an
  `errors.<key>` string.
- Migrations are numbered by `make migrate-new`, never edited once on `main`, and run on API startup.
- Soft-deleted rows are filtered with `deleted_at IS NULL`, in the `ON` clause of a `LEFT JOIN`.
- A rule a request can break is tested with a handler test that sends that request; a rule visible in
  the UI gets an E2E test.
- A new top-level route segment is added to `reservedSlugs` (`api/internal/service/namespace.go`),
  and a `/:namespace/<segment>` route is checked against `/admin/*` shadowing.
- An MCP tool changes together with the API it calls.

## Approaches

Three ways to hold the duplicate rule were considered. The storage is the same in all of them: one
`labels` table and a `work_item_labels` join table.

1. **The rule in the label service** (chosen). A query in the same transaction as the write decides
   whether the name is taken, under a lock on the name. A plain unique index per owner is the
   database's backstop. This is how assistant skills already handle scopes (`assistant_skill.go`),
   and the error can name exactly which label is in the way. The cost: the rule holds only for
   writes that go through the service.
2. **The rule in a database trigger.** No code path can get around it. But the repository has no
   triggers, the rule would be split between SQL and Go, and a clear error means parsing a database
   exception.
3. **Copying each label down to every project it reaches**, so one unique index does the check.
   Dropped: a global label becomes a row per project, and project creation, repository assignment and
   renames all have to keep the copies in step.

The owner picked 1.

## What the owner decided

- Four scopes, as above. Namespace owners and admins manage a repository's labels, because they are
  the ones who manage the repository.
- A repository label is a plain tag in this epic. Agent sessions are told an item's labels and
  their descriptions.
- Two repositories **may** share a label name. Everything else that would reach the same item is
  blocked. This relaxes the epic's original text ("two repos in one project can't both define
  `bug`"), because area names such as `tests` and `docs` recur across repositories.
- A repository label is always shown and addressed with its repository: `weaver · api` on a chip,
  `weaver/api` in text.
- An unknown label name in an item request is rejected for everyone.
- The duplicate rule lives in the label service (approach 1).
- Chips are tinted pills: a light wash of the label's colour with darker text.
- The list and board filter is one Labels dropdown in which each label cycles off, include,
  exclude, with a switch for "all" or "any" of the included ones.
- A repository's labels are managed in the namespace's Labels tab, behind a switch for the namespace
  or one of its repositories.

Everything below that isn't in this list is the designer's call. The ones worth checking are
collected under Calls to check.

## Design

### Records and reach

A label has a name, a colour, an optional description, and exactly one owner: nothing (global), a
namespace, a project or a repository. The owner columns are real foreign keys that cascade on
delete, with a check that the one matching the scope is set and the others are null. Items attach
through `work_item_labels (work_item_id, label_id, created_by, created_at)`, which also cascades
both ways. Deleting a label is a hard delete.

Projects, repositories and items are soft-deleted, so the cascades fire only on a real delete. A
soft-deleted project keeps its labels, and every query that asks what reaches an item or what a name
clashes with filters on the owner's `deleted_at`. A deleted repository is handled explicitly (see
When reach changes).

A label **reaches an item** when it is global, or belongs to the namespace of the item's project, or
to the item's project, or to a repository that is both linked to the item and assigned to the
item's project. A label **reaches a project** the same way, counting every repository assigned to
the project. A project with no namespace is reached by global labels and its own.

A label may be attached to an item only if it reaches it, and an item carries at most 50.

### Names and colours

- A name is trimmed, 1 to 100 characters, and contains no comma (commas separate lists in query
  strings and MCP arguments). It keeps the case it was typed in.
- Names are compared without regard to case: `Bug` and `bug` are one name.
- A name may contain `/`. Nothing is parsed out of a name; qualified names are matched whole.
- A colour is `#rrggbb`, stored lowercase. The form offers preset swatches and a hex box. The
  presets are fixed here because the migration uses them and can't change once it ships:
  `#64748b`, `#dc2626`, `#ea580c`, `#d97706`, `#16a34a`, `#0d9488`, `#2563eb`, `#4f46e5`, `#9333ea`,
  `#db2777`. A test pins the form's list to the migration's.
- The **qualified name** of a repository label is `<repository name>/<label name>`. Other labels
  have no qualifier.

**Naming a label in a request.** Wherever a request names a label (an item's `labels`, the add and
remove endpoint, the MCP tools), an entry is either a label id or a name. A name is resolved among
the labels that reach the item, in this order: a non-repository label with that name; a repository
label with that qualified name; a repository label with that bare name. The first step that finds
anything decides. If it finds one label, that is the label. If it finds several (two linked
repositories with `tests`, or two repositories of the same name), the request fails with
`label_ambiguous`, listing the candidates and their ids. If no step finds anything it fails with
`label_not_found`, naming every unknown entry. An id for a label that doesn't reach the item fails
with `label_not_applicable`.

Repository names are not unique within a namespace (only URLs are), which is why the ambiguous case
exists and why ids are always accepted. Because the first step wins, a project label literally named
`weaver/api` is found before the repository label `weaver/api`; the id reaches the other.

### The duplicate rule

Creating or renaming a label checks the name against the labels it could share an item with:

| New label's scope | Its name must not be used by |
|---|---|
| Global | any label at any scope |
| Namespace | global; this namespace; any project in the namespace; any repository in the namespace |
| Project | global; the project's namespace; this project; any repository assigned to the project |
| Repository | global; the repository's namespace; this repository; any project it is assigned to |

Two repositories are never compared with each other. Labels whose owner is soft-deleted don't count.

A clash is a 409 with a keyed error (`label_name_taken`) whose parameters say which label is in the
way and where it lives, so the message can read "`blocked` is already a label in namespace
`personal`". When several labels clash, as a new global name can, the error names the first three
and the count.

The check and the write run in one transaction that first takes a lock on the lower-cased name, so
two admins can't each see a free name and both take it. Any other write that can create a clash
takes the same locks (next section). Unique indexes per owner on the lower-cased name back the rule
up within one owner.

### When reach changes

- **Assigning a repository to a project** fails with a 409 (`repo_label_clash`) when one of the
  repository's labels has the name of one of the project's own labels. The error lists the names.
  Nothing is assigned. Namespace and global labels can't clash here: the rule above already kept
  them apart.
- **Unassigning a repository from a project** removes that repository's labels from every item of
  the project, with an `unlabeled` event each. Item-to-repository links survive an unassign today
  ("shown as unassigned"); the labels don't, because reach needs both the link and the assignment.
- **Unlinking a repository from an item** removes that repository's labels from the item, with an
  `unlabeled` event each.
- **Assigning or linking again** does not bring removed labels back.
- **Deleting a repository** (a soft delete, with no restore) deletes its labels outright in the same
  step, and their attachments go with them. No events are written: the label is gone.
- **Moving a project to another namespace** (`NamespaceService.MigrateProject`) fails when one of
  the project's labels has the name of a label of the target namespace, listing the names. When it
  proceeds, labels of the old namespace that the project's items carry are kept: each becomes a
  project label with the same name, colour and description, and the items point to it. If the target
  namespace already has that name, the items point to the target's label instead. The move already
  clears repository assignments, so the unassign rule strips repository labels.
- **Deleting a label** detaches it from every item. No per-item events.

Each of these changes the labels in the same transaction as the change that causes it: the clash
check with the assignment, the label removal with the unassign or unlink, the label deletion with
the repository's soft delete. `MigrateProject` today sets the namespace and then clears assignments,
logging a failure and carrying on. For labels that isn't enough: the clash check runs before
anything is written, and the namespace change, the conversion of old-namespace labels, the clearing
of assignments and the removal of repository labels commit together or not at all. Detaching
cross-project sub-items stays as it is.

### Permissions

| Action | Who |
|---|---|
| Create, edit, delete a global label | instance admin |
| Create, edit, delete a namespace label | owner or admin of the namespace |
| Create, edit, delete a repository label | owner or admin of the repository's namespace |
| Create, edit, delete a project label | owner or admin of the project |
| List the labels that reach a project | any member of the project |
| Apply or remove a label on an item | whoever may edit the item's fields today |

Instance admins pass every check, as they do elsewhere. Applying a label, through an item update or
the add and remove endpoint, uses the same check as an item update, system API keys included.
Non-members get 404 and members without the role get 403, as elsewhere.

### API

- **Managing.** List and create per scope, edit and delete by id, following the route shape of
  assistant skills (`ScopeRoutes`), plus a repository scope under the namespace's repository routes.
  A list returns each label with how many live items use it.
- **Reading for a project.** One endpoint returns every label that reaches a project, each with its
  scope, its owner's name, its repository (if any) and whether the caller may manage it. The picker,
  the filter, the bulk control and the management view's read-only section all read this.
- **On an item.** Responses keep `labels` as a list of names, with repository labels qualified, and
  add `label_details`: id, name, colour, description, scope and repository for each. On create and
  update `labels` replaces the whole set, and each entry is an id or a name. Reading `labels` and
  writing the same list back gives the same labels whenever each name is unambiguous on that item,
  which is every case except two linked repositories of the same name sharing a label name; that
  write fails with `label_ambiguous` and the ids to use. Ids always round-trip, and the web app
  sends ids.
- **Add and remove.** A new per-item endpoint takes `add` and `remove` lists (ids or names) and
  changes only those, so no caller has to read, merge and rewrite the set.
- **Filtering.** `labels_all`, `labels_any` and `labels_none` are comma-separated lists of ids or
  names, and the three combine with AND. An id matches that label. A name matches an item that
  carries a label with that bare or qualified name, without regard to case, so `tests` matches
  `weaver/tests` and `loom/tests`; a name nothing carries matches nothing and is not an error.
  `label` stays as a deprecated alias of `labels_all`. Both lists accept the same parameters: the
  project list and the global list share `parseWorkItemListFilter`.
- **Saved searches** and the list's saved view state store the three lists, as ids. An id whose
  label has since been deleted is dropped when the search or view is loaded.
- **Milestone stats** keep `by_label` (names to counts, repository labels qualified) and gain the
  label details the dashboard needs to draw real chips.

### Events, notifications and search

- Each label added to or removed from an item writes one `labeled` or `unlabeled` event, internal
  visibility, with the label's id, name, colour, scope and repository in `metadata`. A request that
  replaces the set writes one event per difference. `labels_updated` is no longer written; old ones
  still render.
- The timeline draws the label as a chip, from the live label when it still exists (so a rename
  shows) and from the event's snapshot when it doesn't.
- Watchers get one notification per request that changes an item's labels, as they do today.
- An item is re-indexed for semantic search when its labels change, and the items carrying a label
  are re-indexed when it is renamed or deleted. The indexed text keeps its `Labels: a, b` line, with
  qualified names.

### Migration

One migration, in this order:

1. Create both tables.
2. For each project, soft-deleted projects included, take the distinct labels of its items,
   soft-deleted items included. Trim each,
   drop empty ones, and replace commas with spaces. Spellings that differ only in case merge; the
   most-used spelling wins, and the alphabetically first breaks a tie.
3. Create one project label per name, with no description and a colour chosen from the preset
   swatches by a hash of the lower-cased name, so the same name gets the same colour in every
   project.
4. Attach each item to the labels its array named.
5. Drop `work_items.labels` and its index.

It writes no events. The down migration restores the column, rebuilds each array from the join table
(bare names), and drops the tables. Going down is lossy once labels exist above project level:
colours, descriptions and scopes are gone, and two repositories' `tests` become one string.

### Web

**Chip.** One component draws every label: a tinted pill computed from the hex colour that reads in
light and dark themes, with the repository as a quieter prefix.

```
( bug )  ( needs-design )  ( weaver · api )
```

Chips appear in the item sidebar, a Labels column in the list, mobile cards, board cards, the global
items list, the activity timeline and the milestone dashboard. A row with many shows the first few
and a "+N".

**Picker.** Replaces the text inputs in the item sidebar and the create form.

```
Labels  [ bug ][ needs-design ][ weaver · api ]
┌───────────────────────────────────┐
│ Filter labels…                    │
│ PROJECT · ADEVT                   │
│ ✓ ● bug        Something isn't…   │
│ ✓ ● needs-design                  │
│   ● tech-debt                     │
│ NAMESPACE · PERSONAL              │
│   ● blocked                       │
│ GLOBAL                            │
│   ● security                      │
│ REPOSITORY · WEAVER               │
│ ✓ ● api        Go API under api/  │
│   ● web        React app under…   │
│ + Create label "perf"    ↑ ↓ ⏎ Esc│
└───────────────────────────────────┘
```

- Groups follow where a label is defined. A repository group appears only for a repository linked
  to the item (in the create form, one chosen in the form).
- Typing filters every group by name or description. Arrows move, Enter toggles, Esc closes. In the
  sidebar each toggle saves at once.
- The create row appears only when the typed name matches nothing and the user is an owner or admin
  of the project. It opens a small form inside the popover (name, colour, description), never a
  modal, creates a **project** label, and applies it.

**Managing.** One manager component, modelled on `AssistantSkillsManager`, in three places: a new
System settings page (global), a Labels tab in Namespace settings, and a Labels tab in Project
settings. The tabs are shown to those who can manage that level.

```
Labels in ADEVT                                  [ New label ]
( bug )           Something isn't working    41 items   Edit · Delete
( needs-design )  Waiting on a design call    7 items   Edit · Delete
ALSO AVAILABLE IN THIS PROJECT (MANAGED ELSEWHERE)
( blocked )       Namespace · personal       12 items
( weaver · api )  Repository · weaver        88 items
```

- The read-only section lists labels that reach this level from elsewhere, so a "name taken" error
  is never a mystery.
- The form shows a live chip, the swatches and hex box, and a clash error that names where the other
  label lives.
- Delete asks first and says how many items lose the label.
- The namespace tab has a switch at the top: "Namespace", or one of its repositories. The list
  below shows that owner's labels.

**Filter.** A Labels button in the filter bar the list and board share (`WorkItemFilters.tsx`,
desktop and mobile). Its dropdown lists the labels that reach the project, grouped as in the picker.
Each row cycles off, include (✓), exclude (⊘). A switch says whether the included labels must
**all** be present or **any**. Included labels go to `labels_all` or `labels_any`, excluded ones to
`labels_none`. The bar shows the active filter as chips: `bug AND weaver · api NOT wontfix`. A URL
that carries both an "all" and an "any" list, which the control can't produce, is shown as both
groups with a clear action; neither is dropped silently.

**Bulk.** The bulk toolbar on the project list and the queue list gains a Labels control. It lists
the labels that reach the project; a row is ticked when every selected item has the label, dashed
when some do. Ticking adds it to all, clearing removes it from all. A repository label is offered
only when its repository is linked to every selected item. It uses the per-item add and remove
endpoint through the existing bulk loop and its success and failure summary.

### MCP and agents

> **Superseded for the tools (2026-12-10).** The MCP server was rebuilt as the 21-tool set of
> [MCP tool set redesign](2026-12-09-mcp-tool-set-redesign-design.md) before this shipped, so the
> three tools and the old-tool parameters below were never released. Labels map onto that set
> instead: `update_items` `add_labels` / `remove_labels` call `POST …/items/{n}/labels` and `labels`
> replaces the set; `create_items` takes `labels`; `find_items`' `label` (carries all of them) is
> sent as `labels_all`; and `get_projects` with `include: ["labels"]` lists the labels that reach a
> project. The agent prompt points at `get_projects` for the full list. The prompt bullets below
> still hold.

- New tools: `list_labels` (for a project or an item: every label that reaches it, with scope,
  repository and description), `add_labels` and `remove_labels` (an item and a list of names or
  ids).
- `create_work_item` and `update_work_item` keep `labels`, still replacing the set, now resolved as
  above. `list_work_items` gains `labels_all`, `labels_any` and `labels_none`. Outputs show
  qualified names, and `get_work_item` shows each label's description.
- `list_labels` joins the in-app assistant's read-only tools (`assistant.ReadOnlyTools`). The two new
  write tools ask for approval like every other write, and get their approval-card summary and
  page-refresh entries.
- The agent session prompt gains a Labels section: each label with its description, repository
  labels marked with their repository, and a line saying repository labels name the areas of the
  repository the work is expected to touch. Names and descriptions are marked as data, not
  instructions, the way transition prompts mark item fields (`dataNote` in `transition_prompt.go`).
- Transition-action prompts keep `{{labels}}` as a comma-separated list of names, now qualified.

### Other readers of labels

- **Split** gives each new item the parent's non-repository labels, and the labels of the one
  repository that item is for.
- **Sub-item creation** is unchanged: a sub-item starts with no labels, as today.
- **Dev seed** creates project labels from its pool, then attaches them.
- **Milestone dashboard** draws its breakdown with real chips.

## Delivery

One branch, in this order. Tests stay green after each step; the app only has to be coherent for
users at the end.

1. Tables, migration, the label service (create, edit, delete, the duplicate rule, permissions),
   attaching by id or name with events, the `labels` field on the new storage, and the Go readers
   (indexer, prompts, split, sub-items, stats, dev seed).
2. The reach-changing operations: repository assign, unassign, unlink and delete, and project move.
3. The chip, the picker and chips on every surface, and the timeline.
4. The manager at the three levels, with repository labels in the namespace tab.
5. Filtering: the API parameters, the Labels dropdown, saved searches and view state.
6. Bulk add and remove.
7. MCP tools, the assistant's tool lists and the agent prompt.
8. E2E tests, `docs/ARCHITECTURE.md`, the filter guide in `docs/claude/`, package `CLAUDE.md` rules
   and `RELEASE_NOTES.md`.

## Calls to check

These are the designer's, not the owner's. Each is a place where another choice was reasonable.

1. An entry in a request is an id or a name everywhere; there is no separate `label_ids` field.
2. A name in a **filter** matches by name and never errors, so a bare `tests` matches every
   repository's `tests`. A name in an **item write** must resolve to exactly one label.
3. Label names can't contain commas, and the migration turns commas in old labels into spaces.
4. Deleting a label, and deleting a repository, write no per-item events. Unlinking and unassigning
   a repository do.
5. A project move keeps the old namespace's labels by turning them into project labels, and is
   blocked when the project's own labels clash with the target namespace's.
6. Inline creation in the picker always makes a project label, in a form inside the popover.
7. The Labels tabs are shown only to those who can manage that level.
8. The bulk control covers the project list and the queue list, and offers a repository label only
   when every selected item is linked to that repository.
9. Migrated labels get a colour from a hash of the name, and no description.
10. The label filter control is added only to the project list and board.
11. `labels` round-trips by name except in the same-named-repositories case, where only ids do. The
    alternative was forbidding `/` in names and making repository names unique.
12. Deleting a repository deletes its labels for good, since a deleted repository can't be restored.
13. A project move becomes all-or-nothing for the namespace change, assignments and labels.
14. The ten preset colours listed under Names and colours.

## Left to the builder

- Exact routes, error keys beyond those named here, and the JSON field names of the new endpoints.
- How the tint is computed from a hex colour.
- The locking mechanism for the duplicate rule, as long as two concurrent writes can't both pass.
- How re-indexing after a rename or delete is batched.
- How many chips a row shows before "+N", and whether the picker extends `MultiSelect` or is its own
  component.
- How the namespace tab's switch behaves with many repositories (a select in place of buttons).
- Whether the seeded assistant skill text (migration 000076) needs a new migration to mention
  `list_labels`. Its "never invent labels" instruction stays true.
- How an install with namespaces disabled shows the namespace level; follow assistant skills.

## Testing

- Handler tests send the request for every rule in this document: each row of the duplicate table,
  each permission row, each reach-changing operation, each resolution outcome
  (`label_not_found`, `label_ambiguous`, `label_not_applicable`), the three filter lists and the
  deprecated `label` alias with and without its replacement.
- The migration is tested on data with case variants, padded names, a comma, an empty string and a
  soft-deleted item, up and down.
- MCP tools are tested at their own entry point against an `httptest` API.
- E2E covers: creating a label at each level and seeing a clash error; picking labels with the
  keyboard and creating one inline; a repository's labels appearing when it is linked and leaving
  when it is unlinked; filtering the list and board with include, exclude and any; bulk add and
  remove; the timeline's `labeled` and `unlabeled` entries.
- Each package stays at 80% coverage or records why a path is skipped.

## Acceptance

The epic's criteria, with the one the owner changed:

- Labels have a consistent name, colour and description wherever they appear.
- Renaming or recolouring a label updates every item that uses it.
- Items only show labels from scopes that apply to them, including every linked repository.
- Creating or renaming a label to a name that exists in an overlapping scope is rejected with a
  clear error. Two repositories may share a name.
- No item shows two labels that look the same: a repository label always carries its repository.
- Non-admins can apply labels but can't create, edit or delete them.
- After migration, every existing label is a project-scoped label and stays attached to its items.
