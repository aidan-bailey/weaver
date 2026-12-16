import { useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { GlobalPageHeader } from '@/components/GlobalPage'
import { CIRunsView } from '@/components/ci/CIRunsView'
import { useGlobalScope } from '@/hooks/useGlobalScope'

/** The CI page under Project = All: a namespace's projects' repositories, or every visible project's under `d`. */
export function GlobalCIPage() {
  const { t } = useTranslation()
  const { namespace = 'd' } = useParams<{ namespace: string }>()
  const { isGlobal, scope, scopeLabel, selected, setSelected, namespaces } = useGlobalScope()

  return (
    <CIRunsView
      scope={scope}
      basePath={`/${namespace}/ci`}
      showNamespace={isGlobal}
      canManageHref={null}
      header={
        <GlobalPageHeader
          title={t('ci.title')}
          scopeLabel={scopeLabel}
          isGlobal={isGlobal}
          namespaces={namespaces}
          selected={selected}
          onSelectedChange={setSelected}
        />
      }
    />
  )
}
