import { beforeEach, describe, expect, it, vi } from 'vitest'

// Mocked so the test never pulls in the axios client (it reads localStorage at import time).
vi.mock('./client', () => ({
  api: { get: vi.fn() },
  getToken: vi.fn(),
  nsPrefix: (slug?: string) => `/${slug || 'default'}`,
}))

import { api } from './client'
import { getAgentLaunchOptions } from './agentSessions'

const get = vi.mocked(api.get)

beforeEach(() => {
  get.mockReset()
  get.mockResolvedValue({ data: { data: {} } })
})

describe('getAgentLaunchOptions', () => {
  it('names the repository it is given', async () => {
    await getAgentLaunchOptions('TF', 7, 'repo-1', 'acme')
    expect(get.mock.calls[0][0]).toBe('/acme/projects/TF/items/7/agent-session/launch-options')
    expect(get.mock.calls[0][1]).toEqual({ params: { source_repository_id: 'repo-1' } })
  })

  // An empty source_repository_id would be refused as a malformed ID; leaving it out asks the API to resolve
  // the repository a start would run in (the home repository, for an item with none or several).
  it('sends no source_repository_id when it has none', async () => {
    await getAgentLaunchOptions('TF', 7, '')
    expect(get.mock.calls[0][0]).toBe('/default/projects/TF/items/7/agent-session/launch-options')
    expect(get.mock.calls[0][1]).toEqual({ params: {} })
  })
})
