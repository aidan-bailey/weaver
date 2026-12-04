import { describe, expect, it } from 'vitest'
import { resolveMemoryLink } from './memoryLinks'

describe('resolveMemoryLink', () => {
  it('resolves a sibling against the current directory', () => {
    expect(resolveMemoryLink('a/x.md', 'b.md')).toBe('a/b.md')
    expect(resolveMemoryLink('a/x.md', './b.md')).toBe('a/b.md')
    expect(resolveMemoryLink('x.md', 'b.md')).toBe('b.md')
  })

  it('climbs with ../ and refuses to leave the memory root', () => {
    expect(resolveMemoryLink('a/x.md', '../c.md')).toBe('c.md')
    expect(resolveMemoryLink('a/x.md', '../../c.md')).toBeNull()
  })

  it('drops a fragment or query and decodes the path', () => {
    expect(resolveMemoryLink('a/x.md', 'b.md#top')).toBe('a/b.md')
    expect(resolveMemoryLink('a/x.md', 'b.md?x=1')).toBe('a/b.md')
    expect(resolveMemoryLink('x.md', 'b%2Dc.md')).toBe('b-c.md')
  })

  it('leaves absolute URLs, anchors and rooted paths alone', () => {
    expect(resolveMemoryLink('x.md', 'https://x/y.md')).toBeNull()
    expect(resolveMemoryLink('x.md', 'mailto:a@b.md')).toBeNull()
    expect(resolveMemoryLink('x.md', '//x/y.md')).toBeNull()
    expect(resolveMemoryLink('x.md', '#h')).toBeNull()
    expect(resolveMemoryLink('x.md', '/y.md')).toBeNull()
  })

  it('leaves non-.md targets, invalid paths and the index alone', () => {
    expect(resolveMemoryLink('x.md', 'notes.txt')).toBeNull()
    expect(resolveMemoryLink('x.md', 'MEMORY.md')).toBeNull()
    expect(resolveMemoryLink('a/x.md', '../MEMORY.md')).toBeNull()
    expect(resolveMemoryLink('x.md', 'a b.md')).toBeNull()
  })
})
