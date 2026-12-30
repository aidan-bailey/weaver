import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { Link } from 'react-router-dom'
import { useEvents } from '@/hooks/useWorkItems'
import { useMembers } from '@/hooks/useProjects'
import { AgentAvatar, UserName } from '@/components/ui/UserName'
import { useProjectLabels } from '@/hooks/useLabels'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { Spinner } from '@/components/ui/Spinner'
import { LabelChip } from '@/components/labels/LabelChip'
import { ViaAgentMark } from '@/components/workitems/ViaAgentMark'
import { eventViaAgentName } from '@/utils/viaAgent'
import { pullRef, pullRequestPath } from '@/utils/pullRequests'
import { issueEventRef, issuePagePath } from '@/utils/githubIssues'
import { DiffPreviewModal } from '@/components/workitems/DiffPreviewModal'
import type { DiffPreviewTarget } from '@/components/workitems/DiffPreviewModal'
import type { WorkItemEvent } from '@/api/workitems'
import type { ProjectMember } from '@/api/projects'
import type { Label } from '@/api/labelTypes'
import { labelFromEvent } from '@/utils/labels'
import { safeRepoHref } from '@/utils/sourceRepo'
import { middleClickProps, openInNewWindow } from '@/utils/middleClick'
import { localTimeFormatter } from '@/utils/localTime'
import { formatTransitionActionEvent } from '@/utils/transitionWarnings'
import { resolveActivityValue } from '@/utils/activityValues'

interface ActivityTimelineProps {
  projectKey: string
  itemNumber: number
  sortOrder?: 'asc' | 'desc'
  onAttachmentClick?: (attachmentId: string) => void
  onCommentClick?: (commentId: string) => void
}

function fieldLabel(name: string, t: TFunction): string {
  const key = `activity.fields.${name}`
  const translated = t(key, { defaultValue: '' })
  return translated || name.replace(/_/g, ' ')
}

function formatEventLabel(event: WorkItemEvent, t: TFunction, language: string): string {
  const transitionAction = formatTransitionActionEvent(event, (k, p) => t(k, p), localTimeFormatter(language))
  if (transitionAction) return transitionAction
  if (event.event_type === 'created') return t('activity.createdItem')
  if (event.event_type === 'comment_added') return t('activity.addedComment')
  if (event.event_type === 'comment_updated') return t('activity.editedComment')
  if (event.event_type === 'comment_deleted') return t('activity.deletedComment')
  if (event.event_type === 'repository_linked') return t('activity.linkedRepository')
  if (event.event_type === 'repository_unlinked') return t('activity.unlinkedRepository')
  if (event.event_type === 'github_issue_linked') return t('activity.linkedIssue')
  if (event.event_type === 'github_issue_unlinked') return t('activity.unlinkedIssue')
  if (event.event_type === 'pull_request_linked') return t('activity.linkedPullRequest')
  if (event.event_type === 'pull_request_unlinked') return t('activity.unlinkedPullRequest')
  if (event.event_type === 'attachment_added') return t('activity.addedAttachment')
  if (event.event_type === 'attachment_removed') return t('activity.removedAttachment')
  if (event.event_type === 'inline_comment_added') return t('activity.addedInlineComment')
  if (event.event_type === 'inline_comment_replied') return t('activity.repliedInlineComment')
  if (event.event_type === 'inline_comment_outdated') return t('activity.outdatedInlineComment')
  if (event.event_type === 'relation_added') return t('activity.addedRelation')
  if (event.event_type === 'relation_removed') return t('activity.removedRelation')
  if (event.event_type === 'time_logged') return t('activity.loggedTime')
  if (event.event_type === 'time_entry_updated') return t('activity.editedTimeEntry')
  if (event.event_type === 'time_entry_deleted') return t('activity.deletedTimeEntry')
  if (event.event_type === 'watcher_added') return t('activity.addedWatcher')
  if (event.event_type === 'watcher_removed') return t('activity.removedWatcher')
  if (event.event_type === 'labeled') return t('activity.labeled')
  if (event.event_type === 'unlabeled') return t('activity.unlabeled')
  if (event.event_type === 'sub_item_added') return t('activity.subItemAdded')
  if (event.event_type === 'sub_item_removed') return t('activity.subItemRemoved')
  if (event.event_type === 'parent_set') return t('activity.parentSet')
  if (event.event_type === 'parent_changed') return t('activity.parentChanged')
  if (event.event_type === 'parent_removed') return t('activity.parentRemoved')
  if (event.field_name) {
    const field = fieldLabel(event.field_name, t)
    if (event.old_value && event.new_value) {
      return t('activity.changed', { field })
    }
    if (event.new_value) return t('activity.set', { field })
    if (event.old_value) return t('activity.cleared', { field })
  }
  return event.event_type.replace(/_/g, ' ')
}

