import { describe, expect, it } from 'vitest'
import { readAgentMessage, type MessagePart } from './agentMessage'

// Texts the Go composer wrote (api/internal/service/agent_message_test.go) and the parts they must be read as.
// Read with import.meta.glob, never an import statement: the web image build type-checks this file without api/.
const files = import.meta.glob<{ text: string; cut: boolean; parts: MessagePart[] }>(
  '../../../api/internal/service/testdata/agent_message/*.json',
  { eager: true, import: 'default' },
)
const fixtures = Object.entries(files).map(([path, fixture]) => ({ name: path.replace(/^.*\/|\.json$/g, ''), ...fixture }))
const textOf = (name: string) => fixtures.find((f) => f.name === name)?.text ?? ''

const FILES_OPENING =
  '[Weaver attachments: files on ADEVT-12 sent with this message. Fetch one with the weaver MCP tool download_attachment (item, attachment_id, file_path).]'
const TAGS_OPENING = '[Weaver tagged context: entities the user tagged in this message]'
const ID = '01a2b3c4-0000-7000-8000-000000000001'
const fileBlock = (name: string) => `${FILES_OPENING}\n- ${name} (image/png, 7 bytes) attachment_id ${ID}\n[End attachments]`
const file = (name: string) => ({ id: ID, name, contentType: 'image/png', size: 7 })
const tagLine = (tag: object) => `Tags: ${JSON.stringify([tag])}`
const project = { kind: 'project', label: 'WEB', path: '/d/projects/WEB', ref: { kind: 'project', project_key: 'WEB' } }
const tagBlock = `${TAGS_OPENING}\n${tagLine(project)}\n### Project WEB\n[End tagged context]`
const words = (said: string, cut = false): MessagePart => ({ said, files: [], tags: [], details: '', cut })

