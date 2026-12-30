import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { MUTED } from '@/components/ui/styles'
import type { MessagePart } from '@/utils/agentMessage'
import { tagSegments } from '@/utils/assistantTags'
import { markThumbnails } from '@/utils/filePreview'
import { FOLD_LINES, foldMessage } from '@/utils/messageLines'
import { SentFile, type MessageHome } from './SentFile'

export type { MessageHome } from './SentFile'

interface SentMessageProps {
  parts: MessagePart[]
  /** Where its files live; without it they are named and can't be opened. */
  home?: MessageHome
  /** The text's end is cut away. */
  cut?: boolean
  /** A slash command. */
  command?: boolean
}

/**
 * A message as the person wrote it: the words with their tags as links, the files, and what the agent was told about
 * the tags, closed. A long one folds by its words; its files and details show either way. The text can be anyone's, so
 * all of it is drawn as text.
 */
export function SentMessage({ parts, home, cut = false, command = false }: SentMessageProps): ReactElement {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const folds = foldMessage(parts.map((part) => part.said), open ? Infinity : FOLD_LINES)
  const foldedAt = folds.findIndex((fold) => fold.more > 0)
  const thumbnails = markThumbnails(parts.map((part) => part.files))
  const more = folds.reduce((sum, fold) => sum + fold.more, 0)

  return (
    <div className="space-y-2">
      {parts.map((part, i) => {
        const { shown } = folds[i]
        // The mark of the cut stands behind the last thing the text still had.
        const cutHere = cut && i === parts.length - 1
        const cutDetails = cutHere && part.details !== ''
        const cutFiles = cutHere && !cutDetails && part.files.length > 0
        const cutWords = cutHere && !cutDetails && !cutFiles && folds[i].more === 0
        return (
          // The parts of a text never change places.
          <div key={i} className="space-y-1 empty:hidden">
            {(shown !== '' || cutWords) && (
              <div className={`text-sm break-words whitespace-pre-wrap text-gray-900 dark:text-gray-100 ${command ? 'font-mono' : ''}`}>
                {tagSegments(shown, part.tags).map((seg, n) =>
                  seg.tag?.path ? (
                    <Link
                      key={n}
                      to={seg.tag.path}
                      data-testid="agent-message-tag"
                      className="text-indigo-600 hover:underline dark:text-indigo-400"
                    >
                      {seg.text}
                    </Link>
                  ) : (
                    seg.text
                  ),
                )}
                {cutWords && '…'}
              </div>
            )}
            {i === foldedAt && (
              <button type="button" className={`text-xs ${MUTED} hover:underline`} onClick={() => setOpen(true)}>
                {t('agent.turns.moreLines', { n: more })}
              </button>
            )}
            {part.files.length > 0 && (
              <div className="flex flex-wrap items-start gap-2">
                {part.files.map((file, n) => (
                  // The text may name one file twice.
                  <SentFile key={`${n} ${file.id}`} file={file} home={home} thumbnail={thumbnails[i][n]} />
                ))}
                {cutFiles && <span className={`text-sm ${MUTED}`}>…</span>}
              </div>
            )}
            {part.details !== '' && (
              <details data-testid="agent-message-details">
                <summary className={`cursor-pointer text-xs ${MUTED}`}>
                  {t('agent.message.details', { count: part.tags.length })}
                </summary>
                <div className={`mt-1 text-xs break-words whitespace-pre-wrap ${MUTED}`}>
                  {cutDetails ? part.details + '…' : part.details}
                </div>
              </details>
            )}
          </div>
        )
      })}
    </div>
  )
}
