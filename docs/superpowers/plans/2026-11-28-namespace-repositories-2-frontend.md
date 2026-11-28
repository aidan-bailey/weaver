# Namespace Source Repositories, Part 2: Frontend Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add the web UI for source repositories. It has four parts:
- **Catalog management:** a Namespace Settings tab, plus a System Settings page for the default namespace.
- **Project assignment:** a Project Settings tab.
- **Work items:** a work item "Repositories" tab, a repo picker in the create form, and a Repository list filter.
- **Activity log** entries.

**Architecture:**
- `web/src/api/repositories.ts` holds the API client and types. `web/src/hooks/useRepositories.ts` holds the TanStack Query hooks.
- A client-free `web/src/utils/sourceRepo.ts` holds the pure logic, which is unit-tested.
- Shared components live in `web/src/components/repositories/`. `RepositoryCatalog` is used by both the Namespace Settings tab and the System Settings page.

**Tech Stack:** React, TypeScript, TanStack Query v5 (5.90), i18next (flat keys), Tailwind, lucide-react 0.574, Vitest (no DOM).

**Prerequisite:** Part 1 (`2026-11-28-namespace-repositories-1-backend.md`) is merged in this branch. Its "Contract" section defines every endpoint and JSON shape used here.

---

## Repo rules that apply to every task (from `web/CLAUDE.md`)

- Every UI string goes in `web/src/i18n/en.json` **and** all 8 other locales (`ar de es fr ja ko pt zh`). Read strings with `const { t } = useTranslation()`. Build arrays of display strings inside the component body.
- Show API errors with `getLocalizedError(err, t, 'fallback.key')`, never `error.message`.
- Confirm destructive actions with `<Modal>`, never `window.confirm()`. Show success as an inline green `<Check>` cleared after about 2 s, never a toast.
- Never use the native `title` attribute for a tooltip. Use the `relative group/<name>` + absolute `<span>` pattern.
- Only `make` targets put the pinned Node on `PATH`. Run npm as `cd web && mise exec -- npm …`.
- Unit-test only pure modules (`*.test.ts`, no DOM). A tested module must not import `@/api/client` at runtime (`import type` is fine). UI behaviour is covered by Part 3's E2E spec.
- Every new page needs a sidebar builder entry (the command palette reads the builders). Guide: `docs/claude/adding-a-page.md`. Read it before Task 6.
- Never add a `Co-Authored-By` trailer. Commits have no `[KEY-N]` prefix (no work item ID was given).

## File map

| File | Responsibility |
|---|---|
| `web/src/i18n/*.json`, `web/src/i18n/i18n.test.ts` | strings (+ `SAME_VALUE_ALLOWED` where a translation legitimately equals English) |
| `web/src/api/repositories.ts` | types and API calls |
| `web/src/utils/sourceRepo.ts` (+ `.test.ts`) | pure helpers: polling decision, error key, picker options, safe href, host |
| `web/src/hooks/useRepositories.ts` | query and mutation hooks, cache keys |
| `web/src/components/repositories/RepoIconButton.tsx` | icon button with the house tooltip |
| `web/src/components/repositories/SyncStatusBadge.tsx` | sync status + translated error |
| `web/src/components/repositories/RepositorySummary.tsx` | one repo's name, badges and metadata line |
| `web/src/components/repositories/RepositoryFormModal.tsx` | add/edit modal (URL, name, token) |
| `web/src/components/repositories/RepositoryCatalog.tsx` | catalog manager for one namespace |
| `web/src/components/repositories/ProjectRepositoriesTab.tsx` | Project Settings tab |
| `web/src/components/workitems/RepositoryList.tsx` | work item tab |
| `web/src/pages/SystemRepositoriesPage.tsx` | System Settings page (default namespace) |
| `web/src/pages/NamespaceSettingsPage.tsx`, `ProjectSettingsPage.tsx`, `WorkItemDetailPage.tsx`, `SystemSettingsPage.tsx`, `WorkItemListPage.tsx` | wiring |
| `web/src/utils/sidebarNav.ts`, `web/src/utils/navigationCatalog.test.ts` | System Settings nav entry |
| `web/src/api/workitems.ts`, `web/src/api/savedSearches.ts` | `repository_ids`, `repositories` filter |
| `web/src/components/workitems/WorkItemFilters.tsx`, `WorkItemForm.tsx`, `CreateWorkItemModal.tsx`, `ActivityTimeline.tsx` | filter, form field, timeline label |
| `test/e2e/tests/projects/settings-tabs.spec.ts` | the tab list now includes Repositories |

---

### Task 1: Strings in all locales

**Files:**
- Modify: `web/src/i18n/en.json`, `ar.json`, `de.json`, `es.json`, `fr.json`, `ja.json`, `ko.json`, `pt.json`, `zh.json`
- Modify (only if needed, see Step 3): `web/src/i18n/i18n.test.ts` (`SAME_VALUE_ALLOWED`)

- [ ] **Step 1: Add the English keys.** `en.json` is flat (dotted keys). Insert each line next to its group: tab labels beside the existing `*.tab.*` keys, errors beside `errors.namespace_slug_in_use`, `activity.*` in the activity block (about lines 491-517), `workitems.filters.*` beside `workitems.filters.noMilestone`, `admin.sidebar.repositories` beside `admin.sidebar.integrations`. The new `repositories.*` group goes as one block after the `relations.*` block.

```json
  "namespaces.tab.repositories": "Repositories",
  "projects.settings.tab.repositories": "Repositories",
  "tabs.repositories": "Repositories",
  "admin.sidebar.repositories": "Repositories",

  "errors.repo_url_invalid": "Enter an https, http or ssh repository URL, such as https://github.com/owner/repo.",
  "errors.repo_url_in_use": "{{url}} is already registered in this namespace.",
  "errors.repo_not_in_namespace": "That repository belongs to a different namespace.",
  "errors.repo_not_assigned_to_project": "That repository is not assigned to this project.",
  "errors.repo_token_unsupported": "Access tokens are only supported for GitHub repositories.",
  "errors.repo_sync_unsupported": "Metadata can only be fetched for GitHub repositories.",
  "errors.repo_not_found": "Repository not found. If it is private, add an access token.",
  "errors.repo_auth_failed": "The access token was rejected.",
  "errors.repo_rate_limited": "GitHub's rate limit was reached. Weaver will retry later.",
  "errors.repo_fetch_failed": "Could not reach the provider. Weaver will retry later.",

  "activity.linkedRepository": "linked repository",
  "activity.unlinkedRepository": "unlinked repository",

  "workitems.filters.allRepositories": "Repository",
  "workitems.filters.noRepository": "No repository",

  "repositories.title": "Repositories",
  "repositories.catalogDescription": "Source repositories that projects in this namespace can link work items to.",
  "repositories.systemDescription": "Source repositories for the default namespace. Projects choose which of these they use in Project Settings.",
  "repositories.add": "Add repository",
  "repositories.edit": "Edit repository",
  "repositories.empty": "No repositories yet.",
  "repositories.url": "Repository URL",
  "repositories.urlPlaceholder": "https://github.com/owner/repo",
  "repositories.name": "Name",
  "repositories.namePlaceholder": "Defaults to owner/repo",
  "repositories.token": "Access token",
  "repositories.tokenHint": "Optional, GitHub only. Needed for private repositories. Stored encrypted and never shown again.",
  "repositories.tokenKeep": "Leave blank to keep the current token",
  "repositories.clearToken": "Remove the stored token",
  "repositories.hasToken": "Access token stored",
  "repositories.refresh": "Refresh metadata",
  "repositories.delete": "Delete repository",
  "repositories.deleteConfirm": "Delete {{name}}? Work items linked to it will no longer show the link.",
  "repositories.saveFailed": "Could not save the repository.",
  "repositories.lastSynced": "Synced {{time}}",
  "repositories.archived": "Archived",
  "repositories.stars": "{{n}} stars",
  "repositories.visibility.public": "Public",
  "repositories.visibility.private": "Private",
  "repositories.visibility.internal": "Internal",
  "repositories.sync.pending": "Waiting for sync",
  "repositories.sync.ok": "Synced",
  "repositories.sync.error": "Sync failed",
  "repositories.sync.unsupported": "No metadata",
  "repositories.projectDescription": "Repositories this project's work items can link to, chosen from the namespace catalog.",
  "repositories.projectEmpty": "No repositories are assigned to this project.",
  "repositories.assign": "Assign",
  "repositories.assignLabel": "Repository to assign",
  "repositories.selectPlaceholder": "Select a repository",
  "repositories.noneAvailable": "Every repository in the catalog is already assigned.",
  "repositories.unassign": "Unassign",
  "repositories.assignFailed": "Could not update the project's repositories.",
  "repositories.itemEmpty": "No linked repositories.",
  "repositories.link": "Link",
  "repositories.linkLabel": "Repository to link",
  "repositories.linkFailed": "Could not update the linked repositories.",
  "repositories.notAssigned": "Not assigned to this project",
  "repositories.noProjectRepos": "No repositories are assigned to this project. Project admins can assign them in Project Settings.",
  "repositories.formField": "Repositories",
  "repositories.formPlaceholder": "Select repositories",
```

