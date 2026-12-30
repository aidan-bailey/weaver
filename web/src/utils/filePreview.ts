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
const THUMBNAIL_MAX_BYTES = 2 * 1024 * 1024

/** Whether a file is drawn as a thumbnail: an image that is not an SVG, and not a large one. */
export function hasThumbnail(contentType: string, size: number): boolean {
  return contentType.startsWith('image/') && !contentType.startsWith('image/svg') && size <= THUMBNAIL_MAX_BYTES
}

export function isPreviewable(attachment: Attachment): boolean {
  return getPreviewType(attachment.content_type, attachment.filename) !== null
}
