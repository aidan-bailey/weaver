import { describe, it, expect } from 'vitest'
import {
  repoViewerPath, parseViewerSplat, parseLineHash, breadcrumbs, entryName, parentPath,
  ancestorPaths, sortEntries, findReadme, isMarkdownPath, resolveRepoLink, wrongModeTarget,
  type RepoTreeEntry,
} from './repoCode'

describe('repoViewerPath', () => {
  it('repoViewerPath encodes refs and path segments', () => {
    expect(repoViewerPath('/b', 'blob', 'src/a b%.go', 'feature/x', 7)).toBe('/b/blob/src/a%20b%25.go?ref=feature%2Fx#L7')
    expect(repoViewerPath('/b', 'blob', 'dir/a#b.go')).toBe('/b/blob/dir/a%23b.go')
  })

  it('has no /tree segment for the root folder', () => {
    expect(repoViewerPath('/p/ADEVT/repositories/R', 'tree', '')).toBe('/p/ADEVT/repositories/R')
  })

  it('links a folder with a tree segment', () => {
    expect(repoViewerPath('/b', 'tree', 'src/x')).toBe('/b/tree/src/x')
  })

  it('omits ?ref for a null, undefined or empty ref', () => {
    expect(repoViewerPath('/b', 'tree', 'x', null)).toBe('/b/tree/x')
    expect(repoViewerPath('/b', 'tree', 'x', undefined)).toBe('/b/tree/x')
    expect(repoViewerPath('/b', 'tree', 'x', '')).toBe('/b/tree/x')
    expect(repoViewerPath('/b', 'tree', 'x', 'main')).toBe('/b/tree/x?ref=main')
  })

  it('omits the line fragment for a null or zero line', () => {
    expect(repoViewerPath('/b', 'blob', 'a.go', null, null)).toBe('/b/blob/a.go')
    expect(repoViewerPath('/b', 'blob', 'a.go', null, 0)).toBe('/b/blob/a.go')
  })
})

describe('parseViewerSplat', () => {
  it('parses the root, a folder and a file', () => {
    expect(parseViewerSplat('')).toEqual({ mode: 'tree', path: '' })
    expect(parseViewerSplat('tree/src/x')).toEqual({ mode: 'tree', path: 'src/x' })
    expect(parseViewerSplat('blob/a.go')).toEqual({ mode: 'blob', path: 'a.go' })
  })

  it('rejects a blob without a path and unknown modes', () => {
    expect(parseViewerSplat('blob')).toBeNull()
    expect(parseViewerSplat('blob/')).toBeNull()
    expect(parseViewerSplat('nonsense/x')).toBeNull()
  })

  it('strips one trailing slash', () => {
    expect(parseViewerSplat('tree/src/')).toEqual({ mode: 'tree', path: 'src' })
    expect(parseViewerSplat('tree')).toEqual({ mode: 'tree', path: '' })
  })
})

describe('parseLineHash', () => {
  it('reads a line number', () => {
    expect(parseLineHash('#L42')).toBe(42)
  })

  it('returns null for anything else', () => {
    for (const h of ['', '#L0', '#Lx', '#foo']) expect(parseLineHash(h)).toBeNull()
  })
})

describe('path helpers', () => {
  it('builds breadcrumbs', () => {
    expect(breadcrumbs('a/b/c')).toEqual([
      { name: 'a', path: 'a' }, { name: 'b', path: 'a/b' }, { name: 'c', path: 'a/b/c' },
    ])
    expect(breadcrumbs('')).toEqual([])
  })

  it('names, parents and ancestors', () => {
    expect(entryName('a/b/c.go')).toBe('c.go')
    expect(entryName('c.go')).toBe('c.go')
    expect(parentPath('a/b/c.go')).toBe('a/b')
    expect(parentPath('c.go')).toBe('')
    expect(ancestorPaths('a/b/c.go')).toEqual(['', 'a', 'a/b'])
    expect(ancestorPaths('c.go')).toEqual([''])
  })
})

const file = (path: string): RepoTreeEntry => ({ path, type: 'file' })
const dir = (path: string): RepoTreeEntry => ({ path, type: 'dir' })

