import { describe, it, expect } from 'vitest'
import type { Attachment } from '@/api/workitems'
import { getPreviewType, hasThumbnail, isPreviewable, markThumbnails, servedAs } from './filePreview'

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

describe('markThumbnails', () => {
  const image = { contentType: 'image/png', size: 7 }
  const other = { contentType: 'application/zip', size: 7 }

  it('counts the thumbnails over all the lists, and only those', () => {
    expect(markThumbnails([[image, other, image], [], [image, image]], 3)).toEqual([[true, false, true], [], [true, false]])
  })

  it('takes 10 of a message', () => {
    expect(markThumbnails([Array(800).fill(image)])[0].filter(Boolean)).toHaveLength(10)
  })
})

describe('servedAs', () => {
  it('holds an image and a PDF to the type the server gave', () => {
    expect(servedAs('image', 'image/png')).toBe(true)
    expect(servedAs('pdf', 'application/pdf')).toBe(true)
    expect(servedAs('pdf', 'Application/PDF; x=1')).toBe(true)
    for (const type of ['application/octet-stream', 'text/plain', 'application/pdfx', '']) {
      expect(servedAs('image', type), type).toBe(false)
      expect(servedAs('pdf', type), type).toBe(false)
    }
    expect(servedAs('pdf', 'image/png')).toBe(false)
    expect(servedAs('image', 'application/pdf')).toBe(false)
  })

  it('takes text and markdown from a text type, or where the server names none', () => {
    for (const kind of ['text', 'markdown'] as const) {
      expect(servedAs(kind, 'text/plain; charset=utf-8')).toBe(true)
      expect(servedAs(kind, 'application/octet-stream')).toBe(true)
      expect(servedAs(kind, 'image/png')).toBe(false)
      expect(servedAs(kind, 'application/pdf')).toBe(false)
    }
  })
})

describe('isPreviewable', () => {
  it('reflects whether a preview type exists', () => {
    expect(isPreviewable(attachment('a.png', 'image/png'))).toBe(true)
    expect(isPreviewable(attachment('a.zip', 'application/zip'))).toBe(false)
  })
})
