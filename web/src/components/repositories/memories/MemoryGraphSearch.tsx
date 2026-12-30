import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { GraphSearchBox } from '@/components/repositories/GraphSearchBox'
import { searchEntities } from '@/utils/memoryGraphModel'
import type { MemoryGraphEntity } from '@/utils/memoryTypes'

const MAX_RESULTS = 10

/**
 * The search box over the memory graph's `entities`: it finds one by name (the matches are computed
 * here, on every keystroke: the list is in memory) and calls `onSelect` with its ID.
 */
export function MemoryGraphSearch({
  entities,
  disabled,
  onSelect,
}: {
  entities: MemoryGraphEntity[]
  disabled: boolean
  onSelect: (entityId: string) => void
}) {
  const { t } = useTranslation()
  const [query, setQuery] = useState('')
  const results = useMemo(() => searchEntities(entities, query, MAX_RESULTS), [entities, query])

  return (
    <GraphSearchBox
      label={t('memories.graph.find')}
      placeholder={t('memories.graph.findPlaceholder')}
      emptyText={t('memories.graph.noEntityMatch')}
      disabled={disabled}
      query={query}
      onQueryChange={setQuery}
      results={results}
      onSelect={(result) => onSelect(result.id)}
    />
  )
}
