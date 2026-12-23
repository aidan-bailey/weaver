import { useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { useTranslation } from 'react-i18next'
import type { WorkItemRepoSummary } from '@/api/workitems'
import { LabelChip } from '@/components/labels/LabelChip'
import { Button } from '@/components/ui/Button'
import { getMarkdownComponents } from '@/components/ui/markdownComponents'
import { useAgentSession, useLoomSettings } from '@/hooks/useAgentSession'
import { useMilestones } from '@/hooks/useMilestones'
import { useMembers } from '@/hooks/useProjects'
import { AgentAvatar, UserName } from '@/components/ui/UserName'
import { useComments } from '@/hooks/useWorkItems'
import { isLive } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'
import { entryReason } from '@/utils/needsYou'
import { localDate, relativeTime } from '@/utils/relativeTime'
import type { GraphNode, GraphNodeDetail } from '@/utils/workItemGraph'
import type { NodeAgent } from '@/utils/workItemGraphAgents'
import { latestComment } from '@/utils/workItemGraphDetails'

const MUTED = 'text-gray-500 dark:text-gray-400'
/**
 * Markdown in a card 320 px wide: compact headings and paragraphs, and nothing wider than the card.
 * A long word or link breaks anywhere, an image shrinks to fit, and a table scrolls sideways in itself.
 */
const MARKDOWN =
  'prose prose-sm dark:prose-invert max-w-none min-w-0 break-words [overflow-wrap:anywhere] text-gray-900 dark:text-gray-100 ' +
  'prose-headings:my-1 prose-headings:text-sm prose-p:my-1 prose-ul:my-1 prose-ol:my-1 prose-pre:my-1 ' +
  '[&_img]:h-auto [&_img]:max-w-full [&_table]:block [&_table]:max-w-full [&_table]:overflow-x-auto'
/** About four lines of `prose-sm` text. */
const CLAMP = 'max-h-24 overflow-hidden'

/** Weaver's own item text, so the shared components (not `IssueMarkdown`'s); they hold no translated string. */
const markdownComponents = getMarkdownComponents()

/** A time worded against now, in `language`. Now is read at render: the card has no ticking timer. */
function ago(iso: string, language: string): string {
  return relativeTime(iso, Date.now(), language)
}

/** One part of Details: a heading over its content, named by its testid `work-item-graph-card-<name>`. */
function Section({ name, heading, children }: { name: string; heading: string; children: ReactNode }) {
  return (
    <div data-testid={`work-item-graph-card-${name}`} className="min-w-0 space-y-1 border-t border-gray-100 pt-2 dark:border-gray-700">
      <h3 className={`text-xs font-semibold ${MUTED}`}>{heading}</h3>
      {children}
    </div>
  )
}

/** The one-line placeholder of a part still loading, in a line of text. */
function Loading() {
  const { t } = useTranslation()
  return (
    <span role="status" className={MUTED}>
      {t('workitems.graph.card.loading')}
    </span>
  )
}

/**
 * A request still loading (a one-line placeholder) or failed (its error and Retry). A block of its own
 * line, or `inline` after a label in a line of text.
 */
function Pending({ error, onRetry, inline = false }: { error: unknown; onRetry: () => void; inline?: boolean }) {
  const { t } = useTranslation()
  if (!error) {
    return inline ? (
      <Loading />
    ) : (
      <p className="text-xs">
        <Loading />
      </p>
    )
  }
  return (
    <span className={`${inline ? 'inline-flex flex-wrap' : 'flex justify-between'} items-center gap-2`}>
      <span role="alert" className="min-w-0 text-xs text-red-700 dark:text-red-400">
        {getLocalizedError(error, t, 'workitems.graph.card.loadError')}
      </span>
      <Button size="sm" variant="secondary" onClick={onRetry}>
        {t('workitems.graph.retry')}
      </Button>
    </span>
  )
}

/**
 * A project member's name, as CommentList names a comment's author: the placeholder while the members
 * load, and Unknown once they have (or failed to) and the user isn't among them.
 */
function MemberName({ projectKey, userId, ns }: { projectKey: string; userId: string | null; ns: string | undefined }) {
  const { t } = useTranslation()
  const { data: members, isError } = useMembers(projectKey, ns)
  if (userId === null) return <>{t('common.unknown')}</>
  if (!members && !isError) return <Loading />
  const member = members?.find((m) => m.user_id === userId)
  const name = member?.display_name ?? t('common.unknown')
  return (
    <>
      <AgentAvatar name={name} user={member} className="mr-1" />
      <UserName name={name} user={member} />
    </>
  )
}

/**
 * A live session's detail: how long it has been in its state, its branch and its last message, from
 * the item's agent session read. The read is `AgentButton`'s (the same options, so the same query): an
 * editor's card adds an observer to it, and a viewer's card makes it only while Details is open. With
 * loom off it asks for nothing and shows nothing.
 */
function AgentDetail({ node, agent, ns }: { node: GraphNode; agent: NodeAgent; ns: string | undefined }) {
  const { t, i18n } = useTranslation()
  const { enabled } = useLoomSettings()
  const { data: view, error, refetch } = useAgentSession(node.projectKey, node.itemNumber, { enabled, tabOpen: false, namespace: ns })
  if (!enabled) return null
  const loom = view?.loom ?? null
  const reason = view ? entryReason(agent.session, loom) : ''
  // Loaded with nothing to say (loom unreachable, and no reason stored on the row): no section.
  if (view && !loom?.since && !loom?.branch && !reason) return null
  return (
    <Section name="agent-detail" heading={t('workitems.graph.card.agentHeading')}>
      {view ? (
        <div className="space-y-0.5 text-xs">
          {loom?.since && <p className={MUTED}>{t('workitems.graph.card.agentChanged', { time: ago(loom.since, i18n.language) })}</p>}
          {loom?.branch && <p className="break-all font-mono text-gray-700 dark:text-gray-300">{loom.branch}</p>}
          {reason && <p className="line-clamp-2 break-words text-gray-700 dark:text-gray-300">{reason}</p>}
        </div>
      ) : (
        <Pending error={error} onRetry={() => void refetch()} />
      )}
    </Section>
  )
}

/** The newest comment that is neither a reply nor an inline comment: its author, when, and its body. None when there is none. */
function LatestComment({ node, ns }: { node: GraphNode; ns: string | undefined }) {
  const { t, i18n } = useTranslation()
  const { data: comments, error, refetch } = useComments(node.projectKey, node.itemNumber, ns)
  const comment = comments ? latestComment(comments) : null
  if (comments && !comment) return null
  return (
    <Section name="comment" heading={t('workitems.graph.card.commentHeading')}>
      {comment ? (
        <>
          <p className="text-xs">
            <span className="font-medium text-gray-700 dark:text-gray-300">
              <MemberName projectKey={node.projectKey} userId={comment.author_id} ns={ns} />
            </span>{' '}
            <span className={MUTED}>{ago(comment.created_at, i18n.language)}</span>
          </p>
          <ClampedMarkdown text={comment.body} />
        </>
      ) : (
        <Pending error={error} onRetry={() => void refetch()} />
      )}
    </Section>
  )
}

/**
 * Markdown clamped to about four lines with a fade, and Show more while the clamp hides some of it.
 * Whether it overflows is measured when it renders and when its box or its content resizes (the card's
 * width, an image loading), never on a camera frame. Show more is not remembered.
 */
function ClampedMarkdown({ text }: { text: string }) {
  const { t } = useTranslation()
  const [expanded, setExpanded] = useState(false)
  const [overflows, setOverflows] = useState(false)
  const boxRef = useRef<HTMLDivElement>(null)
  const contentRef = useRef<HTMLDivElement>(null)

  useLayoutEffect(() => {
    const box = boxRef.current
    const content = contentRef.current
    if (expanded || !box || !content) return
    const measure = () => setOverflows(content.offsetHeight > box.clientHeight + 1)
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(box)
    observer.observe(content)
    return () => observer.disconnect()
  }, [text, expanded])

  return (
    <>
      <div className="relative">
        <div ref={boxRef} className={expanded ? MARKDOWN : `${MARKDOWN} ${CLAMP}`}>
          <div ref={contentRef}>
            <Markdown remarkPlugins={[remarkGfm]} components={markdownComponents}>
              {text}
            </Markdown>
          </div>
        </div>
        {!expanded && overflows && (
          <div aria-hidden="true" className="pointer-events-none absolute inset-x-0 bottom-0 h-8 bg-linear-to-t from-white dark:from-gray-800" />
        )}
      </div>
      {overflows && (
        <button
          type="button"
          aria-expanded={expanded}
          onClick={() => setExpanded((v) => !v)}
          className="rounded text-xs font-medium text-indigo-600 hover:text-indigo-800 focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500 dark:text-indigo-400 dark:hover:text-indigo-300"
        >
          {t(expanded ? 'workitems.graph.card.showLess' : 'workitems.graph.card.showMore')}
        </button>
      )}
    </>
  )
}

/** The description, in its own clamp. */
function Description({ text }: { text: string }) {
  const { t } = useTranslation()
  return (
    <Section name="description" heading={t('workitems.graph.card.descriptionHeading')}>
      <ClampedMarkdown text={text} />
    </Section>
  )
}

/** The item's repositories, each a link to its address. */
function Repositories({ repositories }: { repositories: WorkItemRepoSummary[] }) {
  const { t } = useTranslation()
  return (
    <Section name="repositories" heading={t('workitems.graph.card.repositoriesHeading')}>
      <ul className="space-y-0.5 text-xs">
        {repositories.map((repo) => (
          <li key={repo.id}>
            <a
              href={repo.url}
              target="_blank"
              rel="noopener noreferrer"
              className="break-all text-indigo-600 hover:underline dark:text-indigo-400"
            >
              {repo.name}
            </a>
          </li>
        ))}
      </ul>
    </Section>
  )
}

/** The assignee by name (or Unassigned), when it was updated and created, and its due date when set. */
function People({ node, detail, ns }: { node: GraphNode; detail: GraphNodeDetail; ns: string | undefined }) {
  const { t, i18n } = useTranslation()
  const assignee =
    node.assigneeId === null ? t('userPicker.unassigned') : <MemberName projectKey={node.projectKey} userId={node.assigneeId} ns={ns} />
  const term = `${MUTED} whitespace-nowrap`
  const value = 'min-w-0 break-words text-gray-700 dark:text-gray-300'
  return (
    <Section name="people" heading={t('workitems.graph.card.peopleHeading')}>
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5 text-xs">
        <dt className={term}>{t('workitems.graph.card.assignee')}</dt>
        <dd className={value}>{assignee}</dd>
        <dt className={term}>{t('workitems.graph.card.updated')}</dt>
        <dd className={value}>{ago(detail.updatedAt, i18n.language)}</dd>
        <dt className={term}>{t('workitems.graph.card.created')}</dt>
        <dd className={value}>{ago(detail.createdAt, i18n.language)}</dd>
        {detail.dueDate && (
          <>
            <dt className={term}>{t('workitems.graph.card.due')}</dt>
            <dd className={value}>{localDate(detail.dueDate, i18n.language)}</dd>
          </>
        )}
      </dl>
    </Section>
  )
}

/** The milestone's name, from the project's milestones; mounted only for an item that has one, so only then asked for. */
function MilestoneName({ projectKey, milestoneId, ns }: { projectKey: string; milestoneId: string; ns: string | undefined }) {
  const { t } = useTranslation()
  const { data: milestones, error, refetch } = useMilestones(projectKey, ns)
  return (
    <div className="flex flex-wrap items-center gap-x-1 text-xs">
      <span className={MUTED}>{t('workitems.graph.card.milestone')}</span>
      {milestones ? (
        <span className="min-w-0 break-words text-gray-700 dark:text-gray-300">
          {milestones.find((m) => m.id === milestoneId)?.name ?? t('common.unknown')}
        </span>
      ) : (
        <Pending error={error} onRetry={() => void refetch()} inline />
      )}
    </div>
  )
}

/** The item's labels and its milestone; none when it has neither. */
function LabelsAndMilestone({ node, detail, ns }: { node: GraphNode; detail: GraphNodeDetail; ns: string | undefined }) {
  const { t } = useTranslation()
  if (detail.labels.length === 0 && !detail.milestoneId) return null
  return (
    <Section name="labels" heading={t('workitems.graph.card.labelsHeading')}>
      {detail.labels.length > 0 && (
        <div className="flex flex-wrap gap-1">
          {detail.labels.map((label) => (
            <LabelChip key={label.id} label={label} truncate />
          ))}
        </div>
      )}
      {detail.milestoneId && <MilestoneName projectKey={node.projectKey} milestoneId={detail.milestoneId} ns={ns} />}
    </Section>
  )
}

/**
 * A loaded item's Details, below its card's actions: a live agent's detail, the latest comment, the
 * description, the repositories, people and dates, and labels and milestone, in that order. A section
 * with nothing to show is left out. Its requests carry the item's namespace (`ns`): the comments, and
 * the milestones when the item has one; the members are the card's own read. A stand-in has no Details.
 */
export function GraphCardDetails({ node, agent, ns }: { node: GraphNode; agent?: NodeAgent; ns: string | undefined }) {
  const detail = node.detail
  if (!detail) return null
  return (
    <div data-testid="work-item-graph-card-details" className="space-y-2">
      {agent && isLive(agent.session) && <AgentDetail node={node} agent={agent} ns={ns} />}
      <LatestComment node={node} ns={ns} />
      {detail.description?.trim() && <Description text={detail.description} />}
      {detail.repositories.length > 0 && <Repositories repositories={detail.repositories} />}
      <People node={node} detail={detail} ns={ns} />
      <LabelsAndMilestone node={node} detail={detail} ns={ns} />
    </div>
  )
}