Keep valid JSON: every line ends with a comma except the file's last entry, and blank lines inside the object are allowed.

- [ ] **Step 2: Add the same keys to each other locale** (`ar de es fr ja ko pt zh`), with real translations in that language. Keep `{{url}}`, `{{name}}`, `{{time}}` and `{{n}}` exactly. Keep `https://github.com/owner/repo` and the brand name `GitHub` untranslated inside the values. Keys are flat and order does not matter; put them in the same groups as in `en.json`.

- [ ] **Step 3: Run the completeness suite**

Run: `cd web && mise exec -- npm ci && mise exec -- npx vitest run src/i18n/i18n.test.ts`
Expected: PASS.

If `has no untranslated values (same as English)` fails for a key whose correct translation is the English text, add that key to `SAME_VALUE_ALLOWED` in `web/src/i18n/i18n.test.ts`. The expected case is `repositories.urlPlaceholder`, which is the same URL in every locale. Never add a key just to skip translating it.

- [ ] **Step 4: Commit**

```bash
git add web/src/i18n/
git commit -m "Add source repository strings"
```

---

### Task 2: API client and pure helpers

**Files:**
- Create: `web/src/api/repositories.ts`
- Create: `web/src/utils/sourceRepo.ts`
- Create: `web/src/utils/sourceRepo.test.ts`

- [ ] **Step 1: Create `web/src/api/repositories.ts`**

```ts
import { api, nsPrefix } from './client'

interface DataResponse<T> {
  data: T
}

export type RepoProvider = 'github' | 'generic'
export type RepoSyncStatus = 'pending' | 'ok' | 'error' | 'unsupported'
export type RepoVisibility = 'public' | 'private' | 'internal'

/** A repository in a namespace's catalog. The token itself is never sent. */
export interface SourceRepo {
  id: string
  namespace_id: string
  name: string
  url: string
  provider: RepoProvider
  has_token: boolean
  full_name: string | null
  description: string | null
  default_branch: string | null
  visibility: RepoVisibility | null
  archived: boolean | null
  stars: number | null
  sync_status: RepoSyncStatus
  /** An error key (translate as `errors.<key>`), set when sync_status is 'error'. */
  sync_error: string | null
  last_synced_at: string | null
  created_at: string
  updated_at: string
}

/** A repository linked to a work item. */
export interface WorkItemRepo extends SourceRepo {
  /** False once the repository is unassigned from the item's project. */
  assigned: boolean
  linked_by: string
  linked_at: string
}

export interface CreateRepoInput {
  url: string
  name?: string
  token?: string
}

/** Omitted fields are unchanged; `token: ''` removes the stored token. */
export interface UpdateRepoInput {
  name?: string
  token?: string
}

// --- Namespace catalog ---

export async function listNamespaceRepos(slug: string, includeArchived = false) {
  const res = await api.get<DataResponse<SourceRepo[]>>(`/namespaces/${slug}/repositories`, {
    params: includeArchived ? { include_archived: 'true' } : undefined,
  })
  return res.data.data ?? []
}

export async function createNamespaceRepo(slug: string, input: CreateRepoInput) {
  const res = await api.post<DataResponse<SourceRepo>>(`/namespaces/${slug}/repositories`, input)
  return res.data.data
}

export async function updateNamespaceRepo(slug: string, repoId: string, input: UpdateRepoInput) {
  const res = await api.patch<DataResponse<SourceRepo>>(`/namespaces/${slug}/repositories/${repoId}`, input)
  return res.data.data
}

export async function deleteNamespaceRepo(slug: string, repoId: string) {
  await api.delete(`/namespaces/${slug}/repositories/${repoId}`)
}

export async function syncNamespaceRepo(slug: string, repoId: string) {
  await api.post(`/namespaces/${slug}/repositories/${repoId}/sync`)
}

// --- Project assignment ---

export async function listProjectRepos(projectKey: string, namespaceSlug?: string) {
  const res = await api.get<DataResponse<SourceRepo[]>>(`${nsPrefix(namespaceSlug)}/projects/${projectKey}/repositories`)
  return res.data.data ?? []
}

export async function listAvailableProjectRepos(projectKey: string) {
  const res = await api.get<DataResponse<SourceRepo[]>>(`${nsPrefix()}/projects/${projectKey}/repositories/available`)
  return res.data.data ?? []
}

export async function assignProjectRepo(projectKey: string, repoId: string) {
  const res = await api.post<DataResponse<SourceRepo>>(`${nsPrefix()}/projects/${projectKey}/repositories`, {
    repository_id: repoId,
  })
  return res.data.data
}

export async function unassignProjectRepo(projectKey: string, repoId: string) {
  await api.delete(`${nsPrefix()}/projects/${projectKey}/repositories/${repoId}`)
}

// --- Work item links ---

export async function listItemRepos(projectKey: string, itemNumber: number) {
  const res = await api.get<DataResponse<WorkItemRepo[]>>(`${nsPrefix()}/projects/${projectKey}/items/${itemNumber}/repositories`)
  return res.data.data ?? []
}

export async function linkItemRepo(projectKey: string, itemNumber: number, repoId: string) {
  const res = await api.post<DataResponse<WorkItemRepo>>(`${nsPrefix()}/projects/${projectKey}/items/${itemNumber}/repositories`, {
    repository_id: repoId,
  })
  return res.data.data
}

export async function unlinkItemRepo(projectKey: string, itemNumber: number, repoId: string) {
  await api.delete(`${nsPrefix()}/projects/${projectKey}/items/${itemNumber}/repositories/${repoId}`)
}
```

- [ ] **Step 2: Write the failing unit tests** in `web/src/utils/sourceRepo.test.ts`:

```ts
import { describe, it, expect } from 'vitest'
import { hasPendingSync, syncErrorI18nKey, selectableRepos, safeRepoHref, repoHost } from './sourceRepo'

describe('hasPendingSync', () => {
  it('is true only while some repository waits for a sync', () => {
    expect(hasPendingSync([])).toBe(false)
    expect(hasPendingSync([{ sync_status: 'ok' }, { sync_status: 'error' }])).toBe(false)
    expect(hasPendingSync([{ sync_status: 'ok' }, { sync_status: 'pending' }])).toBe(true)
  })
})

describe('syncErrorI18nKey', () => {
  it('maps a failed sync to its errors.* key', () => {
    expect(syncErrorI18nKey({ sync_status: 'error', sync_error: 'repo_not_found' })).toBe('errors.repo_not_found')
  })

  it('is null when the sync did not fail or carries no key', () => {
    expect(syncErrorI18nKey({ sync_status: 'ok', sync_error: 'repo_not_found' })).toBeNull()
    expect(syncErrorI18nKey({ sync_status: 'error', sync_error: null })).toBeNull()
  })
})

describe('selectableRepos', () => {
  const a = { id: '1', name: 'zeta/api' }
  const b = { id: '2', name: 'acme/web' }
  const c = { id: '3', name: 'Acme/cli' }

  it('drops excluded repositories and sorts by name', () => {
    expect(selectableRepos([a, b, c], [{ id: '2' }]).map((r) => r.id)).toEqual(['3', '1'])
  })

  it('returns everything when nothing is excluded', () => {
    expect(selectableRepos([a, b], [])).toHaveLength(2)
  })
})

describe('safeRepoHref', () => {
  it('keeps http(s) URLs and neutralizes anything else', () => {
    expect(safeRepoHref('https://github.com/acme/api')).toBe('https://github.com/acme/api')
    expect(safeRepoHref('HTTP://git.example.com/a/b')).toBe('HTTP://git.example.com/a/b')
    expect(safeRepoHref('javascript:alert(1)')).toBe('#')
    expect(safeRepoHref('')).toBe('#')
  })
})

describe('repoHost', () => {
  it('returns the host, or empty for an unparseable URL', () => {
    expect(repoHost('https://git.example.com:8443/team/repo')).toBe('git.example.com:8443')
    expect(repoHost('not a url')).toBe('')
  })
})
```

