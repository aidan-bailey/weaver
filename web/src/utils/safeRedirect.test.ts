import { describe, expect, it } from 'vitest'
import { isSafeRedirectPath } from './safeRedirect'

describe('isSafeRedirectPath', () => {
  it.each([
    '/',
    '/d/projects',
    '/d/projects/WEB/items/1',
    '/d/projects?tab=board#top',
    '/invite/abc123',
    '/search?q=%5C',
  ])('accepts same-origin path %j', (path) => {
    expect(isSafeRedirectPath(path)).toBe(true)
  })

  it.each([
    [null],
    [undefined],
    [''],
  ])('rejects empty value %j', (value) => {
    expect(isSafeRedirectPath(value)).toBe(false)
  })

  it.each([
    'd/projects',
    'https://evil.com',
    'javascript:alert(1)',
    '//evil.com',
    '///evil.com',
  ])('rejects non-path or protocol-relative %j', (value) => {
    expect(isSafeRedirectPath(value)).toBe(false)
  })

  it.each([
    '/\\evil.com',
    '/\\/evil.com',
    '/d/projects\\..\\..',
  ])('rejects backslash in %j', (value) => {
    expect(isSafeRedirectPath(value)).toBe(false)
  })

  it.each([
    ['tab', '/\t/evil.com'],
    ['LF', '/\n/evil.com'],
    ['CR', '/\r/evil.com'],
    ['NUL', '/d/projects\u0000'],
    ['unit separator', '/d/\u001fprojects'],
    ['DEL', '/d/\u007fprojects'],
    ['C1 control', '/d/\u0085projects'],
  ])('rejects %s control character', (_name, value) => {
    expect(isSafeRedirectPath(value)).toBe(false)
  })
})
