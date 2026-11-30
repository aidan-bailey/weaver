# Loom agent sessions — frontend (plan 2 of 3) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A member can start a loom agent from a work item, follow its state from a header badge, and read the conversation, answer its questions and reply in an Agent tab; namespace admins map repositories to loom workspaces; system admins see the integration's health.

**Architecture:** A client module (`web/src/api/agentSessions.ts`) calls plan 1's endpoints; loom's own types are copied into `web/src/api/loomTypes.ts`. Pure, client-free helpers in `web/src/utils/` (unit-tested) hold the status mapping, turn paging and answer bodies. Hooks in `web/src/hooks/useAgentSession.ts` poll (5 s while the tab is open on a live session, 30 s otherwise). Components in `web/src/components/agent/` are ported from loom's web app and rewired to Weaver's UI kit, i18n and data.

**Tech Stack:** React 19, TypeScript, TanStack Query 5, Tailwind 4, react-i18next, axios, Vitest (no DOM).

**Spec:** [`docs/superpowers/specs/2026-11-30-loom-integration-design.md`](../specs/2026-11-30-loom-integration-design.md) section 8. Builds on plan 1 (`2026-11-30-loom-integration-backend.md`, all committed). The ported components come from loom's `internal/web/ui/src` at commit `e68262ec` (`/tb/Source/Personal/loom`).

---

## Ground rules for every task

- **Heavy commands go through loom's job queue**, with Node from `nix develop`:
  - unit tests: `loom job run -d "web tests" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentSession.test.ts'`
  - typecheck: `loom job run -d "web typecheck" -- nix develop -c sh -c 'cd web && npm run typecheck'`
  - lint: `loom job run -d "web lint" -- nix develop -c sh -c 'cd web && npm run lint'`
  - If `web/node_modules` is missing, run `loom job run -d "npm ci" -- nix develop -c sh -c 'cd web && npm ci'` first.