export function ActivityTimeline({ projectKey, itemNumber, sortOrder = 'desc', onAttachmentClick, onCommentClick }: ActivityTimelineProps) {
  const { t, i18n } = useTranslation()
  const { data: events, isLoading } = useEvents(projectKey, itemNumber)
  const { data: members } = useMembers(projectKey)
  const { data: projectLabels } = useProjectLabels(projectKey)
  const [diffTarget, setDiffTarget] = useState<DiffPreviewTarget | null>(null)

  if (isLoading) return <Spinner size="sm" />

  if (!events?.length) {
    return <p className="text-sm text-gray-400 dark:text-gray-500">{t('activity.noActivity')}</p>
  }

  const sorted = sortOrder === 'desc' ? [...events].reverse() : events

  return (
    <>
      <div className="border-l-2 border-gray-200 dark:border-gray-700 pl-4 space-y-4">
        {sorted.map((event) => {
          const viaAgentName = eventViaAgentName(event.metadata)
          const actorName = event.actor?.display_name ?? t('common.system')
          return (
            <div key={event.id} data-testid="activity-event" className="relative">
              <div className="absolute -left-[21px] top-1.5 w-2.5 h-2.5 rounded-full bg-gray-300 dark:bg-gray-600 border-2 border-white dark:border-gray-900" />
              <div className="text-sm">
                <AgentAvatar name={actorName} user={event.actor} className="mr-1" />
                <span className="font-medium text-gray-700 dark:text-gray-300"><UserName name={actorName} user={event.actor} /></span>
                {viaAgentName !== null && (
                  <>
                    {' '}
                    <ViaAgentMark name={viaAgentName} />
                  </>
                )}
                {' '}
                <span className="text-gray-500 dark:text-gray-400">{formatEventLabel(event, t, i18n.language)}</span>
                <CommentLink event={event} onClick={onCommentClick} t={t} />
                <AttachmentLink event={event} onClick={onAttachmentClick} />
                <RepositoryLink event={event} />
                <PullRequestLink event={event} projectKey={projectKey} />
                <GitHubIssueLink event={event} projectKey={projectKey} />
                <LabelEventChip event={event} live={projectLabels} />
                <SubItemLink event={event} />
              </div>
              <FieldChangeDiff event={event} members={members} t={t} onExpand={setDiffTarget} />
              <CommentPreview event={event} t={t} onExpand={setDiffTarget} />
              <span className="text-xs text-gray-500 dark:text-gray-400">{new Date(event.created_at).toLocaleString()}</span>
            </div>
          )
        })}
      </div>
      <DiffPreviewModal target={diffTarget} onClose={() => setDiffTarget(null)} />
    </>
  )
}

const TRUNCATE_MAX = 120

function truncate(value: string, max: number = TRUNCATE_MAX): string {
  return value.length > max ? value.slice(0, max) + '\u2026' : value
}

function isTruncated(value: string, max: number = TRUNCATE_MAX): boolean {
  return value.length > max
}

function isMultiline(value?: string): boolean {
  return !!value && value.includes('\n')
}