- [ ] **Step 3: Run them to make sure they fail**

Run: `cd web && mise exec -- npx vitest run src/utils/sourceRepo.test.ts`
Expected: FAIL (cannot resolve `./sourceRepo`).

- [ ] **Step 4: Implement `web/src/utils/sourceRepo.ts`.** It is client-free: type imports only.

```ts
import type { SourceRepo } from '@/api/repositories'

/** True while any repository waits for the worker's first or a requested sync. */
export function hasPendingSync(repos: Pick<SourceRepo, 'sync_status'>[]): boolean {
  return repos.some((r) => r.sync_status === 'pending')
}

/** The i18n key for a failed sync's error (`errors.<key>`), or null. */
export function syncErrorI18nKey(repo: Pick<SourceRepo, 'sync_status' | 'sync_error'>): string | null {
  return repo.sync_status === 'error' && repo.sync_error ? `errors.${repo.sync_error}` : null
}

/** Candidates not in `exclude`, sorted by name: the options of a repository picker. */
export function selectableRepos<T extends Pick<SourceRepo, 'id' | 'name'>>(
  candidates: T[],
  exclude: Pick<SourceRepo, 'id'>[],
): T[] {
  const taken = new Set(exclude.map((r) => r.id))
  return candidates
    .filter((r) => !taken.has(r.id))
    .sort((x, y) => x.name.localeCompare(y.name, undefined, { sensitivity: 'base' }))
}

/**
 * The URL to put in an href. The API normalizes repository URLs to https,
 * but they are user input, so anything that is not http(s) becomes '#'.
 */
export function safeRepoHref(url: string): string {
  return /^https?:\/\//i.test(url) ? url : '#'
}

/** The host (with port) of a repository URL, or '' when it does not parse. */
export function repoHost(url: string): string {
  try {
    return new URL(url).host
  } catch {
    return ''
  }
}
```

- [ ] **Step 5: Run the tests**

Run: `cd web && mise exec -- npx vitest run src/utils/sourceRepo.test.ts`
Expected: PASS. In the `selectableRepos` case, `Acme/cli` sorts before `zeta/api` because the comparison is case-insensitive.

- [ ] **Step 6: Commit**

```bash
git add web/src/api/repositories.ts web/src/utils/sourceRepo.ts web/src/utils/sourceRepo.test.ts
git commit -m "Add source repository API client and helpers"
```

---

### Task 3: Query hooks

**Files:**
- Create: `web/src/hooks/useRepositories.ts`

Cache keys follow the house conventions:
- Namespace data is keyed `['namespaces', slug, …]`.
- Project data is keyed `['projects', projectKey, …]`. The optional namespace override uses `['projects', namespaceSlug, projectKey, …]`, which matches `useMembers`.
- Item link mutations invalidate `['projects', projectKey, 'items']`. That prefix covers the item's `repositories` and `events` queries (the timeline) and the filtered lists.

- [ ] **Step 1: Create `web/src/hooks/useRepositories.ts`**

```ts
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import {
  listNamespaceRepos,
  createNamespaceRepo,
  updateNamespaceRepo,
  deleteNamespaceRepo,
  syncNamespaceRepo,
  listProjectRepos,
  listAvailableProjectRepos,
  assignProjectRepo,
  unassignProjectRepo,
  listItemRepos,
  linkItemRepo,
  unlinkItemRepo,
} from '@/api/repositories'
import type { CreateRepoInput, UpdateRepoInput } from '@/api/repositories'
import { hasPendingSync } from '@/utils/sourceRepo'

/** Poll the catalog this often while a repository waits for the worker. */
const PENDING_POLL_MS = 5000

const namespaceReposKey = (slug: string) => ['namespaces', slug, 'repositories']
const projectReposKey = (projectKey: string, namespaceSlug?: string) =>
  namespaceSlug ? ['projects', namespaceSlug, projectKey, 'repositories'] : ['projects', projectKey, 'repositories']
const itemReposKey = (projectKey: string, itemNumber: number) =>
  ['projects', projectKey, 'items', itemNumber, 'repositories']

// --- Namespace catalog (managers see archived repositories too) ---

export function useNamespaceRepos(slug: string) {
  return useQuery({
    queryKey: namespaceReposKey(slug),
    queryFn: () => listNamespaceRepos(slug, true),
    enabled: !!slug,
    refetchInterval: (query) => (hasPendingSync(query.state.data ?? []) ? PENDING_POLL_MS : false),
  })
}

export function useCreateNamespaceRepo(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (input: CreateRepoInput) => createNamespaceRepo(slug, input),
    onSuccess: () => qc.invalidateQueries({ queryKey: namespaceReposKey(slug) }),
  })
}

export function useUpdateNamespaceRepo(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: UpdateRepoInput }) => updateNamespaceRepo(slug, id, input),
    onSuccess: () => qc.invalidateQueries({ queryKey: namespaceReposKey(slug) }),
  })
}

export function useDeleteNamespaceRepo(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => deleteNamespaceRepo(slug, id),
    onSuccess: () => qc.invalidateQueries({ queryKey: namespaceReposKey(slug) }),
  })
}

export function useSyncNamespaceRepo(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => syncNamespaceRepo(slug, id),
    // The API marks the repository pending, which turns polling on.
    onSuccess: () => qc.invalidateQueries({ queryKey: namespaceReposKey(slug) }),
  })
}

// --- Project assignment ---

export function useProjectRepos(projectKey: string, namespaceSlug?: string) {
  return useQuery({
    queryKey: projectReposKey(projectKey, namespaceSlug),
    queryFn: () => listProjectRepos(projectKey, namespaceSlug),
    enabled: !!projectKey,
  })
}

export function useAvailableProjectRepos(projectKey: string) {
  return useQuery({
    queryKey: [...projectReposKey(projectKey), 'available'],
    queryFn: () => listAvailableProjectRepos(projectKey),
    enabled: !!projectKey,
  })
}

export function useAssignProjectRepo(projectKey: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (repoId: string) => assignProjectRepo(projectKey, repoId),
    onSuccess: () => qc.invalidateQueries({ queryKey: projectReposKey(projectKey) }),
  })
}

export function useUnassignProjectRepo(projectKey: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (repoId: string) => unassignProjectRepo(projectKey, repoId),
    onSuccess: () => qc.invalidateQueries({ queryKey: projectReposKey(projectKey) }),
  })
}

// --- Work item links ---

export function useItemRepos(projectKey: string, itemNumber: number) {
  return useQuery({
    queryKey: itemReposKey(projectKey, itemNumber),
    queryFn: () => listItemRepos(projectKey, itemNumber),
    enabled: !!projectKey && itemNumber > 0,
  })
}

export function useLinkItemRepo(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (repoId: string) => linkItemRepo(projectKey, itemNumber, repoId),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items'] }),
  })
}

export function useUnlinkItemRepo(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (repoId: string) => unlinkItemRepo(projectKey, itemNumber, repoId),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items'] }),
  })
}
```

- [ ] **Step 2: Typecheck**

Run: `cd web && mise exec -- npm run typecheck`
Expected: exit 0.

- [ ] **Step 3: Commit**

