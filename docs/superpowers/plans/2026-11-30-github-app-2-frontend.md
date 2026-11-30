# GitHub App, Part 2: Frontend Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** System admins manage the GitHub App from System Settings → Integrations, namespace owners/admins add repositories from a granted installation, and catalog rows show when the App covers a repository.

**Architecture:** An API client (`web/src/api/githubApp.ts`) and TanStack Query hooks (`web/src/hooks/useGitHubApp.ts`) wrap Part 1's endpoints. Pure helpers live in a client-free `web/src/utils/githubApp.ts` with Vitest tests. Two new components: `GitHubAppCard` (Integrations page) and `GitHubRepoPickerModal` (opened from `RepositoryCatalog`, which both Repositories tabs render). Small edits to `RepositorySummary`, `SyncStatusBadge` and `RepositoryFormModal`.

**Tech Stack:** React, TypeScript, TanStack Query, i18next, Tailwind, lucide-react, Vitest (no DOM).

**Spec:** `docs/superpowers/specs/2026-11-30-github-app-design.md` (§7). **API contract:** Part 1's "Contract" section (`docs/superpowers/plans/2026-11-30-github-app-1-backend.md`).

---

## Repo rules that apply to every task

From `CLAUDE.md` and `web/CLAUDE.md`:

- Run Node/npm through the pinned toolchain. On this machine mise is absent: use `nix develop -c sh -c 'cd web && npm ...'` (with mise: `mise exec -- npm ...`).
- Every UI string goes in `web/src/i18n/en.json` **and** every other locale (`ar de es fr ja ko pt zh`), with the same `{{var}}` placeholders. The `i18n completeness` suite fails a value identical to English unless the key is in `SAME_VALUE_ALLOWED`; the translations below avoid that.
- Show API errors with `getLocalizedError(err, t, 'fallback.key')`; never read `error.message`.
- Confirm a destructive action (revoking an installation) with `<Modal>`, never `window.confirm()`.
- Unit-test only pure modules, beside the source. A module a test imports must not import `@/api/client` (type-only imports are fine: they are erased).
- No native `title` tooltips. Times shown in the user's timezone (`toLocaleString`), sent as UTC.
- Run `npm run lint` before finishing; `make test-web` does not run eslint.
- **Never** add a `Co-Authored-By` trailer. No work item ID, so no `[KEY-N]` prefix.

## Decisions taken in this plan (recorded in the spec in Task 9)

1. Grants are edited per installation as namespace chips (✕ revokes, behind a confirm modal) plus a "Grant to a namespace…" select, rather than a multi-select: same result, and each change is one PUT/DELETE.
2. Catalog rows keep the existing lock icon for a stored token and add a "GitHub App" badge for `auth = "app"`; `auth = "none"` shows nothing. A "Public" badge would be wrong for a private repository with no credentials.
3. The admin namespace list comes from the existing `useAdminNamespaces` (`GET /admin/namespaces`), loading every page.

---

## File structure

| File | Responsibility |
|---|---|
| `web/src/api/githubApp.ts` (create) | types + calls for Part 1's endpoints |
| `web/src/api/repositories.ts` (modify) | `SourceRepo.auth` |
| `web/src/utils/githubApp.ts` + `.test.ts` (create) | pure helpers |
| `web/src/utils/apiError.ts` + `apiError.test.ts` (modify/create) | `getErrorKey` |
| `web/src/hooks/useGitHubApp.ts` (create) | queries and mutations |
| `web/src/components/githubApp/GitHubAppCard.tsx` (create) | Integrations card |
| `web/src/components/repositories/GitHubRepoPickerModal.tsx` (create) | picker |
| `web/src/components/repositories/RepositoryCatalog.tsx` (modify) | "Add from GitHub" |
| `web/src/components/repositories/RepositorySummary.tsx`, `SyncStatusBadge.tsx`, `RepositoryFormModal.tsx` (modify) | badge and hints |
| `web/src/pages/SystemIntegrationsPage.tsx` (modify) | render the card |
| `web/src/i18n/*.json` (modify) | strings |

---

### Task 1: API client and the `auth` field

**Files:**
- Create: `web/src/api/githubApp.ts`
- Modify: `web/src/api/repositories.ts`

- [ ] **Step 1: Create `web/src/api/githubApp.ts`**

```ts
import { api } from './client'

interface DataResponse<T> {
  data: T
}

export type GitHubInstallationStatus = 'active' | 'suspended' | 'removed'

/** An installation of this instance's GitHub App on a GitHub account. */
export interface GitHubInstallation {
  id: string
  installation_id: number
  account_login: string
  account_type: 'User' | 'Organization'
  repository_selection: 'all' | 'selected'
  status: GitHubInstallationStatus
  last_reconciled_at: string
  created_at: string
  updated_at: string
}

/** A namespace an installation is granted to. */
export interface GitHubInstallationGrant {
  slug: string
  name: string
}

export interface GitHubInstallationView extends GitHubInstallation {
  namespaces: GitHubInstallationGrant[]
}

/** The system admin's view of the App. */
export interface GitHubAppView {
  configured: boolean
  install_url: string
  installations: GitHubInstallationView[]
}

/** A repository an installation can access, as the picker lists it. */
export interface GitHubAppRepo {
  full_name: string
  url: string
  description: string
  private: boolean
  archived: boolean
  /** Already in the namespace catalog. */
  registered: boolean
}

export interface GitHubAppRepoList {
  repositories: GitHubAppRepo[]
  /** The installation has more repositories than one listing returns. */
  truncated: boolean
}

// --- System admin ---

export async function getGitHubApp() {
  const res = await api.get<DataResponse<GitHubAppView>>('/admin/github-app')
  return res.data.data
}

export async function reconcileGitHubApp() {
  const res = await api.post<DataResponse<GitHubAppView>>('/admin/github-app/installations/reconcile')
  return res.data.data
}

export async function grantGitHubInstallation(installationId: string, slug: string) {
  await api.put(`/admin/github-app/installations/${installationId}/namespaces/${slug}`)
}

export async function revokeGitHubInstallation(installationId: string, slug: string) {
  await api.delete(`/admin/github-app/installations/${installationId}/namespaces/${slug}`)
}

// --- Namespace owners/admins ---

export async function listNamespaceGitHubInstallations(slug: string) {
  const res = await api.get<DataResponse<GitHubInstallation[]>>(`/namespaces/${slug}/github-installations`)
  return res.data.data ?? []
}

export async function listGitHubInstallationRepos(slug: string, installationId: string) {
  const res = await api.get<DataResponse<GitHubAppRepoList>>(
    `/namespaces/${slug}/github-installations/${installationId}/repositories`,
  )
  return res.data.data
}
```

- [ ] **Step 2: Add `auth` to `SourceRepo`** (`web/src/api/repositories.ts`)

After `export type RepoVisibility = ...`:

```ts
/** Where a repository's GitHub credentials come from. */
export type RepoAuth = 'token' | 'app' | 'none'
```

In `SourceRepo`, after `has_token: boolean`:

```ts
  /** Set on catalog and project responses; absent on work item responses. */
  auth?: RepoAuth
```

- [ ] **Step 3: Typecheck**

Run: `nix develop -c sh -c 'cd web && npm run typecheck'`
Expected: no errors.

- [ ] **Step 4: Commit**

```bash
git add web/src/api/githubApp.ts web/src/api/repositories.ts
git commit -m "Add GitHub App API client"
```

---

### Task 2: Pure helpers

**Files:**
- Create: `web/src/utils/githubApp.ts`, `web/src/utils/githubApp.test.ts`
- Modify: `web/src/utils/apiError.ts`; Create: `web/src/utils/apiError.test.ts`

- [ ] **Step 1: Write the failing tests** (`web/src/utils/githubApp.test.ts`)

