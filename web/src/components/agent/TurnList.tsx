// Ported from loom internal/web/ui/src/conversation/TurnList.tsx @ e68262ec.
import { useMemo, useState, type ReactElement, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { Item as ItemData, ItemKind, Step, Turn } from '@/api/loomTypes'
import { SentMessage, type MessageHome } from '@/components/chat/SentMessage'
import { readAgentMessage, type MessagePart, type SendExtras } from '@/utils/agentMessage'
import type { SteeredMessage } from '@/utils/agentSteered'
import { clock, turnLabel } from '@/utils/loomTurns'
import { LoomMarkdown } from './LoomMarkdown'
import { BORDER, ERROR_TEXT, MUTED } from '@/components/ui/styles'

/** What someone said to Claude, boxed under who and when. */
function Said({ legend, testId, children }: { legend: string; testId?: string; children: ReactNode }): ReactElement {
  return (
    <fieldset className={`rounded-lg border ${BORDER} px-3 pb-2`} data-testid={testId}>
      <legend className={`px-1 text-[11px] uppercase ${MUTED}`}>{legend}</legend>
      {children}
    </fieldset>
  )
}

/** A message of one part. */
function onePart(said: string, { tags = [], files = [] }: Partial<SendExtras> = {}): MessagePart[] {
  return [{ said, tags, files, details: '', cut: false }]
}

function Prompt({ turn, home }: { turn: Turn; home?: MessageHome }): ReactElement {
  const { t } = useTranslation()
  const { from, text, cut, command } = turn
  // Only a message the person sent has blocks behind its words, and a command goes without them.
  const parts = useMemo(() => (from === 'you' && !command ? readAgentMessage(text, cut) : onePart(text)), [from, text, cut, command])
  const at = clock(turn.at)
  const label = turnLabel(turn)
  const who = label.text ?? t(label.key ?? '', label.params)
  return (
    <Said legend={at === '' ? who : `${who} · ${at}`}>
      <SentMessage parts={parts} home={home} cut={cut} command={command} />
    </Said>
  )
}

/** useFold is a fold's open state: the reader's choice once made, else auto. */
function useFold(auto: boolean): [boolean, (open: boolean) => void] {
  const [chosen, setChosen] = useState<boolean | undefined>(undefined)
  return [chosen ?? auto, setChosen]
}

function Thinking({ item, auto }: { item: ItemData; auto: boolean }): ReactElement {
  const { t } = useTranslation()
  const [open, setOpen] = useFold(auto)
  const text = item.text ?? ''
  const first = text.split('\n').find((l) => l.trim() !== '') ?? ''
  return (
    <details open={open} onToggle={(e) => { if (e.currentTarget.open !== open) setOpen(e.currentTarget.open) }}>
      <summary className={`cursor-pointer text-xs ${MUTED}`}>{t('agent.turns.thinking', { first })}</summary>
      <div className={`text-xs break-words whitespace-pre-wrap ${MUTED}`}>{item.truncated === true ? text + '…' : text}</div>
    </details>
  )
}

function StepRow({ step, live }: { step: Step; live: boolean }): ReactElement {
  const { t } = useTranslation()
  const agent = step.agent ?? ''
  const running = live && step.state === 'pending'
  let glyph: ReactElement | null = null
  if (running || (agent !== '' && !step.finished)) glyph = <span className="text-indigo-600 dark:text-indigo-400">◐</span>
  else if (step.state === 'failed') glyph = <span className={ERROR_TEXT}>×</span>
  else if (step.state === 'interrupted') glyph = <span className={MUTED}>×</span>
  let end = ''
  if (running) end = t('agent.turns.running')
  else if (step.state === 'pending') end = t('agent.turns.noResult')
  return (
    <div className="grid grid-cols-[1rem_auto_1fr_auto] items-baseline gap-2 text-xs">
      <span className="w-4">{glyph}</span>
      <span className={`font-mono ${MUTED}`}>{step.tool}</span>
      <span className="min-w-0 truncate text-gray-700 dark:text-gray-300">{step.summary}</span>
      <span className={MUTED}>{end}</span>
    </div>
  )
}

function Steps({ item, live, auto }: { item: ItemData; live: boolean; auto: boolean }): ReactElement {
  const { t } = useTranslation()
  const [open, setOpen] = useFold(auto)
  const steps = item.steps ?? []
  const total = item.total ?? 0
  const failed = item.failed ?? 0
  const hidden = total - steps.length
  return (
    <details open={open} onToggle={(e) => { if (e.currentTarget.open !== open) setOpen(e.currentTarget.open) }}>
      <summary className={`cursor-pointer text-xs ${MUTED}`}>
        {t('agent.turns.steps', { n: total })}
        {failed > 0 && <span className={`ml-2 ${ERROR_TEXT}`}>{t('agent.turns.failed', { n: failed })}</span>}
      </summary>
      {hidden > 0 && <div className={`text-[11px] ${MUTED}`}>{t('agent.turns.earlierSteps', { n: hidden })}</div>}
      {steps.map((step, i) => (
        <StepRow key={i} step={step} live={live} />
      ))}
    </details>
  )
}

function Item({ item, live, remote, autoOpen }: { item: ItemData; live: boolean; remote: string; autoOpen: boolean }): ReactElement {
  const { t } = useTranslation()
  switch (item.kind) {
    case 'text':
      return (
        <div className="text-sm text-gray-900 dark:text-gray-100">
          <LoomMarkdown blocks={item.blocks ?? []} />
          {item.truncated === true && (
            <p className={`text-[11px] ${MUTED}`}>
              {remote === '' ? (
                t('agent.turns.continues')
              ) : (
                <a href={remote} target="_blank" rel="noopener noreferrer" className="underline">
                  {t('agent.turns.continues')}
                </a>
              )}
            </p>
          )}
        </div>
      )
    case 'thinking':
      return <Thinking item={item} auto={autoOpen} />
    case 'steps':
      return <Steps item={item} live={live} auto={autoOpen} />
    case 'compacted': {
      const at = clock(item.at)
      return (
        <div className={`my-2 text-center text-[11px] uppercase ${MUTED}`}>
          {at === '' ? t('agent.turns.compacted') : `${t('agent.turns.compacted')} ${at}`}
        </div>
      )
    }
    case 'note':
      return item.error === true ? (
        <div className={`text-xs ${ERROR_TEXT}`}>{item.text}</div>
      ) : (
        <div className={`text-xs ${MUTED}`}>{`× ${item.text ?? ''}`}</div>
      )
    default: {
      const text = item.text ?? ''
      return (
        <div className={`text-xs ${MUTED}`}>
          <span className="font-mono">{String(item.kind)}</span>
          {text === '' ? null : ` ${text}`}
        </div>
      )
    }
  }
}

function ClaudeSide({ turn, live, remote }: { turn: Turn; live: boolean; remote: string }): ReactElement | null {
  const { t } = useTranslation()
  const items = turn.items ?? []
  if (items.length === 0) return null
  const said = items.some((i) => i.kind !== 'compacted')
  const at = clock(items[items.length - 1]?.at ?? '')
  const lastOf = (kind: ItemKind): number => items.map((i) => i.kind).lastIndexOf(kind)
  const lastSteps = lastOf('steps')
  const lastThinking = lastOf('thinking')
  const claude = t('agent.turns.claude')
  const label = live ? t('agent.turns.working') : at === '' ? claude : `${claude} · ${at}`
  return (
    <div className="mt-2 space-y-1">
      {said && <div className={`text-[11px] uppercase ${MUTED}`}>{label}</div>}
      {items.map((item, i) => (
        <Item key={i} item={item} live={live} remote={remote} autoOpen={live && (i === lastSteps || i === lastThinking)} />
      ))}
    </div>
  )
}

interface TurnListProps {
  turns: Turn[]
  live: boolean
  remote: string
  /** Where the messages' files live. */
  home?: MessageHome
  /** The messages read mid-turn, which no turn holds, by the id of the turn each follows. */
  steered?: Map<number, SteeredMessage[]>
  /** The turn after which to say it was stopped. */
  stopAfter?: number | null
}

/** TurnList is a conversation's turns, oldest first: each prompt in a box, Claude's items below it. */
export function TurnList({ turns, live, remote, home, steered, stopAfter = null }: TurnListProps): ReactElement {
  const { t } = useTranslation()
  return (
    <div>
      {turns.map((turn, i) => (
        <article key={turn.id} className="mb-4">
          {turn.partial ? <p className={`text-[11px] ${MUTED}`}>{t('agent.turns.startEarlier')}</p> : <Prompt turn={turn} home={home} />}
          <ClaudeSide turn={turn} live={live && i === turns.length - 1} remote={remote} />
          {steered?.get(turn.id)?.map((message) => (
            <div key={message.id} className="mt-2">
              <Said legend={t('agent.turns.readMidTurn')} testId="steered-message">
                <SentMessage parts={onePart(message.text, message)} home={home} />
              </Said>
            </div>
          ))}
          {turn.id === stopAfter && (
            <p data-testid="turn-stopped" className={`mt-2 text-xs ${MUTED}`}>
              {t('agent.turns.stopped')}
            </p>
          )}
        </article>
      ))}
    </div>
  )
}