- **Stage and commit by path**; never `git add -A`, `git add .` or `git commit -a`. No `Co-Authored-By` trailer.
- Rules from `web/CLAUDE.md` that apply:
  - every UI string lives in `web/src/i18n/en.json` **and every other locale file**, read with `const { t } = useTranslation()`; the `i18n completeness` suite fails on a missing, extra, empty or untranslated key (Task 2 adds all of this plan's keys up front);
  - API errors render through `getLocalizedError(err, t, 'fallback.key')` from `web/src/utils/apiError.ts`;
  - a destructive confirmation is a `<Modal>` with cancel/confirm buttons, never `window.confirm()`;
  - unit tests cover only pure modules (`*.test.ts` beside the source); a module a test imports must not import `@/api/client`, even indirectly — the `web/src/utils/*` modules here import only **types** from `@/api/*` (`import type`), which TypeScript erases;
  - run `npm run lint` before committing a frontend change.
- **Colours.** Loom's theme names have no Weaver equivalent; map them exactly so:

| Loom class | Weaver classes |
|---|---|
| `border-border` | `border-gray-200 dark:border-gray-700` |
| `text-muted-foreground` | `text-gray-500 dark:text-gray-400` |
| `text-faint` | `text-gray-400 dark:text-gray-500` |
| `bg-card` | `bg-gray-50 dark:bg-gray-800` |
| `bg-background` (code blocks) | `bg-gray-100 dark:bg-gray-900` |
| `text-turn` | `text-indigo-600 dark:text-indigo-400` |
| `text-error` | `text-red-600 dark:text-red-400` |
| `border-attention/30 bg-attention/10 text-attention` | `border-yellow-300 bg-yellow-50 text-yellow-800 dark:border-yellow-700 dark:bg-yellow-900/20 dark:text-yellow-300` |

## File map

| File | Responsibility |
|---|---|
| `api/internal/handler/system_setting.go` (+ test), `api/cmd/server/main.go` | `loom_web_url` in public settings (Task 1) |
| `web/src/i18n/*.json`, `web/src/i18n/i18n.test.ts` | Every string of this plan (Task 2) |
| `web/src/api/loomTypes.ts` | Loom's types, copied |
| `web/src/api/agentSessions.ts` | Client for plan 1's agent-session, workspace and admin endpoints |
| `web/src/api/repositories.ts` | `loom_workspace` on `SourceRepo` and `UpdateRepoInput` |
| `web/src/utils/agentSession.ts` (+ test) | Badge mapping, poll intervals, repository choices, reply gate, loom link |
| `web/src/utils/loomTurns.ts` (+ test) | Turn paging (`mergeTurns`, `turnsQuery`), turn labels, clock |
| `web/src/utils/loomAsks.ts` (+ test) | Answer drafts and bodies, UTF-8 limit |
| `web/src/hooks/useAgentSession.ts` | Queries, mutations, `useAgentTurns`, `useLoomSettings` |
| `web/src/components/agent/LoomMarkdown.tsx` | Ported `conversation/Markdown.tsx` |
| `web/src/components/agent/TurnList.tsx` | Ported `conversation/TurnList.tsx` |
| `web/src/components/agent/AskTextModal.tsx` | The optional-text confirmation (deny, chat) |
| `web/src/components/agent/Asks.tsx` | Ported `conversation/Asks.tsx` + `commands/asks.ts` actions |
| `web/src/components/agent/NeedsYou.tsx`, `ReplyBox.tsx` | Ported |
| `web/src/components/agent/AgentConversation.tsx` | Ported `panels/turns/Conversation.tsx` |
| `web/src/components/agent/AgentStatusBadge.tsx`, `StartAgentModal.tsx`, `AgentButton.tsx`, `AgentTab.tsx` | Weaver's own pieces |
| `web/src/pages/WorkItemDetailPage.tsx` | The header button and the Agent tab |
| `web/src/components/repositories/RepositoryFormModal.tsx`, `RepositoryCatalog.tsx` | The Loom workspace select |
| `web/src/components/loom/LoomCard.tsx`, `web/src/pages/SystemIntegrationsPage.tsx` | The admin card |

---

### Task 1: `loom_web_url` in public settings (backend)

Plan 1 exposed `loom_enabled` but not `LOOM_WEB_URL`, which the spec's **Open in loom** link needs.

**Files:**
- Modify: `api/internal/handler/system_setting.go`
- Modify: `api/internal/handler/system_setting_test.go` (`TestSystemSettingGetPublicHandler_LoomEnabled`)
- Modify: `api/cmd/server/main.go` (after `systemSettings.SetLoomEnabled(...)`)

- [ ] **Step 1: Extend the test**

In `api/internal/handler/system_setting_test.go`, replace `TestSystemSettingGetPublicHandler_LoomEnabled` with:

```go
func TestSystemSettingGetPublicHandler_LoomEnabled(t *testing.T) {
	for _, on := range []bool{false, true} {
		h, _ := systemSettingTestSetup(t)
		h.SetLoomEnabled(on)
		if on {
			h.SetLoomWebURL("http://loom.localhost:7420")
		}

		w := httptest.NewRecorder()
		h.GetPublic(w, httptest.NewRequest(http.MethodGet, "/api/v1/settings/public", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		var resp map[string]interface{}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		data := resp["data"].(map[string]interface{})
		if data["loom_enabled"] != on {
			t.Fatalf("SetLoomEnabled(%v): loom_enabled = %v", on, data["loom_enabled"])
		}
		wantURL := ""
		if on {
			wantURL = "http://loom.localhost:7420"
		}
		if data["loom_web_url"] != wantURL {
			t.Fatalf("loom_web_url = %v, want %q", data["loom_web_url"], wantURL)
		}
	}
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `loom job run -d "public settings test" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run TestSystemSettingGetPublicHandler_LoomEnabled -v'`
Expected: FAIL to compile — `h.SetLoomWebURL undefined`.

- [ ] **Step 3: Implement**

In `api/internal/handler/system_setting.go`: add the field `loomWebURL    string` after `loomEnabled   bool`; below `SetLoomEnabled` add:

```go
// SetLoomWebURL makes GetPublic report loom's web app origin (LOOM_WEB_URL), "" when unset.
func (h *SystemSettingHandler) SetLoomWebURL(url string) { h.loomWebURL = url }
```

and in `GetPublic`, after the `settings["loom_enabled"] = …` line:

```go
	webURL, _ := json.Marshal(h.loomWebURL)
	settings["loom_web_url"] = json.RawMessage(webURL)
```

In `api/cmd/server/main.go`, after `systemSettings.SetLoomEnabled(agentSessionService.Enabled())`, add:

```go
	if loomCfg != nil {
		systemSettings.SetLoomWebURL(loomCfg.WebURL)
	}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `loom job run -d "handler tests" -- nix develop -c sh -c 'cd api && go build ./... && go test ./internal/handler/ -run "SystemSetting" -race'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/handler/system_setting.go api/internal/handler/system_setting_test.go api/cmd/server/main.go
git commit -m "Expose loom's web URL in public settings" -- api/internal/handler/system_setting.go api/internal/handler/system_setting_test.go api/cmd/server/main.go
```

---

### Task 2: Every string of this plan

All later tasks only read these keys, so each commit keeps the `i18n completeness` suite green.

**Files:**
- Modify: `web/src/i18n/en.json` and `ar.json`, `de.json`, `es.json`, `fr.json`, `ja.json`, `ko.json`, `pt.json`, `zh.json`
- Modify: `web/src/i18n/i18n.test.ts` (`SAME_VALUE_ALLOWED`)

The files are flat (`"tabs.comments": "Comments"`). Insert the English keys after `"tabs.time"` (the `tabs.agent` key) and after the last existing `"repositories.*"` key (the `repositories.loomWorkspace*` keys); put the `agent.*` and `loom.*` blocks after the last `"repositories.*"` key too.

- [ ] **Step 1: Add the English keys**

```json
  "tabs.agent": "Agent",
```

```json
  "repositories.loomWorkspace": "Loom workspace",
  "repositories.loomWorkspaceNone": "None",
  "repositories.loomWorkspaceHint": "Agent sessions for this repository run in this loom workspace.",
  "repositories.loomWorkspaceUnavailable": "Couldn't load loom's workspaces.",
  "agent.start": "Start agent",
  "agent.startTitle": "Start an agent on {{displayId}}",
  "agent.repository": "Repository",
  "agent.repositoryNoWorkspace": "{{name}} (no loom workspace)",
  "agent.noRepositories": "Link a repository that has a loom workspace to this item first.",
  "agent.instructions": "Extra instructions (optional)",
  "agent.instructionsHint": "Added to the agent's prompt under their own heading.",
  "agent.starting": "Starting…",
  "agent.startFailed": "Couldn't start the agent.",
  "agent.status.starting": "Starting",
  "agent.status.working": "Working",
  "agent.status.needs_you": "Needs you",
  "agent.status.your_turn": "Your turn",
  "agent.status.done": "Done",
  "agent.status.paused": "Paused",
  "agent.status.ended": "Ended",
  "agent.status.sync_error": "Can't reach loom",
  "agent.statusTooltip": "Open the agent session",
  "agent.empty": "No agent has worked on this item yet.",
  "agent.ended": "This agent session has ended.",
  "agent.startAgain": "Start a new agent",
  "agent.waitingForLoom": "Waiting for loom to start the session…",
  "agent.branch": "Branch {{branch}}",
  "agent.openInLoom": "Open in loom",
  "agent.loomError": "Showing the last known state. {{reason}}",
  "agent.loadFailed": "Couldn't load the agent session.",
  "agent.turns.earlier": "↑ Earlier turns",
  "agent.turns.loading": "Loading…",
  "agent.turns.empty": "No turns yet.",
  "agent.turns.skipped": "Some records could not be read.",
  "agent.turns.loadFailed": "Couldn't read the conversation.",
  "agent.turns.refreshFailed": "Couldn't refresh the conversation.",
  "agent.turns.retry": "Retry",
  "agent.turns.startEarlier": "Its start is earlier.",
  "agent.turns.you": "You",
  "agent.turns.plugin": "Plugin",
  "agent.turns.peer": "From another session",
  "agent.turns.peerNamed": "From {{name}}",
  "agent.turns.task": "Background task",
  "agent.turns.claude": "Claude",
  "agent.turns.working": "Claude · working",
  "agent.turns.moreLines": "▸ More lines: {{n}}",
  "agent.turns.thinking": "▸ Thinking: {{first}}",
  "agent.turns.steps": "Steps: {{n}}",
  "agent.turns.failed": "Failed: {{n}}",
  "agent.turns.earlierSteps": "Earlier steps not shown: {{n}}",
  "agent.turns.running": "Running",
  "agent.turns.noResult": "No result",
  "agent.turns.compacted": "Compacted",
  "agent.turns.continues": "… continues in Claude",
  "agent.ask.askedBy": "Asked by {{agent}}",
  "agent.ask.sending": "Sending…",
  "agent.ask.cut": "(cut)",
  "agent.ask.allow": "Allow",
  "agent.ask.deny": "Deny…",
  "agent.ask.unknown": "This kind of question is answered in loom.",
  "agent.ask.other": "Other…",
  "agent.ask.otherLabel": "Other answer to {{question}}",
  "agent.ask.note": "Note (optional)",
  "agent.ask.noteLabel": "Note on {{question}}",
  "agent.ask.tooLong": "Too long: an answer is at most 64 KiB.",
  "agent.ask.answer": "Answer",
  "agent.ask.chat": "Chat about this",
  "agent.ask.chatBody": "Claude puts the questions aside and asks what you want to clarify.",
  "agent.ask.chatField": "What to clarify (optional)",
  "agent.ask.send": "Send",
  "agent.ask.denyTitle": "Deny this?",
  "agent.ask.denyBody": "Claude stops this turn, as \"No\" does in the terminal.",
  "agent.ask.denyField": "What Claude should do instead (optional)",
  "agent.ask.saveRuleTitle": "Save this rule?",
  "agent.ask.saveRuleBody": "{{label}}. Claude writes it to a settings file, so it lasts past this session.",
  "agent.ask.saveRuleAction": "Allow and save",
  "agent.ask.failed": "Couldn't send the answer.",
  "agent.needsYou.title": "Needs you",
  "agent.needsYou.asks": "Asks: {{gist}}",
  "agent.needsYou.openInClaude": "Open in Claude",
  "agent.reply.label": "Reply",
  "agent.reply.placeholder": "Reply, or /command…",
  "agent.reply.send": "Send",
  "agent.reply.tooLong": "Too long: a reply is at most 64 KiB.",
  "agent.reply.paused": "Resume the session in loom to reply.",
  "agent.reply.failed": "Couldn't send the reply.",
  "loom.title": "Loom",
  "loom.description": "Start loom agent sessions from work items. Set up with the LOOM_* environment variables on the API and the worker.",
  "loom.notConfigured": "Not configured: LOOM_URL is not set.",
  "loom.reachable": "Reachable",
  "loom.unreachable": "Unreachable",
  "loom.agentUser": "Agent user",
  "loom.agentUserActive": "Active",
  "loom.agentUserMissing": "Not found",
  "loom.agentUserInactive": "Inactive",
  "loom.loadFailed": "Couldn't load the loom status."
```

- [ ] **Step 2: Translate into every other locale**

Add every key above to `ar`, `de`, `es`, `fr`, `ja`, `ko`, `pt` and `zh`, at the same positions, translated in the tone of the neighbouring keys (`"errors.github_app_not_configured"` shows each file's register). Keep `{{displayId}}`, `{{name}}`, `{{branch}}`, `{{reason}}`, `{{n}}`, `{{first}}`, `{{agent}}`, `{{question}}`, `{{label}}`, `{{gist}}` exactly; keep `LOOM_*`, `LOOM_URL`, `/command`, `loom`, `Claude` and the `↑`, `▸`, `·`, `…` characters untranslated inside the sentences.

- [ ] **Step 3: Allow the two brand names**

In `web/src/i18n/i18n.test.ts`, add to `SAME_VALUE_ALLOWED` under the "Brand / proper nouns" comment:

```ts
  'loom.title',
  'agent.turns.claude',
```

- [ ] **Step 4: Run the i18n suite**

Run: `loom job run -d "i18n suite" -- nix develop -c sh -c 'cd web && npx vitest run src/i18n/i18n.test.ts'`
Expected: PASS (48+ tests). A failure names the locale and key to fix.

- [ ] **Step 5: Commit**

```bash
git add web/src/i18n/
git commit -m "Add the agent session strings in every locale" -- web/src/i18n/
```

---

### Task 3: Types and API client

**Files:**
- Create: `web/src/api/loomTypes.ts`
- Create: `web/src/api/agentSessions.ts`
- Modify: `web/src/api/repositories.ts` (`SourceRepo`, `UpdateRepoInput`)

No unit test: these modules call the HTTP client (see the ground rules). The typecheck verifies them; plan 3's E2E run exercises them.

- [ ] **Step 1: Copy loom's types**

`web/src/api/loomTypes.ts`:

```ts
// Ported from loom internal/web/ui/src/api/gen.ts @ e68262ec: the subset the agent
// session components read. Loom's /api/v1 only ever gains fields (internal/web/api.fields),
// so these stay valid against a newer loom.

export type AskKind = 'question' | 'permission'
export type ItemKind = 'text' | 'thinking' | 'steps' | 'compacted' | 'note'
export type SessionGroup = 'needs_you' | 'your_turn' | 'working' | 'paused'
export type SessionStatus = 'Running' | 'Ready' | 'Loading' | 'Paused' | 'Prompting' | 'Deleting' | 'Recoverable'
export type StepState = 'pending' | 'done' | 'failed' | 'interrupted'
export type StopVerdict = 'needs_you' | 'done' | 'waiting' | 'stopped'
export type TurnFrom = 'you' | 'plugin' | 'peer' | 'task' | 'brief'

export interface AskOption {
  label: string
  description: string
  preview?: string
}

export interface AskQuestion {
  question: string
  header: string
  multi: boolean
  options: AskOption[] | null
}

export interface Block {
  label: string
  text: string
  mono?: boolean
  cut?: boolean
}

export interface Suggestion {
  label: string
  persists?: boolean
}

export interface Ask {
  id: string
  kind: AskKind
  agent: string
  opened: string
  answering: boolean
  questions?: AskQuestion[]
  tool?: string
  summary?: string
  input?: Block[]
  suggestions?: Suggestion[]
}

export interface Wait {
  reason: string
  detail: string
}

/** Loom's Session object, as GET /sessions/{id} sends it (the fields Weaver reads). */
export interface Session {
  id: number
  title: string
  branch: string
  group: SessionGroup
  status: SessionStatus
  since: string
  wait: Wait
  last_message: string
  remote_url: string
  asks: Ask[] | null
  verdict?: StopVerdict
  gist?: string
}

export interface MdNode {
  t: string
  v?: string
  level?: number
  start?: number
  lang?: string
  href?: string
  align?: string[]
  line?: number
  c?: (MdNode | null)[]
}

export interface Step {
  tool: string
  summary: string
  at: string
  state: StepState
  agent?: string
  finished: boolean
}

export interface Item {
  kind: ItemKind
  at: string
  blocks?: (MdNode | null)[]
  truncated?: boolean
  text?: string
  error?: boolean
  total?: number
  failed?: number
  steps?: Step[]
}

export interface Turn {
  id: number
  at: string
  from: TurnFrom
  name: string
  text: string
  cut: boolean
  command: boolean
  partial: boolean
  items: Item[] | null
}

export interface Turns {
  conversation: string
  turns: Turn[] | null
  earlier: number | null
  reset: boolean
  skipped: number
}

/** GET /sessions/{id}/turns query: `before` or `after` (byte offsets), at most one. */
export interface TurnsParams {
  before?: string
  after?: string
  conversation?: string
}

export interface QuestionAnswerBody {
  labels?: string[]
  other?: string
  note?: string
}

export interface AnswerBody {
  answers?: Record<string, QuestionAnswerBody>
  chat?: boolean
  chat_text?: string
  allow?: boolean
  suggestion?: number
  message?: string
}
```

- [ ] **Step 2: Write the client**

`web/src/api/agentSessions.ts`:

```ts
import { isAxiosError } from 'axios'
import { api, nsPrefix } from './client'
import type { AnswerBody, Session, Turns, TurnsParams } from './loomTypes'

interface DataResponse<T> {
  data: T
}

/** A work item's loom agent session, as Weaver stores it. */
export interface AgentSession {
  id: string
  work_item_id: string
  source_repository_id: string | null
  loom_workspace: string
  loom_session_id: number | null
  title: string
  started_by: string | null
  /** 'starting', else loom's SessionStatus as last seen. */
  status: string
  session_group: 'needs_you' | 'your_turn' | 'working' | 'paused' | null
  verdict: 'needs_you' | 'done' | 'waiting' | 'stopped' | null
  wait_reason: string | null
  synced_at: string | null
  /** An error key (translate as `errors.<key>`) when loom could not be read. */
  sync_error: string | null
  ended_at: string | null
  created_at: string
  updated_at: string
}

/** GET …/agent-session: Weaver's row and, for an active session, loom's Session. */
export interface AgentSessionView {
  session: AgentSession
  loom: Session | null
  /** An error key when loom could not be read; the row then holds the last known state. */
  loom_error?: string
}

export interface LoomWorkspace {
  name: string
  label: string
}

export interface LoomStatus {
  configured: boolean
  reachable: boolean
  agent_user: { email: string; found: boolean; active: boolean }
  /** An error key when loom could not be reached. */
  error?: string
}

export interface StartAgentInput {
  source_repository_id?: string
  instructions?: string
}

const sessionPath = (projectKey: string, itemNumber: number) =>
  `${nsPrefix()}/projects/${projectKey}/items/${itemNumber}/agent-session`

/** The item's agent session, or null when it never had one. */
export async function getAgentSession(projectKey: string, itemNumber: number): Promise<AgentSessionView | null> {
  try {
    const res = await api.get<DataResponse<AgentSessionView>>(sessionPath(projectKey, itemNumber))
    return res.data.data
  } catch (err) {
    if (isAxiosError(err) && err.response?.status === 404 && err.response.data?.error?.error_key === 'agent_session_not_found') {
      return null
    }
    throw err
  }
}

export async function startAgentSession(projectKey: string, itemNumber: number, input: StartAgentInput) {
  const res = await api.post<DataResponse<{ session: AgentSession }>>(sessionPath(projectKey, itemNumber), input)
  return res.data.data.session
}

export async function getAgentTurns(projectKey: string, itemNumber: number, params: TurnsParams) {
  const res = await api.get<DataResponse<Turns>>(`${sessionPath(projectKey, itemNumber)}/turns`, { params })
  return res.data.data
}

export async function sendAgentReply(projectKey: string, itemNumber: number, text: string) {
  await api.post(`${sessionPath(projectKey, itemNumber)}/send`, { text })
}

export async function answerAgentAsk(projectKey: string, itemNumber: number, ask: string, body: AnswerBody) {
  await api.post(`${sessionPath(projectKey, itemNumber)}/asks/${encodeURIComponent(ask)}/answer`, body)
}

export async function listLoomWorkspaces(slug: string) {
  const res = await api.get<DataResponse<LoomWorkspace[]>>(`/namespaces/${slug}/loom/workspaces`)
  return res.data.data ?? []
}

export async function getLoomStatus() {
  const res = await api.get<DataResponse<LoomStatus>>('/admin/loom')
  return res.data.data
}
```

- [ ] **Step 3: Extend the repository types**

In `web/src/api/repositories.ts`, add to `SourceRepo` after `last_synced_at`:

```ts
  /** The loom workspace agent sessions for this repository run in; null when unmapped. */
  loom_workspace: string | null
```

and replace `UpdateRepoInput` with:

```ts
/** Omitted fields are unchanged; `token: ''` removes the stored token; `loom_workspace: null` unmaps it. */
export interface UpdateRepoInput {
  name?: string
  token?: string
  loom_workspace?: string | null
}
```

- [ ] **Step 4: Typecheck**

Run: `loom job run -d "web typecheck" -- nix develop -c sh -c 'cd web && npm run typecheck'`
Expected: exit 0. (If a test fixture builds a `SourceRepo` literal and now fails for the missing `loom_workspace`, add `loom_workspace: null` to it.)

- [ ] **Step 5: Commit**

```bash
git add web/src/api/loomTypes.ts web/src/api/agentSessions.ts web/src/api/repositories.ts
git commit -m "Add the agent session API client and loom's types" -- web/src/api/loomTypes.ts web/src/api/agentSessions.ts web/src/api/repositories.ts
```

---

### Task 4: `utils/agentSession.ts`

**Files:**
- Create: `web/src/utils/agentSession.ts`
- Test: `web/src/utils/agentSession.test.ts`

- [ ] **Step 1: Write the failing test**

`web/src/utils/agentSession.test.ts`:

```ts
import { describe, it, expect } from 'vitest'
import type { AgentSession, AgentSessionView } from '@/api/agentSessions'
import type { WorkItemRepo } from '@/api/repositories'
import type { Session } from '@/api/loomTypes'
import {
  AGENT_BADGE_COLOR,
  AGENT_POLL_IDLE_MS,
  AGENT_POLL_OPEN_MS,
  agentBadge,
  agentPollMs,
  agentRepoChoices,
  canReply,
  isLive,
  loomSessionUrl,
} from './agentSession'

const row = (over: Partial<AgentSession> = {}): AgentSession => ({
  id: 'r1', work_item_id: 'w1', source_repository_id: 's1', loom_workspace: 'weaver', loom_session_id: 7,
  title: '[P-1] t', started_by: 'u1', status: 'Running', session_group: 'working', verdict: null,
  wait_reason: null, synced_at: null, sync_error: null, ended_at: null, created_at: '', updated_at: '',
  ...over,
})

const repo = (id: string, ws: string | null): WorkItemRepo => ({
  id, namespace_id: 'n', name: id, url: `https://github.com/a/${id}`, provider: 'github', has_token: false,
  full_name: `a/${id}`, description: null, default_branch: 'main', visibility: null, archived: null, stars: null,
  sync_status: 'ok', sync_error: null, last_synced_at: null, loom_workspace: ws, created_at: '', updated_at: '',
  assigned: true, linked_by: 'u', linked_at: '',
})

const loom = (over: Partial<Session> = {}): Session => ({
  id: 7, title: 't', branch: 'b', group: 'working', status: 'Running', since: '',
  wait: { reason: '', detail: '' }, last_message: '', remote_url: '', asks: null, ...over,
})

describe('agentBadge', () => {
  it('maps a session to its badge', () => {
    expect(agentBadge(row({ ended_at: '2026-11-30T00:00:00Z' }))).toBe('ended')
    expect(agentBadge(row({ sync_error: 'loom_unreachable' }))).toBe('sync_error')
    expect(agentBadge(row({ status: 'starting', session_group: null }))).toBe('starting')
    expect(agentBadge(row({ session_group: 'needs_you' }))).toBe('needs_you')
    expect(agentBadge(row({ session_group: 'your_turn' }))).toBe('your_turn')
    expect(agentBadge(row({ session_group: 'your_turn', verdict: 'done' }))).toBe('done')
    expect(agentBadge(row({ session_group: 'paused' }))).toBe('paused')
    expect(agentBadge(row())).toBe('working')
  })
  it('ends before it errors', () => {
    expect(agentBadge(row({ ended_at: 'x', sync_error: 'loom_unreachable' }))).toBe('ended')
  })
  it('has a colour for every badge', () => {
    for (const b of ['starting', 'working', 'needs_you', 'your_turn', 'done', 'paused', 'ended', 'sync_error'] as const) {
      expect(AGENT_BADGE_COLOR[b]).toBeTruthy()
    }
  })
})

describe('isLive and agentPollMs', () => {
  const view = (s: AgentSession): AgentSessionView => ({ session: s, loom: null })
  it('polls a live session fast while the tab is open', () => {
    expect(isLive(row())).toBe(true)
    expect(agentPollMs(view(row()), true)).toBe(AGENT_POLL_OPEN_MS)
    expect(agentPollMs(view(row()), false)).toBe(AGENT_POLL_IDLE_MS)
  })
  it('stops polling an ended or absent session', () => {
    expect(isLive(row({ ended_at: 'x' }))).toBe(false)
    expect(isLive(null)).toBe(false)
    expect(agentPollMs(view(row({ ended_at: 'x' })), true)).toBe(false)
    expect(agentPollMs(null, true)).toBe(false)
    expect(agentPollMs(undefined, false)).toBe(false)
  })
})

describe('agentRepoChoices', () => {
  it('splits repositories by workspace and preselects a single usable one', () => {
    const c = agentRepoChoices([repo('a', 'weaver'), repo('b', null)])
    expect(c.usable.map((r) => r.id)).toEqual(['a'])
    expect(c.unusable.map((r) => r.id)).toEqual(['b'])
    expect(c.preselect).toBe('a')
  })
  it('preselects nothing with two usable repositories', () => {
    expect(agentRepoChoices([repo('a', 'x'), repo('b', 'y')]).preselect).toBe('')
  })
  it('treats a blank workspace as unmapped', () => {
    expect(agentRepoChoices([repo('a', '')]).usable).toEqual([])
  })
})

describe('canReply', () => {
  it('follows loom: no reply while busy or paused', () => {
    expect(canReply(loom())).toBe(true)
    expect(canReply(loom({ status: 'Loading' }))).toBe(false)
    expect(canReply(loom({ status: 'Deleting' }))).toBe(false)
    expect(canReply(loom({ group: 'paused', status: 'Paused' }))).toBe(false)
    expect(canReply(loom({ group: 'needs_you', status: 'Prompting' }))).toBe(true)
  })
})

describe('loomSessionUrl', () => {
  it('links to the session in loom’s web app', () => {
    expect(loomSessionUrl('http://loom.localhost:7420', 7)).toBe('http://loom.localhost:7420/#/s/7')
    expect(loomSessionUrl('http://loom.localhost:7420/', 7)).toBe('http://loom.localhost:7420/#/s/7')
  })
  it('has no link without a web URL or a session', () => {
    expect(loomSessionUrl('', 7)).toBe('')
    expect(loomSessionUrl('http://x', null)).toBe('')
  })
})
```

- [ ] **Step 2: Run it to verify it fails**

Run: `loom job run -d "agentSession utils test" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentSession.test.ts'`
Expected: FAIL — `Failed to resolve import "./agentSession"`.

- [ ] **Step 3: Implement**

`web/src/utils/agentSession.ts`:

```ts
import type { AgentSession, AgentSessionView } from '@/api/agentSessions'
import type { WorkItemRepo } from '@/api/repositories'
import type { Session } from '@/api/loomTypes'

/** What the header badge and the Agent tab show for a session. */
export type AgentBadge = 'starting' | 'working' | 'needs_you' | 'your_turn' | 'done' | 'paused' | 'ended' | 'sync_error'

/** A Badge colour (components/ui/Badge.tsx) per state. */
export const AGENT_BADGE_COLOR: Record<AgentBadge, 'gray' | 'blue' | 'green' | 'yellow' | 'red' | 'indigo'> = {
  starting: 'gray',
  working: 'blue',
  needs_you: 'yellow',
  your_turn: 'indigo',
  done: 'green',
  paused: 'gray',
  ended: 'gray',
  sync_error: 'red',
}

/** Poll intervals: the Agent tab open on a live session, and otherwise (the header badge). */
export const AGENT_POLL_OPEN_MS = 5000
export const AGENT_POLL_IDLE_MS = 30000

/** agentBadge maps Weaver's row to a badge: loom's group, with `done` from the verdict. */
export function agentBadge(s: AgentSession): AgentBadge {
  if (s.ended_at) return 'ended'
  if (s.sync_error) return 'sync_error'
  if (s.status === 'starting' || !s.session_group) return 'starting'
  if (s.session_group === 'your_turn' && s.verdict === 'done') return 'done'
  return s.session_group
}

/** isLive: the session has not ended. */
export function isLive(s: AgentSession | null | undefined): boolean {
  return !!s && !s.ended_at
}

/** agentPollMs is the refetch interval for an item's session view; false stops polling. */
export function agentPollMs(view: AgentSessionView | null | undefined, tabOpen: boolean): number | false {
  if (!view || !isLive(view.session)) return false
  return tabOpen ? AGENT_POLL_OPEN_MS : AGENT_POLL_IDLE_MS
}

export interface AgentRepoChoices {
  /** Linked repositories with a loom workspace. */
  usable: WorkItemRepo[]
  /** Linked repositories without one (shown disabled). */
  unusable: WorkItemRepo[]
  /** The repository to preselect: the only usable one, else ''. */
  preselect: string
}

export function agentRepoChoices(repos: WorkItemRepo[]): AgentRepoChoices {
  const usable = repos.filter((r) => !!r.loom_workspace)
  const unusable = repos.filter((r) => !r.loom_workspace)
  return { usable, unusable, preselect: usable.length === 1 ? usable[0].id : '' }
}

/** canReply is loom's sessionActions(session).send: not while loading, deleting or paused. */
export function canReply(session: Session): boolean {
  const busy = session.status === 'Loading' || session.status === 'Deleting'
  return !busy && session.group !== 'paused'
}

/** loomSessionUrl is the session's page in loom's web app (hash routes), '' without one. */
export function loomSessionUrl(webUrl: string, loomSessionId: number | null): string {
  if (webUrl === '' || loomSessionId === null) return ''
  return `${webUrl.replace(/\/+$/, '')}/#/s/${loomSessionId}`
}
```

- [ ] **Step 4: Run the test to verify it passes**

Run: `loom job run -d "agentSession utils test" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentSession.test.ts'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/agentSession.ts web/src/utils/agentSession.test.ts
git commit -m "Map agent sessions to badges and poll intervals" -- web/src/utils/agentSession.ts web/src/utils/agentSession.test.ts
```

---

### Task 5: `utils/loomTurns.ts`

**Files:**
- Create: `web/src/utils/loomTurns.ts`
- Test: `web/src/utils/loomTurns.test.ts`

- [ ] **Step 1: Write the failing test**

`web/src/utils/loomTurns.test.ts`:

```ts
import { describe, it, expect } from 'vitest'
import type { Turn, Turns } from '@/api/loomTypes'
import { clock, mergeTurns, turnLabel, turnsQuery, type HeldTurns } from './loomTurns'