```bash
git add web/src/hooks/useRepositories.ts
git commit -m "Add source repository query hooks"
```

---

### Task 4: Shared repository components

**Files:**
- Create: `web/src/components/repositories/RepoIconButton.tsx`
- Create: `web/src/components/repositories/SyncStatusBadge.tsx`
- Create: `web/src/components/repositories/RepositorySummary.tsx`
- Create: `web/src/components/repositories/RepositoryFormModal.tsx`
- Create: `web/src/components/repositories/RepositoryCatalog.tsx`

- [ ] **Step 1: `RepoIconButton.tsx`.** This uses the house tooltip pattern, not `title`.

```tsx
import type { ReactNode } from 'react'

interface RepoIconButtonProps {
  label: string
  onClick: () => void
  danger?: boolean
  disabled?: boolean
  children: ReactNode
}

export function RepoIconButton({ label, onClick, danger = false, disabled = false, children }: RepoIconButtonProps) {
  const tone = danger
    ? 'text-red-400 hover:text-red-600 hover:bg-red-50 dark:hover:text-red-300 dark:hover:bg-red-900/30'
    : 'text-gray-400 hover:text-gray-700 hover:bg-gray-100 dark:hover:text-gray-200 dark:hover:bg-gray-800'
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={disabled}
      aria-label={label}
      className={`group/repobtn relative inline-flex items-center justify-center w-7 h-7 rounded-md transition-colors disabled:opacity-50 ${tone}`}
    >
      {children}
      <span className="pointer-events-none absolute bottom-full left-1/2 -translate-x-1/2 mb-1.5 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/repobtn:opacity-100 transition-opacity">
        {label}
      </span>
    </button>
  )
}
```

- [ ] **Step 2: `SyncStatusBadge.tsx`**

```tsx
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/Badge'
import type { RepoSyncStatus, SourceRepo } from '@/api/repositories'
import { syncErrorI18nKey } from '@/utils/sourceRepo'

const STATUS_COLORS: Record<RepoSyncStatus, 'yellow' | 'green' | 'red' | 'gray'> = {
  pending: 'yellow',
  ok: 'green',
  error: 'red',
  unsupported: 'gray',
}

export function SyncStatusBadge({ repo }: { repo: SourceRepo }) {
  const { t } = useTranslation()
  const errorKey = syncErrorI18nKey(repo)
  return (
    <span className="inline-flex flex-wrap items-center gap-1.5">
      <Badge color={STATUS_COLORS[repo.sync_status]}>{t(`repositories.sync.${repo.sync_status}`)}</Badge>
      {errorKey && <span className="text-red-600 dark:text-red-400">{t(errorKey)}</span>}
      {repo.sync_status === 'ok' && repo.last_synced_at && (
        <span>{t('repositories.lastSynced', { time: new Date(repo.last_synced_at).toLocaleString() })}</span>
      )}
    </span>
  )
}
```

- [ ] **Step 3: `RepositorySummary.tsx`**

```tsx
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { FolderGit2, GitBranch, Lock } from 'lucide-react'
import { Badge } from '@/components/ui/Badge'
import { SyncStatusBadge } from '@/components/repositories/SyncStatusBadge'
import type { SourceRepo } from '@/api/repositories'
import { repoHost, safeRepoHref } from '@/utils/sourceRepo'

interface RepositorySummaryProps {
  repo: SourceRepo
  /** Show the sync status line (catalog managers only). */
  showSync?: boolean
  /** Extra inline content after the metadata, e.g. a "not assigned" hint. */
  extra?: ReactNode
}

export function RepositorySummary({ repo, showSync = false, extra }: RepositorySummaryProps) {
  const { t } = useTranslation()
  return (
    <div className="min-w-0 space-y-1">
      <div className="flex items-center gap-2 min-w-0">
        <FolderGit2 className="w-4 h-4 shrink-0 text-gray-400" aria-hidden="true" />
        <a
          href={safeRepoHref(repo.url)}
          target="_blank"
          rel="noopener noreferrer"
          className="truncate text-sm font-medium text-gray-900 dark:text-gray-100 hover:text-indigo-600 dark:hover:text-indigo-400"
        >
          {repo.name}
        </a>
        {repo.visibility && (
          <Badge color={repo.visibility === 'public' ? 'green' : 'yellow'}>{t(`repositories.visibility.${repo.visibility}`)}</Badge>
        )}
        {repo.archived && <Badge color="gray">{t('repositories.archived')}</Badge>}
        {repo.has_token && <Lock className="w-3.5 h-3.5 shrink-0 text-gray-400" aria-label={t('repositories.hasToken')} />}
      </div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-gray-500 dark:text-gray-400">
        <span className="truncate">{repoHost(repo.url)}</span>
        {repo.default_branch && (
          <span className="inline-flex items-center gap-1">
            <GitBranch className="w-3 h-3" aria-hidden="true" />
            {repo.default_branch}
          </span>
        )}
        {repo.stars != null && <span>{t('repositories.stars', { n: repo.stars })}</span>}
        {showSync && <SyncStatusBadge repo={repo} />}
        {extra}
      </div>
      {repo.description && <p className="text-xs text-gray-500 dark:text-gray-400 line-clamp-2">{repo.description}</p>}
    </div>
  )
}
```

- [ ] **Step 4: `RepositoryFormModal.tsx`.** The parent renders it only while it is open, so its state starts fresh on every open with no effect to reset it.

```tsx
import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Modal } from '@/components/ui/Modal'
import { Input } from '@/components/ui/Input'
import { Button } from '@/components/ui/Button'
import type { CreateRepoInput, SourceRepo, UpdateRepoInput } from '@/api/repositories'

interface RepositoryFormModalProps {
  /** The repository to edit; null to add one. */
  repo: SourceRepo | null
  onClose: () => void
  onCreate: (input: CreateRepoInput) => void
  onUpdate: (input: UpdateRepoInput) => void
  isSubmitting: boolean
  error: string
}

export function RepositoryFormModal({ repo, onClose, onCreate, onUpdate, isSubmitting, error }: RepositoryFormModalProps) {
  const { t } = useTranslation()
  const [url, setUrl] = useState('')
  const [name, setName] = useState(repo?.name ?? '')
  const [token, setToken] = useState('')
  const [clearToken, setClearToken] = useState(false)

  // Tokens only apply to GitHub; the API rejects them for other hosts with a
  // translated error, so the create form always offers the field.
  const showToken = repo === null || repo.provider === 'github'

  function handleSubmit(e: FormEvent) {
    e.preventDefault()
    if (repo === null) {
      onCreate({ url: url.trim(), name: name.trim() || undefined, token: token.trim() || undefined })
      return
    }
    const input: UpdateRepoInput = {}
    if (name.trim() !== repo.name) input.name = name.trim()
    if (clearToken) input.token = ''
    else if (token.trim()) input.token = token.trim()
    onUpdate(input)
  }

  return (
    <Modal open onClose={onClose} title={repo ? t('repositories.edit') : t('repositories.add')}>
      <form onSubmit={handleSubmit} className="space-y-4">
        {repo ? (
          <p className="text-sm text-gray-600 dark:text-gray-300 break-all">{repo.url}</p>
        ) : (
          <Input
            label={t('repositories.url')}
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            placeholder={t('repositories.urlPlaceholder')}
            required
            requiredMarker
            autoFocus
          />
        )}
        <Input
          label={t('repositories.name')}
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder={t('repositories.namePlaceholder')}
        />
        {showToken && (
          <div className="space-y-1">
            <Input
              label={t('repositories.token')}
              type="password"
              autoComplete="off"
              value={token}
              disabled={clearToken}
              onChange={(e) => setToken(e.target.value)}
              placeholder={repo?.has_token ? t('repositories.tokenKeep') : ''}
            />
            <p className="text-xs text-gray-500 dark:text-gray-400">{t('repositories.tokenHint')}</p>
            {repo?.has_token && (
              <label className="inline-flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
                <input type="checkbox" checked={clearToken} onChange={(e) => setClearToken(e.target.checked)} />
                {t('repositories.clearToken')}
              </label>
            )}
          </div>
        )}
        {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" disabled={isSubmitting || (repo === null && !url.trim())}>
            {isSubmitting ? t('common.saving') : t('common.save')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
```