```ts
import { describe, it, expect } from 'vitest'
import type { GitHubAppRepo } from '@/api/githubApp'
import {
  filterAppRepos,
  installationStatusColor,
  isInstallReturn,
  showAppNotFoundHint,
  ungrantedNamespaces,
  withoutInstallReturn,
} from './githubApp'

const repo = (full_name: string): GitHubAppRepo => ({
  full_name, url: `https://github.com/${full_name}`, description: '', private: false, archived: false, registered: false,
})

describe('filterAppRepos', () => {
  it('filters by full name, case-insensitively, and sorts', () => {
    const repos = [repo('acme/web'), repo('Acme/API'), repo('other/api')]
    expect(filterAppRepos(repos, '').map((r) => r.full_name)).toEqual(['Acme/API', 'acme/web', 'other/api'])
    expect(filterAppRepos(repos, ' API ').map((r) => r.full_name)).toEqual(['Acme/API', 'other/api'])
    expect(filterAppRepos(repos, 'zzz')).toEqual([])
  })
})

describe('ungrantedNamespaces', () => {
  it('drops granted namespaces and sorts by name', () => {
    const all = [
      { slug: 'b', display_name: 'Beta' },
      { slug: 'a', display_name: 'alpha' },
      { slug: 'c', display_name: 'Gamma' },
    ]
    expect(ungrantedNamespaces(all, [{ slug: 'c', name: 'Gamma' }]).map((n) => n.slug)).toEqual(['a', 'b'])
  })
})

describe('showAppNotFoundHint', () => {
  it('is true only for a not-found sync on an App-covered repository', () => {
    expect(showAppNotFoundHint({ auth: 'app', sync_status: 'error', sync_error: 'repo_not_found' })).toBe(true)
    expect(showAppNotFoundHint({ auth: 'none', sync_status: 'error', sync_error: 'repo_not_found' })).toBe(false)
    expect(showAppNotFoundHint({ auth: 'app', sync_status: 'error', sync_error: 'repo_rate_limited' })).toBe(false)
    expect(showAppNotFoundHint({ auth: 'app', sync_status: 'ok', sync_error: null })).toBe(false)
    expect(showAppNotFoundHint({ sync_status: 'error', sync_error: 'repo_not_found' })).toBe(false)
  })
})

describe('install return marker', () => {
  it('detects and strips github_app=installed', () => {
    const params = new URLSearchParams('github_app=installed&tab=x')
    expect(isInstallReturn(params)).toBe(true)
    expect(isInstallReturn(new URLSearchParams('github_app=other'))).toBe(false)
    const stripped = withoutInstallReturn(params)
    expect(stripped.toString()).toBe('tab=x')
    expect(params.get('github_app')).toBe('installed') // input left unchanged
  })
})

describe('installationStatusColor', () => {
  it('maps each status to a badge color', () => {
    expect(installationStatusColor('active')).toBe('green')
    expect(installationStatusColor('suspended')).toBe('yellow')
    expect(installationStatusColor('removed')).toBe('gray')
  })
})
```

`web/src/utils/apiError.test.ts`:

```ts
import { describe, it, expect } from 'vitest'
import { AxiosError, type AxiosResponse } from 'axios'
import { getErrorKey } from './apiError'

function apiError(data: unknown): AxiosError {
  return new AxiosError('failed', 'ERR_BAD_REQUEST', undefined, undefined, { data, status: 409 } as AxiosResponse)
}

describe('getErrorKey', () => {
  it('returns the error_key of an API error', () => {
    expect(getErrorKey(apiError({ error: { code: 'CONFLICT', error_key: 'repo_url_in_use' } }))).toBe('repo_url_in_use')
  })
  it('returns undefined without one', () => {
    expect(getErrorKey(apiError({ error: { code: 'CONFLICT' } }))).toBeUndefined()
    expect(getErrorKey(new Error('plain'))).toBeUndefined()
  })
})
```

- [ ] **Step 2: Run them and see them fail**

Run: `nix develop -c sh -c 'cd web && npx vitest run src/utils/githubApp.test.ts src/utils/apiError.test.ts'`
Expected: FAIL, cannot resolve `./githubApp` / `getErrorKey` is not exported.

- [ ] **Step 3: Implement `web/src/utils/githubApp.ts`**

```ts
import type { GitHubAppRepo, GitHubInstallationGrant, GitHubInstallationStatus } from '@/api/githubApp'
import type { SourceRepo } from '@/api/repositories'

/** The query parameter GitHub's setup redirect carries back (the App's Setup URL sets it). */
const INSTALL_RETURN_PARAM = 'github_app'
const INSTALL_RETURN_VALUE = 'installed'

/** Repositories whose full name contains query (case-insensitive), sorted by full name. */
export function filterAppRepos(repos: GitHubAppRepo[], query: string): GitHubAppRepo[] {
  const q = query.trim().toLowerCase()
  return repos
    .filter((r) => !q || r.full_name.toLowerCase().includes(q))
    .sort((a, b) => a.full_name.localeCompare(b.full_name, undefined, { sensitivity: 'base' }))
}

/** Namespaces not yet granted the installation, sorted by name: the grant select's options. */
export function ungrantedNamespaces<T extends { slug: string; display_name: string }>(
  all: T[],
  granted: GitHubInstallationGrant[],
): T[] {
  const taken = new Set(granted.map((g) => g.slug))
  return all
    .filter((n) => !taken.has(n.slug))
    .sort((a, b) => a.display_name.localeCompare(b.display_name, undefined, { sensitivity: 'base' }))
}

/** A not-found sync on an App-covered repository: the installation may not include it. */
export function showAppNotFoundHint(repo: Pick<SourceRepo, 'auth' | 'sync_status' | 'sync_error'>): boolean {
  return repo.auth === 'app' && repo.sync_status === 'error' && repo.sync_error === 'repo_not_found'
}

/** Whether the page was reached through the App's Setup URL after an install or update. */
export function isInstallReturn(params: URLSearchParams): boolean {
  return params.get(INSTALL_RETURN_PARAM) === INSTALL_RETURN_VALUE
}

/** A copy of params without the install-return marker. */
export function withoutInstallReturn(params: URLSearchParams): URLSearchParams {
  const next = new URLSearchParams(params)
  next.delete(INSTALL_RETURN_PARAM)
  return next
}

export function installationStatusColor(status: GitHubInstallationStatus): 'green' | 'yellow' | 'gray' {
  switch (status) {
    case 'active':
      return 'green'
    case 'suspended':
      return 'yellow'
    default:
      return 'gray'
  }
}
```

Append to `web/src/utils/apiError.ts`:

```ts
/** The `error_key` of an API error response, or undefined. */
export function getErrorKey(err: unknown): string | undefined {
  if (!isAxiosError<APIErrorBody>(err)) return undefined
  return err.response?.data?.error?.error_key
}
```

- [ ] **Step 4: Run the tests**

Run: `nix develop -c sh -c 'cd web && npx vitest run src/utils/githubApp.test.ts src/utils/apiError.test.ts'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/githubApp.ts web/src/utils/githubApp.test.ts web/src/utils/apiError.ts web/src/utils/apiError.test.ts
git commit -m "Add GitHub App UI helpers"
```

---

### Task 3: Query hooks

**Files:**
- Create: `web/src/hooks/useGitHubApp.ts`

- [ ] **Step 1: Create the hooks**

```ts
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  getGitHubApp,
  grantGitHubInstallation,
  listGitHubInstallationRepos,
  listNamespaceGitHubInstallations,
  reconcileGitHubApp,
  revokeGitHubInstallation,
} from '@/api/githubApp'

const appKey = ['admin', 'github-app']
const namespaceInstallationsKey = (slug: string) => ['namespaces', slug, 'github-installations']
const installationReposKey = (slug: string, installationId: string) =>
  ['namespaces', slug, 'github-installations', installationId, 'repositories']

