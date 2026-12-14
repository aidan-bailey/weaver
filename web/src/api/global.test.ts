import { beforeEach, describe, expect, it, vi } from 'vitest'

// Mocked so the test never pulls in the axios client (it reads localStorage at import time).
vi.mock('./client', () => ({ api: { get: vi.fn() } }))

import { api } from './client'
import { listGlobalAgentSessions } from './global'

const get = vi.mocked(api.get)

beforeEach(() => {
  get.mockReset()
  get.mockResolvedValue({ data: { data: [], meta: { cursor: '', has_more: false } } })
})

function sentParams(): URLSearchParams {
  const config = get.mock.calls[0][1] as { params: URLSearchParams }
  return config.params
}

describe('listGlobalAgentSessions', () => {
  it('asks for the live sessions with no limit by default', async () => {
    await listGlobalAgentSessions({}, { cursor: 'c1' })
    expect(get.mock.calls[0][0]).toBe('/agent-sessions')
    expect(sentParams().toString()).toBe('cursor=c1')
  })

  it('asks for ended sessions in the largest pages when includeEnded is set', async () => {
    await listGlobalAgentSessions({ namespace: ['acme'] }, { includeEnded: true })
    const params = sentParams()
    expect(params.get('include_ended')).toBe('true')
    expect(params.get('limit')).toBe('100')
    expect(params.get('namespace')).toBe('acme')
  })
})