- [ ] **Step 5: `RepositoryCatalog.tsx`**

```tsx
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Check, Pencil, Plus, RefreshCw, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { RepoIconButton } from '@/components/repositories/RepoIconButton'
import { RepositorySummary } from '@/components/repositories/RepositorySummary'
import { RepositoryFormModal } from '@/components/repositories/RepositoryFormModal'
import {
  useNamespaceRepos,
  useCreateNamespaceRepo,
  useUpdateNamespaceRepo,
  useDeleteNamespaceRepo,
  useSyncNamespaceRepo,
} from '@/hooks/useRepositories'
import type { CreateRepoInput, SourceRepo, UpdateRepoInput } from '@/api/repositories'
import { getLocalizedError } from '@/utils/apiError'

interface RepositoryCatalogProps {
  /** Namespace slug ('default' for the System Settings page). */
  slug: string
  canManage: boolean
  description: string
}

/** Lists and manages one namespace's repository catalog. */
export function RepositoryCatalog({ slug, canManage, description }: RepositoryCatalogProps) {
  const { t } = useTranslation()
  const { data: repos, isLoading } = useNamespaceRepos(slug)
  const createMutation = useCreateNamespaceRepo(slug)
  const updateMutation = useUpdateNamespaceRepo(slug)
  const deleteMutation = useDeleteNamespaceRepo(slug)
  const syncMutation = useSyncNamespaceRepo(slug)

  const [formOpen, setFormOpen] = useState(false)
  const [editing, setEditing] = useState<SourceRepo | null>(null)
  const [formError, setFormError] = useState('')
  const [deleteTarget, setDeleteTarget] = useState<SourceRepo | null>(null)
  const [savedId, setSavedId] = useState<string | null>(null)

  function flashSaved(id: string) {
    setSavedId(id)
    setTimeout(() => setSavedId(null), 2000)
  }

  function openForm(repo: SourceRepo | null) {
    setEditing(repo)
    setFormError('')
    setFormOpen(true)
  }

  const onSaved = (repo: SourceRepo) => {
    setFormOpen(false)
    flashSaved(repo.id)
  }
  const onSaveError = (err: unknown) => setFormError(getLocalizedError(err, t, 'repositories.saveFailed'))

  function handleCreate(input: CreateRepoInput) {
    createMutation.mutate(input, { onSuccess: onSaved, onError: onSaveError })
  }

  function handleUpdate(input: UpdateRepoInput) {
    if (!editing) return
    updateMutation.mutate({ id: editing.id, input }, { onSuccess: onSaved, onError: onSaveError })
  }

  if (isLoading) {
    return (
      <div className="flex justify-center py-8">
        <Spinner />
      </div>
    )
  }

  const list = repos ?? []

  return (
    <div className="space-y-4">
      <div className="flex items-start justify-between gap-4">
        <p className="text-sm text-gray-500 dark:text-gray-400">{description}</p>
        {canManage && (
          <Button size="sm" className="shrink-0 inline-flex items-center gap-1" onClick={() => openForm(null)}>
            <Plus className="w-4 h-4" aria-hidden="true" />
            {t('repositories.add')}
          </Button>
        )}
      </div>

      {list.length === 0 ? (
        <p className="py-6 text-center text-sm text-gray-500 dark:text-gray-400">{t('repositories.empty')}</p>
      ) : (
        <ul className="divide-y divide-gray-100 dark:divide-gray-800 rounded-lg border border-gray-200 dark:border-gray-700">
          {list.map((repo) => (
            <li key={repo.id} className="flex items-start justify-between gap-3 px-4 py-3">
              <RepositorySummary repo={repo} showSync />
              <div className="flex items-center gap-1 shrink-0">
                {savedId === repo.id && <Check className="w-4 h-4 text-green-500" aria-hidden="true" />}
                {canManage && repo.provider === 'github' && (
                  <RepoIconButton
                    label={t('repositories.refresh')}
                    disabled={syncMutation.isPending || repo.sync_status === 'pending'}
                    onClick={() => syncMutation.mutate(repo.id)}
                  >
                    <RefreshCw className="w-4 h-4" aria-hidden="true" />
                  </RepoIconButton>
                )}
                {canManage && (
                  <>
                    <RepoIconButton label={t('common.edit')} onClick={() => openForm(repo)}>
                      <Pencil className="w-4 h-4" aria-hidden="true" />
                    </RepoIconButton>
                    <RepoIconButton label={t('repositories.delete')} danger onClick={() => setDeleteTarget(repo)}>
                      <Trash2 className="w-4 h-4" aria-hidden="true" />
                    </RepoIconButton>
                  </>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}

      {formOpen && (
        <RepositoryFormModal
          repo={editing}
          onClose={() => setFormOpen(false)}
          onCreate={handleCreate}
          onUpdate={handleUpdate}
          isSubmitting={createMutation.isPending || updateMutation.isPending}
          error={formError}
        />
      )}

      <Modal open={!!deleteTarget} onClose={() => setDeleteTarget(null)} title={t('repositories.delete')}>
        <p className="text-sm text-gray-600 dark:text-gray-300">
          {t('repositories.deleteConfirm', { name: deleteTarget?.name ?? '' })}
        </p>
        <div className="mt-4 flex justify-end gap-2">
          <Button variant="secondary" onClick={() => setDeleteTarget(null)}>{t('common.cancel')}</Button>
          <Button
            variant="danger"
            disabled={deleteMutation.isPending}
            onClick={() => deleteTarget && deleteMutation.mutate(deleteTarget.id, { onSuccess: () => setDeleteTarget(null) })}
          >
            {deleteMutation.isPending ? t('common.deleting') : t('common.delete')}
          </Button>
        </div>
      </Modal>
    </div>
  )
}
```

- [ ] **Step 6: Typecheck and lint**

Run: `cd web && mise exec -- npm run typecheck && mise exec -- npm run lint`
Expected: exit 0. If lucide-react 0.574 lacks `FolderGit2` (`grep -c "FolderGit2" node_modules/lucide-react/dist/lucide-react.d.ts` prints 0), use `FolderGit` everywhere this plan says `FolderGit2`.

- [ ] **Step 7: Commit**

```bash
git add web/src/components/repositories/
git commit -m "Add repository catalog components"
```

---

### Task 5: Namespace Settings tab

**Files:**
- Modify: `web/src/pages/NamespaceSettingsPage.tsx`:
  - imports
  - the `tabs` array (lines ~226-230)
  - after the `{effectiveTab === 'users' && (...)}` block

The new tab reads its data inside `RepositoryCatalog`, so the page gets no new hooks, and the rule against hooks after the page's early return (line ~94) is not touched.

- [ ] **Step 1: Import the catalog**

```tsx
import { RepositoryCatalog } from '@/components/repositories/RepositoryCatalog'
```

- [ ] **Step 2: Add the tab for managers only.** Replace the `tabs` array with:

```tsx
  const tabs = [
    { key: 'general', label: t('namespaces.tab.general') },
    { key: 'users', label: t('namespaces.tab.users') },
    ...(canManage ? [{ key: 'repositories', label: t('namespaces.tab.repositories') }] : []),
  ]
```

- [ ] **Step 3: Render it** directly after the closing `)}` of the Users tab block:

```tsx
          {/* ───── Repositories tab ───── */}
          {effectiveTab === 'repositories' && (
            <RepositoryCatalog slug={slug ?? ''} canManage={canManage} description={t('repositories.catalogDescription')} />
          )}
```

- [ ] **Step 4: Typecheck**

Run: `cd web && mise exec -- npm run typecheck`
Expected: exit 0.

- [ ] **Step 5: Commit**

```bash
git add web/src/pages/NamespaceSettingsPage.tsx
git commit -m "Add Repositories tab to Namespace Settings"
```

---

### Task 6: System Settings page for the default namespace

