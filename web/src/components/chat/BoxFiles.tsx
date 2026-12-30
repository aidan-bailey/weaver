import { useRef, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Paperclip } from 'lucide-react'
import { ERROR_TEXT, MUTED } from '@/components/ui/styles'
import { getLocalizedError } from '@/utils/apiError'
import type { BoxDraft } from '@/utils/boxDraft'
import { formatFileSize } from '@/utils/fileSize'
import { MAX_FILES, type Refusal, type StagedFile } from '@/utils/stagedFiles'
import { FileChip } from './FileChip'

/** What a chat that takes files gives its message box. */
export interface BoxAttach {
  files: StagedFile[]
  /** The files upload for a message on its way: the box takes nothing meanwhile. */
  busy: boolean
  /** What the last paste, drop or pick could not add. */
  refused: Refusal[]
  /** The largest file taken, in bytes; undefined while not known. */
  maxSize?: number
  /** `pasted`: the browser named them. `folders`: the names of folders that came with them, to be refused. */
  onAdd: (files: File[], from?: { pasted?: boolean; folders?: string[] }) => void
  onRemove: (key: string) => void
  /** Runs before the box clears; false keeps the box as it is. `left` gives what the box held once it is gone, null while it is there. */
  beforeSend: (left: () => BoxDraft | null) => Promise<boolean>
  /** The last message that took the files: a box that still holds its words, being newer than the one that sent it, drops them. */
  sent: { text: string; seq: number } | null
  /** What the person should know before they send files. */
  warning?: string | null
}

const REFUSALS = {
  too_large: 'chat.files.tooLarge',
  empty: 'chat.files.empty',
  too_many: 'chat.files.tooMany',
  folder: 'chat.files.folder',
} satisfies Record<Refusal['reason'], string>

/** The files a message box holds, with what was refused, what failed to upload, and the host's warning. */
export function BoxFiles({ attach, onRemoved }: { attach: BoxAttach; onRemoved: () => void }): ReactElement {
  const { t } = useTranslation()
  const { files, refused, maxSize, warning } = attach
  // One line for a reason: a drop can hold any number of files.
  const refusals = (Object.keys(REFUSALS) as Refusal['reason'][]).flatMap((reason) => {
    const names = refused.filter((r) => r.reason === reason).map((r) => r.name)
    return names.length === 0 ? [] : [{ reason, names: names.join(', ') }]
  })
  return (
    <>
      {files.length > 0 && (
        <div className="flex flex-wrap gap-2" data-testid="box-files">
          {files.map((file) => (
            <FileChip
              key={file.key}
              name={file.name}
              size={file.size}
              upload={file}
              disabled={file.state === 'uploading'}
              removeLabel={t('chat.files.remove', { name: file.name })}
              onRemove={() => {
                attach.onRemove(file.key)
                onRemoved()
              }}
            />
          ))}
        </div>
      )}
      {files.map(
        (file) =>
          file.state === 'failed' && (
            <p key={file.key} role="alert" className={`text-xs wrap-anywhere ${ERROR_TEXT}`}>
              {t('chat.files.failed', { name: file.name, error: getLocalizedError(file.error, t, 'attachments.uploadFailed') })}
            </p>
          ),
      )}
      {refusals.map(({ reason, names }) => (
        <p key={`${reason} ${names}`} role="alert" className={`line-clamp-3 text-xs wrap-anywhere ${ERROR_TEXT}`}>
          {t(REFUSALS[reason], { name: names, max: MAX_FILES, size: formatFileSize(maxSize ?? 0) })}
        </p>
      ))}
      {/* Always there, so a screen reader hears what appears in it. */}
      <p role="status" className={warning ? `text-xs ${MUTED}` : 'sr-only'}>
        {warning}
      </p>
    </>
  )
}

/** The paperclip: picks files from the device. */
export function AttachButton({ disabled, onPick }: { disabled: boolean; onPick: (files: File[]) => void }): ReactElement {
  const { t } = useTranslation()
  const input = useRef<HTMLInputElement>(null)
  return (
    <>
      <button
        type="button"
        onClick={() => input.current?.click()}
        disabled={disabled}
        aria-label={t('chat.files.attach')}
        className="rounded-md border border-gray-300 p-[9px] text-gray-700 hover:bg-gray-100 disabled:opacity-50 dark:border-gray-600 dark:text-gray-200 dark:hover:bg-gray-700"
      >
        <Paperclip className="h-4 w-4" aria-hidden />
      </button>
      <input
        ref={input}
        type="file"
        multiple
        disabled={disabled}
        className="hidden"
        onChange={(e) => {
          const files = Array.from(e.target.files ?? [])
          // The same file can be picked again.
          e.target.value = ''
          if (files.length > 0) onPick(files)
        }}
      />
    </>
  )
}