function FieldChangeDiff({ event, members, t, onExpand }: { event: WorkItemEvent; members?: ProjectMember[]; t: TFunction; onExpand: (target: DiffPreviewTarget) => void }) {
  if (!event.field_name) return null
  if (!event.old_value && !event.new_value) return null

  const resolvedOld = event.old_value ? resolveActivityValue(event.field_name, event.old_value, members, t) : undefined
  const resolvedNew = event.new_value ? resolveActivityValue(event.field_name, event.new_value, members, t) : undefined

  // For multiline values (e.g. description), show a proper line-level diff
  if (resolvedOld && resolvedNew && (isMultiline(resolvedOld) || isMultiline(resolvedNew))) {
    const allLines = computeDiff(resolvedOld, resolvedNew)
    const changedLines = allLines.filter((l) => l.type !== 'same')
    if (changedLines.length === 0) return null

    const displayLines = changedLines.slice(0, COLLAPSED_LINES)
    const hasMore = changedLines.length > COLLAPSED_LINES
    const groups = pairDiffLines(displayLines)

    function handleExpandModal() {
      onExpand({
        kind: 'field',
        fieldLabel: fieldLabel(event.field_name!, t),
        oldValue: resolvedOld,
        newValue: resolvedNew,
        diffLines: allLines,
      })
    }

    return (
      <div
        className={`mt-1 mb-1 rounded-md border border-gray-200 dark:border-gray-700 bg-gray-50 dark:bg-gray-800 text-xs font-mono overflow-hidden ${hasMore ? 'cursor-pointer hover:border-gray-300 dark:hover:border-gray-600' : ''}`}
        onClick={hasMore ? handleExpandModal : undefined}
        role={hasMore ? 'button' : undefined}
        tabIndex={hasMore ? 0 : undefined}
        onKeyDown={hasMore ? (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); handleExpandModal() } } : undefined}
      >
        {groups.map((group, gi) => {
          if (group.length === 2) {
            const { oldSpans, newSpans } = computeWordDiff(group[0].text, group[1].text)
            return (
              <div key={gi}>
                <DiffLineView line={group[0]} wordSpans={oldSpans} />
                <DiffLineView line={group[1]} wordSpans={newSpans} />
              </div>
            )
          }
          return <DiffLineView key={gi} line={group[0]} />
        })}
        {hasMore && (
          <div className="px-3 py-1 text-xs text-gray-500 dark:text-gray-400 text-start">
            {t('common.showMoreLines', { count: changedLines.length - COLLAPSED_LINES })}
          </div>
        )}
      </div>
    )
  }

  // Single-line values: simple old/new display
  const expandable = (resolvedOld && isTruncated(resolvedOld)) || (resolvedNew && isTruncated(resolvedNew))

  function handleClick() {
    if (!expandable) return
    onExpand({
      kind: 'field',
      fieldLabel: fieldLabel(event.field_name!, t),
      oldValue: resolvedOld,
      newValue: resolvedNew,
    })
  }

  return (
    <div
      className={`mt-1 mb-1 rounded-md border border-gray-200 dark:border-gray-700 bg-gray-50 dark:bg-gray-800 text-xs font-mono overflow-hidden ${expandable ? 'cursor-pointer hover:border-gray-300 dark:hover:border-gray-600' : ''}`}
      onClick={handleClick}
      role={expandable ? 'button' : undefined}
      tabIndex={expandable ? 0 : undefined}
      onKeyDown={expandable ? (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); handleClick() } } : undefined}
    >
      {resolvedOld && (
        <div className="px-3 py-1.5 bg-red-50 dark:bg-red-900/30 text-red-800 dark:text-red-300 border-b border-gray-200 dark:border-gray-700">
          <span className="select-none text-red-400 mr-2">&minus;</span>
          {truncate(resolvedOld)}
        </div>
      )}
      {resolvedNew && (
        <div className="px-3 py-1.5 bg-green-50 dark:bg-green-900/30 text-green-800 dark:text-green-300">
          <span className="select-none text-green-400 mr-2">+</span>
          {truncate(resolvedNew)}
        </div>
      )}
    </div>
  )
}

