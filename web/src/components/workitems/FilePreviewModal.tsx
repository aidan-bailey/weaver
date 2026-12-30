import { useState, useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { Tooltip } from '@/components/ui/Tooltip'
import { getToken } from '@/api/client'
import { getAttachmentDownloadURL } from '@/api/workitems'
import { useFileDownload } from '@/hooks/useFileDownload'
import type { Attachment } from '@/api/workitems'
import { getPreviewType, servedAs } from '@/utils/filePreview'
import type { PreviewType } from '@/utils/filePreview'
import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { markdownComponents } from '@/components/ui/markdownComponents'

/** What the preview reads of an attachment. */
type PreviewAttachment = Pick<Attachment, 'id' | 'filename' | 'content_type'> & { comment?: string }

export type PreviewTarget =
  | { kind: 'attachment'; attachment: PreviewAttachment; projectKey: string; itemNumber: number; downloadUrl?: string }
  | { kind: 'image'; src: string; label?: string; comment?: string }

interface FilePreviewModalProps {
  target: PreviewTarget | null
  onClose: () => void
  /** Called when the API no longer has the file. */
  onMissing?: () => void
  /**
   * For a target whose type is only claimed: called, and nothing is drawn, when the server gives the file another.
   * Absent, the target's type is taken as it is.
   */
  onOtherType?: () => void
}

function getTargetInfo(target: PreviewTarget): { url: string; filename: string; comment?: string; previewType: PreviewType } {
  if (target.kind === 'image') {
    const filename = target.label ?? target.src.split('/').pop() ?? 'image'
    return { url: target.src, filename, comment: target.comment, previewType: 'image' }
  }
  const { attachment, projectKey, itemNumber, downloadUrl } = target
  const url = downloadUrl ?? getAttachmentDownloadURL(projectKey, itemNumber, attachment.id)
  const previewType = getPreviewType(attachment.content_type, attachment.filename) ?? 'image'
  return { url, filename: attachment.filename, comment: attachment.comment || undefined, previewType }
}

export function FilePreviewModal({ target, onClose, onMissing, onOtherType }: FilePreviewModalProps) {
  const { t } = useTranslation()
  const containerRef = useRef<HTMLDivElement>(null)
  const [blobUrl, setBlobUrl] = useState<string | null>(null)
  const [textContent, setTextContent] = useState<string | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState(false)
  const { download, failed: failedDownload, clearFailed } = useFileDownload()

  const info = target ? getTargetInfo(target) : null

  useEffect(() => {
    if (target) containerRef.current?.focus()
    clearFailed()
  }, [target, clearFailed])

  useEffect(() => {
    if (!info) return

    let revoked = false
    setLoading(true)
    setError(false)
    setBlobUrl(null)
    setTextContent(null)

    const token = getToken()

    fetch(info.url, {
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    })
      .then((res) => {
        if (res.status === 404 && !revoked) onMissing?.()
        if (!res.ok) throw new Error(`HTTP ${res.status}`)
        if (onOtherType && !servedAs(info.previewType, res.headers.get('Content-Type') ?? '')) {
          if (!revoked) onOtherType()
          return res.body?.cancel()
        }
        if (info.previewType === 'markdown' || info.previewType === 'text') {
          return res.text().then((text) => {
            if (!revoked) setTextContent(text)
          })
        }
        return res.blob().then((blob) => {
          if (!revoked) setBlobUrl(URL.createObjectURL(blob))
        })
      })
      .catch(() => {
        if (!revoked) setError(true)
      })
      .finally(() => {
        if (!revoked) setLoading(false)
      })

    return () => {
      revoked = true
      setBlobUrl((prev) => {
        if (prev) URL.revokeObjectURL(prev)
        return null
      })
    }
  }, [target]) // eslint-disable-line react-hooks/exhaustive-deps

  return (
    <Modal open={!!target} onClose={onClose} label={info?.filename} size="full">
     <div ref={containerRef} tabIndex={-1} className="flex flex-col h-full outline-none">
      {/* Header */}
      <div className="flex items-center justify-between px-4 py-3 border-b border-gray-200 dark:border-gray-700 shrink-0" onMouseEnter={() => containerRef.current?.focus()}>
        <div className="min-w-0 mr-4 truncate">
          <span className="text-sm font-medium text-gray-900 dark:text-gray-100">
            {info?.filename}
          </span>
          {info?.comment && (
            <Tooltip content={info.comment}>
              <span className="text-sm text-gray-500 dark:text-gray-400">
                {' '}&mdash; {info.comment}
              </span>
            </Tooltip>
          )}
        </div>
        <div className="flex items-center gap-2">
          <Tooltip content={t('preview.download')}>
            <button
              aria-label={t('preview.download')}
              className="p-1.5 text-gray-500 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200 rounded hover:bg-gray-100 dark:hover:bg-gray-700"
              onClick={() => { if (info) void download(info.url, info.filename) }}
            >
              <svg className="w-4 h-4" fill="none" viewBox="0 0 16 16" stroke="currentColor" strokeWidth="1.5">
                <path strokeLinecap="round" strokeLinejoin="round" d="M8 2v8m0 0l-3-3m3 3l3-3M3 12h10" />
              </svg>
            </button>
          </Tooltip>
          <Tooltip content={t('preview.close')}>
            <button
              aria-label={t('preview.close')}
              className="p-1.5 text-gray-500 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200 rounded hover:bg-gray-100 dark:hover:bg-gray-700"
              onClick={onClose}
            >
              <svg className="w-4 h-4" fill="none" viewBox="0 0 16 16" stroke="currentColor" strokeWidth="1.5">
                <path strokeLinecap="round" strokeLinejoin="round" d="M4 4l8 8M12 4l-8 8" />
              </svg>
            </button>
          </Tooltip>
        </div>
      </div>

      {failedDownload && failedDownload.url === info?.url && (
        <p role="alert" className="px-4 pt-3 text-sm text-red-600 dark:text-red-400 break-words">{t('attachments.downloadFailed', { filename: failedDownload.filename })}</p>
      )}

      {/* Content */}
      <div className="flex-1 overflow-auto flex items-center justify-center p-4">
        {loading && <Spinner size="lg" />}

        {error && (
          <p className="text-sm text-red-500">{t('preview.loadError')}</p>
        )}

        {!loading && !error && info?.previewType === 'image' && blobUrl && (
          <img
            src={blobUrl}
            alt={info.filename}
            className="max-w-full max-h-full object-contain"
          />
        )}

        {!loading && !error && info?.previewType === 'pdf' && blobUrl && (
          <iframe
            src={blobUrl}
            title={info.filename}
            className="w-full h-full border-0"
          />
        )}

        {!loading && !error && info?.previewType === 'markdown' && textContent !== null && (
          <div className="prose prose-sm dark:prose-invert max-w-3xl w-full self-start">
            <Markdown remarkPlugins={[remarkGfm]} components={markdownComponents}>{textContent}</Markdown>
          </div>
        )}

        {!loading && !error && info?.previewType === 'text' && textContent !== null && (
          <pre className="text-sm text-gray-800 dark:text-gray-200 whitespace-pre-wrap font-mono bg-gray-50 dark:bg-gray-900 rounded p-4 max-w-4xl w-full self-start">
            {textContent}
          </pre>
        )}
      </div>
     </div>
    </Modal>
  )
}
