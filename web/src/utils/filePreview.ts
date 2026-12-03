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

export function isPreviewable(attachment: Attachment): boolean {
  return getPreviewType(attachment.content_type, attachment.filename) !== null
}
