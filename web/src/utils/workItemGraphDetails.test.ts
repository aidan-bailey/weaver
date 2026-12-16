import { describe, expect, it } from 'vitest'
import type { Comment, CommentAnchor } from '@/api/workitems'
import { latestComment } from './workItemGraphDetails'

describe('latestComment', () => {
  it('skips replies and inline comments', () => {
    const at = (id: string, created_at: string, extra: Partial<Comment> = {}) =>
      ({ id, created_at, body: id, author_id: 'u', visibility: 'internal', edit_count: 0, updated_at: created_at, ...extra }) as Comment
    const plain = at('plain', '2026-12-10T00:00:00Z')
    expect(
      latestComment([
        plain,
        at('reply', '2026-12-11T00:00:00Z', { parent_comment_id: 'x' }),
        at('inline', '2026-12-11T01:00:00Z', { anchor: {} as CommentAnchor }),
      ]),
    ).toBe(plain)
    expect(latestComment([at('a', '2026-12-10T00:00:00Z'), at('b', '2026-12-10T00:00:00Z')])?.id).toBe('b')
    expect(latestComment([])).toBeNull()
  })

  it('treats a time that does not parse as the oldest', () => {
    const at = (id: string, created_at: string) =>
      ({ id, created_at, body: id, author_id: 'u', visibility: 'internal', edit_count: 0, updated_at: created_at }) as Comment
    expect(latestComment([at('bad', 'nonsense'), at('good', '2026-12-10T00:00:00Z')])?.id).toBe('good')
    expect(latestComment([at('good', '2026-12-10T00:00:00Z'), at('bad', 'nonsense')])?.id).toBe('good')
    expect(latestComment([at('bad', 'nonsense')])?.id).toBe('bad')
  })
})
