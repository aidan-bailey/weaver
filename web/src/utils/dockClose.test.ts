import { describe, expect, it } from 'vitest'
import { closeBusyCopy } from './dockClose'

describe('closeBusyCopy', () => {
  it('names the agent when one chat is busy', () => {
    expect(closeBusyCopy(['Reader'])).toEqual({ key: 'assistant.closeBusyConfirm', params: { name: 'Reader' } })
  })

  it('counts the chats when several are busy', () => {
    expect(closeBusyCopy(['Assistant', 'Reader'])).toEqual({ key: 'assistant.closeBusyConfirmMany', params: { count: 2 } })
    expect(closeBusyCopy(['A', 'B', 'C']).params).toEqual({ count: 3 })
  })

  it('counts two chats of the same agent as two', () => {
    expect(closeBusyCopy(['Reader', 'Reader']).params).toEqual({ count: 2 })
  })
})
