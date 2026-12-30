import { useEffect, useLayoutEffect, useMemo, useRef } from 'react'
import type { ReactElement, ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router-dom'
import ReactMarkdown from 'react-markdown'
import type { Components } from 'react-markdown'
import remarkGfm from 'remark-gfm'
import type { AssistantRunningTool } from '@/api/assistantTypes'
import type { TranscriptItem } from '@/utils/assistantTranscript'
import { inAppPath } from '@/utils/assistantLinks'
import { tagSegments } from '@/utils/assistantTags'
import type { WaitingRow } from '@/utils/waitingRow'
import { ApprovalCard } from './ApprovalCard'
import { PickChips } from './PickChips'
import { ToolCard } from './ToolCard'
import { WorkingLines } from './WorkingLines'

const ERROR_CODES = new Set(['not_signed_in', 'usage_limit', 'claude_crashed', 'mcp_unavailable', 'turn_failed'])

interface AssistantMessageListProps {
  items: TranscriptItem[]
  partial: string
  turnInFlight: boolean
  /** The tool calls running now, in start order. */
  tools: AssistantRunningTool[]
  /** An approval in the transcript waits for the user's answer. */
  approvalWaits: boolean
  answering: boolean
  onAnswer: (approvalId: string, allow: boolean, forChat: boolean) => void
  onRetry: (() => void) | null
  /** Loads the messages before the first one; null when there are none. */
  onLoadOlder: (() => void) | null
  olderStatus: 'idle' | 'loading' | 'failed'
  /** Bumped by each send: the list scrolls to its end and follows new content again, wherever it was scrolled. */
  sentCount: number
  /** Weaver's configured web URL (BASE_URL): links on it open in the app too. */
  webUrl?: string
  /** The agent's name when it is not the Assistant: the empty and working lines name it. Unset, the Assistant's lines. */
  agentName?: string
  /** Opens the screen a `show_screen` line names, by its title; unset, the line is plain text. */
  onOpenScreen?: (title: string) => void
  /** The messages that wait to be read, drawn at the end. */
  waiting?: ReactNode
  /** The rows `waiting` draws: a reader at the end stays there when they change. */
  waitingRows: WaitingRow[]
}

/**
 * Links into Weaver (on this origin, or on its configured web URL, which the
 * assistant builds links from) navigate inside the app; others open in a new tab.
 */
function useMarkdownComponents(webUrl?: string): Components {
  const navigate = useNavigate()
  return useMemo<Components>(
    () => ({
      a: ({ href, children }) => {
        const to = inAppPath(href, window.location.origin, webUrl)
        if (to !== null) {
          return (
            <a
              href={to}
              onClick={(e) => {
                if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return
                e.preventDefault()
                navigate(to)
              }}
            >
              {children}
            </a>
          )
        }
        return (
          <a href={href} target="_blank" rel="noopener noreferrer">
            {children}
          </a>
        )
      },
    }),
    [navigate, webUrl],
  )
}

// Replies wrap to the panel's width instead of scrolling sideways: any long
// word or URL may break, code blocks wrap, and tables are fitted to the width
// with their cells wrapping.
const REPLY_CLASSES = [
  'prose prose-sm dark:prose-invert max-w-none min-w-0 text-gray-900 dark:text-gray-100',
  '[overflow-wrap:anywhere]',
  'prose-pre:whitespace-pre-wrap prose-pre:[overflow-wrap:anywhere] prose-pre:overflow-x-hidden',
  'prose-table:w-full prose-table:table-fixed prose-th:px-1 prose-td:px-1',
].join(' ')

function AssistantBubble({ text, components }: { text: string; components: Components }): ReactElement {
  return (
    <div className={REPLY_CLASSES} data-testid="assistant-reply">
      <ReactMarkdown remarkPlugins={[remarkGfm]} components={components}>
        {text}
      </ReactMarkdown>
    </div>
  )
}

/** The transcript, kept scrolled to the newest content unless the user scrolled up. */
export function AssistantMessageList({ items, partial, turnInFlight, tools, approvalWaits, answering, onAnswer, onRetry, onLoadOlder, olderStatus, sentCount, webUrl, agentName, onOpenScreen, waiting, waitingRows }: AssistantMessageListProps): ReactElement {
  const { t } = useTranslation()
  const components = useMarkdownComponents(webUrl)
  const scroller = useRef<HTMLDivElement>(null)
  const stick = useRef(true)

  useEffect(() => {
    const el = scroller.current
    if (el && stick.current) el.scrollTop = el.scrollHeight
  }, [items, partial, turnInFlight, tools, approvalWaits, waitingRows])

  // A send brings its message into view, even from far up the transcript.
  useLayoutEffect(() => {
    const el = scroller.current
    if (sentCount === 0 || !el) return
    stick.current = true
    el.scrollTop = el.scrollHeight
  }, [sentCount])

  const onScroll = () => {
    const el = scroller.current
    if (el) stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 48
  }

  // Older messages go in above what the user is reading: keep it in place.
  const anchor = useRef<number | null>(null)
  useLayoutEffect(() => {
    const el = scroller.current
    if (el && anchor.current !== null) {
      el.scrollTop = el.scrollHeight - anchor.current
      anchor.current = null
    }
  }, [items])
  const loadOlder = () => {
    const el = scroller.current
    if (!onLoadOlder) return
    if (el) {
      anchor.current = el.scrollHeight - el.scrollTop
      stick.current = false
    }
    onLoadOlder()
  }

  const lastIndex = items.length - 1
  return (
    <div ref={scroller} onScroll={onScroll} className="flex-1 space-y-3 overflow-y-auto overflow-x-hidden overscroll-contain px-4 py-3" aria-busy={turnInFlight} data-testid="assistant-messages">
      {onLoadOlder && (
        <div className="flex flex-col items-center gap-1">
          <button
            type="button"
            onClick={loadOlder}
            disabled={olderStatus === 'loading'}
            className="text-xs font-medium text-indigo-600 hover:underline disabled:opacity-50 dark:text-indigo-400"
          >
            {t('assistant.loadOlder')}
          </button>
          {olderStatus === 'failed' && <p className="text-xs text-red-600 dark:text-red-400" role="alert">{t('assistant.loadFailed')}</p>}
        </div>
      )}
      {items.length === 0 && !partial && !turnInFlight && waitingRows.length === 0 && (
        <p className="pt-8 text-center text-sm text-gray-500 dark:text-gray-400">{agentName === undefined ? t('assistant.empty') : t('assistant.agentEmpty', { agent: agentName })}</p>
      )}
      {items.map((item, i) => {
        switch (item.role) {
          case 'user':
            return (
              <div key={item.key} className="flex justify-end">
                <div className="max-w-[85%] whitespace-pre-wrap break-words rounded-2xl rounded-br-sm bg-indigo-600 px-3 py-2 text-sm text-white" data-testid="assistant-user-message">
                  {item.skill && (
                    <span className="mb-1 block w-fit rounded bg-white/20 px-1.5 py-0.5 text-xs font-medium" data-testid="assistant-user-skill">
                      {t('assistant.skills.badge', {
                        name: item.skill.name,
                        scope: t(`assistantSkills.scope.${item.skill.scope}`),
                        version: item.skill.version,
                      })}
                    </span>
                  )}
                  {item.run && (
                    <span className="mb-1 block w-fit rounded bg-white/20 px-1.5 py-0.5 text-xs font-medium" data-testid="assistant-user-run">
                      {t('assistant.run.badge', { from: item.run.from_name, to: item.run.to_name })}
                    </span>
                  )}
                  {tagSegments(item.text ?? '', item.tags ?? []).map((seg, n) =>
                    seg.tag?.path ? (
                      <Link
                        key={n}
                        to={seg.tag.path}
                        data-testid="assistant-user-tag"
                        className="underline decoration-white/60 hover:decoration-white"
                      >
                        {seg.text}
                      </Link>
                    ) : (
                      <span key={n}>{seg.text}</span>
                    ),
                  )}
                  {item.picks && item.picks.length > 0 && (
                    <div className="mt-1">
                      <PickChips picks={item.picks} />
                    </div>
                  )}
                </div>
              </div>
            )
          case 'assistant':
            if (!item.stopped) return <AssistantBubble key={item.key} text={item.text ?? ''} components={components} />
            return (
              <div key={item.key} className="space-y-1">
                {item.text?.trim() && <AssistantBubble text={item.text} components={components} />}
                <p className="text-xs text-gray-500 dark:text-gray-400" data-testid="assistant-stopped">{t('assistant.stopped')}</p>
              </div>
            )
          case 'tool':
            return <ToolCard key={item.key} item={item} onOpenScreen={onOpenScreen} />
          case 'approval':
            return (
              <ApprovalCard
                key={item.key}
                item={item}
                busy={answering}
                onAnswer={(allow, forChat) => item.approvalId && onAnswer(item.approvalId, allow, forChat)}
              />
            )
          case 'error': {
            const code = item.code && ERROR_CODES.has(item.code) ? item.code : 'turn_failed'
            return (
              <div key={item.key} className="rounded-md bg-red-50 px-3 py-2 text-sm text-red-700 dark:bg-red-900/20 dark:text-red-300" role="alert" data-testid="assistant-error">
                {t(`assistant.errors.${code}`)}
                {i === lastIndex && onRetry && (
                  <button type="button" onClick={onRetry} className="ml-2 font-medium underline hover:no-underline">
                    {t('assistant.retry')}
                  </button>
                )}
              </div>
            )
          }
        }
      })}
      {partial && <AssistantBubble text={partial} components={components} />}
      {turnInFlight && <WorkingLines tools={tools} approvalWaits={approvalWaits} replying={partial !== ''} agentName={agentName} />}
      {waiting}
    </div>
  )
}
