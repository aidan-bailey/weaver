// Ported from loom internal/web/ui/src/conversation/Asks.tsx and commands/asks.ts @ e68262ec.
import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { AnswerBody, Ask } from '@/api/loomTypes'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { useAnswerAgentAsk } from '@/hooks/useAgentSession'
import { getLocalizedError } from '@/utils/apiError'
import {
  allowBody,
  answerBody,
  emptyAnswer,
  emptyDraft,
  isPlanApproval,
  pickOption,
  setOther,
  suggestionPersists,
  tooLong,
  type AskDraft,
  type QuestionDraft,
} from '@/utils/loomAsks'
import { AskTextModal } from './AskTextModal'
import { BORDER, ERROR_TEXT, MUTED, TEXT_INPUT } from '@/components/ui/styles'
import { MONO_BLOCK } from './styles'

interface ItemRef {
  projectKey: string
  itemNumber: number
  /** The item's project namespace, when it isn't the one in the URL (the Feed shows several). */
  namespace?: string
}

/** Asks draws a card per ask the session holds: a question form, a permission card, or a neutral card. */
export function Asks({ projectKey, itemNumber, namespace, asks }: ItemRef & { asks: Ask[] }): ReactElement | null {
  if (asks.length === 0) return null
  return (
    <div className="flex flex-col gap-3">
      {asks.map((ask) => (
        <AskCard key={ask.id} projectKey={projectKey} itemNumber={itemNumber} namespace={namespace} ask={ask} />
      ))}
    </div>
  )
}

type AskModal = null | 'deny' | 'chat' | { saveRule: number }

function AskCard({ projectKey, itemNumber, namespace, ask }: ItemRef & { ask: Ask }): ReactElement {
  const { t } = useTranslation()
  const answer = useAnswerAgentAsk(projectKey, itemNumber, namespace)
  const [error, setError] = useState('')
  const [modal, setModal] = useState<AskModal>(null)
  const busy = ask.answering || answer.isPending

  function send(body: AnswerBody) {
    setError('')
    answer.mutate(
      { ask: ask.id, body },
      {
        onSuccess: () => setModal(null),
        onError: (err) => setError(getLocalizedError(err, t, 'agent.ask.failed')),
      },
    )
  }

  function allow(suggestion: number) {
    if (suggestionPersists(ask, suggestion)) setModal({ saveRule: suggestion })
    else send(allowBody(ask, suggestion))
  }

  const plan = isPlanApproval(ask)

  return (
    <div data-ask={ask.id} className={`space-y-2 rounded-lg border ${BORDER} bg-white dark:bg-gray-800 p-3 text-gray-900 dark:text-gray-100`}>
      {ask.agent !== '' && <p className={`text-xs ${MUTED}`}>{t('agent.ask.askedBy', { agent: ask.agent })}</p>}
      {ask.kind === 'question' ? (
        <QuestionAsk ask={ask} busy={busy} onAnswer={send} onChat={() => setModal('chat')} />
      ) : ask.kind === 'permission' ? (
        <PermissionAsk ask={ask} busy={busy} onAllow={allow} onDeny={() => setModal('deny')} />
      ) : (
        <p className={`text-sm ${MUTED}`}>
          <span className="font-mono">{String(ask.kind)}</span> {t('agent.ask.unknown')}
        </p>
      )}
      {busy && <p className={`text-xs ${MUTED}`}>{t('agent.ask.sending')}</p>}
      {error && modal === null && <p className={`text-sm ${ERROR_TEXT}`}>{error}</p>}

      {modal === 'deny' && (
        <AskTextModal
          title={plan ? t('agent.ask.requestChangesTitle') : t('agent.ask.denyTitle')}
          body={plan ? t('agent.ask.requestChangesBody') : t('agent.ask.denyBody')}
          fieldLabel={plan ? t('agent.ask.requestChangesField') : t('agent.ask.denyField')}
          action={plan ? t('agent.ask.requestChangesAction') : t('agent.ask.deny')}
          destructive={!plan}
          busy={answer.isPending}
          error={error}
          onClose={() => setModal(null)}
          onConfirm={(text) => send({ allow: false, message: text })}
        />
      )}
      {modal === 'chat' && (
        <AskTextModal
          title={t('agent.ask.chat')}
          body={t('agent.ask.chatBody')}
          fieldLabel={t('agent.ask.chatField')}
          action={t('agent.ask.send')}
          busy={answer.isPending}
          error={error}
          onClose={() => setModal(null)}
          onConfirm={(text) => send({ chat: true, chat_text: text })}
        />
      )}
      {modal !== null && typeof modal === 'object' && (
        <Modal open onClose={() => setModal(null)} title={t('agent.ask.saveRuleTitle')}>
          <div className="space-y-3">
            <p className="text-sm text-gray-600 dark:text-gray-300">
              {t('agent.ask.saveRuleBody', { label: ask.suggestions?.[modal.saveRule - 1]?.label ?? '' })}
            </p>
            {error && <p className={`text-sm ${ERROR_TEXT}`}>{error}</p>}
            <div className="flex justify-end gap-2">
              <Button type="button" variant="secondary" onClick={() => setModal(null)}>{t('common.cancel')}</Button>
              <Button type="button" disabled={answer.isPending} onClick={() => send(allowBody(ask, modal.saveRule))}>
                {t('agent.ask.saveRuleAction')}
              </Button>
            </div>
          </div>
        </Modal>
      )}
    </div>
  )
}