const turn = (id: number, over: Partial<Turn> = {}): Turn => ({
  id, at: '', from: 'you', name: '', text: `t${id}`, cut: false, command: false, partial: false, items: null, ...over,
})

const page = (ids: number[], over: Partial<Turns> = {}): Turns => ({
  conversation: 'c1', turns: ids.map((id) => turn(id)), earlier: null, reset: false, skipped: 0, ...over,
})

const ids = (h: HeldTurns) => h.turns.map((t) => t.id)

describe('mergeTurns', () => {
  it('takes the first page whole', () => {
    const h = mergeTurns(undefined, page([10, 20], { earlier: 5 }), 'newest')
    expect(ids(h)).toEqual([10, 20])
    expect(h.earlier).toBe(5)
    expect(h.conversation).toBe('c1')
  })
  it('prepends an earlier page, dropping overlap', () => {
    const held = mergeTurns(undefined, page([10, 20], { earlier: 5 }), 'newest')
    const h = mergeTurns(held, page([1, 5, 10], { earlier: null }), 'earlier')
    expect(ids(h)).toEqual([1, 5, 10, 20])
    expect(h.earlier).toBeNull()
  })
  it('replaces from the first refreshed turn on', () => {
    const held = mergeTurns(undefined, page([10, 20]), 'newest')
    expect(ids(mergeTurns(held, page([20, 30]), 'refresh'))).toEqual([10, 20, 30])
    expect(ids(mergeTurns(held, page([]), 'refresh'))).toEqual([10, 20])
  })
  it('starts over on a reset page', () => {
    const held = mergeTurns(undefined, page([10, 20]), 'newest')
    expect(ids(mergeTurns(held, page([1], { reset: true }), 'refresh'))).toEqual([1])
  })
  it('keeps the highest skipped count', () => {
    const held = mergeTurns(undefined, page([10], { skipped: 2 }), 'newest')
    expect(mergeTurns(held, page([10], { skipped: 0 }), 'refresh').skipped).toBe(2)
  })
  it('treats earlier 0 as none', () => {
    expect(mergeTurns(undefined, page([1], { earlier: 0 }), 'newest').earlier).toBeNull()
  })
})

describe('turnsQuery', () => {
  const held = mergeTurns(undefined, page([10, 20], { earlier: 5 }), 'newest')
  it('reads the newest page first', () => {
    expect(turnsQuery(undefined, 'refresh')).toEqual({ kind: 'newest', query: {} })
  })
  it('asks for the page before, or the turns after', () => {
    expect(turnsQuery(held, 'earlier')).toEqual({ kind: 'earlier', query: { conversation: 'c1', before: '5' } })
    expect(turnsQuery(held, 'refresh')).toEqual({ kind: 'refresh', query: { conversation: 'c1', after: '20' } })
  })
  it('refreshes an empty conversation as newest', () => {
    const empty = mergeTurns(undefined, page([]), 'newest')
    expect(turnsQuery(empty, 'refresh').kind).toBe('newest')
  })
})

describe('turnLabel', () => {
  it('labels a turn by who it came from', () => {
    expect(turnLabel(turn(1))).toEqual({ key: 'agent.turns.you' })
    expect(turnLabel(turn(1, { from: 'plugin' }))).toEqual({ key: 'agent.turns.plugin' })
    expect(turnLabel(turn(1, { from: 'plugin', name: 'flow' }))).toEqual({ text: 'flow' })
    expect(turnLabel(turn(1, { from: 'peer' }))).toEqual({ key: 'agent.turns.peer' })
    expect(turnLabel(turn(1, { from: 'peer', name: 'api' }))).toEqual({ key: 'agent.turns.peerNamed', params: { name: 'api' } })
    expect(turnLabel(turn(1, { from: 'task' }))).toEqual({ key: 'agent.turns.task' })
    expect(turnLabel(turn(1, { from: 'brief' }))).toEqual({ text: 'brief' })
  })
})

describe('clock', () => {
  it('formats hh:mm and gives up on bad input', () => {
    expect(clock('')).toBe('')
    expect(clock('not a date')).toBe('')
    expect(clock('2026-11-30T09:05:00')).toBe('09:05')
  })
})
```

- [ ] **Step 2: Run it to verify it fails**

Run: `loom job run -d "loomTurns test" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/loomTurns.test.ts'`
Expected: FAIL — cannot resolve `./loomTurns`.

- [ ] **Step 3: Implement**

`web/src/utils/loomTurns.ts`:

```ts
// Turn paging and labels, ported from loom internal/web/ui/src/api/reads.ts (mergeTurns,
// fetchTurns' query) and conversation/TurnList.tsx (turnLabel, clock) @ e68262ec.
import type { Turn, Turns, TurnsParams } from '@/api/loomTypes'

export type TurnsLoad = 'newest' | 'refresh' | 'earlier'

/** The turns held for a conversation, oldest first. */
export interface HeldTurns {
  conversation: string
  turns: Turn[]
  /** The `before` of the page ahead of the first held turn; null when there is none. */
  earlier: number | null
  /** The most records any page reported unreadable: once set it stays set. */
  skipped: number
}

/** mergeTurns folds a page into what is held, by the kind of load that read it. */
export function mergeTurns(held: HeldTurns | undefined, page: Turns, load: TurnsLoad): HeldTurns {
  const skipped = Math.max(held?.skipped ?? 0, page.skipped)
  const turns = page.turns ?? []
  if (held === undefined || page.reset || load === 'newest') {
    return { conversation: page.conversation, turns, earlier: page.earlier || null, skipped }
  }
  if (load === 'earlier') {
    const first = held.turns.length > 0 ? held.turns[0].id : Infinity
    return { ...held, turns: turns.filter((t) => t.id < first).concat(held.turns), earlier: page.earlier || null, skipped }
  }
  if (turns.length === 0) return { ...held, skipped }
  const from = turns[0].id
  return { ...held, turns: held.turns.filter((t) => t.id < from).concat(turns), skipped }
}

/** turnsQuery is the read a load makes: nothing held, or an empty refresh, reads the newest page. */
export function turnsQuery(held: HeldTurns | undefined, kind: TurnsLoad): { kind: TurnsLoad; query: TurnsParams } {
  let k = kind
  if (held === undefined || (k === 'refresh' && held.turns.length === 0)) k = 'newest'
  const query: TurnsParams = {}
  if (held !== undefined) {
    query.conversation = held.conversation
    if (k === 'earlier' && held.earlier !== null) query.before = String(held.earlier)
    if (k === 'refresh') query.after = String(held.turns[held.turns.length - 1].id)
  }
  return { kind: k, query }
}

/** A turn's label: an i18n key (with params), or text shown as it is. */
export interface TurnLabel {
  key?: string
  params?: Record<string, string>
  text?: string
}

export function turnLabel(turn: Turn): TurnLabel {
  switch (turn.from) {
    case 'you':
      return { key: 'agent.turns.you' }
    case 'plugin':
      return turn.name === '' ? { key: 'agent.turns.plugin' } : { text: turn.name }
    case 'peer':
      return turn.name === '' ? { key: 'agent.turns.peer' } : { key: 'agent.turns.peerNamed', params: { name: turn.name } }
    case 'task':
      return { key: 'agent.turns.task' }
    default:
      return { text: String(turn.from) }
  }
}

/** clock is a time as 24-hour hh:mm in the browser's zone, '' for none or one that does not parse. */
export function clock(iso: string): string {
  if (iso === '') return ''
  const t = Date.parse(iso)
  if (Number.isNaN(t)) return ''
  const d = new Date(t)
  const two = (n: number) => String(n).padStart(2, '0')
  return `${two(d.getHours())}:${two(d.getMinutes())}`
}
```

- [ ] **Step 4: Run the test to verify it passes**

