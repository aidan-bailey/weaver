import { describe, it, expect } from 'vitest'
import type { Attachment } from '@/api/workitems'
import { getPreviewType, hasThumbnail, isPreviewable } from './filePreview'

function attachment(filename: string, content_type: string): Attachment {
  return {
    id: 'a1',
    uploader_id: 'u1',
    filename,
    content_type,
    size_bytes: 1,
    comment: '',
    download_url: '',
    created_at: '2026-01-01T00:00:00Z',
  }
}

describe('getPreviewType', () => {
  it('detects images and PDFs from the content type', () => {
    expect(getPreviewType('image/png', 'shot')).toBe('image')
    expect(getPreviewType('application/pdf', 'doc')).toBe('pdf')
  })

  it('detects markdown from the content type or the extension', () => {
    expect(getPreviewType('text/markdown', 'notes')).toBe('markdown')
    expect(getPreviewType('application/octet-stream', 'README.MD')).toBe('markdown')
  })

  it('detects text from the content type or the extension', () => {
    expect(getPreviewType('text/plain', 'notes')).toBe('text')
    expect(getPreviewType('application/octet-stream', 'config.yaml')).toBe('text')
  })

  it('returns null for an unknown type with no known extension', () => {
    expect(getPreviewType('application/zip', 'bundle.zip')).toBeNull()
    expect(getPreviewType('application/octet-stream', 'noext')).toBeNull()
  })
})

describe('hasThumbnail', () => {
  it('takes an image of at most 2 MiB', () => {
    expect(hasThumbnail('image/png', 2_097_152)).toBe(true)
    expect(hasThumbnail('image/png', 2_097_153)).toBe(false)
  })

  it('takes no SVG and nothing that is not an image', () => {
    expect(hasThumbnail('image/svg+xml', 100)).toBe(false)
    expect(hasThumbnail('application/pdf', 100)).toBe(false)
  })
})

describe('isPreviewable', () => {
  it('reflects whether a preview type exists', () => {
    expect(isPreviewable(attachment('a.png', 'image/png'))).toBe(true)
    expect(isPreviewable(attachment('a.zip', 'application/zip'))).toBe(false)
  })
})