function PermissionAsk({ ask, busy, onAllow, onDeny }: { ask: Ask; busy: boolean; onAllow: (suggestion: number) => void; onDeny: () => void }): ReactElement {
  const { t } = useTranslation()
  const plan = isPlanApproval(ask)
  return (
    <div className="flex flex-col gap-2">
      <div className="font-mono text-[13px]">{ask.tool}</div>
      {(ask.input ?? []).map((block, i) => (
        <div key={i} className="flex flex-col gap-1">
          <div className={`text-xs ${MUTED}`}>
            {block.label}
            {block.cut ? ` ${t('agent.ask.cut')}` : ''}
          </div>
          {block.mono ? <pre className={MONO_BLOCK}>{block.text}</pre> : <p className="text-sm">{block.text}</p>}
        </div>
      ))}
      <div className="flex flex-col gap-2">
        <Button size="sm" disabled={busy} onClick={() => onAllow(0)}>{plan ? t('agent.ask.approvePlan') : t('agent.ask.allow')}</Button>
        {(ask.suggestions ?? []).map((g, i) => (
          <Button key={i} size="sm" variant="secondary" disabled={busy} onClick={() => onAllow(i + 1)}>
            {g.label}
          </Button>
        ))}
        <Button size="sm" variant={plan ? 'secondary' : 'danger'} disabled={busy} onClick={onDeny}>
          {plan ? t('agent.ask.requestChanges') : t('agent.ask.deny')}
        </Button>
      </div>
    </div>
  )
}

function QuestionAsk({ ask, busy, onAnswer, onChat }: { ask: Ask; busy: boolean; onAnswer: (body: AnswerBody) => void; onChat: () => void }): ReactElement {
  const { t } = useTranslation()
  const [draft, setDraft] = useState<AskDraft>(() => emptyDraft(ask))
  const edit = (question: string, fn: (a: QuestionDraft) => QuestionDraft) =>
    setDraft((d) => ({ answers: { ...d.answers, [question]: fn(d.answers[question] ?? emptyAnswer()) } }))
  const over = tooLong(draft)
  const body = answerBody(ask, draft)
  return (
    <div className="flex flex-col gap-3">
      {(ask.questions ?? []).map((question) => {
        const a = draft.answers[question.question] ?? emptyAnswer()
        const options = question.options ?? []
        const previewed = [...a.labels]
          .reverse()
          .map((label) => options.find((o) => o.label === label)?.preview)
          .find((preview) => preview !== undefined && preview !== '')
        return (
          <fieldset key={question.question} disabled={busy} className="flex flex-col gap-2 border-0 p-0">
            <legend className="mb-1 flex items-center gap-2 text-sm">
              <Badge>{question.header}</Badge>
              {question.question}
            </legend>
            {options.map((option) => (
              <label key={option.label} className="flex items-start gap-2">
                <input
                  type={question.multi ? 'checkbox' : 'radio'}
                  name={`${ask.id}\u0000${question.question}`}
                  aria-label={option.label}
                  checked={a.labels.includes(option.label)}
                  onChange={() => edit(question.question, (x) => pickOption(x, option.label, question.multi))}
                  className="mt-1"
                />
                <span className="flex flex-col">
                  <span className="text-sm">{option.label}</span>
                  {option.description !== '' && <span className={`text-xs ${MUTED}`}>{option.description}</span>}
                </span>
              </label>
            ))}
            {previewed !== undefined && <pre className={MONO_BLOCK}>{previewed}</pre>}
            <input
              type="text"
              placeholder={t('agent.ask.other')}
              aria-label={t('agent.ask.otherLabel', { question: question.question })}
              value={a.other}
              onChange={(e) => {
                const other = e.target.value
                edit(question.question, (x) => setOther(x, other, question.multi))
              }}
              className={TEXT_INPUT}
            />
            <input
              type="text"
              placeholder={t('agent.ask.note')}
              aria-label={t('agent.ask.noteLabel', { question: question.question })}
              value={a.note}
              onChange={(e) => {
                const note = e.target.value
                edit(question.question, (x) => ({ ...x, note }))
              }}
              className={TEXT_INPUT}
            />
          </fieldset>
        )
      })}
      {over && <p role="alert" className={`text-xs ${ERROR_TEXT}`}>{t('agent.ask.tooLong')}</p>}
      <div className="flex gap-2">
        <Button size="sm" disabled={busy || body === null || over} onClick={() => body && onAnswer(body)}>
          {t('agent.ask.answer')}
        </Button>
        <Button size="sm" variant="secondary" disabled={busy} onClick={onChat}>{t('agent.ask.chat')}</Button>
      </div>
    </div>
  )
}
