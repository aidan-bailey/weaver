import { describe, it, expect } from 'vitest'
import { decideWrite } from './memoryWriteCheck'
import type { MemoryVersionWithContent } from './memoryTypes'

const fresh = (id: string): MemoryVersionWithContent => ({
  id,
  path: 'a.md',
  version: 2,
  deleted: false,
  content_hash: 'h',
  author: 'claude',
  user: null,
  loom_workspace: null,
  loom_session: null,
  agent: null,
  created_at: '2026-01-01T00:00:00Z',
  content: 'body',
})

describe('decideWrite', () => {
  it('update: ok when the head is the expected version', () => {
    expect(decideWrite('update', 'v1', fresh('v1'))).toEqual({ kind: 'ok' })
  })

  it('update: changed when the head moved', () => {
    const current = fresh('v2')
    expect(decideWrite('update', 'v1', current)).toEqual({ kind: 'changed', current })
  })

  it('update: gone when the file no longer exists', () => {
    expect(decideWrite('update', 'v1', null)).toEqual({ kind: 'gone' })
  })

  it('create: ok when the path is free', () => {
    expect(decideWrite('create', null, null)).toEqual({ kind: 'ok' })
  })

  it('create: exists when the path is taken', () => {
    const current = fresh('v9')
    expect(decideWrite('create', null, current)).toEqual({ kind: 'exists', current })
  })
})