// --- System admin ---

export function useGitHubApp() {
  return useQuery({ queryKey: appKey, queryFn: getGitHubApp })
}

export function useReconcileGitHubApp() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: reconcileGitHubApp,
    onSuccess: (view) => {
      qc.setQueryData(appKey, view)
      // Statuses feed the catalogs' auth badges and the pickers.
      qc.invalidateQueries({ queryKey: ['namespaces'] })
    },
  })
}

/** Grants change which repositories the App covers, so namespace catalogs refetch too. */
function useGrantChange(fn: (installationId: string, slug: string) => Promise<void>) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ installationId, slug }: { installationId: string; slug: string }) => fn(installationId, slug),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: appKey })
      qc.invalidateQueries({ queryKey: ['namespaces'] })
    },
  })
}

export function useGrantGitHubInstallation() {
  return useGrantChange(grantGitHubInstallation)
}

export function useRevokeGitHubInstallation() {
  return useGrantChange(revokeGitHubInstallation)
}

// --- Namespace owners/admins ---

/** Installations granted to the namespace. Only managers may call it, so pass enabled = canManage. */
export function useNamespaceGitHubInstallations(slug: string, enabled: boolean) {
  return useQuery({
    queryKey: namespaceInstallationsKey(slug),
    queryFn: () => listNamespaceGitHubInstallations(slug),
    enabled: enabled && !!slug,
  })
}

/** An installation's repositories. Each fetch calls GitHub, so results stay fresh for a minute. */
export function useGitHubInstallationRepos(slug: string, installationId: string | null) {
  return useQuery({
    queryKey: installationReposKey(slug, installationId ?? ''),
    queryFn: () => listGitHubInstallationRepos(slug, installationId as string),
    enabled: !!slug && !!installationId,
    staleTime: 60_000,
    retry: false,
  })
}
```

- [ ] **Step 2: Typecheck**

Run: `nix develop -c sh -c 'cd web && npm run typecheck'`
Expected: no errors.

- [ ] **Step 3: Commit**

```bash
git add web/src/hooks/useGitHubApp.ts
git commit -m "Add GitHub App query hooks"
```

---

### Task 4: Strings in every locale

**Files:**
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`

The keys go in three groups: `githubApp.*` and the new `repositories.*` keys after `"repositories.formPlaceholder"`, and the `errors.*` keys after `"errors.repo_fetch_failed"`. A one-off script inserts them as lines after those anchors in each file, so the files keep their layout.

- [ ] **Step 1: Write the script to `/tmp/add_github_app_i18n.py`** (not committed)

