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
      {/* The buttons go under the text when there is no room for a readable column of it beside them. */}
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0 flex-1 basis-96">
          <h3 id="github-app-title" className="text-base font-semibold text-gray-900 dark:text-gray-100">
            {t('githubApp.title')}
          </h3>
          <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('githubApp.description')}</p>
          <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('githubApp.syncPermissions')}</p>
        </div>
        {app?.configured && (
          <div className="flex flex-wrap items-center gap-2">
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
