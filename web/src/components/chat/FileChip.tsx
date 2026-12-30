import type { ReactElement } from 'react'
import { Check } from 'lucide-react'
import { formatFileSize } from '@/utils/fileSize'
import type { StagedFile } from '@/utils/stagedFiles'

interface FileChipProps {
  name: string
  size: number
  onRemove: () => void
  /** The remove button's name. */
  removeLabel: string
  /** The file can't be removed now. */
  disabled?: boolean
  /** How its own upload stands, where each file has one. */
  upload?: Pick<StagedFile, 'state' | 'sent'>
}

/** Short uppercase type tag for a filename, e.g. "crash.log.txt" -> "TXT". */
function fileKind(filename: string): string {
  const ext = filename.includes('.') ? filename.split('.').pop() ?? '' : ''
  return (ext || 'file').slice(0, 4).toUpperCase()
}

/** A file picked but not sent yet: its type, name and size, or how far its upload is, and a remove button. */
export function FileChip({ name, size, onRemove, removeLabel, disabled, upload }: FileChipProps): ReactElement {
  const border = upload?.state === 'failed' ? 'border-red-400 dark:border-red-500' : 'border-gray-200 dark:border-gray-600'
  // The bytes sent count the request's own too.
  const percent = upload?.state === 'uploading' ? Math.min(100, Math.round((upload.sent / size) * 100)) : null
  return (
    <span
      data-testid="file-chip"
      className={`relative inline-flex max-w-full shrink-0 items-center gap-2 rounded-md border ${border} bg-gray-50 px-2 py-1 dark:bg-gray-800`}
    >
      <span className="rounded bg-gray-200 dark:bg-gray-700 px-1 text-[0.625rem] font-semibold tracking-wide text-gray-600 dark:text-gray-300">
        {fileKind(name)}
      </span>
      <span className="min-w-0 max-w-[14rem] truncate text-sm text-gray-900 dark:text-gray-100">{name}</span>
      <span className="shrink-0 text-xs text-gray-400 tabular-nums dark:text-gray-500">
        {percent === null ? formatFileSize(size) : `${percent}%`}
      </span>
      {upload?.state === 'uploaded' && <Check className="h-3.5 w-3.5 shrink-0 text-green-600 dark:text-green-400" aria-hidden />}
      <button
        type="button"
        onClick={onRemove}
        disabled={disabled}
        aria-label={removeLabel}
        className="text-gray-400 hover:text-gray-600 disabled:opacity-50 dark:hover:text-gray-300"
      >
        &times;
      </button>
      {percent !== null && (
        <span
          role="progressbar"
          aria-label={name}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={percent}
          className="absolute inset-x-1 bottom-0 h-0.5 overflow-hidden rounded-full bg-gray-200 dark:bg-gray-700"
        >
          <span className="block h-full bg-indigo-600 dark:bg-indigo-500" style={{ width: `${percent}%` }} />
        </span>
      )}
    </span>
  )
}