```python
import json, sys

UI_KEYS = [
    "githubApp.title", "githubApp.description", "githubApp.notConfigured", "githubApp.install",
    "githubApp.refresh", "githubApp.refreshFailed", "githubApp.noInstallations", "githubApp.grantedTo",
    "githubApp.noGrants", "githubApp.grantLabel", "githubApp.grantPlaceholder", "githubApp.grantFailed",
    "githubApp.revoke", "githubApp.revokeTitle", "githubApp.revokeConfirm", "githubApp.revokeAction",
    "githubApp.status.active", "githubApp.status.suspended", "githubApp.status.removed",
    "githubApp.accountType.User", "githubApp.accountType.Organization",
    "githubApp.selection.all", "githubApp.selection.selected",
    "githubApp.addFromGitHub", "githubApp.pickerTitle", "githubApp.pickerInstallation", "githubApp.pickerSearch",
    "githubApp.pickerSearchPlaceholder", "githubApp.pickerEmpty", "githubApp.pickerLoadFailed",
    "githubApp.pickerRegistered", "githubApp.pickerTruncated", "githubApp.pickerAdd",
    "repositories.authApp", "repositories.tokenNotNeeded", "repositories.appNotFoundHint",
]
ERROR_KEYS = [
    "errors.github_app_not_configured", "errors.github_app_installation_inactive",
    "errors.github_app_installation_unavailable", "errors.repo_app_unavailable",
]

T = {
"en": [
 "GitHub App",
 "Let namespaces sync private repositories and add repositories through this instance's GitHub App, instead of storing an access token for each repository.",
 "The GitHub App is not configured. Set GITHUB_APP_CLIENT_ID, GITHUB_APP_SLUG and GITHUB_APP_PRIVATE_KEY (or GITHUB_APP_PRIVATE_KEY_FILE) on the API server and the worker, then restart them. MANUAL_INSTALL.md describes how to register the App.",
 "Install on GitHub", "Refresh", "Could not refresh the installations.",
 "No installations yet. Install the App on a GitHub account, then refresh.",
 "Namespaces:", "None", "Grant {{account}} to a namespace", "Grant to a namespace…",
 "Could not update the installation's namespaces.", "Revoke from {{name}}", "Revoke installation",
 "Stop {{name}} using {{account}}? Its private repositories owned by {{account}} will fail to sync unless they have an access token.",
 "Revoke", "Active", "Suspended", "Removed", "User", "Organization", "All repositories", "Selected repositories",
 "Add from GitHub", "Add repositories from GitHub", "GitHub account", "Search", "Filter by name",
 "No repositories match.", "Could not load the installation's repositories.", "Already added",
 "Only the first 1,000 repositories are listed.", "Add selected ({{n}})",
 "GitHub App",
 "Not needed: this instance's GitHub App covers this repository's owner. A token entered here takes precedence.",
 "The GitHub App installation may not include this repository.",
],
"en_err": [
 "The GitHub App is not configured on this instance.",
 "Only an active installation can be granted to a namespace.",
 "GitHub no longer lets Weaver use this installation. Refresh the installations in System Settings.",
 "The GitHub App installation for this repository was removed or suspended, or GitHub rejected the App's credentials.",
],
"de": [
 "GitHub-App",
 "Namensräume können private Repositorys über die GitHub-App dieser Instanz synchronisieren und hinzufügen, statt für jedes Repository ein Zugangstoken zu speichern.",
 "Die GitHub-App ist nicht konfiguriert. Setzen Sie GITHUB_APP_CLIENT_ID, GITHUB_APP_SLUG und GITHUB_APP_PRIVATE_KEY (oder GITHUB_APP_PRIVATE_KEY_FILE) auf dem API-Server und dem Worker und starten Sie beide neu. MANUAL_INSTALL.md beschreibt die Registrierung der App.",
 "Auf GitHub installieren", "Aktualisieren", "Die Installationen konnten nicht aktualisiert werden.",
 "Noch keine Installationen. Installieren Sie die App in einem GitHub-Konto und aktualisieren Sie dann.",
 "Namensräume:", "Keine", "{{account}} einem Namensraum freigeben", "Einem Namensraum freigeben…",
 "Die Namensräume der Installation konnten nicht aktualisiert werden.", "Freigabe für {{name}} entziehen", "Installation entziehen",
 "Soll {{name}} {{account}} nicht mehr verwenden? Private Repositorys von {{account}} lassen sich dann nur mit einem Zugangstoken synchronisieren.",
 "Entziehen", "Aktiv", "Gesperrt", "Entfernt", "Benutzer", "Organisation", "Alle Repositorys", "Ausgewählte Repositorys",
 "Von GitHub hinzufügen", "Repositorys von GitHub hinzufügen", "GitHub-Konto", "Suchen", "Nach Namen filtern",
 "Keine passenden Repositorys.", "Die Repositorys der Installation konnten nicht geladen werden.", "Bereits hinzugefügt",
 "Es werden nur die ersten 1.000 Repositorys angezeigt.", "Auswahl hinzufügen ({{n}})",
 "GitHub-App",
 "Nicht nötig: Die GitHub-App dieser Instanz deckt den Besitzer dieses Repositorys ab. Ein hier eingegebenes Token hat Vorrang.",
 "Die Installation der GitHub-App umfasst dieses Repository möglicherweise nicht.",
],
"de_err": [
 "Die GitHub-App ist auf dieser Instanz nicht konfiguriert.",
 "Nur eine aktive Installation kann einem Namensraum freigegeben werden.",
 "GitHub erlaubt Weaver diese Installation nicht mehr. Aktualisieren Sie die Installationen in den Systemeinstellungen.",
 "Die Installation der GitHub-App für dieses Repository wurde entfernt oder gesperrt, oder GitHub hat die Zugangsdaten der App abgelehnt.",
],
"es": [
 "Aplicación de GitHub",
 "Permite que los espacios de nombres sincronicen y añadan repositorios privados mediante la aplicación de GitHub de esta instancia, en lugar de guardar un token de acceso por repositorio.",
 "La aplicación de GitHub no está configurada. Define GITHUB_APP_CLIENT_ID, GITHUB_APP_SLUG y GITHUB_APP_PRIVATE_KEY (o GITHUB_APP_PRIVATE_KEY_FILE) en el servidor de la API y en el worker, y reinícialos. MANUAL_INSTALL.md explica cómo registrar la aplicación.",
 "Instalar en GitHub", "Actualizar", "No se pudieron actualizar las instalaciones.",
 "Aún no hay instalaciones. Instala la aplicación en una cuenta de GitHub y luego actualiza.",
 "Espacios de nombres:", "Ninguno", "Conceder {{account}} a un espacio de nombres", "Conceder a un espacio de nombres…",
 "No se pudieron actualizar los espacios de nombres de la instalación.", "Retirar de {{name}}", "Retirar instalación",
 "¿Dejar que {{name}} deje de usar {{account}}? Sus repositorios privados de {{account}} no se sincronizarán salvo que tengan un token de acceso.",
 "Retirar", "Activa", "Suspendida", "Eliminada", "Usuario", "Organización", "Todos los repositorios", "Repositorios seleccionados",
 "Añadir desde GitHub", "Añadir repositorios desde GitHub", "Cuenta de GitHub", "Buscar", "Filtrar por nombre",
 "Ningún repositorio coincide.", "No se pudieron cargar los repositorios de la instalación.", "Ya añadido",
 "Solo se muestran los primeros 1.000 repositorios.", "Añadir seleccionados ({{n}})",
 "Aplicación de GitHub",
 "No es necesario: la aplicación de GitHub de esta instancia cubre al propietario de este repositorio. Un token introducido aquí tiene prioridad.",
 "Es posible que la instalación de la aplicación de GitHub no incluya este repositorio.",
],
"es_err": [
 "La aplicación de GitHub no está configurada en esta instancia.",
 "Solo se puede conceder una instalación activa a un espacio de nombres.",
 "GitHub ya no permite a Weaver usar esta instalación. Actualiza las instalaciones en la configuración del sistema.",
 "La instalación de la aplicación de GitHub de este repositorio se eliminó o suspendió, o GitHub rechazó las credenciales de la aplicación.",
],
"fr": [
 "Application GitHub",
 "Permet aux espaces de noms de synchroniser et d'ajouter des dépôts privés via l'application GitHub de cette instance, au lieu d'enregistrer un jeton d'accès par dépôt.",
 "L'application GitHub n'est pas configurée. Définissez GITHUB_APP_CLIENT_ID, GITHUB_APP_SLUG et GITHUB_APP_PRIVATE_KEY (ou GITHUB_APP_PRIVATE_KEY_FILE) sur le serveur d'API et le worker, puis redémarrez-les. MANUAL_INSTALL.md explique comment enregistrer l'application.",
 "Installer sur GitHub", "Actualiser", "Impossible d'actualiser les installations.",
 "Aucune installation pour l'instant. Installez l'application sur un compte GitHub, puis actualisez.",
 "Espaces de noms :", "Aucun", "Accorder {{account}} à un espace de noms", "Accorder à un espace de noms…",
 "Impossible de mettre à jour les espaces de noms de l'installation.", "Retirer à {{name}}", "Retirer l'installation",
 "Empêcher {{name}} d'utiliser {{account}} ? Ses dépôts privés appartenant à {{account}} ne se synchroniseront plus sans jeton d'accès.",
 "Retirer", "Activée", "Suspendue", "Supprimée", "Utilisateur", "Organisation", "Tous les dépôts", "Dépôts sélectionnés",
 "Ajouter depuis GitHub", "Ajouter des dépôts depuis GitHub", "Compte GitHub", "Rechercher", "Filtrer par nom",
 "Aucun dépôt ne correspond.", "Impossible de charger les dépôts de l'installation.", "Déjà ajouté",
 "Seuls les 1 000 premiers dépôts sont affichés.", "Ajouter la sélection ({{n}})",
 "Application GitHub",
 "Inutile : l'application GitHub de cette instance couvre le propriétaire de ce dépôt. Un jeton saisi ici est prioritaire.",
 "L'installation de l'application GitHub n'inclut peut-être pas ce dépôt.",
],
"fr_err": [
 "L'application GitHub n'est pas configurée sur cette instance.",
 "Seule une installation active peut être accordée à un espace de noms.",
 "GitHub n'autorise plus Weaver à utiliser cette installation. Actualisez les installations dans les paramètres système.",
 "L'installation de l'application GitHub de ce dépôt a été supprimée ou suspendue, ou GitHub a refusé les identifiants de l'application.",
],
"pt": [
 "Aplicativo do GitHub",
 "Permite que os namespaces sincronizem e adicionem repositórios privados pelo aplicativo do GitHub desta instância, em vez de guardar um token de acesso por repositório.",
 "O aplicativo do GitHub não está configurado. Defina GITHUB_APP_CLIENT_ID, GITHUB_APP_SLUG e GITHUB_APP_PRIVATE_KEY (ou GITHUB_APP_PRIVATE_KEY_FILE) no servidor da API e no worker e reinicie-os. O MANUAL_INSTALL.md explica como registrar o aplicativo.",
 "Instalar no GitHub", "Atualizar", "Não foi possível atualizar as instalações.",
 "Nenhuma instalação ainda. Instale o aplicativo em uma conta do GitHub e depois atualize.",
 "Namespaces concedidos:", "Nenhum", "Conceder {{account}} a um namespace", "Conceder a um namespace…",
 "Não foi possível atualizar os namespaces da instalação.", "Revogar de {{name}}", "Revogar instalação",
 "Impedir que {{name}} use {{account}}? Os repositórios privados de {{account}} não serão sincronizados sem um token de acesso.",
 "Revogar", "Ativa", "Suspensa", "Removida", "Usuário", "Organização", "Todos os repositórios", "Repositórios selecionados",
 "Adicionar do GitHub", "Adicionar repositórios do GitHub", "Conta do GitHub", "Pesquisar", "Filtrar por nome",
 "Nenhum repositório corresponde.", "Não foi possível carregar os repositórios da instalação.", "Já adicionado",
 "Apenas os primeiros 1.000 repositórios são listados.", "Adicionar selecionados ({{n}})",
 "Aplicativo do GitHub",
 "Não é necessário: o aplicativo do GitHub desta instância cobre o proprietário deste repositório. Um token informado aqui tem prioridade.",
 "A instalação do aplicativo do GitHub pode não incluir este repositório.",
],
"pt_err": [
 "O aplicativo do GitHub não está configurado nesta instância.",
 "Somente uma instalação ativa pode ser concedida a um namespace.",
 "O GitHub não permite mais que o Weaver use esta instalação. Atualize as instalações nas configurações do sistema.",
 "A instalação do aplicativo do GitHub deste repositório foi removida ou suspensa, ou o GitHub recusou as credenciais do aplicativo.",
],
"ja": [
 "GitHub アプリ",
 "リポジトリごとにアクセストークンを保存する代わりに、このインスタンスの GitHub アプリを使って、ネームスペースがプライベートリポジトリを同期・追加できるようにします。",
 "GitHub アプリが設定されていません。API サーバーとワーカーに GITHUB_APP_CLIENT_ID、GITHUB_APP_SLUG、GITHUB_APP_PRIVATE_KEY(または GITHUB_APP_PRIVATE_KEY_FILE)を設定して再起動してください。アプリの登録方法は MANUAL_INSTALL.md にあります。",
 "GitHub にインストール", "更新", "インストールを更新できませんでした。",
 "インストールはまだありません。GitHub アカウントにアプリをインストールしてから更新してください。",
 "ネームスペース:", "なし", "{{account}} をネームスペースに許可", "ネームスペースに許可…",
 "インストールのネームスペースを更新できませんでした。", "{{name}} から取り消す", "インストールの取り消し",
 "{{name}} による {{account}} の利用を停止しますか? {{account}} が所有するプライベートリポジトリは、アクセストークンがない限り同期できなくなります。",
 "取り消す", "有効", "停止中", "削除済み", "ユーザー", "組織", "すべてのリポジトリ", "選択したリポジトリ",
 "GitHub から追加", "GitHub からリポジトリを追加", "GitHub アカウント", "検索", "名前で絞り込み",
 "一致するリポジトリはありません。", "インストールのリポジトリを読み込めませんでした。", "追加済み",
 "最初の 1,000 件のリポジトリのみ表示しています。", "選択項目を追加 ({{n}})",
 "GitHub アプリ",
 "不要です: このインスタンスの GitHub アプリがこのリポジトリの所有者をカバーしています。ここに入力したトークンが優先されます。",
 "GitHub アプリのインストールにこのリポジトリが含まれていない可能性があります。",
],
"ja_err": [
 "このインスタンスでは GitHub アプリが設定されていません。",
 "ネームスペースに許可できるのは有効なインストールだけです。",
 "GitHub は Weaver によるこのインストールの利用を許可しなくなりました。システム設定でインストールを更新してください。",
 "このリポジトリの GitHub アプリのインストールが削除または停止されたか、GitHub がアプリの認証情報を拒否しました。",
],
"ko": [
 "GitHub 앱",
 "저장소마다 액세스 토큰을 저장하는 대신, 이 인스턴스의 GitHub 앱을 통해 네임스페이스가 비공개 저장소를 동기화하고 추가할 수 있게 합니다.",
 "GitHub 앱이 구성되지 않았습니다. API 서버와 워커에 GITHUB_APP_CLIENT_ID, GITHUB_APP_SLUG, GITHUB_APP_PRIVATE_KEY(또는 GITHUB_APP_PRIVATE_KEY_FILE)를 설정한 뒤 다시 시작하세요. 앱 등록 방법은 MANUAL_INSTALL.md에 있습니다.",
 "GitHub에 설치", "새로 고침", "설치를 새로 고칠 수 없습니다.",
 "아직 설치가 없습니다. GitHub 계정에 앱을 설치한 뒤 새로 고치세요.",
 "네임스페이스:", "없음", "{{account}}을(를) 네임스페이스에 허용", "네임스페이스에 허용…",
 "설치의 네임스페이스를 업데이트할 수 없습니다.", "{{name}}에서 취소", "설치 취소",
 "{{name}}이(가) {{account}}을(를) 더 이상 사용하지 않게 할까요? {{account}} 소유의 비공개 저장소는 액세스 토큰이 없으면 동기화되지 않습니다.",
 "취소하기", "활성", "일시 중지됨", "제거됨", "사용자", "조직", "모든 저장소", "선택한 저장소",
 "GitHub에서 추가", "GitHub에서 저장소 추가", "GitHub 계정", "검색", "이름으로 필터",
 "일치하는 저장소가 없습니다.", "설치의 저장소를 불러올 수 없습니다.", "이미 추가됨",
 "처음 1,000개의 저장소만 표시됩니다.", "선택 항목 추가 ({{n}})",
 "GitHub 앱",
 "필요 없음: 이 인스턴스의 GitHub 앱이 이 저장소의 소유자를 포함합니다. 여기에 입력한 토큰이 우선합니다.",
 "GitHub 앱 설치에 이 저장소가 포함되지 않았을 수 있습니다.",
],
"ko_err": [
 "이 인스턴스에는 GitHub 앱이 구성되지 않았습니다.",
 "활성 설치만 네임스페이스에 허용할 수 있습니다.",
 "GitHub가 더 이상 Weaver의 이 설치 사용을 허용하지 않습니다. 시스템 설정에서 설치를 새로 고치세요.",
 "이 저장소의 GitHub 앱 설치가 제거 또는 일시 중지되었거나, GitHub가 앱 자격 증명을 거부했습니다.",
],
"zh": [
 "GitHub 应用",
 "让命名空间通过本实例的 GitHub 应用同步和添加私有仓库，而无需为每个仓库保存访问令牌。",
 "尚未配置 GitHub 应用。请在 API 服务器和 worker 上设置 GITHUB_APP_CLIENT_ID、GITHUB_APP_SLUG 和 GITHUB_APP_PRIVATE_KEY(或 GITHUB_APP_PRIVATE_KEY_FILE)，然后重启它们。注册应用的方法见 MANUAL_INSTALL.md。",
 "在 GitHub 上安装", "刷新", "无法刷新安装。",
 "尚无安装。请在 GitHub 账号上安装应用，然后刷新。",
 "命名空间：", "无", "将 {{account}} 授权给命名空间", "授权给命名空间…",
 "无法更新安装的命名空间。", "撤销 {{name}} 的授权", "撤销安装",
 "停止 {{name}} 使用 {{account}}？除非配置了访问令牌，否则其属于 {{account}} 的私有仓库将无法同步。",
 "撤销", "有效", "已暂停", "已移除", "用户", "组织", "所有仓库", "所选仓库",
 "从 GitHub 添加", "从 GitHub 添加仓库", "GitHub 账号", "搜索", "按名称筛选",
 "没有匹配的仓库。", "无法加载安装的仓库。", "已添加",
 "仅列出前 1,000 个仓库。", "添加所选 ({{n}})",
 "GitHub 应用",
 "无需填写：本实例的 GitHub 应用已覆盖此仓库的所有者。在此填写的令牌优先。",
 "GitHub 应用的安装可能不包含此仓库。",
],
"zh_err": [
 "此实例未配置 GitHub 应用。",
 "只有有效的安装才能授权给命名空间。",
 "GitHub 已不再允许 Weaver 使用此安装。请在系统设置中刷新安装。",
 "此仓库的 GitHub 应用安装已被移除或暂停，或 GitHub 拒绝了应用的凭据。",
],
"ar": [
 "تطبيق GitHub",
 "يتيح لمساحات الأسماء مزامنة المستودعات الخاصة وإضافتها عبر تطبيق GitHub الخاص بهذه النسخة، بدلًا من حفظ رمز وصول لكل مستودع.",
 "تطبيق GitHub غير مُعدّ. اضبط GITHUB_APP_CLIENT_ID وGITHUB_APP_SLUG وGITHUB_APP_PRIVATE_KEY (أو GITHUB_APP_PRIVATE_KEY_FILE) على خادم الواجهة البرمجية والعامل، ثم أعد تشغيلهما. يشرح الملف MANUAL_INSTALL.md كيفية تسجيل التطبيق.",
 "التثبيت على GitHub", "تحديث", "تعذّر تحديث التثبيتات.",
 "لا توجد تثبيتات بعد. ثبّت التطبيق على حساب GitHub ثم حدّث.",
 "مساحات الأسماء:", "لا شيء", "منح {{account}} لمساحة أسماء", "منح لمساحة أسماء…",
 "تعذّر تحديث مساحات أسماء التثبيت.", "سحب من {{name}}", "سحب التثبيت",
 "هل تريد إيقاف استخدام {{name}} لـ {{account}}؟ لن تُزامَن مستودعاتها الخاصة المملوكة لـ {{account}} إلا برمز وصول.",
 "سحب", "نشط", "معلّق", "مُزال", "مستخدم", "مؤسسة", "كل المستودعات", "المستودعات المحددة",
 "إضافة من GitHub", "إضافة مستودعات من GitHub", "حساب GitHub", "بحث", "تصفية بالاسم",
 "لا توجد مستودعات مطابقة.", "تعذّر تحميل مستودعات التثبيت.", "مُضاف بالفعل",
 "تُعرض أول 1000 مستودع فقط.", "إضافة المحدد ({{n}})",
 "تطبيق GitHub",
 "غير مطلوب: يغطي تطبيق GitHub الخاص بهذه النسخة مالك هذا المستودع. الرمز المُدخل هنا له الأولوية.",
 "قد لا يتضمن تثبيت تطبيق GitHub هذا المستودع.",
],
"ar_err": [
 "تطبيق GitHub غير مُعدّ على هذه النسخة.",
 "يمكن منح التثبيت النشط فقط لمساحة أسماء.",
 "لم يعد GitHub يسمح لـ Weaver باستخدام هذا التثبيت. حدّث التثبيتات في إعدادات النظام.",
 "أُزيل تثبيت تطبيق GitHub لهذا المستودع أو عُلّق، أو رفض GitHub بيانات اعتماد التطبيق.",
],
}

def insert_after(lines, anchor_key, pairs):
    prefix = '  "' + anchor_key + '":'
    idx = next(i for i, l in enumerate(lines) if l.startswith(prefix))
    if not lines[idx].rstrip().endswith(','):
        lines[idx] = lines[idx].rstrip('\n') + ',\n'
    new = ['  ' + json.dumps(k, ensure_ascii=False) + ': ' + json.dumps(v, ensure_ascii=False) + ',\n' for k, v in pairs]
    lines[idx + 1:idx + 1] = new

for lang in ["en", "ar", "de", "es", "fr", "ja", "ko", "pt", "zh"]:
    ui, err = T[lang], T[lang + "_err"]
    assert len(ui) == len(UI_KEYS) and len(err) == len(ERROR_KEYS), lang
    path = f"web/src/i18n/{lang}.json"
    lines = open(path, encoding="utf-8").readlines()
    insert_after(lines, "repositories.formPlaceholder", list(zip(UI_KEYS, ui)))
    insert_after(lines, "errors.repo_fetch_failed", list(zip(ERROR_KEYS, err)))
    text = "".join(lines)
    json.loads(text)  # still valid JSON
    open(path, "w", encoding="utf-8").write(text)
print("ok")
```