describe('readAgentMessage', () => {
  it('finds the fixtures', () => {
    expect(fixtures.length).toBeGreaterThanOrEqual(13)
  })

  it.each(fixtures)('reads $name as the Go test says', ({ text, cut, parts }) => {
    expect(readAgentMessage(text, cut)).toEqual(parts)
  })

  it('shows no piece of a block as words, wherever loom cuts the text', () => {
    const text = textOf('files_and_tags')
    const [whole] = readAgentMessage(text)
    for (let n = 1; n <= text.length; n++) {
      const parts = readAgentMessage(text.slice(0, n), true)
      expect(parts, `cut at ${n}`).toHaveLength(1)
      const [part] = parts
      expect(part.said, `cut at ${n}`).toBe(whole.said.slice(0, n).trim())
      expect(part.files, `cut at ${n}`).toEqual(whole.files.slice(0, part.files.length))
      expect([0, whole.tags.length], `cut at ${n}`).toContain(part.tags.length)
      expect(whole.details.startsWith(part.details), `cut at ${n}`).toBe(true)
      expect(part.cut).toBe(true)
    }
  })

  it('reads an empty text as one empty part', () => {
    expect(readAgentMessage('')).toEqual([words('')])
  })

  it('starts a part at a file block that follows another block, as merged messages without words leave it', () => {
    expect(readAgentMessage(`One\n\n${tagBlock}\n${fileBlock('a.png')}\n${fileBlock('b.png')}`)).toEqual([
      { said: 'One', files: [], tags: [project], details: '### Project WEB', cut: false },
      { said: '', files: [file('a.png')], tags: [], details: '', cut: false },
      { said: '', files: [file('b.png')], tags: [], details: '', cut: false },
    ])
  })

  it('keeps as words whatever is not a whole block', () => {
    for (const text of [
      `${FILES_OPENING}\n[End attachments]`,
      `${fileBlock('a.png').replace('[End', 'and a word\n[End')}`,
      `${FILES_OPENING}\n- a.png (image/png, 7 bytes) attachment_id ${ID}`,
      `${TAGS_OPENING}\nTags: []\nwords\n[End tagged context]`,
      `${TAGS_OPENING}\nTags: [{"kind":"project"}]\nwords\n[End tagged context]`,
      `${TAGS_OPENING}\nTags: [null]\nwords\n[End tagged context]`,
      `${TAGS_OPENING}\nTags: {"kind":"project","label":"WEB"}\nwords\n[End tagged context]`,
      `${TAGS_OPENING}\n${tagLine(project)}\nwords`,
      `${TAGS_OPENING}\n### Project WEB\n[End tagged context]`,
      `> ${FILES_OPENING}`,
    ]) {
      expect(readAgentMessage(text)).toEqual([words(text)])
    }
  })

  it('reads the real blocks behind a typed one that never ends', () => {
    const typed = `${TAGS_OPENING}\n${tagLine(project)}\nis what it sees`
    expect(readAgentMessage(`${typed}\n\n${fileBlock('a.png')}\n\n${tagBlock}`)).toEqual([
      { said: typed, files: [file('a.png')], tags: [project], details: '### Project WEB', cut: false },
    ])
  })

  it('keeps the prose of a cut text under an opening line', () => {
    for (const text of [`${FILES_OPENING}\nwhat is thi`, `${TAGS_OPENING}\nwhat is thi`, `See\n[Weaver attachments: files on the de`]) {
      expect(readAgentMessage(text, true)).toEqual([words(text, true)])
    }
  })

  it('marks only the last part of a cut text', () => {
    expect(readAgentMessage(`One\n\n${fileBlock('a.png')}\nTw`, true).map((p) => [p.said, p.cut])).toEqual([
      ['One', false],
      ['Tw', true],
    ])
  })

  it('gives a tag no path that leads out of the app', () => {
    for (const path of ['//evil.example', 'https://evil.example', '/\\evil.example', '/\t/evil.example', 'd/projects/WEB', '', 7]) {
      const [part] = readAgentMessage(`Hi\n\n${TAGS_OPENING}\n${tagLine({ ...project, path })}\n[End tagged context]`)
      expect(part.tags).toHaveLength(1)
      expect(part.tags[0].label).toBe('WEB')
      expect(part.tags[0]).not.toHaveProperty('path')
    }
  })

  // The shapes of itemPath, projectPath and their siblings in api/internal/service/assistant_tags.go.
  const REPO = '/my-team2/projects/A1/repositories/01a2b3c4-0000-7000-8000-000000000001'
  const PATHS = {
    work_item: '/d/projects/ADEVT/items/12',
    project: '/d/projects/WEB',
    namespace: '/my-team2/projects',
    milestone: '/d/projects/WEB/milestones/01a2b3c4-0000-7000-8000-000000000001',
    repository: REPO,
    memories: `${REPO}/memories`,
  }
  const pathOf = (kind: string, path: string) =>
    readAgentMessage(`${TAGS_OPENING}\n${tagLine({ kind, label: 'x', path })}\n[End tagged context]`)[0].tags[0].path

  it("keeps the path Weaver writes for a tag's kind", () => {
    for (const [kind, path] of Object.entries(PATHS)) expect(pathOf(kind, path), kind).toBe(path)
  })

  it('gives a tag no path of another shape', () => {
    for (const [kind, path] of Object.entries(PATHS)) {
      for (const other of Object.values(PATHS)) if (other !== path) expect(pathOf(kind, other), `${kind} ${other}`).toBeUndefined()
      for (const end of ['/', '?tab=agent', '#x', '/settings', '/../../../auth/github/callback', '\n', ' ']) {
        expect(pathOf(kind, path + end), `${kind} ${path + end}`).toBeUndefined()
      }
    }
    for (const path of ['/auth/github/callback?code=x', '/auth/github/callback', '/user/inbox', '/D/projects/WEB', '/d/projects/web', '/d/projects/%2e%2e']) {
      expect(pathOf('project', path), path).toBeUndefined()
    }
    expect(pathOf('work_item', '/d/projects/WEB/items/0')).toBeUndefined()
    expect(pathOf('work_item', '/d/projects/WEB/items/new')).toBeUndefined()
  })

  it('keeps as words a tag list with a kind Weaver does not have', () => {
    for (const kind of ['sprint', 'toString', '']) {
      const text = `${TAGS_OPENING}\nTags: ${JSON.stringify([project, { ...project, kind }])}\n[End tagged context]`
      expect(readAgentMessage(text)).toEqual([words(text)])
    }
  })

  it('gives a typed tag without a ref one of its kind', () => {
    const [part] = readAgentMessage(`${TAGS_OPENING}\nTags: [{"kind":"project","label":"WEB"}]\n[End tagged context]`)
    expect(part.tags).toEqual([{ kind: 'project', label: 'WEB', ref: { kind: 'project' } }])
  })
})