// --- Simple line-level diff (LCS-based) ---

type DiffLine = { type: 'same' | 'add' | 'remove'; text: string }

function computeDiff(oldText: string, newText: string): DiffLine[] {
  const oldLines = oldText.split('\n')
  const newLines = newText.split('\n')
  const m = oldLines.length
  const n = newLines.length

  // Build LCS table
  const dp: number[][] = Array.from({ length: m + 1 }, () => Array(n + 1).fill(0))
  for (let i = 1; i <= m; i++) {
    for (let j = 1; j <= n; j++) {
      dp[i][j] = oldLines[i - 1] === newLines[j - 1]
        ? dp[i - 1][j - 1] + 1
        : Math.max(dp[i - 1][j], dp[i][j - 1])
    }
  }

  // Backtrack to produce diff
  const result: DiffLine[] = []
  let i = m, j = n
  while (i > 0 || j > 0) {
    if (i > 0 && j > 0 && oldLines[i - 1] === newLines[j - 1]) {
      result.push({ type: 'same', text: oldLines[i - 1] })
      i--; j--
    } else if (j > 0 && (i === 0 || dp[i][j - 1] >= dp[i - 1][j])) {
      result.push({ type: 'add', text: newLines[j - 1] })
      j--
    } else {
      result.push({ type: 'remove', text: oldLines[i - 1] })
      i--
    }
  }
  return result.reverse()
}

// --- Word-level highlighting within a line pair ---

type WordSpan = { text: string; highlighted: boolean }

function computeWordDiff(oldLine: string, newLine: string): { oldSpans: WordSpan[]; newSpans: WordSpan[] } {
  const oldWords = oldLine.split(/(\s+)/)
  const newWords = newLine.split(/(\s+)/)
  const m = oldWords.length
  const n = newWords.length

  // LCS on words
  const dp: number[][] = Array.from({ length: m + 1 }, () => Array(n + 1).fill(0))
  for (let i = 1; i <= m; i++) {
    for (let j = 1; j <= n; j++) {
      dp[i][j] = oldWords[i - 1] === newWords[j - 1]
        ? dp[i - 1][j - 1] + 1
        : Math.max(dp[i - 1][j], dp[i][j - 1])
    }
  }

  // Backtrack to tag each word as same or changed
  const oldTags: boolean[] = Array(m).fill(true) // true = highlighted (changed)
  const newTags: boolean[] = Array(n).fill(true)
  let i = m, j = n
  while (i > 0 && j > 0) {
    if (oldWords[i - 1] === newWords[j - 1]) {
      oldTags[i - 1] = false
      newTags[j - 1] = false
      i--; j--
    } else if (dp[i][j - 1] >= dp[i - 1][j]) {
      j--
    } else {
      i--
    }
  }

  // Merge consecutive spans with same highlight state
  function merge(words: string[], tags: boolean[]): WordSpan[] {
    const spans: WordSpan[] = []
    for (let k = 0; k < words.length; k++) {
      if (spans.length > 0 && spans[spans.length - 1].highlighted === tags[k]) {
        spans[spans.length - 1].text += words[k]
      } else {
        spans.push({ text: words[k], highlighted: tags[k] })
      }
    }
    return spans
  }

  return { oldSpans: merge(oldWords, oldTags), newSpans: merge(newWords, newTags) }
}

/**
 * Pair up adjacent remove/add lines for word-level highlighting.
 * Returns groups: standalone removes, standalone adds, or paired remove+add.
 */
