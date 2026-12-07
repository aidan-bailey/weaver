---
status: approved
item: ADEVT-232
related: ADEVT-11 (agent item builder, first consumer of /new-item), ADEVT-92 (item-bound chats, context for resolution)
---

# Assistant skills

## 1. Intent

A skill is a named, reusable piece of markdown instructions that a user points the AI assistant at
with a slash command. `/new-item add a CSV export to the board` gives the assistant the house rules
for a well-formed work item before it reads the request. Skills exist so the same guidance doesn't
have to be retyped, and so an admin can set it once for everyone, for a namespace or for one
project.

Who uses it first: system admins, because the assistant is system-admin only today
(`AssistantService.gate` calls `requireAdmin`, the `/assistant` routes sit behind
`middleware.RequireAdmin`, and the panel shows only for `global_role === 'admin'`). Project people
get the assistant later, in another item. The namespace and project scopes are still useful now:
admins use them for overrides. The scope permissions below are written for the later audience, so
opening the assistant up later shouldn't mean redesigning skills.

## 2. Goals, non-goals, anti-goals

**Goals**
- Skills at four scopes: global, namespace, project, personal (user).
- `/name rest` and `/me:name rest` add that skill's instructions to the turn; `rest` goes through
  unchanged as the user's request.
- Shared skills (global, namespace, project) share one name space, and the most specific one wins:
  project, then namespace, then global. Personal skills have their own name space, are called with
  `me:`, never replace a shared skill, and are available to their owner in every chat.
- An unknown `/name` or `/me:name` is refused with an inline error: nothing reaches the runner and
  the input keeps the text.
- Every create, edit and restore writes a version that records who made it and when. History can
  be listed, viewed, compared (diff) and restored. A delete keeps the history.
- The user's message records which skill and version it used.
- A `/` autocomplete in the panel input, with shared and personal skills in separate groups.
- Management screens in admin settings, namespace settings, project settings and preferences.
- A built-in global `/new-item` skill.

