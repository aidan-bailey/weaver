// The files in a message box that are not sent yet: which are taken, and how they upload when the message goes. Pure
// rules; `stagedFilesStore.ts` keeps them.
import type { MessageFile } from './agentMessage'

export interface StagedFile {
  key: string
  name: string
  size: number
  contentType: string
  /** null for one that Edit put back: it is on the item already. */
  file: File | null
  state: 'ready' | 'uploading' | 'uploaded' | 'failed'
  /** Bytes sent of the upload under way. */
  sent: number
  /** '' until uploaded. */
  attachmentId: string
  /** Why the last upload failed. */
  error?: unknown
}

/** The most files the API takes with one message. */
export const MAX_FILES = 10

export interface Refusal {
  reason: 'too_large' | 'empty' | 'too_many' | 'folder'
  name: string
}

let made = 0

/** Adds files to those held, but for the ones the box can't take. `max` is the upload limit in bytes, undefined while not known. */
export function stage(held: StagedFile[], added: File[], max: number | undefined): { held: StagedFile[]; refused: Refusal[] } {
  const next = [...held]
  const refused: Refusal[] = []
  for (const file of added) {
    const { name, size, type } = file
    if (max !== undefined && size > max) refused.push({ reason: 'too_large', name })
    else if (size === 0) refused.push({ reason: 'empty', name })
    else if (next.length >= MAX_FILES) refused.push({ reason: 'too_many', name })
    else next.push({ key: `staged-${++made}`, name, size, contentType: type, file, state: 'ready', sent: 0, attachmentId: '' })
  }
  return { held: next, refused }
}

/** The file as a message names it, once uploaded. */
export function messageFile({ attachmentId, name, contentType, size }: StagedFile): MessageFile {
  return { id: attachmentId, name, contentType, size }
}

/**
 * Uploads what is not uploaded yet, one at a time, and resolves with every file, or null at the first failure. `held` is
 * asked again before each, so a file removed meanwhile is not uploaded.
 */
export async function uploadAll(
  held: () => StagedFile[],
  update: (key: string, change: Partial<StagedFile>) => void,
  upload: (file: File, onProgress: (bytes: number) => void) => Promise<MessageFile>,
): Promise<MessageFile[] | null> {
  for (;;) {
    const next = held().find((f) => f.state !== 'uploaded')
    if (!next?.file) return held().map(messageFile)
    const { key, file } = next
    update(key, { state: 'uploading', sent: 0, error: undefined })
    try {
      const { id, name, contentType, size } = await upload(file, (sent) => update(key, { sent }))
      // As the item has it: the API may shorten a name and settle a type.
      update(key, { state: 'uploaded', attachmentId: id, name, contentType, size })
    } catch (error: unknown) {
      update(key, { state: 'failed', error })
      return null
    }
  }
}

/** The chips Edit puts back for a message's files, which are on the item already. */
export function filesOfSend(files: MessageFile[]): StagedFile[] {
  return files.map(({ id, name, contentType, size }) => ({
    key: `staged-${++made}`,
    name,
    size,
    contentType,
    file: null,
    state: 'uploaded',
    sent: size,
    attachmentId: id,
  }))
}

/** The name browsers give every picture that is on the clipboard itself, and not a file copied there. */
const CLIPBOARD_PICTURE = 'image.png'

/**
 * Whether a paste is its files, or else its text: never both. Copied cells come with a picture of themselves, and the
 * text is what was meant; beside a file that was copied, the text is its name or path.
 */
export function pastesFiles(text: string, { files, folders }: { files: File[]; folders: string[] }): boolean {
  if (files.length + folders.length === 0) return false
  return text === '' || folders.length > 0 || files.some((file) => file.name !== CLIPBOARD_PICTURE)
}

/**
 * Gives each pasted picture its own name, as browsers give them all the same one. `pasted` is how many were named
 * before.
 */
export function namePasted(files: File[], pasted: number): { files: File[]; pasted: number } {
  let count = pasted
  const named = files.map((file) =>
    file.name === CLIPBOARD_PICTURE ? new File([file], `pasted-${++count}.png`, { type: file.type, lastModified: file.lastModified }) : file,
  )
  return { files: named, pasted: count }
}

/**
 * The files a paste or a drop carries, and the names of its folders, which the browser lists among the files though
 * nothing can be read of them. To be called while the event is handled: the browser empties `data` after it.
 */
export function filesIn(data: DataTransfer): { files: File[]; folders: string[] } {
  const files: File[] = []
  const folders: string[] = []
  for (const item of Array.from(data.items)) {
    if (item.kind !== 'file') continue
    const entry = item.webkitGetAsEntry?.()
    const file = item.getAsFile()
    if (entry?.isDirectory) folders.push(entry.name)
    else if (file) files.push(file)
  }
  return files.length + folders.length > 0 ? { files, folders } : { files: Array.from(data.files), folders }
}
