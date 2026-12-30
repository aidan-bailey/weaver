import { useId, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { CodeGraphGroup, GraphNode } from '@/api/codeGraph'
import { buttonClass } from '@/components/ui/Button'
import { codeGraphPath, counted, leftOutOfGroup, nodePlace } from '@/utils/codeGraph'
import { PanelHeading, PanelLink } from './PanelLink'

const ROW = 'min-w-0 flex-1 rounded px-1 py-1.5 hover:bg-gray-50 focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-indigo-500 dark:hover:bg-gray-800'
const NAME = 'block text-sm text-indigo-600 [overflow-wrap:anywhere] dark:text-indigo-400'
/** The small heading over a list, or over a line that needs one. */
export const LABEL = 'text-xs font-semibold text-gray-700 dark:text-gray-300'
const DETAIL = 'block text-xs text-gray-500 [overflow-wrap:anywhere] dark:text-gray-400'

/** A list with more rows than this scrolls; a shorter one is shown whole. */
const SHORT_LIST = 3

/**
 * One of the panel's lists, which scrolls by itself, so that a long one doesn't push the next out of
 * reach: beside the drawing the lists share the panel's height, and under it each has a height of its own.
 */
export function PanelList({ heading, note, rows, children }: { heading: string; note?: string; rows: number; children: ReactNode }) {
  const headingId = useId()
  return (
    <section className={`flex min-h-0 flex-col gap-1 ${rows > SHORT_LIST ? '@3xl:min-h-40' : '@3xl:shrink-0'}`}>
      <h4 id={headingId} className={`shrink-0 ${LABEL}`}>{heading}</h4>
      {note && <p className="shrink-0 text-xs text-gray-500 dark:text-gray-400">{note}</p>}
      <ul
        aria-labelledby={headingId}
        className="-mx-1 max-h-80 min-h-0 divide-y divide-gray-100 overflow-y-auto overscroll-contain dark:divide-gray-800 @3xl:max-h-none"
      >
        {children}
      </ul>
    </section>
  )
}

/** A row that leads to a function, a type or a file; `relation` says how it is linked and `mark` stands beside the link. */
export function NodeRow({ node, to, relation, mark }: { node: GraphNode; to: string; relation?: string; mark?: ReactNode }) {
  return (
    <li className="flex items-center gap-2">
      <PanelLink to={to} className={ROW}>
        <span className={NAME}>{node.name}</span>
        <span className={DETAIL}>{relation ? `${relation} · ${nodePlace(node)}` : nodePlace(node)}</span>
      </PanelLink>
      {mark}
    </li>
  )
}

/** Leads to the drawing of a group, and from it back to that of all groups. */
export function DrawLink({ base, group, node = '', draw }: { base: string; group: string; node?: string; draw: boolean }) {
  const { t } = useTranslation()
  return (
    <PanelLink to={codeGraphPath(base, draw ? { group } : { group, node, draw: true })} className={`${buttonClass('secondary', 'sm')} shrink-0`}>
      {draw ? t('codeGraph.allGroups') : t('codeGraph.showAsGraph')}
    </PanelLink>
  )
}

/** A group: its members and the groups it links to. `draw` says that it is the one drawn. */
export function CodeGroupPanel({ answer, base, draw }: { answer: CodeGraphGroup; base: string; draw: boolean }) {
  const { t, i18n } = useTranslation()
  const { group, nodes, linked_groups: linked } = answer
  const leftOut = leftOutOfGroup(answer)
  return (
    <>
      <div className="shrink-0 space-y-2">
        <div>
          <PanelHeading>{group.name}</PanelHeading>
          <p className={DETAIL}>{group.place}</p>
        </div>
        <DrawLink base={base} group={group.id} draw={draw} />
        {draw && <p className="text-xs text-gray-500 dark:text-gray-400">{t('codeGraph.hintGroup')}</p>}
      </div>
      <PanelList
        heading={t('codeGraph.nodeCount', counted(group.size, i18n.language))}
        note={leftOut === 'members' ? t('codeGraph.truncatedMembers', counted(nodes.length, i18n.language)) : undefined}
        rows={nodes.length}
      >
        {nodes.map((n) => (
          <NodeRow key={n.id} node={n} to={codeGraphPath(base, { group: group.id, node: n.id, draw })} />
        ))}
      </PanelList>
      {linked.length > 0 && (
        <PanelList heading={t('codeGraph.linkedGroups')} rows={linked.length}>
          {linked.map((g) => (
            <li key={g.id}>
              <PanelLink to={codeGraphPath(base, { group: g.id })} className={`flex items-center gap-2 ${ROW}`}>
                <span className="min-w-0 flex-1">
                  <span className={NAME}>{g.name}</span>
                  <span className={DETAIL}>{g.place}</span>
                </span>
                <span className="shrink-0 text-xs tabular-nums text-gray-500 dark:text-gray-400">{g.links.toLocaleString(i18n.language)}</span>
              </PanelLink>
            </li>
          ))}
        </PanelList>
      )}
      {leftOut === 'links' && <p className="shrink-0 text-xs text-gray-500 dark:text-gray-400">{t('codeGraph.truncatedLinks')}</p>}
    </>
  )
}