**Files:**
- Create: `web/src/pages/SystemRepositoriesPage.tsx`
- Modify: `web/src/utils/sidebarNav.ts` (`systemSettingsNavItems`, lines ~124-135; lucide import lines 16-35)
- Modify: `web/src/utils/navigationCatalog.test.ts` (expected admin labels, lines ~186-194)
- Modify: `web/src/pages/SystemSettingsPage.tsx`:
  - imports (lines 1-14)
  - `navItems` (lines ~22-30)
  - `<Routes>` (lines ~63-75)

Read `docs/claude/adding-a-page.md` first; it lists every place a page must reach.

- [ ] **Step 1: Update the catalog test first.** In `web/src/utils/navigationCatalog.test.ts`, insert `'admin.sidebar.repositories'` into the expected admin label list between `'admin.sidebar.integrations'` and `'admin.sidebar.features'`. The `admin[4]` (`/admin/api-keys`) assertion is unchanged.

- [ ] **Step 2: Run it to make sure it fails**

Run: `cd web && mise exec -- npx vitest run src/utils/navigationCatalog.test.ts`
Expected: FAIL (the label list lacks `admin.sidebar.repositories`).

- [ ] **Step 3: Add the builder entry.** In `web/src/utils/sidebarNav.ts`, add `FolderGit2,` to the `lucide-react` import list. In `systemSettingsNavItems`, add this after the `integrations` entry:

```ts
    { to: `${base}/repositories`, label: t('admin.sidebar.repositories'), icon: FolderGit2, end: false },
```

- [ ] **Step 4: Create `web/src/pages/SystemRepositoriesPage.tsx`**

```tsx
import { useTranslation } from 'react-i18next'
import { RepositoryCatalog } from '@/components/repositories/RepositoryCatalog'

/**
 * Manages the default namespace's repository catalog. The default namespace
 * has no reachable Namespace Settings page, and installs with namespaces
 * turned off use only the default namespace, so its catalog lives here.
 * The /admin route is limited to system admins, whom the API lets manage
 * every namespace.
 */
export function SystemRepositoriesPage() {
  const { t } = useTranslation()
  return (
    <div className="space-y-6">
      <h2 className="text-xl font-semibold text-gray-900 dark:text-gray-100">{t('repositories.title')}</h2>
      <RepositoryCatalog slug="default" canManage description={t('repositories.systemDescription')} />
    </div>
  )
}
```

- [ ] **Step 5: Route it.** In `web/src/pages/SystemSettingsPage.tsx`:
  - add `FolderGit2` to the `lucide-react` import;
  - add `import { SystemRepositoriesPage } from './SystemRepositoriesPage'`;
  - add `{ to: 'repositories', label: t('admin.sidebar.repositories'), icon: FolderGit2 },` to `navItems` after the `integrations` entry (this is the mobile bar);
  - add `<Route path="repositories" element={<SystemRepositoriesPage />} />` inside `<Routes>` after the `integrations` route.

- [ ] **Step 6: Run the tests and typecheck**

Run: `cd web && mise exec -- npx vitest run src/utils/ && mise exec -- npm run typecheck`
Expected: PASS and exit 0.

- [ ] **Step 7: Commit**

```bash
git add web/src/pages/SystemRepositoriesPage.tsx web/src/pages/SystemSettingsPage.tsx web/src/utils/sidebarNav.ts web/src/utils/navigationCatalog.test.ts
git commit -m "Add System Settings page for default namespace repositories"
```

---

### Task 7: Project Settings tab

**Files:**
- Create: `web/src/components/repositories/ProjectRepositoriesTab.tsx`
- Modify: `web/src/pages/ProjectSettingsPage.tsx`:
  - imports
  - `tabs` (lines ~328-339)
  - after `{effectiveTab === 'teams' && <TeamsPage />}` (line ~747)
- Modify: `test/e2e/tests/projects/settings-tabs.spec.ts` (lines 28-38)

- [ ] **Step 1: Create `ProjectRepositoriesTab.tsx`.** The page shows this tab only to project owners and admins (`canManageMembers`), which are the roles the API accepts for assignment.

```tsx
import { useState } from 'react'
import { useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { RepositorySummary } from '@/components/repositories/RepositorySummary'
import {
  useProjectRepos,
  useAvailableProjectRepos,
  useAssignProjectRepo,
  useUnassignProjectRepo,
} from '@/hooks/useRepositories'
import { selectableRepos } from '@/utils/sourceRepo'
import { getLocalizedError } from '@/utils/apiError'

/** Chooses which namespace catalog repositories this project's items can link to. */
export function ProjectRepositoriesTab() {
  const { t } = useTranslation()
  const { projectKey = '' } = useParams<{ projectKey: string }>()
  const { data: assigned, isLoading } = useProjectRepos(projectKey)
  const { data: available } = useAvailableProjectRepos(projectKey)
  const assignMutation = useAssignProjectRepo(projectKey)
  const unassignMutation = useUnassignProjectRepo(projectKey)
  const [selected, setSelected] = useState('')
  const [error, setError] = useState('')

  const onError = (err: unknown) => setError(getLocalizedError(err, t, 'repositories.assignFailed'))
  const options = selectableRepos(available ?? [], assigned ?? [])

  if (isLoading) {
    return (
      <div className="flex justify-center py-8">
        <Spinner />
      </div>
    )
  }

  return (
    <div className="space-y-6">
      <p className="text-sm text-gray-500 dark:text-gray-400">{t('repositories.projectDescription')}</p>

      {options.length > 0 ? (
        <div className="flex flex-col sm:flex-row sm:items-end gap-2">
          <div className="sm:flex-1">
            <Select label={t('repositories.assignLabel')} value={selected} onChange={(e) => setSelected(e.target.value)}>
              <option value="">{t('repositories.selectPlaceholder')}</option>
              {options.map((r) => (
                <option key={r.id} value={r.id}>{r.name}</option>
              ))}
            </Select>
          </div>
          <Button
            disabled={!selected || assignMutation.isPending}
            onClick={() => {
              setError('')
              assignMutation.mutate(selected, { onSuccess: () => setSelected(''), onError })
            }}
          >
            {t('repositories.assign')}
          </Button>
        </div>
      ) : (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('repositories.noneAvailable')}</p>
      )}

      {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}

      {(assigned ?? []).length === 0 ? (
        <p className="py-6 text-center text-sm text-gray-500 dark:text-gray-400">{t('repositories.projectEmpty')}</p>
      ) : (
        <ul className="divide-y divide-gray-100 dark:divide-gray-800 rounded-lg border border-gray-200 dark:border-gray-700">
          {(assigned ?? []).map((repo) => (
            <li key={repo.id} className="flex items-start justify-between gap-3 px-4 py-3">
              <RepositorySummary repo={repo} />
              <Button
                variant="secondary"
                size="sm"
                disabled={unassignMutation.isPending}
                onClick={() => {
                  setError('')
                  unassignMutation.mutate(repo.id, { onError })
                }}
              >
                {t('repositories.unassign')}
              </Button>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
```

Unassigning gets no confirmation modal. It is not destructive: existing links stay, and the repository can be assigned again.

- [ ] **Step 2: Wire the tab.** In `web/src/pages/ProjectSettingsPage.tsx`, add `import { ProjectRepositoriesTab } from '@/components/repositories/ProjectRepositoriesTab'`. In the `canManageMembers` spread of `tabs`, add this after the `workItems` entry:

```tsx
      { key: 'repositories', label: t('projects.settings.tab.repositories') },
```

Directly after `{effectiveTab === 'teams' && <TeamsPage />}`:

```tsx
      {/* ───── Repositories tab ───── */}
      {effectiveTab === 'repositories' && <ProjectRepositoriesTab />}
```

- [ ] **Step 3: Update the E2E tab-list test**, which asserts the full set of tabs. In `test/e2e/tests/projects/settings-tabs.spec.ts`, rename `'all five tabs are present for project owners'` to `'all six tabs are present for project owners'`. After the `Work Items` assertion, add:

```ts
    await expect(page.getByRole('button', { name: 'Repositories', exact: true })).toBeVisible({ timeout: 10000 });
```

- [ ] **Step 4: Typecheck**

Run: `cd web && mise exec -- npm run typecheck`
Expected: exit 0.

- [ ] **Step 5: Commit**

