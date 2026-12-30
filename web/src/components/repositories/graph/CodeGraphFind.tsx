import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { GroupedNode } from '@/api/codeGraph'
import { GraphSearchBox } from '@/components/repositories/GraphSearchBox'
import { useCodeGraphSearch } from '@/hooks/useCodeGraph'
import { useDebounce } from '@/hooks/useDebounce'
import { getLocalizedError } from '@/utils/apiError'
import { nodePlace } from '@/utils/codeGraph'

const SEARCH_DELAY_MS = 250

/** Finds a function, type or file of the graph built at `builtAt` by a word of it, and hands the chosen one to `onSelect`. */
export function CodeGraphFind({ repoId, builtAt, onSelect }: { repoId: string; builtAt: string; onSelect: (node: GroupedNode) => void }) {
  const { t } = useTranslation()
  // `chosen`: the text is the name of a result that was chosen, which is no question until it is edited.
  const [input, setInput] = useState({ text: '', chosen: false })
  const text = input.text.trim()
  const question = useDebounce(text, SEARCH_DELAY_MS)
  // Between a key and the pause after it there is nothing to ask; the last matches stay.
  const settled = !input.chosen && text === question
  const search = useCodeGraphSearch(repoId, builtAt, settled ? question : '')
  const nodes = (!input.chosen && search.data?.nodes) || []

  return (
    <GraphSearchBox
      label={t('codeGraph.find')}
      placeholder={t('codeGraph.findPlaceholder')}
      emptyText={search.isError ? getLocalizedError(search.error, t, 'codeGraph.loadFailed') : t('codeGraph.noMatch')}
      query={input.text}
      onQueryChange={(next) => setInput({ text: next, chosen: false })}
      results={nodes.map((n) => ({ id: n.id, name: n.name, detail: nodePlace(n) }))}
      pending={!settled || search.isPending || search.isPlaceholderData}
      onSelect={(result) => {
        setInput({ text: result.name, chosen: true })
        const node = nodes.find((n) => n.id === result.id)
        if (node) onSelect(node)
      }}
    />
  )
}
