import { describe, expect, it } from 'vitest'
import { MARKER_CLASS, MARKER_LABEL } from './chatMarkers'

describe('the chat markers', () => {
  it('draw an answer asked yellow, a reply under way blue and pulsing, and an unread reply indigo', () => {
    expect(MARKER_CLASS).toEqual({
      approval: 'bg-yellow-500',
      waiting: 'bg-yellow-500',
      busy: 'animate-pulse bg-blue-500',
      unread: 'bg-indigo-500',
    })
  })

  it("say a chat state's word, and the unread dot its own", () => {
    expect(MARKER_LABEL).toEqual({
      approval: 'assistant.list.awaitingApproval',
      waiting: 'agent.status.needs_you',
      busy: 'assistant.list.working',
      unread: 'assistant.list.unread',
    })
  })
})