Run: `loom job run -d "loomTurns test" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/loomTurns.test.ts'`
Expected: PASS. (`clock('2026-11-30T09:05:00')` has no zone, so it parses as local time and prints `09:05` in any zone.)

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/loomTurns.ts web/src/utils/loomTurns.test.ts
git commit -m "Port loom's turn paging and labels" -- web/src/utils/loomTurns.ts web/src/utils/loomTurns.test.ts
```

---

### Task 6: `utils/loomAsks.ts`

**Files:**
- Create: `web/src/utils/loomAsks.ts`
- Test: `web/src/utils/loomAsks.test.ts`

- [ ] **Step 1: Write the failing test**

`web/src/utils/loomAsks.test.ts`:

```ts
import { describe, it, expect } from 'vitest'
import type { Ask } from '@/api/loomTypes'
import {
  MAX_MESSAGE_BYTES,
  allowBody,
  answerBody,
  emptyDraft,
  pickOption,
  setOther,
  suggestionPersists,
  tooLong,
  utf8Length,
  type QuestionDraft,
} from './loomAsks'

const ask: Ask = {
  id: 'a1', kind: 'question', agent: '', opened: '', answering: false,
  questions: [
    { question: 'Which DB?', header: 'DB', multi: false, options: [{ label: 'pg', description: '' }, { label: 'sqlite', description: '' }] },
    { question: 'Which features?', header: 'F', multi: true, options: [{ label: 'a', description: '' }, { label: 'b', description: '' }] },
  ],
  suggestions: [{ label: 'Always allow ls' }, { label: 'Allow ls in this repo', persists: true }],
}

describe('utf8Length', () => {
  it('counts UTF-8 bytes, not UTF-16 units', () => {
    expect(utf8Length('abc')).toBe(3)
    expect(utf8Length('é')).toBe(2)
    expect(utf8Length('😀')).toBe(4)
  })
})

describe('pickOption and setOther', () => {
  it('keeps one label on a single-select question and clears Other', () => {
    let a: QuestionDraft = { labels: [], other: 'x', note: '' }
    a = pickOption(a, 'pg', false)
    expect(a).toEqual({ labels: ['pg'], other: '', note: '' })
    expect(pickOption(a, 'sqlite', false).labels).toEqual(['sqlite'])
  })
  it('toggles labels on a multi-select question', () => {
    let a: QuestionDraft = { labels: [], other: '', note: '' }
    a = pickOption(a, 'a', true)
    a = pickOption(a, 'b', true)
    expect(a.labels).toEqual(['a', 'b'])
    expect(pickOption(a, 'a', true).labels).toEqual(['b'])
  })
  it('drops a single-select label when Other is typed', () => {
    expect(setOther({ labels: ['pg'], other: '', note: '' }, 'mysql', false)).toEqual({ labels: [], other: 'mysql', note: '' })
    expect(setOther({ labels: ['a'], other: '', note: '' }, 'c', true).labels).toEqual(['a'])
  })
})

describe('answerBody', () => {
  it('is null until every question is answered', () => {
    const d = emptyDraft(ask)
    expect(answerBody(ask, d)).toBeNull()
    d.answers['Which DB?'] = { labels: ['pg'], other: '', note: '' }
    expect(answerBody(ask, d)).toBeNull()
  })
  it('builds the body, trimming and leaving out empty texts', () => {
    const d = emptyDraft(ask)
    d.answers['Which DB?'] = { labels: ['pg'], other: '', note: '  fast  ' }
    d.answers['Which features?'] = { labels: [], other: ' c ', note: '' }
    expect(answerBody(ask, d)).toEqual({
      answers: { 'Which DB?': { labels: ['pg'], note: 'fast' }, 'Which features?': { labels: [], other: 'c' } },
    })
  })
  it('sends a single-select question its last label, never Other too', () => {
    const d = emptyDraft(ask)
    d.answers['Which DB?'] = { labels: ['sqlite', 'pg'], other: 'ignored', note: '' }
    d.answers['Which features?'] = { labels: ['a'], other: '', note: '' }
    expect(answerBody(ask, d)?.answers?.['Which DB?']).toEqual({ labels: ['pg'] })
  })
  it('is null when a sent text is over the limit, and tooLong says so', () => {
    const d = emptyDraft(ask)
    d.answers['Which DB?'] = { labels: ['pg'], other: '', note: 'x'.repeat(MAX_MESSAGE_BYTES + 1) }
    d.answers['Which features?'] = { labels: ['a'], other: '', note: '' }
    expect(answerBody(ask, d)).toBeNull()
    expect(tooLong(d)).toBe(true)
    expect(tooLong(emptyDraft(ask))).toBe(false)
  })
  it('is null for an ask without questions', () => {
    expect(answerBody({ ...ask, questions: [] }, emptyDraft(ask))).toBeNull()
  })
})

describe('allowBody and suggestionPersists', () => {
  it('builds the plain and the suggested Allow', () => {
    expect(allowBody(ask, 0)).toEqual({ allow: true })
    expect(allowBody(ask, 2)).toEqual({ allow: true, suggestion: 2 })
  })
  it('refuses a suggestion the ask does not hold', () => {
    expect(() => allowBody(ask, 3)).toThrow()
  })
  it('says which suggestions Claude would save', () => {
    expect(suggestionPersists(ask, 0)).toBe(false)
    expect(suggestionPersists(ask, 1)).toBe(false)
    expect(suggestionPersists(ask, 2)).toBe(true)
  })
})
```

- [ ] **Step 2: Run it to verify it fails**

Run: `loom job run -d "loomAsks test" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/loomAsks.test.ts'`
Expected: FAIL — cannot resolve `./loomAsks`.

- [ ] **Step 3: Implement**

`web/src/utils/loomAsks.ts`:

```ts
// Answer drafts and bodies, ported from loom internal/web/ui/src/commands/asks.ts
// (allowArgs, answerBody), store/drafts.ts (the draft shapes) and lib/utf8.ts @ e68262ec.
import type { AnswerBody, Ask, QuestionAnswerBody } from '@/api/loomTypes'

/** The limit, in UTF-8 bytes, loom holds a reply or an answer's text to (64 KiB). */
export const MAX_MESSAGE_BYTES = 65536

const encoder = new TextEncoder()

/** utf8Length is the number of bytes text takes as UTF-8, which is what loom counts. */
export function utf8Length(text: string): number {
  return encoder.encode(text).length
}

/** One question's unsent answer: the labels picked (in pick order), the Other text and the note. */
export interface QuestionDraft {
  labels: string[]
  other: string
  note: string
}

/** A question ask's unsent answers, keyed by the question's text. */
export interface AskDraft {
  answers: Record<string, QuestionDraft>
}

export const emptyAnswer = (): QuestionDraft => ({ labels: [], other: '', note: '' })

export function emptyDraft(ask: Ask): AskDraft {
  const answers: Record<string, QuestionDraft> = {}
  for (const q of ask.questions ?? []) answers[q.question] = emptyAnswer()
  return { answers }
}

/** pickOption picks a label: single-select keeps only it and clears Other; multi-select toggles it. */
export function pickOption(a: QuestionDraft, label: string, multi: boolean): QuestionDraft {
  if (!multi) return { ...a, labels: [label], other: '' }
  const labels = a.labels.includes(label) ? a.labels.filter((l) => l !== label) : [...a.labels, label]
  return { ...a, labels }
}

/** setOther sets the Other text; on a single-select question a non-empty Other drops the label. */
export function setOther(a: QuestionDraft, other: string, multi: boolean): QuestionDraft {
  return { ...a, other, labels: !multi && other !== '' ? [] : a.labels }
}

/** tooLong: an Other text or a note, trimmed, is over loom's limit. */
export function tooLong(draft: AskDraft): boolean {
  return Object.values(draft.answers).some(
    (a) => utf8Length(a.other.trim()) > MAX_MESSAGE_BYTES || utf8Length(a.note.trim()) > MAX_MESSAGE_BYTES,
  )
}

/**
 * answerBody is the body Answer sends, or null while Answer is off: until every question has a
 * label or an Other text, and while a text that would be sent is over the limit. Texts are trimmed
 * and left out when empty; a single-select question carries its last label, else its Other text.
 */
export function answerBody(ask: Ask, draft: AskDraft | undefined): AnswerBody | null {
  const questions = ask.questions ?? []
  if (questions.length === 0 || draft === undefined) return null
  const answers: Record<string, QuestionAnswerBody> = {}
  for (const question of questions) {
    const typed = draft.answers[question.question]
    if (typed === undefined) return null
    let other = typed.other.trim()
    if (typed.labels.length === 0 && other === '') return null
    let labels = typed.labels
    if (!question.multi && labels.length > 0) {
      labels = labels.slice(-1)
      other = ''
    }
    const note = typed.note.trim()
    if (utf8Length(other) > MAX_MESSAGE_BYTES || utf8Length(note) > MAX_MESSAGE_BYTES) return null
    const answer: QuestionAnswerBody = { labels }
    if (other !== '') answer.other = other
    if (note !== '') answer.note = note
    answers[question.question] = answer
  }
  return { answers }
}

/** allowBody is a permission Allow: 0 is the plain Allow, n >= 1 the ask's n-th suggestion. */
export function allowBody(ask: Ask, suggestion: number): AnswerBody {
  if (suggestion === 0) return { allow: true }
  if (ask.suggestions?.[suggestion - 1] === undefined) {
    throw new Error(`ask ${ask.id} has no suggestion ${suggestion}`)
  }
  return { allow: true, suggestion }
}

/** suggestionPersists: Claude would save the n-th suggestion as a rule (0 never does). */
export function suggestionPersists(ask: Ask, suggestion: number): boolean {
  return suggestion > 0 && ask.suggestions?.[suggestion - 1]?.persists === true
}
```

- [ ] **Step 4: Run the test to verify it passes**

Run: `loom job run -d "loomAsks test" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/loomAsks.test.ts'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/loomAsks.ts web/src/utils/loomAsks.test.ts
git commit -m "Port loom's answer drafts and bodies" -- web/src/utils/loomAsks.ts web/src/utils/loomAsks.test.ts
```

---

### Task 7: Hooks

**Files:**
- Create: `web/src/hooks/useAgentSession.ts`

No unit test (hooks import the client); verified by the typecheck and lint here and by the E2E run in plan 3.

- [ ] **Step 1: Implement**

`web/src/hooks/useAgentSession.ts`:

```ts
import { useCallback, useEffect, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  answerAgentAsk,
  getAgentSession,
  getAgentTurns,
  getLoomStatus,
  listLoomWorkspaces,
  sendAgentReply,
  startAgentSession,
} from '@/api/agentSessions'
import type { StartAgentInput } from '@/api/agentSessions'
import type { AnswerBody } from '@/api/loomTypes'
import { usePublicSettings } from '@/hooks/useSystemSettings'
import { AGENT_POLL_OPEN_MS, agentPollMs } from '@/utils/agentSession'
import { mergeTurns, turnsQuery, type HeldTurns, type TurnsLoad } from '@/utils/loomTurns'

const agentSessionKey = (projectKey: string, itemNumber: number) =>
  ['projects', projectKey, 'items', itemNumber, 'agent-session']

/** Whether the loom integration is on, and loom's web URL ('' when unset). */
export function useLoomSettings(): { enabled: boolean; webUrl: string } {
  const { data } = usePublicSettings()
  return {
    enabled: data?.loom_enabled === true,
    webUrl: typeof data?.loom_web_url === 'string' ? data.loom_web_url : '',
  }
}

/** The item's agent session; polled fast while the Agent tab is open, slowly otherwise. */
export function useAgentSession(projectKey: string, itemNumber: number, opts: { enabled: boolean; tabOpen: boolean }) {
  return useQuery({
    queryKey: agentSessionKey(projectKey, itemNumber),
    queryFn: () => getAgentSession(projectKey, itemNumber),
    enabled: opts.enabled && !!projectKey && itemNumber > 0,
    refetchInterval: (query) => agentPollMs(query.state.data, opts.tabOpen),
  })
}

export function useStartAgentSession(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (input: StartAgentInput) => startAgentSession(projectKey, itemNumber, input),
    onSettled: () => qc.invalidateQueries({ queryKey: agentSessionKey(projectKey, itemNumber) }),
  })
}

export function useSendAgentReply(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (text: string) => sendAgentReply(projectKey, itemNumber, text),
    onSettled: () => qc.invalidateQueries({ queryKey: agentSessionKey(projectKey, itemNumber) }),
  })
}

export function useAnswerAgentAsk(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ ask, body }: { ask: string; body: AnswerBody }) => answerAgentAsk(projectKey, itemNumber, ask, body),
    // Refetch on error too: a closed ask (agent_session_ask_closed) leaves the session's asks.
    onSettled: () => qc.invalidateQueries({ queryKey: agentSessionKey(projectKey, itemNumber) }),
  })
}

export function useLoomWorkspaces(slug: string, enabled: boolean) {
  return useQuery({
    queryKey: ['namespaces', slug, 'loom', 'workspaces'],
    queryFn: () => listLoomWorkspaces(slug),
    enabled: enabled && !!slug,
    retry: false,
  })
}

export function useLoomStatus() {
  return useQuery({ queryKey: ['admin', 'loom'], queryFn: getLoomStatus, retry: false })
}

export interface AgentTurns {
  held: HeldTurns | undefined
  /** The kind of load whose page produced `held`. */
  landed: TurnsLoad | undefined
  /** The last read's error, null when it succeeded; held pages stay. */
  error: unknown
  load: (kind: TurnsLoad) => void
}

/**
 * useAgentTurns holds the session's conversation pages: the newest on mount, earlier pages on
 * request, and a refresh every 5 s while `live`. One read is in flight at a time. Mount it under a
 * `key` of the loom session ID, so a new session starts from nothing.
 */
export function useAgentTurns(projectKey: string, itemNumber: number, live: boolean): AgentTurns {
  const [state, setState] = useState<{ held?: HeldTurns; landed?: TurnsLoad; error: unknown }>({ error: null })
  const heldRef = useRef<HeldTurns | undefined>(undefined)
  const inFlight = useRef(false)

  const load = useCallback(
    (kind: TurnsLoad) => {
      if (inFlight.current) return
      const held = heldRef.current
      if (kind === 'earlier' && (held === undefined || held.earlier === null)) return
      const { kind: k, query } = turnsQuery(held, kind)
      inFlight.current = true
      getAgentTurns(projectKey, itemNumber, query)
        .then((page) => {
          const next = mergeTurns(heldRef.current, page, k)
          heldRef.current = next
          setState({ held: next, landed: page.reset ? 'newest' : k, error: null })
        })
        .catch((error: unknown) => setState((s) => ({ ...s, error })))
        .finally(() => {
          inFlight.current = false
        })
    },
    [projectKey, itemNumber],
  )

  useEffect(() => {
    load('newest')
  }, [load])

  useEffect(() => {
    if (!live) return
    const id = setInterval(() => load('refresh'), AGENT_POLL_OPEN_MS)
    return () => clearInterval(id)
  }, [live, load])

  return { held: state.held, landed: state.landed, error: state.error, load }
}
```