- [ ] **Step 2: Run it from the repo root**

Run: `python3 /tmp/add_github_app_i18n.py`
Expected: `ok`.

- [ ] **Step 3: Run the i18n suite**

Run: `nix develop -c sh -c 'cd web && npx vitest run src/i18n/i18n.test.ts'`
Expected: PASS. If a value is reported as untranslated, reword that locale's value; if a key is reported missing or extra, the anchor line differed in that file: fix the file, not the suite.

- [ ] **Step 4: Commit**

```bash
git add web/src/i18n/
git commit -m "Add GitHub App strings in every locale"
```

---

### Task 5: Integrations card

**Files:**
- Create: `web/src/components/githubApp/GitHubAppCard.tsx`
- Modify: `web/src/pages/SystemIntegrationsPage.tsx`

- [ ] **Step 1: Create `web/src/components/githubApp/GitHubAppCard.tsx`**

```tsx
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useSearchParams } from 'react-router-dom'
import { ExternalLink, RefreshCw, X } from 'lucide-react'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import {
  useGitHubApp,
  useGrantGitHubInstallation,
  useReconcileGitHubApp,
  useRevokeGitHubInstallation,
} from '@/hooks/useGitHubApp'
import { useAdminNamespaces } from '@/hooks/useAdmin'
import type { GitHubInstallationGrant, GitHubInstallationView } from '@/api/githubApp'
import { getLocalizedError } from '@/utils/apiError'
import { installationStatusColor, isInstallReturn, ungrantedNamespaces, withoutInstallReturn } from '@/utils/githubApp'

/** System Settings → Integrations: the GitHub App's installations and their namespace grants. */
export function GitHubAppCard() {
  const { t } = useTranslation()
  const { data: app, isLoading } = useGitHubApp()
  const reconcile = useReconcileGitHubApp()
  const [searchParams, setSearchParams] = useSearchParams()
  const [error, setError] = useState('')
  const installReturnHandled = useRef(false)

  function refresh() {
    setError('')
    reconcile.mutate(undefined, {
      onError: (err) => setError(getLocalizedError(err, t, 'githubApp.refreshFailed')),
    })
  }

  // GitHub sends the admin back here (the App's Setup URL) after an install
  // or update; pick up the change once and drop the marker from the URL.
  useEffect(() => {
    if (installReturnHandled.current || !app?.configured || !isInstallReturn(searchParams)) return
    installReturnHandled.current = true
    setSearchParams(withoutInstallReturn(searchParams), { replace: true })
    reconcile.mutate(undefined, {
      onError: (err) => setError(getLocalizedError(err, t, 'githubApp.refreshFailed')),
    })
  }, [app?.configured, searchParams, setSearchParams, reconcile, t])

  return (
    <section className="rounded-lg border border-gray-200 dark:border-gray-700 p-6 space-y-4" aria-labelledby="github-app-title">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h3 id="github-app-title" className="text-base font-semibold text-gray-900 dark:text-gray-100">
            {t('githubApp.title')}
          </h3>
          <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('githubApp.description')}</p>
        </div>
        {app?.configured && (
          <div className="flex shrink-0 items-center gap-2">
            <Button
              variant="secondary"
              size="sm"
              className="inline-flex items-center gap-1"
              onClick={refresh}
              disabled={reconcile.isPending}
            >
              <RefreshCw className="w-4 h-4" aria-hidden="true" />
              {t('githubApp.refresh')}
            </Button>
            <a
              href={app.install_url}
              className="inline-flex items-center gap-1 rounded-md bg-indigo-600 px-2.5 py-1.5 text-xs font-medium text-white hover:bg-indigo-700"
            >
              <ExternalLink className="w-4 h-4" aria-hidden="true" />
              {t('githubApp.install')}
            </a>
          </div>
        )}
      </div>

      {isLoading ? (
        <div className="flex justify-center py-4">
          <Spinner />
        </div>
      ) : !app?.configured ? (
        <p className="text-sm text-gray-600 dark:text-gray-300">{t('githubApp.notConfigured')}</p>
      ) : app.installations.length === 0 ? (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('githubApp.noInstallations')}</p>
      ) : (
        <ul className="divide-y divide-gray-100 dark:divide-gray-800 rounded-lg border border-gray-200 dark:border-gray-700">
          {app.installations.map((inst) => (
            <InstallationRow key={inst.id} installation={inst} />
          ))}
        </ul>
      )}

      {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}
    </section>
  )
}

function InstallationRow({ installation }: { installation: GitHubInstallationView }) {
  const { t } = useTranslation()
  const grant = useGrantGitHubInstallation()
  const revoke = useRevokeGitHubInstallation()
  const { data, hasNextPage, isFetchingNextPage, fetchNextPage } = useAdminNamespaces('')
  const [revokeTarget, setRevokeTarget] = useState<GitHubInstallationGrant | null>(null)
  const [error, setError] = useState('')

  // The grant select needs every namespace, so load all pages.
  useEffect(() => {
    if (hasNextPage && !isFetchingNextPage) fetchNextPage()
  }, [hasNextPage, isFetchingNextPage, fetchNextPage])

  const options = ungrantedNamespaces(data?.pages.flatMap((p) => p.data) ?? [], installation.namespaces)
  const onError = (err: unknown) => setError(getLocalizedError(err, t, 'githubApp.grantFailed'))

  function handleGrant(slug: string) {
    if (!slug) return
    setError('')
    grant.mutate({ installationId: installation.id, slug }, { onError })
  }

  function handleRevoke() {
    if (!revokeTarget) return
    setError('')
    revoke.mutate(
      { installationId: installation.id, slug: revokeTarget.slug },
      { onSuccess: () => setRevokeTarget(null), onError: (err) => { setRevokeTarget(null); onError(err) } },
    )
  }

  return (
    <li className="px-4 py-3 space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-sm font-medium text-gray-900 dark:text-gray-100">{installation.account_login}</span>
        <span className="text-xs text-gray-500 dark:text-gray-400">{t(`githubApp.accountType.${installation.account_type}`)}</span>
        <Badge color={installationStatusColor(installation.status)}>{t(`githubApp.status.${installation.status}`)}</Badge>
        <span className="text-xs text-gray-500 dark:text-gray-400">{t(`githubApp.selection.${installation.repository_selection}`)}</span>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <span className="text-xs text-gray-500 dark:text-gray-400">{t('githubApp.grantedTo')}</span>
        {installation.namespaces.length === 0 && (
          <span className="text-xs text-gray-400 dark:text-gray-500">{t('githubApp.noGrants')}</span>
        )}
        {installation.namespaces.map((ns) => (
          <span
            key={ns.slug}
            className="inline-flex items-center gap-1 rounded-full bg-gray-100 dark:bg-gray-700 px-2 py-0.5 text-xs text-gray-700 dark:text-gray-200"
          >
            {ns.name}
            <button
              type="button"
              aria-label={t('githubApp.revoke', { name: ns.name })}
              className="text-gray-400 hover:text-red-600 dark:hover:text-red-400"
              onClick={() => setRevokeTarget(ns)}
            >
              <X className="w-3 h-3" aria-hidden="true" />
            </button>
          </span>
        ))}
        {installation.status === 'active' && options.length > 0 && (
          <div className="w-56">
            <Select
              aria-label={t('githubApp.grantLabel', { account: installation.account_login })}
              value=""
              disabled={grant.isPending}
              onChange={(e) => handleGrant(e.target.value)}
            >
              <option value="">{t('githubApp.grantPlaceholder')}</option>
              {options.map((ns) => (
                <option key={ns.slug} value={ns.slug}>
                  {ns.display_name}
                </option>
              ))}
            </Select>
          </div>
        )}
      </div>

      {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}

      <Modal open={!!revokeTarget} onClose={() => setRevokeTarget(null)} title={t('githubApp.revokeTitle')}>
        <p className="text-sm text-gray-600 dark:text-gray-300">
          {t('githubApp.revokeConfirm', { name: revokeTarget?.name ?? '', account: installation.account_login })}
        </p>
        <div className="mt-4 flex justify-end gap-2">
          <Button variant="secondary" onClick={() => setRevokeTarget(null)}>{t('common.cancel')}</Button>
          <Button variant="danger" disabled={revoke.isPending} onClick={handleRevoke}>
            {t('githubApp.revokeAction')}
          </Button>
        </div>
      </Modal>
    </li>
  )
}
```