```bash
git add web/src/components/repositories/ProjectRepositoriesTab.tsx web/src/pages/ProjectSettingsPage.tsx test/e2e/tests/projects/settings-tabs.spec.ts
git commit -m "Add Repositories tab to Project Settings"
```

---

### Task 8: Work item "Repositories" tab and activity labels

**Files:**
- Create: `web/src/components/workitems/RepositoryList.tsx`
- Modify: `web/src/pages/WorkItemDetailPage.tsx`:
  - `type Tab` (line ~40)
  - the `?tab=` whitelist (lines ~108-112)
  - `tabs` (lines ~288-295)
  - the render block (lines ~620-626)
- Modify: `web/src/components/workitems/ActivityTimeline.tsx`:
  - imports
  - `formatEventLabel` (lines ~37-51)
  - the render loop (line ~78)
  - a new component after `AttachmentLink` (line ~503)

- [ ] **Step 1: Create `RepositoryList.tsx`.** Its remove button copies `RelationList`'s.

```tsx
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { RepositorySummary } from '@/components/repositories/RepositorySummary'
import { useItemRepos, useLinkItemRepo, useProjectRepos, useUnlinkItemRepo } from '@/hooks/useRepositories'
import { selectableRepos } from '@/utils/sourceRepo'
import { getLocalizedError } from '@/utils/apiError'

interface RepositoryListProps {
  projectKey: string
  itemNumber: number
  readOnly?: boolean
}

export function RepositoryList({ projectKey, itemNumber, readOnly = false }: RepositoryListProps) {
  const { t } = useTranslation()
  const { data: links, isLoading } = useItemRepos(projectKey, itemNumber)
  const { data: assigned } = useProjectRepos(projectKey)
  const linkMutation = useLinkItemRepo(projectKey, itemNumber)
  const unlinkMutation = useUnlinkItemRepo(projectKey, itemNumber)
  const [selected, setSelected] = useState('')
  const [error, setError] = useState('')

  const onError = (err: unknown) => setError(getLocalizedError(err, t, 'repositories.linkFailed'))
  const options = selectableRepos(assigned ?? [], links ?? [])

  if (isLoading) return <Spinner size="sm" />

  return (
    <div className="space-y-4">
      {!readOnly && (
        <div className="pb-3 border-b border-gray-100 dark:border-gray-700">
          {(assigned ?? []).length === 0 ? (
            <p className="text-sm text-gray-500 dark:text-gray-400">{t('repositories.noProjectRepos')}</p>
          ) : (
            <div className="flex flex-col sm:flex-row sm:items-end gap-2">
              <div className="sm:flex-1">
                <Select label={t('repositories.linkLabel')} value={selected} onChange={(e) => setSelected(e.target.value)}>
                  <option value="">{t('repositories.selectPlaceholder')}</option>
                  {options.map((r) => (
                    <option key={r.id} value={r.id}>{r.name}</option>
                  ))}
                </Select>
              </div>
              <Button
                className="py-2 text-sm shrink-0"
                disabled={!selected || linkMutation.isPending}
                onClick={() => {
                  setError('')
                  linkMutation.mutate(selected, { onSuccess: () => setSelected(''), onError })
                }}
              >
                {t('repositories.link')}
              </Button>
            </div>
          )}
        </div>
      )}

      {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}

      {(links ?? []).length === 0 ? (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('repositories.itemEmpty')}</p>
      ) : (
        <div className="space-y-2">
          {(links ?? []).map((link) => (
            <div key={link.id} className="group/repolink flex items-start justify-between gap-2 py-1.5">
              <RepositorySummary
                repo={link}
                extra={!link.assigned && <span className="italic">{t('repositories.notAssigned')}</span>}
              />
              {!readOnly && (
                <button
                  type="button"
                  className="group/del relative inline-flex items-center justify-center w-7 h-7 rounded-md text-red-400 hover:text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:text-red-300 dark:hover:bg-red-900/30 transition-colors sm:opacity-0 sm:group-hover/repolink:opacity-100 shrink-0"
                  onClick={() => {
                    setError('')
                    unlinkMutation.mutate(link.id, { onError })
                  }}
                  aria-label={t('common.remove')}
                >
                  <svg className="w-4 h-4" fill="none" viewBox="0 0 16 16" stroke="currentColor" strokeWidth="1.5">
                    <path strokeLinecap="round" strokeLinejoin="round" d="M3 4.5h10M6.5 4.5V3a1 1 0 011-1h1a1 1 0 011 1v1.5M5 4.5v8a1 1 0 001 1h4a1 1 0 001-1v-8" />
                  </svg>
                  <span className="pointer-events-none absolute bottom-full left-1/2 -translate-x-1/2 mb-1.5 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/del:opacity-100 transition-opacity">
                    {t('common.remove')}
                  </span>
                </button>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
```

Unlinking gets no confirmation modal, matching `RelationList`: re-linking is one click. The removal is recorded in the Activity tab.

- [ ] **Step 2: Add the tab** in `web/src/pages/WorkItemDetailPage.tsx`:
  - import `RepositoryList` from `@/components/workitems/RepositoryList`;
  - add `| 'repositories'` to `type Tab`;
  - add `'repositories'` to the `?tab=` whitelist array (`['comments', 'activity', 'relations', 'attachments', 'time', 'watchers']`);
  - in `tabs`, add `{ key: 'repositories', label: t('tabs.repositories') },` directly after the `relations` entry;
  - after the `{activeTab === 'relations' && <RelationList … />}` line, add:

```tsx
            {activeTab === 'repositories' && <RepositoryList projectKey={projectKey ?? ''} itemNumber={itemNumber} readOnly={readOnly} />}
```

- [ ] **Step 3: Label and link the events** in `web/src/components/workitems/ActivityTimeline.tsx`. Add `import { safeRepoHref } from '@/utils/sourceRepo'`. In `formatEventLabel`, after the `comment_deleted` line:

```ts
  if (event.event_type === 'repository_linked') return t('activity.linkedRepository')
  if (event.event_type === 'repository_unlinked') return t('activity.unlinkedRepository')
```

After `<AttachmentLink event={event} onClick={onAttachmentClick} />` in the render loop:

```tsx
              <RepositoryLink event={event} />
```

After the `AttachmentLink` function at the end of the file:

```tsx
function RepositoryLink({ event }: { event: WorkItemEvent }) {
  if (event.event_type !== 'repository_linked' && event.event_type !== 'repository_unlinked') return null
  const name = event.metadata?.repository_name as string | undefined
  const url = event.metadata?.repository_url as string | undefined
  if (!name) return null

  const href = url ? safeRepoHref(url) : '#'
  if (href === '#') return <span className="text-gray-600 dark:text-gray-300"> {name}</span>
  return (
    <>
      {' '}
      <a href={href} target="_blank" rel="noopener noreferrer" className="text-indigo-600 dark:text-indigo-400 hover:underline">
        {name}
      </a>
    </>
  )
}
```

- [ ] **Step 4: Typecheck and lint**

Run: `cd web && mise exec -- npm run typecheck && mise exec -- npm run lint`
Expected: exit 0.

- [ ] **Step 5: Commit**

```bash
git add web/src/components/workitems/RepositoryList.tsx web/src/pages/WorkItemDetailPage.tsx web/src/components/workitems/ActivityTimeline.tsx
git commit -m "Add work item Repositories tab and activity labels"
```

---

### Task 9: Repositories in the create form

**Files:**
- Modify: `web/src/api/workitems.ts` (`CreateWorkItemInput`, lines ~67-82)
- Modify: `web/src/components/workitems/WorkItemForm.tsx`:
  - imports (lines 1-16)
  - props (lines ~25-70)
  - destructure (line ~80)
  - state (lines ~103-117)
  - `isDirty` (lines ~177-188)
  - create payload (lines ~252-270)
  - fields (after `milestoneField`, lines ~480-488)
  - create layout (lines ~506-535)
- Modify: `web/src/components/workitems/CreateWorkItemModal.tsx` (hooks block, `<WorkItemForm>` props)

- [ ] **Step 1: Type the payload.** In `CreateWorkItemInput`, after `watcher_ids?: string[]`:

