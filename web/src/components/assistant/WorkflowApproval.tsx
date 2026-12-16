import type { ReactElement, ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import type { StatusChange, TransitionChange, WorkflowSave } from '@/utils/workflowApproval'

const RED = 'text-red-700 dark:text-red-400'
const MUTED = 'text-gray-500 dark:text-gray-400'
const BODY = 'text-xs text-gray-700 dark:text-gray-300 break-words'

// A category the app has no label for shows as the model sent it: the server
// judges validity, not the card.
const categoryLabel = (t: TFunction, c: string) => t(`global.categories.${c}`, { defaultValue: c })

// "display name (name, category)", from the fields the entry gives. An entry
// that gives only its name shows only that.
function statusLabel(t: TFunction, s: StatusChange): string {
  const details: string[] = []
  if (s.display_name !== undefined && s.display_name !== s.name) details.push(s.name)
  if (s.category !== undefined) details.push(categoryLabel(t, s.category))
  const head = s.display_name || s.name
  const label = details.length > 0 ? `${head} (${details.join(', ')})` : head
  // Shown 1-based; the tool's position is 0-based.
  return s.position !== undefined ? `${label}, ${t('assistant.workflowCard.position', { n: s.position + 1 })}` : label
}

function transitionLabel(t: TFunction, tr: TransitionChange): string {
  const label = `${tr.from} → ${tr.to}`
  if (tr.name === undefined) return label
  return tr.name === '' ? `${label} (${t('assistant.workflowCard.cleared')})` : `${label} “${tr.name}”`
}

function Heading({ children }: { children: ReactNode }): ReactElement {
  return <p className="pt-1 text-xs font-semibold text-gray-900 dark:text-gray-100">{children}</p>
}

function Items({ items, className = BODY, ordered = false }: { items: string[]; className?: string; ordered?: boolean }): ReactElement {
  const List = ordered ? 'ol' : 'ul'
  return (
    <List className={`${ordered ? 'list-decimal' : 'list-disc'} space-y-0.5 pl-5 ${className}`}>
      {items.map((text, i) => (
        <li key={i} className="break-words">
          {text}
        </li>
      ))}
    </List>
  )
}

// An edit's entries: the ones that aren't removals under "Add or change", the
// removals under "Remove", in red. The card can't say which entry adds and
// which changes an existing one without looking the workflow up, and it makes
// no request, so the two share a list.
function EditLists({ changes, removals }: { changes: string[]; removals: string[] }): ReactElement {
  const { t } = useTranslation()
  return (
    <>
      {changes.length > 0 && (
        <div>
          <div className={`text-xs ${MUTED}`}>{t('assistant.workflowCard.addOrChange')}</div>
          <Items items={changes} />
        </div>
      )}
      {removals.length > 0 && (
        <div>
          <div className={`text-xs font-medium ${RED}`}>{t('assistant.workflowCard.remove')}</div>
          <Items items={removals} className={`text-xs ${RED}`} />
        </div>
      )}
    </>
  )
}

/**
 * The transitions whose actions a save_workflow call deletes, in red: in the
 * card's body, or under the summary line when the rest of the input can't be
 * parsed.
 */
export function WorkflowDrops({ drops }: { drops: string[] }): ReactElement {
  const { t } = useTranslation()
  return (
    <div className={`space-y-0.5 ${RED}`} data-testid="assistant-workflow-drops">
      <p className="text-xs font-semibold">⚠ {t('assistant.workflowCard.dropsTitle')}</p>
      <Items items={drops} className={`text-xs ${RED}`} />
      <p className="text-xs">{t('assistant.workflowCard.dropsCheck')}</p>
    </div>
  )
}

/**
 * The body of a pending approval card for save_workflow: what a create sets, or
 * what an edit adds, changes and removes, and above all the transitions whose
 * actions the call deletes. It renders from the tool input alone, showing the
 * workflow as the model named it.
 */
export function WorkflowApproval({ save }: { save: WorkflowSave }): ReactElement {
  const { t } = useTranslation()
  const creating = save.mode === 'create'
  const title = creating
    ? t('assistant.workflowCard.createTitle', { name: save.name })
    : t('assistant.workflowCard.editTitle', { workflow: save.workflow })
  const kept = save.statuses.filter((s) => !s.remove)
  const removedStatuses = save.statuses.filter((s) => s.remove)
  const keptTransitions = save.transitions.filter((tr) => !tr.remove)
  const removedTransitions = save.transitions.filter((tr) => tr.remove)

  return (
    <div className="space-y-1.5" data-testid="assistant-workflow-card">
      <p className="text-sm font-medium text-gray-900 dark:text-gray-100 break-words">{title}</p>
      {!creating && save.name !== undefined && (
        <div className={BODY}>
          <span className={`font-medium ${MUTED}`}>{t('assistant.workflowCard.renameTo')} </span>
          {save.name}
        </div>
      )}
      {save.description !== undefined && (
        <div className={BODY}>
          <span className={`font-medium ${MUTED}`}>{t('assistant.workflowCard.description')} </span>
          {save.description === '' ? t('assistant.workflowCard.cleared') : save.description}
        </div>
      )}
      {save.agentMovesItems !== undefined && (
        <div className={BODY} data-testid="assistant-workflow-agent-moves-items">
          <span className={`font-medium ${MUTED}`}>{t('assistant.workflowCard.agentMovesItems')} </span>
          {save.agentMovesItems ? t('assistant.workflowCard.on') : t('assistant.workflowCard.off')}
        </div>
      )}
      {save.mergedStatus !== undefined && (
        <div className={BODY} data-testid="assistant-workflow-merged-status">
          <span className={`font-medium ${MUTED}`}>{t('assistant.workflowCard.mergedStatus')} </span>
          {save.mergedStatus === '' ? t('assistant.workflowCard.mergedStatusCleared') : save.mergedStatus}
        </div>
      )}
      {save.statuses.length > 0 && (
        <div data-testid="assistant-workflow-statuses">
          <Heading>{t('assistant.workflowCard.statuses')}</Heading>
          {creating ? (
            <Items ordered items={kept.map((s) => statusLabel(t, s))} />
          ) : (
            <EditLists changes={kept.map((s) => statusLabel(t, s))} removals={removedStatuses.map((s) => statusLabel(t, s))} />
          )}
        </div>
      )}
      {save.transitions.length > 0 && (
        <div data-testid="assistant-workflow-transitions">
          <Heading>{t('assistant.workflowCard.transitions')}</Heading>
          {creating ? (
            <Items items={keptTransitions.map((tr) => transitionLabel(t, tr))} />
          ) : (
            <EditLists
              changes={keptTransitions.map((tr) => transitionLabel(t, tr))}
              removals={removedTransitions.map((tr) => transitionLabel(t, tr))}
            />
          )}
        </div>
      )}
      {save.dropsActionsOn.length > 0 && <WorkflowDrops drops={save.dropsActionsOn} />}
      {save.removesStatus && <p className={`text-xs ${MUTED}`}>{t('assistant.workflowCard.statusRemovalNote')}</p>}
    </div>
  )
}
