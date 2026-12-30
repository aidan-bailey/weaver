import type { Attachment } from '@/api/workitems'

export type PreviewType = 'image' | 'pdf' | 'markdown' | 'text'

const MARKDOWN_EXTENSIONS = ['.md', '.markdown', '.mdx']
const TEXT_EXTENSIONS = ['.txt', '.log', '.csv', '.json', '.yaml', '.yml', '.xml', '.toml', '.ini', '.cfg', '.conf', '.sh', '.bash', '.zsh']

function getFileExtension(filename: string): string {
  const idx = filename.lastIndexOf('.')
  return idx >= 0 ? filename.slice(idx).toLowerCase() : ''
}

export function getPreviewType(contentType: string, filename: string): PreviewType | null {
  const ext = getFileExtension(filename)
  if (contentType.startsWith('image/')) return 'image'
  if (contentType === 'application/pdf') return 'pdf'
  if (contentType.includes('markdown') || MARKDOWN_EXTENSIONS.includes(ext)) return 'markdown'
  if (contentType.startsWith('text/') || TEXT_EXTENSIONS.includes(ext)) return 'text'
  return null
}

// There are no server thumbnails, so a thumbnail loads the whole file.
export const THUMBNAIL_MAX_BYTES = 2 * 1024 * 1024

/** Whether a file is drawn as a thumbnail: an image that is not an SVG, and not a large one. */
export function hasThumbnail(contentType: string, size: number): boolean {
  return contentType.startsWith('image/') && !contentType.startsWith('image/svg') && size <= THUMBNAIL_MAX_BYTES
}

// The most files the API takes with one message.
const MESSAGE_THUMBNAILS = 10

/**
 * Which files of a message are drawn as thumbnails, for each of its parts: the first ones, at most `max` over all the
 * parts. A text can name any number of files, and each thumbnail is a download.
 */
export function markThumbnails(parts: { contentType: string; size: number }[][], max = MESSAGE_THUMBNAILS): boolean[][] {
  let left = max
  return parts.map((files) => files.map((file) => hasThumbnail(file.contentType, file.size) && left-- > 0))
}

/**
 * Whether a file whose type is only claimed may be previewed as `kind`, by the type the server gave with it. The API
 * names images, PDFs and plain text, and calls the rest application/octet-stream, other kinds of text included. Text
 * and markdown are drawn as text whatever the file holds, so for them that answer is enough.
 */
export function servedAs(kind: PreviewType, servedType: string): boolean {
  const type = servedType.split(';')[0].trim().toLowerCase()
  if (kind === 'image') return type.startsWith('image/')
  if (kind === 'pdf') return type === 'application/pdf'
  return type.startsWith('text/') || type === 'application/octet-stream'
}

export function isPreviewable(attachment: Attachment): boolean {
  return getPreviewType(attachment.content_type, attachment.filename) !== null
}