describe('sortEntries', () => {
  it('puts directories first, then orders each group by name ignoring case', () => {
    const sorted = sortEntries([file('b.go'), dir('A'), file('a.go'), dir('z')])
    expect(sorted.map((e) => e.path)).toEqual(['A', 'z', 'a.go', 'b.go'])
  })

  it('does not mutate its input', () => {
    const input = [file('b'), file('a')]
    sortEntries(input)
    expect(input.map((e) => e.path)).toEqual(['b', 'a'])
  })
})

describe('findReadme', () => {
  it('prefers .md, then .markdown, then the bare name', () => {
    expect(findReadme([file('README'), file('readme.md')])?.path).toBe('readme.md')
    expect(findReadme([file('README'), file('README.markdown')])?.path).toBe('README.markdown')
    expect(findReadme([file('README.markdown'), file('README.md')])?.path).toBe('README.md')
    expect(findReadme([file('README')])?.path).toBe('README')
  })

  it('ignores directories and unrelated names', () => {
    expect(findReadme([dir('README'), file('README.txt'), file('notes.md')])).toBeUndefined()
  })

  it('accepts a symlink', () => {
    expect(findReadme([{ path: 'README.md', type: 'symlink' }])?.path).toBe('README.md')
  })
})

describe('isMarkdownPath', () => {
  it('matches .md and .markdown in any case', () => {
    expect(isMarkdownPath('a/B.MD')).toBe(true)
    expect(isMarkdownPath('x.markdown')).toBe(true)
    expect(isMarkdownPath('x.mdx')).toBe(false)
    expect(isMarkdownPath('md')).toBe(false)
  })
})

describe('resolveRepoLink', () => {
  it('resolveRepoLink handles absolute, anchor, rooted and climbing links', () => {
    expect(resolveRepoLink('https://x', 'a')).toEqual({ kind: 'external', href: 'https://x' })
    expect(resolveRepoLink('mailto:a@b', 'a')).toEqual({ kind: 'external', href: 'mailto:a@b' })
    expect(resolveRepoLink('//host/x', 'a')).toEqual({ kind: 'external', href: '//host/x' })
    expect(resolveRepoLink('#section', 'a')).toEqual({ kind: 'anchor', href: '#section' })
    expect(resolveRepoLink('/top.md', 'deep/er')).toEqual({ kind: 'repo', path: 'top.md', line: null })
    expect(resolveRepoLink('../../../x', 'a')).toEqual({ kind: 'repo', path: 'x', line: null })
  })

  it('resolves relative links against the directory', () => {
    expect(resolveRepoLink('docs/a.md', 'src')).toEqual({ kind: 'repo', path: 'src/docs/a.md', line: null })
    expect(resolveRepoLink('./a.md#L3', '')).toEqual({ kind: 'repo', path: 'a.md', line: 3 })
    expect(resolveRepoLink('../b.md', 'a/c')).toEqual({ kind: 'repo', path: 'a/b.md', line: null })
  })

  it('drops the query, decodes the path and drops a trailing slash', () => {
    expect(resolveRepoLink('a%20b.md?x=1', '')).toEqual({ kind: 'repo', path: 'a b.md', line: null })
    expect(resolveRepoLink('docs/', 'src')).toEqual({ kind: 'repo', path: 'src/docs', line: null })
  })

  it('keeps a malformed escape as written', () => {
    expect(resolveRepoLink('100%.md', '')).toEqual({ kind: 'repo', path: '100%.md', line: null })
  })
})

describe('wrongModeTarget', () => {
  const file: RepoTreeEntry = { path: 'src/a.go', type: 'file', size: 12 }
  const dirListing: RepoTreeEntry[] = [
    { path: 'src/a.go', type: 'file', size: 12 },
    { path: 'src/b.go', type: 'file', size: 30 },
  ]

  it('sends a file opened in tree mode to blob mode', () => {
    expect(wrongModeTarget('tree', 'src/a.go', [file], undefined)).toBe('blob')
  })

  it('sends a folder opened in blob mode to tree mode', () => {
    expect(wrongModeTarget('blob', 'src', dirListing, 'path_not_found')).toBe('tree')
  })

  it('leaves a folder listing in tree mode alone', () => {
    expect(wrongModeTarget('tree', 'src', dirListing, undefined)).toBeNull()
  })

  it('leaves a blob-mode failure that is not path_not_found alone', () => {
    expect(wrongModeTarget('blob', 'src', dirListing, 'file_too_large')).toBeNull()
  })
})
