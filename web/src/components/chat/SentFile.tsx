import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Paperclip } from 'lucide-react'
import { getAttachmentDownloadURL } from '@/api/workitems'
import { AuthImage } from '@/components/ui/AuthImage'
import { BORDER, ERROR_TEXT, MUTED } from '@/components/ui/styles'
import { FilePreviewModal, type PreviewTarget } from '@/components/workitems/FilePreviewModal'
import { useFileDownload } from '@/hooks/useFileDownload'
import type { MessageFile } from '@/utils/agentMessage'
import { getPreviewType, hasThumbnail } from '@/utils/filePreview'
import { formatFileSize } from '@/utils/fileSize'

/** Where a message's files live. */
export interface MessageHome {
  projectKey: string
  itemNumber: number
  namespace?: string
}

// A size of its own, whatever it holds: an image that loads late, or fails to, moves nothing in a transcript that is
// kept at its end.
const TILE = `flex h-40 w-56 max-w-full items-center justify-center overflow-hidden rounded-md border ${BORDER}`
const CHIP = `inline-flex max-w-full items-center gap-1.5 rounded-md border ${BORDER} px-2 py-1 text-xs text-gray-700 dark:text-gray-200`
const PRESSABLE = 'hover:bg-gray-50 dark:hover:bg-gray-800'

/** Brings what a click answered into view: at the end of a transcript it would grow below the fold. */
function showWhole(el: HTMLElement | null): void {
  el?.scrollIntoView({ block: 'nearest' })
}

function NameAndSize({ file }: { file: MessageFile }): ReactElement {
  return (
    <>
      <span className="min-w-0 text-start wrap-anywhere">{file.name}</span>
      <span className={`shrink-0 ${MUTED}`}>{formatFileSize(file.size)}</span>
    </>
  )
}

/**
 * One file of a sent message: a thumbnail or a chip that opens its preview, or downloads it where its type has none.
 * Its name, type and size are what the message's text says; only its id goes into the URL. Without a `home` there is
 * nothing to open.
 */
export function SentFile({ file, home }: { file: MessageFile; home?: MessageHome }): ReactElement {
  const { t } = useTranslation()
  const [preview, setPreview] = useState<PreviewTarget | null>(null)
  const [previewMissing, setPreviewMissing] = useState(false)
  // The status the thumbnail failed with, 0 for one with no answer or no image in it.
  const [thumbnailFailed, setThumbnailFailed] = useState<number | null>(null)
  const { download, failed } = useFileDownload()

  if (!home) {
    return (
      <span className={CHIP} data-testid="agent-message-file">
        <Paperclip className="h-3.5 w-3.5 shrink-0" aria-hidden />
        <NameAndSize file={file} />
      </span>
    )
  }

  const { projectKey, itemNumber, namespace } = home
  const url = getAttachmentDownloadURL(projectKey, itemNumber, file.id, namespace)
  const thumbnail = hasThumbnail(file.contentType, file.size)
  const goneOnClick = previewMissing || failed?.missing === true
  const gone = goneOnClick || thumbnailFailed === 404

  function open() {
    if (getPreviewType(file.contentType, file.name) === null) {
      void download(url, file.name)
      return
    }
    setPreview({
      kind: 'attachment',
      attachment: { id: file.id, filename: file.name, content_type: file.contentType },
      projectKey,
      itemNumber,
      downloadUrl: url,
    })
  }

  let drawn: ReactElement
  if (gone) {
    drawn = (
      <span className={thumbnail ? TILE : CHIP} role={goneOnClick ? 'alert' : undefined} ref={goneOnClick ? showWhole : undefined}>
        <span className={`min-w-0 text-xs wrap-anywhere ${thumbnail ? 'line-clamp-6 px-2 text-center' : ''} ${MUTED}`}>
          {t('agent.files.gone', { name: file.name })}
        </span>
      </span>
    )
  } else if (thumbnail) {
    drawn = (
      <button type="button" className={`${TILE} ${PRESSABLE}`} aria-label={`${file.name} ${formatFileSize(file.size)}`} onClick={open}>
        {thumbnailFailed === null ? (
          <AuthImage
            src={url}
            alt={file.name}
            className="max-h-full max-w-full object-contain"
            onFetchFailed={setThumbnailFailed}
            onError={() => setThumbnailFailed(0)}
          />
        ) : (
          <span className="line-clamp-6 px-2 text-center text-xs text-gray-700 wrap-anywhere dark:text-gray-200">
            {file.name} <span className={MUTED}>{formatFileSize(file.size)}</span>
          </span>
        )}
      </button>
    )
  } else {
    drawn = (
      <button type="button" className={`${CHIP} ${PRESSABLE}`} onClick={open}>
        <Paperclip className="h-3.5 w-3.5 shrink-0" aria-hidden />
        <NameAndSize file={file} />
      </button>
    )
  }

  return (
    <div className="max-w-full" data-testid="agent-message-file">
      {drawn}
      {failed && !failed.missing && (
        <p ref={showWhole} role="alert" className={`mt-1 text-xs break-words ${ERROR_TEXT}`}>
          {t('attachments.downloadFailed', { filename: file.name })}
        </p>
      )}
      {preview && (
        <FilePreviewModal
          target={preview}
          onClose={() => setPreview(null)}
          onMissing={() => {
            setPreview(null)
            setPreviewMissing(true)
          }}
        />
      )}
    </div>
  )
}