- [ ] **Step 2: Typecheck and lint**

Run: `loom job run -d "web typecheck+lint" -- nix develop -c sh -c 'cd web && npm run typecheck && npx eslint src/hooks/useAgentSession.ts'`
Expected: exit 0. (`usePublicSettings` returns `Record<string, unknown>`; the `typeof` check narrows `loom_web_url`.)

- [ ] **Step 3: Commit**

```bash
git add web/src/hooks/useAgentSession.ts
git commit -m "Add the agent session hooks" -- web/src/hooks/useAgentSession.ts
```

---
### Task 8: Conversation display — styles, `LoomMarkdown`, `TurnList`

**Files:**
- Create: `web/src/components/agent/styles.ts`
- Create: `web/src/components/agent/LoomMarkdown.tsx` (port of loom `conversation/Markdown.tsx`)
- Create: `web/src/components/agent/TurnList.tsx` (port of loom `conversation/TurnList.tsx`)

What changes from loom: theme classes per the table above; `cn` replaced by string joins; Base UI's Collapsible replaced by `<details>` (toggling sets the reader's choice only when it differs, so React's own `open` updates don't freeze the auto-fold); every label through `t()`; the subagent link in a step row is dropped (subagent drill-down is out of v1), and with it `hrefFor` and `ago`.

- [ ] **Step 1: Shared styles**

`web/src/components/agent/styles.ts`:

```ts
// Class strings shared by the agent session components (loom's theme mapped to Weaver's palette).
export const MUTED = 'text-gray-500 dark:text-gray-400'
export const FAINT = 'text-gray-400 dark:text-gray-500'
export const ERROR_TEXT = 'text-red-600 dark:text-red-400'
export const BORDER = 'border-gray-200 dark:border-gray-700'
export const MONO_BLOCK = 'overflow-x-auto whitespace-pre-wrap rounded-md bg-gray-100 dark:bg-gray-900 p-2 font-mono text-xs'
export const TEXT_INPUT =
  'w-full rounded-md border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-800 px-3 py-2 text-sm text-gray-900 dark:text-gray-100 placeholder:text-gray-400 focus:outline-none focus:ring-2 focus:ring-indigo-500 disabled:opacity-50'
export const ATTENTION =
  'border-yellow-300 bg-yellow-50 text-yellow-800 dark:border-yellow-700 dark:bg-yellow-900/20 dark:text-yellow-300'
```

- [ ] **Step 2: Port Markdown**

`web/src/components/agent/LoomMarkdown.tsx`:

```tsx
// Ported from loom internal/web/ui/src/conversation/Markdown.tsx @ e68262ec.
import type { ReactElement, ReactNode } from 'react'
import type { MdNode } from '@/api/loomTypes'
import { BORDER, MUTED } from './styles'

const ALIGN: Record<string, string> = { left: 'text-left', right: 'text-right', center: 'text-center' }

function kids(node: MdNode): ReactNode {
  return (node.c ?? []).map((child, i) => <Node key={i} node={child} />)
}

function Table({ node }: { node: MdNode }): ReactElement {
  const align = node.align ?? []
  const rows = (node.c ?? []).map((row, i) =>
    row === null ? null : (
      <tr key={i}>
        {(row.c ?? []).map((cell, k) => {
          if (cell === null) return null
          const cls = `border ${BORDER} px-2 py-1 ${ALIGN[align[k] ?? ''] ?? ''}`
          return cell.t === 'th' ? (
            <th key={k} className={cls}>{kids(cell)}</th>
          ) : (
            <td key={k} className={cls}>{kids(cell)}</td>
          )
        })}
      </tr>
    ),
  )
  return (
    <div className="my-1.5 overflow-x-auto">
      <table className="border-collapse text-[13px]">
        <tbody>{rows}</tbody>
      </table>
    </div>
  )
}

function Node({ node }: { node: MdNode | null }): ReactElement | null {
  if (node === null) return null
  switch (node.t) {
    case 'text':
      return <>{node.v}</>
    case 'br':
      return <br />
    case 'p':
      return <p className="my-1.5">{kids(node)}</p>
    case 'ul':
      return <ul className="my-1.5 list-disc pl-5">{kids(node)}</ul>
    case 'ol':
      return (
        <ol className="my-1.5 list-decimal pl-5" start={typeof node.start === 'number' ? node.start : undefined}>
          {kids(node)}
        </ol>
      )
    case 'li':
      return <li>{kids(node)}</li>
    case 'quote':
      return <blockquote className={`my-1.5 border-l-2 ${BORDER} pl-3 ${MUTED}`}>{kids(node)}</blockquote>
    case 'hr':
      return <hr className={`my-2 ${BORDER}`} />
    case 'em':
      return <em>{kids(node)}</em>
    case 'strong':
      return <strong>{kids(node)}</strong>
    case 'del':
      return <del>{kids(node)}</del>
    case 'code_inline':
      return <code className="font-mono text-[0.92em]">{node.v}</code>
    case 'h':
      return node.level === 1 || node.level === 2 ? (
        <h3 className="mt-2 text-[15px] font-semibold">{kids(node)}</h3>
      ) : (
        <h4 className="mt-2 text-sm font-semibold">{kids(node)}</h4>
      )
    case 'code':
      return (
        <pre className="my-1.5 overflow-x-auto rounded-md bg-gray-50 dark:bg-gray-800 p-2 font-mono text-[12.5px]">
          <code>{node.v}</code>
        </pre>
      )
    case 'a':
      return typeof node.href === 'string' && node.href !== '' ? (
        <a className="text-indigo-600 dark:text-indigo-400 underline" href={node.href} target="_blank" rel="noopener noreferrer">
          {kids(node)}
        </a>
      ) : (
        <span>{kids(node)}</span>
      )
    case 'table':
      return <Table node={node} />
    default:
      return <span>{kids(node)}</span>
  }
}

/**
 * LoomMarkdown draws Claude's text from the tree loom builds, as elements and text nodes. It never
 * sets inner HTML: Claude's text can hold markup. The link check is loom's (`safeHref`).
 */
export function LoomMarkdown({ blocks }: { blocks: (MdNode | null)[] }): ReactElement {
  return (
    <div>
      {blocks.map((block, i) => (
        <Node key={i} node={block} />
      ))}
    </div>
  )
}
```

- [ ] **Step 3: Port TurnList**

`web/src/components/agent/TurnList.tsx`:

```tsx
// Ported from loom internal/web/ui/src/conversation/TurnList.tsx @ e68262ec.
import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { Item as ItemData, ItemKind, Step, Turn } from '@/api/loomTypes'
import { clock, turnLabel } from '@/utils/loomTurns'
import { LoomMarkdown } from './LoomMarkdown'
import { BORDER, ERROR_TEXT, FAINT, MUTED } from './styles'

const FOLD_LINES = 12

function Prompt({ turn }: { turn: Turn }): ReactElement {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const lines = turn.text.split('\n')
  const folded = lines.length > FOLD_LINES && !open
  const shown = folded ? lines.slice(0, FOLD_LINES).join('\n') : turn.text
  const at = clock(turn.at)
  const label = turnLabel(turn)
  const who = label.text ?? t(label.key ?? '', label.params)
  return (
    <fieldset className={`rounded-lg border ${BORDER} px-3 pb-2`}>
      <legend className={`px-1 text-[11px] uppercase ${FAINT}`}>{at === '' ? who : `${who} · ${at}`}</legend>
      <div className={`text-sm break-words whitespace-pre-wrap text-gray-900 dark:text-gray-100 ${turn.command ? 'font-mono' : ''}`}>
        {turn.cut && !folded ? shown + '…' : shown}
      </div>
      {folded && (
        <button type="button" className={`text-xs ${MUTED} hover:underline`} onClick={() => setOpen(true)}>
          {t('agent.turns.moreLines', { n: lines.length - FOLD_LINES })}
        </button>
      )}
    </fieldset>
  )
}

/** useFold is a fold's open state: the reader's choice once made, else auto. */
function useFold(auto: boolean): [boolean, (open: boolean) => void] {
  const [chosen, setChosen] = useState<boolean | undefined>(undefined)
  return [chosen ?? auto, setChosen]
}

function Thinking({ item, auto }: { item: ItemData; auto: boolean }): ReactElement {
  const { t } = useTranslation()
  const [open, setOpen] = useFold(auto)
  const text = item.text ?? ''
  const first = text.split('\n').find((l) => l.trim() !== '') ?? ''
  return (
    <details open={open} onToggle={(e) => { if (e.currentTarget.open !== open) setOpen(e.currentTarget.open) }}>
      <summary className={`cursor-pointer text-xs ${MUTED}`}>{t('agent.turns.thinking', { first })}</summary>
      <div className={`text-xs break-words whitespace-pre-wrap ${MUTED}`}>{item.truncated === true ? text + '…' : text}</div>
    </details>
  )
}

function StepRow({ step, live }: { step: Step; live: boolean }): ReactElement {
  const { t } = useTranslation()
  const agent = step.agent ?? ''
  const running = live && step.state === 'pending'
  let glyph: ReactElement | null = null
  if (running || (agent !== '' && !step.finished)) glyph = <span className="text-indigo-600 dark:text-indigo-400">◐</span>
  else if (step.state === 'failed') glyph = <span className={ERROR_TEXT}>×</span>
  else if (step.state === 'interrupted') glyph = <span className={MUTED}>×</span>
  let end = ''
  if (running) end = t('agent.turns.running')
  else if (step.state === 'pending') end = t('agent.turns.noResult')
  return (
    <div className="grid grid-cols-[1rem_auto_1fr_auto] items-baseline gap-2 text-xs">
      <span className="w-4">{glyph}</span>
      <span className={`font-mono ${MUTED}`}>{step.tool}</span>
      <span className="min-w-0 truncate text-gray-700 dark:text-gray-300">{step.summary}</span>
      <span className={MUTED}>{end}</span>
    </div>
  )
}

function Steps({ item, live, auto }: { item: ItemData; live: boolean; auto: boolean }): ReactElement {
  const { t } = useTranslation()
  const [open, setOpen] = useFold(auto)
  const steps = item.steps ?? []
  const total = item.total ?? 0
  const failed = item.failed ?? 0
  const hidden = total - steps.length
  return (
    <details open={open} onToggle={(e) => { if (e.currentTarget.open !== open) setOpen(e.currentTarget.open) }}>
      <summary className={`cursor-pointer text-xs ${MUTED}`}>
        {t('agent.turns.steps', { n: total })}
        {failed > 0 && <span className={`ml-2 ${ERROR_TEXT}`}>{t('agent.turns.failed', { n: failed })}</span>}
      </summary>
      {hidden > 0 && <div className={`text-[11px] ${MUTED}`}>{t('agent.turns.earlierSteps', { n: hidden })}</div>}
      {steps.map((step, i) => (
        <StepRow key={i} step={step} live={live} />
      ))}
    </details>
  )
}

function Item({ item, live, remote, autoOpen }: { item: ItemData; live: boolean; remote: string; autoOpen: boolean }): ReactElement {
  const { t } = useTranslation()
  switch (item.kind) {
    case 'text':
      return (
        <div className="text-sm text-gray-900 dark:text-gray-100">
          <LoomMarkdown blocks={item.blocks ?? []} />
          {item.truncated === true && (
            <p className={`text-[11px] ${MUTED}`}>
              {remote === '' ? (
                t('agent.turns.continues')
              ) : (
                <a href={remote} target="_blank" rel="noopener noreferrer" className="underline">
                  {t('agent.turns.continues')}
                </a>
              )}
            </p>
          )}
        </div>
      )
    case 'thinking':
      return <Thinking item={item} auto={autoOpen} />
    case 'steps':
      return <Steps item={item} live={live} auto={autoOpen} />
    case 'compacted': {
      const at = clock(item.at)
      return (
        <div className={`my-2 text-center text-[11px] uppercase ${MUTED}`}>
          {at === '' ? t('agent.turns.compacted') : `${t('agent.turns.compacted')} ${at}`}
        </div>
      )
    }
    case 'note':
      return item.error === true ? (
        <div className={`text-xs ${ERROR_TEXT}`}>{item.text}</div>
      ) : (
        <div className={`text-xs ${MUTED}`}>{`× ${item.text ?? ''}`}</div>
      )
    default: {
      const text = item.text ?? ''
      return (
        <div className={`text-xs ${MUTED}`}>
          <span className="font-mono">{String(item.kind)}</span>
          {text === '' ? null : ` ${text}`}
        </div>
      )
    }
  }
}

function ClaudeSide({ turn, live, remote }: { turn: Turn; live: boolean; remote: string }): ReactElement | null {
  const { t } = useTranslation()
  const items = turn.items ?? []
  if (items.length === 0) return null
  const said = items.some((i) => i.kind !== 'compacted')
  const at = clock(items[items.length - 1]?.at ?? '')
  const lastOf = (kind: ItemKind): number => items.map((i) => i.kind).lastIndexOf(kind)
  const lastSteps = lastOf('steps')
  const lastThinking = lastOf('thinking')
  const claude = t('agent.turns.claude')
  const label = live ? t('agent.turns.working') : at === '' ? claude : `${claude} · ${at}`
  return (
    <div className="mt-2 space-y-1">
      {said && <div className={`text-[11px] uppercase ${FAINT}`}>{label}</div>}
      {items.map((item, i) => (
        <Item key={i} item={item} live={live} remote={remote} autoOpen={live && (i === lastSteps || i === lastThinking)} />
      ))}
    </div>
  )
}

/** TurnList is a conversation's turns, oldest first: each prompt in a box, Claude's items below it. */
export function TurnList({ turns, live, remote }: { turns: Turn[]; live: boolean; remote: string }): ReactElement {
  const { t } = useTranslation()
  return (
    <div>
      {turns.map((turn, i) => (
        <article key={turn.id} className="mb-4">
          {turn.partial ? <p className={`text-[11px] ${MUTED}`}>{t('agent.turns.startEarlier')}</p> : <Prompt turn={turn} />}
          <ClaudeSide turn={turn} live={live && i === turns.length - 1} remote={remote} />
        </article>
      ))}
    </div>
  )
}
```

