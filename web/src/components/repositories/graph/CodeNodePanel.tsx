import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import type { CodeGraphNeighbour, CodeGraphNode } from '@/api/codeGraph'
import { Badge } from '@/components/ui/Badge'
import { Tooltip } from '@/components/ui/Tooltip'
import { codeGraphPath, counted, nodePlace } from '@/utils/codeGraph'
import { relationText } from '@/utils/memoryGraphModel'
import { repoViewerPath } from '@/utils/repoCode'
import { DrawLink, LABEL, NodeRow, PanelList } from './CodeGroupPanel'
import { PanelHeading, PanelLink } from './PanelLink'

const LINK = 'text-indigo-600 [overflow-wrap:anywhere] hover:text-indigo-500 dark:text-indigo-400 dark:hover:text-indigo-300'

/** A function, type or file: its place in the code, its comment, and what it links to and from. `draw` says that its group is drawn. */
export function CodeNodePanel({ answer, base, draw }: { answer: CodeGraphNode; base: string; draw: boolean }) {
  const { t, i18n } = useTranslation()
  const { node, links } = answer
  const more = answer.total - links.length

  const list = (heading: string, neighbours: CodeGraphNeighbour[]) =>
    neighbours.length > 0 && (
      <PanelList heading={heading} rows={neighbours.length}>
        {neighbours.map((l) => (
          <NodeRow
            key={l.node.id}
            node={l.node}
            to={codeGraphPath(base, { group: l.node.group.id, node: l.node.id, draw })}
            relation={relationText(l.relation)}
            mark={
              l.guess && (
                // Beside the link, where a tap opens it too.
                <Tooltip content={t('codeGraph.guessHint')} maxWidth={240} focusable className="relative inline-flex shrink-0">
                  <Badge color="gray">{t('codeGraph.guess')}</Badge>
                </Tooltip>
              )
            }
          />
        ))}
      </PanelList>
    )

  return (
    <>
      <div className="shrink-0 space-y-2">
        <div>
          <PanelHeading>{node.name}</PanelHeading>
          <Link to={repoViewerPath(base, 'blob', node.path, null, node.line)} className={`text-xs ${LINK}`}>
            {nodePlace(node)}
          </Link>
        </div>
        {node.comment && <p className="text-sm text-gray-700 [overflow-wrap:anywhere] dark:text-gray-300">{node.comment}</p>}
        <div className="flex items-center justify-between gap-2">
          <div className="min-w-0">
            <h4 className={LABEL}>{t('codeGraph.group')}</h4>
            <PanelLink to={codeGraphPath(base, { group: node.group.id, draw })} className={`block text-sm ${LINK}`}>
              {node.group.name}
              <span className="block text-xs text-gray-500 dark:text-gray-400">{node.group.place}</span>
            </PanelLink>
          </div>
          <DrawLink base={base} group={node.group.id} node={node.id} draw={draw} />
        </div>
      </div>
      {list(t('codeGraph.linksTo'), links.filter((l) => l.out))}
      {list(t('codeGraph.linkedFrom'), links.filter((l) => !l.out))}
      {more > 0 && <p className="shrink-0 text-xs text-gray-500 dark:text-gray-400">{t('codeGraph.moreLinks', counted(more, i18n.language))}</p>}
    </>
  )
}