function pairDiffLines(lines: DiffLine[]): DiffLine[][] {
  const groups: DiffLine[][] = []
  let i = 0
  while (i < lines.length) {
    if (lines[i].type === 'remove') {
      // Collect consecutive removes
      const removes: DiffLine[] = []
      while (i < lines.length && lines[i].type === 'remove') {
        removes.push(lines[i])
        i++
      }
      // Collect consecutive adds that follow
      const adds: DiffLine[] = []
      while (i < lines.length && lines[i].type === 'add') {
        adds.push(lines[i])
        i++
      }
      // Pair them up 1:1, any leftover are standalone
      const paired = Math.min(removes.length, adds.length)
      for (let k = 0; k < paired; k++) {
        groups.push([removes[k], adds[k]])
      }
      for (let k = paired; k < removes.length; k++) {
        groups.push([removes[k]])
      }
      for (let k = paired; k < adds.length; k++) {
        groups.push([adds[k]])
      }
    } else {
      groups.push([lines[i]])
      i++
    }
  }
  return groups
}

/** Render a single diff line with optional word-level highlights */
function DiffLineView({ line, wordSpans, className }: { line: DiffLine; wordSpans?: WordSpan[]; className?: string }) {
  const isRemove = line.type === 'remove'
  const isAdd = line.type === 'add'

  const bg = isRemove
    ? 'bg-red-50 dark:bg-red-900/30 text-red-800 dark:text-red-300'
    : isAdd
      ? 'bg-green-50 dark:bg-green-900/30 text-green-800 dark:text-green-300'
      : 'text-gray-600 dark:text-gray-400'

  const symbolColor = isRemove ? 'text-red-400' : isAdd ? 'text-green-400' : 'text-gray-400'
  const symbol = isRemove ? '\u2212' : isAdd ? '+' : ' '

  return (
    <div className={`px-3 py-0.5 ${bg} ${className ?? ''}`}>
      <span className={`select-none mr-2 ${symbolColor}`}>{symbol}</span>
      {wordSpans ? (
        wordSpans.map((span, si) =>
          span.highlighted ? (
            <span key={si} className={isRemove ? 'bg-red-200 dark:bg-red-800/60 rounded-sm' : 'bg-green-200 dark:bg-green-800/60 rounded-sm'}>
              {span.text}
            </span>
          ) : (
            <span key={si}>{span.text}</span>
          )
        )
      ) : (
        line.text || '\u00A0'
      )}
    </div>
  )
}

/** Get first N lines of a string */
function firstLines(text: string, n: number): string {
  const lines = text.split('\n')
  if (lines.length <= n) return text
  return lines.slice(0, n).join('\n')
}

const COLLAPSED_LINES = 4