- [ ] **Step 4: Typecheck and lint**

Run: `loom job run -d "web typecheck+lint" -- nix develop -c sh -c 'cd web && npm run typecheck && npx eslint src/components/agent/'`
Expected: exit 0.

- [ ] **Step 5: Commit**

```bash
git add web/src/components/agent/styles.ts web/src/components/agent/LoomMarkdown.tsx web/src/components/agent/TurnList.tsx
git commit -m "Port loom's conversation display" -- web/src/components/agent/styles.ts web/src/components/agent/LoomMarkdown.tsx web/src/components/agent/TurnList.tsx
```

---

### Task 9: Asks, needs-you box and reply box

**Files:**
- Create: `web/src/components/agent/AskTextModal.tsx`
- Create: `web/src/components/agent/Asks.tsx` (port of loom `conversation/Asks.tsx` and the actions of `commands/asks.ts`)
- Create: `web/src/components/agent/NeedsYou.tsx` (port of loom `conversation/NeedsYou.tsx`)
- Create: `web/src/components/agent/ReplyBox.tsx` (port of loom `conversation/ReplyBox.tsx`)

What changes from loom: loom's command framework (confirm sheets, toasts, in-flight keys) becomes a TanStack mutation per card with inline errors; the confirm sheets become `<Modal>`s (deny and chat take optional text through `AskTextModal`; a suggestion Claude would save asks first); the zustand drafts become component state (a draft is lost when the tab unmounts — accepted for v1); quick replies are dropped (they come from loom's fleet snapshot, which Weaver never reads).

- [ ] **Step 1: The optional-text confirmation**

`web/src/components/agent/AskTextModal.tsx`:

```tsx
import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Modal } from '@/components/ui/Modal'
import { Button } from '@/components/ui/Button'
import { MAX_MESSAGE_BYTES, utf8Length } from '@/utils/loomAsks'
import { ERROR_TEXT, TEXT_INPUT } from './styles'

interface AskTextModalProps {
  title: string
  body: string
  fieldLabel: string
  action: string
  destructive?: boolean
  busy: boolean
  error: string
  onClose: () => void
  onConfirm: (text: string) => void
}

/** A confirmation that takes an optional text (loom's confirm sheet with a field). */
export function AskTextModal({ title, body, fieldLabel, action, destructive, busy, error, onClose, onConfirm }: AskTextModalProps): ReactElement {
  const { t } = useTranslation()
  const [text, setText] = useState('')
  const over = utf8Length(text.trim()) > MAX_MESSAGE_BYTES
  return (
    <Modal open onClose={onClose} title={title}>
      <div className="space-y-3">
        <p className="text-sm text-gray-600 dark:text-gray-300">{body}</p>
        <textarea rows={3} aria-label={fieldLabel} placeholder={fieldLabel} value={text} onChange={(e) => setText(e.target.value)} className={TEXT_INPUT} />
        {over && <p role="alert" className={`text-xs ${ERROR_TEXT}`}>{t('agent.reply.tooLong')}</p>}
        {error && <p className={`text-sm ${ERROR_TEXT}`}>{error}</p>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="button" variant={destructive ? 'danger' : 'primary'} disabled={busy || over} onClick={() => onConfirm(text.trim())}>
            {action}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
```

- [ ] **Step 2: Port Asks**

`web/src/components/agent/Asks.tsx`:

```tsx
// Ported from loom internal/web/ui/src/conversation/Asks.tsx and commands/asks.ts @ e68262ec.
import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { AnswerBody, Ask } from '@/api/loomTypes'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { useAnswerAgentAsk } from '@/hooks/useAgentSession'
import { getLocalizedError } from '@/utils/apiError'
import {
  allowBody,
  answerBody,
  emptyAnswer,
  emptyDraft,
  pickOption,
  setOther,
  suggestionPersists,
  tooLong,
  type AskDraft,
  type QuestionDraft,
} from '@/utils/loomAsks'
import { AskTextModal } from './AskTextModal'
import { BORDER, ERROR_TEXT, MONO_BLOCK, MUTED, TEXT_INPUT } from './styles'

interface ItemRef {
  projectKey: string
  itemNumber: number
}

/** Asks draws a card per ask the session holds: a question form, a permission card, or a neutral card. */
export function Asks({ projectKey, itemNumber, asks }: ItemRef & { asks: Ask[] }): ReactElement | null {
  if (asks.length === 0) return null
  return (
    <div className="flex flex-col gap-3">
      {asks.map((ask) => (
        <AskCard key={ask.id} projectKey={projectKey} itemNumber={itemNumber} ask={ask} />
      ))}
    </div>
  )
}

type AskModal = null | 'deny' | 'chat' | { saveRule: number }

function AskCard({ projectKey, itemNumber, ask }: ItemRef & { ask: Ask }): ReactElement {
  const { t } = useTranslation()
  const answer = useAnswerAgentAsk(projectKey, itemNumber)
  const [error, setError] = useState('')
  const [modal, setModal] = useState<AskModal>(null)
  const busy = ask.answering || answer.isPending

  function send(body: AnswerBody) {
    setError('')
    answer.mutate(
      { ask: ask.id, body },
      {
        onSuccess: () => setModal(null),
        onError: (err) => setError(getLocalizedError(err, t, 'agent.ask.failed')),
      },
    )
  }

  function allow(suggestion: number) {
    if (suggestionPersists(ask, suggestion)) setModal({ saveRule: suggestion })
    else send(allowBody(ask, suggestion))
  }

  return (
    <div data-ask={ask.id} className={`space-y-2 rounded-lg border ${BORDER} bg-white dark:bg-gray-800 p-3 text-gray-900 dark:text-gray-100`}>
      {ask.agent !== '' && <p className={`text-xs ${MUTED}`}>{t('agent.ask.askedBy', { agent: ask.agent })}</p>}
      {ask.kind === 'question' ? (
        <QuestionAsk ask={ask} busy={busy} onAnswer={send} onChat={() => setModal('chat')} />
      ) : ask.kind === 'permission' ? (
        <PermissionAsk ask={ask} busy={busy} onAllow={allow} onDeny={() => setModal('deny')} />
      ) : (
        <p className={`text-sm ${MUTED}`}>
          <span className="font-mono">{String(ask.kind)}</span> {t('agent.ask.unknown')}
        </p>
      )}
      {busy && <p className={`text-xs ${MUTED}`}>{t('agent.ask.sending')}</p>}
      {error && modal === null && <p className={`text-sm ${ERROR_TEXT}`}>{error}</p>}

      {modal === 'deny' && (
        <AskTextModal
          title={t('agent.ask.denyTitle')}
          body={t('agent.ask.denyBody')}
          fieldLabel={t('agent.ask.denyField')}
          action={t('agent.ask.deny')}
          destructive
          busy={answer.isPending}
          error={error}
          onClose={() => setModal(null)}
          onConfirm={(text) => send({ allow: false, message: text })}
        />
      )}
      {modal === 'chat' && (
        <AskTextModal
          title={t('agent.ask.chat')}
          body={t('agent.ask.chatBody')}
          fieldLabel={t('agent.ask.chatField')}
          action={t('agent.ask.send')}
          busy={answer.isPending}
          error={error}
          onClose={() => setModal(null)}
          onConfirm={(text) => send({ chat: true, chat_text: text })}
        />
      )}
      {modal !== null && typeof modal === 'object' && (
        <Modal open onClose={() => setModal(null)} title={t('agent.ask.saveRuleTitle')}>
          <div className="space-y-3">
            <p className="text-sm text-gray-600 dark:text-gray-300">
              {t('agent.ask.saveRuleBody', { label: ask.suggestions?.[modal.saveRule - 1]?.label ?? '' })}
            </p>
            {error && <p className={`text-sm ${ERROR_TEXT}`}>{error}</p>}
            <div className="flex justify-end gap-2">
              <Button type="button" variant="secondary" onClick={() => setModal(null)}>{t('common.cancel')}</Button>
              <Button type="button" disabled={answer.isPending} onClick={() => send(allowBody(ask, modal.saveRule))}>
                {t('agent.ask.saveRuleAction')}
              </Button>
            </div>
          </div>
        </Modal>
      )}
    </div>
  )
}

function PermissionAsk({ ask, busy, onAllow, onDeny }: { ask: Ask; busy: boolean; onAllow: (suggestion: number) => void; onDeny: () => void }): ReactElement {
  const { t } = useTranslation()
  return (
    <div className="flex flex-col gap-2">
      <div className="font-mono text-[13px]">{ask.tool}</div>
      {(ask.input ?? []).map((block, i) => (
        <div key={i} className="flex flex-col gap-1">
          <div className={`text-xs ${MUTED}`}>
            {block.label}
            {block.cut ? ` ${t('agent.ask.cut')}` : ''}
          </div>
          {block.mono ? <pre className={MONO_BLOCK}>{block.text}</pre> : <p className="text-sm">{block.text}</p>}
        </div>
      ))}
      <div className="flex flex-col gap-2">
        <Button size="sm" disabled={busy} onClick={() => onAllow(0)}>{t('agent.ask.allow')}</Button>
        {(ask.suggestions ?? []).map((g, i) => (
          <Button key={i} size="sm" variant="secondary" disabled={busy} onClick={() => onAllow(i + 1)}>
            {g.label}
          </Button>
        ))}
        <Button size="sm" variant="danger" disabled={busy} onClick={onDeny}>{t('agent.ask.deny')}</Button>
      </div>
    </div>
  )
}

function QuestionAsk({ ask, busy, onAnswer, onChat }: { ask: Ask; busy: boolean; onAnswer: (body: AnswerBody) => void; onChat: () => void }): ReactElement {
  const { t } = useTranslation()
  const [draft, setDraft] = useState<AskDraft>(() => emptyDraft(ask))
  const edit = (question: string, fn: (a: QuestionDraft) => QuestionDraft) =>
    setDraft((d) => ({ answers: { ...d.answers, [question]: fn(d.answers[question] ?? emptyAnswer()) } }))
  const over = tooLong(draft)
  const body = answerBody(ask, draft)
  return (
    <div className="flex flex-col gap-3">
      {(ask.questions ?? []).map((question) => {
        const a = draft.answers[question.question] ?? emptyAnswer()
        const options = question.options ?? []
        const previewed = [...a.labels]
          .reverse()
          .map((label) => options.find((o) => o.label === label)?.preview)
          .find((preview) => preview !== undefined && preview !== '')
        return (
          <fieldset key={question.question} disabled={busy} className="flex flex-col gap-2 border-0 p-0">
            <legend className="mb-1 flex items-center gap-2 text-sm">
              <Badge>{question.header}</Badge>
              {question.question}
            </legend>
            {options.map((option) => (
              <label key={option.label} className="flex items-start gap-2">
                <input
                  type={question.multi ? 'checkbox' : 'radio'}
                  name={`${ask.id}\u0000${question.question}`}
                  aria-label={option.label}
                  checked={a.labels.includes(option.label)}
                  onChange={() => edit(question.question, (x) => pickOption(x, option.label, question.multi))}
                  className="mt-1"
                />
                <span className="flex flex-col">
                  <span className="text-sm">{option.label}</span>
                  {option.description !== '' && <span className={`text-xs ${MUTED}`}>{option.description}</span>}
                </span>
              </label>
            ))}
            {previewed !== undefined && <pre className={MONO_BLOCK}>{previewed}</pre>}
            <input
              type="text"
              placeholder={t('agent.ask.other')}
              aria-label={t('agent.ask.otherLabel', { question: question.question })}
              value={a.other}
              onChange={(e) => {
                const other = e.target.value
                edit(question.question, (x) => setOther(x, other, question.multi))
              }}
              className={TEXT_INPUT}
            />
            <input
              type="text"
              placeholder={t('agent.ask.note')}
              aria-label={t('agent.ask.noteLabel', { question: question.question })}
              value={a.note}
              onChange={(e) => {
                const note = e.target.value
                edit(question.question, (x) => ({ ...x, note }))
              }}
              className={TEXT_INPUT}
            />
          </fieldset>
        )
      })}
      {over && <p role="alert" className={`text-xs ${ERROR_TEXT}`}>{t('agent.ask.tooLong')}</p>}
      <div className="flex gap-2">
        <Button size="sm" disabled={busy || body === null || over} onClick={() => body && onAnswer(body)}>
          {t('agent.ask.answer')}
        </Button>
        <Button size="sm" variant="secondary" disabled={busy} onClick={onChat}>{t('agent.ask.chat')}</Button>
      </div>
    </div>
  )
}
```

- [ ] **Step 3: Port NeedsYou**

`web/src/components/agent/NeedsYou.tsx`:

```tsx
// Ported from loom internal/web/ui/src/conversation/NeedsYou.tsx @ e68262ec.
import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { Session } from '@/api/loomTypes'
import { Asks } from './Asks'
import { ATTENTION, MONO_BLOCK } from './styles'

/** NeedsYou is the box over a waiting session's conversation: why it waits and its asks. */
export function NeedsYou({ projectKey, itemNumber, session }: { projectKey: string; itemNumber: number; session: Session }): ReactElement {
  const { t } = useTranslation()
  const asks = session.asks ?? []
  const reason =
    session.wait.reason !== ''
      ? session.wait.reason
      : session.gist
        ? t('agent.needsYou.asks', { gist: session.gist })
        : t('agent.needsYou.title')
  return (
    <section aria-label={t('agent.needsYou.title')} className={`flex flex-col gap-3 rounded-xl border p-3 ${ATTENTION}`}>
      <div className="text-xs font-semibold">{t('agent.needsYou.title')}</div>
      <div className="text-sm">{reason}</div>
      {session.wait.detail !== '' && asks.length === 0 && <pre className={MONO_BLOCK}>{session.wait.detail}</pre>}
      <Asks projectKey={projectKey} itemNumber={itemNumber} asks={asks} />
      {session.remote_url !== '' && (
        <a href={session.remote_url} target="_blank" rel="noopener noreferrer" className="text-sm underline">
          {t('agent.needsYou.openInClaude')}
        </a>
      )}
    </section>
  )
}
```

