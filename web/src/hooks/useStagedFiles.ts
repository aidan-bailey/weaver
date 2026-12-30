// The files in the agent's box: staged by paste, drop or pick, uploaded to the session's item once their message is sent.
// The rules are in `utils/stagedFiles.ts` and the files in `utils/stagedFilesStore.ts`, outside React.
import { useCallback, useSyncExternalStore } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { getNamespaceSlug } from '@/api/client'
import { deleteAttachment, uploadAttachment } from '@/api/workitems'
import type { BoxAttach } from '@/components/chat/BoxFiles'
import type { MessageHome } from '@/components/chat/SentMessage'
import type { MessageFile } from '@/utils/agentMessage'
import { namespacedKey } from '@/utils/namespacedKey'
import { namePasted, stage } from '@/utils/stagedFiles'
import { getStaged, subscribeStaged, takeStaged, updateStaged, uploadStaged } from '@/utils/stagedFilesStore'
import { usePublicSettings } from './useSystemSettings'

export interface StagedFilesOfBox {
  attach: BoxAttach
  /** Takes the uploaded files for the message `text`, with the namespace its Send was pressed in; none for one without files. */
  take: (text: string) => { files: MessageFile[]; namespace: string | undefined }
}

export function useStagedFiles(sessionKey: string, { projectKey, itemNumber, namespace }: MessageHome): StagedFilesOfBox {
  const qc = useQueryClient()
  const { data: settings } = usePublicSettings()
  const maxSize = typeof settings?.max_upload_size === 'number' ? settings.max_upload_size : undefined
  const subscribe = useCallback((listener: () => void) => subscribeStaged(sessionKey, listener), [sessionKey])
  const { files, refused, out, sent } = useSyncExternalStore(subscribe, () => getStaged(sessionKey))

  const clickedIn = () => namespace ?? getNamespaceSlug() ?? 'default'

  /** The item's attachments changed in namespace `slug`: the item page, which may show beside the chat, reads them again. */
  function changed(slug: string): void {
    const other = slug === (getNamespaceSlug() ?? 'default') ? undefined : slug
    for (const list of ['attachments', 'events']) {
      void qc.invalidateQueries({ queryKey: namespacedKey(['projects', projectKey, 'items', itemNumber, list], other) })
    }
  }

  const onAdd: BoxAttach['onAdd'] = (added, from = {}) => {
    updateStaged(sessionKey, (s) => {
      if (s.out !== null) return s
      const named = from.pasted ? namePasted(added, s.pasted) : { files: added, pasted: s.pasted }
      const next = stage(s.files, named.files, maxSize)
      const folders = (from.folders ?? []).map((name) => ({ reason: 'folder' as const, name }))
      return { ...s, files: next.held, refused: [...next.refused, ...folders], pasted: named.pasted }
    })
  }

  function onRemove(key: string): void {
    const file = getStaged(sessionKey).files.find((f) => f.key === key)
    if (file === undefined || file.state === 'uploading') return
    updateStaged(sessionKey, (s) => ({ ...s, files: s.files.filter((f) => f.key !== key), refused: [] }))
    if (file.state !== 'uploaded') return
    const slug = clickedIn()
    // Whether it could be deleted or is gone already, the message goes without it.
    deleteAttachment(projectKey, itemNumber, file.attachmentId, slug)
      .catch(() => {})
      .finally(() => changed(slug))
  }

  const beforeSend: BoxAttach['beforeSend'] = (left) => {
    const slug = clickedIn()
    const upload = async (file: File, onProgress: (bytes: number) => void) => {
      const { id, filename, content_type, size_bytes } = await uploadAttachment(projectKey, itemNumber, file, undefined, slug, onProgress)
      changed(slug)
      return { id, name: filename, contentType: content_type, size: size_bytes }
    }
    return uploadStaged(sessionKey, slug, upload, left)
  }

  return {
    attach: { files, busy: out !== null, refused, maxSize, onAdd, onRemove, beforeSend, sent },
    take: (text) => takeStaged(sessionKey, text),
  }
}