- [ ] **Step 2: Render it on the Integrations page** (`web/src/pages/SystemIntegrationsPage.tsx`)

Add the import after the `ExpandableConfigCard` import:

```tsx
import { GitHubAppCard } from '@/components/githubApp/GitHubAppCard'
```

and render it after the SMTP card, replacing the file's closing

```tsx
      </ExpandableConfigCard>
    </div>
  )
}
```

with

```tsx
      </ExpandableConfigCard>

      <GitHubAppCard />
    </div>
  )
}
```

- [ ] **Step 3: Typecheck and lint**

Run: `nix develop -c sh -c 'cd web && npm run typecheck && npx eslint src/components/githubApp src/pages/SystemIntegrationsPage.tsx'`
Expected: no errors. If `react-hooks/exhaustive-deps` flags the install-return effect, keep the listed deps (the ref guards re-runs) rather than disabling the rule.

- [ ] **Step 4: Commit**

```bash
git add web/src/components/githubApp/GitHubAppCard.tsx web/src/pages/SystemIntegrationsPage.tsx
git commit -m "Add the GitHub App card to System Settings integrations"
```

---

### Task 6: Repository picker

**Files:**
- Create: `web/src/components/repositories/GitHubRepoPickerModal.tsx`
- Modify: `web/src/components/repositories/RepositoryCatalog.tsx`