function CommentPreview({ event, t, onExpand }: { event: WorkItemEvent; t: TFunction; onExpand: (target: DiffPreviewTarget) => void }) {
  const [expanded, setExpanded] = useState(false)

  const isCommentEvent = event.event_type === 'comment_added' || event.event_type === 'comment_updated'
  if (!isCommentEvent) return null

  const preview = (event.metadata?.preview as string) ?? null
  const oldPreview = (event.metadata?.old_preview as string) ?? null

  if (!preview && !oldPreview) return null

  // For comment_updated, show a proper line-level diff
  if (event.event_type === 'comment_updated' && oldPreview && preview) {
    const allLines = computeDiff(oldPreview, preview)
    // Only show changed lines (and context)
    const changedLines = allLines.filter((l) => l.type !== 'same')

    if (changedLines.length === 0) return null

    const displayLines = expanded ? changedLines : changedLines.slice(0, COLLAPSED_LINES)
    const hasMore = changedLines.length > COLLAPSED_LINES
    const groups = pairDiffLines(displayLines)

    function handleExpandModal() {
      onExpand({ kind: 'comment', lines: allLines })
    }

    return (
      <div
        className={`mt-1 mb-1 rounded-md border border-gray-200 dark:border-gray-700 bg-gray-50 dark:bg-gray-800 text-xs font-mono overflow-hidden ${hasMore ? 'cursor-pointer hover:border-gray-300 dark:hover:border-gray-600' : ''}`}
        onClick={hasMore ? handleExpandModal : undefined}
        role={hasMore ? 'button' : undefined}
        tabIndex={hasMore ? 0 : undefined}
        onKeyDown={hasMore ? (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); handleExpandModal() } } : undefined}
      >
        {groups.map((group, gi) => {
          if (group.length === 2) {
            const { oldSpans, newSpans } = computeWordDiff(group[0].text, group[1].text)
            return (
              <div key={gi}>
                <DiffLineView line={group[0]} wordSpans={oldSpans} />
                <DiffLineView line={group[1]} wordSpans={newSpans} />
              </div>
            )
          }
          return <DiffLineView key={gi} line={group[0]} />
        })}
        {hasMore && (
          <div className="px-3 py-1 text-xs text-gray-500 dark:text-gray-400 text-start">
            {t('common.showMoreLines', { count: changedLines.length - COLLAPSED_LINES })}
          </div>
        )}
      </div>
    )
  }

  // For comment_added, show the preview (first 2 lines)
  if (!preview) return null

  const needsExpand = preview.split('\n').length > 2
  const displayText = expanded ? preview : firstLines(preview, 2)

  return (
    <div className="mt-1 mb-1 rounded-md border border-gray-200 dark:border-gray-700 bg-gray-50 dark:bg-gray-800 text-xs overflow-hidden">
      <div className="px-3 py-1.5 text-gray-600 dark:text-gray-400 whitespace-pre-wrap">{displayText}</div>
      {needsExpand && (
        <button
          className="w-full px-3 py-1 text-xs text-gray-500 dark:text-gray-400 hover:text-gray-700 dark:hover:text-gray-300 hover:bg-gray-100 dark:hover:bg-gray-700 text-start"
          onClick={() => setExpanded(!expanded)}
        >
          {expanded ? t('common.showLess') : t('common.showMore')}
        </button>
      )}
    </div>
  )
}

function CommentLink({ event, onClick, t }: { event: WorkItemEvent; onClick?: (commentId: string) => void; t: TFunction }) {
  const isCommentEvent = event.event_type === 'comment_added' || event.event_type === 'comment_updated' || event.event_type === 'comment_deleted'
  if (!isCommentEvent) return null
  const commentId = event.metadata?.comment_id as string | undefined

  if (commentId && onClick && event.event_type !== 'comment_deleted') {
    return (
      <>
        {' '}
        <button
          className="text-indigo-600 dark:text-indigo-400 hover:underline"
          onClick={() => onClick(commentId)}
        >
          {t('activity.aComment')}
        </button>
      </>
    )
  }

  return <span className="text-gray-500 dark:text-gray-400"> {t('activity.aComment')}</span>
}

function AttachmentLink({ event, onClick }: { event: WorkItemEvent; onClick?: (attachmentId: string) => void }) {
  if (event.event_type !== 'attachment_added' && event.event_type !== 'attachment_removed') return null
  const attachmentId = event.metadata?.attachment_id as string | undefined
  const filename = event.metadata?.filename as string | undefined
  if (!filename) return null

  if (event.event_type === 'attachment_added' && attachmentId && onClick) {
    return (
      <>
        {' '}
        <button
          className="text-start text-indigo-600 dark:text-indigo-400 hover:underline"
          onClick={() => onClick(attachmentId)}
        >
          {filename}
        </button>
      </>
    )
  }

  return <span className="text-gray-600 dark:text-gray-300"> {filename}</span>
}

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

/** The `weaver!12` link of a `pull_request_linked` / `pull_request_unlinked` event; the name and number are as of the event. */
function PullRequestLink({ event, projectKey }: { event: WorkItemEvent; projectKey: string }) {
  const { p } = useNamespacePath()
  if (event.event_type !== 'pull_request_linked' && event.event_type !== 'pull_request_unlinked') return null
  const meta = event.metadata ?? {}
  const repositoryId = meta.repository_id
  const name = meta.repository_name
  const number = meta.number
  if (typeof repositoryId !== 'string' || typeof name !== 'string' || typeof number !== 'number') return null
  const label = pullRef({ repository: { name }, number })
  return (
    <>
      {' '}
      <Link
        to={pullRequestPath(p(`/projects/${projectKey}`), repositoryId, number)}
        className="text-indigo-600 dark:text-indigo-400 hover:underline"
      >
        {label}
      </Link>
    </>
  )
}

