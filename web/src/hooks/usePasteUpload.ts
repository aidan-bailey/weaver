import { useCallback, useState } from 'react'
import { uploadAttachment, getAttachmentDownloadURL } from '@/api/workitems'
import { useQueryClient } from '@tanstack/react-query'

interface UsePasteUploadOptions {
  projectKey: string
  itemNumber: number
  onTextChange: (updater: (prev: string) => string) => void
}

export function usePasteUpload({ projectKey, itemNumber, onTextChange }: UsePasteUploadOptions) {
  const qc = useQueryClient()
  // The items that uploads are running for, one entry per upload: a page can move on to another item meanwhile.
  const [running, setRunning] = useState<readonly string[]>([])
  const target = `${projectKey}/${itemNumber}`

  const handleFile = useCallback(
    async (file: File) => {
      const filename = file.name || `pasted-${Date.now()}.${file.type.split('/')[1] || 'png'}`
      const placeholder = `![Uploading ${filename}...]()`

      onTextChange((prev) => prev + placeholder)
      setRunning((all) => [...all, target])

      try {
        const attachment = await uploadAttachment(projectKey, itemNumber, file)
        const downloadURL = getAttachmentDownloadURL(projectKey, itemNumber, attachment.id)
        const isImage = file.type.startsWith('image/')
        const markdownLink = isImage
          ? `![${filename}](${downloadURL})`
          : `[${filename}](${downloadURL})`

        onTextChange((prev) => prev.replace(placeholder, markdownLink))
        qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'attachments'] })
      } catch {
        onTextChange((prev) => prev.replace(placeholder, `[Upload failed: ${filename}]`))
      } finally {
        setRunning((all) => all.filter((_, i) => i !== all.indexOf(target)))
      }
    },
    [projectKey, itemNumber, target, onTextChange, qc],
  )

  const handlePaste = useCallback(
    async (e: React.ClipboardEvent<HTMLTextAreaElement>) => {
      const items = e.clipboardData?.items
      if (!items) return

      for (const item of items) {
        if (item.kind === 'file') {
          e.preventDefault()
          const file = item.getAsFile()
          if (!file) continue
          await handleFile(file)
          break
        }
      }
    },
    [handleFile],
  )

  const handleDrop = useCallback(
    async (e: React.DragEvent<HTMLTextAreaElement>) => {
      e.preventDefault()
      e.stopPropagation()
      const files = e.dataTransfer?.files
      if (!files?.length) return

      for (const file of files) {
        await handleFile(file)
      }
    },
    [handleFile],
  )

  const handleDragOver = useCallback(
    (e: React.DragEvent<HTMLTextAreaElement>) => {
      e.preventDefault()
      e.dataTransfer.dropEffect = 'copy'
    },
    [],
  )

  /** `uploading`: the text still holds a placeholder where the file's link goes, so it isn't ready to be saved. */
  return { handlePaste, handleDrop, handleDragOver, uploading: running.includes(target) }
}
