import { describe, expect, it } from 'vitest'
import { BATCH_TOOLS, parseApprovalBatch, textLength, textStart, type BatchRow } from './approvalBatch'

const rows = (tool: string, input: unknown): BatchRow[] | undefined => parseApprovalBatch(tool, input)?.rows
const text = (t: string) => ({ kind: 'text', text: t })
const long = (t: string) => ({ kind: 'long', text: t })
const cleared = { kind: 'cleared' }
const LONG = 'x'.repeat(81)

describe('parseApprovalBatch', () => {
  it('draws no read, local or transition-action tool, nor an old tool name', () => {
    for (const tool of ['get_items', 'find_items', 'login', 'upload_attachment', 'save_transition_actions', 'update_work_item', 'delete_work_item']) {
      expect(parseApprovalBatch(tool, { items: ['TF-1'], updates: [{ items: ['TF-1'] }] })).toBeNull()
    }
  })

  it('returns null for a missing or non-object input, so the card keeps the summary', () => {
    for (const tool of BATCH_TOOLS) {
      for (const input of [undefined, null, 'x', 3, [{}]]) {
        expect(parseApprovalBatch(tool, input)).toBeNull()
      }
    }
  })

  it('accepts the tool with the mcp server prefix', () => {
    expect(parseApprovalBatch('mcp__weaver__update_items', { updates: [{ items: ['TF-1'], status: 'Done' }] })?.tool).toBe('update_items')
  })

  describe('create_items', () => {
    it('gives one row per item: the project, then title, type and parent, then the other fields', () => {
      const out = rows('create_items', {
        items: [
          { project: 'TF', title: 'Parent', ref: 'p', priority: 'high' },
          { parent: '$p', type: 'task', title: 'Child', project: 'acme/TF', relations: [{ type: 'blocks', target: 'TF-9' }] },
        ],
      })
      expect(out).toEqual([
        {
          marks: ['new'],
          tone: 'add',
          target: 'TF',
          fields: [
            { name: 'title', value: text('Parent') },
            { name: 'ref', value: text('p') },
            { name: 'priority', value: text('high') },
          ],
        },
        {
          marks: ['new'],
          tone: 'add',
          target: 'acme/TF',
          fields: [
            { name: 'title', value: text('Child') },
            { name: 'type', value: text('task') },
            { name: 'parent', value: text('$p') },
            { name: 'relations', value: text('blocks TF-9') },
          ],
        },
      ])
    })

    it('returns null without a project or title, or with no items', () => {
      expect(rows('create_items', { items: [{ title: 'x' }] })).toBeUndefined()
      expect(rows('create_items', { items: [{ project: 'TF', title: '' }] })).toBeUndefined()
      expect(rows('create_items', { items: [] })).toBeUndefined()
      expect(rows('create_items', { items: { project: 'TF', title: 'x' } })).toBeUndefined()
    })
  })

  describe('update_items', () => {
    it('gives one row per update, naming its items and the fields it sets', () => {
      expect(
        rows('update_items', {
          updates: [
            { items: ['TF-1', 'TF-2'], status: 'Done', add_labels: ['bug', 'ui'], estimate_minutes: 30 },
            { items: ['TF-3'], assignee: 'none', description: '', parent: 'none' },
          ],
        }),
      ).toEqual([
        {
          marks: [],
          tone: 'change',
          target: 'TF-1, TF-2',
          fields: [
            { name: 'status', value: text('Done') },
            { name: 'add_labels', value: text('bug, ui') },
            { name: 'estimate_minutes', value: text('30') },
          ],
        },
        {
          marks: [],
          tone: 'change',
          target: 'TF-3',
          fields: [
            { name: 'assignee', value: text('none') },
            { name: 'description', value: cleared },
            { name: 'parent', value: text('none') },
          ],
        },
      ])
    })

    it('shows long or multi-line text as long text, and an empty list as a clear', () => {
      const out = rows('update_items', { updates: [{ items: ['TF-1'], description: LONG, title: 'a\nb', labels: [] }] })
      expect(out?.[0].fields).toEqual([
        { name: 'description', value: long(LONG) },
        { name: 'title', value: long('a\nb') },
        { name: 'labels', value: cleared },
      ])
    })

    it('shows a value of an unexpected shape as JSON rather than dropping it', () => {
      const out = rows('update_items', { updates: [{ items: ['TF-1'], due_date: null, extra: { a: 1 } }] })
      expect(out?.[0].fields).toEqual([
        { name: 'due_date', value: cleared },
        { name: 'extra', value: text('{"a":1}') },
      ])
    })

    it('returns null for an update without items', () => {
      for (const updates of [[{ status: 'Done' }], [{ items: [], status: 'Done' }], [{ items: ['TF-1', 3] }], []]) {
        expect(rows('update_items', { updates })).toBeUndefined()
      }
    })
  })

  describe('add_comments', () => {
    it('lists new comments, then edits marked as such', () => {
      expect(
        rows('add_comments', {
          comments: [
            { item: 'TF-1', body: 'Looks good' },
            { item: 'TF-2', body: LONG, internal: true },
          ],
          edits: [{ item: 'TF-1', comment_id: 'c1', body: 'Fixed' }],
        }),
      ).toEqual([
        { marks: [], tone: 'add', target: 'TF-1', fields: [{ name: 'body', value: text('Looks good') }] },
        { marks: ['internal'], tone: 'add', target: 'TF-2', fields: [{ name: 'body', value: long(LONG) }] },
        {
          marks: ['edit'],
          tone: 'change',
          target: 'TF-1',
          fields: [
            { name: 'comment_id', value: text('c1') },
            { name: 'body', value: text('Fixed') },
          ],
        },
      ])
    })

    it('returns null with neither list, or a malformed element', () => {
      expect(rows('add_comments', {})).toBeUndefined()
      expect(rows('add_comments', { comments: [{ item: 'TF-1' }] })).toBeUndefined()
      expect(rows('add_comments', { edits: [{ item: 'TF-1', body: 'x' }] })).toBeUndefined()
      expect(rows('add_comments', { comments: 'x' })).toBeUndefined()
    })
  })

  describe('add_attachments', () => {
    it('gives one row per file: the item, then filename, type and comment, then the content', () => {
      expect(
        rows('add_attachments', {
          attachments: [
            { item: 'TF-7', filename: 'spec.md', content: '# Spec\n\nThe design.', comment: 'First draft' },
            { item: 'acme/TF-8', content_base64: 'aGk=', content_type: 'image/png', filename: 'shot.png' },
          ],
        }),
      ).toEqual([
        {
          marks: [],
          tone: 'add',
          target: 'TF-7',
          fields: [
            { name: 'filename', value: text('spec.md') },
            { name: 'comment', value: text('First draft') },
            { name: 'content', value: long('# Spec\n\nThe design.') },
          ],
        },
        {
          marks: [],
          tone: 'add',
          target: 'acme/TF-8',
          fields: [
            { name: 'filename', value: text('shot.png') },
            { name: 'content_type', value: text('image/png') },
            { name: 'content_base64', value: text('aGk=') },
          ],
        },
      ])
    })

    it('returns null with no list, or an entry missing its item, filename or content', () => {
      expect(rows('add_attachments', {})).toBeUndefined()
      expect(rows('add_attachments', { attachments: [] })).toBeUndefined()
      expect(rows('add_attachments', { attachments: [{ filename: 'a.md', content: 'x' }] })).toBeUndefined()
      expect(rows('add_attachments', { attachments: [{ item: 'TF-7', content: 'x' }] })).toBeUndefined()
      expect(rows('add_attachments', { attachments: [{ item: 'TF-7', filename: 'a.md' }] })).toBeUndefined()
      expect(rows('add_attachments', { attachments: [{ item: 'TF-7', filename: 'a.md', content: 3 }] })).toBeUndefined()
      expect(rows('add_attachments', { attachments: 'x' })).toBeUndefined()
    })
  })

  describe('relate_items', () => {
    it('reads each relation as from, type, to, with removals marked', () => {
      expect(
        rows('relate_items', {
          add: [{ from: 'TF-1', type: 'blocks', to: 'TF-2' }],
          remove: [{ from: 'TF-3', type: 'relates_to', to: 'TF-4' }],
        }),
      ).toEqual([
        { marks: [], tone: 'add', target: 'TF-1 blocks TF-2', fields: [] },
        { marks: ['remove'], tone: 'remove', target: 'TF-3 relates_to TF-4', fields: [] },
      ])
    })

    it('returns null for a relation missing a part', () => {
      expect(rows('relate_items', { add: [{ from: 'TF-1', to: 'TF-2' }] })).toBeUndefined()
      expect(rows('relate_items', { add: [] })).toBeUndefined()
    })
  })

  describe('log_time', () => {
    it('lists entries with their time spelled out, then edits', () => {
      expect(
        rows('log_time', {
          entries: [{ item: 'TF-1', minutes: 90, description: 'Review' }],
          edits: [{ item: 'TF-1', entry_id: 'e1', minutes: 15 }],
        }),
      ).toEqual([
        {
          marks: [],
          tone: 'add',
          target: 'TF-1',
          fields: [
            { name: 'minutes', value: text('1h 30m') },
            { name: 'description', value: text('Review') },
          ],
        },
        {
          marks: ['edit'],
          tone: 'change',
          target: 'TF-1',
          fields: [
            { name: 'entry_id', value: text('e1') },
            { name: 'minutes', value: text('15m') },
          ],
        },
      ])
    })

    it('shows minutes that are not a positive whole number as sent', () => {
      expect(rows('log_time', { entries: [{ item: 'TF-1', minutes: 0 }] })?.[0].fields).toEqual([{ name: 'minutes', value: text('0') }])
    })

    it('returns null for an entry without minutes or an edit without an entry ID', () => {
      expect(rows('log_time', { entries: [{ item: 'TF-1' }] })).toBeUndefined()
      expect(rows('log_time', { edits: [{ item: 'TF-1', minutes: 5 }] })).toBeUndefined()
    })
  })

  describe('split_item', () => {
    it('gives one row naming the item, with a title per repository', () => {
      expect(rows('split_item', { item: 'TF-1', titles: { api: 'API part', web: 'Web part' } })).toEqual([
        {
          marks: ['split'],
          tone: 'change',
          target: 'TF-1',
          fields: [
            { name: 'api', value: text('API part') },
            { name: 'web', value: text('Web part') },
          ],
        },
      ])
      expect(rows('split_item', { item: 'TF-1' })?.[0].fields).toEqual([])
    })

    it('returns null without an item or with titles that are not strings', () => {
      expect(rows('split_item', { titles: {} })).toBeUndefined()
      expect(rows('split_item', { item: 'TF-1', titles: { api: 3 } })).toBeUndefined()
      expect(rows('split_item', { item: 'TF-1', titles: ['x'] })).toBeUndefined()
    })
  })

  describe('update_project', () => {
    it('leads with the project, then members, milestones and queues', () => {
      expect(
        rows('update_project', {
          project: 'TF',
          description: 'Our project',
          members: [
            { user: 'ann@example.test', role: 'admin' },
            { user: 'bob@example.test', remove: true, role: 'member' },
          ],
          milestones: [
            { milestone: 'v1', status: 'closed' },
            { name: 'v2', due_date: '2027-01-31' },
          ],
          queues: [{ name: 'Support', is_public: true }],
        }),
      ).toEqual([
        { marks: ['project'], tone: 'change', target: 'TF', fields: [{ name: 'description', value: text('Our project') }] },
        { marks: ['member'], tone: 'change', target: 'ann@example.test', fields: [{ name: 'role', value: text('admin') }] },
        { marks: ['member', 'remove'], tone: 'remove', target: 'bob@example.test', fields: [] },
        { marks: ['milestone', 'change'], tone: 'change', target: 'v1', fields: [{ name: 'status', value: text('closed') }] },
        { marks: ['milestone', 'new'], tone: 'add', target: 'v2', fields: [{ name: 'due_date', value: text('2027-01-31') }] },
        { marks: ['queue', 'new'], tone: 'add', target: 'Support', fields: [{ name: 'is_public', value: text('true') }] },
      ])
    })

    it('shows a new project by namespace and key, with its name', () => {
      expect(rows('update_project', { create: { namespace: 'acme', key: 'NEW', name: 'New one' } })).toEqual([
        { marks: ['project', 'new'], tone: 'add', target: 'acme/NEW', fields: [{ name: 'name', value: text('New one') }] },
      ])
      expect(rows('update_project', { create: { key: 'NEW', name: 'New one' } })?.[0].target).toBe('NEW')
    })

    it('returns null without exactly one of project and create, or with a malformed list', () => {
      expect(rows('update_project', { name: 'x' })).toBeUndefined()
      expect(rows('update_project', { project: 'TF', create: { key: 'N', name: 'n' } })).toBeUndefined()
      expect(rows('update_project', { create: { key: 'N' } })).toBeUndefined()
      expect(rows('update_project', { create: { key: 'N', name: 'n', namespace: 4 } })).toBeUndefined()
      expect(rows('update_project', { project: '' })).toBeUndefined()
      expect(rows('update_project', { project: 'TF', members: [{ role: 'admin' }] })).toBeUndefined()
      expect(rows('update_project', { project: 'TF', milestones: [{ status: 'open' }] })).toBeUndefined()
      expect(rows('update_project', { project: 'TF', queues: [{ queue: '' }] })).toBeUndefined()
    })
  })

  describe('save_labels', () => {
    it('marks new labels and edits, each named by scope and label', () => {
      expect(
        parseApprovalBatch('save_labels', {
          labels: [
            { name: 'size/XS', color: '#22c55e', description: 'One file' },
            { project: 'TF', label: 'bug', color: '#112233' },
            { namespace: 'acme', label: 'old', name: 'new', description: '' },
            { repository: 'weaver', name: 'r', color: '#000000' },
          ],
        }),
      ).toEqual({
        tool: 'save_labels',
        head: [],
        rows: [
          {
            marks: ['new'],
            tone: 'add',
            target: 'global · size/XS',
            fields: [
              { name: 'color', value: text('#22c55e') },
              { name: 'description', value: text('One file') },
            ],
          },
          { marks: ['edit'], tone: 'change', target: 'project TF · bug', fields: [{ name: 'color', value: text('#112233') }] },
          {
            marks: ['edit'],
            tone: 'change',
            target: 'namespace acme · old',
            fields: [
              { name: 'name', value: text('new') },
              { name: 'description', value: cleared },
            ],
          },
          { marks: ['new'], tone: 'add', target: 'repository weaver · r', fields: [{ name: 'color', value: text('#000000') }] },
        ],
      })
    })

    it('returns null for two scopes, a new label without a name, a non-string label, or no labels', () => {
      expect(rows('save_labels', { labels: [{ namespace: 'a', project: 'B', name: 'x' }] })).toBeUndefined()
      expect(rows('save_labels', { labels: [{ color: '#000000' }] })).toBeUndefined()
      expect(rows('save_labels', { labels: [{ label: 7 }] })).toBeUndefined()
      expect(rows('save_labels', { labels: [] })).toBeUndefined()
      expect(rows('save_labels', {})).toBeUndefined()
    })
  })

  describe('delete kind label', () => {
    it('names each label by its scope', () => {
      expect(parseApprovalBatch('delete', { kind: 'label', targets: [{ label: 'size/XL' }, { label: 'bug', project: 'TF' }] })).toEqual({
        tool: 'delete',
        head: [{ name: 'kind', value: text('label') }],
        rows: [
          { marks: ['delete'], tone: 'remove', target: 'global · size/XL', fields: [] },
          { marks: ['delete'], tone: 'remove', target: 'project TF · bug', fields: [] },
        ],
      })
    })

    it('returns null for a target without a label or with two scopes', () => {
      expect(rows('delete', { kind: 'label', targets: [{ project: 'TF' }] })).toBeUndefined()
      expect(rows('delete', { kind: 'label', targets: [{ label: 'x', namespace: 'a', repository: 'b' }] })).toBeUndefined()
    })
  })

  describe('delete', () => {
    it('names the kind once and each target on its row, marked as a deletion', () => {
      expect(parseApprovalBatch('delete', { kind: 'comment', targets: [{ item: 'TF-1', id: 'c1' }, { item: 'TF-2', id: 'c2' }] })).toEqual({
        tool: 'delete',
        head: [{ name: 'kind', value: text('comment') }],
        rows: [
          { marks: ['delete'], tone: 'remove', target: 'TF-1 · c1', fields: [] },
          { marks: ['delete'], tone: 'remove', target: 'TF-2 · c2', fields: [] },
        ],
      })
    })

    it('reads each kind by its own target keys', () => {
      const cases: [string, Record<string, string>, string][] = [
        ['item', { item: 'TF-1' }, 'TF-1'],
        ['attachment', { item: 'TF-1', id: 'a1' }, 'TF-1 · a1'],
        ['time_entry', { item: 'TF-1', id: 'e1' }, 'TF-1 · e1'],
        ['milestone', { project: 'TF', milestone: 'v1' }, 'TF · v1'],
        ['queue', { project: 'TF', queue: 'Support' }, 'TF · Support'],
        ['project', { project: 'TF' }, 'TF'],
        ['transition_action', { workflow: 'Default', transition: 'open -> done', id: 'x1' }, 'Default · open -> done · x1'],
      ]
      for (const [kind, target, shown] of cases) {
        expect(rows('delete', { kind, targets: [target] })?.[0].target).toBe(shown)
      }
    })

    it('notes that deleting a workflow takes its statuses, transitions and actions, and no other kind has a note', () => {
      const batch = parseApprovalBatch('delete', { kind: 'workflow', targets: [{ workflow: 'Old' }] })
      expect(batch?.rows).toEqual([{ marks: ['delete'], tone: 'remove', target: 'Old', fields: [] }])
      expect(batch?.note).toBe('workflow_delete')
      expect(parseApprovalBatch('delete', { kind: 'project', targets: [{ project: 'TF' }] })).not.toHaveProperty('note')
    })

    it('returns null for an unknown kind, a target missing a key, or no targets', () => {
      expect(rows('delete', { kind: 'workflow', targets: [{ name: 'x' }] })).toBeUndefined()
      expect(rows('delete', { kind: 'toString', targets: [{}] })).toBeUndefined()
      expect(rows('delete', { kind: 'comment', targets: [{ item: 'TF-1' }] })).toBeUndefined()
      expect(rows('delete', { kind: 'item', targets: [] })).toBeUndefined()
      expect(rows('delete', { kind: 'item' })).toBeUndefined()
    })
  })
})

describe('textStart and textLength', () => {
  it('keeps a short one-line text whole and cuts the rest at the first line or the limit', () => {
    expect(textStart('short')).toBe('short')
    expect(textStart('first line\nsecond')).toBe('first line…')
    expect(textStart('abcdef', 3)).toBe('abc…')
    expect(textStart('ab   cd', 4)).toBe('ab…')
  })

  it('counts code points', () => {
    expect(textLength('héllo 👋')).toBe(7)
    expect(textStart('👋👋👋', 2)).toBe('👋👋…')
  })
})