/** The `weaver#214` link of a `github_issue_linked` / `github_issue_unlinked` event. The event holds no title. */
function GitHubIssueLink({ event, projectKey }: { event: WorkItemEvent; projectKey: string }) {
  const { p } = useNamespacePath()
  if (event.event_type !== 'github_issue_linked' && event.event_type !== 'github_issue_unlinked') return null
  const issue = issueEventRef(event.metadata)
  if (!issue) return null
  return (
    <>
      {' '}
      <Link
        to={issuePagePath(p(`/projects/${projectKey}`), issue.repositoryId, issue.number)}
        className="text-indigo-600 dark:text-indigo-400 hover:underline"
      >
        {issue.label}
      </Link>
    </>
  )
}

/** The chip of a `labeled` / `unlabeled` event; a label that still exists shows under its current name and colour. */
function LabelEventChip({ event, live }: { event: WorkItemEvent; live?: Label[] }) {
  const label = labelFromEvent(event, live)
  if (!label) return null
  return (
    <>
      {' '}
      <LabelChip label={label} />
    </>
  )
}

function displayIdToPath(displayId: string, p: (path: string) => string): string {
  const idx = displayId.lastIndexOf('-')
  if (idx < 0) return '#'
  return p(`/projects/${displayId.slice(0, idx)}/items/${displayId.slice(idx + 1)}`)
}

function DisplayIdBadge({ displayId, p }: { displayId: string; p: (path: string) => string }) {
  const path = displayIdToPath(displayId, p)
  return (
    <Link
      to={path}
      {...middleClickProps(() => openInNewWindow(path))}
      className="inline-flex items-center rounded-md px-1.5 py-0.5 text-xs font-mono font-semibold bg-indigo-100 dark:bg-indigo-900/40 text-indigo-700 dark:text-indigo-300 hover:bg-indigo-200 dark:hover:bg-indigo-900/60 transition-colors"
    >
      {displayId}
    </Link>
  )
}

function SubItemLink({ event }: { event: WorkItemEvent }) {
  const { p } = useNamespacePath()
  const meta = event.metadata ?? {}

  if (event.event_type === 'sub_item_added' || event.event_type === 'sub_item_removed') {
    const displayId = meta.child_display_id as string | undefined
    const title = meta.child_title as string | undefined
    if (!displayId) return null
    return (
      <>
        {' '}
        <DisplayIdBadge displayId={displayId} p={p} />
        {title && <span className="text-gray-600 dark:text-gray-300"> {title}</span>}
      </>
    )
  }

  if (event.event_type === 'parent_set' || event.event_type === 'parent_removed') {
    const displayId = meta.parent_display_id as string | undefined
    const title = meta.parent_title as string | undefined
    if (!displayId) return null
    return (
      <>
        {' '}
        <DisplayIdBadge displayId={displayId} p={p} />
        {title && <span className="text-gray-600 dark:text-gray-300"> {title}</span>}
      </>
    )
  }

  if (event.event_type === 'parent_changed') {
    const oldDisplayId = meta.old_parent_display_id as string | undefined
    const newDisplayId = meta.new_parent_display_id as string | undefined
    const newTitle = meta.new_parent_title as string | undefined
    if (!oldDisplayId && !newDisplayId) return null
    return (
      <>
        {' '}
        {oldDisplayId && <DisplayIdBadge displayId={oldDisplayId} p={p} />}
        {oldDisplayId && newDisplayId && (
          <span className="text-gray-400 dark:text-gray-500"> &rarr; </span>
        )}
        {newDisplayId && <DisplayIdBadge displayId={newDisplayId} p={p} />}
        {newTitle && <span className="text-gray-600 dark:text-gray-300"> {newTitle}</span>}
      </>
    )
  }

  return null
}