- [ ] **Step 4: Port ReplyBox**

`web/src/components/agent/ReplyBox.tsx`:

```tsx
// Ported from loom internal/web/ui/src/conversation/ReplyBox.tsx @ e68262ec.
import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { Session } from '@/api/loomTypes'
import { Button } from '@/components/ui/Button'
import { useSendAgentReply } from '@/hooks/useAgentSession'
import { canReply } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'
import { MAX_MESSAGE_BYTES, utf8Length } from '@/utils/loomAsks'
import { ERROR_TEXT, MUTED, TEXT_INPUT } from './styles'

/** ReplyBox sends a reply to the session; Ctrl/Cmd+Enter sends too. */
export function ReplyBox({ projectKey, itemNumber, session }: { projectKey: string; itemNumber: number; session: Session }): ReactElement | null {
  const { t } = useTranslation()
  const [text, setText] = useState('')
  const [error, setError] = useState('')
  const send = useSendAgentReply(projectKey, itemNumber)
  if (!canReply(session)) {
    return session.group === 'paused' ? <p className={`text-xs ${MUTED}`}>{t('agent.reply.paused')}</p> : null
  }
  const reply = text.trim()
  const over = utf8Length(reply) > MAX_MESSAGE_BYTES
  const disabled = reply === '' || over || send.isPending
  function submit() {
    if (disabled) return
    setError('')
    send.mutate(reply, {
      onSuccess: () => setText(''),
      onError: (err) => setError(getLocalizedError(err, t, 'agent.reply.failed')),
    })
  }
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-end gap-2">
        <textarea
          rows={2}
          aria-label={t('agent.reply.label')}
          placeholder={t('agent.reply.placeholder')}
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
              e.preventDefault()
              submit()
            }
          }}
          className={TEXT_INPUT}
        />
        <Button disabled={disabled} onClick={submit}>{t('agent.reply.send')}</Button>
      </div>
      {over && <p role="alert" className={`text-xs ${ERROR_TEXT}`}>{t('agent.reply.tooLong')}</p>}
      {error && <p className={`text-sm ${ERROR_TEXT}`}>{error}</p>}
    </div>
  )
}
```

- [ ] **Step 5: Typecheck and lint**

Run: `loom job run -d "web typecheck+lint" -- nix develop -c sh -c 'cd web && npm run typecheck && npx eslint src/components/agent/'`
Expected: exit 0.

- [ ] **Step 6: Commit**

```bash
git add web/src/components/agent/AskTextModal.tsx web/src/components/agent/Asks.tsx web/src/components/agent/NeedsYou.tsx web/src/components/agent/ReplyBox.tsx
git commit -m "Port loom's asks, needs-you box and reply box" -- web/src/components/agent/AskTextModal.tsx web/src/components/agent/Asks.tsx web/src/components/agent/NeedsYou.tsx web/src/components/agent/ReplyBox.tsx
```

---

### Task 10: Conversation, status badge, start dialog, header button and Agent tab

**Files:**
- Create: `web/src/components/agent/AgentConversation.tsx` (port of loom `panels/turns/Conversation.tsx`)
- Create: `web/src/components/agent/AgentStatusBadge.tsx`
- Create: `web/src/components/agent/StartAgentModal.tsx`
- Create: `web/src/components/agent/AgentButton.tsx`
- Create: `web/src/components/agent/AgentTab.tsx`

What changes in the conversation from loom: loom scrolls a shared page pane and keeps scroll per session in its cache; Weaver gives the conversation its own scroll box (`max-h-[60vh]`) and anchors it the same way — the newest page and a refresh (for a reader at the bottom) scroll to the bottom, an earlier page keeps the reader's distance from the bottom. "Seen" tracking is dropped.

- [ ] **Step 1: AgentConversation**

`web/src/components/agent/AgentConversation.tsx`:

```tsx
// Ported from loom internal/web/ui/src/panels/turns/Conversation.tsx @ e68262ec.
import { useEffect, useLayoutEffect, useRef, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { Session } from '@/api/loomTypes'
import { Button } from '@/components/ui/Button'
import { useAgentTurns } from '@/hooks/useAgentSession'
import { getLocalizedError } from '@/utils/apiError'
import type { HeldTurns } from '@/utils/loomTurns'
import { NeedsYou } from './NeedsYou'
import { ReplyBox } from './ReplyBox'
import { TurnList } from './TurnList'
import { ERROR_TEXT, MUTED } from './styles'

// A reader this close to the bottom (px) follows a refreshed conversation down.
const BOTTOM_MARGIN = 48

interface Metrics {
  atBottom: boolean
  fromBottom: number
}

function measure(el: HTMLElement): Metrics {
  return {
    atBottom: el.scrollTop + el.clientHeight >= el.scrollHeight - BOTTOM_MARGIN,
    fromBottom: el.scrollHeight - el.scrollTop,
  }
}

/** The conversation of a live session: its turns, the needs-you box and the reply box. Key it by the loom session ID. */
export function AgentConversation({ projectKey, itemNumber, session }: { projectKey: string; itemNumber: number; session: Session }): ReactElement {
  const { t } = useTranslation()
  const working = session.status === 'Running'
  const { held, landed, error, load } = useAgentTurns(projectKey, itemNumber, working)

  // A change of status or last message reads the newest turn again (never on mount).
  const signature = `${session.status}\n${session.last_message}`
  const seenSignature = useRef(signature)
  useEffect(() => {
    if (signature === seenSignature.current) return
    seenSignature.current = signature
    if (held !== undefined) load('refresh')
  }, [signature, held, load])

  const pane = useRef<HTMLDivElement>(null)
  const metrics = useRef<Metrics>({ atBottom: true, fromBottom: 0 })
  const anchored = useRef<HeldTurns | undefined>(undefined)
  useLayoutEffect(() => {
    const el = pane.current
    if (el === null || held === anchored.current) return
    anchored.current = held
    if (landed === 'newest' || (landed === 'refresh' && metrics.current.atBottom)) {
      el.scrollTop = el.scrollHeight
    } else if (landed === 'earlier') {
      el.scrollTop = el.scrollHeight - metrics.current.fromBottom
    }
    metrics.current = measure(el)
  }, [held, landed])

  return (
    <section className="flex flex-col gap-3">
      <div
        ref={pane}
        onScroll={() => {
          if (pane.current !== null) metrics.current = measure(pane.current)
        }}
        className="max-h-[60vh] overflow-y-auto pr-1"
      >
        {held !== undefined && held.skipped > 0 && <p className={`text-xs ${MUTED}`}>{t('agent.turns.skipped')}</p>}
        {held !== undefined && held.earlier !== null && (
          <Button variant="ghost" size="sm" onClick={() => load('earlier')}>{t('agent.turns.earlier')}</Button>
        )}
        {held === undefined &&
          (error != null ? (
            <div className="space-y-2">
              <p className={`text-sm ${ERROR_TEXT}`}>{getLocalizedError(error, t, 'agent.turns.loadFailed')}</p>
              <Button variant="secondary" size="sm" onClick={() => load('newest')}>{t('agent.turns.retry')}</Button>
            </div>
          ) : (
            <p className={`text-sm ${MUTED}`}>{t('agent.turns.loading')}</p>
          ))}
        {held !== undefined && held.turns.length === 0 && <p className={`text-sm ${MUTED}`}>{t('agent.turns.empty')}</p>}
        <TurnList turns={held?.turns ?? []} live={working} remote={session.remote_url} />
        {held !== undefined && error != null && (
          <p className={`text-xs ${MUTED}`}>
            {t('agent.turns.refreshFailed')}{' '}
            <Button variant="ghost" size="sm" onClick={() => load('refresh')}>{t('agent.turns.retry')}</Button>
          </p>
        )}
      </div>
      {session.group === 'needs_you' && <NeedsYou projectKey={projectKey} itemNumber={itemNumber} session={session} />}
      <ReplyBox projectKey={projectKey} itemNumber={itemNumber} session={session} />
    </section>
  )
}
```

- [ ] **Step 2: AgentStatusBadge**

`web/src/components/agent/AgentStatusBadge.tsx`:

```tsx
import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { AgentSession } from '@/api/agentSessions'
import { Badge } from '@/components/ui/Badge'
import { AGENT_BADGE_COLOR, agentBadge } from '@/utils/agentSession'

export function AgentStatusBadge({ session }: { session: AgentSession }): ReactElement {
  const { t } = useTranslation()
  const badge = agentBadge(session)
  return <Badge color={AGENT_BADGE_COLOR[badge]}>{t(`agent.status.${badge}`)}</Badge>
}
```

- [ ] **Step 3: StartAgentModal**

`web/src/components/agent/StartAgentModal.tsx`:

```tsx
import { useState, type FormEvent, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Modal } from '@/components/ui/Modal'
import { Button } from '@/components/ui/Button'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { useItemRepos } from '@/hooks/useRepositories'
import { useStartAgentSession } from '@/hooks/useAgentSession'
import { agentRepoChoices } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'
import { ERROR_TEXT, MUTED, TEXT_INPUT } from './styles'

interface StartAgentModalProps {
  projectKey: string
  itemNumber: number
  displayId: string
  onClose: () => void
  onStarted: () => void
}

export function StartAgentModal({ projectKey, itemNumber, displayId, onClose, onStarted }: StartAgentModalProps): ReactElement {
  const { t } = useTranslation()
  const { data: repos, isLoading } = useItemRepos(projectKey, itemNumber)
  const choices = agentRepoChoices(repos ?? [])
  const [repoId, setRepoId] = useState('')
  const selected = repoId || choices.preselect
  const [instructions, setInstructions] = useState('')
  const [error, setError] = useState('')
  const start = useStartAgentSession(projectKey, itemNumber)

  function submit(e: FormEvent) {
    e.preventDefault()
    setError('')
    start.mutate(
      { source_repository_id: selected || undefined, instructions: instructions.trim() || undefined },
      { onSuccess: onStarted, onError: (err) => setError(getLocalizedError(err, t, 'agent.startFailed')) },
    )
  }

  return (
    <Modal open onClose={onClose} title={t('agent.startTitle', { displayId })}>
      <form onSubmit={submit} className="space-y-4">
        {isLoading ? (
          <Spinner />
        ) : choices.usable.length === 0 ? (
          <p className={`text-sm ${MUTED}`}>{t('agent.noRepositories')}</p>
        ) : (
          <Select label={t('agent.repository')} value={selected} onChange={(e) => setRepoId(e.target.value)} required>
            {choices.preselect === '' && <option value="" disabled>{t('agent.repository')}</option>}
            {choices.usable.map((r) => (
              <option key={r.id} value={r.id}>{r.full_name ?? r.name}</option>
            ))}
            {choices.unusable.map((r) => (
              <option key={r.id} value={r.id} disabled>{t('agent.repositoryNoWorkspace', { name: r.full_name ?? r.name })}</option>
            ))}
          </Select>
        )}
        <div className="space-y-1">
          <label htmlFor="agent-instructions" className="block text-sm font-medium text-gray-700 dark:text-gray-300">
            {t('agent.instructions')}
          </label>
          <textarea id="agent-instructions" rows={4} value={instructions} onChange={(e) => setInstructions(e.target.value)} className={TEXT_INPUT} />
          <p className={`text-xs ${MUTED}`}>{t('agent.instructionsHint')}</p>
        </div>
        {error && <p className={`text-sm ${ERROR_TEXT}`}>{error}</p>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" disabled={start.isPending || selected === ''}>
            {start.isPending ? t('agent.starting') : t('agent.start')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
```

- [ ] **Step 4: AgentButton**

`web/src/components/agent/AgentButton.tsx`:

```tsx
import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Bot } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Tooltip } from '@/components/ui/Tooltip'
import { useAgentSession, useLoomSettings } from '@/hooks/useAgentSession'
import { isLive } from '@/utils/agentSession'
import { AgentStatusBadge } from './AgentStatusBadge'
import { StartAgentModal } from './StartAgentModal'

interface AgentButtonProps {
  projectKey: string
  itemNumber: number
  displayId: string
  /** The user may start a session (project owner, admin or member). */
  canStart: boolean
  /** Opens the item's Agent tab. */
  onOpen: () => void
}

/** The header's agent control: Start agent, or a live session's status badge. */
export function AgentButton({ projectKey, itemNumber, displayId, canStart, onOpen }: AgentButtonProps): ReactElement | null {
  const { t } = useTranslation()
  const { enabled } = useLoomSettings()
  const { data: view } = useAgentSession(projectKey, itemNumber, { enabled, tabOpen: false })
  const [starting, setStarting] = useState(false)
  if (!enabled) return null
  const session = view?.session
  if (session && isLive(session)) {
    return (
      <Tooltip content={t('agent.statusTooltip')}>
        <button type="button" onClick={onOpen} className="inline-flex items-center">
          <AgentStatusBadge session={session} />
        </button>
      </Tooltip>
    )
  }
  if (!canStart) return null
  return (
    <>
      <Button size="sm" variant="secondary" onClick={() => setStarting(true)}>
        <Bot className="mr-1 h-4 w-4" />
        {t('agent.start')}
      </Button>
      {starting && (
        <StartAgentModal
          projectKey={projectKey}
          itemNumber={itemNumber}
          displayId={displayId}
          onClose={() => setStarting(false)}
          onStarted={() => {
            setStarting(false)
            onOpen()
          }}
        />
      )}
    </>
  )
}
```

- [ ] **Step 5: AgentTab**

`web/src/components/agent/AgentTab.tsx`:

