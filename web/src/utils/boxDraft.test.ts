import { describe, expect, it } from 'vitest'
import type { AssistantStoredTag, AssistantTagResult } from '@/api/assistantTypes'
import { countedTags } from './assistantTags'
import { draftHolds, draftOfSend, EMPTY_DRAFT, isEmptyDraft } from './boxDraft'

const item: AssistantStoredTag = {
  kind: 'work_item',
  label: '@ADEVT-12',
  path: '/d/projects/ADEVT/items/12',
  ref: { kind: 'work_item', namespace: 'default', project_key: 'ADEVT', number: 12 },
}
const project: AssistantStoredTag = { kind: 'project', label: '@ADEVT', ref: { kind: 'project', project_key: 'ADEVT' } }
const pick = (tag: AssistantStoredTag, title = 'A title'): AssistantTagResult => ({ ...tag, title })

describe('draftOfSend', () => {
  it('puts back the words and a pick for each tag', () => {
    const back = draftOfSend({ text: 'see @ADEVT-12 in @ADEVT', tags: [item, project] }, EMPTY_DRAFT, false)
    expect(back?.text).toBe('see @ADEVT-12 in @ADEVT')
    expect(back?.picks).toEqual([
      { kind: 'work_item', label: '@ADEVT-12', title: '', path: item.path, ref: item.ref },
      { kind: 'project', label: '@ADEVT', title: '', ref: project.ref },
    ])
    expect(countedTags(back!.text, back!.picks).map((p) => p.ref)).toEqual([item.ref, project.ref])
  })

  it('gives null while the box holds text, a pick or a file', () => {
    const send = { text: 'again', tags: [] }
    expect(draftOfSend(send, { text: 'typed since', picks: [] }, false)).toBeNull()
    expect(draftOfSend(send, { text: '@ADEVT-12 ', picks: [pick(item)] }, false)).toBeNull()
    expect(draftOfSend(send, EMPTY_DRAFT, true)).toBeNull()
  })

  it('takes a box of blanks for an empty one', () => {
    expect(draftOfSend({ text: 'again', tags: [] }, { text: ' \n', picks: [] }, false)?.text).toBe('again')
  })

  it('keeps a pick whose label was deleted from the box: it may be typed back', () => {
    const back = draftOfSend({ text: 'see @ADEVT', tags: [project] }, { text: '', picks: [pick(item)] }, false)!
    expect(countedTags(back.text, back.picks).map((p) => p.label)).toEqual(['@ADEVT'])
    expect(countedTags(`${back.text} @ADEVT-12`, back.picks).map((p) => p.label)).toEqual(['@ADEVT', '@ADEVT-12'])
  })

  it('gives a label both have to the message, whose words are the ones put back', () => {
    const other = { ...pick(item), ref: { ...item.ref, namespace: 'other' } }
    const back = draftOfSend({ text: '@ADEVT-12', tags: [item] }, { text: '', picks: [other] }, false)
    expect(back?.picks.map((p) => p.ref)).toEqual([item.ref])
  })
})

describe('draftHolds and isEmptyDraft', () => {
  it('a pick no word names shows nowhere, so the box looks empty, but the draft is kept for it', () => {
    const left = { text: '', picks: [pick(item)] }
    expect(draftHolds(left)).toBe(false)
    expect(isEmptyDraft(left)).toBe(false)
  })

  it('text is something, and nothing at all is not', () => {
    expect(draftHolds({ text: 'a', picks: [] })).toBe(true)
    expect(isEmptyDraft({ text: ' ', picks: [] })).toBe(false)
    expect(draftHolds(EMPTY_DRAFT)).toBe(false)
    expect(isEmptyDraft(EMPTY_DRAFT)).toBe(true)
  })
})