```ts
  repository_ids?: string[]
```

- [ ] **Step 2: Add the field to `WorkItemForm`.**
  - Add `import { MultiSelect } from '@/components/ui/MultiSelect'` and `import type { SourceRepo } from '@/api/repositories'`.
  - In `WorkItemFormProps`, after `milestones?: Milestone[]`, add `repositories?: SourceRepo[]`.
  - In the destructure, after `milestones = [],`, add `repositories = [],`.
  - In the state block, after the `watcherIds` state, add `const [repositoryIds, setRepositoryIds] = useState<string[]>([])`.
  - In `isDirty`, after `|| watcherIds.length > 0`, add `|| repositoryIds.length > 0`.
  - In the create `onSubmit({ … })` payload, after `watcher_ids: …,`, add `repository_ids: repositoryIds.length > 0 ? repositoryIds : undefined,`.

After the `milestoneField` definition, add the field. Inside the component body, so `t()` sees the current language:

```tsx
  const repositoriesField = mode === 'create' && repositories.length > 0 && (
    <div>
      <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">{t('repositories.formField')}</label>
      <MultiSelect
        options={repositories.map((r) => ({ value: r.id, label: r.name }))}
        selected={repositoryIds}
        onChange={setRepositoryIds}
        placeholder={t('repositories.formPlaceholder')}
        searchable={repositories.length > 8}
      />
    </div>
  )
```

In the create layout, render `{repositoriesField}` directly after `{milestoneField}`. The field is create-only; repositories are edited later in the item's Repositories tab.

- [ ] **Step 3: Feed it from the modal.** In `CreateWorkItemModal.tsx`, add `import { useProjectRepos } from '@/hooks/useRepositories'`. After the `useMilestones(...)` line, add:

```tsx
  // Like members and milestones, read from the selected project's namespace.
  const { data: repositories } = useProjectRepos(activeProjectKey, projectNamespaceSlug)
```

Pass `repositories={repositories}` to `<WorkItemForm>` after `milestones={milestones}`.

- [ ] **Step 4: Typecheck and lint**

Run: `cd web && mise exec -- npm run typecheck && mise exec -- npm run lint`
Expected: exit 0.

- [ ] **Step 5: Commit**

```bash
git add web/src/api/workitems.ts web/src/components/workitems/WorkItemForm.tsx web/src/components/workitems/CreateWorkItemModal.tsx
git commit -m "Pick repositories when creating a work item"
```

---

### Task 10: Repository list filter and saved searches

**Files:**
- Modify: `web/src/api/workitems.ts` (`WorkItemFilter`, lines ~52-65; `listWorkItems`, line ~229)
- Modify: `web/src/api/savedSearches.ts` (`SavedSearchFilters`, lines 5-12)
- Modify: `web/src/components/workitems/WorkItemFilters.tsx`:
  - imports
  - props interface
  - destructure (line 45)
  - `setArray` (line ~85)
  - options (after `milestoneOptions`)
  - `activeFilterCount` (lines ~105-110)
  - the desktop (~149) and mobile (~372) renders
- Modify: `web/src/pages/WorkItemListPage.tsx`:
  - `FILTER_PARAMS` (line ~57)
  - `pickSavedFilter` (line ~72)
  - `handleSelectSearch` (line ~370)
  - the hooks (line ~155)
  - the `<WorkItemFilters>` props (line ~757)

`FILTER_PARAMS` drives URL parsing, URL building and the `SavedFilter` type. The URL key is the `WorkItemFilter` property name, so the field is named `repositories`.

- [ ] **Step 1: Types and the API param.** In `WorkItemFilter`, after `milestone?: string[]`, add `repositories?: string[]`. In `listWorkItems`, after the `milestones` line:

```ts
  if (filter.repositories?.length) params.set('repositories', filter.repositories.join(','))
```

In `SavedSearchFilters`, after `milestone?: string[]`, add `repositories?: string[]`. Part 1 added the matching Go field, so saved searches persist it.

- [ ] **Step 2: The filter control.** In `WorkItemFilters.tsx`:
  - add `import type { SourceRepo } from '@/api/repositories'`;
  - add `repositories?: SourceRepo[]` to the props interface after `milestones?: Milestone[]`;
  - add `repositories = [],` to the destructure after `milestones = [],`;
  - widen `setArray`'s key union to `'type' | 'status' | 'priority' | 'assignee' | 'milestone' | 'repositories'`.

After `milestoneOptions`, add:

```tsx
  const repositoryOptions: MultiSelectOption[] = [
    { value: 'none', label: t('workitems.filters.noRepository') },
    ...repositories.map((r) => ({ value: r.id, label: r.name })),
  ]
```

Append to `activeFilterCount`, after the milestone line:

```tsx
    + (filter.repositories?.length ? 1 : 0)
```

Desktop render, directly after the milestone `MultiSelect` block:

```tsx
        {repositories.length > 0 && (
          <div className="flex-1 min-w-0">
            <MultiSelect options={repositoryOptions} selected={filter.repositories ?? []} onChange={(v) => setArray('repositories', v)} placeholder={t('workitems.filters.allRepositories')} />
          </div>
        )}
```

Mobile modal render, directly after the milestone block there:

```tsx
          {repositories.length > 0 && (
            <div>
              <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">{t('workitems.filters.allRepositories')}</label>
              <MultiSelect options={repositoryOptions} selected={filter.repositories ?? []} onChange={(v) => setArray('repositories', v)} placeholder={t('workitems.filters.allRepositories')} />
            </div>
          )}
```

The queue and watchlist pages pass no `repositories` prop, so the filter stays hidden there.

- [ ] **Step 3: The list page.** In `web/src/pages/WorkItemListPage.tsx`:
  - change `FILTER_PARAMS` to `['type', 'status', 'priority', 'assignee', 'milestone', 'repositories'] as const`;
  - in `pickSavedFilter`, add `repositories: f.repositories` to the returned object;
  - in `handleSelectSearch`, after the `milestone` line, add `if (ss.filters.repositories?.length) f.repositories = ss.filters.repositories`;
  - add `import { useProjectRepos } from '@/hooks/useRepositories'`, and after `const { data: milestones } = useMilestones(projectKey ?? '')` add `const { data: projectRepos } = useProjectRepos(projectKey ?? '')`;
  - pass `repositories={projectRepos ?? []}` to `<WorkItemFilters>` after `milestones={milestones ?? []}`.

- [ ] **Step 4: Typecheck, lint and the unit suite**

Run: `cd web && mise exec -- npm run typecheck && mise exec -- npm run lint && mise exec -- npm test`
Expected: exit 0, all Vitest suites PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/api/workitems.ts web/src/api/savedSearches.ts web/src/components/workitems/WorkItemFilters.tsx web/src/pages/WorkItemListPage.tsx
git commit -m "Filter work items by repository"
```

---

### Task 11: Part 2 gate and a manual pass

- [ ] **Step 1:** Run `make test-web`.
  Expected: `npm ci`, Vitest and `tsc -b && vite build` all succeed.
- [ ] **Step 2:** Run `cd web && mise exec -- npm run lint`.
  Expected: exit 0. CI does not run eslint, so this is the only check.
- [ ] **Step 3:** Run `make dev` and walk through the UI as a system admin.
  1. **System Settings → Repositories:** add `https://github.com/golang/go`. The row shows "Waiting for sync", then turns "Synced" with a branch and stars without a reload. That is the polling.
  2. Add `https://gitlab.com/gitlab-org/gitlab`. It shows "No metadata" and has no refresh button.
  3. Add the GitHub URL again. The modal shows the translated "already registered" error.
  4. **Project Settings → Repositories:** assign one repo.
  5. **Work item → Repositories tab:** link the repo. **Activity tab:** "linked repository golang/go" appears, with a link.
  6. **Create item modal:** the "Repositories" field lists the assigned repo.
  7. **Item list:** the "Repository" filter narrows the list. Save it as a saved search, reload, and re-select it. The filter is restored.
  8. **Project Settings:** unassign the repo. The item's tab still shows it, marked "Not assigned to this project", and it can be removed.
