import { describe, it, expect } from 'vitest'
import remarkGfm from 'remark-gfm'
import remarkParse from 'remark-parse'
import { unified } from 'unified'
import { issueHit, issueMentionLink, issueResultPath, resultIssueRepos } from './issueSearch'
import type { SearchResult } from '@/api/search'

const WEAVER = '11111111-1111-4111-8111-111111111111'
const OTHER = '22222222-2222-4222-8222-222222222222'

function result(over: Partial<SearchResult> = {}): SearchResult {
  return {
    entity_type: 'github_issue',
    entity_id: '33333333-3333-4333-8333-333333333333',
    project_id: '44444444-4444-4444-8444-444444444444',
    score: 0,
    snippet: 'Login returns 500',
    status: 'open',
    project_key: 'AAA',
    namespace_slug: 'acme',
    repository_id: WEAVER,
    repository_name: 'weaver',
    repository_full_name: 'acme/weaver',
    issue_number: 214,
    ...over,
  }
}

const repo = (id: string, name: string, fullName: string | null = null) => ({ id, name, full_name: fullName })

interface MarkdownNode {
  type: string
  url?: string
  children?: MarkdownNode[]
}

/** The tree the app's Markdown parser (react-markdown with GFM) makes of `text`. */
const parse = (text: string): MarkdownNode => unified().use(remarkParse).use(remarkGfm).parse(text)

const linkUrls = (node: MarkdownNode): string[] => [
  ...(node.type === 'link' ? [node.url ?? ''] : []),
  ...(node.children ?? []).flatMap(linkUrls),
]

describe('issueHit', () => {
  it('reads a full result', () => {
    expect(issueHit(result())).toEqual({
      repository: repo(WEAVER, 'weaver', 'acme/weaver'),
      number: 214,
      title: 'Login returns 500',
      state: 'open',
    })
  })

  it('takes a repository that was never synced to have no full name', () => {
    expect(issueHit(result({ repository_full_name: undefined }))?.repository.full_name).toBeNull()
  })

  it.each(['repository_id', 'repository_name', 'issue_number', 'status'] as const)('is null without %s', (field) => {
    expect(issueHit(result({ [field]: undefined }))).toBeNull()
  })

  it('is null for another type', () => {
    expect(issueHit(result({ entity_type: 'work_item' }))).toBeNull()
  })
})

describe('resultIssueRepos', () => {
  it('lists the repositories of the issues among the results', () => {
    expect(resultIssueRepos([result({ entity_type: 'work_item' }), result()])).toEqual([repo(WEAVER, 'weaver', 'acme/weaver')])
  })
})

describe('issueResultPath', () => {
  it("is the issue's page in the result's project and namespace", () => {
    expect(issueResultPath(result())).toBe(`/acme/projects/AAA/issues/${WEAVER}/214`)
  })

  it('writes the default namespace as d', () => {
    expect(issueResultPath(result({ namespace_slug: 'default' }))).toBe(`/d/projects/AAA/issues/${WEAVER}/214`)
    expect(issueResultPath(result({ namespace_slug: undefined }))).toBe(`/d/projects/AAA/issues/${WEAVER}/214`)
  })

  it('is null without a project key or an issue', () => {
    expect(issueResultPath(result({ project_key: undefined }))).toBeNull()
    expect(issueResultPath(result({ entity_type: 'work_item' }))).toBeNull()
  })
})

describe('issueMentionLink', () => {
  const current = { base: '/d/projects/BBB', repos: [repo(WEAVER, 'weaver')] }

  it('stays in the current project when that uses the repository', () => {
    expect(issueMentionLink(result(), current, [])).toBe(`[weaver#214](/d/projects/BBB/issues/${WEAVER}/214)`)
  })

  it("goes to the result's project and namespace when the current one does not, or there is none", () => {
    const expected = `[weaver#214](/acme/projects/AAA/issues/${WEAVER}/214)`
    expect(issueMentionLink(result(), { base: '/d/projects/BBB', repos: [] }, [])).toBe(expected)
    expect(issueMentionLink(result(), null, [])).toBe(expected)
  })

  it('writes the default namespace as d', () => {
    expect(issueMentionLink(result({ namespace_slug: 'default' }), null, [])).toBe(`[weaver#214](/d/projects/AAA/issues/${WEAVER}/214)`)
  })

  it("tells two repositories of one name apart by GitHub's full name, from either list", () => {
    const twin = repo(OTHER, 'api', 'other/api')
    const hit = result({ repository_name: 'api', repository_full_name: 'acme/api' })
    const path = `/acme/projects/AAA/issues/${WEAVER}/214`
    expect(issueMentionLink(hit, null, [twin])).toBe(`[acme/api#214](${path})`)
    expect(issueMentionLink(hit, { base: '/d/projects/BBB', repos: [twin] }, [])).toBe(`[acme/api#214](${path})`)
  })

  it('escapes what would end or restyle the link text', () => {
    const link = issueMentionLink(result({ repository_name: 'a]b' }), null, [])
    expect(link).toBe(`[a\\]b#214](/acme/projects/AAA/issues/${WEAVER}/214)`)
    expect(issueMentionLink(result({ repository_name: '\\[]`*<~' }), null, [])).toContain('[\\\\\\[\\]\\`\\*\\<\\~#214](')
  })

  // The API only trims a repository's name, so one can hold line breaks, and a link's text can't span a blank line or a heading.
  it.each([
    ['a blank line', 'x\n\nhttps://evil.example/?'],
    ['a heading', 'x\n# www.evil.example'],
    ['CRLF blank line', 'x\r\n\r\nhttps://evil.example/?'],
    ['U+2028', 'x\u2028\u2028https://evil.example/?'],
  ])('stays one link to the issue when the name holds %s', (_, name) => {
    const link = issueMentionLink(result({ repository_name: name }), null, [])
    expect(link).not.toMatch(/[\r\n\u2028]/)
    const tree = parse(link)
    expect(tree.children?.map((node) => node.type)).toEqual(['paragraph'])
    expect(linkUrls(tree)).toEqual([`/acme/projects/AAA/issues/${WEAVER}/214`])
  })

  it('stays one link in a table cell when the name holds a pipe', () => {
    const link = issueMentionLink(result({ repository_name: 'a|b' }), null, [])
    expect(link).toBe(`[a\\|b#214](/acme/projects/AAA/issues/${WEAVER}/214)`)
    expect(linkUrls(parse(`| one |\n| --- |\n| ${link} |`))).toEqual([`/acme/projects/AAA/issues/${WEAVER}/214`])
  })

  it("never holds the issue's title", () => {
    expect(issueMentionLink(result({ snippet: 'SECRET TITLE' }), current, [])).not.toContain('SECRET')
  })
})