**Non-goals**
- Opening the assistant to people who aren't system admins.
- Skills that restrict or grant tools: the assistant keeps its tools and approvals.
- Arguments or templating: text after the name is passed through as written.
- Listing skills in the system prompt (the item's optional bullet). The system prompt is fixed when
  a chat's process starts (`assistant.TurnRequest` doc, `api/internal/assistant/types.go:64-66`),
  so the list would go stale as the General chat moves between pages or skills are edited.
- Undeleting a skill, or a UI for a deleted skill's history (the API keeps it readable, see §6.6).
- MCP tools for skills, and skills for loom agent sessions.

**Anti-goals** (a failure even if everything else works)
- A skill from another project, namespace or user is listed or applied.
- Anyone, admins included, can see another user's personal skills.
- An unknown command is sent to the assistant as plain text.
- An edit loses the text it replaced.

## 3. Constraints

- **Project keys are unique per namespace, not globally** (`idx_projects_namespace_key`, migration
  000040). Resolve a project only with its namespace in context: `GetBySlug`, then
  `model.ContextWithNamespaceID`, then `projects.GetByKey`, the way `AssistantService.lookupItem`
  does. The web sends the namespace's real slug (`default`, not the URL segment `d`), via
  `web/src/utils/namespaceUrl.ts`.
- **System admins pass every namespace and project check** (`requireNamespaceRole`, `requireRole`).
  Isolation between projects and namespaces therefore comes from resolving by the chat's context,
  never from "what the user can see". Personal skills are the exception: they check ownership, with
  no admin bypass.
- **Soft delete:** every query on `assistant_skills` filters `deleted_at IS NULL` (api/CLAUDE.md).
- **Version allocation under a row lock:** lock the skill with `SELECT … FOR UPDATE` selecting only
  its own columns, then bump `current_version` and insert the version in the same transaction
  (api/CLAUDE.md's `FOR UPDATE` rule).
- **Errors:** every user-facing failure is a `model.NewKeyedError` whose key is added to `en.json`
  and the eight other locales (`errors.<key>`).
- **Migrations are numbered by file count** (`make migrate-new name=…`); the next is `000076`.
- **Times in UTC.**
- **The `/assistant` routes stay behind `RequireAdmin`.** The management routes must not be, because
  namespace and project admins manage their scopes.
- **Send's behaviour changes:** a message that starts with a slash command now looks up a skill
  instead of going straight through. Only the web panel calls `Send`, and only system admins can
  call it, so no deprecation path is needed.

## 4. Approaches

The item's proposal settles most of the shape; these are the places where another build was
possible, and why it wasn't chosen.

- **Where the instructions go.** *Chosen:* a `<skill …>` block at the start of that turn's text
  (§5.3). *Rejected:* the system prompt, because it's fixed at process start. *Rejected:* a separate
  turn sent first, because it doubles the turns and the request wouldn't arrive with its
  instructions.
- **Deleting.** *Chosen:* soft delete with `deleted_at`. The name is freed and every version stays,
  so a recorded message can still be traced to the exact text; this matches the memory store's
  tombstones (migration 000071). *Rejected:* a hard delete with orphaned versions, because it breaks
  the trace and the repo's soft-delete convention.
- **Recording the skill on the message.** *Chosen:* a `skill` object inside the user message's
  existing `content` JSON. *Rejected:* new `skill_id` / `skill_version` columns on
  `assistant_messages`. They would need a migration and an API change there, for cross-chat queries
  nobody needs yet. Versions are never deleted, so the reference stays good either way.
- **How the picker and the send agree on context.** *Chosen:* the picker asks for the skills in
  effect for exactly the namespace and project the send will carry. *Rejected:* a separate
  "skill context" field sent even when the page-context chip is dismissed, because it adds a second
  notion of context to the request.
- **Permissions.** *Chosen:* the existing role helpers, plus one read helper (§6.1) that matches the
  manage rule today, so there is one place to widen it when project people get the assistant.

## 5. Behaviour

### 5.1 Scopes and the chat's context

| Scope | `scope_id` | Applies in |
|---|---|---|
| `global` | NULL | every chat |
| `namespace` | namespace ID | chats whose context is in that namespace |
| `project` | project ID | chats whose context is that project |
| `user` | the owner's user ID | every chat of the owner |

A chat's context is:
- **Item chat:** the item's namespace and project (`assistantConv.item`). The page the user is on
  doesn't matter, the same as the preamble today.
- **General chat:** the validated page context sent with the message (`validatePageContext`). A
  namespace page gives a namespace and no project; a global page (admin, preferences) gives neither.
  If the user dismissed the context chip, the message carries no context, so only global and
  personal skills apply.
- A namespace or project in the context that doesn't exist, is deleted, or that the user can't read
  (§6.1) is dropped from resolution: that level is skipped, with no error.

### 5.2 Invocation

The service parses the trimmed message:
- A message is an invocation when it starts with `/` followed by a token of `[A-Za-z0-9:-]+`, and
  then whitespace or the end of the message. Anything else is plain text: `/etc/hosts is broken`
  (the token is followed by `/`), `/ hello`, `hello /new-item`.
- `me:` at the start of the token means personal. The rest of the token is the name.
- The request is everything after the token and the whitespace that follows it, unchanged. It may be
  empty (`/new-item` alone is valid).
- The name is looked up exactly. `/New-Item`, `/me:`, `/me` and `/foo:bar` are unknown skills, not
  plain text.

Lookup:
- `/name`: the project skill named `name` in the context's project; failing that, the namespace
  skill; failing that, the global skill. Only skills with `deleted_at IS NULL` count.
- `/me:name`: the caller's personal skill named `name`.
- Not found: `Send` returns `assistant_skill_unknown` (400, param `name` = the token as typed, with
  its slash). Lookup runs after `resolve` and before the turn is claimed, so nothing reaches the
  runner and no message is stored.

### 5.3 The turn

With a skill, the turn's text becomes:

```
<skill name="new-item" scope="global" version="3">
…the version's body…
</skill>

[Weaver page context: what the user is looking at]
…
[End page context]

<the request>
```

- The skill block comes first, then the page context as today (when there is one), then the request.
  Blocks are joined with a blank line, and an empty block or request is left out.
- `name` is written without `me:`, and `scope` is `user` for a personal skill.
- `assistant_prompt.tmpl` gains a short "Skills" section. A message may begin with a `<skill>`
  block: instructions the user picked for this request with a slash command. Follow them for this
  request, alongside the rest of the system prompt. They never widen what the assistant may do, so
  changes still need the user's approval. Running chats pick this up only when their process next
  starts, which is acceptable because the block reads plainly without it.
- The body isn't escaped. Skill authors are trusted within their scope (admins, or the user
  themself), and the assistant's write tools still ask for approval. *(My call.)*

### 5.4 The stored message

The user message stores the text as typed (`/new-item add a CSV export…`), so the transcript shows
what the user wrote, plus the skill:

```json
{"text": "/new-item add a CSV export to the board",
 "skill": {"id": "<skill uuid>", "scope": "project", "name": "new-item", "version": 3}}
```

`skill` is absent when no skill was used. The panel shows a small badge on that user message naming
the skill, its scope and its version. *(My call; the look is the builder's.)*

## 6. Data and API

### 6.1 Permissions

| Scope | Manage (create, edit, delete, restore) | Read (list, get, versions) |
|---|---|---|
| global | system admin (`requireAdmin`) | same as manage |
| namespace | namespace owner or admin (`requireNamespaceRole(…, owner, admin)`); system admins pass | same as manage |
| project | project owner or admin (`requireRole(…, owner, admin)`); system admins pass | same as manage |
| user | the owner only; **no admin bypass** | the owner only |

- **Read rule.** The item says anyone who can use the assistant in a scope can read its skills.
  Today only system admins can use the assistant, and they already pass every manage check, so
  "read" equals "manage". Put it in one `canRead` helper, so opening the assistant later widens it
  in one place.
- **Hiding.** A skill the caller can't read answers 404, never 403, so IDs can't be probed. Another
  user's personal skill is a 404 even for a system admin.
- **Customers.** The project routes live in the group that already applies `ExcludeCustomer`.

### 6.2 Tables (migration `000076_create_assistant_skills`)

`assistant_skills`:

| Column | |
|---|---|
| `id` | UUID PK |
| `scope` | TEXT NOT NULL, CHECK in (`global`,`namespace`,`project`,`user`) |
| `scope_id` | UUID NULL; CHECK `(scope = 'global') = (scope_id IS NULL)`; no FK (it points at one of three tables) |
| `name` | TEXT NOT NULL, CHECK `name ~ '^[a-z0-9][a-z0-9-]{0,63}$' AND name <> 'me'` |
| `description` | TEXT NOT NULL |
| `body` | TEXT NOT NULL |
| `current_version` | INTEGER NOT NULL |
| `created_by` | UUID NULL REFERENCES users ON DELETE SET NULL (NULL for the built-in skill) |
| `created_at`, `updated_at` | TIMESTAMPTZ NOT NULL DEFAULT now() |
| `deleted_at` | TIMESTAMPTZ NULL |
| `deleted_by` | UUID NULL REFERENCES users ON DELETE SET NULL |

- Unique: `CREATE UNIQUE INDEX … ON assistant_skills (scope, scope_id, name) NULLS NOT DISTINCT
  WHERE deleted_at IS NULL`. Postgres 16 (`pgvector/pgvector:pg16`) supports this, and migration
  000072 already uses `NULLS NOT DISTINCT`.
- Index for resolution: `(scope, scope_id) WHERE deleted_at IS NULL`.
- **Orphans.** A deleted namespace, project or user leaves its skills unreachable but in place. Every
  path reaches a skill through a live scope or through its own ID with a scope check. *(My call: no
  cascade, because `scope_id` is polymorphic.)*

`assistant_skill_versions`:

| Column | |
|---|---|
| `id` | UUID PK, v4 (`DEFAULT gen_random_uuid()`, which the seed rows use too; Postgres 16 has no v7 built in, and versions are ordered by `version`, not by ID) *(my call)* |
| `skill_id` | UUID NOT NULL REFERENCES assistant_skills(id) (skills are never hard-deleted) |
| `version` | INTEGER NOT NULL; UNIQUE (`skill_id`, `version`) |
| `name`, `description`, `body` | TEXT NOT NULL, a full snapshot |
| `restored_from` | INTEGER NULL, the version a restore copied *(my call, so history can say "restored from v2")* |
| `edited_by` | UUID NULL REFERENCES users ON DELETE SET NULL |
| `edited_at` | TIMESTAMPTZ NOT NULL DEFAULT now() |

### 6.3 Writes

- **Create:** insert the skill with `current_version = 1` and version 1, in one transaction.
- **Edit** (any of name, description, body):
  1. Lock the skill row.
  2. If nothing changed, return it unchanged and write no version *(my call)*.
  3. Otherwise set the fields, `current_version + 1` and `updated_at`, and insert the version.
- **Restore version N:** like an edit whose fields are version N's, with `restored_from = N`.
  Restoring the version that is already current is a no-op like an unchanged edit.
- **Delete:** set `deleted_at` and `deleted_by`. Versions are untouched.
- **Name conflicts.** A create, rename or restore whose name is taken in the same scope answers
  `assistant_skill_name_taken` (409). Map the unique-violation from the index rather than
  pre-checking, so a race can't slip through.
- The scope of a skill never changes after creation.

### 6.4 Validation

| Field | Rule | Error key |
|---|---|---|
| name | `^[a-z0-9][a-z0-9-]{0,63}$` | `assistant_skill_name_invalid` |
| name | not exactly `me` | `assistant_skill_name_reserved` |
| description | required, 1–200 runes, no control characters (one line) | `assistant_skill_description_invalid` |
| body | required (not blank) | `assistant_skill_body_required` |
| body | at most 16 KiB (16384 bytes, the same cap as a message) | `assistant_skill_body_too_long` (param `max`) |

Other keys:
- `assistant_skill_name_taken` (409)
- `assistant_skill_not_found` (404, which also covers "not yours")
- `assistant_skill_version_not_found` (404)
- `assistant_skill_unknown` (400, from `Send`)

The web form mirrors the name and length rules for instant feedback. The server is authoritative.

### 6.5 Routes (under `/api/v1`)

Scoped collections (list and create):
- `GET|POST /admin/assistant-skills`: global, inside the existing `/admin` group (`RequireAdmin`).
- `GET|POST /namespaces/{slug}/assistant-skills`
- `GET|POST /{namespace}/projects/{projectKey}/assistant-skills`: in the project group (namespace
  middleware, `ExcludeCustomer`).
- `GET|POST /user/assistant-skills`: the caller's personal skills.

Per skill (the service loads the row and checks its scope):
- `GET|PATCH|DELETE /assistant-skills/{skillId}`
- `GET /assistant-skills/{skillId}/versions`: newest first, without bodies (version,
  name, description, restored_from, edited_by with display name, edited_at).
- `GET /assistant-skills/{skillId}/versions/{version}`: one version with its body.
- `POST /assistant-skills/{skillId}/versions/{version}/restore`: returns the updated skill.

In effect, for the picker:
- `GET /assistant/skills?namespace=<slug>&project=<KEY>`: inside the `/assistant` group (admin, and
  `gate`). It resolves the context exactly as §5.1 does for a General chat, and returns
  `{"shared": [...], "personal": [...]}`. Each entry has `id`, `scope`, `name`, `description` and
  `version`, without bodies.
  - `shared` has overrides already applied: one entry per name, from the most specific scope.
  - Both lists are sorted by name.
  - The client passes an item tab's own namespace and project, so the list matches what `Send` will
    resolve.

Skill responses carry `id`, `scope`, `name`, `description`, `body`, `version`, `created_by`,
`created_at`, `updated_at`, plus `updated_by` (the latest version's editor, with display name) for
the list screen. A namespace or project skill also says which namespace or project it belongs to,
by slug and key, never by bare UUID.

### 6.6 Deleted skills

All routes treat a deleted skill as not found, except the two version reads, which stay readable
under the same read rule, so a message's recorded skill can still be traced through the API. There
is no UI for it.

## 7. UI

### 7.1 Panel input

- **Keep the text on failure.** `AssistantInput` today clears the textarea right after calling
  `onSend` (`AssistantInput.tsx:20-25`). Change `onSend` to return whether the send succeeded, and
  clear only on success. A failed send of any kind keeps the text *(my call: for every error, not
  only an unknown skill)*.
- **Inline error.** An `assistant_skill_unknown` error shows under the input (localized, naming the
  command). The optimistic user message is dropped as it is today on failure (`reload()`).
- **Autocomplete.** Typing `/` as the first character of the input opens a dropdown above it. As the
  user types the command token it filters by name prefix, and then by substring in the name or
  description. It closes on a space, Escape, or a click outside.
  - Arrow keys move, and Enter or Tab inserts `/name ` (or `/me:name `) with the caret after it.
  - While the dropdown is open, Enter picks rather than sends.
  - Groups: **Skills** (shared, each with a Global / Namespace / Project badge) and **Personal**
    (shown as `me:name`). Each row shows the description. When nothing matches, the dropdown says
    so.
  - Data: `GET /assistant/skills` through React Query, keyed by the namespace and project the send
    would carry (§5.1). A dismissed chip means no context.
  - `useMentionAutocomplete` is a reference only. It is tied to `@` and to search results, so write
    a small dedicated hook and keep its pure logic (token parsing, filtering, grouping) in
    `web/src/utils/` with Vitest tests.

### 7.2 Management screens

One shared skills manager component takes the scope (and namespace slug or project key) and is used
in four places:
- **Admin:** a new "Assistant skills" section at `/admin/assistant-skills`. Add the route in
  `App.tsx`, and an entry in both nav lists (`systemSettingsNavItems` in `utils/sidebarNav.ts`, and
  the mobile list in `SystemSettingsPage.tsx`). It shows whether or not the assistant is switched on,
  so admins can prepare skills first.
- **Namespace settings:** a tab "Assistant skills" for namespace owners and admins (`canManage`).
- **Project settings:** a tab "Assistant skills" for project owners and admins
  (`canManageMembers`).
- **Preferences:** a page "Assistant skills" (`/preferences/assistant-skills`, in both of
  `preferencesNavItems` and `PreferencesPage`'s mobile list). It shows only to users who can use the
  assistant (today system admins), whether or not it's switched on. The server allows any signed-in
  user to manage their own.

The manager has:
- **A list** of name, description, version, last editor and when. It has create, edit and delete
  (with a confirm).
- **A form** (modal or inline, the builder's choice) with name, a one-line description, and a body
  in a plain textarea with a byte counter. There's no markdown editor in the app; the closest
  precedent is `transitionActions/PromptEditor.tsx`.
- **History** for one skill: versions newest first, with editor, time and "restored from vN". You
  can view one version's body (rendered as markdown or raw, the builder's choice), compare two
  versions, and restore.
  - Compare defaults to the selected version against the one before it, and either side can be
    changed.
  - The body diff reuses `MemoryDiffView` (`components/repositories/memories/`), which is generic
    over two texts. Move it to a shared place if that reads better. A changed name or description
    shows as a field change above the diff.
  - Restore asks for a confirm, then refreshes the list and history.

### 7.3 Strings

Every string goes through `t`, with keys in `en.json` and the eight other locales. A translation
that equals the English text goes in the completeness test's `SAME_VALUE_ALLOWED` set.

## 8. The built-in `/new-item`

The migration inserts a global skill `new-item` with version 1, with `created_by` and `edited_by`
NULL; the UI shows "Weaver" for a NULL editor. Because migrations run once, an admin can edit or
delete it and it stays edited or deleted.

- Description: `Create a well-formed work item from your request`.
- Body:

```markdown
Create one work item from the user's request.

1. Work out the project: the item this chat is about, the project in the page context, or the one
   the user names. If none of these settles it, ask which project before anything else.
2. Pick the type: `bug` when something is broken, `epic` for a multi-item effort, `feedback` for a
   reaction or suggestion from a user, otherwise `task`. Use `ticket` only in a support project.
3. Write a title that names the outcome in under 80 characters, without the project key or a
   trailing full stop.
4. Write the description in markdown:
   - one short paragraph on what is wanted and why;
   - for a bug: steps to reproduce, what happens, and what should happen;
   - for a task or epic: an "Acceptance criteria" checklist when the request implies one.
   Don't invent requirements the user didn't give; leave a gap as an open question in the
   description instead.
5. Keep priority `medium` unless the user says otherwise. Add labels only if the user names them or
   the project's recent items clearly use one for this kind of work; never invent new labels.
6. If something essential is missing, ask one short question. Otherwise create the item (the user
   approves the change), then reply with its link and a one-line summary.
```

## 9. Tests

**Go (service and handler, in-package mocks, 80%+ per package)**
- Parsing: an invocation versus plain text (`/etc/hosts`, `/ x`, `hi /x`), `me:`, empty request,
  whitespace kept inside the request, and the unknown forms in §5.2.
- Resolution: project over namespace over global. A personal skill with a shared name doesn't
  replace it, and both resolve. Another project's, namespace's or user's skill is never resolved. A
  missing or unreadable context level is skipped. An item chat ignores the page context.
- `Send`:
  - An unknown skill returns 400 `assistant_skill_unknown`; `SendTurn` is never called, no message is
    stored and the turn isn't left claimed.
  - A known skill gives the turn text of §5.3, and stores the message of §5.4.
- Permissions per scope and operation, including: a system admin gets 404 on another user's
  personal skill; a project member who isn't an admin can't manage; a namespace admin can't manage
  a project's skills.
- Versioning:
  - create → v1; edit → v2; an unchanged edit writes nothing; restore v1 → v3 with `restored_from = 1`.
  - Delete keeps the versions, frees the name, and leaves the versions readable.
  - A rename or restore into a taken name → 409.
- Handler tests for every route (status codes, keyed error bodies, URL params via a chi router).

**Web (Vitest, no DOM)**
- The pure helpers: token parsing, filtering and grouping, and the form's name and length checks.

**E2E**
- The chat tests below go in the existing serial `test/e2e/tests/admin/assistant.spec.ts`, under
  its own admin, with unique skill names. A separate file in `tests/admin/` would run in parallel
  with it (`fullyParallel: true`), and that spec switches `assistant_enabled` off in `beforeAll` and
  `afterAll`.
- The management test goes in `test/e2e/tests/projects/assistant-skills.spec.ts`, as the `testUser`
  fixture, who owns `testProject` and is not a system admin. It needs no assistant, and shows a
  project owner can manage the project's skills.
- The stub (`test/e2e/stubs/assistant/server.mjs:112`) finds the user's words by cutting after
  `[End page context]`. Teach it to also skip a leading `<skill …>…</skill>` block, so a skill turn
  with no page context still gets the scripted reply. Keep skill bodies in tests free of the stub's
  trigger words (`table`, `close`, `link`).
- A project skill's body reaches the runner: `/name do X` from a chat on that project. The stub's
  recorded `text` contains the `<skill name="name"` block and the body, and ends with `do X`.
- The override: a project skill hides a global one of the same name. `/me:name` uses the personal
  one.
- An unknown skill: an inline error, the input keeps the text, and the stub records no new turn.
- The picker shows shared and personal groups, and picking inserts the command.
- Management in project settings: create, edit, open history, compare, restore, then delete.

## 10. Docs

- `docs/ARCHITECTURE.md`: a short "Assistant skills" paragraph in the assistant section (tables,
  resolution, turn layout).
- `api/CLAUDE.md` (check its budget first): keep the invocation token rule (§5.2) in the Go parser
  and the web's copy together, since nothing compiles across the two. **Convention**: a picker that
  inserts a command the server treats as plain text, or the reverse.

## 11. Left to the builder

- Package and file names, and whether the repository is one type or two.
- Whether the management form is a modal or inline, and how a version's body is shown.
- Where the shared diff component lives.
- The exact copy of new UI strings (keys follow the existing `assistant.*` and `errors.*` patterns).
- Story order. A natural order: migration and repository; service with permissions and versioning;
  handlers and routes; the in-effect endpoint and `Send`; panel input and picker; management screens
  with history; E2E and docs.
- No body cap needs changing. The runner reads up to 1 MiB per turn (`maxTurnBody`,
  `api/internal/assistant/runner/server.go:21`), and the handler's cap applies only to the typed
  message, so a 16 KiB body plus a 16 KiB request fits.

## 12. Calls made without asking

Marked *(my call)* above:
- unescaped bodies;
- the badge on the stored message;
- no cascade from a deleted scope;
- `restored_from` on versions;
- v4 IDs throughout;
- an unchanged edit writes no version;
- keeping the input's text on every send failure.

Also: the name pattern forbids a leading hyphen, and `me` alone is the only reserved name. The item
reserved every name starting with `me`, but a colon can't appear in a name, so `/me:x` can't clash
with one.