```tsx
import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { ExternalLink } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { useAgentSession, useLoomSettings } from '@/hooks/useAgentSession'
import { isLive, loomSessionUrl } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'
import { AgentConversation } from './AgentConversation'
import { AgentStatusBadge } from './AgentStatusBadge'
import { StartAgentModal } from './StartAgentModal'
import { ATTENTION, ERROR_TEXT, MUTED } from './styles'

interface AgentTabProps {
  projectKey: string
  itemNumber: number
  displayId: string
  canStart: boolean
}

/** The work item's Agent tab: the session's state, conversation, asks and reply box. */
export function AgentTab({ projectKey, itemNumber, displayId, canStart }: AgentTabProps): ReactElement {
  const { t } = useTranslation()
  const { enabled, webUrl } = useLoomSettings()
  const { data: view, isLoading, error } = useAgentSession(projectKey, itemNumber, { enabled, tabOpen: true })
  const [starting, setStarting] = useState(false)

  const startModal = starting && (
    <StartAgentModal
      projectKey={projectKey}
      itemNumber={itemNumber}
      displayId={displayId}
      onClose={() => setStarting(false)}
      onStarted={() => setStarting(false)}
    />
  )

  if (isLoading) return <Spinner />
  if (error) return <p className={`text-sm ${ERROR_TEXT}`}>{getLocalizedError(error, t, 'agent.loadFailed')}</p>

  if (!view) {
    return (
      <div className="space-y-3 py-6 text-center">
        <p className={`text-sm ${MUTED}`}>{t('agent.empty')}</p>
        {canStart && <Button onClick={() => setStarting(true)}>{t('agent.start')}</Button>}
        {startModal}
      </div>
    )
  }

  const { session, loom } = view
  const live = isLive(session)
  const link = loomSessionUrl(webUrl, session.loom_session_id)
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <AgentStatusBadge session={session} />
        <span className="text-sm font-medium text-gray-900 dark:text-gray-100">{session.title}</span>
        {loom?.branch && <span className={`font-mono text-xs ${MUTED}`}>{t('agent.branch', { branch: loom.branch })}</span>}
        {link && (
          <a href={link} target="_blank" rel="noopener noreferrer" className="ml-auto inline-flex items-center gap-1 text-sm text-indigo-600 dark:text-indigo-400 hover:underline">
            {t('agent.openInLoom')}
            <ExternalLink className="h-3.5 w-3.5" />
          </a>
        )}
      </div>
      {live && view.loom_error && (
        <p className={`rounded-md border p-2 text-sm ${ATTENTION}`}>
          {t('agent.loomError', { reason: t(`errors.${view.loom_error}`) })}
        </p>
      )}
      {!live ? (
        <div className="space-y-3">
          <p className={`text-sm ${MUTED}`}>{t('agent.ended')}</p>
          {canStart && <Button onClick={() => setStarting(true)}>{t('agent.startAgain')}</Button>}
        </div>
      ) : loom ? (
        <AgentConversation key={loom.id} projectKey={projectKey} itemNumber={itemNumber} session={loom} />
      ) : (
        !view.loom_error && <p className={`text-sm ${MUTED}`}>{t('agent.waitingForLoom')}</p>
      )}
      {startModal}
    </div>
  )
}
```

- [ ] **Step 6: Typecheck and lint**

Run: `loom job run -d "web typecheck+lint" -- nix develop -c sh -c 'cd web && npm run typecheck && npx eslint src/components/agent/'`
Expected: exit 0. If `Spinner` requires a prop, pass what its other callers pass (`grep -rn "<Spinner" web/src | head -3`).

- [ ] **Step 7: Commit**

```bash
git add web/src/components/agent/AgentConversation.tsx web/src/components/agent/AgentStatusBadge.tsx web/src/components/agent/StartAgentModal.tsx web/src/components/agent/AgentButton.tsx web/src/components/agent/AgentTab.tsx
git commit -m "Add the agent conversation, start dialog, header button and Agent tab" -- web/src/components/agent/AgentConversation.tsx web/src/components/agent/AgentStatusBadge.tsx web/src/components/agent/StartAgentModal.tsx web/src/components/agent/AgentButton.tsx web/src/components/agent/AgentTab.tsx
```

---

### Task 11: The item page

**Files:**
- Modify: `web/src/pages/WorkItemDetailPage.tsx` (`type Tab` line 45; the `initialTab` list ~line 114; `tabs` ~line 289; mobile header cluster ~line 324; desktop header cluster ~line 420; tab bodies ~line 623)

- [ ] **Step 1: Wire it in**

1. Imports — add:

```tsx
import { AgentButton } from '@/components/agent/AgentButton'
import { AgentTab } from '@/components/agent/AgentTab'
import { useLoomSettings } from '@/hooks/useAgentSession'
```

2. `type Tab` — add `| 'agent'`.

3. After `const readOnly = !canEdit`, add:

```tsx
  const { enabled: loomEnabled } = useLoomSettings()
```

4. In the `useState<Tab>(…)` initialiser, add `'agent'` to the list of accepted `initialTab` values.

5. In `const tabs`, after the `repositories` entry, add:

```tsx
    ...(loomEnabled ? [{ key: 'agent' as Tab, label: t('tabs.agent') }] : []),
```

6. Mobile header (`<span className="lg:hidden ml-auto flex items-center gap-1">`), before the `InboxButton` line:

```tsx
          {item && <AgentButton projectKey={projectKey ?? ''} itemNumber={itemNumber} displayId={currentDisplayId} canStart={canEdit} onOpen={() => setActiveTab('agent')} />}
```

7. Desktop header (`<span className="hidden lg:inline-flex items-center gap-1">`), before its `InboxButton` line:

```tsx
                <AgentButton projectKey={projectKey ?? ''} itemNumber={itemNumber} displayId={currentDisplayId} canStart={canEdit} onOpen={() => setActiveTab('agent')} />
```

8. Tab bodies, after the `repositories` line:

```tsx
            {activeTab === 'agent' && loomEnabled && <AgentTab projectKey={projectKey ?? ''} itemNumber={itemNumber} displayId={currentDisplayId} canStart={canEdit} />}
```

(`canEdit` is false for viewers: they see the badge and the conversation but no Start button, and the API refuses their sends and answers with 403, which the reply box and the asks show inline.)

- [ ] **Step 2: Typecheck and lint**

Run: `loom job run -d "web typecheck+lint" -- nix develop -c sh -c 'cd web && npm run typecheck && npx eslint src/pages/WorkItemDetailPage.tsx'`
Expected: exit 0.

- [ ] **Step 3: Commit**

```bash
git add web/src/pages/WorkItemDetailPage.tsx
git commit -m "Show the agent button and Agent tab on work items" -- web/src/pages/WorkItemDetailPage.tsx
```

---

### Task 12: Repository settings — the Loom workspace select

**Files:**
- Modify: `web/src/components/repositories/RepositoryFormModal.tsx`
- Modify: `web/src/components/repositories/RepositoryCatalog.tsx`

- [ ] **Step 1: The form**

In `RepositoryFormModal.tsx`:

- import `{ Select } from '@/components/ui/Select'` and `type { LoomWorkspace } from '@/api/agentSessions'`;
- add to `RepositoryFormModalProps`:

```tsx
  /** Loom's workspaces, when the select should show (loom enabled, a manager, editing); undefined hides it. */
  loomWorkspaces?: LoomWorkspace[]
  /** Loom's workspaces could not be loaded. */
  loomWorkspacesError?: boolean
```

- destructure the two props; add state `const [loomWorkspace, setLoomWorkspace] = useState(repo?.loom_workspace ?? '')`;
- in `handleSubmit`'s update branch, before `onUpdate(input)`:

```tsx
    if (loomWorkspaces !== undefined && loomWorkspace !== (repo.loom_workspace ?? '')) {
      input.loom_workspace = loomWorkspace === '' ? null : loomWorkspace
    }
```

- after the token block (before `{error && …}`):

```tsx
        {repo && loomWorkspaces !== undefined && (
          <div className="space-y-1">
            <Select label={t('repositories.loomWorkspace')} value={loomWorkspace} onChange={(e) => setLoomWorkspace(e.target.value)}>
              <option value="">{t('repositories.loomWorkspaceNone')}</option>
              {loomWorkspace !== '' && !loomWorkspaces.some((w) => w.name === loomWorkspace) && (
                <option value={loomWorkspace}>{loomWorkspace}</option>
              )}
              {loomWorkspaces.map((w) => (
                <option key={w.name} value={w.name}>
                  {w.label && w.label !== w.name ? `${w.label} (${w.name})` : w.name}
                </option>
              ))}
            </Select>
            <p className="text-xs text-gray-500 dark:text-gray-400">
              {loomWorkspacesError ? t('repositories.loomWorkspaceUnavailable') : t('repositories.loomWorkspaceHint')}
            </p>
          </div>
        )}
```

(The extra option keeps a mapped workspace visible when loom no longer lists it, so saving the form doesn't silently unmap it.)

- [ ] **Step 2: The catalog**

In `RepositoryCatalog.tsx`, import `{ useLoomSettings, useLoomWorkspaces } from '@/hooks/useAgentSession'`; after the `formOpen` state declaration add:

```tsx
  const { enabled: loomEnabled } = useLoomSettings()
  const showLoom = loomEnabled && canManage
  const loomWorkspaces = useLoomWorkspaces(slug, showLoom && formOpen)
```

and pass to `<RepositoryFormModal …>`:

```tsx
          loomWorkspaces={showLoom ? (loomWorkspaces.data ?? []) : undefined}
          loomWorkspacesError={loomWorkspaces.isError}
```

- [ ] **Step 3: Typecheck and lint**

Run: `loom job run -d "web typecheck+lint" -- nix develop -c sh -c 'cd web && npm run typecheck && npx eslint src/components/repositories/'`
Expected: exit 0.

- [ ] **Step 4: Commit**

```bash
git add web/src/components/repositories/RepositoryFormModal.tsx web/src/components/repositories/RepositoryCatalog.tsx
git commit -m "Map repositories to loom workspaces in repository settings" -- web/src/components/repositories/RepositoryFormModal.tsx web/src/components/repositories/RepositoryCatalog.tsx
```

---

### Task 13: The admin Loom card

**Files:**
- Create: `web/src/components/loom/LoomCard.tsx`
- Modify: `web/src/pages/SystemIntegrationsPage.tsx` (after `<GitHubAppCard />`, line 266)

- [ ] **Step 1: The card**

`web/src/components/loom/LoomCard.tsx`:

```tsx
import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/Badge'
import { Spinner } from '@/components/ui/Spinner'
import { useLoomStatus } from '@/hooks/useAgentSession'
import { getLocalizedError } from '@/utils/apiError'

/** System Settings → Integrations: whether loom is configured and reachable, and the agent user. */
export function LoomCard(): ReactElement {
  const { t } = useTranslation()
  const { data: st, isLoading, error } = useLoomStatus()
  return (
    <section className="rounded-lg border border-gray-200 dark:border-gray-700 p-6 space-y-3" aria-labelledby="loom-title">
      <div>
        <h3 id="loom-title" className="text-base font-semibold text-gray-900 dark:text-gray-100">{t('loom.title')}</h3>
        <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('loom.description')}</p>
      </div>
      {isLoading ? (
        <Spinner />
      ) : error ? (
        <p className="text-sm text-red-600 dark:text-red-400">{getLocalizedError(error, t, 'loom.loadFailed')}</p>
      ) : !st?.configured ? (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('loom.notConfigured')}</p>
      ) : (
        <dl className="grid grid-cols-[auto_1fr] items-center gap-x-4 gap-y-2 text-sm">
          <dt className="text-gray-500 dark:text-gray-400">{t('loom.title')}</dt>
          <dd className="flex items-center gap-2">
            {st.reachable ? <Badge color="green">{t('loom.reachable')}</Badge> : <Badge color="red">{t('loom.unreachable')}</Badge>}
            {st.error && <span className="text-xs text-gray-500 dark:text-gray-400">{t(`errors.${st.error}`)}</span>}
          </dd>
          <dt className="text-gray-500 dark:text-gray-400">{t('loom.agentUser')}</dt>
          <dd className="flex items-center gap-2">
            <span className="font-mono text-xs text-gray-700 dark:text-gray-300">{st.agent_user.email}</span>
            {!st.agent_user.found ? (
              <Badge color="red">{t('loom.agentUserMissing')}</Badge>
            ) : st.agent_user.active ? (
              <Badge color="green">{t('loom.agentUserActive')}</Badge>
            ) : (
              <Badge color="yellow">{t('loom.agentUserInactive')}</Badge>
            )}
          </dd>
        </dl>
      )}
    </section>
  )
}
```

- [ ] **Step 2: Place it**

In `web/src/pages/SystemIntegrationsPage.tsx`, import `{ LoomCard } from '@/components/loom/LoomCard'` and render `<LoomCard />` right after `<GitHubAppCard />`.

- [ ] **Step 3: Typecheck and lint**

Run: `loom job run -d "web typecheck+lint" -- nix develop -c sh -c 'cd web && npm run typecheck && npx eslint src/components/loom/ src/pages/SystemIntegrationsPage.tsx'`
Expected: exit 0.

- [ ] **Step 4: Commit**

```bash
git add web/src/components/loom/LoomCard.tsx web/src/pages/SystemIntegrationsPage.tsx
git commit -m "Show the loom integration's health to system admins" -- web/src/components/loom/LoomCard.tsx web/src/pages/SystemIntegrationsPage.tsx
```

---

### Task 14: Full verification

- [ ] **Step 1: Lint the whole frontend**

Run: `loom job run -d "web lint" -- nix develop -c sh -c 'cd web && npm run lint'`
Expected: exit 0. Fix findings in this plan's files; report findings in untouched files without changing them.

- [ ] **Step 2: Run the repo's test target**

Run: `loom job run -d "make test" -- nix develop -c make test`
Expected: PASS — Go tests, MCP tests, Vitest (the three new util suites and `i18n completeness`), `tsc -b && vite build`, `lint-docs`, `lint-ci`.

- [ ] **Step 3: Look at it (optional, needs a dev stack)**

With this worktree's dev stack up (`docs/claude/worktree-dev-stack.md`) and `LOOM_*` unset, the item page shows no agent button and no Agent tab, and System Settings → Integrations shows the Loom card as "Not configured". Plan 3's E2E run covers the configured flow against a loom stub.

## After this plan

Plan 3: the E2E loom stub (`test/e2e/stubs/loom/server.mjs`) and the E2E flow from spec section 10, `docs/ARCHITECTURE.md`'s Loom integration section, and README setup — including that a loom integration token reaches only the sessions it created, so rotate it by revoking and re-adding the **same name**.
