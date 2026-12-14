# Assistant agents 3: the admin page. Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Admin › Assistant agents (`/admin/assistant-agents`): a list of the agents and a form page where a system admin creates an agent, edits it, resets a built-in's instructions and deletes a custom one (ADEVT-917).

**Architecture:** Web only, on the admin API ADEVT-915 shipped (`api/internal/handler/assistant_agent.go`). A client and its types, TanStack Query hooks, and a client-free module of pure helpers (key rule, key suggestion, draft checks, the PATCH diff) that Vitest covers; two pages under the `/admin` route, the list in the admin sidebar (and so the palette), and the form with its own state and `useDirtyGuard`.

**Tech Stack:** React, TanStack Query, i18next, lucide-react, Tailwind in `web/`; Playwright in `test/e2e/`.

**Spec:** `docs/superpowers/specs/2026-12-13-assistant-agents-groundwork-design.md`, section 6 (with section 1's field rules). The epic's plan is `docs/superpowers/plans/2026-12-13-assistant-agents-groundwork.md`, item 3.

## Global Constraints

- **Field rules (the server's, `api/internal/service/assistant_agent.go`):** key `^[a-z0-9][a-z0-9-]{0,63}$`, never `assistant`, `new` or `options`; name 1 to 40 characters (runes, after trimming) with no control character; description 1 to 200 likewise; instructions at most 65,536 bytes of UTF-8 (the options read's `instructions_max_bytes` wins over the constant); model and effort optional, `""` meaning the default. The server stays the authority: every refusal it sends shows through `getLocalizedError`.
- **A built-in agent** (`builtin: true`): key, tool set and unattended rule are shown read-only and never sent; it has no Danger Zone. Its PATCH may carry only name, description, icon, instructions, model and effort.
- **A new agent** starts with unattended rule `off` (spec section 1) and the first tool set none of whose tools asks.
- **Strings:** every UI string in `web/src/i18n/en.json` and all eight other locales, translated (the `i18n completeness` suite fails on a value equal to English unless it is in `SAME_VALUE_ALLOWED`). Flat keys; never make one key a prefix of another (`x.off` beside `x.off.description`): use `.label` and `.description` leaves.
- **Feedback:** errors with `getLocalizedError(err, t, 'fallback.key')`; success as an inline green `<Check>` cleared after about 2 s, never a toast; destructive actions confirmed with `<Modal>`; the Danger Zone last.
- **Shared files with ADEVT-916 (the dock, built in parallel):** `web/src/utils/agentIcons.ts`, `web/src/utils/agentIcons.test.ts` and the `ASSISTANT_AGENT_KEY` / `AssistantAgentRef` / `AssistantAgent` block of `web/src/api/assistantTypes.ts` are copied byte for byte from branch `aidanb/adevt-916-agents-dock-tabs` (`git show <branch>:<path>`), the block at the same place (just above the `AssistantTab` doc comment), so the two branches merge without a conflict there. Don't edit them.
- **Commits** start with `[ADEVT-917]` and carry no `Co-Authored-By` trailer (the commit hook isn't installed in loom worktrees, so nothing stops one). Stage by path.
- **Toolchain:** mise isn't installed on this machine; run Node and npm through `nix develop -c …`, and heavy work (Vitest, lint, typecheck, builds, E2E) through `loom job run`/`submit`, in the foreground.

## Review Focus

1. **An agent the server knows and this build doesn't fully** (an icon or unattended rule name added by a newer server): the list and form show the fallback icon and the raw rule name, never throw, and a save doesn't change the field. Task 1, `agentIcon` fallback (copied test) and `ruleLabelKeys` returning null; Task 3 renders the raw name.
2. **A built-in's instructions typed back to exactly the default text:** the server stores no edit (`instructions_default` comes back true) and Reset to default hides. Task 3 re-baselines from the PATCH response, never from the draft; the E2E reset test checks the button is gone after reset.
3. **A refused save keeps the draft:** a `assistant_agent_key_taken` or `assistant_agent_in_use` refusal shows its message and leaves every typed field as it was, still dirty. Task 3; E2E creates a second agent with a taken key.
4. **Leaving with unsaved edits** through the page's own Back link asks first (Keep editing stays, Discard leaves); after a successful save or delete the page navigates without asking. Task 3; E2E case.
5. **Multi-byte instructions at the limit:** the counter counts UTF-8 bytes, not characters, and blocks Save one byte over. Task 1's `draftProblems` test with 21,845 × `€` (65,535 bytes) plus `é` (2 bytes: over) and plus `a` (exactly 65,536: accepted).

---

### Task 1: Client, hooks and the pure helpers

**Files:**
- Create: `web/src/api/assistantAgentTypes.ts`, `web/src/api/assistantAgents.ts`, `web/src/hooks/useAssistantAgentAdmin.ts`, `web/src/utils/assistantAgents.ts`, `web/src/utils/assistantAgents.test.ts`
- Copy from ADEVT-916: `web/src/utils/agentIcons.ts`, `web/src/utils/agentIcons.test.ts`, the type block of `web/src/api/assistantTypes.ts` (Global Constraints)

**Interfaces:**
- Produces (`web/src/api/assistantAgentTypes.ts`, client-free):

```ts
/** An agent as the admin list shows it (handler assistantAgentSummary). */
export interface AssistantAgentSummary {
  key: string; name: string; description: string; icon: string; builtin: boolean
  tool_set: string; unattended_rule: string; model: string | null; effort: string | null
  instructions_default: boolean; created_at: string; updated_at: string
}
/** One agent (GET, PATCH, reset): the instructions that run, and a built-in's default. */
export interface AssistantAgentDetail extends AssistantAgentSummary {
  instructions: string
  default_instructions?: string
}
export interface AssistantToolOption { name: string; kind: string; asks: boolean }
export interface AssistantToolSetOption { name: string; tools: AssistantToolOption[] }
export interface AssistantAgentOptions {
  tool_sets: AssistantToolSetOption[]; unattended_rules: string[]; icons: string[]; instructions_max_bytes: number
}
export interface AssistantAgentCreate {
  key: string; name: string; description: string; icon: string; instructions: string
  tool_set: string; unattended_rule: string; model?: string; effort?: string
}
export type AssistantAgentPatch = Partial<Omit<AssistantAgentCreate, 'key'>>
```

- Produces (`web/src/api/assistantAgents.ts`): `assistantAgentsAdminApi` with `list()`, `get(key)`, `options()`, `create(body)`, `update(key, patch)`, `remove(key)`, `resetInstructions(key)`, on `/admin/assistant-agents[/{key}[/reset-instructions]]` and `/admin/assistant-agents/options`, the key through `encodeURIComponent`, unwrapping `data`.
- Produces (`web/src/hooks/useAssistantAgentAdmin.ts`): `ASSISTANT_AGENT_ADMIN_KEY = ['admin', 'assistant-agents'] as const`; `useAdminAssistantAgents()` (key `[...ADMIN, 'list']`), `useAdminAssistantAgent(key)` (`[...ADMIN, 'agent', key]`), `useAssistantAgentOptions()` (`[...ADMIN, 'options']`, `staleTime: Infinity`: code tables); none retries a 4xx (`isClientError`). Mutations: `useCreateAssistantAgent()`, `useUpdateAssistantAgent()` (vars `{ key, patch }`), `useResetAssistantAgentInstructions()` (vars `key`), `useDeleteAssistantAgent()` (vars `key`). Update and reset write their response into the agent's query (`setQueryData`); all four invalidate the list, `['assistant', 'agents']` (the dock's agents list, ADEVT-916's `ASSISTANT_AGENTS_KEY`) and `ASSISTANT_TABS_KEY` (`web/src/hooks/useAssistant.ts`: tabs show an agent's name and icon). Delete never invalidates the deleted agent's own query (the page leaves it; a refetch would 404 under it).
- Produces (`web/src/utils/assistantAgents.ts`, client-free):

```ts
export const AGENT_KEY_PATTERN = /^[a-z0-9][a-z0-9-]{0,63}$/
export const RESERVED_AGENT_KEYS: readonly string[] // 'assistant', 'new', 'options'
export const AGENT_NAME_MAX = 40
export const AGENT_DESCRIPTION_MAX = 200
export const AGENT_INSTRUCTIONS_MAX_BYTES = 65536
export const UNATTENDED_RULES: readonly string[] // 'off', 'read_only', 'standard'

export function agentKeyOk(key: string): boolean
export function suggestAgentKey(name: string): string
export function agentLineOk(s: string, max: number): boolean
export interface AgentDraft {
  key: string; name: string; description: string; icon: string; instructions: string
  tool_set: string; unattended_rule: string; model: string; effort: string // '' = default
}
export function draftFromAgent(a: AssistantAgentDetail): AgentDraft
export function defaultToolSet(o: AssistantAgentOptions): string
export function newAgentDraft(o: AssistantAgentOptions): AgentDraft
export interface DraftProblem { key: string; params?: Record<string, number> } // an i18n key
export type DraftField = 'key' | 'name' | 'description' | 'instructions'
export function draftProblems(d: AgentDraft, o: { creating: boolean; maxBytes: number }): Partial<Record<DraftField, DraftProblem>>
export function draftsEqual(a: AgentDraft, b: AgentDraft): boolean
export function agentCreateBody(d: AgentDraft): AssistantAgentCreate
export function agentPatch(base: AgentDraft, d: AgentDraft, builtin: boolean): AssistantAgentPatch
export function toolSetSplit(set: AssistantToolSetOption): { noAsk: string[]; asks: string[] }
export function ruleLabelKeys(rule: string): { label: string; description: string } | null
```

Behaviour the tests pin:
- `suggestAgentKey`: NFKD, drop combining marks, lowercase, each run of characters outside `[a-z0-9]` becomes one `-`, trim `-` at both ends, cut to 64, trim a trailing `-` again.
- `agentLineOk`: trims, then 1 to `max` code points (`[...s].length`, as Go's rune count) and no `\p{Cc}` character.
- `draftProblems` reuses the server's error translations: key → `errors.assistant_agent_key_invalid` (only when `creating`), name → `errors.assistant_agent_name_invalid` `{max: 40}`, description → `errors.assistant_agent_description_invalid` `{max: 200}`, instructions over `maxBytes` (`utf8Bytes` from `web/src/utils/assistantSkills.ts`) → `errors.assistant_agent_instructions_too_large` `{max}`.
- `draftFromAgent` maps `null` model and effort to `''`; `newAgentDraft`: empty key, name, description and instructions, `icon: o.icons[0] ?? ''`, `tool_set: defaultToolSet(o)`, `unattended_rule: 'off'`, model and effort `''`.
- `defaultToolSet`: the first set none of whose tools asks, else the first set, else `''`.
- `agentCreateBody` trims name, description and model, and leaves out model and effort when `''`.
- `agentPatch` holds only the fields whose value differs from `base` (name, description and model compared and sent trimmed; instructions as typed); never `key`; never `tool_set` or `unattended_rule` when `builtin`; a model or effort cleared to `''` is sent as `''` (the API clears it).
- `ruleLabelKeys('read_only')` is `{ label: 'assistantAgents.rule.read_only.label', description: 'assistantAgents.rule.read_only.description' }`; a name outside `UNATTENDED_RULES` is `null`.

- [ ] **Step 1: Copy the three shared pieces from ADEVT-916**

```bash
B=aidanb/adevt-916-agents-dock-tabs
git show $B:web/src/utils/agentIcons.ts > web/src/utils/agentIcons.ts
git show $B:web/src/utils/agentIcons.test.ts > web/src/utils/agentIcons.test.ts
```

Then paste the block between `AssistantTabAttention` and the `AssistantTab` doc comment from `git diff main...$B -- web/src/api/assistantTypes.ts` (its first hunk only; not the `agent` field of `AssistantTab`). `git diff main...$B -- web/src/utils/agentIcons.ts` against your file must be empty.

- [ ] **Step 2: Write the failing tests** in `web/src/utils/assistantAgents.test.ts`

```ts
describe('agentKeyOk', () => {
  it('takes what the server takes', () => {
    for (const k of ['a', '0', 'code-reviewer', 'a'.repeat(64), 'a-']) expect(agentKeyOk(k)).toBe(true)
  })
  it('refuses the rest and the reserved keys', () => {
    for (const k of ['', '-a', 'A', 'a_b', 'a b', 'a'.repeat(65), 'é', 'assistant', 'new', 'options'])
      expect(agentKeyOk(k)).toBe(false)
  })
})
describe('suggestAgentKey', () => {
  it.each([
    ['Code Reviewer', 'code-reviewer'],
    ['  Café — Ünïcode!  ', 'cafe-unicode'],
    ['日本語', ''],
    ['a'.repeat(70), 'a'.repeat(64)],
    ['x'.repeat(63) + ' y', 'x'.repeat(63)],
  ])('%s → %s', (name, key) => expect(suggestAgentKey(name)).toBe(key))
})
describe('draftProblems', () => {
  const ok = { ...newAgentDraft(OPTIONS), key: 'k', name: 'N', description: 'D' }
  it('passes a good draft', () => expect(draftProblems(ok, { creating: true, maxBytes: 65536 })).toEqual({}))
  it('checks the key only when creating', () => {
    expect(draftProblems({ ...ok, key: 'new' }, { creating: true, maxBytes: 65536 }).key?.key).toBe('errors.assistant_agent_key_invalid')
    expect(draftProblems({ ...ok, key: 'new' }, { creating: false, maxBytes: 65536 }).key).toBeUndefined()
  })
  it('counts the name in characters, trimmed, on one line', () => {
    expect(draftProblems({ ...ok, name: ' ' + 'é'.repeat(40) + ' ' }, { creating: true, maxBytes: 65536 }).name).toBeUndefined()
    expect(draftProblems({ ...ok, name: 'é'.repeat(41) }, { creating: true, maxBytes: 65536 }).name).toEqual({ key: 'errors.assistant_agent_name_invalid', params: { max: 40 } })
    expect(draftProblems({ ...ok, name: '   ' }, { creating: true, maxBytes: 65536 }).name).toBeDefined()
    expect(draftProblems({ ...ok, description: 'a\nb' }, { creating: true, maxBytes: 65536 }).description).toEqual({ key: 'errors.assistant_agent_description_invalid', params: { max: 200 } })
  })
  it('counts instructions in UTF-8 bytes', () => {
    const euro = '€'.repeat(21845) // 65,535 bytes
    expect(draftProblems({ ...ok, instructions: euro + 'a' }, { creating: true, maxBytes: 65536 }).instructions).toBeUndefined()
    expect(draftProblems({ ...ok, instructions: euro + 'é' }, { creating: true, maxBytes: 65536 }).instructions).toEqual({ key: 'errors.assistant_agent_instructions_too_large', params: { max: 65536 } })
  })
})
```

Plus: `newAgentDraft` (rule `off`, the `reader`-like set when the options list `assistant` first and a set with no asking tool second, icon `o.icons[0]`); `defaultToolSet` falling back to the first set when every set asks, and `''` with none; `draftFromAgent` mapping null model/effort to `''`; `agentCreateBody` trimming and leaving out empty model/effort; `agentPatch` returning `{}` for equal drafts, only `instructions` after an instructions edit, `{ model: '' }` when a model is cleared, `{ name: 'X' }` for `' X '` against `'Y'`, and no `tool_set`/`unattended_rule` for a built-in even when the draft's differ; `toolSetSplit` keeping the options' order; `ruleLabelKeys` for each of `UNATTENDED_RULES` and `null` for `'designer'`. `OPTIONS` is a fixture of the options read's shape with sets `assistant` (a read tool, a write tool that asks, `delete` that asks) and `reader` (read tools only).

- [ ] **Step 3: Run them and see them fail**

Run: `loom job run -d "ADEVT-917 vitest" --mem 3 -- nix develop -c sh -c 'cd web && npm ci && npx vitest run src/utils/assistantAgents.test.ts src/utils/agentIcons.test.ts'`
Expected: FAIL, `assistantAgents` has no such exports (the agentIcons suite passes).

- [ ] **Step 4: Implement the types, client, hooks and helpers** as the Interfaces block says. The helpers module imports types only (`@/api/assistantAgentTypes`) and `utf8Bytes`, never `@/api/client`.

- [ ] **Step 5: Run the tests, the lint and the typecheck**

Run: `loom job run -d "ADEVT-917 vitest+lint" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantAgents.test.ts src/utils/agentIcons.test.ts && npm run lint && npm run typecheck'`
Expected: PASS, no lint findings, no type errors.

- [ ] **Step 6: Commit**

```bash
git add web/src/api/assistantAgentTypes.ts web/src/api/assistantAgents.ts web/src/api/assistantTypes.ts web/src/hooks/useAssistantAgentAdmin.ts web/src/utils/assistantAgents.ts web/src/utils/assistantAgents.test.ts web/src/utils/agentIcons.ts web/src/utils/agentIcons.test.ts
git commit -m "[ADEVT-917] Web: the assistant agents admin client, its hooks and the form's pure checks"
```

---

### Task 2: The list page, its route and its sidebar entry

**Files:**
- Create: `web/src/pages/SystemAssistantAgentsPage.tsx`
- Modify: `web/src/App.tsx` (route `assistant-agents` under `/admin`), `web/src/utils/sidebarNav.ts` (`systemSettingsNavItems`), `web/src/utils/sidebarNav.test.ts`, `web/src/i18n/*.json`

**Interfaces:**
- Consumes: `useAdminAssistantAgents()`, `agentIcon(name)`, `ruleLabelKeys(rule)` (Task 1).
- Produces: the routes `/admin/assistant-agents` (this task), and the links `/admin/assistant-agents/new` and `/admin/assistant-agents/<key>` that Task 3's page answers.

- [ ] **Step 1: Write the failing test** in `web/src/utils/sidebarNav.test.ts`, beside the `/admin/assistant-skills` case:

```ts
it('lists Assistant agents right after Assistant skills', () => {
  const to = systemSettingsNavItems(t).map((i) => i.to)
  expect(to.indexOf('/admin/assistant-agents')).toBe(to.indexOf('/admin/assistant-skills') + 1)
})
```

- [ ] **Step 2: Run it and see it fail** (`npx vitest run src/utils/sidebarNav.test.ts src/utils/navigationCatalog.test.ts` in a `loom job run` as in Task 1). Expected: FAIL, index -1.

- [ ] **Step 3: Add the entry** `{ to: '/admin/assistant-agents', label: t('admin.sidebar.assistantAgents'), icon: UserCog, end: false }` right after Assistant skills. The admin sidebar and the palette's catalog render from this builder, and the whole `/admin` tree is already behind `AdminRoute` and `isSystemAdmin`, so the gate is the same in all three places with no further edit.

- [ ] **Step 4: Write the list page** and its route. Layout, top to bottom: a `sticky-page-header` title row (`admin.sidebar.assistantAgents`, the description `assistantAgents.description`, and a **New agent** `Link` styled with `buttonClass()` to `/admin/assistant-agents/new`); then one row per agent in the API's order (the Assistant first), each row a `Link` to `/admin/assistant-agents/<key>` (`encodeURIComponent`) holding: the icon (`agentIcon`), the name, a **Built in** `Badge` for a built-in, the description (truncated, one line), the tool set name in mono with the rule's label (`ruleLabelKeys`, else the raw name) as `assistant · Standard`, and the model and effort as `opus · medium`, a missing half reading `assistantAgents.list.default` and both missing reading it once. Loading shows `Spinner`; an error shows `getLocalizedError(err, t, 'assistantAgents.list.loadFailed')` (keep the page mounted on error, per `web/CLAUDE.md`). Give the list `aria-label={t('admin.sidebar.assistantAgents')}` so E2E finds it by role.

- [ ] **Step 5: Add the strings** to `en.json` and the eight other locales, translated: `admin.sidebar.assistantAgents` "Assistant agents"; `assistantAgents.description` "The profiles the assistant runs as: what each is for, the tools it has and what a move may let it do. Only system admins use them."; `assistantAgents.new` "New agent"; `assistantAgents.builtin` "Built in"; `assistantAgents.list.default` "default"; `assistantAgents.list.loadFailed` "Couldn't load the agents"; `assistantAgents.rule.off.label` "Can't run from a move"; `assistantAgents.rule.read_only.label` "Runs, changes nothing"; `assistantAgents.rule.standard.label` "Standard"; and the three `.description` leaves: off "No transition action can run this agent.", read_only "A move can run it. Its read tools run as always, and every call that would ask is refused.", standard "A move can run it. It may comment and create, edit, split and relate items, but never changes an item's status, assignee or due date, and never deletes."

- [ ] **Step 6: Run the web gate**

Run: `loom job run -d "ADEVT-917 test-web" --mem 4 -- nix develop -c make test-web`
Expected: PASS (lint, Vitest with the i18n and catalog suites, typecheck, build).

- [ ] **Step 7: Commit**

```bash
git add web/src/pages/SystemAssistantAgentsPage.tsx web/src/App.tsx web/src/utils/sidebarNav.ts web/src/utils/sidebarNav.test.ts web/src/i18n/*.json
git commit -m "[ADEVT-917] Web: Admin › Assistant agents lists the agents, in the admin sidebar and the palette"
```

---

### Task 3: The form page

**Files:**
- Create: `web/src/pages/SystemAssistantAgentPage.tsx` (the route: loads, then renders the editor), `web/src/components/assistantAgents/AssistantAgentEditor.tsx` (the draft, the guard, Save, Reset, Delete), `web/src/components/assistantAgents/AssistantAgentFields.tsx` (`AgentIconPicker`, `ToolSetPicker`, `UnattendedRulePicker`)
- Modify: `web/src/App.tsx` (routes `assistant-agents/new` and `assistant-agents/:agentKey`), `web/src/components/assistant/AssistantCard.tsx` (nothing but the three strings it reads change), `web/src/i18n/*.json`, `web/src/i18n/i18n.test.ts` (`SAME_VALUE_ALLOWED`, beside the `assistantSkills.form.*` entries), `docs/ARCHITECTURE.md`, `docs/claude/assistant-agents.md`, `docs/superpowers/plans/2026-12-13-assistant-agents-groundwork.md` (item 5's traps)

**Interfaces:**
- Consumes: every hook and helper of Task 1; `useAssistantStatus(true)` and `effectiveModelSettings`, `effortDefaultLabel`, `ASSISTANT_EFFORTS` (`web/src/utils/assistantModel.ts`) for the model and effort defaults; `useDirtyGuard`; `Modal`, `Input`, `Select`, `Button`, `Badge`, `Spinner`.
- Produces: nothing another task imports. E2E (Task 4) finds the fields by label: `Name`, `Key`, `Description`, `Instructions`, `Model`, `Effort`; the icon picker as a `radiogroup` named `Icon` with each radio named by its icon name; the tool set and rule pickers as `radiogroup`s named `Tool set` and `Unattended rule`, each radio named by the set's name or the rule's label; buttons `Create agent`, `Save`, `Reset to default`, `Delete agent`.

**The page** (`SystemAssistantAgentPage`): `agentKey` from the route, absent on `new`. It loads the options (both modes) and the agent (edit). While loading: `Spinner`. A load error, a 404 included: the message by `getLocalizedError` (a 404 reads `errors.assistant_agent_unknown`) and a link back to the list; the page stays mounted. Loaded: `<AssistantAgentEditor key={agentKey ?? 'new'} agent={…} options={…} />`, so the editor's state starts from what loaded.

**The editor:**
- State: `baseline: AgentDraft` (`draftFromAgent(agent)`, or `newAgentDraft(options)` when creating) and `draft`, `keyTouched` (creating: the key follows `suggestAgentKey(name)` until the admin types in it), `showErrors` (set by the first Save), `saveError`, `savedId`. `dirty = !draftsEqual(draft, baseline)`; `useDirtyGuard(dirty)`, its modal rendered once, the root's `onClickCapture` routing same-origin link clicks through `guard` exactly as `RepositoryMemoriesPage`'s `guardLinkClick` does.
- Order of the form: a back `Link` to the list (label `admin.sidebar.assistantAgents`); the title (the agent's name with a **Built in** badge, or `assistantAgents.form.newTitle`); Name; Key (an input when creating, with `assistantAgents.form.keyHint`; otherwise the key in mono, read-only, labelled `Key`); Description (hint `assistantAgents.form.descriptionHint`); Icon (`AgentIconPicker`: a `radiogroup` of the options' icons drawn by `agentIcon`, the current one marked; an icon not in the options stays selected and shown with the fallback icon); Instructions (a monospace `textarea`, about 16 rows, the counter `assistantAgents.form.instructionsCounter` `{used, max}` red when over, `aria-describedby` on it, the note `assistantAgents.form.instructionsNewChats` below; for a built-in, **Reset to default** next to the label); Tool set; Unattended rule; Model and Effort; the save row; the Danger Zone (custom agents only, last).
- **Tool set** (`ToolSetPicker`): custom agents pick from a `radiogroup` of the options' sets; each option shows its name, then `assistantAgents.form.toolsNoAsk` `{tools}` and `assistantAgents.form.toolsAsk` `{tools}` (or `assistantAgents.form.toolsAskNone`) from `toolSetSplit`, tools joined by `, `. A built-in shows its set read-only with the same two lines and `assistantAgents.form.builtinFixed`. When editing a custom agent whose draft set differs from the baseline: `assistantAgents.form.toolSetChanged` under the picker.
- **Unattended rule** (`UnattendedRulePicker`): a `radiogroup` of `options.unattended_rules`, each with its label and description (`ruleLabelKeys`; an unknown name shows itself and no description); a built-in shows its rule read-only, with `assistantAgents.form.builtinFixed`. Hint `assistantAgents.form.ruleHint`.
- **Model and Effort**, as on the Features card: an effort `Select` whose first option is `''` labelled by `effortDefaultLabel(effective.effort)` ("Default (medium)"), then `ASSISTANT_EFFORTS`; a model `Input` whose placeholder is the effective default model. `effective = effectiveModelSettings(status)` while the status has loaded, else the unknown label and no placeholder. Hint `assistantAgents.form.modelHint`.
- **Save** (`Create agent` when creating, else `common.save`), disabled while pending or (editing) while not dirty. It sets `showErrors`, and with any `draftProblems` (shown under their fields once `showErrors`) sends nothing. Creating: `await create.mutateAsync(agentCreateBody(draft))`, then `navigate('/admin/assistant-agents')` without the guard. Editing: `await update.mutateAsync({ key, patch: agentPatch(baseline, draft, agent.builtin) })`; on success `baseline` and `draft` both become `draftFromAgent(response)` and the `<Check>` shows for 2 s. A refusal sets `saveError = getLocalizedError(err, t, 'assistantAgents.form.saveFailed')` (`role="alert"`) and leaves the draft as it is.
- **Reset to default** (built-in only), shown while `!agent.instructions_default` (from the last response) or `draft.instructions !== agent.default_instructions`. With a stored edit it opens a `Modal` (`assistantAgents.reset.title`, `.body` `{name}`, Cancel and `assistantAgents.reset.confirm`); its confirm runs `await reset.mutateAsync(key)`, then sets `baseline.instructions` and `draft.instructions` to the response's (other draft fields keep their edits) and closes; a failure shows `assistantAgents.reset.failed` (localized) in the modal. With no stored edit it only sets `draft.instructions` to `agent.default_instructions`, no request.
- **Danger Zone** (custom agents only, last): the box of `NamespaceSettingsPage`, title `assistantAgents.danger.title`, the row `assistantAgents.delete.heading` with `assistantAgents.delete.warning` and a danger `Delete agent` button opening a `Modal` (`assistantAgents.delete.title` `{name}`, the warning, Cancel and a danger `common.delete`). Confirm runs `await remove.mutateAsync(key)` then `navigate('/admin/assistant-agents')` without the guard; a refusal stays in the modal as `getLocalizedError(err, t, 'assistantAgents.delete.failed')`, which for `assistant_agent_in_use` reads its count. Never open the reset and delete modals together.

**Strings** (en; translate all eight others): `assistantAgents.form.newTitle` "New agent"; `.name` "Name"; `.key` "Key"; `.keyHint` "Lowercase letters, digits and hyphens. It can't be changed later."; `.description` "Description"; `.descriptionHint` "One line, shown in this list and in the dock's + menu."; `.icon` "Icon"; `.instructions` "Instructions"; `.instructionsCounter` "{{used}} / {{max}} bytes"; `.instructionsNewChats` "New chats use these instructions. A chat already started keeps the ones it began with until New chat."; `.resetToDefault` "Reset to default"; `.toolSet` "Tool set"; `.toolsNoAsk` "Runs without asking: {{tools}}"; `.toolsAsk` "Asks first: {{tools}}"; `.toolsAskNone` "No tool asks: this set only reads."; `.toolSetChanged` "Saving stops this agent's running chats. A chat already started keeps instructions that describe the old tools until New chat."; `.rule` "Unattended rule"; `.ruleHint` "What the agent may do when a move runs it with no one watching."; `.builtinFixed` "Set by Weaver for a built-in agent."; `.model` "Model"; `.effort` "Effort"; `.modelHint` "Leave them on the default to use the default for agents, set on the Features page."; `.create` "Create agent"; `.saveFailed` "Couldn't save the agent"; `.loadFailed` "Couldn't load the agent"; `assistantAgents.reset.title` "Reset the instructions?"; `.body` "{{name}} goes back to the instructions Weaver ships with. The edited text is discarded, and this can't be undone."; `.confirm` "Reset"; `.failed` "Couldn't reset the instructions"; `assistantAgents.danger.title` "Danger Zone"; `assistantAgents.delete.heading` "Delete this agent"; `.warning` "Its chats close for every user, and their history can't be opened again. Its key becomes free for a new agent."; `.button` "Delete agent"; `.title` "Delete {{name}}?"; `.failed` "Couldn't delete the agent"; `errors.assistant_agent_in_use` "Transition actions naming this agent: {{count}}. Point them at another agent or remove them first." (count-neutral: the API's params are strings, so i18next never picks a plural form). The Features card, values only: `assistant.effortLabel` "Default effort for agents", `assistant.modelLabel` "Default model for agents", `assistant.modelSettingsHint` "Agents with no model or effort of their own start new chats with these. Leave the model empty for the runner's default; a chat that is already running keeps what it started with."

- [ ] **Step 1: Write the page, the editor and the fields** as above, and the two routes in `web/src/App.tsx` (`assistant-agents/new` before `assistant-agents/:agentKey`).
- [ ] **Step 2: Add the strings** in every locale, and to `SAME_VALUE_ALLOWED` only the keys whose translation really is the English word (with the reason beside it, as the `assistantSkills.form.*` entries have).
- [ ] **Step 3: Docs.** `docs/ARCHITECTURE.md`'s agent paragraph: the page (`SystemAssistantAgentsPage`, `SystemAssistantAgentPage`, `AssistantAgentEditor`) and that its field checks are a client copy. `docs/claude/assistant-agents.md`: in "Adding a built-in agent", a step to add its key to `RESERVED_AGENT_KEYS` (`web/src/utils/assistantAgents.ts`); a trap that the client's copies there (key pattern, reserved keys, the name, description and instructions limits) change with `api/internal/service/assistant_agent.go`, which nothing compiles across; and that a new unattended rule needs `assistantAgents.rule.<name>.label` and `.description` in every locale and in `UNATTENDED_RULES`, or the form shows its raw name. The epic plan, item 5's traps: item 3 shipped `errors.assistant_agent_in_use` reading `{{count}}`, so the key's params must be `{"count": "<n>"}`.
- [ ] **Step 4: Run the web gate and the docs lint**

Run: `loom job run -d "ADEVT-917 test-web" --mem 4 -- nix develop -c make test-web` and `loom job run -d "ADEVT-917 lint-docs" --mem 3 -- nix develop -c make lint-docs`
Expected: both PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/pages/SystemAssistantAgentPage.tsx web/src/components/assistantAgents web/src/App.tsx web/src/i18n/*.json web/src/i18n/i18n.test.ts docs/ARCHITECTURE.md docs/claude/assistant-agents.md docs/superpowers/plans/2026-12-13-assistant-agents-groundwork.md
git commit -m "[ADEVT-917] Web: the agent form: create, edit, reset a built-in's instructions, delete; the Features card names its defaults"
```

---

### Task 4: E2E

**Files:**
- Create: `test/e2e/tests/admin/assistant-agents.spec.ts`
- Modify: `test/e2e/lib/api.ts` (beside `deleteAssistantAgent`: `getAssistantAgent(request, token, key)` returning the detail or `null` on 404, `resetAssistantAgentInstructions(request, token, key)`), `test/e2e/playwright.config.ts`, `docs/ARCHITECTURE.md` (the E2E project chain)

**Interfaces:**
- Consumes: the labels and button names of Task 3, the list's `aria-label` of Task 2, `navRows` and `openPaletteAndType` (`test/e2e/lib/palette.ts`).

**The project.** Agents are global, and the spec edits the built-in Assistant's instructions, so it runs in its own project, `admin-assistant-agents`: `testMatch: /tests\/admin\/assistant-agents\.spec\.ts$/`, `fullyParallel: false`, `dependencies: ['admin-item-checks']`; add `assistant-agents\.spec\.ts` to `admin`'s `testIgnore` inside the anchored group (`tests\/admin\/(item-checks|assistant-agents)\.spec\.ts$`), and the project to `chromium-setup`'s dependencies. Say why in a comment beside it: a second agent changes every admin's dock once ADEVT-916 lands, and an edited Assistant changes what every assistant spec's turn carries. ADEVT-916's branch adds a project `admin-assistant-agents-dock` on the same lines; whichever lands second chains the two (one depends on the other), never side by side.

Tests (each makes its own agent with a key `explainer-<Date.now()>`, and `afterEach` deletes it through the API and resets the Assistant's instructions):

- [ ] **Step 1: `an admin creates an agent, edits it and deletes it from the page`.** From `/admin/assistant-agents`: **New agent**; type the name `Explainer <n>` and see the key fill as `explainer-<n>`; description; pick the `search` icon; type instructions; the tool set's selected radio is `reader` and the rule's is `Can't run from a move`; **Create agent**. The list shows the row with the name, `reader` and `Can't run from a move`. Open it; change the instructions, pick tool set `assistant` (the tool-set-changed note shows) and rule `Runs, changes nothing`; **Save**; the green check shows. `getAssistantAgent` returns the new instructions, `tool_set: 'assistant'`, `unattended_rule: 'read_only'`. Reload: the fields hold the saved values. **Delete agent** → the modal → **Delete**: back on the list, no row, and `getAssistantAgent` returns `null`.
- [ ] **Step 2: `a taken key is refused and the draft kept`.** With an agent made through the API, create another with the same key: the alert reads "Another agent already uses this key." and the name field still holds what was typed.
- [ ] **Step 3: `the Assistant's edited instructions reset to the default`.** Open `/admin/assistant-agents/assistant`: the key reads `assistant`, there is no `Tool set` or `Unattended rule` radio to pick, no **Delete agent**, and no **Reset to default**. Append ` Marker 917.` to the instructions and **Save**: **Reset to default** shows. Click it, confirm: the instructions equal `default_instructions` from `getAssistantAgent`, `instructions_default` is true, and the button is gone.
- [ ] **Step 4: `leaving with unsaved edits asks first`.** On a custom agent's page change the name and click the back link: the discard dialog shows; **Keep editing** stays on the page with the edit; the back link again and **Discard** reach the list, and the agent's name is unchanged.
- [ ] **Step 5: `the page is reachable from the palette, and a non-admin can't open it`.** From `/admin/general`, `openPaletteAndType(page, 'Assistant agents')`, click the nav row, see `/admin/assistant-agents`. Then, as the `testUser` fixture (a member) in a new context as `server-logs.spec.ts`'s `a non-admin cannot open it` does: `/admin/assistant-agents` ends on `/projects`, and `GET /api/v1/admin/assistant-agents` with their token answers 403.
- [ ] **Step 6: Run the spec in a Docker stack of its own** (`docs/claude/e2e-one-spec-docker.md`): build, `--project=setup`, then `--project=admin-assistant-agents --no-deps --workers=2 tests/admin/assistant-agents.spec.ts`, inside one `loom job run --mem 4`. Expected: 5 passed.
- [ ] **Step 7: Docs.** `docs/ARCHITECTURE.md`'s project chain gains `admin-assistant-agents` after `admin-item-checks`, with the reason.
- [ ] **Step 8: Commit**

```bash
git add test/e2e/tests/admin/assistant-agents.spec.ts test/e2e/lib/api.ts test/e2e/playwright.config.ts docs/ARCHITECTURE.md
git commit -m "[ADEVT-917] E2E: create, edit, reset and delete assistant agents from the admin page"
```

- [ ] **Step 9: The final gates.** `loom job submit -d "ADEVT-917 make test" --mem 4 -- nix develop -c make test` and `loom job submit -d "ADEVT-917 e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`. Expected: both green.