- [ ] **Step 1: Create the picker**

```tsx
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { Modal } from '@/components/ui/Modal'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { useGitHubInstallationRepos } from '@/hooks/useGitHubApp'
import { useCreateNamespaceRepo } from '@/hooks/useRepositories'
import type { GitHubInstallation } from '@/api/githubApp'
import { getErrorKey, getLocalizedError } from '@/utils/apiError'
import { filterAppRepos } from '@/utils/githubApp'

interface GitHubRepoPickerModalProps {
  /** Namespace slug ('default' for the System Settings page). */
  slug: string
  /** The installations granted to the namespace; at least one. */
  installations: GitHubInstallation[]
  onClose: () => void
  /** Every selected repository was added (or already was). */
  onAdded: () => void
}

/** Adds repositories to a namespace catalog by picking them from a GitHub App installation. */
export function GitHubRepoPickerModal({ slug, installations, onClose, onAdded }: GitHubRepoPickerModalProps) {
  const { t } = useTranslation()
  const [installationId, setInstallationId] = useState(installations[0]?.id ?? '')
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [failures, setFailures] = useState<Record<string, string>>({})
  const [adding, setAdding] = useState(false)
  const { data, isLoading, error } = useGitHubInstallationRepos(slug, installationId || null)
  const createMutation = useCreateNamespaceRepo(slug)

  const repos = filterAppRepos(data?.repositories ?? [], query)

  function toggle(url: string) {
    setSelected((prev) => {
      const next = new Set(prev)
      if (next.has(url)) next.delete(url)
      else next.add(url)
      return next
    })
  }

  function switchInstallation(id: string) {
    setInstallationId(id)
    setSelected(new Set())
    setFailures({})
  }

  // Adds one repository at a time through the ordinary create endpoint, so
  // normalization, duplicate checks and the sync event all apply. A
  // repository registered meanwhile (repo_url_in_use) counts as added.
  async function handleAdd() {
    setAdding(true)
    setFailures({})
    const failed: Record<string, string> = {}
    for (const url of Array.from(selected)) {
      try {
        await createMutation.mutateAsync({ url })
      } catch (err) {
        if (getErrorKey(err) !== 'repo_url_in_use') {
          failed[url] = getLocalizedError(err, t, 'repositories.saveFailed')
        }
      }
    }
    setAdding(false)
    if (Object.keys(failed).length === 0) {
      onAdded()
      return
    }
    setFailures(failed)
    setSelected(new Set(Object.keys(failed)))
  }

  return (
    <Modal open onClose={onClose} title={t('githubApp.pickerTitle')} size="wide">
      <div className="space-y-4">
        {installations.length > 1 && (
          <Select
            label={t('githubApp.pickerInstallation')}
            value={installationId}
            disabled={adding}
            onChange={(e) => switchInstallation(e.target.value)}
          >
            {installations.map((inst) => (
              <option key={inst.id} value={inst.id}>
                {inst.account_login}
              </option>
            ))}
          </Select>
        )}
        <Input
          label={t('githubApp.pickerSearch')}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder={t('githubApp.pickerSearchPlaceholder')}
          autoFocus
        />

        {isLoading ? (
          <div className="flex justify-center py-6">
            <Spinner />
          </div>
        ) : error ? (
          <p className="text-sm text-red-600 dark:text-red-400">{getLocalizedError(error, t, 'githubApp.pickerLoadFailed')}</p>
        ) : repos.length === 0 ? (
          <p className="py-4 text-center text-sm text-gray-500 dark:text-gray-400">{t('githubApp.pickerEmpty')}</p>
        ) : (
          <ul className="max-h-80 overflow-y-auto divide-y divide-gray-100 dark:divide-gray-800 rounded-lg border border-gray-200 dark:border-gray-700">
            {repos.map((repo) => (
              <li key={repo.url} className="px-3 py-2">
                <label className="flex items-start gap-3 text-sm">
                  <input
                    type="checkbox"
                    className="mt-0.5"
                    checked={repo.registered || selected.has(repo.url)}
                    disabled={repo.registered || adding}
                    onChange={() => toggle(repo.url)}
                  />
                  <span className="min-w-0 flex-1">
                    <span className="flex flex-wrap items-center gap-2">
                      <span className="truncate font-medium text-gray-900 dark:text-gray-100">{repo.full_name}</span>
                      {repo.private && <Badge color="yellow">{t('repositories.visibility.private')}</Badge>}
                      {repo.archived && <Badge color="gray">{t('repositories.archived')}</Badge>}
                      {repo.registered && (
                        <span className="text-xs text-gray-500 dark:text-gray-400">{t('githubApp.pickerRegistered')}</span>
                      )}
                    </span>
                    {repo.description && (
                      <span className="block text-xs text-gray-500 dark:text-gray-400 line-clamp-1">{repo.description}</span>
                    )}
                    {failures[repo.url] && (
                      <span className="block text-xs text-red-600 dark:text-red-400">{failures[repo.url]}</span>
                    )}
                  </span>
                </label>
              </li>
            ))}
          </ul>
        )}

        {data?.truncated && <p className="text-xs text-gray-500 dark:text-gray-400">{t('githubApp.pickerTruncated')}</p>}

        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose} disabled={adding}>{t('common.cancel')}</Button>
          <Button onClick={handleAdd} disabled={adding || selected.size === 0}>
            {adding ? t('common.saving') : t('githubApp.pickerAdd', { n: selected.size })}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
```

- [ ] **Step 2: Open it from `RepositoryCatalog`** (`web/src/components/repositories/RepositoryCatalog.tsx`)

Imports: add `FolderGit2` to the lucide import, and

```tsx
import { GitHubRepoPickerModal } from '@/components/repositories/GitHubRepoPickerModal'
import { useNamespaceGitHubInstallations } from '@/hooks/useGitHubApp'
```

In the component, after `const syncMutation = ...`:

```tsx
  // Only managers may list the namespace's installations.
  const { data: installations } = useNamespaceGitHubInstallations(slug, canManage)
  const [pickerOpen, setPickerOpen] = useState(false)
```

Replace the header's add button block

```tsx
        {canManage && (
          <Button size="sm" className="shrink-0 inline-flex items-center gap-1" onClick={() => openForm(null)}>
            <Plus className="w-4 h-4" aria-hidden="true" />
            {t('repositories.add')}
          </Button>
        )}
```

with

```tsx
        {canManage && (
          <div className="flex shrink-0 items-center gap-2">
            {(installations?.length ?? 0) > 0 && (
              <Button
                size="sm"
                variant="secondary"
                className="inline-flex items-center gap-1"
                onClick={() => setPickerOpen(true)}
              >
                <FolderGit2 className="w-4 h-4" aria-hidden="true" />
                {t('githubApp.addFromGitHub')}
              </Button>
            )}
            <Button size="sm" className="inline-flex items-center gap-1" onClick={() => openForm(null)}>
              <Plus className="w-4 h-4" aria-hidden="true" />
              {t('repositories.add')}
            </Button>
          </div>
        )}
```

and after the `{formOpen && (...)}` block:

```tsx
      {pickerOpen && installations && installations.length > 0 && (
        <GitHubRepoPickerModal
          slug={slug}
          installations={installations}
          onClose={() => setPickerOpen(false)}
          onAdded={() => setPickerOpen(false)}
        />
      )}
```

- [ ] **Step 3: Typecheck and lint**

Run: `nix develop -c sh -c 'cd web && npm run typecheck && npx eslint src/components/repositories'`
Expected: no errors.

- [ ] **Step 4: Commit**

```bash
git add web/src/components/repositories/GitHubRepoPickerModal.tsx web/src/components/repositories/RepositoryCatalog.tsx
git commit -m "Add repositories from a GitHub App installation"
```

---

### Task 7: Badge and hints on catalog rows

**Files:**
- Modify: `web/src/components/repositories/RepositorySummary.tsx`, `SyncStatusBadge.tsx`, `RepositoryFormModal.tsx`

- [ ] **Step 1: The "GitHub App" badge** (`RepositorySummary.tsx`)

After the `{repo.has_token && <Lock ... />}` line:

```tsx
        {repo.auth === 'app' && <Badge color="indigo">{t('repositories.authApp')}</Badge>}
```

- [ ] **Step 2: The not-found hint** (`SyncStatusBadge.tsx`)

Add `import { showAppNotFoundHint } from '@/utils/githubApp'` and, after the `{errorKey && ...}` line:

```tsx
      {showAppNotFoundHint(repo) && (
        <span className="text-gray-500 dark:text-gray-400">{t('repositories.appNotFoundHint')}</span>
      )}
```

- [ ] **Step 3: The token hint** (`RepositoryFormModal.tsx`)

Replace

```tsx
            <p className="text-xs text-gray-500 dark:text-gray-400">{t('repositories.tokenHint')}</p>
```

with

```tsx
            <p className="text-xs text-gray-500 dark:text-gray-400">
              {repo?.auth === 'app' && !repo.has_token ? t('repositories.tokenNotNeeded') : t('repositories.tokenHint')}
            </p>
```

- [ ] **Step 4: Typecheck**

Run: `nix develop -c sh -c 'cd web && npm run typecheck'`
Expected: no errors.

- [ ] **Step 5: Commit**

```bash
git add web/src/components/repositories/RepositorySummary.tsx web/src/components/repositories/SyncStatusBadge.tsx web/src/components/repositories/RepositoryFormModal.tsx
git commit -m "Show when the GitHub App covers a repository"
```

---

### Task 8: Full frontend gates

- [ ] **Step 1: Lint the whole web package**

Run: `nix develop -c sh -c 'cd web && npm run lint'`
Expected: no errors in files this plan touched. (Report, don't fix, any pre-existing errors elsewhere.)

- [ ] **Step 2: Run `make test-web`**

Run: `nix develop -c make test-web`
Expected: Vitest PASS (including `i18n completeness`, `githubApp`, `apiError`), and `tsc -b && vite build` succeeds.

---

### Task 9: Record the plan's decisions in the spec

- [ ] **Step 1: Append to the spec's Amendments** (`docs/superpowers/specs/2026-11-30-github-app-design.md`)

```markdown
7. Grants are edited per installation as namespace chips (✕ revokes after a confirm modal) plus a "Grant to a namespace…" select, not a multi-select.
8. Catalog rows keep the lock icon for a stored token and add a "GitHub App" badge for `auth = "app"`; `auth = "none"` shows no badge ("Public" would mislabel a private repository without credentials).
9. The grant select lists namespaces from `GET /admin/namespaces`, all pages loaded.
```

- [ ] **Step 2: Commit**

```bash
git add docs/superpowers/specs/2026-11-30-github-app-design.md
git commit -m "Record GitHub App frontend decisions in the spec"
```
